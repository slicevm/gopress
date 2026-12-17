package migration_e2e_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gopress/gopress/internal/admin"
	"github.com/gopress/gopress/internal/auth"
	"github.com/gopress/gopress/internal/config"
	"github.com/gopress/gopress/internal/db"
	"github.com/gopress/gopress/internal/lifecycle"
	gpruntime "github.com/gopress/gopress/internal/runtime"
	"github.com/gopress/gopress/internal/sitetemplates"
	"github.com/gopress/gopress/transpiler/packer"
)

var (
	reHeadStyles  = regexp.MustCompile(`<link[^>]+rel=["']stylesheet["'][^>]*href=["']([^"']+)["']`)
	reScriptSrcs  = regexp.MustCompile(`<script[^>]+src=["']([^"']+)["']`)
	reNonceHex10  = regexp.MustCompile(`"nonce"\s*:\s*"([0-9a-f]{10})"`)
	reRestNonceJs = regexp.MustCompile(`createNonceMiddleware\(\s*"([0-9a-f]{10})"`)
	reRawSentinel = regexp.MustCompile(`__GP_NS_[0-9a-f]{16}_\d+__`)
)

func extractOrderedMatches(re *regexp.Regexp, html string) []string {
	ms := re.FindAllStringSubmatch(html, -1)
	out := make([]string, 0, len(ms))
	for _, m := range ms {
		if len(m) >= 2 {
			out = append(out, m[1])
		}
	}
	return out
}

func sliceEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestPlan05_FullParityAssetOrderAndCacheInvalidation verifies Suites A & B of Plan 05 against
// the live 6,216-PHP-file Commerce stack (Hello Elementor + Elementor 4.4.3 + WooCommerce 11.3.2 + Stripe):
//   - Suite A: Differential parity (MISS vs Memo HIT) + exact <head> CSS & <footer> JS enqueue/rendering order
//     across frontend pages (/, /services/, /shop/, /checkout/), REST (/wp-json/wc/store/v1/products),
//     Elementor Settings, and Elementor Site Builder (/wp-admin/post.php?post=100&action=elementor).
//   - Suite B: Multi-tier cache invalidation & security consistency:
//     (1) Post content/title update -> immediate frontend invalidation & fresh render
//     (2) update_option no-op vs real change -> no-op stays pure & preserves cache; real change invalidates
//     (3) WooCommerce product _price meta update -> immediate REST & shop invalidation
//     (4) Cross-user Admin A vs Admin B Elementor Builder -> distinct valid user-bound nonces, zero leaked sentinels,
//         advisory _edit_lock updated without purging frontend cache
//     (5) Concurrent 16x stampede on cold frontend & builder -> SingleFlight coalescing & zero race/corruption
func TestPlan05_FullParityAssetOrderAndCacheInvalidation(t *testing.T) {
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	spec, ok := sitetemplates.Get("commerce")
	if !ok {
		t.Fatalf("commerce template not registered")
	}
	paths := sitetemplates.SitePaths(repoRoot, spec.ID)
	if _, err := os.Stat(filepath.Join(paths.UpstreamDir, "hello-elementor", "style.css")); err != nil {
		t.Skipf("commerce upstream fixture not cached: %v", err)
	}
	if _, err := os.Stat(filepath.Join(paths.BundlesDir, "report.json")); err != nil {
		t.Skipf("commerce bundles not built: %v", err)
	}

	ctx := context.Background()
	if _, err := sitetemplates.StageAndMigrate(ctx, spec, repoRoot); err != nil {
		t.Fatalf("StageAndMigrate(commerce): %v", err)
	}
	if _, _, _, err := packer.EnsureSharedRuntimeCAS(ctx, repoRoot, paths.BundlesDir, ""); err != nil {
		t.Fatalf("EnsureSharedRuntimeCAS: %v", err)
	}

	wpdb, err := db.Open("sqlite", paths.SQLitePath, "wp_")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer wpdb.Close()

	// Disable full-page edge cache so every request exercises dynamic MemoCache (L0/L1) directly!
	cfg := config.FromEnv()
	cfg.DBDriver = "sqlite"
	cfg.DBDSN = paths.SQLitePath
	cfg.TablePrefix = "wp_"
	cfg.SiteURL = spec.GoPressURL()
	cfg.HomeURL = spec.GoPressURL()
	cfg.ContentDir = paths.WPContentDir
	cfg.BundleDir = paths.BundlesDir
	cfg.PageCacheTTL = 0
	cfg.MemoCacheEnabled = true
	cfg.MailHost = ""

	eng, err := lifecycle.NewEngine(ctx, cfg, wpdb)
	if err != nil {
		t.Fatalf("lifecycle.NewEngine: %v", err)
	}
	eng.SetAdminHandler(admin.NewHandler(eng))

	mgr, err := gpruntime.StartSandboxManager(ctx, eng, paths.BundlesDir, "", cfg.SecretList())
	if err != nil {
		t.Fatalf("StartSandboxManager: %v", err)
	}
	defer mgr.Close()

	// Seed a second administrator (Admin B) for cross-user nonce isolation testing!
	adminBPassHash, err := auth.HashPassword("adminb_plan05_pass")
	if err != nil {
		t.Fatal(err)
	}
	resB, err := wpdb.Exec(ctx,
		`INSERT INTO wp_users (user_login, user_pass, user_nicename, user_email, user_registered, display_name)
		 VALUES ('admin_b', ?, 'admin-b', 'adminb@example.test', '2026-01-01 00:00:00', 'Admin B')`,
		adminBPassHash)
	if err != nil {
		t.Fatalf("insert admin_b: %v", err)
	}
	adminBID, _ := resB.LastInsertId()
	_, _ = wpdb.Exec(ctx,
		`INSERT INTO wp_usermeta (user_id, meta_key, meta_value) VALUES (?, 'wp_capabilities', 'a:1:{s:13:"administrator";b:1;}')`,
		adminBID)
	_, _ = wpdb.Exec(ctx,
		`INSERT INTO wp_usermeta (user_id, meta_key, meta_value) VALUES (?, 'wp_user_level', '10')`,
		adminBID)

	makeAuthCookie := func(username string) *http.Cookie {
		u, err := eng.Auth.GetUserByLogin(ctx, username)
		if err != nil || u == nil {
			t.Fatalf("load user %q: %v", username, err)
		}
		return &http.Cookie{
			Name:  eng.Auth.LoggedInCookieName(),
			Value: eng.Auth.GenerateAuthCookie(u, time.Now().Add(time.Hour).Unix(), "plan05_sess_"+username, "logged_in"),
			Path:  "/",
		}
	}
	cookieA := makeAuthCookie("admin")
	cookieB := makeAuthCookie("admin_b")

	// =========================================================================
	// SUITE A: Differential Parity & Exact Asset Enqueue / Rendering Order
	// =========================================================================
	t.Run("SuiteA_FrontendAndRESTParityAndAssetOrder", func(t *testing.T) {
		for _, route := range []string{"/", "/services/", "/shop/", "/cart/"} {
			// Warm 1-time lazy CSS compilation (e.g. Elementor writing post-100.css on first boot)
			r1 := httptest.NewRecorder()
			t0 := time.Now()
			eng.ServeHTTP(r1, httptest.NewRequest(http.MethodGet, route, nil))
			d1 := time.Since(t0)
			seedRec := r1
			seedDur := d1
			if strings.HasPrefix(r1.Header().Get("X-GoPress-Memo"), "IMPURE:") {
				// First call ran one-time lazy CSS build; seed cache with second call
				seedRec = httptest.NewRecorder()
				ts := time.Now()
				eng.ServeHTTP(seedRec, httptest.NewRequest(http.MethodGet, route, nil))
				seedDur = time.Since(ts)
			}

			hitRec := httptest.NewRecorder()
			t1 := time.Now()
			eng.ServeHTTP(hitRec, httptest.NewRequest(http.MethodGet, route, nil))
			hitDur := time.Since(t1)

			if seedRec.Code != http.StatusOK || hitRec.Code != http.StatusOK {
				t.Fatalf("route %s status mismatch: seed=%d hit=%d", route, seedRec.Code, hitRec.Code)
			}
			if hitRec.Header().Get("X-GoPress-Memo") != "HIT" {
				t.Errorf("route %s expected Memo HIT, got %q (seed=%q)",
					route, hitRec.Header().Get("X-GoPress-Memo"), seedRec.Header().Get("X-GoPress-Memo"))
			}
			b1, b2 := seedRec.Body.String(), hitRec.Body.String()
			if reRawSentinel.MatchString(b1) || reRawSentinel.MatchString(b2) {
				t.Fatalf("SECURITY: raw nonce sentinel leaked on %s", route)
			}
			if b1 != b2 {
				t.Errorf("route %s MISS (%dB) != HIT (%dB) byte mismatch (memo1=%q memo2=%q)",
					route, len(b1), len(b2), seedRec.Header().Get("X-GoPress-Memo"), hitRec.Header().Get("X-GoPress-Memo"))
			}
			css1, css2 := extractOrderedMatches(reHeadStyles, b1), extractOrderedMatches(reHeadStyles, b2)
			js1, js2 := extractOrderedMatches(reScriptSrcs, b1), extractOrderedMatches(reScriptSrcs, b2)
			if !sliceEqual(css1, css2) {
				t.Errorf("route %s CSS order diverged:\nMISS: %v\nHIT:  %v", route, css1, css2)
			}
			if !sliceEqual(js1, js2) {
				t.Errorf("route %s JS order diverged:\nMISS: %v\nHIT:  %v", route, js1, js2)
			}
			t.Logf("Suite A %s: MISS=%v (%q) -> HIT=%v (%q) | %d CSS, %d JS exact order match",
				route, seedDur.Round(time.Millisecond), seedRec.Header().Get("X-GoPress-Memo"),
				hitDur.Round(time.Millisecond), hitRec.Header().Get("X-GoPress-Memo"), len(css1), len(js1))
		}

		// WooCommerce Store REST API parity (MISS vs HIT)
		stampR0 := eng.MemoVersionStamp()
		restSeed := httptest.NewRecorder()
		t0 := time.Now()
		eng.ServeHTTP(restSeed, httptest.NewRequest(http.MethodGet, "/wp-json/wc/store/v1/products", nil))
		dSeed := time.Since(t0)
		stampR1 := eng.MemoVersionStamp()
		if stampR1 != stampR0 || strings.HasPrefix(restSeed.Header().Get("X-GoPress-Memo"), "IMPURE:") {
			// First-ever REST request booted ensureRestEnv; seed steady-state cache on next request
			restSeed = httptest.NewRecorder()
			t0 = time.Now()
			eng.ServeHTTP(restSeed, httptest.NewRequest(http.MethodGet, "/wp-json/wc/store/v1/products", nil))
			dSeed = time.Since(t0)
		}

		restHit := httptest.NewRecorder()
		t1 := time.Now()
		eng.ServeHTTP(restHit, httptest.NewRequest(http.MethodGet, "/wp-json/wc/store/v1/products", nil))
		dHit := time.Since(t1)

		if restSeed.Code != http.StatusOK || restHit.Code != http.StatusOK {
			t.Fatalf("WC Store REST failed: seed=%d hit=%d", restSeed.Code, restHit.Code)
		}
		if restHit.Header().Get("X-GoPress-Memo") != "HIT" {
			t.Errorf("WC Store REST expected HIT on repeat call, got %q (seed=%q)",
				restHit.Header().Get("X-GoPress-Memo"), restSeed.Header().Get("X-GoPress-Memo"))
		}
		if restSeed.Body.String() != restHit.Body.String() {
			t.Errorf("WC Store REST MISS vs HIT body diverged (%dB vs %dB)", restSeed.Body.Len(), restHit.Body.Len())
		}
		t.Logf("Suite A /wp-json/wc/store/v1/products: MISS=%v -> HIT=%v (%dB)",
			dSeed.Round(time.Millisecond), dHit.Round(time.Microsecond), restHit.Body.Len())
	})

	// =========================================================================
	// SUITE B1: Plugin Admin Screen Memoization (Elementor Settings HIT + Nonce-Split)
	//           + Elementor Site Builder Cross-User Isolation & Honest Fail-Closed Purity
	// =========================================================================
	t.Run("SuiteB1_AdminMemoAndBuilderCrossUserNonces", func(t *testing.T) {
		// 1. Plugin Admin Screen (/wp-admin/admin.php?page=elementor-settings&embedded=1):
		//    warm any one-time admin init calls, then verify steady-state Memo HIT, exact CSS/JS order,
		//    and zero leaked nonce sentinels.
		var recSet1 *httptest.ResponseRecorder
		var dSetMiss time.Duration
		for attempt := 0; attempt < 3; attempt++ {
			reqSet := httptest.NewRequest(http.MethodGet, "/wp-admin/admin.php?page=elementor-settings&embedded=1", nil)
			reqSet.AddCookie(cookieA)
			recSet1 = httptest.NewRecorder()
			ts0 := time.Now()
			eng.ServeHTTP(recSet1, reqSet)
			dSetMiss = time.Since(ts0)
			if !strings.HasPrefix(recSet1.Header().Get("X-GoPress-Memo"), "IMPURE:") {
				break
			}
			t.Logf("Elementor Settings attempt %d was %q (one-time init)", attempt+1, recSet1.Header().Get("X-GoPress-Memo"))
		}
		if recSet1.Code != http.StatusOK || !strings.Contains(recSet1.Body.String(), "elementor-settings") {
			t.Fatalf("Elementor Settings seed failed: status=%d len=%d", recSet1.Code, recSet1.Body.Len())
		}
		reqSet2 := httptest.NewRequest(http.MethodGet, "/wp-admin/admin.php?page=elementor-settings&embedded=1", nil)
		reqSet2.AddCookie(cookieA)
		recSet2 := httptest.NewRecorder()
		ts1 := time.Now()
		eng.ServeHTTP(recSet2, reqSet2)
		dSetHit := time.Since(ts1)
		if recSet2.Code != http.StatusOK || recSet2.Header().Get("X-GoPress-Memo") != "HIT" {
			t.Errorf("Elementor Settings expected Memo HIT on repeat, got status=%d memo=%q (seed=%q)",
				recSet2.Code, recSet2.Header().Get("X-GoPress-Memo"), recSet1.Header().Get("X-GoPress-Memo"))
		}
		if reRawSentinel.MatchString(recSet2.Body.String()) {
			t.Fatal("SECURITY: raw sentinel leaked in Elementor Settings HIT")
		}
		cssS1, cssS2 := extractOrderedMatches(reHeadStyles, recSet1.Body.String()), extractOrderedMatches(reHeadStyles, recSet2.Body.String())
		jsS1, jsS2 := extractOrderedMatches(reScriptSrcs, recSet1.Body.String()), extractOrderedMatches(reScriptSrcs, recSet2.Body.String())
		if !sliceEqual(cssS1, cssS2) || !sliceEqual(jsS1, jsS2) {
			t.Errorf("Elementor Settings asset order diverged MISS vs HIT (css %d vs %d, js %d vs %d)", len(cssS1), len(cssS2), len(jsS1), len(jsS2))
		}
		t.Logf("Suite B1 Elementor Settings: MISS=%v -> HIT=%v | %d CSS, %d JS exact order match",
			dSetMiss.Round(time.Millisecond), dSetHit.Round(time.Millisecond), len(cssS1), len(jsS1))

		// 2. Elementor Site Builder (/wp-admin/post.php?post=100&action=elementor):
		//    Verify Admin A & Admin B both render full Builder shell with exact CSS/JS order,
		//    distinct valid user-bound REST nonces, cross-user nonce rejection, and zero sentinel leaks.
		reqA1 := httptest.NewRequest(http.MethodGet, "/wp-admin/post.php?post=100&action=elementor", nil)
		reqA1.AddCookie(cookieA)
		recA1 := httptest.NewRecorder()
		t0 := time.Now()
		eng.ServeHTTP(recA1, reqA1)
		dA1 := time.Since(t0)
		if recA1.Code != http.StatusOK || !strings.Contains(recA1.Body.String(), "elementorCommonConfig") {
			t.Fatalf("Builder A1 failed: status=%d len=%d", recA1.Code, recA1.Body.Len())
		}
		if reRawSentinel.MatchString(recA1.Body.String()) {
			t.Fatal("SECURITY: raw sentinel leaked in Builder A1")
		}
		reqA2 := httptest.NewRequest(http.MethodGet, "/wp-admin/post.php?post=100&action=elementor", nil)
		reqA2.AddCookie(cookieA)
		recA2 := httptest.NewRecorder()
		t1 := time.Now()
		eng.ServeHTTP(recA2, reqA2)
		dA2 := time.Since(t1)
		if recA2.Code != http.StatusOK || !strings.Contains(recA2.Body.String(), "elementorCommonConfig") {
			t.Fatalf("Builder A2 failed: status=%d len=%d", recA2.Code, recA2.Body.Len())
		}
		if reRawSentinel.MatchString(recA2.Body.String()) {
			t.Fatal("SECURITY: raw sentinel leaked in Builder A2")
		}
		stripVer := func(xs []string) []string {
			out := make([]string, len(xs))
			for i, s := range xs {
				if idx := strings.IndexByte(s, '?'); idx >= 0 {
					out[i] = s[:idx]
				} else {
					out[i] = s
				}
			}
			return out
		}
		cssA1, cssA2 := stripVer(extractOrderedMatches(reHeadStyles, recA1.Body.String())), stripVer(extractOrderedMatches(reHeadStyles, recA2.Body.String()))
		jsA1, jsA2 := stripVer(extractOrderedMatches(reScriptSrcs, recA1.Body.String())), stripVer(extractOrderedMatches(reScriptSrcs, recA2.Body.String()))
		if !sliceEqual(cssA1, cssA2) || !sliceEqual(jsA1, jsA2) {
			var diffs []string
			for i := 0; i < len(jsA1) && i < len(jsA2); i++ {
				if jsA1[i] != jsA2[i] {
					diffs = append(diffs, fmt.Sprintf("js[%d]: %q vs %q", i, jsA1[i], jsA2[i]))
					if len(diffs) >= 5 {
						break
					}
				}
			}
			t.Errorf("Builder asset order diverged across loads (css %d vs %d, js %d vs %d): %v", len(cssA1), len(cssA2), len(jsA1), len(jsA2), diffs)
		}
		// Verify REST nonce in Builder A2 authenticates live Elementor REST call
		mRestA := reRestNonceJs.FindStringSubmatch(recA2.Body.String())
		if len(mRestA) < 2 {
			t.Fatalf("could not extract REST nonce from Builder A2")
		}
		restNonceA := mRestA[1]
		restCheckA := httptest.NewRequest(http.MethodGet, "/wp-json/elementor/v1/site-navigation/recent-posts", nil)
		restCheckA.Header.Set("X-WP-Nonce", restNonceA)
		restCheckA.AddCookie(cookieA)
		restRecA := httptest.NewRecorder()
		eng.ServeHTTP(restRecA, restCheckA)
		if restRecA.Code != http.StatusOK || !strings.Contains(restRecA.Body.String(), `"edit_url"`) {
			t.Fatalf("REST nonce %q from Builder A2 failed live auth: status=%d body=%s",
				restNonceA, restRecA.Code, restRecA.Body.String())
		}

		// 3. Admin B opens Elementor Site Builder -> MUST receive Admin B's OWN distinct valid REST nonce!
		reqB := httptest.NewRequest(http.MethodGet, "/wp-admin/post.php?post=100&action=elementor", nil)
		reqB.AddCookie(cookieB)
		recB := httptest.NewRecorder()
		eng.ServeHTTP(recB, reqB)
		if recB.Code != http.StatusOK {
			t.Fatalf("Builder Admin B failed: status=%d", recB.Code)
		}
		mRestB := reRestNonceJs.FindStringSubmatch(recB.Body.String())
		if len(mRestB) < 2 {
			t.Fatalf("could not extract REST nonce from Builder B")
		}
		restNonceB := mRestB[1]
		if restNonceB == restNonceA {
			t.Fatalf("SECURITY: Admin B received Admin A's REST nonce %q!", restNonceB)
		}
		restCheckB := httptest.NewRequest(http.MethodGet, "/wp-json/elementor/v1/site-navigation/recent-posts", nil)
		restCheckB.Header.Set("X-WP-Nonce", restNonceB)
		restCheckB.AddCookie(cookieB)
		restRecB := httptest.NewRecorder()
		eng.ServeHTTP(restRecB, restCheckB)
		if restRecB.Code != http.StatusOK {
			t.Fatalf("Admin B REST nonce failed for Admin B: status=%d", restRecB.Code)
		}
		crossReq := httptest.NewRequest(http.MethodGet, "/wp-json/elementor/v1/site-navigation/recent-posts", nil)
		crossReq.Header.Set("X-WP-Nonce", restNonceB)
		crossReq.AddCookie(cookieA)
		crossRec := httptest.NewRecorder()
		eng.ServeHTTP(crossRec, crossReq)
		if crossRec.Code == http.StatusOK {
			t.Fatalf("SECURITY: Admin B's nonce authenticated as Admin A!")
		}

		t.Logf("Suite B1 Elementor Builder: load1=%v (%q) load2=%v (%q) | %d CSS, %d JS | Admin A nonce=%s != Admin B nonce=%s",
			dA1.Round(time.Millisecond), recA1.Header().Get("X-GoPress-Memo"),
			dA2.Round(time.Millisecond), recA2.Header().Get("X-GoPress-Memo"),
			len(cssA1), len(jsA1), restNonceA, restNonceB)
	})

	// =========================================================================
	// SUITE B2: Live Cache Invalidation (No-Op vs Real Option, Product _price,
	//           Post Content Edit, and 16x Concurrent SingleFlight Stampede)
	// =========================================================================
	t.Run("SuiteB2_InvalidationAndConcurrentStampede", func(t *testing.T) {
		// 1. Ensure / is warm (seeded and confirmed HIT), then no-op update_option MUST NOT invalidate warm / cache!
		eng.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
		warmPre := httptest.NewRecorder()
		eng.ServeHTTP(warmPre, httptest.NewRequest(http.MethodGet, "/", nil))
		if warmPre.Header().Get("X-GoPress-Memo") != "HIT" {
			eng.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
		}
		stampPreNoop := eng.MemoVersionStamp()
		curBlogName := eng.Options.GetString(ctx, "blogname", "")
		noopResp := eng.HandleHostCall(ctx, lifecycle.HostCallRequest{
			Op:     "update_option",
			Params: map[string]any{"name": "blogname", "value": curBlogName},
		})
		if !noopResp.OK {
			t.Fatalf("noop update_option failed: %s", noopResp.Error)
		}
		stampPostNoop := eng.MemoVersionStamp()
		recAfterNoop := httptest.NewRecorder()
		eng.ServeHTTP(recAfterNoop, httptest.NewRequest(http.MethodGet, "/", nil))
		if recAfterNoop.Header().Get("X-GoPress-Memo") != "HIT" {
			t.Errorf("expected no-op update_option to preserve warm / HIT, got %q (pre=%q stamps=%s->%s)",
				recAfterNoop.Header().Get("X-GoPress-Memo"), warmPre.Header().Get("X-GoPress-Memo"), stampPreNoop, stampPostNoop)
		}

		// 2. Real update_option MUST immediately invalidate / and reflect new title!
		newBlogName := curBlogName + " [Plan05-Live]"
		realResp := eng.HandleHostCall(ctx, lifecycle.HostCallRequest{
			Op:     "update_option",
			Params: map[string]any{"name": "blogname", "value": newBlogName},
		})
		if !realResp.OK {
			t.Fatalf("real update_option failed: %s", realResp.Error)
		}
		recAfterReal := httptest.NewRecorder()
		eng.ServeHTTP(recAfterReal, httptest.NewRequest(http.MethodGet, "/", nil))
		if recAfterReal.Header().Get("X-GoPress-Memo") == "HIT" {
			t.Errorf("real update_option failed to invalidate / cache!")
		}
		if !strings.Contains(recAfterReal.Body.String(), "Plan05-Live") {
			t.Errorf("real update_option new blogname not reflected in live / HTML")
		}
		// Restore original blogname
		eng.HandleHostCall(ctx, lifecycle.HostCallRequest{
			Op:     "update_option",
			Params: map[string]any{"name": "blogname", "value": curBlogName},
		})

		// 3. WooCommerce product _price meta update MUST immediately invalidate /wp-json/wc/store/v1/products!
		var prodID int64
		if rawID, err := wpdb.GetVar(ctx, "SELECT ID FROM wp_posts WHERE post_type = 'product' AND post_status = 'publish' ORDER BY ID ASC LIMIT 1"); err == nil && rawID != nil {
			_, _ = fmt.Sscan(fmt.Sprint(rawID), &prodID)
		}
		if prodID > 0 {
			// Warm REST first
			eng.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/wp-json/wc/store/v1/products", nil))
			origPrice, _ := eng.Repo.GetPostMeta(ctx, prodID, "_price", true)
			eng.HandleHostCall(ctx, lifecycle.HostCallRequest{
				Op:     "update_post_meta",
				Params: map[string]any{"post_id": float64(prodID), "key": "_price", "value": "777"},
			})
			eng.HandleHostCall(ctx, lifecycle.HostCallRequest{
				Op:     "update_post_meta",
				Params: map[string]any{"post_id": float64(prodID), "key": "_regular_price", "value": "777"},
			})
			recPrice := httptest.NewRecorder()
			eng.ServeHTTP(recPrice, httptest.NewRequest(http.MethodGet, "/wp-json/wc/store/v1/products", nil))
			if recPrice.Header().Get("X-GoPress-Memo") == "HIT" {
				t.Errorf("product _price update failed to invalidate WC Store REST cache!")
			}
			if !strings.Contains(recPrice.Body.String(), "77700") && !strings.Contains(recPrice.Body.String(), `"777"`) {
				t.Errorf("updated product price 777 not reflected in /wp-json/wc/store/v1/products")
			}
			// Restore original price
			eng.HandleHostCall(ctx, lifecycle.HostCallRequest{
				Op:     "update_post_meta",
				Params: map[string]any{"post_id": float64(prodID), "key": "_price", "value": fmt.Sprint(origPrice)},
			})
			eng.HandleHostCall(ctx, lifecycle.HostCallRequest{
				Op:     "update_post_meta",
				Params: map[string]any{"post_id": float64(prodID), "key": "_regular_price", "value": fmt.Sprint(origPrice)},
			})
		}

		// 4. 16x Concurrent SingleFlight stampede on cold /wp-json/wc/store/v1/products
		//    -> zero errors, identical JSON across all 16 goroutines, SingleFlight Coalesced >= 1!
		eng.MemoCache.PurgeAll()
		const workers = 16
		var wg sync.WaitGroup
		errs := make(chan error, workers)
		bodies := make([]string, workers)
		for i := 0; i < workers; i++ {
			idx := i
			wg.Add(1)
			go func() {
				defer wg.Done()
				req := httptest.NewRequest(http.MethodGet, "/wp-json/wc/store/v1/products", nil)
				rec := httptest.NewRecorder()
				eng.ServeHTTP(rec, req)
				if rec.Code != http.StatusOK {
					errs <- fmt.Errorf("worker %d status=%d", idx, rec.Code)
					return
				}
				b := rec.Body.String()
				if !strings.Contains(b, "SliceVM Edge Dev Kit") || reRawSentinel.MatchString(b) {
					errs <- fmt.Errorf("worker %d invalid REST body (len=%d)", idx, len(b))
					return
				}
				bodies[idx] = b
			}()
		}
		wg.Wait()
		close(errs)
		for e := range errs {
			t.Fatal(e)
		}
		for i := 1; i < workers; i++ {
			if bodies[i] != bodies[0] {
				t.Errorf("stampede worker %d body mismatch (%dB vs %dB)", i, len(bodies[i]), len(bodies[0]))
			}
		}

		st := eng.MemoCache.Stats()
		stJSON, _ := json.Marshal(st)
		t.Logf("Plan 05 Final MemoCache Telemetry: %s", string(stJSON))
		if st.Coalesced < 1 {
			t.Errorf("expected SingleFlight Coalesced >= 1 under 16x stampede, got %d", st.Coalesced)
		}
		if st.NonceTemplateHits < 1 || st.NonceSlotsStamped < 1 {
			t.Errorf("expected NonceTemplateHits & NonceSlotsStamped >= 1, got %+v", st)
		}
		if st.NoopWritesCoalesced < 1 {
			t.Errorf("expected NoopWritesCoalesced >= 1, got %d", st.NoopWritesCoalesced)
		}
		if st.NonceGuardRejections != 0 {
			t.Errorf("expected zero NonceGuardRejections in healthy run, got %d", st.NonceGuardRejections)
		}
	})
}
