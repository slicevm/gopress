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
	// Parse GOPRESS_SANDBOX_AUTOSCALE_MAX="4" (opt-in dynamic burst scaling for busy plugins)
	if raw := strings.TrimSpace(os.Getenv("GOPRESS_SANDBOX_AUTOSCALE_MAX")); raw != "" && man != nil && man.Kind == "plugin" {
		if n, err := strconv.Atoi(raw); err == nil && n > maxR {
			maxR = n
		}
	}
	if maxR < minR {
		maxR = minR
	}
	idleTTL := 5 * time.Minute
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

	mu        sync.Mutex
	replicas  []*SliceInstance
	affinity  map[string]*SliceInstance // req_id -> pinned replica for request lifetime
	rrCursor  uint64
	scalingUp bool
	closed    bool
	stopCh    chan struct{}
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

// Pick selects the target replica for reqID:
//  1. Fast-path: single-replica non-autoscaling pool returns replicas[0] with zero map overhead.
//  2. Existing req_id affinity returns the exact pinned replica (preserving PHP request heap).
//  3. Otherwise selects an idle replica first, or the least-loaded replica (triggering async scale-up if all are busy).
func (p *SandboxPool) Pick(reqID string) *SliceInstance {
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

	// Prefer any currently idle replica (round-robin start to spread load evenly)
	n := len(p.replicas)
	start := int(atomic.AddUint64(&p.rrCursor, 1) % uint64(n))
	var chosen *SliceInstance
	bestLoad := int(^uint(0) >> 1)
	allBusy := true
	for i := 0; i < n; i++ {
		cand := p.replicas[(start+i)%n]
		load := cand.pendingLoad()
		if load == 0 {
			chosen = cand
			allBusy = false
			break
		}
		if load < bestLoad {
			bestLoad = load
			chosen = cand
		}
	}
	if chosen == nil {
		chosen = p.replicas[0]
	}

	// Trigger async burst scale-up if all replicas are busy and headroom remains
	if allBusy && len(p.replicas) < p.cfg.MaxReplicas && !p.scalingUp && !p.closed && p.spawnFn != nil {
		p.scalingUp = true
		go p.scaleUpAsync()
	}

	if reqID != "" {
		// Bound map size defensively in case a synthetic caller omits ReleaseRequest
		if len(p.affinity) > 4096 {
			p.affinity = make(map[string]*SliceInstance)
		}
		p.affinity[reqID] = chosen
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
	delete(p.affinity, reqID)
	p.mu.Unlock()
}

func (p *SandboxPool) scaleUpAsync() {
	defer func() {
		p.mu.Lock()
		p.scalingUp = false
		p.mu.Unlock()
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	inst, err := p.spawnFn(ctx)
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
		idleDur := now.Sub(time.Unix(0, lastNs))
		if lastNs > 0 && idleDur >= p.cfg.IdleTTL && rep.pendingLoad() == 0 && !p.isPinnedLocked(rep) {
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
