package cache

import (
	"bytes"
	"compress/gzip"
	"container/list"
	"io"
	"sync"
	"sync/atomic"
	"time"
)

const (
	MemoCacheGroup       = "memo_v1"
	memoCompressMinBytes = 16 * 1024
)

// MemoCacheStats exposes live purity-tracked memoization telemetry for /_gopress/api/cache.
type MemoCacheStats struct {
	Enabled        bool             `json:"enabled"`
	TTLSeconds     int64            `json:"ttl_seconds"`
	MaxBytes       int64            `json:"max_bytes"`
	UsedBytes      int64            `json:"used_bytes"`
	Entries        int              `json:"entries"`
	Hits           int64            `json:"hits"`
	Misses         int64            `json:"misses"`
	Bypasses       int64            `json:"bypasses"`
	Impures        int64            `json:"impures"`
	Evictions      int64            `json:"evictions"`
	Coalesced            int64            `json:"coalesced"`
	Purges               int64            `json:"purges"`
	NoopWritesCoalesced  int64            `json:"noop_writes_coalesced,omitempty"`
	NonceTemplateHits    int64            `json:"nonce_template_hits,omitempty"`
	NonceSlotsStamped    int64            `json:"nonce_slots_stamped,omitempty"`
	NonceGuardRejections int64            `json:"nonce_guard_rejections,omitempty"`
	FragmentL0Hits       int64            `json:"fragment_l0_hits,omitempty"`
	FragmentL0Misses     int64            `json:"fragment_l0_misses,omitempty"`
	FragmentDirtySkips   int64            `json:"fragment_dirty_skips,omitempty"`
	ImpureByReason       map[string]int64 `json:"impure_by_reason,omitempty"`
}

type memoEntry struct {
	key        string
	data       []byte
	compressed bool
	sizeBytes  int64
	expiresAt  int64
}

type memoInflight struct {
	done chan struct{}
	data []byte
	ok   bool
}

// MemoCache is a two-tier (byte-bounded L1 RAM + L2 ObjectCache/Valkey) cache with transparent
// gzip compression for large payloads (>16 KB) and single-flight stampede protection.
type MemoCache struct {
	store      ObjectCache
	enabled    bool
	ttlSeconds int64
	maxBytes   int64

	mu        sync.Mutex
	items     map[string]*list.Element
	lru       *list.List
	usedBytes int64

	sfMu     sync.Mutex
	inflight map[string]*memoInflight

	impureMu      sync.Mutex
	impureReasons map[string]int64

	hits      atomic.Int64
	misses    atomic.Int64
	bypasses  atomic.Int64
	impures   atomic.Int64
	evictions            atomic.Int64
	coalesced            atomic.Int64
	purges               atomic.Int64
	noopWritesCoalesced  atomic.Int64
	nonceTemplateHits    atomic.Int64
	nonceSlotsStamped    atomic.Int64
	nonceGuardRejections atomic.Int64
	fragmentL0Hits       atomic.Int64
	fragmentL0Misses     atomic.Int64
	fragmentDirtySkips   atomic.Int64
}

// NewMemoCache builds a purity-tracked MemoCache. maxMB defaults to 64 MB; ttlSeconds defaults to 300s.
func NewMemoCache(store ObjectCache, enabled bool, ttlSeconds int64, maxMB int) *MemoCache {
	if ttlSeconds <= 0 {
		ttlSeconds = 300
	}
	if maxMB <= 0 {
		maxMB = 64
	}
	return &MemoCache{
		store:         store,
		enabled:       enabled,
		ttlSeconds:    ttlSeconds,
		maxBytes:      int64(maxMB) * 1024 * 1024,
		items:         make(map[string]*list.Element, 256),
		lru:           list.New(),
		inflight:      make(map[string]*memoInflight),
		impureReasons: make(map[string]int64),
	}
}

func (m *MemoCache) Enabled() bool {
	return m != nil && m.enabled
}

// Get retrieves a memoized payload from L1 RAM or L2 ObjectCache, decompressing transparently.
func (m *MemoCache) Get(key string) ([]byte, bool) {
	if !m.Enabled() || key == "" {
		return nil, false
	}
	now := time.Now().UnixNano()
	m.mu.Lock()
	if el, ok := m.items[key]; ok {
		ent := el.Value.(*memoEntry)
		if now <= ent.expiresAt {
			m.lru.MoveToFront(el)
			raw := ent.data
			comp := ent.compressed
			m.mu.Unlock()
			out, err := maybeGunzip(raw, comp)
			if err != nil {
				m.misses.Add(1)
				return nil, false
			}
			m.hits.Add(1)
			return out, true
		}
		m.removeLocked(el)
	}
	m.mu.Unlock()

	if m.store != nil {
		if raw, ok := m.store.Get(key, MemoCacheGroup); ok {
			var b []byte
			switch v := raw.(type) {
			case []byte:
				b = v
			case string:
				b = []byte(v)
			}
			if len(b) > 0 {
				comp := len(b) >= 2 && b[0] == 0x1f && b[1] == 0x8b
				out, err := maybeGunzip(b, comp)
				if err == nil {
					m.putL1(key, b, comp)
					m.hits.Add(1)
					return out, true
				}
			}
		}
	}
	m.misses.Add(1)
	return nil, false
}

// Set stores a memoized payload in L1 RAM and L2 ObjectCache, compressing payloads >= 16 KB.
func (m *MemoCache) Set(key string, payload []byte) {
	if !m.Enabled() || key == "" || len(payload) == 0 {
		return
	}
	stored, comp := maybeGzip(payload)
	if int64(len(stored)) > m.maxBytes/4 {
		// Refuse single giant blobs that would evict >25% of the cache
		return
	}
	m.putL1(key, stored, comp)
	if m.store != nil {
		m.store.Set(key, MemoCacheGroup, string(stored), m.ttlSeconds)
	}
}

func (m *MemoCache) putL1(key string, data []byte, compressed bool) {
	exp := time.Now().Add(time.Duration(m.ttlSeconds) * time.Second).UnixNano()
	sz := int64(len(data)) + int64(len(key)) + 64

	m.mu.Lock()
	defer m.mu.Unlock()
	if el, ok := m.items[key]; ok {
		ent := el.Value.(*memoEntry)
		m.usedBytes -= ent.sizeBytes
		ent.data = data
		ent.compressed = compressed
		ent.sizeBytes = sz
		ent.expiresAt = exp
		m.usedBytes += sz
		m.lru.MoveToFront(el)
	} else {
		el := m.lru.PushFront(&memoEntry{
			key:        key,
			data:       data,
			compressed: compressed,
			sizeBytes:  sz,
			expiresAt:  exp,
		})
		m.items[key] = el
		m.usedBytes += sz
	}
	for m.usedBytes > m.maxBytes && m.lru.Len() > 1 {
		m.removeLocked(m.lru.Back())
		m.evictions.Add(1)
	}
}

func (m *MemoCache) removeLocked(el *list.Element) {
	if el == nil {
		return
	}
	ent := el.Value.(*memoEntry)
	delete(m.items, ent.key)
	m.lru.Remove(el)
	m.usedBytes -= ent.sizeBytes
	if m.usedBytes < 0 {
		m.usedBytes = 0
	}
}

// SingleFlight coordinates concurrent cold misses on key.
// The leader receives (true, nil, finish) and MUST call finish(data, ok) via defer.
// Followers receive (false, wait, nil) and can await the leader's result.
func (m *MemoCache) SingleFlight(key string) (leader bool, wait func() ([]byte, bool), finish func(data []byte, ok bool)) {
	if !m.Enabled() || key == "" {
		return true, nil, func([]byte, bool) {}
	}
	m.sfMu.Lock()
	if cur, exists := m.inflight[key]; exists {
		m.sfMu.Unlock()
		return false, func() ([]byte, bool) {
			<-cur.done
			if cur.ok {
				m.coalesced.Add(1)
				m.hits.Add(1)
				return cur.data, true
			}
			return nil, false
		}, nil
	}
	flight := &memoInflight{done: make(chan struct{})}
	m.inflight[key] = flight
	m.sfMu.Unlock()

	var once sync.Once
	return true, nil, func(data []byte, ok bool) {
		once.Do(func() {
			flight.data = data
			flight.ok = ok
			m.sfMu.Lock()
			delete(m.inflight, key)
			m.sfMu.Unlock()
			close(flight.done)
		})
	}
}

func (m *MemoCache) RecordBypass() {
	if m != nil {
		m.bypasses.Add(1)
	}
}

func (m *MemoCache) RecordImpure(reason string) {
	if m == nil {
		return
	}
	m.impures.Add(1)
	if reason == "" {
		reason = "unknown"
	}
	m.impureMu.Lock()
	m.impureReasons[reason]++
	m.impureMu.Unlock()
}

func (m *MemoCache) RecordNoopWriteCoalesced() {
	if m != nil {
		m.noopWritesCoalesced.Add(1)
	}
}

func (m *MemoCache) RecordNonceTemplateHit(slots int) {
	if m != nil {
		m.nonceTemplateHits.Add(1)
		if slots > 0 {
			m.nonceSlotsStamped.Add(int64(slots))
		}
	}
}

func (m *MemoCache) RecordNonceGuardRejection() {
	if m != nil {
		m.nonceGuardRejections.Add(1)
	}
}

func (m *MemoCache) RecordFragmentL0Stats(hits, misses, dirtySkips int64) {
	if m == nil {
		return
	}
	if hits > 0 {
		m.fragmentL0Hits.Add(hits)
	}
	if misses > 0 {
		m.fragmentL0Misses.Add(misses)
	}
	if dirtySkips > 0 {
		m.fragmentDirtySkips.Add(dirtySkips)
	}
}

// PurgeAll flushes every entry in L1 RAM and L2 ObjectCache.
func (m *MemoCache) PurgeAll() {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.items = make(map[string]*list.Element, 256)
	m.lru.Init()
	m.usedBytes = 0
	m.mu.Unlock()
	if m.store != nil {
		m.store.FlushGroup(MemoCacheGroup)
	}
	m.purges.Add(1)
}

func (m *MemoCache) Stats() MemoCacheStats {
	if m == nil {
		return MemoCacheStats{}
	}
	m.mu.Lock()
	entries := len(m.items)
	used := m.usedBytes
	m.mu.Unlock()

	m.impureMu.Lock()
	reasons := make(map[string]int64, len(m.impureReasons))
	for k, v := range m.impureReasons {
		reasons[k] = v
	}
	m.impureMu.Unlock()

	return MemoCacheStats{
		Enabled:        m.enabled,
		TTLSeconds:     m.ttlSeconds,
		MaxBytes:       m.maxBytes,
		UsedBytes:      used,
		Entries:        entries,
		Hits:           m.hits.Load(),
		Misses:         m.misses.Load(),
		Bypasses:       m.bypasses.Load(),
		Impures:        m.impures.Load(),
		Evictions:      m.evictions.Load(),
		Coalesced:            m.coalesced.Load(),
		Purges:               m.purges.Load(),
		NoopWritesCoalesced:  m.noopWritesCoalesced.Load(),
		NonceTemplateHits:    m.nonceTemplateHits.Load(),
		NonceSlotsStamped:    m.nonceSlotsStamped.Load(),
		NonceGuardRejections: m.nonceGuardRejections.Load(),
		FragmentL0Hits:       m.fragmentL0Hits.Load(),
		FragmentL0Misses:     m.fragmentL0Misses.Load(),
		FragmentDirtySkips:   m.fragmentDirtySkips.Load(),
		ImpureByReason:       reasons,
	}
}

func maybeGzip(in []byte) ([]byte, bool) {
	if len(in) < memoCompressMinBytes {
		cp := make([]byte, len(in))
		copy(cp, in)
		return cp, false
	}
	var buf bytes.Buffer
	gw, err := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
	if err != nil {
		cp := make([]byte, len(in))
		copy(cp, in)
		return cp, false
	}
	if _, err := gw.Write(in); err != nil {
		_ = gw.Close()
		cp := make([]byte, len(in))
		copy(cp, in)
		return cp, false
	}
	if err := gw.Close(); err != nil {
		cp := make([]byte, len(in))
		copy(cp, in)
		return cp, false
	}
	return buf.Bytes(), true
}

func maybeGunzip(in []byte, compressed bool) ([]byte, error) {
	if !compressed {
		return in, nil
	}
	gr, err := gzip.NewReader(bytes.NewReader(in))
	if err != nil {
		return nil, err
	}
	defer gr.Close()
	return io.ReadAll(gr)
}
