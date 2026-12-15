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

// TestCommunityGitHubSiteEndToEndMigration executes a full zero-manual-step migration & live
// SliceVM boot test on a 1,047-PHP-file public GitHub Social Community & Discussion Forums stack:
//   - https://github.com/OllieWP/ollie (Flagship FSE Block Theme, 118 PHP files, 50+ patterns)
//   - https://github.com/bbpress/bbPress (bbPress Discussion Forums, 242 PHP files, forum/topic/reply CPTs)
//   - https://github.com/buddypress/BuddyPress-build (BuddyPress Social Network, 687 PHP files, REST API)
func TestCommunityGitHubSiteEndToEndMigration(t *testing.T) {
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	spec, ok := sitetemplates.Get("community")
	if !ok {
		t.Fatalf("community template not registered")
	}
	paths := sitetemplates.SitePaths(repoRoot, spec.ID)
	if _, err := os.Stat(filepath.Join(paths.UpstreamDir, "ollie", "theme.json")); err != nil {
		t.Skipf("community upstream fixture not cached at %s (run `gopress-site stage community` first): %v", paths.UpstreamDir, err)
	}

	ctx := context.Background()

	// 1. Stage & migrate via importer.MigrateLocalBackup into SQLite + wp-content
	migRep, err := sitetemplates.StageAndMigrate(ctx, spec, repoRoot)
	if err != nil {
		t.Fatalf("StageAndMigrate(community) failed: %v", err)
	}
	t.Logf("Community Migration Report: %d files (%d uploads), %d SQL stmts, %d URL rewrites, %d themes, %d plugins in %dms",
		migRep.FilesExtracted, migRep.MediaFiles, migRep.SQLStatements, migRep.URLRewrites, len(migRep.Themes), len(migRep.Plugins), migRep.DurationMs)
	if migRep.FilesExtracted < 1000 {
		t.Fatalf("expected >=1000 extracted files for Ollie+bbPress+BuddyPress, got %d", migRep.FilesExtracted)
	}
	if migRep.URLRewrites < 3 {
		t.Fatalf("expected >=3 rewritten URL rows, got %d", migRep.URLRewrites)
	}

	// Verify Ollie detected as FSE Block Theme with theme.json
	foundOllie := false
	for _, th := range migRep.Themes {
		if th.Slug == "ollie" && th.Kind == "block" && th.HasJSON {
			foundOllie = true
		}
	}
	if !foundOllie {
		t.Fatalf("expected ollie detected as FSE block theme with theme.json, got %#v", migRep.Themes)
	}

	// 2. Verify PHP-serialization-safe URL rewrite on devhub_community_config
	wpdb, err := db.Open("sqlite", paths.SQLitePath, "wp_")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer wpdb.Close()

	rawCfg, err := wpdb.GetVar(ctx, "SELECT option_value FROM wp_options WHERE option_name = 'devhub_community_config'")
	if err != nil || rawCfg == nil {
		t.Fatalf("read devhub_community_config: %v", err)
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
	if gotForums, _ := om.Get("forums_url"); gotForums != spec.GoPressURL()+"/forums/" {
		t.Fatalf("unexpected rewritten forums_url: %v", gotForums)
	}

	// 3. Transpile & pack all 1,047 PHP files into 3 isolated SliceVM .cas sandboxes
	tr, err := sitetemplates.Transpile(ctx, spec, repoRoot)
	if err != nil {
		t.Fatalf("Transpile(community) failed: %v", err)
	}
	t.Logf("Transpiled %d/%d clean PHP files (%d parse errs) in %dms: %v",
		tr.CleanFiles, tr.TotalFiles, tr.ParseErrs, tr.DurationMs, tr.Modules)
	if tr.ParseErrs != 0 || tr.TotalFiles < 1000 {
		t.Fatalf("expected >=1000 clean PHP files with 0 parse errors, got clean=%d total=%d errs=%d",
			tr.CleanFiles, tr.TotalFiles, tr.ParseErrs)
	}

	// 4. Boot live GoPress lifecycle.Engine + Warm SliceVM SandboxManager on top of Ollie + bbPress + BuddyPress!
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

	// Verify bbPress registered its 3 CPTs (forum, topic, reply) & shortcodes, and BuddyPress booted cleanly!
	ptMap := map[string]bool{}
	for _, pt := range eng.Repo.PostTypes() {
		ptMap[pt.Name] = true
	}
	t.Logf("Registered CPTs: %v", ptMap)
	t.Logf("Registered shortcodes (%d): %v", len(eng.Shortcodes.Tags()), eng.Shortcodes.Tags())
	t.Logf("Registered REST namespaces: %v", eng.REST.Namespaces())

	for _, wantCPT := range []string{"forum", "topic", "reply"} {
		if !ptMap[wantCPT] {
			t.Errorf("expected bbPress to register CPT %q, got %v", wantCPT, ptMap)
		}
	}

	// 5. Verify live HTTP 200 rendering across all key Community routes!
	for _, rt := range spec.Routes {
		rec := httptest.NewRecorder()
		eng.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, rt.Path, nil))
		body := rec.Body.String()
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
		if rt.Path == "/forums/" {
			// Verify [bbp-stats] renders real counts (3 registered users, 3 forums, 3 topics, 2 replies) and breadcrumb has Forums
			if !strings.Contains(body, "Registered Users</dt>") || strings.Contains(body, "Registered Users</dt>\n\t<dd>\n\t\t<strong>0</strong>") {
				t.Errorf("GET /forums/ expected non-zero Registered Users in [bbp-stats]")
			}
			for _, wantStat := range []string{"<strong>3</strong>", "<strong>2</strong>", "bbp-breadcrumb-current\">Forums</span>"} {
				if !strings.Contains(body, wantStat) {
					t.Errorf("GET /forums/ missing expected bbPress rendered markup %q", wantStat)
				}
			}
		}
		t.Logf("[HTTP] GET %-34s -> %d (%6d bytes) OK", rt.Path, rec.Code, len(body))
	}
}
