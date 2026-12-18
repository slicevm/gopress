package runtime

import (
	"context"
	"log"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// ReplicaConfig holds static and dynamic auto-scaling bounds for a module's SandboxPool.
type ReplicaConfig struct {
	MinReplicas int
	MaxReplicas int
	IdleTTL     time.Duration
}

// ResolveReplicaConfig computes (min, max, idleTTL) for a module from manifest defaults and
// optional environment variables (GOPRESS_SANDBOX_REPLICAS, GOPRESS_SANDBOX_AUTOSCALE_MAX, GOPRESS_SANDBOX_IDLE_TTL).
// 100% general — zero plugin-specific hardcoding.
func ResolveReplicaConfig(man *ModuleManifest) ReplicaConfig {
	minR := 1
	maxR := 1
	if man != nil {
		if man.OCap.Replicas > 1 {
			minR = man.OCap.Replicas
		}
		if man.OCap.MaxReplicas > maxR {
			maxR = man.OCap.MaxReplicas
		}
		// General demand-driven burst autoscale default for active themes and large plugins (>=500 files):
		// keeps MinReplicas=1 (zero extra idle RAM or boot latency) and scales up to 4 warm replicas on
		// parallel SSR/REST/editor bursts — preventing cross-sandbox AB-BA deadlocks between theme & plugins
		// and automatically reaping idle burst replicas after IdleTTL.
		if (man.Kind == "theme" || (man.Kind == "plugin" && man.TSFiles >= 500)) && man.OCap.MaxReplicas == 0 && maxR <= 1 {
			maxR = 4
		}
	}
	// Parse GOPRESS_SANDBOX_REPLICAS="slug=2,other=3" or "*=2"
	if raw := strings.TrimSpace(os.Getenv("GOPRESS_SANDBOX_REPLICAS")); raw != "" && man != nil {
		for _, part := range strings.Split(raw, ",") {
			kv := strings.SplitN(strings.TrimSpace(part), "=", 2)
			if len(kv) != 2 {
				continue
			}
			key := strings.TrimSpace(kv[0])
			n, err := strconv.Atoi(strings.TrimSpace(kv[1]))
			if err != nil || n < 1 {
				continue
			}
			if key == "*" || key == man.Slug || key == man.Kind+":"+man.Slug {
				minR = n
			}
		}
	}
	// Parse GOPRESS_SANDBOX_AUTOSCALE_MAX="4" (override dynamic burst ceiling; set "1" to disable)
	if raw := strings.TrimSpace(os.Getenv("GOPRESS_SANDBOX_AUTOSCALE_MAX")); raw != "" && man != nil && (man.Kind == "plugin" || man.Kind == "theme") {
		if n, err := strconv.Atoi(raw); err == nil && n >= 1 {
			maxR = n
		}
	}
	if maxR < minR {
		maxR = minR
	}
	idleTTL := 45 * time.Second
	if raw := strings.TrimSpace(os.Getenv("GOPRESS_SANDBOX_IDLE_TTL")); raw != "" {
		if d, err := time.ParseDuration(raw); err == nil && d >= 10*time.Second {
			idleTTL = d
		}
	}
	return ReplicaConfig{MinReplicas: minR, MaxReplicas: maxR, IdleTTL: idleTTL}
}

// SandboxPool manages 1..N warm, isolated SliceVM replicas for a single WordPress plugin or theme,
// providing strict per-req_id replica affinity (so multi-RPC PHP requests stay on the same warm heap)
// and optional demand-driven burst auto-scaling under concurrent uncached traffic.
type SandboxPool struct {
	manifest *ModuleManifest
	cfg      ReplicaConfig
	spawnFn  func(ctx context.Context) (*SliceInstance, error)
	onRemove func(inst *SliceInstance)

	mu           sync.Mutex
	waitCond     *sync.Cond
	waiterCount  atomic.Int32
	replicas     []*SliceInstance
	affinity     map[string]*SliceInstance // req_id -> pinned replica for request lifetime
	scalingCount int
	closed       bool
	stopCh       chan struct{}
}

func newSandboxPool(man *ModuleManifest, cfg ReplicaConfig, primary *SliceInstance, spawnFn func(ctx context.Context) (*SliceInstance, error), onRemove func(*SliceInstance)) *SandboxPool {
	p := &SandboxPool{
		manifest: man,
		cfg:      cfg,
		spawnFn:  spawnFn,
		onRemove: onRemove,
		replicas: []*SliceInstance{primary},
		affinity: make(map[string]*SliceInstance),
		stopCh:   make(chan struct{}),
	}
	p.waitCond = sync.NewCond(&p.mu)
	primary.pool = p
	if cfg.MaxReplicas > cfg.MinReplicas {
		go p.reapIdleLoop()
	}
	return p
}

// AddReplica appends an already-booted warm replica to the pool.
func (p *SandboxPool) AddReplica(inst *SliceInstance) {
	if inst == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		go inst.close()
		return
	}
	inst.pool = p
	p.replicas = append(p.replicas, inst)
}

// Replicas returns a snapshot slice of all currently warm replicas in the pool.
func (p *SandboxPool) Replicas() []*SliceInstance {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]*SliceInstance, len(p.replicas))
	copy(out, p.replicas)
	return out
}

// Pick selects the target replica for reqID.
func (p *SandboxPool) Pick(reqID string) *SliceInstance {
	return p.PickCtx(context.Background(), reqID)
}

// PickCtx selects the target replica for reqID:
//  1. Fast-path: single-replica non-autoscaling pool returns replicas[0] with zero map overhead.
//  2. Existing req_id affinity returns the exact pinned replica (preserving PHP request heap).
//  3. Selects an idle replica immediately when available.
//  4. If all replicas are busy AND autoscaling headroom remains (len < MaxReplicas), triggers scale-up
//     and waits briefly for either an existing replica to go idle or the new replica to join, avoiding
//     pinning onto a busy replica and triggering cross-sandbox AB-BA deadlocks during cold bursts.
func (p *SandboxPool) PickCtx(ctx context.Context, reqID string) *SliceInstance {
	p.mu.Lock()
	if len(p.replicas) == 0 {
		p.mu.Unlock()
		return nil
	}
	if len(p.replicas) == 1 && p.cfg.MaxReplicas <= 1 {
		inst := p.replicas[0]
		p.mu.Unlock()
		return inst
	}
	if reqID != "" {
		if pinned, ok := p.affinity[reqID]; ok && pinned != nil {
			p.mu.Unlock()
			return pinned
		}
	}

	var stopWatch func() bool
	if ctx != nil && ctx.Done() != nil && p.waitCond != nil {
		stopWatch = context.AfterFunc(ctx, func() {
			p.mu.Lock()
			p.waitCond.Broadcast()
			p.mu.Unlock()
		})
		defer stopWatch()
	}

	var chosen *SliceInstance
	waitDeadline := time.Now().Add(750 * time.Millisecond)
	var timer *time.Timer
	for {
		n := len(p.replicas)
		chosen = nil
		bestLoad := int(^uint(0) >> 1)
		allPinnedOrBusy := true
		allActivelyBusy := true
		for i := 0; i < n; i++ {
			cand := p.replicas[i]
			load := cand.pendingLoad()
			if cand.activeSlotLoad() == 0 {
				allActivelyBusy = false
			}
			if load == 0 {
				chosen = cand
				allPinnedOrBusy = false
				break
			}
			if load < bestLoad {
				bestLoad = load
				chosen = cand
			}
		}
		if chosen == nil && n > 0 {
			chosen = p.replicas[0]
		}

		// Trigger bounded parallel background burst scale-up (at most 2 concurrent spawns per pool so
		// heavy plugins never saturate CPU cores booting 3+ isolates at once).
		if allPinnedOrBusy && p.scalingCount < 2 && n+p.scalingCount < p.cfg.MaxReplicas && !p.closed && p.spawnFn != nil {
			p.scalingCount++
			go p.scaleUpOne()
		}
		if allPinnedOrBusy && n < p.cfg.MaxReplicas && !p.closed && p.spawnFn != nil {
			// Only wait briefly (<=750ms) when every existing replica is actively executing a live RPC,
			// so fast modules (~300ms) resolve AB-BA bursts on the fresh replica while heavy modules
			// (~6s boot like WooCommerce) never stall callers past Slice.fetchSync's 5s timeout.
			rem := time.Until(waitDeadline)
			if allActivelyBusy && rem > 0 && p.waitCond != nil && (ctx == nil || ctx.Err() == nil) {
				if timer == nil {
					timer = time.AfterFunc(rem, func() {
						p.mu.Lock()
						p.waitCond.Broadcast()
						p.mu.Unlock()
					})
				}
				p.waiterCount.Add(1)
				p.waitCond.Wait()
				p.waiterCount.Add(-1)
				if p.closed || (ctx != nil && ctx.Err() != nil) || time.Now().After(waitDeadline) {
					break
				}
				continue
			}
		}
		break
	}
	if timer != nil {
		timer.Stop()
	}

	if reqID != "" && chosen != nil {
		// Bound map size defensively in case a synthetic caller omits ReleaseRequest
		if len(p.affinity) > 4096 {
			for _, old := range p.affinity {
				if old != nil {
					old.pinnedReqs.Add(-1)
				}
			}
			p.affinity = make(map[string]*SliceInstance)
		}
		p.affinity[reqID] = chosen
		chosen.pinnedReqs.Add(1)
	}
	p.mu.Unlock()
	return chosen
}

// ReleaseRequest clears per-request replica affinity once an HTTP request completes.
func (p *SandboxPool) ReleaseRequest(reqID string) {
	if reqID == "" {
		return
	}
	p.mu.Lock()
	if old, ok := p.affinity[reqID]; ok {
		delete(p.affinity, reqID)
		if old != nil {
			if old.pinnedReqs.Add(-1) < 0 {
				old.pinnedReqs.Store(0)
			}
		}
		if p.waitCond != nil {
			p.waitCond.Broadcast()
		}
	}
	p.mu.Unlock()
}

func (p *SandboxPool) hasWaiters() bool {
	return p != nil && p.waiterCount.Load() > 0
}

func (p *SandboxPool) notifyIdleSlot() {
	if p == nil || p.waitCond == nil {
		return
	}
	p.mu.Lock()
	p.waitCond.Broadcast()
	p.mu.Unlock()
}

func (p *SandboxPool) scaleUpOne() {
	defer func() {
		p.mu.Lock()
		if p.scalingCount > 0 {
			p.scalingCount--
		}
		if p.waitCond != nil {
			p.waitCond.Broadcast()
		}
		p.mu.Unlock()
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	inst, err := p.spawnFn(ctx)
	cancel()
	if err != nil {
		log.Printf("[gopress:pool] autoscale %s failed: %v", p.manifest.Slug, err)
		return
	}
	p.mu.Lock()
	if p.closed || len(p.replicas) >= p.cfg.MaxReplicas {
		p.mu.Unlock()
		if p.onRemove != nil {
			p.onRemove(inst)
		}
		inst.close()
		return
	}
	inst.pool = p
	p.replicas = append(p.replicas, inst)
	if p.waitCond != nil {
		p.waitCond.Broadcast()
	}
	cnt := len(p.replicas)
	p.mu.Unlock()
	log.Printf("[gopress:pool] autoscaled %s:%s -> %d/%d warm replicas (boot=%dms)",
		p.manifest.Kind, p.manifest.Slug, cnt, p.cfg.MaxReplicas, inst.bootMs)
}

func (p *SandboxPool) reapIdleLoop() {
	tick := p.cfg.IdleTTL / 2
	if tick < 15*time.Second {
		tick = 15 * time.Second
	}
	ticker := time.NewTicker(tick)
	defer ticker.Stop()
	for {
		select {
		case <-p.stopCh:
			return
		case <-ticker.C:
			p.reapOnce(time.Now())
		}
	}
}

func (p *SandboxPool) reapOnce(now time.Time) {
	p.mu.Lock()
	if p.closed || len(p.replicas) <= p.cfg.MinReplicas {
		p.mu.Unlock()
		return
	}
	var toClose []*SliceInstance
	kept := make([]*SliceInstance, 0, len(p.replicas))
	kept = append(kept, p.replicas[:p.cfg.MinReplicas]...)
	for _, rep := range p.replicas[p.cfg.MinReplicas:] {
		lastNs := rep.lastUsedNs.Load()
		idleSince := rep.bootedAt
		if lastNs > 0 {
			idleSince = time.Unix(0, lastNs)
		}
		idleDur := now.Sub(idleSince)
		if !idleSince.IsZero() && idleDur >= p.cfg.IdleTTL && rep.pendingLoad() == 0 && !p.isPinnedLocked(rep) {
			toClose = append(toClose, rep)
		} else {
			kept = append(kept, rep)
		}
	}
	p.replicas = kept
	p.mu.Unlock()

	for _, rep := range toClose {
		if p.onRemove != nil {
			p.onRemove(rep)
		}
		rep.close()
		log.Printf("[gopress:pool] scaled down idle burst replica for %s:%s (remaining=%d)",
			p.manifest.Kind, p.manifest.Slug, len(kept))
	}
}

func (p *SandboxPool) isPinnedLocked(target *SliceInstance) bool {
	for _, inst := range p.affinity {
		if inst == target {
			return true
		}
	}
	return false
}

// Counts returns (currentWarmReplicas, maxReplicas).
func (p *SandboxPool) Counts() (int, int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.replicas), p.cfg.MaxReplicas
}

// Close shuts down every replica in the pool and stops the idle reaper.
func (p *SandboxPool) Close() {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.closed = true
	close(p.stopCh)
	if p.waitCond != nil {
		p.waitCond.Broadcast()
	}
	reps := p.replicas
	p.replicas = nil
	p.affinity = make(map[string]*SliceInstance)
	p.mu.Unlock()

	var wg sync.WaitGroup
	for _, rep := range reps {
		target := rep
		wg.Add(1)
		go func() {
			defer wg.Done()
			if p.onRemove != nil {
				p.onRemove(target)
			}
			target.close()
		}()
	}
	wg.Wait()
}
