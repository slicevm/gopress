package packer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	gpruntime "github.com/gopress/gopress/internal/runtime"
	"github.com/gopress/gopress/transpiler/analyze"
	"github.com/gopress/gopress/transpiler/astbridge"
	"github.com/gopress/gopress/transpiler/codegen"
	"github.com/gopress/gopress/transpiler/report"
)

// Type aliases keep internal/runtime as the single source of truth for per-module OCap & manifest schemas.
type (
	ModuleOCap     = gpruntime.ModuleOCap
	ModuleManifest = gpruntime.ModuleManifest
)

// DefaultOCapForModule derives least-privilege OCap defaults based on module kind and WordPress conventions
// (zero plugin-specific hardcoding — admin can customize any module's manifest.json!).
func DefaultOCapForModule(kind string, fileCount int) ModuleOCap {
	if kind == "theme" {
		return ModuleOCap{
			AllowNet:     []string{},
			FuelLimit:    200_000_000,
			MemoryMB:     512,
			AllowDBWrite: false,
			AllowMail:    false,
		}
	}
	// Smaller single-file plugins get tighter deterministic cages automatically
	if fileCount <= 5 {
		return ModuleOCap{
			AllowNet:     []string{},
			FuelLimit:    50_000_000,
			MemoryMB:     128,
			AllowDBWrite: false,
			AllowMail:    false,
		}
	}
	// Large enterprise plugins (e.g. e-commerce / social networks / LMS with 500+ PHP files)
	if fileCount >= 500 {
		fuel := uint64(1_000_000_000)
		if fileCount > 2000 {
			fuel = 5_000_000_000
		} else if fileCount > 1000 {
			fuel = 2_000_000_000
		}
		return ModuleOCap{
			AllowNet:     []string{},
			FuelLimit:    fuel,
			MemoryMB:     1024,
			AllowDBWrite: true,
			AllowMail:    true,
			Replicas:     1,
			MaxReplicas:  4,
		}
	}
	return ModuleOCap{
		AllowNet:     []string{},
		FuelLimit:    200_000_000,
		MemoryMB:     512,
		AllowDBWrite: true,
		AllowMail:    true,
	}
}

var reWPRequiresPlugins = regexp.MustCompile(`(?im)^\s*\*?\s*Requires\s+Plugins\s*:\s*(.+)$`)

// ParseRequiresPlugins parses WordPress 6.5+'s standard `Requires Plugins:` plugin header
// (e.g. `Requires Plugins: woocommerce`) and returns normalized parent plugin slugs.
func ParseRequiresPlugins(source, entryRel string) []string {
	entryPath := source
	if st, err := os.Stat(source); err == nil && st.IsDir() {
		entryPath = filepath.Join(source, filepath.FromSlash(entryRel))
	}
	f, err := os.Open(entryPath)
	if err != nil {
		return nil
	}
	defer f.Close()
	buf := make([]byte, 8192)
	n, _ := f.Read(buf)
	m := reWPRequiresPlugins.FindStringSubmatch(string(buf[:n]))
	if len(m) < 2 {
		return nil
	}
	var out []string
	for _, part := range strings.Split(m[1], ",") {
		slug := strings.ToLower(strings.TrimSpace(part))
		if slug != "" {
			out = append(out, slug)
		}
	}
	return out
}

// GroupPluginSpecsByRequires groups WordPress extension plugins declaring `Requires Plugins: <parent>`
// into their parent plugin's SliceVM sandbox so PHP class inheritance (`extends WC_Payment_Gateway`,
// `extends \Elementor\Widget_Base`) executes natively while keeping unrelated plugins isolated.
func GroupPluginSpecsByRequires(plugins []PluginSpec) []PluginSpec {
	bySlug := make(map[string]int, len(plugins))
	for i, pl := range plugins {
		bySlug[strings.ToLower(pl.Slug)] = i
	}
	attached := make(map[int]bool)
	children := make(map[int][]PluginSpec)
	for i, pl := range plugins {
		reqs := ParseRequiresPlugins(pl.Source, pl.EntryRel)
		for _, parentSlug := range reqs {
			if pIdx, ok := bySlug[parentSlug]; ok && pIdx != i {
				children[pIdx] = append(children[pIdx], pl)
				attached[i] = true
				break
			}
		}
	}
	out := make([]PluginSpec, 0, len(plugins))
	for i, pl := range plugins {
		if attached[i] {
			continue
		}
		if exts := children[i]; len(exts) > 0 {
			pl.Extensions = append(append([]PluginSpec{}, pl.Extensions...), exts...)
		}
		out = append(out, pl)
	}
	return out
}

// BuildPluginModule transpiles ONE WordPress plugin (plus any co-located `Requires Plugins:` extensions)
// into a lean SHA-256-verified `lazy_mods.bin` archive sharing ONE precompiled `gopress-runtime.cas`
// (eliminating ~5.4 MB of duplicated php-rt + wp-sdk per plugin!), plus `vfs_paths.json`, `manifest.json`, and `report.json`.
func BuildPluginModule(ctx context.Context, repoRoot, bundleDir string, pl PluginSpec, sliceBin string) (*ModuleManifest, *report.BundleReport, error) {
	modRoot := filepath.Join(bundleDir, "plugins", pl.Slug)
	tsDir := filepath.Join(modRoot, "ts")
	oldCASPath := filepath.Join(modRoot, "plugin.cas")
	lazyPath := filepath.Join(modRoot, "lazy_mods.bin")
	vfsPathFile := filepath.Join(modRoot, "vfs_paths.json")
	repPath := filepath.Join(modRoot, "report.json")
	manPath := filepath.Join(modRoot, "manifest.json")

	st, err := os.Stat(pl.Source)
	if err != nil {
		return nil, nil, fmt.Errorf("module packer: stat plugin %s: %w", pl.Slug, err)
	}
	if err := os.MkdirAll(modRoot, 0o755); err != nil {
		return nil, nil, err
	}
	// Clean up legacy per-plugin ts/ and duplicated plugin.cas on rebuild
	_ = os.RemoveAll(tsDir)
	_ = os.Remove(oldCASPath)

	// Build/reuse ONE shared precompiled gopress-runtime.cas for all plugins & themes
	_, casSHA, casBytes, err := EnsureSharedRuntimeCAS(ctx, repoRoot, bundleDir, sliceBin)
	if err != nil {
		return nil, nil, err
	}

	parser := astbridge.NewNikicParser(repoRoot)
	var entryWPFile string
	if st.IsDir() {
		entryWPFile = filepath.ToSlash(filepath.Join(pl.Slug, pl.EntryRel))
	} else {
		entryWPFile = filepath.Base(pl.Source)
	}

	type parsedUnit struct {
		slug      string
		source    string
		vfsPrefix string
		entryVFS  string
		files     []astbridge.FileAST
	}
	group := append([]PluginSpec{pl}, pl.Extensions...)
	var units []parsedUnit
	var allDumpFiles []astbridge.FileAST
	for _, sub := range group {
		subSt, statErr := os.Stat(sub.Source)
		if statErr != nil {
			return nil, nil, fmt.Errorf("module packer: stat plugin %s: %w", sub.Slug, statErr)
		}
		var subRoot, subPrefix, subEntryVFS string
		if subSt.IsDir() {
			subRoot = sub.Source
			subPrefix = "plugins/" + sub.Slug
			subEntryVFS = filepath.ToSlash(filepath.Join("plugins", sub.Slug, sub.EntryRel))
		} else {
			subRoot = filepath.Dir(sub.Source)
			subPrefix = "plugins"
			subEntryVFS = "plugins/" + filepath.Base(sub.Source)
		}
		subDump, pErr := parser.ParsePath(ctx, sub.Source, subRoot)
		if pErr != nil {
			return nil, nil, fmt.Errorf("module packer: parse plugin %s: %w", sub.Slug, pErr)
		}
		units = append(units, parsedUnit{
			slug:      sub.Slug,
			source:    sub.Source,
			vfsPrefix: subPrefix,
			entryVFS:  subEntryVFS,
			files:     subDump.Files,
		})
		allDumpFiles = append(allDumpFiles, subDump.Files...)
	}

	byRefFns, byRefMethods := codegen.CollectByRefTargets(allDumpFiles)
	var modIdx *analyze.ModuleIndex
	if codegen.TranspileOptEnabled() {
		modIdx = analyze.BuildModuleIndex(allDumpFiles)
	}
	var allReports []report.FileReport
	lazyMods := make(map[string]string, len(allDumpFiles))
	vfsPaths := make([]string, 0, len(allDumpFiles))
	pluginEntries := make([]gpruntime.BundlePluginEntry, 0, len(units))
	for _, u := range units {
		pluginEntries = append(pluginEntries, gpruntime.BundlePluginEntry{Slug: u.slug, Entry: u.entryVFS})
		for _, f := range u.files {
			vfsPath := filepath.ToSlash(filepath.Join(u.vfsPrefix, f.Path))
			body, frep := codegen.EmitModuleBodyJSWithIndex(f, vfsPath, byRefFns, byRefMethods, modIdx)
			lazyMods[vfsPath] = body
			vfsPaths = append(vfsPaths, vfsPath)
			allReports = append(allReports, frep)
		}
		if subSt, statErr := os.Stat(u.source); statErr == nil && subSt.IsDir() {
			vfsPaths = append(vfsPaths, collectStaticAssetVFSPaths(u.source, u.vfsPrefix)...)
		}
	}

	lazyBytes, lazySHA, err := gpruntime.WriteLazyModuleArchive(lazyPath, lazyMods)
	if err != nil {
		return nil, nil, fmt.Errorf("module packer: write module archive %s: %w", pl.Slug, err)
	}
	rawVFS, _ := json.Marshal(vfsPaths)
	if err := os.WriteFile(vfsPathFile, rawVFS, 0o644); err != nil {
		return nil, nil, err
	}

	bundleRep := report.Build(allReports)
	rawRep, _ := json.MarshalIndent(bundleRep, "", "  ")
	_ = os.WriteFile(repPath, rawRep, 0o644)

	metaName, metaVer := readWPHeader(pl.Source, pl.EntryRel)
	if metaName == "" {
		metaName = pl.Slug
	}

	// Preserve existing custom OCap policy if manifest.json already existed!
	ocap := DefaultOCapForModule("plugin", len(allDumpFiles))
	if existing, err := os.ReadFile(manPath); err == nil {
		var prev ModuleManifest
		if json.Unmarshal(existing, &prev) == nil && prev.OCap.FuelLimit > 0 {
			minFuel := ocap.FuelLimit
			defMaxReps := ocap.MaxReplicas
			ocap = prev.OCap
			if ocap.FuelLimit < minFuel {
				ocap.FuelLimit = minFuel
			}
			if ocap.MaxReplicas == 0 && defMaxReps > 1 {
				ocap.MaxReplicas = defMaxReps
			}
		}
	}

	manifest := &ModuleManifest{
		Slug:          pl.Slug,
		Kind:          "plugin",
		Name:          metaName,
		Version:       metaVer,
		EntryFile:     entryWPFile,
		CASFile:       "../../" + SharedRuntimeCASName,
		SharedRuntime: true,
		BundleDescriptor: &gpruntime.ModuleBundleDescriptor{
			ModuleSlug:    pl.Slug,
			ModuleKind:    "plugin",
			ThemeSlug:     "",
			PluginEntries: pluginEntries,
		},
		VFSPathsFile:   "vfs_paths.json",
		CASBytes:       casBytes,
		CASSHA256:      casSHA,
		LazyModsFile:   "lazy_mods.bin",
		LazyModsBytes:  lazyBytes,
		LazyModsSHA256: lazySHA,
		TSFiles:        len(allDumpFiles),
		PHPFiles:       bundleRep.TotalFiles,
		ParseErrors:    bundleRep.FilesWithParseErr,
		BuiltAt:        time.Now().UTC(),
		OCap:           ocap,
	}
	rawMan, _ := json.MarshalIndent(manifest, "", "  ")
	_ = os.WriteFile(manPath, rawMan, 0o644)
	return manifest, &bundleRep, nil
}

// BuildThemeModule transpiles ONE WordPress theme (plus optional parent theme templates) into
// a lean SHA-256-verified `lazy_mods.bin` sharing ONE precompiled `gopress-runtime.cas`.
func BuildThemeModule(ctx context.Context, repoRoot, bundleDir string, theme ThemeSpec, parent ThemeSpec, sliceBin string) (*ModuleManifest, *report.BundleReport, error) {
	modRoot := filepath.Join(bundleDir, "themes", theme.Slug)
	tsDir := filepath.Join(modRoot, "ts")
	oldCASPath := filepath.Join(modRoot, "theme.cas")
	lazyPath := filepath.Join(modRoot, "lazy_mods.bin")
	vfsPathFile := filepath.Join(modRoot, "vfs_paths.json")
	repPath := filepath.Join(modRoot, "report.json")
	manPath := filepath.Join(modRoot, "manifest.json")

	if err := os.MkdirAll(modRoot, 0o755); err != nil {
		return nil, nil, err
	}
	_ = os.RemoveAll(tsDir)
	_ = os.Remove(oldCASPath)

	_, casSHA, casBytes, err := EnsureSharedRuntimeCAS(ctx, repoRoot, bundleDir, sliceBin)
	if err != nil {
		return nil, nil, err
	}

	parser := astbridge.NewNikicParser(repoRoot)
	var allReports []report.FileReport
	modIdx := 0
	lazyMods := make(map[string]string)
	var vfsPaths []string

	emitTheme := func(th ThemeSpec) (string, error) {
		dump, err := parser.ParsePath(ctx, th.Source, th.Source)
		if err != nil {
			return "", err
		}
		byRefFns, byRefMethods := codegen.CollectByRefTargets(dump.Files)
		var themeModIdx *analyze.ModuleIndex
		if codegen.TranspileOptEnabled() {
			themeModIdx = analyze.BuildModuleIndex(dump.Files)
		}
		for _, f := range dump.Files {
			modIdx++
			vfsPath := filepath.ToSlash(filepath.Join("themes", th.Slug, f.Path))
			body, frep := codegen.EmitModuleBodyJSWithIndex(f, vfsPath, byRefFns, byRefMethods, themeModIdx)
			lazyMods[vfsPath] = body
			vfsPaths = append(vfsPaths, vfsPath)
			allReports = append(allReports, frep)
		}
		vfsPaths = append(vfsPaths, collectStaticAssetVFSPaths(th.Source, filepath.ToSlash(filepath.Join("themes", th.Slug)))...)
		if _, err := os.Stat(filepath.Join(th.Source, "functions.php")); err == nil {
			return fmt.Sprintf("themes/%s/functions.php", th.Slug), nil
		}
		return "", nil
	}

	themeFns, err := emitTheme(theme)
	if err != nil {
		return nil, nil, fmt.Errorf("module packer: theme %s: %w", theme.Slug, err)
	}
	parentFns := ""
	if parent.Source != "" && parent.Slug != "" && parent.Slug != theme.Slug {
		parentFns, err = emitTheme(parent)
		if err != nil {
			return nil, nil, fmt.Errorf("module packer: parent theme %s: %w", parent.Slug, err)
		}
	}

	lazyBytes, lazySHA, err := gpruntime.WriteLazyModuleArchive(lazyPath, lazyMods)
	if err != nil {
		return nil, nil, fmt.Errorf("module packer: write theme archive %s: %w", theme.Slug, err)
	}
	rawVFS, _ := json.Marshal(vfsPaths)
	if err := os.WriteFile(vfsPathFile, rawVFS, 0o644); err != nil {
		return nil, nil, err
	}

	bundleRep := report.Build(allReports)
	rawRep, _ := json.MarshalIndent(bundleRep, "", "  ")
	_ = os.WriteFile(repPath, rawRep, 0o644)

	metaName, metaVer := readWPHeader(filepath.Join(theme.Source, "style.css"), "")
	if metaName == "" {
		metaName = theme.Slug
	}
	manifest := &ModuleManifest{
		Slug:          theme.Slug,
		Kind:          "theme",
		Name:          metaName,
		Version:       metaVer,
		ParentTheme:   parent.Slug,
		CASFile:       "../../" + SharedRuntimeCASName,
		SharedRuntime: true,
		BundleDescriptor: &gpruntime.ModuleBundleDescriptor{
			ModuleSlug:           theme.Slug,
			ModuleKind:           "theme",
			ThemeSlug:            theme.Slug,
			ParentThemeSlug:      parent.Slug,
			ThemeFunctions:       themeFns,
			ParentThemeFunctions: parentFns,
			PluginEntries:        []gpruntime.BundlePluginEntry{},
		},
		VFSPathsFile:   "vfs_paths.json",
		CASBytes:       casBytes,
		CASSHA256:      casSHA,
		LazyModsFile:   "lazy_mods.bin",
		LazyModsBytes:  lazyBytes,
		LazyModsSHA256: lazySHA,
		TSFiles:        modIdx,
		PHPFiles:       bundleRep.TotalFiles,
		ParseErrors:    bundleRep.FilesWithParseErr,
		BuiltAt:        time.Now().UTC(),
		OCap:           DefaultOCapForModule("theme", modIdx),
	}
	rawMan, _ := json.MarshalIndent(manifest, "", "  ")
	_ = os.WriteFile(manPath, rawMan, 0o644)
	return manifest, &bundleRep, nil
}

func fileStatsSHA(p string) (int64, string) {
	data, err := os.ReadFile(p)
	if err != nil {
		return 0, ""
	}
	sum := sha256.Sum256(data)
	return int64(len(data)), hex.EncodeToString(sum[:])
}

func readWPHeader(srcPath, entryRel string) (name, version string) {
	target := srcPath
	if st, err := os.Stat(srcPath); err == nil && st.IsDir() && entryRel != "" {
		target = filepath.Join(srcPath, entryRel)
	}
	raw, err := os.ReadFile(target)
	if err != nil {
		return "", ""
	}
	head := string(raw)
	if len(head) > 8192 {
		head = head[:8192]
	}
	for _, line := range strings.Split(head, "\n") {
		trim := strings.TrimSpace(strings.TrimLeft(line, " \t/*#"))
		lower := strings.ToLower(trim)
		if strings.HasPrefix(lower, "plugin name:") && name == "" {
			name = strings.TrimSpace(trim[len("plugin name:"):])
		} else if strings.HasPrefix(lower, "theme name:") && name == "" {
			name = strings.TrimSpace(trim[len("theme name:"):])
		} else if strings.HasPrefix(lower, "version:") && version == "" {
			version = strings.TrimSpace(trim[len("version:"):])
		}
	}
	return name, version
}

// collectStaticAssetVFSPaths walks a plugin or theme directory and records relative VFS paths
// for static assets (.js, .css, .json, .html, .svg, images, fonts, translations) so PHP
// `file_exists()`, `is_readable()`, `realpath()`, and `scandir()` inside SliceVM match disk reality.
func collectStaticAssetVFSPaths(srcDir, vfsPrefix string) []string {
	var paths []string
	allowedExt := map[string]bool{
		".js": true, ".mjs": true, ".css": true, ".json": true,
		".html": true, ".htm": true, ".txt": true, ".xml": true,
		".svg": true, ".png": true, ".jpg": true, ".jpeg": true, ".webp": true, ".gif": true, ".ico": true,
		".woff": true, ".woff2": true, ".ttf": true, ".eot": true,
		".mo": true, ".po": true, ".pot": true, ".map": true,
	}
	_ = filepath.Walk(srcDir, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		base := info.Name()
		if info.IsDir() {
			if base == ".git" || base == "node_modules" || base == "vendor" && strings.Contains(filepath.ToSlash(p), "/tests/") {
				return filepath.SkipDir
			}
			return nil
		}
		ext := strings.ToLower(filepath.Ext(base))
		if !allowedExt[ext] {
			return nil
		}
		rel, err := filepath.Rel(srcDir, p)
		if err != nil {
			return nil
		}
		paths = append(paths, filepath.ToSlash(filepath.Join(vfsPrefix, rel)))
		return nil
	})
	return paths
}
