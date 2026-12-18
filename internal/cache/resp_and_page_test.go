package cache

import (
	"bufio"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// startMockRESPServer runs a minimal in-process Valkey/Redis RESP2 server for deterministic CI unit tests.
func startMockRESPServer(t *testing.T) (string, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	store := map[string]string{}

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				r := bufio.NewReader(c)
				w := bufio.NewWriter(c)
				for {
					val, err := readRESPValue(r)
					if err != nil {
						return
					}
					arr, ok := val.([]any)
					if !ok || len(arr) == 0 {
						return
					}
					cmd := strings.ToUpper(fmt.Sprint(arr[0]))
					mu.Lock()
					switch cmd {
					case "PING":
						_, _ = w.WriteString("+PONG\r\n")
					case "AUTH", "SELECT":
						_, _ = w.WriteString("+OK\r\n")
					case "GET":
						k := fmt.Sprint(arr[1])
						if v, ok := store[k]; ok {
							_, _ = fmt.Fprintf(w, "$%d\r\n%s\r\n", len(v), v)
						} else {
							_, _ = w.WriteString("$-1\r\n")
						}
					case "SET":
						k := fmt.Sprint(arr[1])
						v := fmt.Sprint(arr[2])
						hasNX, hasXX := false, false
						for _, a := range arr[3:] {
							u := strings.ToUpper(fmt.Sprint(a))
							if u == "NX" {
								hasNX = true
							}
							if u == "XX" {
								hasXX = true
							}
						}
						_, exists := store[k]
						if (hasNX && exists) || (hasXX && !exists) {
							_, _ = w.WriteString("$-1\r\n")
						} else {
							store[k] = v
							_, _ = w.WriteString("+OK\r\n")
						}
					case "DEL":
						var n int64
						for _, a := range arr[1:] {
							k := fmt.Sprint(a)
							if _, ok := store[k]; ok {
								delete(store, k)
								n++
							}
						}
						_, _ = fmt.Fprintf(w, ":%d\r\n", n)
					case "DBSIZE":
						_, _ = fmt.Fprintf(w, ":%d\r\n", len(store))
					case "SCAN":
						pattern := "*"
						for i := 2; i+1 < len(arr); i++ {
							if strings.ToUpper(fmt.Sprint(arr[i])) == "MATCH" {
								pattern = strings.TrimSuffix(fmt.Sprint(arr[i+1]), "*")
							}
						}
						var matched []string
						for k := range store {
							if pattern == "*" || strings.HasPrefix(k, pattern) {
								matched = append(matched, k)
							}
						}
						_, _ = fmt.Fprintf(w, "*2\r\n$1\r\n0\r\n*%d\r\n", len(matched))
						for _, mk := range matched {
							_, _ = fmt.Fprintf(w, "$%d\r\n%s\r\n", len(mk), mk)
						}
					default:
						_, _ = w.WriteString("-ERR unsupported\r\n")
					}
					mu.Unlock()
					_ = w.Flush()
				}
			}(conn)
		}
	}()

	return ln.Addr().String(), func() { _ = ln.Close() }
}

func TestRESPCacheValkeyProtocolAndPageCache(t *testing.T) {
	addr, stop := startMockRESPServer(t)
	defer stop()

	rc, err := NewRESPCache(RESPConfig{
		URL:       "valkey://" + addr + "/0",
		KeyPrefix: "gp_test:",
	})
	if err != nil {
		t.Fatalf("NewRESPCache failed: %v", err)
	}
	defer rc.Close()

	// 1. ObjectCache CRUD over Valkey RESP2
	if !rc.Set("greeting", "default", "hello-valkey", 60) {
		t.Fatal("Set failed")
	}
	if v, ok := rc.Get("greeting", "default"); !ok || v != "hello-valkey" {
		t.Fatalf("Get mismatch: %v (%v)", v, ok)
	}
	if rc.Add("greeting", "default", "overwrite", 60) {
		t.Fatal("Add (NX) should fail on existing key")
	}
	if !rc.Replace("greeting", "default", "updated", 60) {
		t.Fatal("Replace (XX) should succeed on existing key")
	}
	if !rc.Delete("greeting", "default") {
		t.Fatal("Delete should return true")
	}

	// 2. Full-Page Edge Cache backed by Valkey RESP2
	pc := NewPageCache(rc, 60)
	var originHits atomic.Int32
	origin := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := originHits.Add(1)
		w.Header().Set("Content-Type", "text/html; charset=UTF-8")
		_, _ = fmt.Fprintf(w, "<h1>Render #%d</h1>", n)
	})
	handler := pc.Middleware(origin)

	// First anonymous GET -> MISS
	w1 := httptest.NewRecorder()
	handler.ServeHTTP(w1, httptest.NewRequest(http.MethodGet, "/", nil))
	if w1.Header().Get("X-GoPress-Cache") != "MISS" || originHits.Load() != 1 {
		t.Fatalf("expected MISS and 1 origin hit, got %q hits=%d", w1.Header().Get("X-GoPress-Cache"), originHits.Load())
	}

	// Second anonymous GET -> HIT (zero origin calls!)
	w2 := httptest.NewRecorder()
	handler.ServeHTTP(w2, httptest.NewRequest(http.MethodGet, "/", nil))
	if w2.Header().Get("X-GoPress-Cache") != "HIT" || originHits.Load() != 1 || w2.Body.String() != "<h1>Render #1</h1>" {
		t.Fatalf("expected HIT with cached body, got hdr=%q hits=%d body=%q", w2.Header().Get("X-GoPress-Cache"), originHits.Load(), w2.Body.String())
	}

	// Logged-in WordPress cookie MUST BYPASS cache!
	reqAuth := httptest.NewRequest(http.MethodGet, "/", nil)
	reqAuth.AddCookie(&http.Cookie{Name: "wordpress_logged_in_abc123", Value: "admin|123"})
	w3 := httptest.NewRecorder()
	handler.ServeHTTP(w3, reqAuth)
	if w3.Header().Get("X-GoPress-Cache") != "BYPASS" || originHits.Load() != 2 {
		t.Fatalf("expected logged-in BYPASS, got hdr=%q hits=%d", w3.Header().Get("X-GoPress-Cache"), originHits.Load())
	}

	// PurgeAll -> next anonymous GET misses and re-renders!
	pc.PurgeAll()
	w4 := httptest.NewRecorder()
	handler.ServeHTTP(w4, httptest.NewRequest(http.MethodGet, "/", nil))
	if w4.Header().Get("X-GoPress-Cache") != "MISS" || originHits.Load() != 3 {
		t.Fatalf("expected MISS after PurgeAll, got hdr=%q hits=%d", w4.Header().Get("X-GoPress-Cache"), originHits.Load())
	}
}

func TestPageCacheSingleFlightAndEcommerceBypass(t *testing.T) {
	mem := NewMemoryCache(1024)
	pc := NewPageCache(mem, 60)

	var renders atomic.Int32
	origin := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		renders.Add(1)
		time.Sleep(40 * time.Millisecond)
		w.Header().Set("Content-Type", "text/html; charset=UTF-8")
		_, _ = fmt.Fprint(w, "<main>Shared SSR</main>")
	})
	handler := pc.Middleware(origin)

	// 16 concurrent cold requests to /shop/ must coalesce into 1 origin render via single-flight!
	const workers = 16
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/shop/", nil))
			if rec.Code != 200 || rec.Body.String() != "<main>Shared SSR</main>" {
				t.Errorf("unexpected singleflight response: code=%d body=%q", rec.Code, rec.Body.String())
			}
		}()
	}
	wg.Wait()
	if renders.Load() != 1 {
		t.Fatalf("expected single-flight to coalesce 16 concurrent cold misses into 1 render, got %d", renders.Load())
	}

	// Dynamic e-commerce paths & cart cookies MUST bypass page cache
	for _, bypassPath := range []string{"/cart/", "/checkout/", "/my-account/", "/wp-json/wc/store/v1/cart", "/shop/?add-to-cart=1"} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, bypassPath, nil))
		if rec.Header().Get("X-GoPress-Cache") != "BYPASS" {
			t.Errorf("expected BYPASS for %s, got %q", bypassPath, rec.Header().Get("X-GoPress-Cache"))
		}
	}
	reqCartCookie := httptest.NewRequest(http.MethodGet, "/shop/", nil)
	reqCartCookie.AddCookie(&http.Cookie{Name: "woocommerce_items_in_cart", Value: "1"})
	recCookie := httptest.NewRecorder()
	handler.ServeHTTP(recCookie, reqCartCookie)
	if recCookie.Header().Get("X-GoPress-Cache") != "BYPASS" {
		t.Errorf("expected BYPASS for cart cookie, got %q", recCookie.Header().Get("X-GoPress-Cache"))
	}

	// Regression test: concurrent requests hitting an uncacheable (Set-Cookie) response must never double-unlock!
	setCookieOrigin := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(20 * time.Millisecond)
		w.Header().Set("Set-Cookie", "sess=1; Path=/")
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprint(w, "session")
	})
	hCookie := NewPageCache(NewMemoryCache(64), 60).Middleware(setCookieOrigin)
	var wg2 sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg2.Add(1)
		go func() {
			defer wg2.Done()
			rec := httptest.NewRecorder()
			hCookie.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/dynamic-cookie", nil))
			if rec.Code != 200 {
				t.Errorf("expected 200, got %d", rec.Code)
			}
		}()
	}
	wg2.Wait()
}

func TestPageCacheVersionInvalidationAndImpureGuard(t *testing.T) {
	mem := NewMemoryCache(1024)
	pc := NewPageCache(mem, 60)

	var ver atomic.Int64
	ver.Store(1)
	pc.SetVersionFunc(func() string {
		return fmt.Sprintf("v%d", ver.Load())
	})

	var renders atomic.Int32
	var emitImpure atomic.Bool
	var mutateMidRender atomic.Bool
	origin := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n := renders.Add(1)
		if emitImpure.Load() {
			w.Header().Set("X-GoPress-Memo", "IMPURE:db_write")
		}
		if mutateMidRender.Load() {
			ver.Add(1)
		}
		w.Header().Set("Content-Type", "text/html; charset=UTF-8")
		_, _ = fmt.Fprintf(w, "<main>Render %d (v%d)</main>", n, ver.Load())
	})
	handler := pc.Middleware(origin)

	// 1. Cold MISS -> warm HIT under v1
	w1 := httptest.NewRecorder()
	handler.ServeHTTP(w1, httptest.NewRequest(http.MethodGet, "/product/kit/", nil))
	if w1.Header().Get("X-GoPress-Cache") != "MISS" || renders.Load() != 1 {
		t.Fatalf("expected MISS, got %q renders=%d", w1.Header().Get("X-GoPress-Cache"), renders.Load())
	}
	w2 := httptest.NewRecorder()
	handler.ServeHTTP(w2, httptest.NewRequest(http.MethodGet, "/product/kit/", nil))
	if w2.Header().Get("X-GoPress-Cache") != "HIT" || renders.Load() != 1 {
		t.Fatalf("expected HIT, got %q renders=%d", w2.Header().Get("X-GoPress-Cache"), renders.Load())
	}

	// 2. Version bump immediately invalidates without explicit PurgeAll (zero staleness)
	ver.Store(2)
	w3 := httptest.NewRecorder()
	handler.ServeHTTP(w3, httptest.NewRequest(http.MethodGet, "/product/kit/", nil))
	if w3.Header().Get("X-GoPress-Cache") != "MISS" || renders.Load() != 2 || !strings.Contains(w3.Body.String(), "Render 2") {
		t.Fatalf("expected fresh MISS after version bump, got hdr=%q renders=%d body=%q", w3.Header().Get("X-GoPress-Cache"), renders.Load(), w3.Body.String())
	}

	// 3. Cache-Control: no-cache bypasses cleanly
	reqNC := httptest.NewRequest(http.MethodGet, "/product/kit/", nil)
	reqNC.Header.Set("Cache-Control", "no-cache")
	wNC := httptest.NewRecorder()
	handler.ServeHTTP(wNC, reqNC)
	if wNC.Header().Get("X-GoPress-Cache") != "BYPASS" || renders.Load() != 3 {
		t.Fatalf("expected BYPASS on Cache-Control: no-cache, got %q renders=%d", wNC.Header().Get("X-GoPress-Cache"), renders.Load())
	}

	// 4. IMPURE response must NEVER be cached
	emitImpure.Store(true)
	wImp1 := httptest.NewRecorder()
	handler.ServeHTTP(wImp1, httptest.NewRequest(http.MethodGet, "/impure-page/", nil))
	wImp2 := httptest.NewRecorder()
	handler.ServeHTTP(wImp2, httptest.NewRequest(http.MethodGet, "/impure-page/", nil))
	if wImp2.Header().Get("X-GoPress-Cache") != "MISS" || renders.Load() != 5 {
		t.Fatalf("expected IMPURE response never cached, got %q renders=%d", wImp2.Header().Get("X-GoPress-Cache"), renders.Load())
	}
	emitImpure.Store(false)

	// 5. Mid-render version mutation must NEVER cache stale snapshot under pre-mutation key
	mutateMidRender.Store(true)
	wMut1 := httptest.NewRecorder()
	handler.ServeHTTP(wMut1, httptest.NewRequest(http.MethodGet, "/mid-mut/", nil))
	mutateMidRender.Store(false)
	wMut2 := httptest.NewRecorder()
	handler.ServeHTTP(wMut2, httptest.NewRequest(http.MethodGet, "/mid-mut/", nil))
	if wMut2.Header().Get("X-GoPress-Cache") != "MISS" || renders.Load() != 7 {
		t.Fatalf("expected mid-render mutation never cached, got %q renders=%d", wMut2.Header().Get("X-GoPress-Cache"), renders.Load())
	}
}
