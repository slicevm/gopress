package sitetemplates

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/gopress/gopress/internal/db"
	"github.com/gopress/gopress/internal/importer"
	"github.com/gopress/gopress/internal/security"
	"github.com/gopress/gopress/transpiler/packer"
	"github.com/gopress/gopress/transpiler/report"
)

// Paths holds all filesystem locations for a staged site template under .cache/sites/<id>/.
type Paths struct {
	Root         string
	UpstreamDir  string
	SourceBackup string
	SiteDir      string
	WPContentDir string
	BundlesDir   string
	SQLitePath   string
	DumpSQLPath  string
	ReportPath   string
}

// SitePaths computes canonical paths for a template under <repoRoot>/.cache/sites/<id>.
func SitePaths(repoRoot, id string) Paths {
	root := filepath.Join(repoRoot, ".cache", "sites", id)
	return Paths{
		Root:         root,
		UpstreamDir:  filepath.Join(root, "upstream"),
		SourceBackup: filepath.Join(root, "source-backup"),
		SiteDir:      filepath.Join(root, "site"),
		WPContentDir: filepath.Join(root, "site", "wp-content"),
		BundlesDir:   filepath.Join(root, "bundles"),
		SQLitePath:   filepath.Join(root, "site.db"),
		DumpSQLPath:  filepath.Join(root, "dump.sql"),
		ReportPath:   filepath.Join(root, "migration-report.md"),
	}
}

// Fetch ensures all upstream GitHub repositories for spec exist in .cache/sites/<id>/upstream/.
func Fetch(ctx context.Context, spec *TemplateSpec, repoRoot string) error {
	p := SitePaths(repoRoot, spec.ID)
	if err := os.MkdirAll(p.UpstreamDir, 0o755); err != nil {
		return err
	}

	sources := []RepoSource{spec.Theme}
	sources = append(sources, spec.Plugins...)

	for _, src := range sources {
		if src.FromTheme != "" || (src.RepoURL == "" && src.ZipURL == "") {
			continue
		}
		dst := filepath.Join(p.UpstreamDir, src.Slug)
		if st, err := os.Stat(dst); err == nil && st.IsDir() {
			continue
		}
		// Reuse cached local reference/ or legacy realestate cache if already present on disk
		reused := false
		for _, legacy := range []string{
			filepath.Join(repoRoot, "reference", "wp-content", "themes", src.Slug),
			filepath.Join(repoRoot, "reference", "wp-content", "plugins", src.Slug),
			filepath.Join(repoRoot, ".cache", "e2e-realestate-wp", "wp-content", "themes", src.Slug),
			filepath.Join(repoRoot, ".cache", "e2e-realestate-wp", "wp-content", "plugins", src.Slug),
		} {
			if st, err := os.Stat(legacy); err == nil && st.IsDir() {
				fmt.Printf("[gopress-site] Reusing cached package %s -> %s\n", legacy, dst)
				if err := copyTree(legacy, dst, []string{".git"}); err != nil {
					return err
				}
				reused = true
				break
			}
		}
		if reused {
			continue
		}
		if src.ZipURL != "" {
			fmt.Printf("[gopress-site] Downloading release ZIP %s -> %s ...\n", src.ZipURL, dst)
			if err := downloadAndExtractZip(ctx, src.ZipURL, dst); err != nil {
				return fmt.Errorf("download zip %s: %w", src.ZipURL, err)
			}
			continue
		}
		fmt.Printf("[gopress-site] Cloning %s -> %s ...\n", src.RepoURL, dst)
		cmd := exec.CommandContext(ctx, "git", "clone", "--depth", "1", src.RepoURL, dst)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("git clone %s: %w", src.RepoURL, err)
		}
	}
	return nil
}

func downloadAndExtractZip(ctx context.Context, zipURL, dst string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, zipURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "GoPress-SiteRunner/1.0")
	client := &http.Client{Timeout: 5 * time.Minute}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d downloading %s", resp.StatusCode, zipURL)
	}
	tmpFile, err := os.CreateTemp("", "gopress-site-*.zip")
	if err != nil {
		return err
	}
	tmpPath := tmpFile.Name()
	defer os.Remove(tmpPath)
	if _, err := io.Copy(tmpFile, resp.Body); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Close(); err != nil {
		return err
	}
	zr, err := zip.OpenReader(tmpPath)
	if err != nil {
		return err
	}
	defer zr.Close()

	// Detect common single top-level directory prefix inside archive so files land cleanly in dst/
	commonTop := ""
	allShareTop := true
	for _, f := range zr.File {
		name := filepath.ToSlash(strings.TrimLeft(f.Name, "/"))
		if name == "" {
			continue
		}
		parts := strings.SplitN(name, "/", 2)
		if len(parts) < 2 && !f.FileInfo().IsDir() {
			allShareTop = false
			break
		}
		if commonTop == "" {
			commonTop = parts[0]
		} else if parts[0] != commonTop {
			allShareTop = false
			break
		}
	}

	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	for _, f := range zr.File {
		rel := filepath.ToSlash(strings.TrimLeft(f.Name, "/"))
		if allShareTop && commonTop != "" {
			rel = strings.TrimPrefix(rel, commonTop+"/")
			if rel == commonTop || rel == "" {
				continue
			}
		}
		if rel == "" {
			continue
		}
		target, err := security.SafeJoin(dst, rel)
		if err != nil {
			continue
		}
		if f.FileInfo().IsDir() {
			_ = os.MkdirAll(target, 0o755)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
		if err != nil {
			_ = rc.Close()
			return err
		}
		_, copyErr := io.Copy(out, rc)
		_ = out.Close()
		_ = rc.Close()
		if copyErr != nil {
			return copyErr
		}
	}
	return nil
}

// StageAndMigrate assembles a realistic upstream backup, writes dump.sql, and executes
// importer.MigrateLocalBackup into a fresh SQLite DB and staged GoPress wp-content tree.
func StageAndMigrate(ctx context.Context, spec *TemplateSpec, repoRoot string) (*importer.MigrationReport, error) {
	p := SitePaths(repoRoot, spec.ID)
	_ = os.RemoveAll(p.SourceBackup)
	_ = os.RemoveAll(p.SiteDir)
	_ = os.Remove(p.SQLitePath)

	srcWPC := filepath.Join(p.SourceBackup, "wp-content")
	if err := os.MkdirAll(filepath.Join(srcWPC, "themes", spec.Theme.Slug), 0o755); err != nil {
		return nil, err
	}
	themeSrc := filepath.Join(p.UpstreamDir, spec.Theme.Slug)
	if spec.Theme.Subdir != "" {
		themeSrc = filepath.Join(themeSrc, filepath.FromSlash(spec.Theme.Subdir))
	}
	if err := copyTree(themeSrc, filepath.Join(srcWPC, "themes", spec.Theme.Slug), spec.Theme.ExcludeDir); err != nil {
		return nil, fmt.Errorf("copy theme %s: %w", spec.Theme.Slug, err)
	}

	for _, pl := range spec.Plugins {
		baseSlug := pl.Slug
		if pl.FromTheme != "" {
			baseSlug = pl.FromTheme
		}
		plSrc := filepath.Join(p.UpstreamDir, baseSlug)
		if pl.Subdir != "" {
			plSrc = filepath.Join(plSrc, filepath.FromSlash(pl.Subdir))
		}
		plDst := filepath.Join(srcWPC, "plugins", pl.Slug)
		if err := copyTree(plSrc, plDst, pl.ExcludeDir); err != nil {
			return nil, fmt.Errorf("copy plugin %s: %w", pl.Slug, err)
		}
	}

	uploadsDir := filepath.Join(srcWPC, "uploads")
	if err := os.MkdirAll(uploadsDir, 0o755); err != nil {
		return nil, err
	}
	if spec.CopyDemoMedia != nil {
		if err := spec.CopyDemoMedia(p.UpstreamDir, uploadsDir); err != nil {
			return nil, fmt.Errorf("copy demo media: %w", err)
		}
	}

	sqlDump := spec.SeedSQL(spec.OldSiteURL, DefaultAdminHash)
	if err := os.WriteFile(p.DumpSQLPath, []byte(sqlDump), 0o644); err != nil {
		return nil, err
	}

	wpdb, err := db.Open("sqlite", p.SQLitePath, "wp_")
	if err != nil {
		return nil, fmt.Errorf("open sqlite %s: %w", p.SQLitePath, err)
	}
	defer wpdb.Close()
	if err := wpdb.InitSQLiteSchema(ctx); err != nil {
		return nil, fmt.Errorf("init sqlite schema: %w", err)
	}

	rep, err := importer.MigrateLocalBackup(ctx, importer.LocalMigrationConfig{
		SourcePath:  p.SourceBackup,
		SQLDumpPath: p.DumpSQLPath,
		TargetDir:   p.SiteDir,
		OldSiteURL:  spec.OldSiteURL,
		NewSiteURL:  spec.GoPressURL(),
		TablePrefix: "wp_",
		WPDB:        wpdb,
	})
	if err != nil {
		return nil, fmt.Errorf("MigrateLocalBackup: %w", err)
	}
	_ = os.WriteFile(p.ReportPath, []byte(rep.RenderMarkdown()), 0o644)
	return rep, nil
}

// TranspileResult summarizes per-module PHP -> ES2022 -> SliceVM .cas compilation.
type TranspileResult struct {
	TotalFiles int
	CleanFiles int
	ParseErrs  int
	DurationMs int64
	Modules    []string
}

// Transpile compiles the staged theme and all plugins into isolated SliceVM .cas bundles.
func Transpile(ctx context.Context, spec *TemplateSpec, repoRoot string) (*TranspileResult, error) {
	start := time.Now()
	p := SitePaths(repoRoot, spec.ID)
	_ = os.RemoveAll(p.BundlesDir)
	if err := os.MkdirAll(p.BundlesDir, 0o755); err != nil {
		return nil, err
	}

	res := &TranspileResult{}
	var allFiles []report.FileReport

	thDir := filepath.Join(p.WPContentDir, "themes", spec.Theme.Slug)
	thMan, thRep, err := packer.BuildThemeModule(ctx, repoRoot, p.BundlesDir, packer.ThemeSpec{
		Slug:   spec.Theme.Slug,
		Source: thDir,
	}, packer.ThemeSpec{}, "")
	if err != nil {
		return nil, fmt.Errorf("transpile theme %s: %w", spec.Theme.Slug, err)
	}
	res.TotalFiles += thRep.TotalFiles
	res.CleanFiles += thRep.CleanFiles
	res.ParseErrs += thRep.FilesWithParseErr
	res.Modules = append(res.Modules, fmt.Sprintf("theme:%s (%d/%d clean, %d KB .cas)", spec.Theme.Slug, thRep.CleanFiles, thRep.TotalFiles, thMan.CASBytes/1024))
	allFiles = append(allFiles, thRep.Files...)

	rawSpecs := make([]packer.PluginSpec, 0, len(spec.Plugins))
	for _, pl := range spec.Plugins {
		rawSpecs = append(rawSpecs, packer.PluginSpec{
			Slug:     pl.Slug,
			Source:   filepath.Join(p.WPContentDir, "plugins", pl.Slug),
			EntryRel: pl.EntryRel,
		})
	}
	groupedSpecs := packer.GroupPluginSpecsByRequires(rawSpecs)
	for _, plSpec := range groupedSpecs {
		plMan, plRep, err := packer.BuildPluginModule(ctx, repoRoot, p.BundlesDir, plSpec, "")
		if err != nil {
			return nil, fmt.Errorf("transpile plugin %s: %w", plSpec.Slug, err)
		}
		res.TotalFiles += plRep.TotalFiles
		res.CleanFiles += plRep.CleanFiles
		res.ParseErrs += plRep.FilesWithParseErr
		label := "plugin:" + plSpec.Slug
		if len(plSpec.Extensions) > 0 {
			extSlugs := make([]string, len(plSpec.Extensions))
			for i, ex := range plSpec.Extensions {
				extSlugs[i] = ex.Slug
			}
			label += "+" + strings.Join(extSlugs, "+")
		}
		res.Modules = append(res.Modules, fmt.Sprintf("%s (%d/%d clean, %d KB .cas)", label, plRep.CleanFiles, plRep.TotalFiles, plMan.CASBytes/1024))
		allFiles = append(allFiles, plRep.Files...)
	}

	agg := report.Build(allFiles)
	if raw, err := json.MarshalIndent(agg, "", "  "); err == nil {
		_ = os.WriteFile(filepath.Join(p.BundlesDir, "report.json"), raw, 0o644)
	}
	res.DurationMs = time.Since(start).Milliseconds()
	return res, nil
}

// BootOracleDocker creates an isolated MariaDB database in `gopress-db`, boots a stock
// PHP 8.4 WordPress container (`wordpress:php8.4-apache`) on spec.OraclePort mounting the
// exact migrated theme, plugins, and uploads, seeds the identical SQL, and flushes rewrites.
func BootOracleDocker(ctx context.Context, spec *TemplateSpec, repoRoot string) error {
	p := SitePaths(repoRoot, spec.ID)
	dbName := spec.OracleDBName()
	container := spec.OracleContainerName()

	// 1. Ensure isolated database exists in gopress-db
	createSQL := fmt.Sprintf(
		"DROP DATABASE IF EXISTS `%s`; CREATE DATABASE `%s` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci; GRANT ALL PRIVILEGES ON `%s`.* TO 'wordpress'@'%%'; FLUSH PRIVILEGES;",
		dbName, dbName, dbName,
	)
	if err := runCmd(ctx, nil, "docker", "exec", "gopress-db", "mariadb", "-uroot", "-proot_dev_pass", "-e", createSQL); err != nil {
		return fmt.Errorf("create oracle database %s (is gopress-db running?): %w", dbName, err)
	}

	// 2. Replace any previous container for this template
	_ = exec.CommandContext(ctx, "docker", "rm", "-f", container).Run()

	absWPC, err := filepath.Abs(p.WPContentDir)
	if err != nil {
		return err
	}
	args := []string{
		"run", "-d",
		"--name", container,
		"--network", "env_default",
		"-p", fmt.Sprintf("127.0.0.1:%d:80", spec.OraclePort),
		"-e", "WORDPRESS_DB_HOST=db:3306",
		"-e", "WORDPRESS_DB_USER=wordpress",
		"-e", "WORDPRESS_DB_PASSWORD=wordpress_dev_pass",
		"-e", "WORDPRESS_DB_NAME=" + dbName,
		"-e", "WORDPRESS_TABLE_PREFIX=wp_",
		"-v", filepath.Join(absWPC, "themes", spec.Theme.Slug) + ":/var/www/html/wp-content/themes/" + spec.Theme.Slug + ":ro",
		"-v", filepath.Join(absWPC, "uploads") + ":/var/www/html/wp-content/uploads:ro",
	}
	for _, pl := range spec.Plugins {
		args = append(args, "-v", filepath.Join(absWPC, "plugins", pl.Slug)+":/var/www/html/wp-content/plugins/"+pl.Slug+":ro")
	}
	args = append(args, "wordpress:php8.4-apache")
	if err := runCmd(ctx, nil, "docker", args...); err != nil {
		return fmt.Errorf("docker run %s: %w", container, err)
	}

	// 3. Wait for wp-config.php inside container to be ready
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if exec.CommandContext(ctx, "docker", "exec", container, "test", "-f", "/var/www/html/wp-config.php").Run() == nil {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}

	// 4. Install WordPress core schema via PHP CLI
	installPHP := fmt.Sprintf(`<?php
$_SERVER['HTTP_HOST'] = '127.0.0.1:%d';
$_SERVER['REQUEST_URI'] = '/';
$_SERVER['SERVER_PROTOCOL'] = 'HTTP/1.1';
define('WP_INSTALLING', true);
require '/var/www/html/wp-load.php';
require_once ABSPATH . 'wp-admin/includes/upgrade.php';
wp_install('%s', 'admin', 'admin@example.com', true, '', 'gopress_admin_pass');
echo "INSTALLED\n";
`, spec.OraclePort, strings.ReplaceAll(spec.Name, "'", ""))
	if err := runCmd(ctx, strings.NewReader(installPHP), "docker", "exec", "-i", container, "php"); err != nil {
		return fmt.Errorf("wp_install on %s: %w", container, err)
	}

	// 5. Import identical SQL dump rewritten to OracleURL (with non-strict sql_mode for WP schema compatibility)
	rawSQL := spec.SeedSQL(spec.OracleURL(), DefaultAdminHash)
	oracleSQL := "SET SESSION sql_mode = '';\nTRUNCATE TABLE wp_posts; TRUNCATE TABLE wp_postmeta; TRUNCATE TABLE wp_terms; TRUNCATE TABLE wp_term_taxonomy; TRUNCATE TABLE wp_term_relationships;\n" + rawSQL
	if err := runCmd(ctx, strings.NewReader(oracleSQL), "docker", "exec", "-i", "gopress-db", "mariadb", "-uwordpress", "-pwordpress_dev_pass", dbName); err != nil {
		return fmt.Errorf("import oracle SQL: %w", err)
	}

	// 6. Flush WordPress rewrite rules
	flushPHP := fmt.Sprintf(`<?php
$_SERVER['HTTP_HOST'] = '127.0.0.1:%d';
$_SERVER['REQUEST_URI'] = '/';
require '/var/www/html/wp-load.php';
flush_rewrite_rules(true);
echo "READY theme=" . get_stylesheet() . " plugins=" . count((array)get_option('active_plugins')) . " rules=" . count((array)get_option('rewrite_rules')) . "\n";
`, spec.OraclePort)
	if err := runCmd(ctx, strings.NewReader(flushPHP), "docker", "exec", "-i", container, "php"); err != nil {
		return fmt.Errorf("flush rewrites on %s: %w", container, err)
	}
	return nil
}

// DownOracleDocker stops and removes the site template's PHP 8.4 WordPress Oracle container.
func DownOracleDocker(ctx context.Context, spec *TemplateSpec) error {
	return exec.CommandContext(ctx, "docker", "rm", "-f", spec.OracleContainerName()).Run()
}

// RouteComparison captures side-by-side HTTP & HTML parity metrics for a single route.
type RouteComparison struct {
	Path          string
	Label         string
	GPStatus      int
	GPMs          float64
	GPBytes       int
	GPTitle       string
	GPStyles      int
	OracleStatus  int
	OracleMs      float64
	OracleBytes   int
	OracleTitle   string
	OracleStyles  int
	MissingTokens []string
	OldURLLeak    bool
	StatusMatch   bool
}

var (
	titleRe     = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	styleLinkRe = regexp.MustCompile(`(?i)<link[^>]+rel=['"]?stylesheet['"]?`)
)

// Compare hits every route on both GoPress and the PHP 8.4 WordPress Oracle and returns a structured comparison.
func Compare(ctx context.Context, spec *TemplateSpec) []RouteComparison {
	client := &http.Client{Timeout: 60 * time.Second}
	fetch := func(fullURL string) (int, float64, string) {
		t0 := time.Now()
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, fullURL, nil)
		resp, err := client.Do(req)
		ms := float64(time.Since(t0).Microseconds()) / 1000.0
		if err != nil {
			return 0, ms, ""
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, ms, string(b)
	}
	extractTitle := func(html string) string {
		if m := titleRe.FindStringSubmatch(html); len(m) > 1 {
			return strings.TrimSpace(m[1])
		}
		return ""
	}

	out := make([]RouteComparison, 0, len(spec.Routes))
	for _, rt := range spec.Routes {
		gpSt, gpMs, gpBody := fetch(spec.GoPressURL() + rt.Path)
		orSt, orMs, orBody := fetch(spec.OracleURL() + rt.Path)
		var missing []string
		for _, tok := range rt.MustContain {
			if !strings.Contains(gpBody, tok) {
				missing = append(missing, tok)
			}
		}
		out = append(out, RouteComparison{
			Path:          rt.Path,
			Label:         rt.Label,
			GPStatus:      gpSt,
			GPMs:          gpMs,
			GPBytes:       len(gpBody),
			GPTitle:       extractTitle(gpBody),
			GPStyles:      len(styleLinkRe.FindAllString(gpBody, -1)),
			OracleStatus:  orSt,
			OracleMs:      orMs,
			OracleBytes:   len(orBody),
			OracleTitle:   extractTitle(orBody),
			OracleStyles:  len(styleLinkRe.FindAllString(orBody, -1)),
			MissingTokens: missing,
			OldURLLeak:    strings.Contains(gpBody, spec.OldSiteURL),
			StatusMatch:   gpSt == 200 && (orSt == 0 || gpSt == orSt),
		})
	}
	return out
}

func runCmd(ctx context.Context, stdin io.Reader, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = stdin
	var outBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &outBuf
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s %v failed: %w\n%s", name, args, err, outBuf.String())
	}
	return nil
}

func copyTree(src, dst string, excludeDirs []string) error {
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	excl := make(map[string]bool, len(excludeDirs))
	for _, d := range excludeDirs {
		excl[d] = true
	}
	return filepath.Walk(src, func(p string, info os.FileInfo, wErr error) error {
		if wErr != nil {
			return wErr
		}
		rel, err := filepath.Rel(src, p)
		if err != nil || rel == "." {
			return nil
		}
		if info.IsDir() {
			if excl[info.Name()] {
				return filepath.SkipDir
			}
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dst, rel), data, 0o644)
	})
}
