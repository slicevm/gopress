package packer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	gpruntime "github.com/gopress/gopress/internal/runtime"
	"github.com/gopress/gopress/transpiler/astbridge"
	"github.com/gopress/gopress/transpiler/codegen"
	"github.com/gopress/gopress/transpiler/report"
)

// ModuleOCap defines the zero-trust SliceVM capability policy persisted in each module's manifest.json.
type ModuleOCap struct {
	AllowNet     []string `json:"allow_net"`
	FuelLimit    uint64   `json:"fuel_limit"`
	MemoryMB     uint64   `json:"memory_mb"`
	AllowDBWrite bool     `json:"allow_db_write"`
	AllowMail    bool     `json:"allow_mail"`
}

// ModuleManifest is written alongside each module's ts/ directory and standalone .cas archive.
type ModuleManifest struct {
	Slug        string     `json:"slug"`
	Kind        string     `json:"kind"` // "plugin" or "theme"
	Name        string     `json:"name"`
	Version     string     `json:"version,omitempty"`
	EntryFile   string     `json:"entry_file,omitempty"`  // e.g. "contact-form-7/wp-contact-form-7.php" or "hello.php"
	ParentTheme string     `json:"parent_theme,omitempty"`
	CASFile     string     `json:"cas_file"`              // "plugin.cas" or "theme.cas"
	TSDir       string     `json:"ts_dir"`                // "ts"
	CASBytes    int64      `json:"cas_bytes"`
	CASSHA256   string     `json:"cas_sha256"`
	TSFiles     int        `json:"ts_files"`
	PHPFiles    int        `json:"php_files"`
	ParseErrors int        `json:"parse_errors"`
	BuiltAt     time.Time  `json:"built_at"`
	OCap        ModuleOCap `json:"ocap"`
}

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
	return ModuleOCap{
		AllowNet:     []string{},
		FuelLimit:    200_000_000,
		MemoryMB:     512,
		AllowDBWrite: true,
		AllowMail:    true,
	}
}

// BuildPluginModule transpiles ONE WordPress plugin into its own clean TypeScript source tree
// (`<bundleDir>/plugins/<slug>/ts/`) AND standalone Zero-Stat BLAKE3 archive (`plugin.cas`),
// plus `manifest.json` and `report.json`.
func BuildPluginModule(ctx context.Context, repoRoot, bundleDir string, pl PluginSpec, sliceBin string) (*ModuleManifest, *report.BundleReport, error) {
	modRoot := filepath.Join(bundleDir, "plugins", pl.Slug)
	tsDir := filepath.Join(modRoot, "ts")
	casPath := filepath.Join(modRoot, "plugin.cas")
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
	var rootDir, vfsPrefix, entryVFS, entryWPFile string
	if st.IsDir() {
		rootDir = pl.Source
		vfsPrefix = "plugins/" + pl.Slug
		entryVFS = filepath.ToSlash(filepath.Join("plugins", pl.Slug, pl.EntryRel))
		entryWPFile = filepath.ToSlash(filepath.Join(pl.Slug, pl.EntryRel))
	} else {
		rootDir = filepath.Dir(pl.Source)
		vfsPrefix = "plugins"
		entryVFS = "plugins/" + filepath.Base(pl.Source)
		entryWPFile = filepath.Base(pl.Source)
	}

	dump, err := parser.ParsePath(ctx, pl.Source, rootDir)
	if err != nil {
		return nil, nil, fmt.Errorf("module packer: parse plugin %s: %w", pl.Slug, err)
	}

	var allReports []report.FileReport
	var imports, registrations []string
	for i, f := range dump.Files {
		idx := i + 1
		vfsPath := filepath.ToSlash(filepath.Join(vfsPrefix, f.Path))
		// Preserve readable source structure under ts/mods/<relative>.ts!
		cleanRel := strings.TrimSuffix(filepath.ToSlash(f.Path), ".php") + ".ts"
		cleanRel = strings.TrimLeft(cleanRel, "/")
		modRel := filepath.ToSlash(filepath.Join("mods", cleanRel))
		dstFile := filepath.Join(tsDir, filepath.FromSlash(modRel))
		if err := os.MkdirAll(filepath.Dir(dstFile), 0o755); err != nil {
			return nil, nil, err
		}

		// Compute relative import path from dstFile back to ts/runtime/php-rt/context.ts
		relCtx, _ := filepath.Rel(filepath.Dir(dstFile), filepath.Join(tsDir, "runtime", "php-rt", "context.ts"))
		relCtx = filepath.ToSlash(relCtx)
		if !strings.HasPrefix(relCtx, ".") {
			relCtx = "./" + relCtx
		}

		tsCode, frep := codegen.EmitFile(f, vfsPath, relCtx)
		if err := os.WriteFile(dstFile, []byte(tsCode), 0o644); err != nil {
			return nil, nil, err
		}
		allReports = append(allReports, frep)
		fnAlias := fmt.Sprintf("reg_%04d", idx)
		imports = append(imports, fmt.Sprintf(`import { register as %s } from "./%s";`, fnAlias, modRel))
		registrations = append(registrations, fmt.Sprintf("    %s(ctx);", fnAlias))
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
	fmt.Fprintf(&entry, "    { slug: %q, entry: %q },\n", pl.Slug, entryVFS)
	entry.WriteString("  ],\n")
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
	ocap := DefaultOCapForModule("plugin", len(dump.Files))
	if existing, err := os.ReadFile(manPath); err == nil {
		var prev ModuleManifest
		if json.Unmarshal(existing, &prev) == nil && prev.OCap.FuelLimit > 0 {
			ocap = prev.OCap
		}
	}

	manifest := &ModuleManifest{
		Slug:        pl.Slug,
		Kind:        "plugin",
		Name:        metaName,
		Version:     metaVer,
		EntryFile:   entryWPFile,
		CASFile:     "plugin.cas",
		TSDir:       "ts",
		CASBytes:    casBytes,
		CASSHA256:   casSHA,
		TSFiles:     len(dump.Files),
		PHPFiles:    bundleRep.TotalFiles,
		ParseErrors: bundleRep.FilesWithParseErr,
		BuiltAt:     time.Now().UTC(),
		OCap:        ocap,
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
	var imports, registrations []string
	modIdx := 0

	emitTheme := func(th ThemeSpec) (string, error) {
		dump, err := parser.ParsePath(ctx, th.Source, th.Source)
		if err != nil {
			return "", err
		}
		for _, f := range dump.Files {
			modIdx++
			vfsPath := filepath.ToSlash(filepath.Join("themes", th.Slug, f.Path))
			cleanRel := strings.TrimSuffix(filepath.ToSlash(f.Path), ".php") + ".ts"
			cleanRel = strings.TrimLeft(cleanRel, "/")
			modRel := filepath.ToSlash(filepath.Join("mods", th.Slug, cleanRel))
			dstFile := filepath.Join(tsDir, filepath.FromSlash(modRel))
			if err := os.MkdirAll(filepath.Dir(dstFile), 0o755); err != nil {
				return "", err
			}
			relCtx, _ := filepath.Rel(filepath.Dir(dstFile), filepath.Join(tsDir, "runtime", "php-rt", "context.ts"))
			relCtx = filepath.ToSlash(relCtx)
			if !strings.HasPrefix(relCtx, ".") {
				relCtx = "./" + relCtx
			}
			tsCode, frep := codegen.EmitFile(f, vfsPath, relCtx)
			if err := os.WriteFile(dstFile, []byte(tsCode), 0o644); err != nil {
				return "", err
			}
			allReports = append(allReports, frep)
			fnAlias := fmt.Sprintf("reg_%04d", modIdx)
			imports = append(imports, fmt.Sprintf(`import { register as %s } from "./%s";`, fnAlias, modRel))
			registrations = append(registrations, fmt.Sprintf("    %s(ctx);", fnAlias))
		}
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
		Slug:        theme.Slug,
		Kind:        "theme",
		Name:        metaName,
		Version:     metaVer,
		ParentTheme: parent.Slug,
		CASFile:     "theme.cas",
		TSDir:       "ts",
		CASBytes:    casBytes,
		CASSHA256:   casSHA,
		TSFiles:     modIdx,
		PHPFiles:    bundleRep.TotalFiles,
		ParseErrors: bundleRep.FilesWithParseErr,
		BuiltAt:     time.Now().UTC(),
		OCap:        DefaultOCapForModule("theme", modIdx),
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
