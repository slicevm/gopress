package migration_e2e_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/gopress/gopress/internal/admin"
	"github.com/gopress/gopress/internal/config"
	"github.com/gopress/gopress/internal/db"
	"github.com/gopress/gopress/internal/lifecycle"
	"github.com/gopress/gopress/internal/phpser"
	gpruntime "github.com/gopress/gopress/internal/runtime"
	"github.com/gopress/gopress/internal/sitetemplates"
	"github.com/gopress/gopress/transpiler/packer"
)

// TestCommerceGitHubSiteEndToEndMigration executes a full zero-manual-step migration & live
// SliceVM boot test on our massive 6,216-PHP-file Elementor + WooCommerce + Stripe stack:
//   - https://github.com/elementor/hello-theme (Hello Elementor theme, 60 PHP files)
//   - https://github.com/elementor/elementor (Elementor 4.4.3 Page Builder, 2,267 PHP files)
//   - WooCommerce 11.3.2 (3,660 PHP files)
//   - https://github.com/woocommerce/woocommerce-gateway-stripe (Stripe Gateway 11.3.0, 229 PHP files)
func TestCommerceGitHubSiteEndToEndMigration(t *testing.T) {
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
		t.Skipf("commerce upstream fixture not cached at %s (run `gopress-site stage commerce` first): %v", paths.UpstreamDir, err)
	}
	if _, err := os.Stat(filepath.Join(paths.BundlesDir, "report.json")); err != nil {
		t.Skipf("commerce bundles not built at %s (run `gopress-site stage commerce` first): %v", paths.BundlesDir, err)
	}

	ctx := context.Background()

	// 1. Stage & migrate via importer.MigrateLocalBackup into SQLite + wp-content
	migRep, err := sitetemplates.StageAndMigrate(ctx, spec, repoRoot)
	if err != nil {
		t.Fatalf("StageAndMigrate(commerce) failed: %v", err)
	}
	t.Logf("Commerce Migration Report: %d files, %d SQL stmts, %d URL rewrites, %d themes, %d plugins in %dms",
		migRep.FilesExtracted, migRep.SQLStatements, migRep.URLRewrites, len(migRep.Themes), len(migRep.Plugins), migRep.DurationMs)
	if migRep.FilesExtracted < 8000 {
		t.Fatalf("expected >=8000 extracted files for Hello Elementor+Elementor+WooCommerce+Stripe, got %d", migRep.FilesExtracted)
	}
	if migRep.URLRewrites < 3 {
		t.Fatalf("expected >=3 rewritten URL rows, got %d", migRep.URLRewrites)
	}

	// 2. Verify PHP-serialization-safe URL rewrite on atelier_commerce_config & valid Stripe gateway settings
	wpdb, err := db.Open("sqlite", paths.SQLitePath, "wp_")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer wpdb.Close()

	rawCfg, err := wpdb.GetVar(ctx, "SELECT option_value FROM wp_options WHERE option_name = 'atelier_commerce_config'")
	if err != nil || rawCfg == nil {
		t.Fatalf("read atelier_commerce_config: %v", err)
	}
	cfgStr := fmt.Sprint(rawCfg)
	if strings.Contains(cfgStr, spec.OldSiteURL) {
		t.Fatalf("old site URL leaked into serialized option: %s", cfgStr)
	}
	unser, err := phpser.Unserialize(cfgStr)
	if err != nil {
		t.Fatalf("corrupted PHP serialized option after URL rewrite: %v (raw=%s)", err, cfgStr)
	}
	om, ok := unser.(*phpser.OrderedMap)
	if !ok {
		t.Fatalf("expected *phpser.OrderedMap, got %T", unser)
	}
	if gotShop, _ := om.Get("shop_url"); gotShop != spec.GoPressURL()+"/shop/" {
		t.Fatalf("unexpected rewritten shop_url: %v", gotShop)
	}

	rawStripe, err := wpdb.GetVar(ctx, "SELECT option_value FROM wp_options WHERE option_name = 'woocommerce_stripe_settings'")
	if err != nil || rawStripe == nil {
		t.Fatalf("read woocommerce_stripe_settings: %v", err)
	}
	if _, err := phpser.Unserialize(fmt.Sprint(rawStripe)); err != nil {
		t.Fatalf("corrupted woocommerce_stripe_settings: %v", err)
	}

	// Refresh shared gopress-runtime.cas if runtime TS sources changed (content-hash cached, ~10ms on cache hit)
	if _, _, _, err := packer.EnsureSharedRuntimeCAS(ctx, repoRoot, paths.BundlesDir, ""); err != nil {
		t.Fatalf("EnsureSharedRuntimeCAS: %v", err)
	}

	// 3. Boot live GoPress lifecycle.Engine + 3 Warm Isolated SliceVM Sandboxes (hello-elementor, elementor, woocommerce+stripe)
	cfg := config.FromEnv()
	cfg.DBDriver = "sqlite"
	cfg.DBDSN = paths.SQLitePath
	cfg.TablePrefix = "wp_"
	cfg.SiteURL = spec.GoPressURL()
	cfg.HomeURL = spec.GoPressURL()
	cfg.ContentDir = paths.WPContentDir
	cfg.BundleDir = paths.BundlesDir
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

	// Verify WooCommerce + Elementor CPTs and shortcodes registered
	ptMap := map[string]bool{}
	for _, pt := range eng.Repo.PostTypes() {
		ptMap[pt.Name] = true
	}
	for _, wantCPT := range []string{"product", "shop_order", "elementor_library"} {
		if !ptMap[wantCPT] {
			t.Errorf("expected registered CPT %q, got %v", wantCPT, ptMap)
		}
	}

	// 4. Verify core static /wp-includes/js/jquery/jquery.min.js serves HTTP 200
	jqRec := httptest.NewRecorder()
	eng.ServeHTTP(jqRec, httptest.NewRequest(http.MethodGet, "/wp-includes/js/jquery/jquery.min.js", nil))
	if jqRec.Code != http.StatusOK || jqRec.Body.Len() < 10000 {
		t.Errorf("GET /wp-includes/js/jquery/jquery.min.js expected HTTP 200 (>10KB), got %d (%d bytes)", jqRec.Code, jqRec.Body.Len())
	}

	// 5. Verify live Elementor Flexbox + WooCommerce + Store API routes
	for _, rt := range spec.Routes {
		rec := httptest.NewRecorder()
		eng.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, rt.Path, nil))
		body := rec.Body.String()
		if rt.Path == "/checkout/" && rec.Code == http.StatusFound {
			// Canonical WooCommerce behavior: empty-cart /checkout/ redirects 302 -> /cart/ (stateful checkout verified in step 7).
			loc := rec.Header().Get("Location")
			if !strings.Contains(loc, "/cart") {
				t.Errorf("GET /checkout/ (empty cart) expected redirect to /cart/, got Location=%q", loc)
			}
			t.Logf("[HTTP] GET %-34s -> %d (Location: %s) OK", rt.Path, rec.Code, loc)
			continue
		}
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s expected HTTP 200, got %d (len=%d)", rt.Path, rec.Code, len(body))
			continue
		}
		if strings.Contains(body, spec.OldSiteURL) {
			t.Errorf("GET %s leaked un-rewritten old URL %s", rt.Path, spec.OldSiteURL)
		}
		for _, tok := range rt.MustContain {
			if !strings.Contains(body, tok) {
				t.Errorf("GET %s missing expected content %q (len=%d)", rt.Path, tok, len(body))
			}
		}
		t.Logf("[HTTP] GET %-34s -> %d (%6d bytes) OK", rt.Path, rec.Code, len(body))
	}

	// 6. Verify Elementor compiled real CSS files to wp-content/uploads/elementor/css/
	for _, cssName := range []string{"post-99.css", "post-100.css", "post-101.css"} {
		p := filepath.Join(paths.WPContentDir, "uploads", "elementor", "css", cssName)
		b, err := os.ReadFile(p)
		if err != nil || len(b) < 50 {
			t.Errorf("expected Elementor compiled CSS %s (>50B), got err=%v len=%d", cssName, err, len(b))
		}
	}

	// 7. Verify live stateful WooCommerce + Stripe checkout flow (/shop/?add-to-cart=301 -> /checkout/)
	addRec := httptest.NewRecorder()
	eng.ServeHTTP(addRec, httptest.NewRequest(http.MethodGet, "/shop/?add-to-cart=301", nil))
	cookies := addRec.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatalf("GET /shop/?add-to-cart=301 did not set WooCommerce session/cart cookies (status=%d headers=%v bodyLen=%d hasAdded=%v)",
			addRec.Code, addRec.Header(), addRec.Body.Len(), strings.Contains(addRec.Body.String(), "has been added to your cart"))
	}
	coReq := httptest.NewRequest(http.MethodGet, "/checkout/", nil)
	for _, c := range cookies {
		coReq.AddCookie(c)
	}
	coRec := httptest.NewRecorder()
	eng.ServeHTTP(coRec, coReq)
	coBody := coRec.Body.String()
	if coRec.Code != http.StatusOK {
		t.Fatalf("GET /checkout/ with cart cookie expected 200, got %d", coRec.Code)
	}
	for _, want := range []string{"SliceVM Edge Dev Kit", "payment_method_stripe", "Credit / Debit Card", "cards.svg", "payment_method_cod", "payment_method_bacs", "place_order"} {
		if !strings.Contains(coBody, want) {
			t.Errorf("GET /checkout/ missing %q (len=%d)", want, len(coBody))
		}
	}

	// 8. Verify all 3 closed frontend gaps: Elementor inline star SVGs on / & /services/, and WooCommerce archive-product.php on /shop/
	for _, svgRoute := range []string{"/", "/services/"} {
		rec := httptest.NewRecorder()
		eng.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, svgRoute, nil))
		if !strings.Contains(rec.Body.String(), "e-font-icon-svg e-fas-star") {
			t.Errorf("GET %s missing inline Elementor star SVG (e-font-icon-svg e-fas-star)", svgRoute)
		}
	}
	shopRec := httptest.NewRecorder()
	eng.ServeHTTP(shopRec, httptest.NewRequest(http.MethodGet, "/shop/", nil))
	shopBody := shopRec.Body.String()
	for _, want := range []string{"woocommerce-page", "Showing all 3 results", "woocommerce-ordering", "SliceVM Edge Dev Kit", "Zero-Trust Audit Pack", "Studio Design System Kit"} {
		if !strings.Contains(shopBody, want) {
			t.Errorf("GET /shop/ missing %q (len=%d)", want, len(shopBody))
		}
	}

	// 9. Verify Elementor Admin Settings + Elementor Site Builder + Heartbeat + elementor_ajax + Elementor REST API
	adminUser, err := eng.Auth.GetUserByLogin(ctx, "admin")
	if err != nil || adminUser == nil {
		t.Fatalf("load admin user: %v", err)
	}
	authCookie := &http.Cookie{
		Name:  eng.Auth.LoggedInCookieName(),
		Value: eng.Auth.GenerateAuthCookie(adminUser, time.Now().Add(time.Hour).Unix(), "e2e_sess", "logged_in"),
		Path:  "/",
	}
	// 9a. Elementor Settings screen renders cleanly (with localized scripts) on repeat requests
	for attempt := 1; attempt <= 2; attempt++ {
		req := httptest.NewRequest(http.MethodGet, "/wp-admin/admin.php?page=elementor-settings&embedded=1", nil)
		req.AddCookie(authCookie)
		rec := httptest.NewRecorder()
		eng.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "elementor-settings") {
			t.Fatalf("Elementor Settings attempt %d failed: status=%d len=%d", attempt, rec.Code, rec.Body.Len())
		}
	}

	// 9b. Elementor Site Builder shell (admin_action_elementor) + wplink/autocomplete + no legacy responsive-bar
	builderReq := httptest.NewRequest(http.MethodGet, "/wp-admin/post.php?post=100&action=elementor", nil)
	builderReq.AddCookie(authCookie)
	builderRec := httptest.NewRecorder()
	eng.ServeHTTP(builderRec, builderReq)
	builderBody := builderRec.Body.String()
	if builderRec.Code != http.StatusOK || !strings.Contains(builderBody, "elementorCommonConfig") || !strings.Contains(builderBody, "autocomplete.min.js") {
		t.Fatalf("Elementor Builder shell failed: status=%d len=%d", builderRec.Code, len(builderBody))
	}
	if strings.Contains(builderBody, "responsive-bar.min.js") {
		t.Errorf("Elementor Builder failed to dequeue legacy responsive-bar.min.js")
	}

	// 9c. WordPress Heartbeat with nested post-lock payload returns fresh elementorNonce
	hbForm := url.Values{
		"action":                            {"heartbeat"},
		"screen_id":                         {"post"},
		"data[elementor_post_lock][post_ID]": {"100"},
	}
	hbReq := httptest.NewRequest(http.MethodPost, "/wp-admin/admin-ajax.php", strings.NewReader(hbForm.Encode()))
	hbReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	hbReq.AddCookie(authCookie)
	hbRec := httptest.NewRecorder()
	eng.ServeHTTP(hbRec, hbReq)
	var hbResp map[string]any
	if hbRec.Code != http.StatusOK || json.Unmarshal(hbRec.Body.Bytes(), &hbResp) != nil || fmt.Sprint(hbResp["elementorNonce"]) == "" {
		t.Fatalf("Heartbeat expected HTTP 200 with elementorNonce, got status=%d body=%s", hbRec.Code, hbRec.Body.String())
	}

	// 9d. Elementor AJAX (`get_widgets_config`) with Heartbeat nonce returns HTTP 200 success=true
	ajaxForm := url.Values{
		"action":         {"elementor_ajax"},
		"editor_post_id": {"100"},
		"_nonce":         {fmt.Sprint(hbResp["elementorNonce"])},
		"actions":        {`{"get_widgets_config":{"action":"get_widgets_config","data":{"exclude":[]}}}`},
	}
	ajaxReq := httptest.NewRequest(http.MethodPost, "/wp-admin/admin-ajax.php", strings.NewReader(ajaxForm.Encode()))
	ajaxReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	ajaxReq.AddCookie(authCookie)
	ajaxRec := httptest.NewRecorder()
	eng.ServeHTTP(ajaxRec, ajaxReq)
	var ajaxResp map[string]any
	if ajaxRec.Code != http.StatusOK || json.Unmarshal(ajaxRec.Body.Bytes(), &ajaxResp) != nil || ajaxResp["success"] != true {
		t.Fatalf("elementor_ajax expected HTTP 200 success=true, got status=%d snip=%s", ajaxRec.Code, ajaxRec.Body.String()[:min(300, ajaxRec.Body.Len())])
	}

	// 9e. Elementor REST API returns clean unwrapped JSON (no __isPhpArray)
	restNonceRe := regexp.MustCompile(`createNonceMiddleware\(\s*"([^"]+)"`)
	m := restNonceRe.FindStringSubmatch(builderBody)
	restNonce := ""
	if len(m) == 2 {
		restNonce = m[1]
	}
	restReq := httptest.NewRequest(http.MethodGet, "/wp-json/elementor/v1/site-navigation/recent-posts", nil)
	restReq.Header.Set("X-WP-Nonce", restNonce)
	restReq.AddCookie(authCookie)
	restRec := httptest.NewRecorder()
	eng.ServeHTTP(restRec, restReq)
	if restRec.Code != http.StatusOK || strings.Contains(restRec.Body.String(), "__isPhpArray") || !strings.Contains(restRec.Body.String(), `"edit_url"`) {
		t.Fatalf("Elementor REST recent-posts failed: status=%d body=%s", restRec.Code, restRec.Body.String())
	}

	// 10. Plan 01: OCap Purity-Tracked Memoization E2E verification (Layer 1A + Layer 1B + Security)
	// 10a. Layer 1B AJAX: warm get_widgets_config seed -> immediate repeat HIT with byte-identical JSON, tampered _nonce -> REJECTED!
	ajaxSeedReq := httptest.NewRequest(http.MethodPost, "/wp-admin/admin-ajax.php", strings.NewReader(ajaxForm.Encode()))
	ajaxSeedReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	ajaxSeedReq.AddCookie(authCookie)
	ajaxSeedRec := httptest.NewRecorder()
	eng.ServeHTTP(ajaxSeedRec, ajaxSeedReq)
	if ajaxSeedRec.Code != http.StatusOK {
		t.Fatalf("Plan 01 10a seed elementor_ajax failed: status=%d", ajaxSeedRec.Code)
	}
	ajaxHitReq := httptest.NewRequest(http.MethodPost, "/wp-admin/admin-ajax.php", strings.NewReader(ajaxForm.Encode()))
	ajaxHitReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	ajaxHitReq.AddCookie(authCookie)
	ajaxHitRec := httptest.NewRecorder()
	eng.ServeHTTP(ajaxHitRec, ajaxHitReq)
	if ajaxHitRec.Code != http.StatusOK || ajaxHitRec.Header().Get("X-GoPress-Memo") != "HIT" {
		t.Errorf("Plan 01 10a: expected repeat elementor_ajax X-GoPress-Memo=HIT (200), got status=%d memo=%q (seed=%q)",
			ajaxHitRec.Code, ajaxHitRec.Header().Get("X-GoPress-Memo"), ajaxSeedRec.Header().Get("X-GoPress-Memo"))
	}
	if ajaxHitRec.Body.String() != ajaxSeedRec.Body.String() {
		t.Errorf("Plan 01 10a: elementor_ajax HIT body mismatch (%dB vs %dB)", ajaxHitRec.Body.Len(), ajaxSeedRec.Body.Len())
	}
	badAjaxForm := url.Values{
		"action":         {"elementor_ajax"},
		"editor_post_id": {"100"},
		"_nonce":         {"0000000000_tampered"},
		"actions":        {`{"get_widgets_config":{"action":"get_widgets_config","data":{"exclude":[]}}}`},
	}
	badAjaxReq := httptest.NewRequest(http.MethodPost, "/wp-admin/admin-ajax.php", strings.NewReader(badAjaxForm.Encode()))
	badAjaxReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	badAjaxReq.AddCookie(authCookie)
	badAjaxRec := httptest.NewRecorder()
	eng.ServeHTTP(badAjaxRec, badAjaxReq)
	if badAjaxRec.Header().Get("X-GoPress-Memo") == "HIT" || (badAjaxRec.Code == http.StatusOK && strings.Contains(badAjaxRec.Body.String(), `"success":true`)) {
		t.Errorf("Plan 01 10a SECURITY: tampered nonce MUST NOT receive cached AJAX success (status=%d memo=%q)",
			badAjaxRec.Code, badAjaxRec.Header().Get("X-GoPress-Memo"))
	}

	// 10b. Layer 1B REST: warm authenticated GET seed -> immediate repeat HIT, anonymous GET -> MUST NOT receive admin cached response
	restSeedReq := httptest.NewRequest(http.MethodGet, "/wp-json/elementor/v1/site-navigation/recent-posts", nil)
	restSeedReq.Header.Set("X-WP-Nonce", restNonce)
	restSeedReq.AddCookie(authCookie)
	restSeedRec := httptest.NewRecorder()
	eng.ServeHTTP(restSeedRec, restSeedReq)
	if restSeedRec.Code != http.StatusOK {
		t.Fatalf("Plan 01 10b seed Elementor REST failed: status=%d", restSeedRec.Code)
	}
	restHitReq := httptest.NewRequest(http.MethodGet, "/wp-json/elementor/v1/site-navigation/recent-posts", nil)
	restHitReq.Header.Set("X-WP-Nonce", restNonce)
	restHitReq.AddCookie(authCookie)
	restHitRec := httptest.NewRecorder()
	eng.ServeHTTP(restHitRec, restHitReq)
	if restHitRec.Code != http.StatusOK || restHitRec.Header().Get("X-GoPress-Memo") != "HIT" {
		t.Errorf("Plan 01 10b: expected repeat Elementor REST X-GoPress-Memo=HIT, got status=%d memo=%q (seed=%q)",
			restHitRec.Code, restHitRec.Header().Get("X-GoPress-Memo"), restSeedRec.Header().Get("X-GoPress-Memo"))
	}
	if restHitRec.Body.String() != restSeedRec.Body.String() {
		t.Errorf("Plan 01 10b: Elementor REST HIT body mismatch (%dB vs %dB)", restHitRec.Body.Len(), restSeedRec.Body.Len())
	}
	anonRestRec := httptest.NewRecorder()
	eng.ServeHTTP(anonRestRec, httptest.NewRequest(http.MethodGet, "/wp-json/elementor/v1/site-navigation/recent-posts", nil))
	if anonRestRec.Header().Get("X-GoPress-Memo") == "HIT" || anonRestRec.Code == http.StatusOK {
		t.Errorf("Plan 01 10b SECURITY: anonymous REST request MUST NOT receive admin cached response (status=%d memo=%q)",
			anonRestRec.Code, anonRestRec.Header().Get("X-GoPress-Memo"))
	}

	// 10c. Layer 1A Frontend GET / MISS -> HIT produces byte-identical HTML, and update_post_meta invalidates immediately
	eng.PurgePageCache()
	missRec := httptest.NewRecorder()
	eng.ServeHTTP(missRec, httptest.NewRequest(http.MethodGet, "/", nil))
	hitRec := httptest.NewRecorder()
	eng.ServeHTTP(hitRec, httptest.NewRequest(http.MethodGet, "/", nil))
	if hitRec.Header().Get("X-GoPress-Memo") != "HIT" {
		t.Errorf("Plan 01 10c: expected GET / second request X-GoPress-Memo=HIT, got %q (first=%q)",
			hitRec.Header().Get("X-GoPress-Memo"), missRec.Header().Get("X-GoPress-Memo"))
	}
	if missRec.Body.String() != hitRec.Body.String() {
		t.Errorf("Plan 01 10c: GET / MISS (%dB) != HIT (%dB) byte mismatch", missRec.Body.Len(), hitRec.Body.Len())
	}
	eng.HandleHostCall(ctx, lifecycle.HostCallRequest{
		Op:     "update_post_meta",
		Params: map[string]any{"post_id": float64(100), "key": "_gopress_memo_e2e_probe", "value": "v2"},
	})
	afterWriteRec := httptest.NewRecorder()
	eng.ServeHTTP(afterWriteRec, httptest.NewRequest(http.MethodGet, "/", nil))
	if afterWriteRec.Header().Get("X-GoPress-Memo") == "HIT" {
		t.Errorf("Plan 01 10c: expected GET / invalidated after update_post_meta, still got HIT")
	}
	t.Logf("Plan 01 MemoCache Stats: %+v", eng.MemoCache.Stats())
}
