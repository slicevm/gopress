package cache

import (
	"testing"
	"time"
)

func TestMemoryCacheLRUTTLAndGroups(t *testing.T) {
	c := NewMemoryCache(3)

	// Set, Get, Add, Replace
	c.Set("k1", "posts", "v1", 60)
	if v, ok := c.Get("k1", "posts"); !ok || v != "v1" {
		t.Fatalf("expected v1, got %v (%v)", v, ok)
	}
	if c.Add("k1", "posts", "v1-new", 60) {
		t.Fatal("Add should return false when key already exists")
	}
	if !c.Replace("k1", "posts", "v1-replaced", 60) {
		t.Fatal("Replace should succeed for existing key")
	}
	if c.Replace("missing", "posts", "x", 60) {
		t.Fatal("Replace should fail for missing key")
	}

	// Group isolation
	c.Set("k1", "options", "opt-val", 60)
	if v, ok := c.Get("k1", "options"); !ok || v != "opt-val" {
		t.Fatalf("expected opt-val, got %v", v)
	}
	if v, ok := c.Get("k1", "posts"); !ok || v != "v1-replaced" {
		t.Fatalf("expected v1-replaced, got %v", v)
	}

	// LRU eviction (capacity 3 -> adding 2 more evicts oldest)
	c.Set("k2", "posts", "v2", 60)
	c.Set("k3", "posts", "v3", 60)
	st := c.Stats()
	if st.Entries != 3 || st.Evictions < 1 {
		t.Fatalf("expected LRU eviction keeping 3 items, stats=%+v", st)
	}

	// FlushGroup removes only target group
	c.FlushGroup("posts")
	if _, ok := c.Get("k3", "posts"); ok {
		t.Fatal("expected posts group flushed")
	}

	// TTL expiration
	c.Set("ephemeral", "transients", "soon-gone", 1)
	time.Sleep(1100 * time.Millisecond)
	if _, ok := c.Get("ephemeral", "transients"); ok {
		t.Fatal("expected TTL-expired entry to miss")
	}
}
