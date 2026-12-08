package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gopress/gopress/internal/lifecycle"
	"github.com/gopress/gopress/internal/rest"
	"github.com/gopress/gopress/internal/security"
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
	bootedAt   time.Time
	bootMs     int64

	mu             sync.RWMutex
	warmReady      bool
	lastErr        string
	bootManifest   BootManifest
	lastIsolateUs  int64
	totalIsolateUs int64
	lastFuelUsed   int64
	totalCalls     atomic.Int64
}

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

func (inst *SliceInstance) close() {
	if inst == nil {
		return
	}
	if inst.cmd != nil && inst.cmd.Process != nil {
		if runtime.GOOS == "windows" {
			_ = exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(inst.cmd.Process.Pid)).Run()
		} else {
			_ = inst.cmd.Process.Kill()
		}
		_, _ = inst.cmd.Process.Wait()
	}
	if tr, ok := inst.httpClient.Transport.(*http.Transport); ok {
		tr.CloseIdleConnections()
	}
}

func (inst *SliceInstance) call(ctx context.Context, payload map[string]any, dst any) error {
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

	calls := inst.totalCalls.Add(1)
	if isoUs, err := strconv.ParseInt(resp.Header.Get("X-Slice-Isolate-Us"), 10, 64); err == nil {
		inst.mu.Lock()
		inst.lastIsolateUs = isoUs
		inst.totalIsolateUs += isoUs
		if fuel, err := strconv.ParseInt(resp.Header.Get("X-Slice-Fuel-Used"), 10, 64); err == nil {
			inst.lastFuelUsed = fuel
		}
		inst.mu.Unlock()
	} else {
		_ = calls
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
		OCap:              inst.Manifest.OCap,
		Error:             inst.lastErr,
	}
}

type hookRoute struct {
	moduleSlug string
	callbackID string
	priority   int
}

// SandboxManager orchestrates a pool of warm, ready-to-run per-plugin and per-theme SliceVM sandboxes,
// each backed by its own .cas archive, saved TS source, and least-privilege OCap policy.
type SandboxManager struct {
	engine     *lifecycle.Engine
	bundleDir  string
	sliceBin   string
	auditSec   []string
	hostRPCURL string
	hostSrv    *http.Server

	mu             sync.RWMutex
	instances      map[string]*SliceInstance // key: "plugin:<slug>" or "theme:<slug>"
	byToken        map[string]*SliceInstance // authenticates incoming Host RPC calls per sandbox
	bySlug         map[string]*SliceInstance // quick lookup by slug
	activeTheme    string
	shortcodeOwner map[string]*SliceInstance // shortcode tag -> warm owning sandbox
	restOwner      map[string]*SliceInstance // callbackID -> warm owning sandbox
	hookByCB       map[string]*SliceInstance // callbackID -> warm owning sandbox
	hooksByTag     map[string][]hookRoute    // tag -> ordered cross-sandbox hooks
	fnOwner          map[string]*SliceInstance // lowercase PHP fn name -> warm owning sandbox
	allRemoteFns     []string
	allRemoteClasses []string
	allRemoteHooks   []string
	allShortcodes    []string
}

// isBootOnlyHook returns true for lifecycle hooks already executed during each sandbox's boot + Slice.checkpoint().
// Skipping these from per-request Engine.BaseHooks avoids 20-40 redundant loopback RPCs per HTTP request!
func isBootOnlyHook(tag string) bool {
	switch tag {
	case "muplugins_loaded", "plugins_loaded", "sanitize_comment_cookies",
		"setup_theme", "after_setup_theme", "init", "widgets_init",
		"wp_loaded", "rest_api_init", "parse_request", "send_headers", "admin_init":
		return true
	}
	return false
}

// isCrossSandboxHook returns true for WordPress content/render/plugin-extension hooks that legitimately
// bridge across isolated sandboxes, while skipping hot-path micro-filters (gettext, option_*, etc.).
func isCrossSandboxHook(tag string) bool {
	if isBootOnlyHook(tag) {
		return false
	}
	if strings.HasPrefix(tag, "option_") || strings.HasPrefix(tag, "pre_option_") ||
		strings.HasPrefix(tag, "default_option_") || strings.HasPrefix(tag, "gettext") ||
		strings.HasPrefix(tag, "sanitize_") || strings.HasPrefix(tag, "attribute_escape") ||
		strings.HasPrefix(tag, "esc_") || strings.HasPrefix(tag, "pre_get_posts") ||
		strings.HasPrefix(tag, "posts_") || strings.HasPrefix(tag, "query") {
		return false
	}
	switch tag {
	case "the_content", "wp_head", "wp_footer", "body_class", "comment_form", "comment_post":
		return true
	}
	// Allow plugin-namespaced interop hooks (e.g. wpcf7_form_hidden_fields, acf/*, woocommerce_*)
	return strings.Contains(tag, "wpcf7_") || strings.Contains(tag, "akismet_") || strings.HasPrefix(tag, "acf/")
}

// StartSandboxManager discovers all built per-module .cas bundles, spawns & pre-warms active plugins
// and the active theme concurrently, wires cross-sandbox interop, and attaches to Engine.
func StartSandboxManager(ctx context.Context, eng *lifecycle.Engine, bundleDir, sliceBin string, auditSecrets []string) (*SandboxManager, error) {
	mgr := &SandboxManager{
		engine:         eng,
		bundleDir:      bundleDir,
		sliceBin:       sliceBin,
		auditSec:       auditSecrets,
		instances:      make(map[string]*SliceInstance),
		byToken:        make(map[string]*SliceInstance),
		bySlug:         make(map[string]*SliceInstance),
		shortcodeOwner: make(map[string]*SliceInstance),
		restOwner:      make(map[string]*SliceInstance),
		hookByCB:       make(map[string]*SliceInstance),
		hooksByTag:     make(map[string][]hookRoute),
		fnOwner:        make(map[string]*SliceInstance),
	}

	// 1. Start shared loopback Host RPC server (per-sandbox token authenticated + OCap checked)
	rpcLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("sandbox manager: listen host rpc: %w", err)
	}
	mgr.hostRPCURL = "http://" + rpcLn.Addr().String() + "/host-rpc"
	mux := http.NewServeMux()
	mux.HandleFunc("/host-rpc", mgr.handleHostRPC)
	mgr.hostSrv = &http.Server{Handler: mux}
	go func() { _ = mgr.hostSrv.Serve(rpcLn) }()

	// 2. Determine which modules to start & pre-warm (active theme + active plugins)
	pluginManifests, themeManifests := DiscoverModules(bundleDir)
	activePlugs := map[string]bool{}
	for _, ap := range eng.ActivePlugins() {
		activePlugs[ap] = true
		// Also match slug prefix (e.g. "hello.php" -> "hello", "akismet/akismet.php" -> "akismet")
		base := strings.TrimSuffix(strings.Split(ap, "/")[0], ".php")
		activePlugs[base] = true
	}
	activeThemeSlug, _ := eng.ActiveTheme()
	mgr.activeTheme = activeThemeSlug

	var toStart []*ModuleManifest
	for _, tm := range themeManifests {
		if tm.Slug == activeThemeSlug {
			toStart = append(toStart, tm)
		}
	}
	// Fallback: if active theme wasn't built yet, pick first built theme
	if len(toStart) == 0 && len(themeManifests) > 0 {
		mgr.activeTheme = themeManifests[0].Slug
		toStart = append(toStart, themeManifests[0])
	}
	for _, pm := range pluginManifests {
		if activePlugs[pm.EntryFile] || activePlugs[pm.Slug] {
			toStart = append(toStart, pm)
		}
	}

	// 3. Spawn and boot all active module sandboxes IN PARALLEL for fast startup!
	var wg sync.WaitGroup
	var startMu sync.Mutex
	var firstErr error
	for _, m := range toStart {
		manifest := m
		wg.Add(1)
		go func() {
			defer wg.Done()
			inst, err := mgr.spawnAndBoot(ctx, manifest)
			startMu.Lock()
			defer startMu.Unlock()
			if err != nil {
				log.Printf("[gopress:sandbox] WARNING: module %s:%s failed to boot: %v", manifest.Kind, manifest.Slug, err)
				if firstErr == nil {
					firstErr = err
				}
				return
			}
			mgr.registerInstanceLocked(inst)
			log.Printf("[gopress:sandbox] WARM %s:%s ready in %dms (cas=%dKB, fns=%d, shortcodes=%v, fuel=%dM, mem=%dMB)",
				manifest.Kind, manifest.Slug, inst.bootMs, manifest.CASBytes/1024,
				len(inst.bootManifest.ExportedFunctions), inst.bootManifest.Shortcodes,
				manifest.OCap.FuelLimit/1_000_000, manifest.OCap.MemoryMB)
		}()
	}
	wg.Wait()

	if len(mgr.instances) == 0 && firstErr != nil {
		_ = mgr.Close()
		return nil, firstErr
	}

	// 4. Rebuild global cross-sandbox routing tables & pre-warm every sandbox with baked checkpoints!
	mgr.rebuildRoutingAndPrewarm(ctx)

	eng.SetRuntime(mgr)
	return mgr, nil
}

func (m *SandboxManager) spawnAndBoot(ctx context.Context, man *ModuleManifest) (*SliceInstance, error) {
	t0 := time.Now()
	port, err := findFreePort()
	if err != nil {
		return nil, err
	}
	token := randomHexToken(32)
	inst := &SliceInstance{
		Manifest:   man,
		token:      token,
		sliceURL:   fmt.Sprintf("http://127.0.0.1:%d/rpc", port),
		hostRPCURL: m.hostRPCURL,
		httpClient: newKeepAliveClient(),
		bootedAt:   t0,
	}

	// Register token BEFORE starting SliceVM so boot-time Host RPC callbacks authenticate immediately
	m.mu.Lock()
	m.byToken[token] = inst
	m.mu.Unlock()

	// Build strict per-module SliceVM OCap flags from manifest.json!
	allowNet := []string{"127.0.0.1"}
	for _, host := range man.OCap.AllowNet {
		if strings.TrimSpace(host) != "" {
			allowNet = append(allowNet, strings.TrimSpace(host))
		}
	}
	args := []string{
		"serve", man.CASPath,
		"--port=" + strconv.Itoa(port),
		"--allow-net=" + strings.Join(allowNet, ","),
		"--allow-private-networks",
		"--allow-env=GOPRESS_BRIDGE_ID",
		"--fuel=" + strconv.FormatUint(man.OCap.FuelLimit, 10),
		"--memory=" + strconv.FormatUint(man.OCap.MemoryMB*1024*1024, 10),
	}
	for _, sec := range m.auditSec {
		if len(sec) >= 8 {
			args = append(args, "--audit-egress="+sec)
			break
		}
	}

	inst.cmd = buildSliceCmd(context.Background(), m.sliceBin, args...)
	inst.cmd.Env = append(os.Environ(), "GOPRESS_BRIDGE_ID="+token)
	var stderrBuf bytes.Buffer
	inst.cmd.Stderr = &stderrBuf
	if err := inst.cmd.Start(); err != nil {
		m.unmapToken(token)
		inst.close()
		return nil, fmt.Errorf("spawn %s: %w", man.Slug, err)
	}

	// Poll /rpc until ready and boot module
	deadline := time.Now().Add(25 * time.Second)
	var lastErr error
	for time.Now().Before(deadline) {
		var out struct {
			OK       bool         `json:"ok"`
			Manifest BootManifest `json:"manifest"`
			Error    string       `json:"error"`
		}
		err := inst.call(ctx, map[string]any{
			"op":       "boot",
			"rpc_url":  m.hostRPCURL,
			"site_url": m.engine.Cfg.SiteURL,
			"home_url": m.engine.Cfg.HomeURL,
			"options":  m.engine.Options.Snapshot(),
		}, &out)
		if err == nil && out.OK {
			inst.mu.Lock()
			inst.bootManifest = out.Manifest
			inst.bootMs = time.Since(t0).Milliseconds()
			inst.warmReady = true
			inst.mu.Unlock()
			return inst, nil
		}
		lastErr = err
		if err == nil && out.Error != "" {
			lastErr = fmt.Errorf("worker error: %s", out.Error)
		}
		time.Sleep(100 * time.Millisecond)
	}
	m.unmapToken(token)
	inst.close()
	return nil, fmt.Errorf("boot timeout for %s: %w (stderr: %s)", man.Slug, lastErr, stderrBuf.String())
}

func (m *SandboxManager) unmapToken(tok string) {
	m.mu.Lock()
	delete(m.byToken, tok)
	m.mu.Unlock()
}

func (m *SandboxManager) registerInstanceLocked(inst *SliceInstance) {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := inst.Manifest.Kind + ":" + inst.Manifest.Slug
	m.instances[key] = inst
	m.bySlug[inst.Manifest.Slug] = inst
	m.byToken[inst.token] = inst
}

// rebuildRoutingAndPrewarm updates global shortcode/REST/hook/function routing maps across all live sandboxes,
// syncs GoPress Engine registries, and sends a parallel `warm` pass to bake cross-sandbox stubs into checkpoints.
func (m *SandboxManager) rebuildRoutingAndPrewarm(ctx context.Context) {
	m.mu.Lock()
	m.shortcodeOwner = make(map[string]*SliceInstance)
	m.restOwner = make(map[string]*SliceInstance)
	m.hookByCB = make(map[string]*SliceInstance)
	m.hooksByTag = make(map[string][]hookRoute)
	m.fnOwner = make(map[string]*SliceInstance)

	fnSet := map[string]bool{}
	classSet := map[string]bool{}
	hookSet := map[string]bool{}
	scSet := map[string]bool{}
	var allInsts []*SliceInstance
	for _, inst := range m.instances {
		allInsts = append(allInsts, inst)
	}
	sort.Slice(allInsts, func(i, j int) bool { return allInsts[i].Manifest.Slug < allInsts[j].Manifest.Slug })

	for _, inst := range allInsts {
		bm := inst.bootManifest
		for _, h := range bm.Hooks {
			m.hookByCB[h.ID] = inst
			if isCrossSandboxHook(h.Tag) {
				m.hooksByTag[h.Tag] = append(m.hooksByTag[h.Tag], hookRoute{
					moduleSlug: inst.Manifest.Slug,
					callbackID: h.ID,
					priority:   h.Priority,
				})
				hookSet[h.Tag] = true
			}
			// Only register request-phase hooks on Engine.BaseHooks (boot hooks already baked into Slice.checkpoint!)
			if !isBootOnlyHook(h.Tag) {
				m.engine.BaseHooks.AddExternalFilter(h.Tag, h.Source, h.ID, h.Priority, h.AcceptedArgs)
			}
		}
		for _, scTag := range bm.Shortcodes {
			tag := scTag
			m.shortcodeOwner[tag] = inst
			scSet[tag] = true
			m.engine.Shortcodes.Add(tag, func(ctx context.Context, atts map[string]string, inner string, t string) (string, error) {
				return m.InvokeShortcode(ctx, t, atts, inner)
			})
		}
		for _, rr := range bm.RestRoutes {
			cbID := rr.CallbackID
			m.restOwner[cbID] = inst
			_ = m.engine.REST.RegisterRoute(rr.Namespace, rr.Route, rr.Methods, func(ctx context.Context, req *rest.Request) (*rest.Response, error) {
				return m.InvokeREST(ctx, cbID, req)
			})
		}
		if inst.Manifest.Kind == "plugin" {
			for _, fn := range bm.ExportedFunctions {
				lower := strings.ToLower(fn)
				if lower != "" {
					m.fnOwner[lower] = inst
					fnSet[lower] = true
				}
			}
			for _, cls := range bm.ExportedClasses {
				lower := strings.ToLower(cls)
				if lower != "" {
					classSet[lower] = true
				}
			}
		}
	}
	for tag := range m.hooksByTag {
		sort.Slice(m.hooksByTag[tag], func(i, j int) bool {
			return m.hooksByTag[tag][i].priority < m.hooksByTag[tag][j].priority
		})
	}
	m.allRemoteFns = make([]string, 0, len(fnSet))
	for fn := range fnSet {
		m.allRemoteFns = append(m.allRemoteFns, fn)
	}
	sort.Strings(m.allRemoteFns)

	m.allRemoteClasses = make([]string, 0, len(classSet))
	for cls := range classSet {
		m.allRemoteClasses = append(m.allRemoteClasses, cls)
	}
	sort.Strings(m.allRemoteClasses)

	m.allShortcodes = make([]string, 0, len(scSet))
	for sc := range scSet {
		m.allShortcodes = append(m.allShortcodes, sc)
	}
	sort.Strings(m.allShortcodes)

	m.allRemoteHooks = make([]string, 0, len(hookSet))
	for tag := range hookSet {
		m.allRemoteHooks = append(m.allRemoteHooks, tag)
	}
	sort.Strings(m.allRemoteHooks)
	remoteFns := append([]string{}, m.allRemoteFns...)
	remoteClasses := append([]string{}, m.allRemoteClasses...)
	remoteShortcodes := append([]string{}, m.allShortcodes...)
	remoteHooks := append([]string{}, m.allRemoteHooks...)
	m.mu.Unlock()

	// Parallel warm pass: bake cross-sandbox remote_fns + remote_classes + remote_shortcodes + remote_hooks into Slice.checkpoint()
	var wg sync.WaitGroup
	for _, inst := range allInsts {
		target := inst
		wg.Add(1)
		go func() {
			defer wg.Done()
			var otherHooks []string
			m.mu.RLock()
			for _, tag := range remoteHooks {
				for _, hr := range m.hooksByTag[tag] {
					if hr.moduleSlug != target.Manifest.Slug {
						otherHooks = append(otherHooks, tag)
						break
					}
				}
			}
			m.mu.RUnlock()

			var out map[string]any
			_ = target.call(ctx, map[string]any{
				"op":                "warm",
				"rpc_url":           m.hostRPCURL,
				"site_url":          m.engine.Cfg.SiteURL,
				"home_url":          m.engine.Cfg.HomeURL,
				"options":           m.engine.Options.Snapshot(),
				"remote_fns":        remoteFns,
				"remote_classes":    remoteClasses,
				"remote_shortcodes": remoteShortcodes,
				"remote_hooks":      otherHooks,
			}, &out)
		}()
	}
	wg.Wait()
}

// HotSwapModule spawns & pre-warms a newly packed (or updated) plugin/theme .cas sandbox,
// atomically swaps it into the live pool with zero downtime, and shuts down the old process.
func (m *SandboxManager) HotSwapModule(ctx context.Context, moduleDir string) (*SandboxTelemetry, error) {
	man, err := LoadModuleManifest(moduleDir)
	if err != nil {
		return nil, err
	}
	newInst, err := m.spawnAndBoot(ctx, man)
	if err != nil {
		return nil, err
	}

	key := man.Kind + ":" + man.Slug
	m.mu.Lock()
	oldInst := m.instances[key]
	m.instances[key] = newInst
	m.bySlug[man.Slug] = newInst
	m.byToken[newInst.token] = newInst
	if man.Kind == "theme" {
		m.activeTheme = man.Slug
	}
	m.mu.Unlock()

	m.rebuildRoutingAndPrewarm(ctx)

	if oldInst != nil && oldInst != newInst {
		m.unmapToken(oldInst.token)
		go oldInst.close()
	}

	tel := newInst.telemetry(true)
	return &tel, nil
}

// DeactivateModule cleanly unregisters and shuts down a plugin sandbox without restarting GoPress.
func (m *SandboxManager) DeactivateModule(ctx context.Context, kind, slug string) {
	key := kind + ":" + slug
	m.mu.Lock()
	oldInst := m.instances[key]
	delete(m.instances, key)
	delete(m.bySlug, slug)
	if oldInst != nil {
		delete(m.byToken, oldInst.token)
	}
	m.mu.Unlock()

	if oldInst != nil {
		m.rebuildRoutingAndPrewarm(ctx)
		go oldInst.close()
	}
}

// ListSandboxes returns live telemetry for every discovered plugin & theme module (warm + stopped).
func (m *SandboxManager) ListSandboxes() []SandboxTelemetry {
	plugins, themes := DiscoverModules(m.bundleDir)
	all := append(plugins, themes...)

	m.mu.RLock()
	defer m.mu.RUnlock()

	out := make([]SandboxTelemetry, 0, len(all))
	for _, man := range all {
		key := man.Kind + ":" + man.Slug
		if inst, ok := m.instances[key]; ok {
			out = append(out, inst.telemetry(true))
		} else {
			out = append(out, SandboxTelemetry{
				Slug:      man.Slug,
				Kind:      man.Kind,
				Name:      man.Name,
				Version:   man.Version,
				EntryFile: man.EntryFile,
				Status:    "stopped",
				Active:    false,
				WarmReady: false,
				CASBytes:  man.CASBytes,
				CASSHA256: man.CASSHA256,
				TSFiles:   man.TSFiles,
				OCap:      man.OCap,
			})
		}
	}
	return out
}

// Close shuts down every live SliceVM sandbox process and the shared Host RPC server.
func (m *SandboxManager) Close() error {
	m.mu.Lock()
	insts := make([]*SliceInstance, 0, len(m.instances))
	for _, inst := range m.instances {
		insts = append(insts, inst)
	}
	m.instances = make(map[string]*SliceInstance)
	m.mu.Unlock()

	var wg sync.WaitGroup
	for _, inst := range insts {
		target := inst
		wg.Add(1)
		go func() {
			defer wg.Done()
			target.close()
		}()
	}
	wg.Wait()

	if m.hostSrv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = m.hostSrv.Shutdown(ctx)
	}
	return nil
}

// --- Per-Sandbox OCap Authenticated Host RPC Handler ---

func (m *SandboxManager) handleHostRPC(w http.ResponseWriter, r *http.Request) {
	gotTok := r.Header.Get("X-GoPress-Token")
	m.mu.RLock()
	caller := m.byToken[gotTok]
	m.mu.RUnlock()
	if caller == nil || !security.ConstantTimeEqual(gotTok, caller.token) {
		http.Error(w, `{"ok":false,"error":"unauthorized sandbox token"}`, http.StatusUnauthorized)
		return
	}

	var req lifecycle.HostCallRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&req); err != nil {
		http.Error(w, `{"ok":false,"error":"bad json"}`, http.StatusBadRequest)
		return
	}

	// Enforce per-module OCap Host RPC capability guards!
	if req.Op == "wp_mail" && !caller.Manifest.OCap.AllowMail {
		writeJSON(w, lifecycle.HostCallResponse{OK: false, Error: "ocap denied: module lacks allow_mail capability"})
		return
	}
	if (req.Op == "update_option" || req.Op == "update_post_meta") && !caller.Manifest.OCap.AllowDBWrite {
		writeJSON(w, lifecycle.HostCallResponse{OK: false, Error: "ocap denied: module lacks allow_db_write capability"})
		return
	}

	// Cross-sandbox interop ops handled directly by SandboxManager!
	switch req.Op {
	case "invoke_remote_shortcode":
		tag := fmt.Sprint(req.Params["tag"])
		inner := ""
		if v, ok := req.Params["inner"]; ok && v != nil {
			inner = fmt.Sprint(v)
		}
		atts := map[string]string{}
		if rawAtts, ok := req.Params["atts"].(map[string]any); ok {
			for k, v := range rawAtts {
				atts[k] = fmt.Sprint(v)
			}
		}
		html, err := m.InvokeShortcode(r.Context(), tag, atts, inner)
		if err != nil {
			writeJSON(w, lifecycle.HostCallResponse{OK: false, Error: err.Error()})
			return
		}
		writeJSON(w, lifecycle.HostCallResponse{OK: true, Data: html})
		return

	case "invoke_remote_fn":
		fnName := strings.ToLower(fmt.Sprint(req.Params["fn"]))
		args, _ := req.Params["args"].([]any)
		var postID int64
		if f, ok := req.Params["post_id"].(float64); ok {
			postID = int64(f)
		}
		val, output, err := m.InvokeRemoteFn(r.Context(), fnName, args, postID)
		if err != nil {
			writeJSON(w, lifecycle.HostCallResponse{OK: false, Error: err.Error()})
			return
		}
		writeJSON(w, lifecycle.HostCallResponse{OK: true, Data: map[string]any{"value": val, "output": output}})
		return

	case "apply_remote_filters":
		tag := fmt.Sprint(req.Params["tag"])
		val := req.Params["value"]
		args, _ := req.Params["args"].([]any)
		callerSlug := caller.Manifest.Slug
		outVal := m.applyRemoteFilters(r.Context(), tag, val, args, callerSlug)
		writeJSON(w, lifecycle.HostCallResponse{OK: true, Data: map[string]any{"value": outVal}})
		return

	case "do_remote_action":
		tag := fmt.Sprint(req.Params["tag"])
		args, _ := req.Params["args"].([]any)
		callerSlug := caller.Manifest.Slug
		outHTML := m.doRemoteAction(r.Context(), tag, args, callerSlug)
		writeJSON(w, lifecycle.HostCallResponse{OK: true, Data: map[string]any{"output": outHTML}})
		return
	}

	// Standard WordPress Core Host RPC
	resp := m.engine.HandleHostCall(r.Context(), req)
	writeJSON(w, resp)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// InvokeRemoteFn routes a cross-sandbox PHP function call (e.g. get_field) to its warm owning plugin sandbox.
func (m *SandboxManager) InvokeRemoteFn(ctx context.Context, fnName string, args []any, postID int64) (any, string, error) {
	m.mu.RLock()
	target := m.fnOwner[strings.ToLower(fnName)]
	m.mu.RUnlock()
	if target == nil {
		return nil, "", fmt.Errorf("remote fn %q not found", fnName)
	}
	payload := map[string]any{
		"op":       "invoke_fn",
		"rpc_url":  m.hostRPCURL,
		"site_url": m.engine.Cfg.SiteURL,
		"home_url": m.engine.Cfg.HomeURL,
		"fn":       fnName,
		"args":     args,
		"options":  m.engine.Options.Snapshot(),
	}
	if postID > 0 {
		if p, err := m.engine.Repo.GetPost(ctx, postID); err == nil && p != nil {
			payload["query"] = map[string]any{"Posts": []any{p}}
		}
	}
	var out struct {
		OK     bool   `json:"ok"`
		Value  any    `json:"value"`
		Output string `json:"output"`
		Error  string `json:"error"`
	}
	if err := target.call(ctx, payload, &out); err != nil {
		return nil, "", err
	}
	if !out.OK {
		return nil, "", fmt.Errorf("remote fn %s: %s", fnName, out.Error)
	}
	return out.Value, out.Output, nil
}

func (m *SandboxManager) applyRemoteFilters(ctx context.Context, tag string, val any, args []any, excludeSlug string) any {
	m.mu.RLock()
	routes := append([]hookRoute{}, m.hooksByTag[tag]...)
	m.mu.RUnlock()
	cur := val
	for _, hr := range routes {
		if hr.moduleSlug == excludeSlug {
			continue
		}
		res, err := m.InvokeHook(ctx, tag, hr.callbackID, cur, args)
		if err == nil && res != nil {
			cur = res
		}
	}
	return cur
}

func (m *SandboxManager) doRemoteAction(ctx context.Context, tag string, args []any, excludeSlug string) string {
	m.mu.RLock()
	routes := append([]hookRoute{}, m.hooksByTag[tag]...)
	m.mu.RUnlock()
	var buf strings.Builder
	for _, hr := range routes {
		if hr.moduleSlug == excludeSlug {
			continue
		}
		m.mu.RLock()
		inst := m.hookByCB[hr.callbackID]
		m.mu.RUnlock()
		if inst == nil {
			continue
		}
		var out struct {
			OK     bool   `json:"ok"`
			Output string `json:"output"`
		}
		_ = inst.call(ctx, map[string]any{
			"op":          "invoke_hook",
			"rpc_url":     m.hostRPCURL,
			"site_url":    m.engine.Cfg.SiteURL,
			"home_url":    m.engine.Cfg.HomeURL,
			"hook":        tag,
			"callback_id": hr.callbackID,
			"value":       nil,
			"args":        args,
			"options":     m.engine.Options.Snapshot(),
		}, &out)
		if out.OK && out.Output != "" {
			buf.WriteString(out.Output)
		}
	}
	return buf.String()
}

// --- lifecycle.RuntimeBridge Implementation ---

func (m *SandboxManager) InvokeHook(ctx context.Context, hookName, callbackID string, value any, args []any) (any, error) {
	m.mu.RLock()
	inst := m.hookByCB[callbackID]
	m.mu.RUnlock()
	if inst == nil {
		return value, nil
	}
	var out struct {
		OK    bool   `json:"ok"`
		Value any    `json:"value"`
		Error string `json:"error"`
	}
	err := inst.call(ctx, map[string]any{
		"op":          "invoke_hook",
		"rpc_url":     m.hostRPCURL,
		"site_url":    m.engine.Cfg.SiteURL,
		"home_url":    m.engine.Cfg.HomeURL,
		"hook":        hookName,
		"callback_id": callbackID,
		"value":       value,
		"args":        args,
		"options":     m.engine.Options.Snapshot(),
	}, &out)
	if err != nil {
		return value, err
	}
	if !out.OK {
		return value, fmt.Errorf("sandbox hook %s: %s", hookName, out.Error)
	}
	return out.Value, nil
}

func (m *SandboxManager) RenderTemplate(ctx context.Context, req lifecycle.TemplateExecRequest) (string, error) {
	m.mu.RLock()
	slug := req.ThemeSlug
	if slug == "" {
		slug = m.activeTheme
	}
	inst := m.instances["theme:"+slug]
	if inst == nil {
		inst = m.instances["theme:"+m.activeTheme]
	}
	remoteFns := append([]string{}, m.allRemoteFns...)
	remoteClasses := append([]string{}, m.allRemoteClasses...)
	remoteShortcodes := append([]string{}, m.allShortcodes...)
	var otherHooks []string
	if inst != nil {
		for _, tag := range m.allRemoteHooks {
			for _, hr := range m.hooksByTag[tag] {
				if hr.moduleSlug != inst.Manifest.Slug {
					otherHooks = append(otherHooks, tag)
					break
				}
			}
		}
	}
	m.mu.RUnlock()

	if inst == nil {
		return "", fmt.Errorf("no warm theme sandbox for %q", slug)
	}

	var out struct {
		OK    bool   `json:"ok"`
		HTML  string `json:"html"`
		Error string `json:"error"`
		Stack string `json:"stack"`
	}
	err := inst.call(ctx, map[string]any{
		"op":                "render_template",
		"rpc_url":           m.hostRPCURL,
		"site_url":          m.engine.Cfg.SiteURL,
		"home_url":          m.engine.Cfg.HomeURL,
		"template_rel":      req.TemplateRel,
		"theme_slug":        slug,
		"method":            req.Method,
		"url":               req.URL,
		"query":             req.Query,
		"user":              req.User,
		"options":           req.Options,
		"get":               req.GetParams,
		"post":              req.PostParams,
		"remote_fns":        remoteFns,
		"remote_classes":    remoteClasses,
		"remote_shortcodes": remoteShortcodes,
		"remote_hooks":      otherHooks,
	}, &out)
	if err != nil {
		return "", err
	}
	if !out.OK {
		return "", fmt.Errorf("theme sandbox %s (%s): %s\n%s", slug, req.TemplateRel, out.Error, out.Stack)
	}
	return out.HTML, nil
}

func (m *SandboxManager) InvokeShortcode(ctx context.Context, tag string, atts map[string]string, inner string) (string, error) {
	m.mu.RLock()
	inst := m.shortcodeOwner[tag]
	var otherHooks []string
	if inst != nil {
		for _, htag := range m.allRemoteHooks {
			for _, hr := range m.hooksByTag[htag] {
				if hr.moduleSlug != inst.Manifest.Slug {
					otherHooks = append(otherHooks, htag)
					break
				}
			}
		}
	}
	m.mu.RUnlock()
	if inst == nil {
		return "", nil
	}
	var out struct {
		OK    bool   `json:"ok"`
		HTML  string `json:"html"`
		Error string `json:"error"`
	}
	err := inst.call(ctx, map[string]any{
		"op":           "invoke_shortcode",
		"rpc_url":      m.hostRPCURL,
		"site_url":     m.engine.Cfg.SiteURL,
		"home_url":     m.engine.Cfg.HomeURL,
		"tag":          tag,
		"atts":         atts,
		"inner":        inner,
		"options":      m.engine.Options.Snapshot(),
		"remote_hooks": otherHooks,
	}, &out)
	if err != nil {
		return "", err
	}
	if !out.OK {
		return "", fmt.Errorf("shortcode[%s] %s: %s", inst.Manifest.Slug, tag, out.Error)
	}
	return out.HTML, nil
}

func (m *SandboxManager) InvokeREST(ctx context.Context, callbackID string, req *rest.Request) (*rest.Response, error) {
	m.mu.RLock()
	inst := m.restOwner[callbackID]
	m.mu.RUnlock()
	if inst == nil {
		return &rest.Response{Status: 404, Data: map[string]any{"error": "sandbox rest handler not active"}}, nil
	}
	var out struct {
		OK     bool   `json:"ok"`
		Status int    `json:"status"`
		Data   any    `json:"data"`
		Error  string `json:"error"`
	}
	err := inst.call(ctx, map[string]any{
		"op":          "invoke_rest",
		"rpc_url":     m.hostRPCURL,
		"site_url":    m.engine.Cfg.SiteURL,
		"home_url":    m.engine.Cfg.HomeURL,
		"callback_id": callbackID,
		"request":     req,
		"options":     m.engine.Options.Snapshot(),
	}, &out)
	if err != nil {
		return nil, err
	}
	if !out.OK {
		return &rest.Response{Status: 500, Data: map[string]any{"error": out.Error}}, nil
	}
	st := out.Status
	if st == 0 {
		st = 200
	}
	return &rest.Response{Status: st, Data: out.Data}, nil
}

// InvokeAdminNotices fans out admin_notices across all warm plugin sandboxes IN PARALLEL.
func (m *SandboxManager) InvokeAdminNotices(ctx context.Context) (string, error) {
	m.mu.RLock()
	var plugins []*SliceInstance
	for _, inst := range m.instances {
		if inst.Manifest.Kind == "plugin" {
			plugins = append(plugins, inst)
		}
	}
	m.mu.RUnlock()
	sort.Slice(plugins, func(i, j int) bool { return plugins[i].Manifest.Slug < plugins[j].Manifest.Slug })

	results := make([]string, len(plugins))
	var wg sync.WaitGroup
	for i, inst := range plugins {
		idx := i
		target := inst
		wg.Add(1)
		go func() {
			defer wg.Done()
			var out struct {
				OK   bool   `json:"ok"`
				HTML string `json:"html"`
			}
			_ = target.call(ctx, map[string]any{
				"op":       "invoke_admin_notices",
				"rpc_url":  m.hostRPCURL,
				"site_url": m.engine.Cfg.SiteURL,
				"home_url": m.engine.Cfg.HomeURL,
				"is_admin": true,
				"options":  m.engine.Options.Snapshot(),
			}, &out)
			if out.OK {
				results[idx] = out.HTML
			}
		}()
	}
	wg.Wait()
	return strings.Join(results, "\n"), nil
}

func (m *SandboxManager) InvokeAdminPage(ctx context.Context, pageSlug string) (string, error) {
	m.mu.RLock()
	var plugins []*SliceInstance
	for _, inst := range m.instances {
		if inst.Manifest.Kind == "plugin" {
			plugins = append(plugins, inst)
		}
	}
	m.mu.RUnlock()

	for _, inst := range plugins {
		var out struct {
			OK   bool   `json:"ok"`
			HTML string `json:"html"`
		}
		_ = inst.call(ctx, map[string]any{
			"op":        "invoke_admin_page",
			"rpc_url":   m.hostRPCURL,
			"site_url":  m.engine.Cfg.SiteURL,
			"home_url":  m.engine.Cfg.HomeURL,
			"is_admin":  true,
			"page_slug": pageSlug,
			"options":   m.engine.Options.Snapshot(),
		}, &out)
		if out.OK && strings.TrimSpace(out.HTML) != "" {
			return out.HTML, nil
		}
	}
	return "", nil
}

func (m *SandboxManager) Stats() map[string]any {
	sandboxes := m.ListSandboxes()
	warmCount := 0
	var totalCalls, latestUs, latestFuel int64
	var totalCASBytes int64
	for _, s := range sandboxes {
		totalCASBytes += s.CASBytes
		if s.WarmReady {
			warmCount++
			totalCalls += s.TotalCalls
			if s.LastIsolateUs > 0 {
				latestUs = s.LastIsolateUs
				latestFuel = s.LastFuelUsed
			}
		}
	}
	return map[string]any{
		"runtime":          "SliceVM v0.15.5 (Per-Module Warm .cas Pool)",
		"mode":             "per-module-warm-pool",
		"warm_sandboxes":   warmCount,
		"total_modules":    len(sandboxes),
		"total_cas_mb":     fmt.Sprintf("%.1f MB", float64(totalCASBytes)/(1024*1024)),
		"last_isolate_us":  latestUs,
		"last_fuel_used":   latestFuel,
		"total_rpc_calls":  totalCalls,
		"sandboxes":        sandboxes,
	}
}
