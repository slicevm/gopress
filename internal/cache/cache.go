package cache

import (
	"container/list"
	"sync"
	"sync/atomic"
	"time"
)

// Stats reports live Object Cache performance metrics.
type Stats struct {
	Backend   string  `json:"backend"`
	Entries   int     `json:"entries"`
	MaxItems  int     `json:"max_items"`
	Hits      int64   `json:"hits"`
	Misses    int64   `json:"misses"`
	Sets      int64   `json:"sets"`
	Evictions int64   `json:"evictions"`
	HitRatio  float64 `json:"hit_ratio"`
}

// ObjectCache defines WordPress's WP_Object_Cache contract (swappable with Redis/Memcached).
type ObjectCache interface {
	Get(key, group string) (any, bool)
	Set(key, group string, value any, ttlSeconds int64) bool
	Add(key, group string, value any, ttlSeconds int64) bool
	Replace(key, group string, value any, ttlSeconds int64) bool
	Delete(key, group string) bool
	Flush() bool
	FlushGroup(group string) bool
	Stats() Stats
}

type cacheEntry struct {
	compositeKey string
	group        string
	value        any
	expiresAt    time.Time // zero means no expiration
}

// MemoryCache is a high-performance, concurrency-safe LRU + TTL WordPress Object Cache in Go.
type MemoryCache struct {
	maxItems int

	mu    sync.Mutex
	items map[string]*list.Element
	lru   *list.List

	hits      atomic.Int64
	misses    atomic.Int64
	sets      atomic.Int64
	evictions atomic.Int64
}

// NewMemoryCache constructs a bounded LRU+TTL Object Cache (default 10,000 entries).
func NewMemoryCache(maxItems int) *MemoryCache {
	if maxItems <= 0 {
		maxItems = 10_000
	}
	return &MemoryCache{
		maxItems: maxItems,
		items:    make(map[string]*list.Element, 256),
		lru:      list.New(),
	}
}

func makeKey(key, group string) string {
	if group == "" {
		group = "default"
	}
	return group + "\x00" + key
}

// Get mimics wp_cache_get($key, $group, $force, &$found).
func (c *MemoryCache) Get(key, group string) (any, bool) {
	ck := makeKey(key, group)
	c.mu.Lock()
	defer c.mu.Unlock()

	el, ok := c.items[ck]
	if !ok {
		c.misses.Add(1)
		return nil, false
	}
	ent := el.Value.(*cacheEntry)
	if !ent.expiresAt.IsZero() && time.Now().After(ent.expiresAt) {
		c.removeElementLocked(el)
		c.misses.Add(1)
		return nil, false
	}
	c.lru.MoveToFront(el)
	c.hits.Add(1)
	return ent.value, true
}

// Set mimics wp_cache_set($key, $data, $group, $expire).
func (c *MemoryCache) Set(key, group string, value any, ttlSeconds int64) bool {
	if group == "" {
		group = "default"
	}
	ck := makeKey(key, group)
	var exp time.Time
	if ttlSeconds > 0 {
		exp = time.Now().Add(time.Duration(ttlSeconds) * time.Second)
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if el, ok := c.items[ck]; ok {
		ent := el.Value.(*cacheEntry)
		ent.value = value
		ent.expiresAt = exp
		c.lru.MoveToFront(el)
		c.sets.Add(1)
		return true
	}

	el := c.lru.PushFront(&cacheEntry{
		compositeKey: ck,
		group:        group,
		value:        value,
		expiresAt:    exp,
	})
	c.items[ck] = el
	c.sets.Add(1)

	for c.lru.Len() > c.maxItems {
		oldest := c.lru.Back()
		if oldest == nil {
			break
		}
		c.removeElementLocked(oldest)
		c.evictions.Add(1)
	}
	return true
}

// Add mimics wp_cache_add($key, $data, $group, $expire): sets only if key does not exist or expired.
func (c *MemoryCache) Add(key, group string, value any, ttlSeconds int64) bool {
	if _, ok := c.Get(key, group); ok {
		return false
	}
	return c.Set(key, group, value, ttlSeconds)
}

// Replace mimics wp_cache_replace($key, $data, $group, $expire): updates only if key already exists.
func (c *MemoryCache) Replace(key, group string, value any, ttlSeconds int64) bool {
	if _, ok := c.Get(key, group); !ok {
		return false
	}
	return c.Set(key, group, value, ttlSeconds)
}

// Delete mimics wp_cache_delete($key, $group).
func (c *MemoryCache) Delete(key, group string) bool {
	ck := makeKey(key, group)
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.items[ck]
	if !ok {
		return false
	}
	c.removeElementLocked(el)
	return true
}

// Flush mimics wp_cache_flush().
func (c *MemoryCache) Flush() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.items = make(map[string]*list.Element, 256)
	c.lru.Init()
	return true
}

// FlushGroup mimics wp_cache_flush_group($group).
func (c *MemoryCache) FlushGroup(group string) bool {
	if group == "" {
		group = "default"
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, el := range c.items {
		ent := el.Value.(*cacheEntry)
		if ent.group == group {
			c.removeElementLocked(el)
		}
	}
	return true
}

// Stats returns live hit/miss/eviction metrics for telemetry dashboards.
func (c *MemoryCache) Stats() Stats {
	c.mu.Lock()
	n := len(c.items)
	c.mu.Unlock()
	h := c.hits.Load()
	m := c.misses.Load()
	ratio := 0.0
	if h+m > 0 {
		ratio = float64(h) / float64(h+m)
	}
	return Stats{
		Backend:   "go-lru-memory",
		Entries:   n,
		MaxItems:  c.maxItems,
		Hits:      h,
		Misses:    m,
		Sets:      c.sets.Load(),
		Evictions: c.evictions.Load(),
		HitRatio:  ratio,
	}
}

func (c *MemoryCache) removeElementLocked(el *list.Element) {
	ent := el.Value.(*cacheEntry)
	delete(c.items, ent.compositeKey)
	c.lru.Remove(el)
}
