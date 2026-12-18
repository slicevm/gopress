package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os/exec"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gopress/gopress/internal/lifecycle"
)

// SliceInstance represents ONE dedicated, pre-warmed SliceVM MicroVM process serving ONE standalone .cas
// (either a single WordPress plugin or a single theme) under its own OCap security policy and keep-alive pool.
type SliceInstance struct {
	Manifest   *ModuleManifest
	token      string
	sliceURL   string
	hostRPCURL string
	cmd        *exec.Cmd
	httpClient *http.Client
	lazyStore      *LazyModuleStore
	bootDesc       *ModuleBundleDescriptor
	bootInlineMods map[string]string
	pool           *SandboxPool // Owning replica pool (for multi-instance dispatch + per-req_id affinity)
	slotMu     sync.Mutex
	slotCond   *sync.Cond
	slotOwner  string // req_id currently executing inside this sandbox (allows same-request re-entrancy!)
	slotDepth  int
	waiters    atomic.Int32
	pinnedReqs atomic.Int32
	lastUsedNs atomic.Int64
	bootedAt   time.Time
	bootMs     int64

	mu             sync.RWMutex
	warmReady      bool
	lastErr        string
	bootManifest   BootManifest
	otherHooks     []string // Precomputed once on routing rebuild (zero per-request allocation)
	lastIsolateUs  int64
	totalIsolateUs int64
	lastFuelUsed   int64
	totalCalls     atomic.Int64
	lastOptionsVer atomic.Uint64
	lastRoutingVer atomic.Uint64
}

// newKeepAliveClient builds a shared high-throughput loopback HTTP client with persistent TCP sockets.
func newKeepAliveClient() *http.Client {
	tr := &http.Transport{
		MaxIdleConns:        64,
		MaxIdleConnsPerHost: 32,
		MaxConnsPerHost:     64,
		IdleConnTimeout:     120 * time.Second,
		DisableCompression:  true, // Loopback JSON is faster uncompressed
	}
	return &http.Client{
		Transport: tr,
		Timeout:   30 * time.Second,
	}
}

// killProcessTree terminates a SliceVM child process tree cleanly (releasing Windows .cas mmap handles).
func killProcessTree(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	if runtime.GOOS == "windows" {
		_ = exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid)).Run()
	} else {
		_ = cmd.Process.Kill()
	}
	_, _ = cmd.Process.Wait()
}

func (inst *SliceInstance) close() {
	if inst == nil {
		return
	}
	killProcessTree(inst.cmd)
	if inst.lazyStore != nil {
		_ = inst.lazyStore.Close()
		inst.lazyStore = nil
	}
	if inst.httpClient != nil {
		if tr, ok := inst.httpClient.Transport.(*http.Transport); ok {
			tr.CloseIdleConnections()
		}
	}
}

func (inst *SliceInstance) activeSlotLoad() int {
	inst.slotMu.Lock()
	d := inst.slotDepth
	inst.slotMu.Unlock()
	return d + int(inst.waiters.Load())
}

func (inst *SliceInstance) pendingLoad() int {
	load := inst.activeSlotLoad()
	if p := int(inst.pinnedReqs.Load()); p > load {
		load = p
	}
	return load
}

func (inst *SliceInstance) acquireSlot(ctx context.Context, reqID string) func() {
	if inst.slotCond == nil {
		return func() {}
	}
	// Zero-allocation uncontended fast path (avoids spawning a watcher goroutine + channel on 99% of RPCs)
	inst.slotMu.Lock()
	var stopWatch func() bool
	waited := false
	for inst.slotDepth > 0 && (reqID == "" || inst.slotOwner != reqID) {
		if ctx.Err() != nil {
			if waited {
				inst.waiters.Add(-1)
			}
			inst.slotMu.Unlock()
			if stopWatch != nil {
				stopWatch()
			}
			return nil
		}
		if !waited {
			inst.waiters.Add(1)
			waited = true
			if ctx.Done() != nil {
				stopWatch = context.AfterFunc(ctx, func() {
					inst.slotMu.Lock()
					inst.slotCond.Broadcast()
					inst.slotMu.Unlock()
				})
			}
		}
		inst.slotCond.Wait()
	}
	if waited {
		inst.waiters.Add(-1)
	}
	if inst.slotDepth == 0 {
		inst.slotOwner = reqID
	}
	inst.slotDepth++
	inst.lastUsedNs.Store(time.Now().UnixNano())
	inst.slotMu.Unlock()
	if stopWatch != nil {
		stopWatch()
	}

	return func() {
		inst.slotMu.Lock()
		inst.slotDepth--
		notifyPool := false
		if inst.slotDepth <= 0 {
			inst.slotDepth = 0
			inst.slotOwner = ""
			inst.slotCond.Broadcast()
			if inst.pool != nil && inst.pool.hasWaiters() {
				notifyPool = true
			}
		}
		inst.lastUsedNs.Store(time.Now().UnixNano())
		inst.slotMu.Unlock()
		if notifyPool {
			inst.pool.notifyIdleSlot()
		}
	}
}

// call routes through the owning SandboxPool when multi-replica pooling is enabled
// (maintaining strict per-req_id affinity), or directly into this instance otherwise.
func (inst *SliceInstance) call(ctx context.Context, payload map[string]any, dst any) error {
	target := inst
	if inst.pool != nil {
		reqID, _ := payload["req_id"].(string)
		if picked := inst.pool.PickCtx(ctx, reqID); picked != nil {
			target = picked
		}
	}
	if rc := lifecycle.RequestContextFrom(ctx); rc != nil && target.Manifest != nil {
		rc.EnterSandbox(target.Manifest.Slug)
		defer rc.LeaveSandbox(target.Manifest.Slug)
	}
	return target.callDirect(ctx, payload, dst)
}

func (inst *SliceInstance) callDirect(ctx context.Context, payload map[string]any, dst any) error {
	reqID, _ := payload["req_id"].(string)
	release := inst.acquireSlot(ctx, reqID)
	if release == nil {
		return ctx.Err()
	}
	defer release()
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, inst.sliceURL, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-GoPress-Token", inst.token)

	resp, err := inst.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	inst.totalCalls.Add(1)
	if isoUs, err := strconv.ParseInt(resp.Header.Get("X-Slice-Isolate-Us"), 10, 64); err == nil {
		inst.mu.Lock()
		inst.lastIsolateUs = isoUs
		inst.totalIsolateUs += isoUs
		var fuel int64
		if f, err := strconv.ParseInt(resp.Header.Get("X-Slice-Fuel-Used"), 10, 64); err == nil {
			inst.lastFuelUsed = f
			fuel = f
		}
		inst.mu.Unlock()
		if profileRPC && (isoUs >= 500_000 || resp.StatusCode >= 400) {
			log.Printf("[slice-perf] mod=%s status=%d iso=%.1fms fuel=%d", inst.Manifest.Slug, resp.StatusCode, float64(isoUs)/1000.0, fuel)
		}
	}
	if profHdr := resp.Header.Get("X-GoPress-Js-Profile"); profHdr != "" {
		if decoded, decErr := url.QueryUnescape(profHdr); decErr == nil && decoded != "" {
			log.Printf("\n%s", decoded)
		}
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("slice[%s] http %d: %s", inst.Manifest.Slug, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return json.Unmarshal(body, dst)
}

func (inst *SliceInstance) telemetry(active bool) SandboxTelemetry {
	inst.mu.RLock()
	defer inst.mu.RUnlock()
	calls := inst.totalCalls.Load()
	var avgUs int64
	if calls > 0 {
		avgUs = inst.totalIsolateUs / calls
	}
	nsSet := map[string]bool{}
	var nsList []string
	for _, r := range inst.bootManifest.RestRoutes {
		if !nsSet[r.Namespace] {
			nsSet[r.Namespace] = true
			nsList = append(nsList, r.Namespace)
		}
	}
	sort.Strings(nsList)
	status := "warm"
	if inst.lastErr != "" {
		status = "error"
	} else if !inst.warmReady {
		status = "starting"
	}
	reps, maxReps := 1, 1
	if inst.pool != nil {
		reps, maxReps = inst.pool.Counts()
	}
	return SandboxTelemetry{
		Slug:              inst.Manifest.Slug,
		Kind:              inst.Manifest.Kind,
		Name:              inst.Manifest.Name,
		Version:           inst.Manifest.Version,
		EntryFile:         inst.Manifest.EntryFile,
		Status:            status,
		Active:            active,
		WarmReady:         inst.warmReady,
		BootMs:            inst.bootMs,
		LastIsolateUs:     inst.lastIsolateUs,
		AvgIsolateUs:      avgUs,
		LastFuelUsed:      inst.lastFuelUsed,
		TotalCalls:        calls,
		CASBytes:          inst.Manifest.CASBytes,
		CASSHA256:         inst.Manifest.CASSHA256,
		TSFiles:           inst.Manifest.TSFiles,
		Shortcodes:        append([]string{}, inst.bootManifest.Shortcodes...),
		RestNamespaces:    nsList,
		ExportedFunctions: len(inst.bootManifest.ExportedFunctions),
		Replicas:          reps,
		MaxReplicas:       maxReps,
		OCap:              inst.Manifest.OCap,
		Error:             inst.lastErr,
	}
}
