package runtime

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func newMockReplica(t *testing.T, id string, delay time.Duration, hitCount *atomic.Int64) (*SliceInstance, *httptest.Server) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if delay > 0 {
			time.Sleep(delay)
		}
		if hitCount != nil {
			hitCount.Add(1)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "replica": id})
	}))
	inst := &SliceInstance{
		Manifest:   &ModuleManifest{Slug: "demo", Kind: "plugin"},
		token:      "tok-" + id,
		sliceURL:   srv.URL,
		httpClient: srv.Client(),
		warmReady:  true,
	}
	inst.slotCond = sync.NewCond(&inst.slotMu)
	return inst, srv
}

func TestResolveReplicaConfig(t *testing.T) {
	t.Setenv("GOPRESS_SANDBOX_REPLICAS", "woocommerce=3,acf=2")
	t.Setenv("GOPRESS_SANDBOX_AUTOSCALE_MAX", "4")
	t.Setenv("GOPRESS_SANDBOX_IDLE_TTL", "2m")

	wc := ResolveReplicaConfig(&ModuleManifest{Slug: "woocommerce", Kind: "plugin"})
	if wc.MinReplicas != 3 || wc.MaxReplicas != 4 || wc.IdleTTL != 2*time.Minute {
		t.Fatalf("unexpected wc config: %+v", wc)
	}
	other := ResolveReplicaConfig(&ModuleManifest{Slug: "akismet", Kind: "plugin"})
	if other.MinReplicas != 1 || other.MaxReplicas != 4 {
		t.Fatalf("unexpected akismet config: %+v", other)
	}
	// Active themes also burst-autoscale up to MaxReplicas (preventing cross-sandbox AB-BA deadlocks)
	th := ResolveReplicaConfig(&ModuleManifest{Slug: "twentytwentyone", Kind: "theme"})
	if th.MinReplicas != 1 || th.MaxReplicas != 4 {
		t.Fatalf("unexpected theme config: %+v", th)
	}
}

func TestSandboxPoolAffinityAndParallelDispatch(t *testing.T) {
	var hitsA, hitsB atomic.Int64
	repA, srvA := newMockReplica(t, "A", 80*time.Millisecond, &hitsA)
	defer srvA.Close()
	repB, srvB := newMockReplica(t, "B", 80*time.Millisecond, &hitsB)
	defer srvB.Close()

	pool := newSandboxPool(
		&ModuleManifest{Slug: "demo", Kind: "plugin"},
		ReplicaConfig{MinReplicas: 2, MaxReplicas: 2, IdleTTL: time.Minute},
		repA,
		nil,
		nil,
	)
	defer pool.Close()
	pool.AddReplica(repB)

	// 1. Per-req_id affinity: multiple calls with the same req_id MUST stick to the same replica
	var out1, out2 struct {
		OK      bool   `json:"ok"`
		Replica string `json:"replica"`
	}
	ctx := context.Background()
	if err := repA.call(ctx, map[string]any{"op": "init", "req_id": "req-sticky"}, &out1); err != nil {
		t.Fatalf("call 1: %v", err)
	}
	if err := repA.call(ctx, map[string]any{"op": "rest", "req_id": "req-sticky"}, &out2); err != nil {
		t.Fatalf("call 2: %v", err)
	}
	if out1.Replica == "" || out1.Replica != out2.Replica {
		t.Fatalf("req_id affinity violated: call1=%q call2=%q", out1.Replica, out2.Replica)
	}
	pool.ReleaseRequest("req-sticky")

	// 2. Parallel dispatch: 2 concurrent requests with distinct req_ids execute concurrently across A and B
	hitsA.Store(0)
	hitsB.Store(0)
	t0 := time.Now()
	var wg sync.WaitGroup
	wg.Add(2)
	for _, rid := range []string{"req-p1", "req-p2"} {
		reqID := rid
		go func() {
			defer wg.Done()
			var out map[string]any
			if err := repA.call(ctx, map[string]any{"op": "rest", "req_id": reqID}, &out); err != nil {
				t.Errorf("parallel call %s: %v", reqID, err)
			}
			pool.ReleaseRequest(reqID)
		}()
	}
	wg.Wait()
	elapsed := time.Since(t0)
	if hitsA.Load() != 1 || hitsB.Load() != 1 {
		t.Fatalf("expected 1 hit each across 2 replicas, got A=%d B=%d", hitsA.Load(), hitsB.Load())
	}
	if elapsed > 145*time.Millisecond {
		t.Fatalf("expected parallel execution (~80ms), took %v", elapsed)
	}
}

func TestSandboxPoolAutoScaleUpAndIdleReap(t *testing.T) {
	repA, srvA := newMockReplica(t, "A", 60*time.Millisecond, nil)
	defer srvA.Close()
	var repB *SliceInstance
	var srvB *httptest.Server
	var spawned atomic.Int32

	pool := newSandboxPool(
		&ModuleManifest{Slug: "hot", Kind: "plugin"},
		ReplicaConfig{MinReplicas: 1, MaxReplicas: 2, IdleTTL: 50 * time.Millisecond},
		repA,
		func(_ context.Context) (*SliceInstance, error) {
			spawned.Add(1)
			r, s := newMockReplica(t, "B", 10*time.Millisecond, nil)
			repB, srvB = r, s
			return r, nil
		},
		nil,
	)
	defer func() {
		pool.Close()
		if srvB != nil {
			srvB.Close()
		}
	}()

	// Fire 2 concurrent requests against 1-replica pool -> triggers burst scale-up to 2!
	var wg sync.WaitGroup
	wg.Add(2)
	for _, rid := range []string{"burst-1", "burst-2"} {
		reqID := rid
		go func() {
			defer wg.Done()
			var out map[string]any
			_ = repA.call(context.Background(), map[string]any{"op": "rest", "req_id": reqID}, &out)
			pool.ReleaseRequest(reqID)
		}()
	}
	wg.Wait()

	// Wait briefly for async scale-up goroutine to register replica B
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		cur, _ := pool.Counts()
		if cur == 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	cur, maxR := pool.Counts()
	if cur != 2 || maxR != 2 || spawned.Load() != 1 {
		t.Fatalf("expected autoscale to 2/2 (spawned=1), got %d/%d (spawned=%d)", cur, maxR, spawned.Load())
	}

	// Mark burst replica B as used > IdleTTL ago and run reapOnce -> scales back down to 1!
	repB.lastUsedNs.Store(time.Now().Add(-time.Second).UnixNano())
	pool.reapOnce(time.Now())
	curAfter, _ := pool.Counts()
	if curAfter != 1 {
		t.Fatalf("expected idle burst replica to be reaped back to 1, got %d", curAfter)
	}
}

func TestResolveReplicaConfigLargePluginDefaultAndDisable(t *testing.T) {
	t.Setenv("GOPRESS_SANDBOX_REPLICAS", "")
	t.Setenv("GOPRESS_SANDBOX_AUTOSCALE_MAX", "")

	large := ResolveReplicaConfig(&ModuleManifest{Slug: "big-plugin", Kind: "plugin", TSFiles: 650})
	if large.MinReplicas != 1 || large.MaxReplicas != 4 {
		t.Fatalf("expected large plugin default 1/4, got %+v", large)
	}
	small := ResolveReplicaConfig(&ModuleManifest{Slug: "tiny-plugin", Kind: "plugin", TSFiles: 12})
	if small.MinReplicas != 1 || small.MaxReplicas != 1 {
		t.Fatalf("expected small plugin default 1/1, got %+v", small)
	}

	// Setting GOPRESS_SANDBOX_AUTOSCALE_MAX=1 disables autoscale explicitly
	t.Setenv("GOPRESS_SANDBOX_AUTOSCALE_MAX", "1")
	disabled := ResolveReplicaConfig(&ModuleManifest{Slug: "big-plugin", Kind: "plugin", TSFiles: 650})
	if disabled.MaxReplicas != 1 {
		t.Fatalf("expected GOPRESS_SANDBOX_AUTOSCALE_MAX=1 to disable autoscale, got %+v", disabled)
	}
}

func TestSandboxPoolHotFirstSequential(t *testing.T) {
	var hitsA, hitsB atomic.Int64
	repA, srvA := newMockReplica(t, "A", 5*time.Millisecond, &hitsA)
	defer srvA.Close()
	repB, srvB := newMockReplica(t, "B", 5*time.Millisecond, &hitsB)
	defer srvB.Close()

	pool := newSandboxPool(
		&ModuleManifest{Slug: "hotfirst", Kind: "plugin"},
		ReplicaConfig{MinReplicas: 2, MaxReplicas: 2, IdleTTL: time.Minute},
		repA,
		nil,
		nil,
	)
	defer pool.Close()
	pool.AddReplica(repB)

	// Sequential requests must reuse hot primary replica A instead of warming cold replica B
	for _, rid := range []string{"seq-1", "seq-2", "seq-3"} {
		var out map[string]any
		if err := repA.call(context.Background(), map[string]any{"op": "rest", "req_id": rid}, &out); err != nil {
			t.Fatalf("call %s: %v", rid, err)
		}
		pool.ReleaseRequest(rid)
	}
	if hitsA.Load() != 3 || hitsB.Load() != 0 {
		t.Fatalf("expected hot-first sequential reuse on replica A (3/0), got A=%d B=%d", hitsA.Load(), hitsB.Load())
	}
}

func TestLazyModuleStoreDirSiblings(t *testing.T) {
	archPath := t.TempDir() + "/lazy_mods.bin"
	mods := map[string]string{
		"plugins/demo/widgets/a.php": "return 'a';",
		"plugins/demo/widgets/b.php": "return 'b';",
		"plugins/demo/widgets/c.php": "return 'c';",
		"plugins/demo/other/d.php":   "return 'd';",
	}
	_, sha, err := WriteLazyModuleArchive(archPath, mods)
	if err != nil {
		t.Fatalf("WriteLazyModuleArchive: %v", err)
	}
	store, err := OpenLazyModuleStore(archPath, sha)
	if err != nil {
		t.Fatalf("OpenLazyModuleStore: %v", err)
	}
	defer store.Close()

	sibs := store.DirSiblings("plugins/demo/widgets/a.php", 4096, 10)
	if len(sibs) != 2 {
		t.Fatalf("expected 2 siblings in same dir, got %d: %v", len(sibs), sibs)
	}
	if sibs["plugins/demo/widgets/b.php"] != "return 'b';" || sibs["plugins/demo/widgets/c.php"] != "return 'c';" {
		t.Fatalf("unexpected sibling payloads: %v", sibs)
	}
	if _, leaked := sibs["plugins/demo/other/d.php"]; leaked {
		t.Fatalf("other directory file leaked into DirSiblings: %v", sibs)
	}
	// Respect maxFiles limit
	capped := store.DirSiblings("plugins/demo/widgets/a.php", 4096, 1)
	if len(capped) != 1 {
		t.Fatalf("expected maxFiles=1 cap, got %d", len(capped))
	}
}

// TestCrossSandboxABBABurstNoDeadlock reproduces the classic theme <-> plugin AB-BA deadlock
// (R1 holds Theme #1 and calls Plugin; R2 holds Plugin #1 and calls Theme) and verifies PickCtx
// waits for the burst-autoscaled replica #2 instead of deadlocking on busy replica #1.
func TestCrossSandboxABBABurstNoDeadlock(t *testing.T) {
	bothEntered := make(chan struct{}, 2)
	releaseBoth := make(chan struct{})
	var closeSrvs []*httptest.Server
	var closeMu sync.Mutex
	trackSrv := func(s *httptest.Server) {
		closeMu.Lock()
		closeSrvs = append(closeSrvs, s)
		closeMu.Unlock()
	}
	defer func() {
		for _, s := range closeSrvs {
			s.Close()
		}
	}()

	var poolTheme, poolPlug *SandboxPool

	makeMock := func(slug string, isPrimary bool, peer func() *SandboxPool) *SliceInstance {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			reqID, _ := body["req_id"].(string)
			op, _ := body["op"].(string)
			if isPrimary && op == "outer" {
				bothEntered <- struct{}{}
				<-releaseBoth
				// Cross-call into the peer sandbox (which is currently busy on its own primary!)
				var subOut map[string]any
				p := peer()
				if err := p.PickCtx(r.Context(), reqID).call(r.Context(), map[string]any{"op": "inner", "req_id": reqID}, &subOut); err != nil {
					http.Error(w, err.Error(), http.StatusInternalServerError)
					return
				}
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		}))
		trackSrv(srv)
		inst := &SliceInstance{
			Manifest:   &ModuleManifest{Slug: slug, Kind: "plugin"},
			token:      "tok-" + slug,
			sliceURL:   srv.URL,
			httpClient: srv.Client(),
			warmReady:  true,
		}
		inst.slotCond = sync.NewCond(&inst.slotMu)
		return inst
	}

	themePrim := makeMock("theme-a", true, func() *SandboxPool { return poolPlug })
	plugPrim := makeMock("plug-b", true, func() *SandboxPool { return poolTheme })

	poolTheme = newSandboxPool(
		&ModuleManifest{Slug: "theme-a", Kind: "theme"},
		ReplicaConfig{MinReplicas: 1, MaxReplicas: 2, IdleTTL: time.Minute},
		themePrim,
		func(_ context.Context) (*SliceInstance, error) {
			time.Sleep(30 * time.Millisecond)
			return makeMock("theme-a", false, func() *SandboxPool { return poolPlug }), nil
		},
		nil,
	)
	defer poolTheme.Close()

	poolPlug = newSandboxPool(
		&ModuleManifest{Slug: "plug-b", Kind: "plugin"},
		ReplicaConfig{MinReplicas: 1, MaxReplicas: 2, IdleTTL: time.Minute},
		plugPrim,
		func(_ context.Context) (*SliceInstance, error) {
			time.Sleep(30 * time.Millisecond)
			return makeMock("plug-b", false, func() *SandboxPool { return poolTheme }), nil
		},
		nil,
	)
	defer poolPlug.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	var wg sync.WaitGroup
	errs := make(chan error, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		var out map[string]any
		if err := themePrim.call(ctx, map[string]any{"op": "outer", "req_id": "req-1"}, &out); err != nil {
			errs <- err
		}
		poolTheme.ReleaseRequest("req-1")
		poolPlug.ReleaseRequest("req-1")
	}()
	go func() {
		defer wg.Done()
		var out map[string]any
		if err := plugPrim.call(ctx, map[string]any{"op": "outer", "req_id": "req-2"}, &out); err != nil {
			errs <- err
		}
		poolPlug.ReleaseRequest("req-2")
		poolTheme.ReleaseRequest("req-2")
	}()

	// Wait until BOTH primary replicas are simultaneously busy, then trigger the AB-BA cross-calls!
	<-bothEntered
	<-bothEntered
	close(releaseBoth)

	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("cross-sandbox AB-BA burst deadlocked or failed: %v", err)
	}
}
