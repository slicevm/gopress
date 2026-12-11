package importer

import (
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/gopress/gopress/internal/db"
	"github.com/gopress/gopress/internal/phpser"
	"github.com/gopress/gopress/internal/security"
	"github.com/gopress/gopress/internal/template"
)

// LocalMigrationConfig configures a self-contained WordPress migration from a local
// wp-content archive (.zip or directory) plus an optional SQL dump.
type LocalMigrationConfig struct {
	SourcePath   string // Path to wp-content.zip OR local directory containing wp-content/
	SQLDumpPath  string // Optional path to WordPress .sql dump
	TargetDir    string // Destination directory where uploads/plugins/themes are staged
	OldSiteURL   string // Original WordPress site URL (for serialization-safe URL rewrite)
	NewSiteURL   string // Target GoPress site URL
	TablePrefix  string // WordPress table prefix (defaults to "wp_")
	WPDB         *db.WPDB
}

// PluginRiskEntry summarizes an inspected plugin's capabilities and migration readiness.
type PluginRiskEntry struct {
	Slug          string   `json:"slug"`
	PHPFiles      int      `json:"php_files"`
	UsesDBWrite   bool     `json:"uses_db_write"`
	UsesOutbound  bool     `json:"uses_outbound_http"`
	UsesMail      bool     `json:"uses_mail"`
	RiskLevel     string   `json:"risk_level"` // "low", "medium", "high"
	RecommendedCap string  `json:"recommended_cap"`
	Notes         []string `json:"notes,omitempty"`
}

// ThemeMigrationEntry summarizes a discovered WordPress theme (classic PHP vs FSE Block theme).
type ThemeMigrationEntry struct {
	Slug     string `json:"slug"`
	Kind     string `json:"kind"` // "block" (FSE native Go) or "classic" (SliceVM)
	HasJSON  bool   `json:"has_theme_json"`
	PHPFiles int    `json:"php_files"`
}

// MigrationReport is the structured pre-cutover readiness & OCap risk report.
type MigrationReport struct {
	GeneratedAt     time.Time             `json:"generated_at"`
	Source          string                `json:"source"`
	OldSiteURL      string                `json:"old_site_url,omitempty"`
	NewSiteURL      string                `json:"new_site_url,omitempty"`
	FilesExtracted  int                   `json:"files_extracted"`
	MediaFiles      int                   `json:"media_files"`
	SQLStatements   int                   `json:"sql_statements_executed"`
	URLRewrites     int                   `json:"url_rewrites"`
	Themes          []ThemeMigrationEntry `json:"themes"`
	Plugins         []PluginRiskEntry     `json:"plugins"`
	DurationMs      int64                 `json:"duration_ms"`
}

// MigrateLocalBackup performs an end-to-end WordPress backup migration:
// 1. Safely extracts wp-content (.zip or directory) with zip-slip protection.
// 2. Optionally imports a .sql dump into WPDB and runs PHP-serialization-safe URL rewrites.
// 3. Inventories all themes (classic vs FSE block) and scans all plugins for OCap risk signals.
func MigrateLocalBackup(ctx context.Context, cfg LocalMigrationConfig) (*MigrationReport, error) {
	t0 := time.Now()
	if cfg.TablePrefix == "" {
		cfg.TablePrefix = "wp_"
	}
	if cfg.TargetDir == "" {
		return nil, fmt.Errorf("importer: TargetDir is required")
	}
	if err := os.MkdirAll(cfg.TargetDir, 0o755); err != nil {
		return nil, err
	}

	rep := &MigrationReport{
		GeneratedAt: time.Now().UTC(),
		Source:      cfg.SourcePath,
		OldSiteURL:  cfg.OldSiteURL,
		NewSiteURL:  cfg.NewSiteURL,
	}

	// Stage 1: Extract archive or copy directory safely
	if cfg.SourcePath != "" {
		st, err := os.Stat(cfg.SourcePath)
		if err != nil {
			return nil, fmt.Errorf("importer: stat source %q: %w", cfg.SourcePath, err)
		}
		if !st.IsDir() && strings.HasSuffix(strings.ToLower(cfg.SourcePath), ".zip") {
			n, err := extractZipSafe(cfg.SourcePath, cfg.TargetDir)
			if err != nil {
				return nil, err
			}
			rep.FilesExtracted = n
		} else if st.IsDir() {
			n, err := copyDirSafe(cfg.SourcePath, cfg.TargetDir)
			if err != nil {
				return nil, err
			}
			rep.FilesExtracted = n
		}
	}

	// Locate wp-content root inside TargetDir
	wpContentRoot := cfg.TargetDir
	if st, err := os.Stat(filepath.Join(cfg.TargetDir, "wp-content")); err == nil && st.IsDir() {
		wpContentRoot = filepath.Join(cfg.TargetDir, "wp-content")
	}

	// Count copied uploads
	uploadsDir := filepath.Join(wpContentRoot, "uploads")
	_ = filepath.Walk(uploadsDir, func(_ string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			rep.MediaFiles++
		}
		return nil
	})

	// Stage 2: Optional SQL dump import + PHP-serialization-safe URL rewriting
	if cfg.SQLDumpPath != "" && cfg.WPDB != nil {
		rawSQL, err := os.ReadFile(cfg.SQLDumpPath)
		if err != nil {
			return nil, fmt.Errorf("importer: read sql dump: %w", err)
		}
		stmts := splitSQLStatements(string(rawSQL))
		for _, stmt := range stmts {
			if _, err := cfg.WPDB.Exec(ctx, stmt); err != nil {
				return nil, fmt.Errorf("importer: sql exec failed: %w", err)
			}
			rep.SQLStatements++
		}
	}
	if cfg.WPDB != nil && cfg.OldSiteURL != "" && cfg.NewSiteURL != "" && cfg.OldSiteURL != cfg.NewSiteURL {
		rewrites, err := rewriteDatabaseURLs(ctx, cfg.WPDB, cfg.OldSiteURL, cfg.NewSiteURL)
		if err != nil {
			return nil, err
		}
		rep.URLRewrites = rewrites
	}

	// Stage 3: Inventory themes & scan plugins for OCap capability recommendations
	rep.Themes = inspectThemesDir(filepath.Join(wpContentRoot, "themes"))
	rep.Plugins = inspectPluginsDir(filepath.Join(wpContentRoot, "plugins"))
	rep.DurationMs = time.Since(t0).Milliseconds()
	return rep, nil
}

// RenderMarkdown formats MigrationReport as a clean operator-ready Markdown report.
func (r *MigrationReport) RenderMarkdown() string {
	var b strings.Builder
	b.WriteString("# GoPress WordPress Migration & OCap Readiness Report\n\n")
	fmt.Fprintf(&b, "- **Generated:** `%s`\n", r.GeneratedAt.Format(time.RFC3339))
	fmt.Fprintf(&b, "- **Source:** `%s`\n", r.Source)
	if r.OldSiteURL != "" {
		fmt.Fprintf(&b, "- **URL Rewrite:** `%s` → `%s` (%d rows updated)\n", r.OldSiteURL, r.NewSiteURL, r.URLRewrites)
	}
	fmt.Fprintf(&b, "- **Files Extracted:** %d (%d media uploads)\n", r.FilesExtracted, r.MediaFiles)
	fmt.Fprintf(&b, "- **SQL Statements Imported:** %d\n", r.SQLStatements)
	fmt.Fprintf(&b, "- **Duration:** %d ms\n\n", r.DurationMs)

	b.WriteString("## Themes\n\n| Theme | Engine Mode | `theme.json` | PHP Files |\n| :--- | :--- | :--- | :--- |\n")
	for _, th := range r.Themes {
		mode := "Classic PHP (SliceVM)"
		if th.Kind == "block" {
			mode = "FSE Block Theme (Native Go)"
		}
		fmt.Fprintf(&b, "| `%s` | %s | %v | %d |\n", th.Slug, mode, th.HasJSON, th.PHPFiles)
	}

	b.WriteString("\n## Plugins & Recommended OCap Policies\n\n| Plugin | PHP Files | Risk | Recommended Capabilities |\n| :--- | :--- | :--- | :--- |\n")
	for _, pl := range r.Plugins {
		fmt.Fprintf(&b, "| `%s` | %d | **%s** | %s |\n", pl.Slug, pl.PHPFiles, strings.ToUpper(pl.RiskLevel), pl.RecommendedCap)
	}
	return b.String()
}

// ToJSON serializes the report as pretty JSON.
func (r *MigrationReport) ToJSON() ([]byte, error) {
	return json.MarshalIndent(r, "", "  ")
}

func extractZipSafe(zipPath, dstRoot string) (int, error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return 0, fmt.Errorf("importer: open zip: %w", err)
	}
	defer zr.Close()
	count := 0
	for _, f := range zr.File {
		cleanRel := strings.TrimLeft(filepath.ToSlash(f.Name), "/")
		if cleanRel == "" || strings.Contains(cleanRel, "..") {
			return count, fmt.Errorf("importer: zip-slip blocked for entry %q", f.Name)
		}
		dst, err := security.SafeJoin(dstRoot, cleanRel)
		if err != nil {
			return count, fmt.Errorf("importer: zip-slip blocked for %q: %w", f.Name, err)
		}
		if f.FileInfo().IsDir() {
			_ = os.MkdirAll(dst, 0o755)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return count, err
		}
		rc, err := f.Open()
		if err != nil {
			return count, err
		}
		outF, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			_ = rc.Close()
			return count, err
		}
		_, copyErr := io.Copy(outF, io.LimitReader(rc, 64<<20))
		_ = outF.Close()
		_ = rc.Close()
		if copyErr != nil {
			return count, copyErr
		}
		count++
	}
	return count, nil
}

func copyDirSafe(srcRoot, dstRoot string) (int, error) {
	count := 0
	err := filepath.Walk(srcRoot, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(srcRoot, p)
		if err != nil || rel == "." {
			return nil
		}
		dst, err := security.SafeJoin(dstRoot, rel)
		if err != nil {
			return err
		}
		if info.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.Create(dst)
		if err != nil {
			return err
		}
		defer out.Close()
		if _, err := io.Copy(out, in); err != nil {
			return err
		}
		count++
		return nil
	})
	return count, err
}

func splitSQLStatements(sqlText string) []string {
	var out []string
	var cur strings.Builder
	inSingle := false
	inDouble := false
	lines := strings.Split(sqlText, "\n")
	for _, rawLine := range lines {
		trimmed := strings.TrimSpace(rawLine)
		if !inSingle && !inDouble && (trimmed == "" || strings.HasPrefix(trimmed, "--") || strings.HasPrefix(trimmed, "#")) {
			continue
		}
		for i := 0; i < len(rawLine); i++ {
			ch := rawLine[i]
			if ch == '\\' && (inSingle || inDouble) && i+1 < len(rawLine) {
				cur.WriteByte(ch)
				i++
				cur.WriteByte(rawLine[i])
				continue
			}
			if ch == '\'' && !inDouble {
				inSingle = !inSingle
			} else if ch == '"' && !inSingle {
				inDouble = !inDouble
			} else if ch == ';' && !inSingle && !inDouble {
				if s := strings.TrimSpace(cur.String()); s != "" {
					out = append(out, s)
				}
				cur.Reset()
				continue
			}
			cur.WriteByte(ch)
		}
		cur.WriteByte('\n')
	}
	if s := strings.TrimSpace(cur.String()); s != "" {
		out = append(out, s)
	}
	return out
}

func rewriteDatabaseURLs(ctx context.Context, wpdb *db.WPDB, oldURL, newURL string) (int, error) {
	rewritten := 0
	// Rewrite wp_options (PHP-serialization safe!)
	optsTbl := wpdb.MustTable("options")
	if rows, err := wpdb.GetResults(ctx, "SELECT option_id, option_value FROM `"+optsTbl+"`"); err == nil {
		for _, r := range rows {
			val := dbStr(r["option_value"])
			if !strings.Contains(val, oldURL) {
				continue
			}
			updated := replaceURLsSafe(val, oldURL, newURL)
			if updated != val {
				_, _ = wpdb.Exec(ctx, "UPDATE `"+optsTbl+"` SET option_value = ? WHERE option_id = ?", updated, r["option_id"])
				rewritten++
			}
		}
	}
	// Rewrite wp_posts.post_content & guid
	postsTbl := wpdb.MustTable("posts")
	if rows, err := wpdb.GetResults(ctx, "SELECT ID, post_content, guid FROM `"+postsTbl+"`"); err == nil {
		for _, r := range rows {
			pc := dbStr(r["post_content"])
			gd := dbStr(r["guid"])
			newPC := strings.ReplaceAll(pc, oldURL, newURL)
			newGD := strings.ReplaceAll(gd, oldURL, newURL)
			if newPC != pc || newGD != gd {
				_, _ = wpdb.Exec(ctx, "UPDATE `"+postsTbl+"` SET post_content = ?, guid = ? WHERE ID = ?", newPC, newGD, r["ID"])
				rewritten++
			}
		}
	}
	// Rewrite wp_postmeta (PHP-serialization safe!)
	metaTbl := wpdb.MustTable("postmeta")
	if rows, err := wpdb.GetResults(ctx, "SELECT meta_id, meta_value FROM `"+metaTbl+"`"); err == nil {
		for _, r := range rows {
			val := dbStr(r["meta_value"])
			if !strings.Contains(val, oldURL) {
				continue
			}
			updated := replaceURLsSafe(val, oldURL, newURL)
			if updated != val {
				_, _ = wpdb.Exec(ctx, "UPDATE `"+metaTbl+"` SET meta_value = ? WHERE meta_id = ?", updated, r["meta_id"])
				rewritten++
			}
		}
	}
	return rewritten, nil
}

func dbStr(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case []byte:
		return string(x)
	default:
		return fmt.Sprint(x)
	}
}

// replaceURLsSafe rewrites URLs in both plain strings and PHP-serialized blobs without breaking byte lengths.
func replaceURLsSafe(raw, oldURL, newURL string) string {
	if !strings.Contains(raw, oldURL) {
		return raw
	}
	if phpser.IsSerialized(raw) {
		if parsed, err := phpser.Unserialize(raw); err == nil {
			replaced := replaceURLsRecursive(parsed, oldURL, newURL)
			if reser, err2 := phpser.Serialize(replaced); err2 == nil {
				return reser
			}
		}
	}
	return strings.ReplaceAll(raw, oldURL, newURL)
}

func replaceURLsRecursive(v any, oldURL, newURL string) any {
	switch x := v.(type) {
	case string:
		return strings.ReplaceAll(x, oldURL, newURL)
	case *phpser.OrderedMap:
		out := &phpser.OrderedMap{Entries: make([]phpser.Entry, len(x.Entries))}
		for i, ent := range x.Entries {
			k := ent.Key
			if ks, ok := k.(string); ok {
				k = strings.ReplaceAll(ks, oldURL, newURL)
			}
			out.Entries[i] = phpser.Entry{Key: k, Value: replaceURLsRecursive(ent.Value, oldURL, newURL)}
		}
		return out
	case *phpser.PHPObject:
		props := replaceURLsRecursive(x.Properties, oldURL, newURL).(*phpser.OrderedMap)
		return &phpser.PHPObject{ClassName: x.ClassName, Properties: props}
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = replaceURLsRecursive(item, oldURL, newURL)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, item := range x {
			out[strings.ReplaceAll(k, oldURL, newURL)] = replaceURLsRecursive(item, oldURL, newURL)
		}
		return out
	default:
		return v
	}
}

func inspectThemesDir(themesRoot string) []ThemeMigrationEntry {
	entries, err := os.ReadDir(themesRoot)
	if err != nil {
		return nil
	}
	var out []ThemeMigrationEntry
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		dir := filepath.Join(themesRoot, e.Name())
		kind := "classic"
		if template.IsBlockTheme(dir) {
			kind = "block"
		}
		_, errJSON := os.Stat(filepath.Join(dir, "theme.json"))
		phpCount := 0
		_ = filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
			if err == nil && !info.IsDir() && strings.HasSuffix(strings.ToLower(p), ".php") {
				phpCount++
			}
			return nil
		})
		out = append(out, ThemeMigrationEntry{
			Slug:     e.Name(),
			Kind:     kind,
			HasJSON:  errJSON == nil,
			PHPFiles: phpCount,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Slug < out[j].Slug })
	return out
}

func inspectPluginsDir(pluginsRoot string) []PluginRiskEntry {
	entries, err := os.ReadDir(pluginsRoot)
	if err != nil {
		return nil
	}
	var out []PluginRiskEntry
	for _, e := range entries {
		slug := strings.TrimSuffix(e.Name(), ".php")
		if e.Name() == "index.php" {
			continue
		}
		full := filepath.Join(pluginsRoot, e.Name())
		rec := PluginRiskEntry{Slug: slug, RiskLevel: "low"}
		scanFile := func(p string) {
			raw, err := os.ReadFile(p)
			if err != nil {
				return
			}
			src := string(raw)
			if strings.Contains(src, "wpdb->insert") || strings.Contains(src, "wpdb->update") || strings.Contains(src, "wpdb->query") || strings.Contains(src, "update_option") || strings.Contains(src, "dbDelta") {
				rec.UsesDBWrite = true
			}
			if strings.Contains(src, "wp_remote_get") || strings.Contains(src, "wp_remote_post") || strings.Contains(src, "wp_remote_request") || strings.Contains(src, "curl_exec") {
				rec.UsesOutbound = true
			}
			if strings.Contains(src, "wp_mail(") {
				rec.UsesMail = true
			}
		}
		if e.IsDir() {
			_ = filepath.Walk(full, func(p string, info os.FileInfo, err error) error {
				if err == nil && !info.IsDir() && strings.HasSuffix(strings.ToLower(p), ".php") {
					rec.PHPFiles++
					scanFile(p)
				}
				return nil
			})
		} else if strings.HasSuffix(strings.ToLower(e.Name()), ".php") {
			rec.PHPFiles = 1
			scanFile(full)
		}
		var caps []string
		if rec.UsesDBWrite {
			caps = append(caps, "DB R/W")
		} else {
			caps = append(caps, "DB RO")
		}
		if rec.UsesMail {
			caps = append(caps, "wp_mail")
		}
		if rec.UsesOutbound {
			caps = append(caps, "Outbound Allowlist Review")
		}
		if rec.UsesOutbound && rec.UsesDBWrite {
			rec.RiskLevel = "high"
		} else if rec.UsesDBWrite || rec.UsesOutbound || rec.UsesMail {
			rec.RiskLevel = "medium"
		}
		rec.RecommendedCap = strings.Join(caps, ", ")
		out = append(out, rec)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Slug < out[j].Slug })
	return out
}
