package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gopress/gopress/transpiler/packer"
	"github.com/gopress/gopress/transpiler/report"
)

func main() {
	mode := flag.String("mode", "modules", "Build mode: 'modules' (per-plugin & per-theme .cas + saved TS) or 'monolith' (single site.cas)")
	repoRoot := flag.String("repo", ".", "GoPress repository root")
	bundleDir := flag.String("bundle-dir", "bundles", "Output bundles root directory")
	themeSlug := flag.String("theme-slug", "twentytwentyone-showcase", "Active WordPress theme slug")
	themeDir := flag.String("theme-dir", "themes/twentytwentyone-showcase", "Active theme source directory")
	parentSlug := flag.String("parent-theme-slug", "twentytwentyone", "Optional parent theme slug (when using a child theme)")
	parentDir := flag.String("parent-theme-dir", "reference/themes/twentytwentyone", "Optional parent theme source directory")
	pluginsArg := flag.String("plugins",
		"hello=reference/wordpress/wp-content/plugins/hello.php:hello.php,"+
			"akismet=reference/wordpress/wp-content/plugins/akismet:akismet.php,"+
			"contact-form-7=reference/plugins/contact-form-7:wp-contact-form-7.php,"+
			"advanced-custom-fields=reference/plugins/advanced-custom-fields:acf.php,"+
			"redirection=reference/plugins/redirection:redirection.php,"+
			"autodescription=reference/plugins/autodescription:autodescription.php,"+
			"woocommerce=reference/plugins/woocommerce:woocommerce.php",
		"Comma-separated plugin specs: slug=path:entry.php")
	workDir := flag.String("work", "bundles/ts", "Monolith mode: Output directory for generated TypeScript")
	outCAS := flag.String("out", "bundles/site.cas", "Monolith mode: Output SliceVM .cas archive path")
	repPath := flag.String("report", "bundles/report.json", "Output JSON diagnostics report path")
	flag.Parse()

	absRepo, err := filepath.Abs(*repoRoot)
	if err != nil {
		log.Fatal(err)
	}

	var plugins []packer.PluginSpec
	for _, raw := range strings.Split(*pluginsArg, ",") {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		eq := strings.IndexByte(raw, '=')
		if eq <= 0 {
			log.Fatalf("invalid plugin spec %q (want slug=path:entry.php)", raw)
		}
		slug := raw[:eq]
		rest := raw[eq+1:]
		colon := strings.LastIndexByte(rest, ':')
		if colon <= 1 {
			log.Fatalf("invalid plugin spec %q (missing :entry.php)", raw)
		}
		src := rest[:colon]
		if !filepath.IsAbs(src) {
			src = filepath.Join(absRepo, src)
		}
		entry := rest[colon+1:]
		plugins = append(plugins, packer.PluginSpec{Slug: slug, Source: src, EntryRel: entry})
	}

	tDir := *themeDir
	if tDir != "" && !filepath.IsAbs(tDir) {
		tDir = filepath.Join(absRepo, tDir)
	}
	pDir := *parentDir
	if pDir != "" && !filepath.IsAbs(pDir) {
		pDir = filepath.Join(absRepo, pDir)
	}

	ctx := context.Background()
	if *mode == "monolith" {
		cfg := packer.PackConfig{
			RepoRoot:    absRepo,
			Theme:       packer.ThemeSpec{Slug: *themeSlug, Source: tDir},
			ParentTheme: packer.ThemeSpec{Slug: *parentSlug, Source: pDir},
			Plugins:     plugins,
			WorkDir:     filepath.Join(absRepo, *workDir),
			OutputCAS:   filepath.Join(absRepo, *outCAS),
			ReportPath:  filepath.Join(absRepo, *repPath),
		}
		fmt.Printf("[gopress-transpile] Monolith mode: theme=%s + %d plugins -> %s\n", *themeSlug, len(plugins), cfg.OutputCAS)
		res, err := packer.BuildAndPack(ctx, cfg)
		if err != nil {
			log.Fatalf("[gopress-transpile] ERROR: %v", err)
		}
		fmt.Printf("[gopress-transpile] SUCCESS! Packed %s (%d KB)\n", res.CASPath, res.CASBytes/1024)
		return
	}

	// Default: Per-Module Standalone .cas + Saved TypeScript Source Tree
	absBundleDir := *bundleDir
	if !filepath.IsAbs(absBundleDir) {
		absBundleDir = filepath.Join(absRepo, absBundleDir)
	}
	start := time.Now()
	fmt.Printf("[gopress-transpile] Modular mode: building isolated .cas + TS bundles in %s\n", absBundleDir)

	var combinedFiles []report.FileReport

	// 1. Build active theme (+ parent theme standalone if distinct)
	if tDir != "" {
		t0 := time.Now()
		man, rep, err := packer.BuildThemeModule(ctx, absRepo, absBundleDir,
			packer.ThemeSpec{Slug: *themeSlug, Source: tDir},
			packer.ThemeSpec{Slug: *parentSlug, Source: pDir},
			"")
		if err != nil {
			log.Fatalf("[gopress-transpile] theme %s failed: %v", *themeSlug, err)
		}
		combinedFiles = append(combinedFiles, rep.Files...)
		fmt.Printf("  [theme]  %-26s -> %3d TS files | %6d KB .cas | %dms\n",
			man.Slug, man.TSFiles, man.CASBytes/1024, time.Since(t0).Milliseconds())
	}
	if pDir != "" && *parentSlug != "" && *parentSlug != *themeSlug {
		t0 := time.Now()
		man, _, err := packer.BuildThemeModule(ctx, absRepo, absBundleDir,
			packer.ThemeSpec{Slug: *parentSlug, Source: pDir},
			packer.ThemeSpec{},
			"")
		if err != nil {
			log.Fatalf("[gopress-transpile] parent theme %s failed: %v", *parentSlug, err)
		}
		fmt.Printf("  [theme]  %-26s -> %3d TS files | %6d KB .cas | %dms\n",
			man.Slug, man.TSFiles, man.CASBytes/1024, time.Since(t0).Milliseconds())
	}

	// 2. Build each plugin into its own isolated directory (co-locating WP 6.5+ `Requires Plugins:` extensions)
	groupedPlugins := packer.GroupPluginSpecsByRequires(plugins)
	for _, pl := range groupedPlugins {
		t0 := time.Now()
		man, rep, err := packer.BuildPluginModule(ctx, absRepo, absBundleDir, pl, "")
		if err != nil {
			log.Fatalf("[gopress-transpile] plugin %s failed: %v", pl.Slug, err)
		}
		combinedFiles = append(combinedFiles, rep.Files...)
		fmt.Printf("  [plugin] %-26s -> %3d TS files | %6d KB .cas | fuel=%dM mem=%dMB | %dms\n",
			man.Slug, man.TSFiles, man.CASBytes/1024, man.OCap.FuelLimit/1_000_000, man.OCap.MemoryMB, time.Since(t0).Milliseconds())
	}

	// 3. Write aggregate report.json for X-Ray dashboard parity
	agg := report.Build(combinedFiles)
	rawRep, _ := json.MarshalIndent(agg, "", "  ")
	absRepPath := *repPath
	if !filepath.IsAbs(absRepPath) {
		absRepPath = filepath.Join(absRepo, absRepPath)
	}
	_ = os.WriteFile(absRepPath, rawRep, 0o644)

	fmt.Printf("[gopress-transpile] ALL MODULES READY in %v (%d/%d clean PHP files, %d KB TS)\n",
		time.Since(start).Round(time.Millisecond), agg.CleanFiles, agg.TotalFiles, agg.TotalEmittedBytes/1024)
}
