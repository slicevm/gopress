package cache

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const PageCacheGroup = "page_edge"
const maxL1Entries = 2048

type cachedHTTPResponse struct {
	Status      int    `json:"status"`
	ContentType string `json:"content_type"`
	Body        string `json:"body"`
}

type l1PageEntry struct {
	resp      cachedHTTPResponse
	bodyBytes []byte
	expiresAt int64
}

type inflightRender struct {
	done chan struct{}
	resp cachedHTTPResponse
	ok   bool
}

// PageCacheStats reports live full-page edge caching telemetry.
type PageCacheStats struct {
	Enabled    bool   `json:"enabled"`
	TTLSeconds int64  `json:"ttl_seconds"`
	Backend    string `json:"backend"`
	Hits       int64  `json:"hits"`
	Misses     int64  `json:"misses"`
	Bypasses   int64  `json:"bypasses"`
	Purges     int64  `json:"purges"`
}

// PageCache wraps an http.Handler with a two-tier WordPress-safe full-page & public REST edge cache:
// L1 in-process RAM cache (sub-100us hits, zero TCP) + L2 shared ObjectCache (Valkey/Redis/Go-LRU)
// + single-flight stampede protection for concurrent cold misses.
type PageCache struct {
	store      ObjectCache
	ttlSeconds int64
	versionFn  func() string

	l1Mu     sync.RWMutex
	l1       map[string]l1PageEntry
	sfMu     sync.Mutex
	inflight map[string]*inflightRender

	hits     atomic.Int64
	misses   atomic.Int64
	bypasses atomic.Int64
	purges   atomic.Int64
}

// SetVersionFunc attaches a live multi-domain version stamp function (e.g. Engine.MemoVersionStamp)
// so every DB, option, post, term, comment, plugin, theme, or asset mutation atomically invalidates
// PageCache entries in O(1) across both L1 RAM and shared L2 (Valkey/Redis).
func (pc *PageCache) SetVersionFunc(fn func() string) {
	if pc == nil {
		return
	}
	pc.l1Mu.Lock()
	pc.versionFn = fn
	pc.l1Mu.Unlock()
}

func (pc *PageCache) currentVersion() string {
	pc.l1Mu.RLock()
	fn := pc.versionFn
	pc.l1Mu.RUnlock()
	if fn != nil {
		return fn()
	}
	return ""
}

// NewPageCache builds a WordPress-aware full-page edge cache. ttlSeconds <= 0 disables caching.
func NewPageCache(store ObjectCache, ttlSeconds int64) *PageCache {
	return &PageCache{
		store:      store,
		ttlSeconds: ttlSeconds,
		l1:         make(map[string]l1PageEntry, 128),
		inflight:   make(map[string]*inflightRender),
	}
}

// PurgeAll flushes every cached public page & REST fragment across L1 RAM and the shared ObjectCache.
func (pc *PageCache) PurgeAll() {
	if pc == nil {
		return
	}
	pc.l1Mu.Lock()
	pc.l1 = make(map[string]l1PageEntry, 128)
	pc.l1Mu.Unlock()
	if pc.store != nil {
		pc.store.FlushGroup(PageCacheGroup)
	}
	pc.purges.Add(1)
}

func (pc *PageCache) getL1(key string) (l1PageEntry, bool) {
	pc.l1Mu.RLock()
	ent, ok := pc.l1[key]
	pc.l1Mu.RUnlock()
	if !ok || time.Now().UnixNano() > ent.expiresAt {
		return l1PageEntry{}, false
	}
	return ent, true
}

func (pc *PageCache) setL1(key string, resp cachedHTTPResponse) {
	pc.l1Mu.Lock()
	if len(pc.l1) >= maxL1Entries {
		// Evict expired entries or reset when full
		now := time.Now().UnixNano()
		for k, v := range pc.l1 {
			if now > v.expiresAt {
				delete(pc.l1, k)
			}
		}
		if len(pc.l1) >= maxL1Entries {
			pc.l1 = make(map[string]l1PageEntry, 128)
		}
	}
	pc.l1[key] = l1PageEntry{
		resp:      resp,
		bodyBytes: []byte(resp.Body),
		expiresAt: time.Now().Add(time.Duration(pc.ttlSeconds) * time.Second).UnixNano(),
	}
	pc.l1Mu.Unlock()
}

// Stats returns live edge cache hit/miss/bypass/purge metrics.
func (pc *PageCache) Stats() PageCacheStats {
	backend := "disabled"
	if pc.store != nil {
		backend = pc.store.Stats().Backend
	}
	return PageCacheStats{
		Enabled:    pc.store != nil && pc.ttlSeconds > 0,
		TTLSeconds: pc.ttlSeconds,
		Backend:    backend,
		Hits:       pc.hits.Load(),
		Misses:     pc.misses.Load(),
		Bypasses:   pc.bypasses.Load(),
		Purges:     pc.purges.Load(),
	}
}

// Middleware wraps next with sub-2ms anonymous GET/HEAD caching and strict WordPress bypass rules.
func (pc *PageCache) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if pc == nil || pc.store == nil || pc.ttlSeconds <= 0 || !isCacheableRequest(r) {
			if pc != nil {
				pc.bypasses.Add(1)
			}
			w.Header().Set("X-GoPress-Cache", "BYPASS")
			next.ServeHTTP(w, r)
			return
		}

		verBefore := pc.currentVersion()
		cacheKey := r.Method + ":" + verBefore + ":" + r.URL.RequestURI()
		// Tier 1: Sub-100us in-process Go L1 RAM cache (zero TCP/JSON overhead)
		if ent, ok := pc.getL1(cacheKey); ok {
			pc.hits.Add(1)
			if ent.resp.ContentType != "" {
				w.Header().Set("Content-Type", ent.resp.ContentType)
			}
			w.Header().Set("X-GoPress-Cache", "HIT")
			w.Header().Set("X-GoPress-Cache-Backend", "l1-ram+"+pc.store.Stats().Backend)
			w.WriteHeader(ent.resp.Status)
			if r.Method != http.MethodHead {
				_, _ = w.Write(ent.bodyBytes)
			}
			return
		}
		// Tier 2: Shared Valkey/Redis/LRU ObjectCache
		if raw, ok := pc.store.Get(cacheKey, PageCacheGroup); ok {
			if entry, decoded := decodeCachedPage(raw); decoded {
				pc.setL1(cacheKey, entry)
				pc.hits.Add(1)
				if entry.ContentType != "" {
					w.Header().Set("Content-Type", entry.ContentType)
				}
				w.Header().Set("X-GoPress-Cache", "HIT")
				w.Header().Set("X-GoPress-Cache-Backend", pc.store.Stats().Backend)
				w.WriteHeader(entry.Status)
				if r.Method != http.MethodHead {
					_, _ = w.Write([]byte(entry.Body))
				}
				return
			}
		}

		// Single-flight stampede guard: if another goroutine is already rendering this exact cacheKey,
		// wait for its result instead of slamming sandboxes with duplicate concurrent renders!
		pc.sfMu.Lock()
		if flight, waiting := pc.inflight[cacheKey]; waiting {
			pc.sfMu.Unlock()
			select {
			case <-flight.done:
				if flight.ok {
					pc.hits.Add(1)
					if flight.resp.ContentType != "" {
						w.Header().Set("Content-Type", flight.resp.ContentType)
					}
					w.Header().Set("X-GoPress-Cache", "HIT")
					w.Header().Set("X-GoPress-Cache-Backend", "singleflight")
					w.WriteHeader(flight.resp.Status)
					if r.Method != http.MethodHead {
						_, _ = w.Write([]byte(flight.resp.Body))
					}
					return
				}
				// Preceding inflight response was uncacheable (e.g. Set-Cookie or non-200); serve directly.
				w.Header().Set("X-GoPress-Cache", "MISS")
				next.ServeHTTP(w, r)
				return
			case <-r.Context().Done():
				return
			}
		}
		flight := &inflightRender{done: make(chan struct{})}
		pc.inflight[cacheKey] = flight
		pc.sfMu.Unlock()
		defer func() {
			pc.sfMu.Lock()
			delete(pc.inflight, cacheKey)
			pc.sfMu.Unlock()
			close(flight.done)
		}()

		// Cache miss: capture response body & headers
		rec := &pageCaptureWriter{
			ResponseWriter: w,
			status:         http.StatusOK,
		}
		next.ServeHTTP(rec, r)

		pc.misses.Add(1)
		// Only cache clean 200 responses that didn't emit Set-Cookie, explicit no-store,
		// side-effecting/stateful impure markers, or mutate site state mid-render (verBefore == verAfter).
		// Note: `IMPURE:non_deterministic` (e.g. a form hash or copyright year on a pure anonymous public page)
		// is excluded from forever-cached MemoCache but safe for a short-TTL public HTTP edge PageCache.
		verAfter := pc.currentVersion()
		memoHdr := rec.Header().Get("X-GoPress-Memo")
		impureBlocked := strings.HasPrefix(memoHdr, "IMPURE:") && memoHdr != "IMPURE:non_deterministic"
		if rec.status == http.StatusOK &&
			verBefore == verAfter &&
			!impureBlocked &&
			rec.Header().Get("Set-Cookie") == "" &&
			!strings.Contains(strings.ToLower(rec.Header().Get("Cache-Control")), "no-store") &&
			rec.buf.Len() > 0 && rec.buf.Len() <= 2<<20 {
			entry := cachedHTTPResponse{
				Status:      rec.status,
				ContentType: rec.Header().Get("Content-Type"),
				Body:        rec.buf.String(),
			}
			pc.setL1(cacheKey, entry)
			pc.store.Set(cacheKey, PageCacheGroup, entry, pc.ttlSeconds)
			flight.resp = entry
			flight.ok = true
		}
	})
}

// isCacheableRequest enforces strict WordPress safety: never cache authenticated sessions,
// admin/login/cron/showcase/private-REST paths, preview requests, or non-GET methods.
func isCacheableRequest(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	if r.Header.Get("Authorization") != "" {
		return false
	}
	cc := strings.ToLower(r.Header.Get("Cache-Control"))
	if strings.Contains(cc, "no-cache") || strings.Contains(cc, "no-store") ||
		strings.Contains(strings.ToLower(r.Header.Get("Pragma")), "no-cache") {
		return false
	}
	p := r.URL.Path
	if strings.HasPrefix(p, "/wp-admin") ||
		strings.HasPrefix(p, "/wp-login.php") ||
		strings.HasPrefix(p, "/wp-cron.php") ||
		strings.HasPrefix(p, "/_gopress") ||
		strings.HasPrefix(p, "/wp-json/gopress/") ||
		strings.HasPrefix(p, "/wp-json/wc/store/v1/cart") ||
		strings.HasPrefix(p, "/wp-json/wc/store/v1/checkout") ||
		strings.HasPrefix(p, "/cart") ||
		strings.HasPrefix(p, "/checkout") ||
		strings.HasPrefix(p, "/my-account") ||
		strings.HasPrefix(p, "/wp-content/") ||
		strings.HasPrefix(p, "/wp-includes/") {
		return false
	}
	q := r.URL.Query()
	if q.Get("preview") == "true" || q.Get("preview") == "1" || q.Get("nocache") == "1" ||
		q.Has("wc-ajax") || q.Has("add-to-cart") || q.Has("remove_item") ||
		q.Has("apply_coupon") || q.Has("elementor-preview") || q.Has("customize_changeset_uuid") {
		return false
	}
	// Never cache any request carrying WordPress auth/comment or dynamic e-commerce session cookies
	for _, c := range r.Cookies() {
		name := strings.ToLower(c.Name)
		if strings.HasPrefix(name, "wordpress_logged_in_") ||
			strings.HasPrefix(name, "wordpress_sec_") ||
			strings.HasPrefix(name, "wp-postpass_") ||
			strings.HasPrefix(name, "comment_author_") ||
			strings.HasPrefix(name, "wp_woocommerce_session_") ||
			name == "woocommerce_items_in_cart" {
			return false
		}
	}
	return true
}

func decodeCachedPage(raw any) (cachedHTTPResponse, bool) {
	switch v := raw.(type) {
	case cachedHTTPResponse:
		return v, true
	case map[string]any:
		b, err := json.Marshal(v)
		if err != nil {
			return cachedHTTPResponse{}, false
		}
		var out cachedHTTPResponse
		if err := json.Unmarshal(b, &out); err != nil {
			return cachedHTTPResponse{}, false
		}
		return out, out.Status > 0
	}
	return cachedHTTPResponse{}, false
}

type pageCaptureWriter struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
	buf         bytes.Buffer
}

func (w *pageCaptureWriter) WriteHeader(code int) {
	if w.wroteHeader {
		return
	}
	w.status = code
	w.wroteHeader = true
	w.Header().Set("X-GoPress-Cache", "MISS")
	w.ResponseWriter.WriteHeader(code)
}

func (w *pageCaptureWriter) Write(p []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	w.buf.Write(p)
	return w.ResponseWriter.Write(p)
}
