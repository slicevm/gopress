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
	// Themes ignore plugin autoscale max by default
	th := ResolveReplicaConfig(&ModuleManifest{Slug: "twentytwentyone", Kind: "theme"})
	if th.MinReplicas != 1 || th.MaxReplicas != 1 {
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
