package cache

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
)

const PageCacheGroup = "page_edge"

type cachedHTTPResponse struct {
	Status      int    `json:"status"`
	ContentType string `json:"content_type"`
	Body        string `json:"body"`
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

// PageCache wraps an http.Handler with a WordPress-safe full-page & public REST edge cache
// backed by any ObjectCache (Valkey, Redis, Dragonfly, KeyDB, or Go LRU MemoryCache).
type PageCache struct {
	store      ObjectCache
	ttlSeconds int64

	hits     atomic.Int64
	misses   atomic.Int64
	bypasses atomic.Int64
	purges   atomic.Int64
}

// NewPageCache builds a WordPress-aware full-page edge cache. ttlSeconds <= 0 disables caching.
func NewPageCache(store ObjectCache, ttlSeconds int64) *PageCache {
	return &PageCache{
		store:      store,
		ttlSeconds: ttlSeconds,
	}
}

// PurgeAll flushes every cached public page & REST fragment across the shared ObjectCache.
func (pc *PageCache) PurgeAll() {
	if pc == nil || pc.store == nil {
		return
	}
	pc.store.FlushGroup(PageCacheGroup)
	pc.purges.Add(1)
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

		cacheKey := r.Method + ":" + r.URL.RequestURI()
		if raw, ok := pc.store.Get(cacheKey, PageCacheGroup); ok {
			if entry, decoded := decodeCachedPage(raw); decoded {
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

		// Cache miss: capture response body & headers
		rec := &pageCaptureWriter{
			ResponseWriter: w,
			status:         http.StatusOK,
		}
		next.ServeHTTP(rec, r)

		pc.misses.Add(1)
		// Only cache clean 200 responses that didn't emit Set-Cookie or explicit no-store
		if rec.status == http.StatusOK &&
			rec.Header().Get("Set-Cookie") == "" &&
			!strings.Contains(strings.ToLower(rec.Header().Get("Cache-Control")), "no-store") &&
			rec.buf.Len() > 0 && rec.buf.Len() <= 2<<20 {
			entry := cachedHTTPResponse{
				Status:      rec.status,
				ContentType: rec.Header().Get("Content-Type"),
				Body:        rec.buf.String(),
			}
			pc.store.Set(cacheKey, PageCacheGroup, entry, pc.ttlSeconds)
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
	p := r.URL.Path
	if strings.HasPrefix(p, "/wp-admin") ||
		strings.HasPrefix(p, "/wp-login.php") ||
		strings.HasPrefix(p, "/wp-cron.php") ||
		strings.HasPrefix(p, "/_gopress") ||
		strings.HasPrefix(p, "/wp-json/gopress/") ||
		strings.HasPrefix(p, "/wp-content/") ||
		strings.HasPrefix(p, "/wp-includes/") {
		return false
	}
	q := r.URL.Query()
	if q.Get("preview") == "true" || q.Get("nocache") == "1" {
		return false
	}
	// Never cache any request carrying WordPress auth/comment cookies
	for _, c := range r.Cookies() {
		name := strings.ToLower(c.Name)
		if strings.HasPrefix(name, "wordpress_logged_in_") ||
			strings.HasPrefix(name, "wordpress_sec_") ||
			strings.HasPrefix(name, "wp-postpass_") ||
			strings.HasPrefix(name, "comment_author_") {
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
