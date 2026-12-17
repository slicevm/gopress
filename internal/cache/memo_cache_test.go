package cache

import (
	"bytes"
	"crypto/rand"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestMemoCacheGzipL1L2EvictionAndPurge(t *testing.T) {
	l2 := NewMemoryCache(100)
	mc := NewMemoCache(l2, true, 60, 1) // 1 MB cap

	// 1. Small payload (< 16 KB) stored uncompressed
	small := []byte(`{"ok":true,"msg":"hello"}`)
	mc.Set("k_small", small)
	if got, ok := mc.Get("k_small"); !ok || !bytes.Equal(got, small) {
		t.Fatalf("small get failed: ok=%v got=%q", ok, string(got))
	}

	// 2. Large payload (>= 16 KB) compressed transparently + L2 fallback after L1 purge
	large := []byte(strings.Repeat(`{"widget":"heading","label":"Title","tab":"content"},`, 600))
	if len(large) < 20_000 {
		t.Fatalf("expected large payload >= 20KB, got %d", len(large))
	}
	mc.Set("k_large", large)
	if got, ok := mc.Get("k_large"); !ok || !bytes.Equal(got, large) {
		t.Fatalf("large L1 get failed: ok=%v len=%d", ok, len(got))
	}

	// Simulate fresh L1 instance reading from shared L2 ObjectCache
	mc2 := NewMemoCache(l2, true, 60, 1)
	if got, ok := mc2.Get("k_large"); !ok || !bytes.Equal(got, large) {
		t.Fatalf("large L2 fallback get failed: ok=%v len=%d", ok, len(got))
	}

	// 3. Byte-cap eviction (1 MB cap, write 20 x 80 KB random incompressible payloads -> triggers eviction)
	evictCache := NewMemoCache(nil, true, 60, 1)
	for i := 0; i < 20; i++ {
		buf := make([]byte, 80_000)
		_, _ = rand.Read(buf)
		evictCache.Set("ev_"+string(rune('a'+i)), buf)
	}
	st := evictCache.Stats()
	if st.UsedBytes > st.MaxBytes {
		t.Fatalf("used bytes %d exceeded max bytes %d", st.UsedBytes, st.MaxBytes)
	}
	if st.Evictions == 0 {
		t.Fatalf("expected LRU evictions > 0 under byte pressure")
	}

	// 4. Corrupt gzip bytes in L2 degrade gracefully to cache miss
	l2.Set("k_corrupt", MemoCacheGroup, "\x1f\x8b\x08\x00corrupt-bytes", 60)
	if _, ok := mc2.Get("k_corrupt"); ok {
		t.Fatalf("expected corrupt L2 entry to miss gracefully")
	}

	// 5. PurgeAll clears L1 and L2 group
	mc.PurgeAll()
	if _, ok := mc.Get("k_small"); ok {
		t.Fatalf("expected k_small evicted after PurgeAll")
	}
	if _, ok := l2.Get("k_large", MemoCacheGroup); ok {
		t.Fatalf("expected k_large flushed from L2 after PurgeAll")
	}

	// 6. Telemetry counters
	mc.RecordBypass()
	mc.RecordImpure("db_write")
	mc.RecordImpure("db_write")
	stats := mc.Stats()
	if stats.Bypasses != 1 || stats.Impures != 2 || stats.ImpureByReason["db_write"] != 2 || stats.Purges != 1 {
		t.Fatalf("unexpected memo stats: %+v", stats)
	}
}

func TestMemoCacheSingleFlightStampede(t *testing.T) {
	mc := NewMemoCache(nil, true, 60, 8)
	var execCount atomic.Int32
	const workers = 16

	var wg sync.WaitGroup
	results := make([][]byte, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			leader, wait, finish := mc.SingleFlight("hot_key")
			if !leader {
				if data, ok := wait(); ok {
					results[idx] = data
					return
				}
			}
			var out []byte
			defer func() { finish(out, len(out) > 0) }()
			execCount.Add(1)
			time.Sleep(25 * time.Millisecond)
			out = []byte(`{"schema":"widgets_v1"}`)
			mc.Set("hot_key", out)
			results[idx] = out
		}(i)
	}
	wg.Wait()

	if got := execCount.Load(); got != 1 {
		t.Fatalf("expected exactly 1 leader execution across %d concurrent callers, got %d", workers, got)
	}
	for i, r := range results {
		if string(r) != `{"schema":"widgets_v1"}` {
			t.Fatalf("worker %d got unexpected result %q", i, string(r))
		}
	}
	if st := mc.Stats(); st.Coalesced != workers-1 {
		t.Fatalf("expected %d coalesced followers, got %d", workers-1, st.Coalesced)
	}
}

func TestMemoCacheDisabled(t *testing.T) {
	mc := NewMemoCache(NewMemoryCache(10), false, 60, 8)
	if mc.Enabled() {
		t.Fatalf("expected disabled MemoCache")
	}
	mc.Set("k", []byte("v"))
	if _, ok := mc.Get("k"); ok {
		t.Fatalf("disabled MemoCache must never return hits")
	}
}
