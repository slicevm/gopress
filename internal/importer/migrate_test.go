package importer

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gopress/gopress/internal/db"
	"github.com/gopress/gopress/internal/phpser"
)

func TestMigrateLocalBackupEndToEnd(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()

	// 1. Build a synthetic WordPress wp-content.zip with a block theme, a plugin, and a media upload
	zipPath := filepath.Join(tmp, "backup.zip")
	zf, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(zf)
	files := map[string]string{
		"wp-content/themes/my-fse/templates/index.html": `<!-- wp:site-title /-->`,
		"wp-content/themes/my-fse/theme.json":           `{"version":3,"settings":{}}`,
		"wp-content/plugins/mail-sync/mail-sync.php":    `<?php wp_mail('a@b.com','hi','body'); wp_remote_post('https://api.example.com'); update_option('k','v');`,
		"wp-content/uploads/2026/hero.jpg":              "JPEGDATA",
	}
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(content))
	}
	_ = zw.Close()
	_ = zf.Close()

	// 2. Build a synthetic SQL dump with PHP-serialized URLs
	wpdb, err := db.Open("sqlite", ":memory:", "wp_")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = wpdb.Close() })
	_ = wpdb.InitSQLiteSchema(ctx)

	serializedOpt, _ := phpser.Serialize(map[string]any{"logo": "https://legacy.example.com/wp-content/uploads/hero.jpg"})
	sqlDump := `
INSERT INTO wp_options (option_name, option_value, autoload) VALUES ('siteurl', 'https://legacy.example.com', 'yes');
INSERT INTO wp_options (option_name, option_value, autoload) VALUES ('theme_mods_my-fse', '` + serializedOpt + `', 'yes');
`
	sqlPath := filepath.Join(tmp, "dump.sql")
	if err := os.WriteFile(sqlPath, []byte(sqlDump), 0o644); err != nil {
		t.Fatal(err)
	}

	// 3. Run MigrateLocalBackup
	targetDir := filepath.Join(tmp, "staged")
	rep, err := MigrateLocalBackup(ctx, LocalMigrationConfig{
		SourcePath:  zipPath,
		SQLDumpPath: sqlPath,
		TargetDir:   targetDir,
		OldSiteURL:  "https://legacy.example.com",
		NewSiteURL:  "https://fast.gopress.dev",
		WPDB:        wpdb,
	})
	if err != nil {
		t.Fatalf("MigrateLocalBackup: %v", err)
	}
	if rep.FilesExtracted != 4 || rep.MediaFiles != 1 {
		t.Fatalf("unexpected file counts: extracted=%d media=%d", rep.FilesExtracted, rep.MediaFiles)
	}
	if rep.SQLStatements != 2 || rep.URLRewrites < 2 {
		t.Fatalf("expected 2 SQL statements & >=2 URL rewrites, got sql=%d rewrites=%d", rep.SQLStatements, rep.URLRewrites)
	}
	if len(rep.Themes) != 1 || rep.Themes[0].Kind != "block" || !rep.Themes[0].HasJSON {
		t.Fatalf("expected detected FSE block theme, got %+v", rep.Themes)
	}
	if len(rep.Plugins) != 1 || !rep.Plugins[0].UsesMail || !rep.Plugins[0].UsesOutbound || !rep.Plugins[0].UsesDBWrite || rep.Plugins[0].RiskLevel != "high" {
		t.Fatalf("expected high-risk OCap detection for mail-sync, got %+v", rep.Plugins)
	}

	// Verify PHP-serialized option remained valid after URL rewrite!
	rawMod, err := wpdb.GetVar(ctx, "SELECT option_value FROM wp_options WHERE option_name = 'theme_mods_my-fse'")
	if err != nil {
		t.Fatal(err)
	}
	unser, err := phpser.Unserialize(rawMod.(string))
	if err != nil {
		t.Fatalf("rewritten serialized option corrupted: %v (%s)", err, rawMod)
	}
	om, ok := unser.(*phpser.OrderedMap)
	if !ok {
		t.Fatalf("expected *phpser.OrderedMap, got %T", unser)
	}
	gotLogo, _ := om.Get("logo")
	if gotLogo != "https://fast.gopress.dev/wp-content/uploads/hero.jpg" {
		t.Fatalf("unexpected rewritten URL: %v", gotLogo)
	}

	md := rep.RenderMarkdown()
	if !strings.Contains(md, "FSE Block Theme (Native Go)") || !strings.Contains(md, "mail-sync") {
		t.Fatalf("unexpected markdown report:\n%s", md)
	}
}
