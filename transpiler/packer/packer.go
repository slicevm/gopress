package packer

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	gpruntime "github.com/gopress/gopress/internal/runtime"
	"github.com/gopress/gopress/transpiler/astbridge"
	"github.com/gopress/gopress/transpiler/codegen"
	"github.com/gopress/gopress/transpiler/report"
)

// PluginSpec defines a WordPress plugin source directory (or single .php file) and its entry file.
type PluginSpec struct {
	Slug       string       // e.g. "contact-form-7" or "hello"
	Source     string       // Directory or single .php file
	EntryRel   string       // Relative entry PHP path (e.g. "wp-contact-form-7.php" or "hello.php")
	Extensions []PluginSpec // Dependent plugins declaring `Requires Plugins: <Slug>` co-located in this sandbox
}

// ThemeSpec defines a WordPress theme source directory.
type ThemeSpec struct {
	Slug   string // e.g. "twentytwentyone"
	Source string // Directory containing style.css, functions.php, templates
}

// PackConfig configures an end-to-end WordPress theme+plugins transpilation and SliceVM .cas build.
type PackConfig struct {
	RepoRoot    string
	Theme       ThemeSpec
	ParentTheme ThemeSpec // Optional parent theme when Theme is a WordPress child theme
	Plugins     []PluginSpec
	WorkDir     string // Directory where generated TypeScript bundle is written
	OutputCAS   string // Destination .cas archive path
	ReportPath  string // Optional JSON diagnostics report output path
	SliceBin    string
}

// Result summarizes the completed transpilation and .cas build.
type Result struct {
	CASPath    string
	CASBytes   int64
	PackLog    string
	Report     report.BundleReport
}

// BuildAndPack transpiles the configured theme and all plugins using nikic/PHP-Parser v5 -> Go codegen ->
// TypeScript + @gopress/php-rt + @gopress/wp-sdk + worker -> Zero-Stat BLAKE3 .cas archive via `slice pack`.
func BuildAndPack(ctx context.Context, cfg PackConfig) (*Result, error) {
	parser := astbridge.NewNikicParser(cfg.RepoRoot)

	if err := os.RemoveAll(cfg.WorkDir); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(cfg.WorkDir, "mods"), 0o755); err != nil {
		return nil, err
	}

	// 1. Copy runtime TS modules (@gopress/php-rt, @gopress/wp-sdk, worker)
	if err := copyRuntimeModules(cfg.RepoRoot, cfg.WorkDir); err != nil {
		return nil, err
	}

	var allReports []report.FileReport
	var imports []string
	var registrations []string
	modIdx := 0

	emitTarget := func(targetPath, rootDir, vfsPrefix string) error {
		dump, err := parser.ParsePath(ctx, targetPath, rootDir)
		if err != nil {
			return err
		}
		for _, f := range dump.Files {
			modIdx++
			vfsPath := filepath.ToSlash(filepath.Join(vfsPrefix, f.Path))
			modFile := fmt.Sprintf("m_%04d.ts", modIdx)
			tsCode, frep := codegen.EmitFile(f, vfsPath, "../runtime/php-rt/context.ts")
			if err := os.WriteFile(filepath.Join(cfg.WorkDir, "mods", modFile), []byte(tsCode), 0o644); err != nil {
				return err
			}
			allReports = append(allReports, frep)
			fnAlias := fmt.Sprintf("reg_%04d", modIdx)
			imports = append(imports, fmt.Sprintf(`import { register as %s } from "./mods/%s";`, fnAlias, modFile))
			registrations = append(registrations, fmt.Sprintf("    %s(ctx);", fnAlias))
		}
		return nil
	}

	// 2. Transpile Active Theme (+ optional Parent Theme)
	themeFunctions := ""
	if cfg.Theme.Source != "" {
		if err := emitTarget(cfg.Theme.Source, cfg.Theme.Source, "themes/"+cfg.Theme.Slug); err != nil {
			return nil, fmt.Errorf("packer: transpile theme %s: %w", cfg.Theme.Slug, err)
		}
		if _, err := os.Stat(filepath.Join(cfg.Theme.Source, "functions.php")); err == nil {
			themeFunctions = fmt.Sprintf("themes/%s/functions.php", cfg.Theme.Slug)
		}
	}
	parentThemeFunctions := ""
	if cfg.ParentTheme.Source != "" && cfg.ParentTheme.Slug != cfg.Theme.Slug {
		if err := emitTarget(cfg.ParentTheme.Source, cfg.ParentTheme.Source, "themes/"+cfg.ParentTheme.Slug); err != nil {
			return nil, fmt.Errorf("packer: transpile parent theme %s: %w", cfg.ParentTheme.Slug, err)
		}
		if _, err := os.Stat(filepath.Join(cfg.ParentTheme.Source, "functions.php")); err == nil {
			parentThemeFunctions = fmt.Sprintf("themes/%s/functions.php", cfg.ParentTheme.Slug)
		}
	}

	// 3. Transpile Plugins
	var pluginEntriesJS []string
	for _, pl := range cfg.Plugins {
		st, err := os.Stat(pl.Source)
		if err != nil {
			return nil, fmt.Errorf("packer: stat plugin %s: %w", pl.Slug, err)
		}
		if st.IsDir() {
			if err := emitTarget(pl.Source, pl.Source, "plugins/"+pl.Slug); err != nil {
				return nil, fmt.Errorf("packer: transpile plugin %s: %w", pl.Slug, err)
			}
			entryVFS := filepath.ToSlash(filepath.Join("plugins", pl.Slug, pl.EntryRel))
			pluginEntriesJS = append(pluginEntriesJS, fmt.Sprintf(`    { slug: %q, entry: %q },`, pl.Slug, entryVFS))
		} else {
			if err := emitTarget(pl.Source, filepath.Dir(pl.Source), "plugins"); err != nil {
				return nil, fmt.Errorf("packer: transpile plugin %s: %w", pl.Slug, err)
			}
			entryVFS := "plugins/" + filepath.Base(pl.Source)
			pluginEntriesJS = append(pluginEntriesJS, fmt.Sprintf(`    { slug: %q, entry: %q },`, pl.Slug, entryVFS))
		}
	}

	// 4. Generate SliceVM Worker entrypoint index.ts
	var entry strings.Builder
	entry.WriteString("/* Auto-generated GoPress SliceVM Worker Bundle Entrypoint */\n")
	entry.WriteString(`import { createGoPressWorker } from "./runtime/worker/index.ts";` + "\n")
	entry.WriteString(`import { PhpContext } from "./runtime/php-rt/context.ts";` + "\n")
	for _, imp := range imports {
		entry.WriteString(imp + "\n")
	}
	entry.WriteString("\nexport default createGoPressWorker({\n")
	fmt.Fprintf(&entry, "  themeSlug: %q,\n", cfg.Theme.Slug)
	if cfg.ParentTheme.Slug != "" {
		fmt.Fprintf(&entry, "  parentThemeSlug: %q,\n", cfg.ParentTheme.Slug)
	}
	if themeFunctions != "" {
		fmt.Fprintf(&entry, "  themeFunctions: %q,\n", themeFunctions)
	}
	if parentThemeFunctions != "" {
		fmt.Fprintf(&entry, "  parentThemeFunctions: %q,\n", parentThemeFunctions)
	}
	entry.WriteString("  pluginEntries: [\n")
	for _, pe := range pluginEntriesJS {
		entry.WriteString(pe + "\n")
	}
	entry.WriteString("  ],\n")
	entry.WriteString("  registerAll(ctx: PhpContext) {\n")
	for _, r := range registrations {
		entry.WriteString(r + "\n")
	}
	entry.WriteString("  },\n});\n")

	if err := os.WriteFile(filepath.Join(cfg.WorkDir, "index.ts"), []byte(entry.String()), 0o644); err != nil {
		return nil, err
	}

	// 5. Build diagnostics report
	bundleRep := report.Build(allReports)
	if cfg.ReportPath != "" {
		_ = os.MkdirAll(filepath.Dir(cfg.ReportPath), 0o755)
		rawRep, _ := json.MarshalIndent(bundleRep, "", "  ")
		_ = os.WriteFile(cfg.ReportPath, rawRep, 0o644)
	}

	// 6. Pack into a single Zero-Stat BLAKE3 .cas archive via SliceVM!
	packLog, err := gpruntime.PackCAS(ctx, cfg.WorkDir, cfg.OutputCAS, cfg.SliceBin)
	if err != nil {
		return &Result{CASPath: cfg.OutputCAS, PackLog: packLog, Report: bundleRep}, err
	}
	var casBytes int64
	if st, err := os.Stat(cfg.OutputCAS); err == nil {
		casBytes = st.Size()
	}
	return &Result{
		CASPath:  cfg.OutputCAS,
		CASBytes: casBytes,
		PackLog:  packLog,
		Report:   bundleRep,
	}, nil
}

func copyRuntimeModules(repoRoot, dstRoot string) error {
	runtimeRoot := filepath.Join(repoRoot, "runtime")
	return filepath.WalkDir(runtimeRoot, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "node_modules" || d.Name() == "target" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(strings.ToLower(d.Name()), ".ts") {
			return nil
		}
		rel, err := filepath.Rel(repoRoot, p)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return fmt.Errorf("copy runtime %s: %w", rel, err)
		}
		dst := filepath.Join(dstRoot, rel)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		return os.WriteFile(dst, data, 0o644)
	})
}
