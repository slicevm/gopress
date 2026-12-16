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

// chunkedModWriter merges transpiled PHP files into ~2 MB TypeScript chunk files so SliceVM
// avoids writing a ~110 KB BOACAS_PRECOMP snapshot header per tiny PHP file (~8x-10x smaller .cas!).
type chunkedModWriter struct {
	modsDir       string
	maxChunkBytes int
	chunkIdx      int
	curBuf        strings.Builder
	imports       []string
	registrations []string
}

func newChunkedModWriter(tsDir string) *chunkedModWriter {
	return &chunkedModWriter{
		modsDir:       filepath.Join(tsDir, "mods"),
		maxChunkBytes: 2 << 20, // 2 MB TS per chunk
	}
}

func (cw *chunkedModWriter) add(stmt string) error {
	if cw.curBuf.Len() > 0 && cw.curBuf.Len()+len(stmt) > cw.maxChunkBytes {
		if err := cw.flush(); err != nil {
			return err
		}
	}
	cw.curBuf.WriteString(stmt)
	return nil
}

func (cw *chunkedModWriter) flush() error {
	if cw.curBuf.Len() == 0 {
		return nil
	}
	cw.chunkIdx++
	fileName := fmt.Sprintf("chunk_%03d.ts", cw.chunkIdx)
	var out strings.Builder
	out.WriteString(codegen.RuntimeImportLine("../runtime/php-rt/context.ts"))
	out.WriteString("\nexport function register($ctx: PhpContext): void {\n")
	out.WriteString(cw.curBuf.String())
	out.WriteString("}\n")
	if err := os.WriteFile(filepath.Join(cw.modsDir, fileName), []byte(out.String()), 0o644); err != nil {
		return err
	}
	alias := fmt.Sprintf("chunk_%03d", cw.chunkIdx)
	cw.imports = append(cw.imports, fmt.Sprintf(`import { register as %s } from "./mods/%s";`, alias, fileName))
	cw.registrations = append(cw.registrations, fmt.Sprintf("    %s(ctx);", alias))
	cw.curBuf.Reset()
	return nil
}

// lazyModuleThreshold determines when a module switches from eager in-.cas chunk bundling to
// on-demand SHA-256-verified lazy loading (eliminating 80%+ unused admin/CLI/legacy PHP files from Boa RAM).
const lazyModuleThreshold = 25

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
// into chunked TypeScript modules (`<bundleDir>/plugins/<slug>/ts/`) AND standalone Zero-Stat BLAKE3 archive
// (`plugin.cas`), plus optional SHA-256-verified `lazy_mods.bin`, `manifest.json`, and `report.json`.
func BuildPluginModule(ctx context.Context, repoRoot, bundleDir string, pl PluginSpec, sliceBin string) (*ModuleManifest, *report.BundleReport, error) {
	modRoot := filepath.Join(bundleDir, "plugins", pl.Slug)
	tsDir := filepath.Join(modRoot, "ts")
	casPath := filepath.Join(modRoot, "plugin.cas")
	lazyPath := filepath.Join(modRoot, "lazy_mods.bin")
	repPath := filepath.Join(modRoot, "report.json")
	manPath := filepath.Join(modRoot, "manifest.json")

	st, err := os.Stat(pl.Source)
	if err != nil {
		return nil, nil, fmt.Errorf("module packer: stat plugin %s: %w", pl.Slug, err)
	}

	if err := os.RemoveAll(tsDir); err != nil {
		return nil, nil, err
	}
	if err := os.MkdirAll(filepath.Join(tsDir, "mods"), 0o755); err != nil {
		return nil, nil, err
	}
	if err := copyRuntimeModules(repoRoot, tsDir); err != nil {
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
	var allReports []report.FileReport
	cw := newChunkedModWriter(tsDir)
	useLazy := len(allDumpFiles) > lazyModuleThreshold
	var lazyMods map[string]string
	var vfsPaths []string
	if useLazy {
		lazyMods = make(map[string]string, len(allDumpFiles))
		vfsPaths = make([]string, 0, len(allDumpFiles))
	}
	for _, u := range units {
		for _, f := range u.files {
			vfsPath := filepath.ToSlash(filepath.Join(u.vfsPrefix, f.Path))
			if useLazy && vfsPath != u.entryVFS {
				body, frep := codegen.EmitModuleBodyJS(f, vfsPath, byRefFns, byRefMethods)
				lazyMods[vfsPath] = body
				vfsPaths = append(vfsPaths, vfsPath)
				allReports = append(allReports, frep)
				continue
			}
			stmt, frep := codegen.EmitModuleStmtWithByRef(f, vfsPath, byRefFns, byRefMethods)
			if err := cw.add(stmt); err != nil {
				return nil, nil, err
			}
			allReports = append(allReports, frep)
		}
		if subSt, statErr := os.Stat(u.source); statErr == nil && subSt.IsDir() {
			vfsPaths = append(vfsPaths, collectStaticAssetVFSPaths(u.source, u.vfsPrefix)...)
		}
	}
	if err := cw.flush(); err != nil {
		return nil, nil, err
	}
	imports := cw.imports
	registrations := cw.registrations

	var lazyFile, lazySHA string
	var lazyBytes int64
	if useLazy && len(lazyMods) > 0 {
		lazyBytes, lazySHA, err = gpruntime.WriteLazyModuleArchive(lazyPath, lazyMods)
		if err != nil {
			return nil, nil, fmt.Errorf("module packer: write lazy archive %s: %w", pl.Slug, err)
		}
		lazyFile = "lazy_mods.bin"
	} else {
		_ = os.Remove(lazyPath)
	}

	// Write standalone plugin SliceVM worker entrypoint (ts/index.ts)
	var entry strings.Builder
	fmt.Fprintf(&entry, "/* Auto-generated GoPress Standalone Plugin Sandbox: %s */\n", pl.Slug)
	entry.WriteString(`import { createGoPressWorker } from "./runtime/worker/index.ts";` + "\n")
	entry.WriteString(`import { PhpContext } from "./runtime/php-rt/context.ts";` + "\n")
	for _, imp := range imports {
		entry.WriteString(imp + "\n")
	}
	entry.WriteString("\nexport default createGoPressWorker({\n")
	fmt.Fprintf(&entry, "  moduleSlug: %q,\n", pl.Slug)
	entry.WriteString(`  moduleKind: "plugin",` + "\n")
	entry.WriteString(`  themeSlug: "",` + "\n")
	entry.WriteString("  pluginEntries: [\n")
	for _, u := range units {
		fmt.Fprintf(&entry, "    { slug: %q, entry: %q },\n", u.slug, u.entryVFS)
	}
	entry.WriteString("  ],\n")
	if len(vfsPaths) > 0 {
		rawPaths, _ := json.Marshal(vfsPaths)
		fmt.Fprintf(&entry, "  vfsPaths: %s,\n", string(rawPaths))
	}
	entry.WriteString("  registerAll(ctx: PhpContext) {\n")
	for _, r := range registrations {
		entry.WriteString(r + "\n")
	}
	entry.WriteString("  },\n});\n")

	if err := os.WriteFile(filepath.Join(tsDir, "index.ts"), []byte(entry.String()), 0o644); err != nil {
		return nil, nil, err
	}

	bundleRep := report.Build(allReports)
	rawRep, _ := json.MarshalIndent(bundleRep, "", "  ")
	_ = os.WriteFile(repPath, rawRep, 0o644)

	if _, err := gpruntime.PackCAS(ctx, tsDir, casPath, sliceBin); err != nil {
		return nil, &bundleRep, err
	}

	casBytes, casSHA := fileStatsSHA(casPath)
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
		Slug:           pl.Slug,
		Kind:           "plugin",
		Name:           metaName,
		Version:        metaVer,
		EntryFile:      entryWPFile,
		CASFile:        "plugin.cas",
		TSDir:          "ts",
		CASBytes:       casBytes,
		CASSHA256:      casSHA,
		LazyModsFile:   lazyFile,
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
// `<bundleDir>/themes/<slug>/ts/` AND standalone `theme.cas`, plus `manifest.json` and `report.json`.
func BuildThemeModule(ctx context.Context, repoRoot, bundleDir string, theme ThemeSpec, parent ThemeSpec, sliceBin string) (*ModuleManifest, *report.BundleReport, error) {
	modRoot := filepath.Join(bundleDir, "themes", theme.Slug)
	tsDir := filepath.Join(modRoot, "ts")
	casPath := filepath.Join(modRoot, "theme.cas")
	lazyPath := filepath.Join(modRoot, "lazy_mods.bin")
	repPath := filepath.Join(modRoot, "report.json")
	manPath := filepath.Join(modRoot, "manifest.json")

	if err := os.RemoveAll(tsDir); err != nil {
		return nil, nil, err
	}
	if err := os.MkdirAll(filepath.Join(tsDir, "mods"), 0o755); err != nil {
		return nil, nil, err
	}
	if err := copyRuntimeModules(repoRoot, tsDir); err != nil {
		return nil, nil, err
	}

	parser := astbridge.NewNikicParser(repoRoot)
	var allReports []report.FileReport
	cw := newChunkedModWriter(tsDir)
	modIdx := 0
	lazyMods := make(map[string]string)
	var vfsPaths []string

	emitTheme := func(th ThemeSpec) (string, error) {
		dump, err := parser.ParsePath(ctx, th.Source, th.Source)
		if err != nil {
			return "", err
		}
		useLazy := len(dump.Files) > lazyModuleThreshold
		byRefFns, byRefMethods := codegen.CollectByRefTargets(dump.Files)
		for _, f := range dump.Files {
			modIdx++
			vfsPath := filepath.ToSlash(filepath.Join("themes", th.Slug, f.Path))
			isEager := !useLazy || strings.EqualFold(filepath.ToSlash(f.Path), "functions.php")
			if !isEager {
				body, frep := codegen.EmitModuleBodyJS(f, vfsPath, byRefFns, byRefMethods)
				lazyMods[vfsPath] = body
				vfsPaths = append(vfsPaths, vfsPath)
				allReports = append(allReports, frep)
				continue
			}
			stmt, frep := codegen.EmitModuleStmtWithByRef(f, vfsPath, byRefFns, byRefMethods)
			if err := cw.add(stmt); err != nil {
				return "", err
			}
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
	if err := cw.flush(); err != nil {
		return nil, nil, err
	}
	imports := cw.imports
	registrations := cw.registrations

	var lazyFile, lazySHA string
	var lazyBytes int64
	if len(lazyMods) > 0 {
		lazyBytes, lazySHA, err = gpruntime.WriteLazyModuleArchive(lazyPath, lazyMods)
		if err != nil {
			return nil, nil, fmt.Errorf("module packer: write theme lazy archive %s: %w", theme.Slug, err)
		}
		lazyFile = "lazy_mods.bin"
	} else {
		_ = os.Remove(lazyPath)
	}

	var entry strings.Builder
	fmt.Fprintf(&entry, "/* Auto-generated GoPress Standalone Theme Sandbox: %s */\n", theme.Slug)
	entry.WriteString(`import { createGoPressWorker } from "./runtime/worker/index.ts";` + "\n")
	entry.WriteString(`import { PhpContext } from "./runtime/php-rt/context.ts";` + "\n")
	for _, imp := range imports {
		entry.WriteString(imp + "\n")
	}
	entry.WriteString("\nexport default createGoPressWorker({\n")
	fmt.Fprintf(&entry, "  moduleSlug: %q,\n", theme.Slug)
	entry.WriteString(`  moduleKind: "theme",` + "\n")
	fmt.Fprintf(&entry, "  themeSlug: %q,\n", theme.Slug)
	if parent.Slug != "" {
		fmt.Fprintf(&entry, "  parentThemeSlug: %q,\n", parent.Slug)
	}
	if themeFns != "" {
		fmt.Fprintf(&entry, "  themeFunctions: %q,\n", themeFns)
	}
	if parentFns != "" {
		fmt.Fprintf(&entry, "  parentThemeFunctions: %q,\n", parentFns)
	}
	entry.WriteString("  pluginEntries: [],\n")
	if len(vfsPaths) > 0 {
		rawPaths, _ := json.Marshal(vfsPaths)
		fmt.Fprintf(&entry, "  vfsPaths: %s,\n", string(rawPaths))
	}
	entry.WriteString("  registerAll(ctx: PhpContext) {\n")
	for _, r := range registrations {
		entry.WriteString(r + "\n")
	}
	entry.WriteString("  },\n});\n")

	if err := os.WriteFile(filepath.Join(tsDir, "index.ts"), []byte(entry.String()), 0o644); err != nil {
		return nil, nil, err
	}

	bundleRep := report.Build(allReports)
	rawRep, _ := json.MarshalIndent(bundleRep, "", "  ")
	_ = os.WriteFile(repPath, rawRep, 0o644)

	if _, err := gpruntime.PackCAS(ctx, tsDir, casPath, sliceBin); err != nil {
		return nil, &bundleRep, err
	}

	casBytes, casSHA := fileStatsSHA(casPath)
	metaName, metaVer := readWPHeader(filepath.Join(theme.Source, "style.css"), "")
	if metaName == "" {
		metaName = theme.Slug
	}
	manifest := &ModuleManifest{
		Slug:           theme.Slug,
		Kind:           "theme",
		Name:           metaName,
		Version:        metaVer,
		ParentTheme:    parent.Slug,
		CASFile:        "theme.cas",
		TSDir:          "ts",
		CASBytes:       casBytes,
		CASSHA256:      casSHA,
		LazyModsFile:   lazyFile,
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
