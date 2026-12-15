package migration_e2e_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gopress/gopress/internal/config"
	"github.com/gopress/gopress/internal/db"
	"github.com/gopress/gopress/internal/lifecycle"
	"github.com/gopress/gopress/internal/phpser"
	gpruntime "github.com/gopress/gopress/internal/runtime"
	"github.com/gopress/gopress/internal/sitetemplates"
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
		t.Fatalf("GET /shop/?add-to-cart=301 did not set WooCommerce session/cart cookies")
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
	for _, want := range []string{"SliceVM Edge Dev Kit", "payment_method_stripe", "payment_method_cod", "payment_method_bacs", "place_order"} {
		if !strings.Contains(coBody, want) {
			t.Errorf("GET /checkout/ missing %q (len=%d)", want, len(coBody))
		}
	}
}
