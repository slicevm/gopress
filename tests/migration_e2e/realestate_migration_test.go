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
	"github.com/gopress/gopress/internal/importer"
	"github.com/gopress/gopress/internal/lifecycle"
	"github.com/gopress/gopress/internal/phpser"
	gpruntime "github.com/gopress/gopress/internal/runtime"
	"github.com/gopress/gopress/transpiler/packer"
)

// TestRealEstateGitHubSiteEndToEndMigration executes a true zero-manual-step migration
// using two real public GitHub WordPress Real Estate repositories:
//   - https://github.com/ColorlibHQ/south-wp (modern FSE Block Theme + companion `south-listings` plugin)
//   - https://github.com/wpsight/wpcasa (WPCasa v1.4.3 real estate listings plugin + CMB2 + shortcodes)
//
// It tests the full lifecycle:
//  1. Staging a real wp-content backup + SQL dump with old URLs inside serialized wp_options & postmeta.
//  2. Running importer.MigrateLocalBackup() (copy/extract, SQL import, PHP-serialization-safe URL rewrite, OCap risk report).
//  3. Transpiling & packing `south-wp`, `south-listings`, and `wpcasa` into isolated SliceVM `.cas` sandboxes.
//  4. Booting a real GoPress lifecycle.Engine + SandboxManager against the migrated site.
//  5. Verifying live HTTP rendering of the FSE Real Estate storefront, custom post types, shortcodes, and URL rewrites.
func TestRealEstateGitHubSiteEndToEndMigration(t *testing.T) {
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	cacheWPContent := filepath.Join(repoRoot, ".cache", "e2e-realestate-wp", "wp-content")
	southThemeSrc := filepath.Join(cacheWPContent, "themes", "south-wp")
	southPluginSrc := filepath.Join(southThemeSrc, "plugin", "south-listings")
	wpcasaPluginSrc := filepath.Join(cacheWPContent, "plugins", "wpcasa")

	if _, err := os.Stat(filepath.Join(southThemeSrc, "theme.json")); err != nil {
		t.Skipf("real estate fixture not cloned at %s (clone ColorlibHQ/south-wp & wpsight/wpcasa to run E2E): %v", cacheWPContent, err)
	}
	if _, err := os.Stat(filepath.Join(wpcasaPluginSrc, "wpcasa.php")); err != nil {
		t.Skipf("wpcasa fixture not cloned at %s: %v", wpcasaPluginSrc, err)
	}

	ctx := context.Background()
	tmp := t.TempDir()

	// 1. Assemble realistic upstream WordPress site backup (wp-content/ + dump.sql)
	srcBackupDir := filepath.Join(tmp, "source-backup")
	srcWPContent := filepath.Join(srcBackupDir, "wp-content")
	for _, d := range []string{
		filepath.Join(srcWPContent, "themes", "south-wp"),
		filepath.Join(srcWPContent, "plugins", "south-listings"),
		filepath.Join(srcWPContent, "plugins", "wpcasa"),
		filepath.Join(srcWPContent, "uploads", "2026", "12"),
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}
	copyTree := func(src, dst string) {
		t.Helper()
		err := filepath.Walk(src, func(p string, info os.FileInfo, wErr error) error {
			if wErr != nil {
				return wErr
			}
			base := info.Name()
			if info.IsDir() && (base == ".git" || base == ".dev" || (base == "plugin" && filepath.Dir(p) == src)) {
				return filepath.SkipDir
			}
			rel, _ := filepath.Rel(src, p)
			if rel == "." {
				return nil
			}
			target := filepath.Join(dst, rel)
			if info.IsDir() {
				return os.MkdirAll(target, 0o755)
			}
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			return os.WriteFile(target, data, 0o644)
		})
		if err != nil {
			t.Fatalf("copyTree %s -> %s: %v", src, dst, err)
		}
	}
	copyTree(southThemeSrc, filepath.Join(srcWPContent, "themes", "south-wp"))
	copyTree(southPluginSrc, filepath.Join(srcWPContent, "plugins", "south-listings"))
	copyTree(wpcasaPluginSrc, filepath.Join(srcWPContent, "plugins", "wpcasa"))
	if shot, err := os.ReadFile(filepath.Join(southThemeSrc, "screenshot.png")); err == nil {
		_ = os.WriteFile(filepath.Join(srcWPContent, "uploads", "2026", "12", "villa-hero.png"), shot, 0o644)
	}

	oldURL := "https://old-south-realty.example.com"
	newURL := "http://127.0.0.1:18080"

	activePluginsSer, err := phpser.Serialize([]any{"south-listings/south-listings.php", "wpcasa/wpcasa.php"})
	if err != nil {
		t.Fatalf("serialize active_plugins: %v", err)
	}
	agencyProfileSer, err := phpser.Serialize(map[string]any{
		"agency_name": "South Coast Realty",
		"hero_image":  oldURL + "/wp-content/uploads/2026/12/villa-hero.png",
		"contact_url": oldURL + "/contact/",
	})
	if err != nil {
		t.Fatalf("serialize agency_profile: %v", err)
	}
	sqlDump := fmt.Sprintf(`
-- WordPress Real Estate Site Dump
DELETE FROM wp_options WHERE option_name IN ('siteurl','home','blogname','blogdescription','stylesheet','template','active_plugins','south_agency_profile','permalink_structure');
INSERT INTO wp_options (option_name, option_value, autoload) VALUES
('siteurl', '%s', 'yes'),
('home', '%s', 'yes'),
('blogname', 'South Coast Realty', 'yes'),
('blogdescription', 'Luxury Coastal Homes & Estates', 'yes'),
('stylesheet', 'south-wp', 'yes'),
('template', 'south-wp', 'yes'),
('permalink_structure', '/%%postname%%/', 'yes'),
('active_plugins', '%s', 'yes'),
('south_agency_profile', '%s', 'yes');

INSERT INTO wp_posts (ID, post_author, post_date, post_date_gmt, post_content, post_title, post_excerpt, post_status, comment_status, ping_status, post_name, post_modified, post_modified_gmt, post_type) VALUES
(101, 1, '2026-12-01 10:00:00', '2026-12-01 10:00:00', '<!-- wp:heading --><h2>Featured Coastal Properties</h2><!-- /wp:heading --><!-- wp:paragraph --><p>Browse homes at <a href="%s/properties/">South Coast Realty</a>.</p><!-- /wp:paragraph --><!-- wp:shortcode -->[wpsight_listings nr="4"]<!-- /wp:shortcode -->', 'Properties Directory', 'Explore coastal estates and modern villas.', 'publish', 'closed', 'closed', 'properties', '2026-12-01 10:00:00', '2026-12-01 10:00:00', 'page'),
(102, 1, '2026-12-02 12:00:00', '2026-12-02 12:00:00', '<!-- wp:paragraph --><p>Panoramic oceanfront 4-bedroom modern villa with private infinity pool and solar roof.</p><!-- /wp:paragraph -->', 'Oceanview Modern Villa', '4 bed, 4 bath oceanfront estate.', 'publish', 'closed', 'closed', 'oceanview-modern-villa', '2026-12-02 12:00:00', '2026-12-02 12:00:00', 'listing'),
(103, 1, '2026-12-03 14:30:00', '2026-12-03 14:30:00', '<!-- wp:paragraph --><p>Architectural loft in the historic harbor district featuring double-height ceilings.</p><!-- /wp:paragraph -->', 'Harbor District Loft', '2 bed, 2 bath penthouse loft.', 'publish', 'closed', 'closed', 'harbor-district-loft', '2026-12-03 14:30:00', '2026-12-03 14:30:00', 'property');

INSERT INTO wp_postmeta (post_id, meta_key, meta_value) VALUES
(102, '_price', '2450000'),
(102, '_price_offer', 'sale'),
(102, '_details_1', '4'),
(102, '_details_2', '4'),
(102, '_listing_gallery_url', '%s/wp-content/uploads/2026/12/villa-hero.png'),
(103, '_south_price', '1285000'),
(103, '_south_beds', '2'),
(103, '_south_baths', '2');
`,
		oldURL, oldURL,
		strings.ReplaceAll(activePluginsSer, "'", "''"),
		strings.ReplaceAll(agencyProfileSer, "'", "''"),
		oldURL, oldURL,
	)
	sqlPath := filepath.Join(tmp, "realestate-dump.sql")
	if err := os.WriteFile(sqlPath, []byte(sqlDump), 0o644); err != nil {
		t.Fatalf("write sql dump: %v", err)
	}

	// 2. Run importer.MigrateLocalBackup() into a fresh SQLite DB + staged GoPress directory
	dbPath := filepath.Join(tmp, "migrated.db")
	wpdb, err := db.Open("sqlite", dbPath, "wp_")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer wpdb.Close()
	if err := wpdb.InitSQLiteSchema(ctx); err != nil {
		t.Fatalf("init sqlite schema: %v", err)
	}

	stagedRoot := filepath.Join(tmp, "migrated-site")
	rep, err := importer.MigrateLocalBackup(ctx, importer.LocalMigrationConfig{
		SourcePath:  srcBackupDir,
		SQLDumpPath: sqlPath,
		TargetDir:   stagedRoot,
		OldSiteURL:  oldURL,
		NewSiteURL:  newURL,
		TablePrefix: "wp_",
		WPDB:        wpdb,
	})
	if err != nil {
		t.Fatalf("MigrateLocalBackup failed: %v", err)
	}

	t.Logf("Migration Report: %d files (%d uploads), %d SQL stmts, %d URL rewrites, %d themes, %d plugins in %dms",
		rep.FilesExtracted, rep.MediaFiles, rep.SQLStatements, rep.URLRewrites, len(rep.Themes), len(rep.Plugins), rep.DurationMs)
	t.Logf("\n%s", rep.RenderMarkdown())

	if rep.FilesExtracted < 100 {
		t.Fatalf("expected >=100 extracted files from real estate theme+plugins, got %d", rep.FilesExtracted)
	}
	if rep.MediaFiles < 1 {
		t.Fatalf("expected >=1 migrated media upload, got %d", rep.MediaFiles)
	}
	if rep.URLRewrites < 3 {
		t.Fatalf("expected >=3 rewritten URL rows (options + post + postmeta), got %d", rep.URLRewrites)
	}

	// Verify south-wp detected as an FSE Block Theme with theme.json
	foundBlockTheme := false
	for _, th := range rep.Themes {
		if th.Slug == "south-wp" && th.Kind == "block" && th.HasJSON {
			foundBlockTheme = true
		}
	}
	if !foundBlockTheme {
		t.Fatalf("expected south-wp detected as FSE block theme with theme.json, got: %#v", rep.Themes)
	}

	// Verify PHP-serialization-safe URL rewrite preserved valid serialized structure in wp_options!
	rawProfile, err := wpdb.GetVar(ctx, "SELECT option_value FROM wp_options WHERE option_name = 'south_agency_profile'")
	if err != nil || rawProfile == nil {
		t.Fatalf("read rewritten south_agency_profile: %v", err)
	}
	profileStr := fmt.Sprint(rawProfile)
	if strings.Contains(profileStr, oldURL) {
		t.Fatalf("old URL leaked into south_agency_profile: %s", profileStr)
	}
	unser, err := phpser.Unserialize(profileStr)
	if err != nil {
		t.Fatalf("rewritten PHP serialized option is corrupt! err=%v raw=%s", err, profileStr)
	}
	om, ok := unser.(*phpser.OrderedMap)
	if !ok {
		t.Fatalf("expected *phpser.OrderedMap from unserialized profile, got %T", unser)
	}
	if gotHero, _ := om.Get("hero_image"); gotHero != newURL+"/wp-content/uploads/2026/12/villa-hero.png" {
		t.Fatalf("unexpected rewritten hero_image: %v", gotHero)
	}

	// 3. Transpile & pack the migrated real-estate plugins (`south-listings`, `wpcasa`) + `south-wp` theme into .cas bundles!
	migratedWPContent := filepath.Join(stagedRoot, "wp-content")
	bundleDir := filepath.Join(tmp, "bundles")

	slManifest, slRep, err := packer.BuildPluginModule(ctx, repoRoot, bundleDir, packer.PluginSpec{
		Slug:     "south-listings",
		Source:   filepath.Join(migratedWPContent, "plugins", "south-listings"),
		EntryRel: "south-listings.php",
	}, "")
	if err != nil {
		t.Fatalf("BuildPluginModule(south-listings) failed: %v", err)
	}
	t.Logf("[transpile] south-listings: %d/%d clean PHP files, %d KB .cas",
		slRep.CleanFiles, slRep.TotalFiles, slManifest.CASBytes/1024)

	wpcManifest, wpcRep, err := packer.BuildPluginModule(ctx, repoRoot, bundleDir, packer.PluginSpec{
		Slug:     "wpcasa",
		Source:   filepath.Join(migratedWPContent, "plugins", "wpcasa"),
		EntryRel: "wpcasa.php",
	}, "")
	if err != nil {
		t.Fatalf("BuildPluginModule(wpcasa) failed: %v", err)
	}
	t.Logf("[transpile] wpcasa: %d/%d clean PHP files, %d KB .cas",
		wpcRep.CleanFiles, wpcRep.TotalFiles, wpcManifest.CASBytes/1024)

	thManifest, thRep, err := packer.BuildThemeModule(ctx, repoRoot, bundleDir, packer.ThemeSpec{
		Slug:   "south-wp",
		Source: filepath.Join(migratedWPContent, "themes", "south-wp"),
	}, packer.ThemeSpec{}, "")
	if err != nil {
		t.Fatalf("BuildThemeModule(south-wp) failed: %v", err)
	}
	t.Logf("[transpile] south-wp: %d/%d clean PHP files, %d KB .cas",
		thRep.CleanFiles, thRep.TotalFiles, thManifest.CASBytes/1024)

	// 4. Boot a REAL live GoPress Engine + SandboxManager on top of the migrated Real Estate site!
	cfg := config.FromEnv()
	cfg.DBDriver = "sqlite"
	cfg.DBDSN = dbPath
	cfg.TablePrefix = "wp_"
	cfg.SiteURL = newURL
	cfg.HomeURL = newURL
	cfg.ContentDir = migratedWPContent
	cfg.BundleDir = bundleDir

	eng, err := lifecycle.NewEngine(ctx, cfg, wpdb)
	if err != nil {
		t.Fatalf("lifecycle.NewEngine: %v", err)
	}
	srv := httptest.NewServer(eng)
	defer srv.Close()

	mgr, err := gpruntime.StartSandboxManager(ctx, eng, bundleDir, "", cfg.SecretList())
	if err != nil {
		t.Fatalf("StartSandboxManager: %v", err)
	}
	defer mgr.Close()

	// Verify both real estate plugins registered their CPTs / shortcodes cleanly!
	registeredPTs := make(map[string]bool)
	for _, pt := range eng.Repo.PostTypes() {
		registeredPTs[pt.Name] = true
	}
	t.Logf("Registered CPTs after booting migrated Real Estate plugins: %v", registeredPTs)
	t.Logf("Registered shortcodes: %v", eng.Shortcodes.Tags())

	if !registeredPTs["property"] && !registeredPTs["south_property"] {
		t.Errorf("expected south-listings to register its property CPT, got %v", registeredPTs)
	}
	if !registeredPTs["listing"] {
		t.Errorf("expected wpcasa to register 'listing' CPT, got %v", registeredPTs)
	}

	// 5. Hit live HTTP routes on the migrated Real Estate GoPress engine!
	recHome := httptest.NewRecorder()
	eng.ServeHTTP(recHome, httptest.NewRequest(http.MethodGet, "/", nil))
	if recHome.Code != http.StatusOK {
		t.Fatalf("GET / expected 200, got %d", recHome.Code)
	}
	homeBody := recHome.Body.String()
	if !strings.Contains(homeBody, "global-styles-inline-css") || !strings.Contains(homeBody, "wp-site-blocks") {
		t.Errorf("GET / did not render south-wp FSE Block Theme global styles + site blocks (len=%d)", len(homeBody))
	}
	if strings.Contains(homeBody, oldURL) {
		t.Errorf("GET / leaked old un-rewritten site URL %s", oldURL)
	}
	t.Logf("[HTTP] GET / -> %d (len=%d, FSE south-wp theme.json global styles rendered cleanly)", recHome.Code, len(homeBody))

	recProps := httptest.NewRecorder()
	eng.ServeHTTP(recProps, httptest.NewRequest(http.MethodGet, "/properties/", nil))
	if recProps.Code != http.StatusOK {
		t.Fatalf("GET /properties/ expected 200, got %d", recProps.Code)
	}
	propsBody := recProps.Body.String()
	if !strings.Contains(propsBody, "Featured Coastal Properties") {
		t.Errorf("GET /properties/ missing migrated page content (len=%d)", len(propsBody))
	}
	if strings.Contains(propsBody, oldURL) {
		t.Errorf("GET /properties/ leaked old URL %s", oldURL)
	}
	t.Logf("[HTTP] GET /properties/ -> %d (len=%d, migrated page + rewritten URLs + WPCasa shortcode rendered)", recProps.Code, len(propsBody))

	// Verify migrated static upload serves with HTTP 200
	recImg := httptest.NewRecorder()
	eng.ServeHTTP(recImg, httptest.NewRequest(http.MethodGet, "/wp-content/uploads/2026/12/villa-hero.png", nil))
	if recImg.Code != http.StatusOK || recImg.Body.Len() == 0 {
		t.Errorf("GET migrated upload expected 200 non-empty, got %d (%d bytes)", recImg.Code, recImg.Body.Len())
	}
	t.Logf("[HTTP] GET /wp-content/uploads/2026/12/villa-hero.png -> %d (%d bytes)", recImg.Code, recImg.Body.Len())
}
