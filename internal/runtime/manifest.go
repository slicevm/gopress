package runtime

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// ModuleOCap defines per-module zero-trust SliceVM capability limits.
type ModuleOCap struct {
	AllowNet     []string `json:"allow_net"`
	FuelLimit    uint64   `json:"fuel_limit"`
	MemoryMB     uint64   `json:"memory_mb"`
	AllowDBWrite bool     `json:"allow_db_write"`
	AllowMail    bool     `json:"allow_mail"`
	Replicas     int      `json:"replicas,omitempty"`
	MaxReplicas  int      `json:"max_replicas,omitempty"`
}

// BundlePluginEntry identifies one PHP plugin entrypoint inside a shared-runtime sandbox.
type BundlePluginEntry struct {
	Slug  string `json:"slug"`
	Entry string `json:"entry"`
}

// ModuleBundleDescriptor carries the lightweight per-module metadata sent to the shared
// precompiled `gopress-runtime.cas` worker on boot (eliminating 5.4 MB SDK duplication per plugin).
type ModuleBundleDescriptor struct {
	ModuleSlug           string              `json:"module_slug"`
	ModuleKind           string              `json:"module_kind"`
	ThemeSlug            string              `json:"theme_slug"`
	ParentThemeSlug      string              `json:"parent_theme_slug,omitempty"`
	ThemeFunctions       string              `json:"theme_functions,omitempty"`
	ParentThemeFunctions string              `json:"parent_theme_functions,omitempty"`
	PluginEntries        []BundlePluginEntry `json:"plugin_entries"`
	VFSPaths             []string            `json:"vfs_paths,omitempty"`
}

// ModuleManifest mirrors the manifest.json stored alongside each module's archive.
type ModuleManifest struct {
	Slug             string                  `json:"slug"`
	Kind             string                  `json:"kind"` // "plugin" or "theme"
	Name             string                  `json:"name"`
	Version          string                  `json:"version,omitempty"`
	EntryFile        string                  `json:"entry_file,omitempty"`
	ParentTheme      string                  `json:"parent_theme,omitempty"`
	CASFile          string                  `json:"cas_file"`
	SharedRuntime    bool                    `json:"shared_runtime,omitempty"`
	BundleDescriptor *ModuleBundleDescriptor `json:"bundle_descriptor,omitempty"`
	VFSPathsFile     string                  `json:"vfs_paths_file,omitempty"`
	TSDir            string                  `json:"ts_dir,omitempty"`
	CASBytes         int64                   `json:"cas_bytes"`
	CASSHA256        string                  `json:"cas_sha256"`
	LazyModsFile     string                  `json:"lazy_mods_file,omitempty"`
	LazyModsBytes    int64                   `json:"lazy_mods_bytes,omitempty"`
	LazyModsSHA256   string                  `json:"lazy_mods_sha256,omitempty"`
	TSFiles          int                     `json:"ts_files"`
	PHPFiles         int                     `json:"php_files"`
	ParseErrors      int                     `json:"parse_errors"`
	BuiltAt          time.Time               `json:"built_at"`
	OCap             ModuleOCap              `json:"ocap"`

	// Runtime-resolved absolute paths (not serialized)
	Dir          string `json:"-"`
	CASPath      string `json:"-"`
	TSPath       string `json:"-"`
	LazyModsPath string `json:"-"`
	VFSPathsPath string `json:"-"`
}

// SandboxTelemetry captures live warm-pool metrics for one standalone module sandbox.
type SandboxTelemetry struct {
	Slug               string     `json:"slug"`
	Kind               string     `json:"kind"`
	Name               string     `json:"name"`
	Version            string     `json:"version,omitempty"`
	EntryFile          string     `json:"entry_file,omitempty"`
	Status             string     `json:"status"` // "warm", "stopped", "error"
	Active             bool       `json:"active"`
	WarmReady          bool       `json:"warm_ready"`
	BootMs             int64      `json:"boot_ms"`
	LastIsolateUs      int64      `json:"last_isolate_us"`
	AvgIsolateUs       int64      `json:"avg_isolate_us"`
	LastFuelUsed       int64      `json:"last_fuel_used"`
	TotalCalls         int64      `json:"total_calls"`
	CASBytes           int64      `json:"cas_bytes"`
	CASSHA256          string     `json:"cas_sha256"`
	TSFiles            int        `json:"ts_files"`
	Shortcodes         []string   `json:"shortcodes"`
	RestNamespaces     []string   `json:"rest_namespaces"`
	ExportedFunctions  int        `json:"exported_functions"`
	Replicas           int        `json:"replicas,omitempty"`
	MaxReplicas        int        `json:"max_replicas,omitempty"`
	OCap               ModuleOCap `json:"ocap"`
	Error              string     `json:"error,omitempty"`
}

// LoadModuleManifest reads <moduleDir>/manifest.json and resolves absolute paths.
func LoadModuleManifest(moduleDir string) (*ModuleManifest, error) {
	raw, err := os.ReadFile(filepath.Join(moduleDir, "manifest.json"))
	if err != nil {
		return nil, err
	}
	var m ModuleManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	absDir, _ := filepath.Abs(moduleDir)
	m.Dir = absDir
	m.CASPath = filepath.Clean(filepath.Join(absDir, m.CASFile))
	if m.TSDir != "" {
		m.TSPath = filepath.Join(absDir, m.TSDir)
	}
	if m.LazyModsFile != "" {
		m.LazyModsPath = filepath.Join(absDir, m.LazyModsFile)
	}
	if m.VFSPathsFile != "" {
		m.VFSPathsPath = filepath.Join(absDir, m.VFSPathsFile)
	}
	if m.OCap.FuelLimit == 0 {
		m.OCap.FuelLimit = 200_000_000
	}
	if m.OCap.MemoryMB == 0 {
		m.OCap.MemoryMB = 512
	}
	return &m, nil
}

// DiscoverModules scans <bundleDir>/plugins/* and <bundleDir>/themes/* for built module manifests.
func DiscoverModules(bundleDir string) (plugins []*ModuleManifest, themes []*ModuleManifest) {
	scan := func(sub string) []*ModuleManifest {
		root := filepath.Join(bundleDir, sub)
		entries, err := os.ReadDir(root)
		if err != nil {
			return nil
		}
		var out []*ModuleManifest
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			m, err := LoadModuleManifest(filepath.Join(root, e.Name()))
			if err != nil {
				continue
			}
			if _, err := os.Stat(m.CASPath); err != nil {
				continue
			}
			out = append(out, m)
		}
		sort.Slice(out, func(i, j int) bool { return out[i].Slug < out[j].Slug })
		return out
	}
	return scan("plugins"), scan("themes")
}

// HasModularBundles reports whether <bundleDir>/plugins or <bundleDir>/themes has packed module manifests.
func HasModularBundles(bundleDir string) bool {
	p, t := DiscoverModules(bundleDir)
	return len(p) > 0 || len(t) > 0
}

// ListModuleTSFiles lists readable relative transpiled source paths inside a module's ts/mods/ directory
// or (for shared-runtime bundles) inside its SHA-256-verified lazy_mods.bin archive.
func ListModuleTSFiles(moduleDir string) ([]string, error) {
	tsRoot := filepath.Join(moduleDir, "ts", "mods")
	if st, err := os.Stat(tsRoot); err == nil && st.IsDir() {
		var files []string
		err := filepath.WalkDir(tsRoot, func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			if strings.HasSuffix(strings.ToLower(d.Name()), ".ts") {
				rel, _ := filepath.Rel(tsRoot, p)
				files = append(files, filepath.ToSlash(rel))
			}
			return nil
		})
		sort.Strings(files)
		return files, err
	}
	lazyPath := filepath.Join(moduleDir, "lazy_mods.bin")
	ls, err := OpenLazyModuleStore(lazyPath, "")
	if err != nil {
		return nil, err
	}
	defer ls.Close()
	return ls.Keys(), nil
}

// ReadModuleSource reads one transpiled source file from either ts/mods/ or lazy_mods.bin.
func ReadModuleSource(moduleDir, relPath string) (string, bool) {
	tsRoot := filepath.Join(moduleDir, "ts", "mods")
	if st, err := os.Stat(tsRoot); err == nil && st.IsDir() {
		clean := filepath.Clean(filepath.FromSlash(relPath))
		if !strings.HasPrefix(clean, "..") {
			if raw, err := os.ReadFile(filepath.Join(tsRoot, clean)); err == nil {
				return string(raw), true
			}
		}
	}
	lazyPath := filepath.Join(moduleDir, "lazy_mods.bin")
	ls, err := OpenLazyModuleStore(lazyPath, "")
	if err != nil {
		return "", false
	}
	defer ls.Close()
	return ls.Get(relPath)
}
