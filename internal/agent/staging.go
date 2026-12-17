package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	gpruntime "github.com/gopress/gopress/internal/runtime"
	"github.com/gopress/gopress/internal/security"
	"github.com/gopress/gopress/transpiler/packer"
)

// VerificationSummary records the latest automated compile/test verification run inside staging.
type VerificationSummary struct {
	Kind       string    `json:"kind"` // "php_transpile", "ts_pack", "slicevm_test"
	Target     string    `json:"target"`
	Passed     bool      `json:"passed"`
	Summary    string    `json:"summary"`
	VerifiedAt time.Time `json:"verified_at"`
}

// CheckpointMeta describes a named snapshot of a staging workspace.
type CheckpointMeta struct {
	Name      string    `json:"name"`
	Files     int       `json:"files"`
	Deleted   int       `json:"deleted"`
	CreatedAt time.Time `json:"created_at"`
}

// StagingMeta is persisted per session inside <contentDir>/.gopress-staging/<sessionID>/meta.json.
type StagingMeta struct {
	SessionID        string                `json:"session_id"`
	Active           bool                  `json:"active"`
	CreatedAt        time.Time             `json:"created_at"`
	UpdatedAt        time.Time             `json:"updated_at"`
	Files            map[string]bool       `json:"files"`   // normalized rel paths written in staging
	Deleted          map[string]bool       `json:"deleted"` // normalized rel paths deleted in staging
	Checkpoints      []CheckpointMeta      `json:"checkpoints,omitempty"`
	LastVerification *VerificationSummary  `json:"last_verification,omitempty"`
	Verifications    []VerificationSummary `json:"verifications,omitempty"`
}

// FileDiff represents a single file change inside a staging workspace vs live disk.
type FileDiff struct {
	Path    string `json:"path"`
	Action  string `json:"action"` // "create", "modify", "delete"
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
	Unified string `json:"unified"`
}

// StagingDiff summarizes all pending changes in a session's staging workspace.
type StagingDiff struct {
	SessionID        string                `json:"session_id"`
	ChangedFiles     int                   `json:"changed_files"`
	TotalAdded       int                   `json:"total_added"`
	TotalRemoved     int                   `json:"total_removed"`
	Files            []FileDiff            `json:"files"`
	TouchedModules   []TouchedModule       `json:"touched_modules"`
	LastVerification *VerificationSummary  `json:"last_verification,omitempty"`
	Verifications    []VerificationSummary `json:"verifications,omitempty"`
}

// TouchedModule identifies a plugin or theme modified inside staging that should be packed/reloaded on promote.
type TouchedModule struct {
	Kind string `json:"kind"` // "plugin" or "theme"
	Slug string `json:"slug"`
}

// StagingManager manages isolated copy-on-write per-session staging workspaces so coding agents can
// freely edit, checkpoint, compile, test, and fix multi-file plugins before a single atomic HITL promote.
type StagingManager struct {
	mu      sync.Mutex
	rootDir string
}

// NewStagingManager creates a staging workspace manager rooted under <contentDir>/.gopress-staging.
func NewStagingManager(contentDir string) *StagingManager {
	base := contentDir
	if base == "" {
		base = "."
	}
	return &StagingManager{
		rootDir: filepath.Join(base, ".gopress-staging"),
	}
}

func sanitizeSessionID(sid string) string {
	sid = strings.TrimSpace(sid)
	if sid == "" {
		return "default"
	}
	var b strings.Builder
	for _, r := range sid {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "default"
	}
	return b.String()
}

func (m *StagingManager) sessionDir(sessionID string) string {
	return filepath.Join(m.rootDir, sanitizeSessionID(sessionID))
}

func (m *StagingManager) filesDir(sessionID string) string {
	return filepath.Join(m.sessionDir(sessionID), "files")
}

func (m *StagingManager) metaPath(sessionID string) string {
	return filepath.Join(m.sessionDir(sessionID), "meta.json")
}

func (m *StagingManager) loadMetaLocked(sessionID string) (*StagingMeta, error) {
	p := m.metaPath(sessionID)
	raw, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			now := time.Now().UTC()
			return &StagingMeta{
				SessionID: sanitizeSessionID(sessionID),
				CreatedAt: now,
				UpdatedAt: now,
				Files:     map[string]bool{},
				Deleted:   map[string]bool{},
			}, nil
		}
		return nil, err
	}
	var meta StagingMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		return nil, err
	}
	if meta.Files == nil {
		meta.Files = map[string]bool{}
	}
	if meta.Deleted == nil {
		meta.Deleted = map[string]bool{}
	}
	return &meta, nil
}

func (m *StagingManager) saveMetaLocked(sessionID string, meta *StagingMeta) error {
	meta.UpdatedAt = time.Now().UTC()
	dir := m.sessionDir(sessionID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(m.metaPath(sessionID), raw, 0o644)
}

// HasStagedChanges returns true if the session has any staged writes or deletions.
func (m *StagingManager) HasStagedChanges(sessionID string) bool {
	if sessionID == "" {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	meta, err := m.loadMetaLocked(sessionID)
	if err != nil {
		return false
	}
	return len(meta.Files) > 0 || len(meta.Deleted) > 0
}

// WriteFile writes content into the session's isolated staging overlay without modifying live disk.
func (m *StagingManager) WriteFile(sessionID, normPath string, content []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	meta, err := m.loadMetaLocked(sessionID)
	if err != nil {
		return err
	}
	dest, err := security.SafeJoin(m.filesDir(sessionID), filepath.FromSlash(normPath))
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(dest, content, 0o644); err != nil {
		return err
	}
	meta.Active = true
	meta.Files[normPath] = true
	delete(meta.Deleted, normPath)
	return m.saveMetaLocked(sessionID, meta)
}

// DeleteFile marks normPath as deleted in the session's staging overlay (and removes any staged copy).
func (m *StagingManager) DeleteFile(sessionID, normPath string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	meta, err := m.loadMetaLocked(sessionID)
	if err != nil {
		return err
	}
	if stagedPath, err := security.SafeJoin(m.filesDir(sessionID), filepath.FromSlash(normPath)); err == nil {
		_ = os.Remove(stagedPath)
	}
	meta.Active = true
	delete(meta.Files, normPath)
	meta.Deleted[normPath] = true
	return m.saveMetaLocked(sessionID, meta)
}

// RecordVerification attaches a compile/test verification result to the session staging metadata.
func (m *StagingManager) RecordVerification(sessionID string, v VerificationSummary) {
	if sessionID == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	meta, err := m.loadMetaLocked(sessionID)
	if err != nil {
		return
	}
	v.VerifiedAt = time.Now().UTC()
	meta.LastVerification = &v
	meta.Verifications = append(meta.Verifications, v)
	if len(meta.Verifications) > 10 {
		meta.Verifications = meta.Verifications[len(meta.Verifications)-10:]
	}
	_ = m.saveMetaLocked(sessionID, meta)
}

// ReadOverlay reads a file from the staging overlay if staged, returns os.ErrNotExist if deleted in staging,
// or falls back to reading liveAbsPath. Returns (bytes, fromStaging, err).
func (m *StagingManager) ReadOverlay(sessionID, normPath, liveAbsPath string) ([]byte, bool, error) {
	if sessionID != "" {
		m.mu.Lock()
		meta, err := m.loadMetaLocked(sessionID)
		m.mu.Unlock()
		if err == nil {
			if meta.Deleted[normPath] {
				return nil, true, fmt.Errorf("%w: %s (deleted in staging)", os.ErrNotExist, normPath)
			}
			if meta.Files[normPath] {
				stagedPath, sErr := security.SafeJoin(m.filesDir(sessionID), filepath.FromSlash(normPath))
				if sErr == nil {
					raw, rErr := os.ReadFile(stagedPath)
					return raw, true, rErr
				}
			}
		}
	}
	raw, err := os.ReadFile(liveAbsPath)
	return raw, false, err
}

// ListStagedUnder returns staged files and deleted markers whose normalized paths start with prefix.
func (m *StagingManager) ListStagedUnder(sessionID, normPrefix string) (added []string, deleted map[string]bool) {
	deleted = map[string]bool{}
	if sessionID == "" {
		return nil, deleted
	}
	m.mu.Lock()
	meta, err := m.loadMetaLocked(sessionID)
	m.mu.Unlock()
	if err != nil {
		return nil, deleted
	}
	pfx := strings.TrimSuffix(normPrefix, "/") + "/"
	for p := range meta.Files {
		if normPrefix == "" || normPrefix == "." || p == normPrefix || strings.HasPrefix(p, pfx) {
			added = append(added, p)
		}
	}
	for p := range meta.Deleted {
		if normPrefix == "" || normPrefix == "." || p == normPrefix || strings.HasPrefix(p, pfx) {
			deleted[p] = true
		}
	}
	sort.Strings(added)
	return added, deleted
}

// Checkpoint snapshots the current staging files and deletion map under a named checkpoint.
func (m *StagingManager) Checkpoint(sessionID, name string) (CheckpointMeta, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	meta, err := m.loadMetaLocked(sessionID)
	if err != nil {
		return CheckpointMeta{}, err
	}
	cleanName := sanitizeSessionID(name)
	if cleanName == "default" && strings.TrimSpace(name) == "" {
		cleanName = fmt.Sprintf("cp_%d", len(meta.Checkpoints)+1)
	}
	cpDir := filepath.Join(m.sessionDir(sessionID), "checkpoints", cleanName)
	_ = os.RemoveAll(cpDir)
	if err := os.MkdirAll(filepath.Join(cpDir, "files"), 0o755); err != nil {
		return CheckpointMeta{}, err
	}
	if _, err := os.Stat(m.filesDir(sessionID)); err == nil {
		if err := copyDirRecursive(m.filesDir(sessionID), filepath.Join(cpDir, "files")); err != nil {
			return CheckpointMeta{}, err
		}
	}
	stateRaw, _ := json.MarshalIndent(map[string]any{
		"files":   meta.Files,
		"deleted": meta.Deleted,
	}, "", "  ")
	if err := os.WriteFile(filepath.Join(cpDir, "state.json"), stateRaw, 0o644); err != nil {
		return CheckpointMeta{}, err
	}
	cp := CheckpointMeta{
		Name:      cleanName,
		Files:     len(meta.Files),
		Deleted:   len(meta.Deleted),
		CreatedAt: time.Now().UTC(),
	}
	// Replace existing checkpoint with same name or append
	replaced := false
	for i := range meta.Checkpoints {
		if meta.Checkpoints[i].Name == cleanName {
			meta.Checkpoints[i] = cp
			replaced = true
			break
		}
	}
	if !replaced {
		meta.Checkpoints = append(meta.Checkpoints, cp)
	}
	if err := m.saveMetaLocked(sessionID, meta); err != nil {
		return CheckpointMeta{}, err
	}
	return cp, nil
}

// Rollback restores staging to a named checkpoint, or resets staging completely back to live if name is "" or "live".
func (m *StagingManager) Rollback(sessionID, checkpointName string) (map[string]any, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	meta, err := m.loadMetaLocked(sessionID)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(checkpointName)
	if name == "" || strings.EqualFold(name, "live") {
		_ = os.RemoveAll(m.filesDir(sessionID))
		meta.Files = map[string]bool{}
		meta.Deleted = map[string]bool{}
		meta.Active = false
		meta.LastVerification = nil
		if err := m.saveMetaLocked(sessionID, meta); err != nil {
			return nil, err
		}
		return map[string]any{
			"restored_to": "live",
			"files":       0,
			"deleted":     0,
		}, nil
	}
	cleanName := sanitizeSessionID(name)
	cpDir := filepath.Join(m.sessionDir(sessionID), "checkpoints", cleanName)
	stateRaw, err := os.ReadFile(filepath.Join(cpDir, "state.json"))
	if err != nil {
		return nil, fmt.Errorf("checkpoint %q not found", name)
	}
	var state struct {
		Files   map[string]bool `json:"files"`
		Deleted map[string]bool `json:"deleted"`
	}
	if err := json.Unmarshal(stateRaw, &state); err != nil {
		return nil, err
	}
	_ = os.RemoveAll(m.filesDir(sessionID))
	if _, err := os.Stat(filepath.Join(cpDir, "files")); err == nil {
		if err := copyDirRecursive(filepath.Join(cpDir, "files"), m.filesDir(sessionID)); err != nil {
			return nil, err
		}
	}
	if state.Files == nil {
		state.Files = map[string]bool{}
	}
	if state.Deleted == nil {
		state.Deleted = map[string]bool{}
	}
	meta.Files = state.Files
	meta.Deleted = state.Deleted
	meta.Active = len(meta.Files) > 0 || len(meta.Deleted) > 0
	if err := m.saveMetaLocked(sessionID, meta); err != nil {
		return nil, err
	}
	return map[string]any{
		"restored_to": cleanName,
		"files":       len(meta.Files),
		"deleted":     len(meta.Deleted),
	}, nil
}

// Diff computes unified diffs for every staged write and deletion compared against live workspace files.
func (m *StagingManager) Diff(sessionID string, resolveLive func(normPath string) (string, error)) (*StagingDiff, error) {
	m.mu.Lock()
	meta, err := m.loadMetaLocked(sessionID)
	m.mu.Unlock()
	if err != nil {
		return nil, err
	}

	allPaths := make([]string, 0, len(meta.Files)+len(meta.Deleted))
	seen := map[string]bool{}
	for p := range meta.Files {
		allPaths = append(allPaths, p)
		seen[p] = true
	}
	for p := range meta.Deleted {
		if !seen[p] {
			allPaths = append(allPaths, p)
		}
	}
	sort.Strings(allPaths)

	diff := &StagingDiff{
		SessionID:        meta.SessionID,
		LastVerification: meta.LastVerification,
		Verifications:    meta.Verifications,
	}
	touchedSet := map[string]TouchedModule{}

	for _, norm := range allPaths {
		if mod, ok := moduleFromNormPath(norm); ok {
			touchedSet[mod.Kind+":"+mod.Slug] = mod
		}
		liveAbs, _ := resolveLive(norm)
		var oldText string
		oldExists := false
		if liveAbs != "" {
			if raw, rErr := os.ReadFile(liveAbs); rErr == nil {
				oldText = string(raw)
				oldExists = true
			}
		}

		if meta.Deleted[norm] {
			if !oldExists {
				continue
			}
			u, added, removed := buildSimpleUnifiedDiff(norm, oldText, "")
			diff.Files = append(diff.Files, FileDiff{
				Path:    norm,
				Action:  "delete",
				Added:   added,
				Removed: removed,
				Unified: u,
			})
			diff.TotalRemoved += removed
			continue
		}

		stagedPath, sErr := security.SafeJoin(m.filesDir(sessionID), filepath.FromSlash(norm))
		if sErr != nil {
			continue
		}
		newBytes, rErr := os.ReadFile(stagedPath)
		if rErr != nil {
			continue
		}
		newText := string(newBytes)
		action := "modify"
		if !oldExists {
			action = "create"
		}
		u, added, removed := buildSimpleUnifiedDiff(norm, oldText, newText)
		diff.Files = append(diff.Files, FileDiff{
			Path:    norm,
			Action:  action,
			Added:   added,
			Removed: removed,
			Unified: u,
		})
		diff.TotalAdded += added
		diff.TotalRemoved += removed
	}

	diff.ChangedFiles = len(diff.Files)
	for _, tm := range touchedSet {
		diff.TouchedModules = append(diff.TouchedModules, tm)
	}
	sort.Slice(diff.TouchedModules, func(i, j int) bool {
		return diff.TouchedModules[i].Kind+":"+diff.TouchedModules[i].Slug < diff.TouchedModules[j].Kind+":"+diff.TouchedModules[j].Slug
	})
	return diff, nil
}

// MaterializeMergedModule creates a temporary directory containing the live plugin/theme merged with
// all staged edits and deletions for the session, so transpilers & SliceVM test runners test staged code cleanly.
func (m *StagingManager) MaterializeMergedModule(sessionID, kind, slug, liveModuleDir string) (string, func(), error) {
	tmpDir, err := os.MkdirTemp("", "gopress-stage-merge-*")
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { _ = os.RemoveAll(tmpDir) }

	if liveModuleDir != "" {
		if st, err := os.Stat(liveModuleDir); err == nil && st.IsDir() {
			if err := copyDirRecursive(liveModuleDir, tmpDir); err != nil {
				cleanup()
				return "", nil, err
			}
		}
	}

	if sessionID == "" {
		return tmpDir, cleanup, nil
	}

	m.mu.Lock()
	meta, err := m.loadMetaLocked(sessionID)
	m.mu.Unlock()
	if err != nil {
		return tmpDir, cleanup, nil
	}

	prefix := "plugins/" + slug + "/"
	if kind == "theme" {
		prefix = "themes/" + slug + "/"
	}
	for p := range meta.Deleted {
		if strings.HasPrefix(p, prefix) {
			rel := strings.TrimPrefix(p, prefix)
			if target, jErr := security.SafeJoin(tmpDir, filepath.FromSlash(rel)); jErr == nil {
				_ = os.Remove(target)
			}
		}
	}
	for p := range meta.Files {
		if strings.HasPrefix(p, prefix) {
			rel := strings.TrimPrefix(p, prefix)
			src, sErr := security.SafeJoin(m.filesDir(sessionID), filepath.FromSlash(p))
			dst, dErr := security.SafeJoin(tmpDir, filepath.FromSlash(rel))
			if sErr == nil && dErr == nil {
				if raw, rErr := os.ReadFile(src); rErr == nil {
					_ = os.MkdirAll(filepath.Dir(dst), 0o755)
					_ = os.WriteFile(dst, raw, 0o644)
				}
			}
		}
	}

	return tmpDir, cleanup, nil
}

// Promote atomically applies all staged writes and deletions to the live site workspace,
// automatically packs any modified PHP or Native TS plugins/themes, hot-swaps warm SliceVM sandboxes,
// purges caches, and resets the session staging overlay.
func (o *Orchestrator) promoteStagingWorkspace(ctx context.Context, sessionID string) (map[string]any, error) {
	diff, err := o.staging.Diff(sessionID, func(normPath string) (string, error) {
		abs, _, rErr := o.resolveSiteWorkspacePath(normPath)
		return abs, rErr
	})
	if err != nil {
		return nil, err
	}
	if diff.ChangedFiles == 0 {
		return nil, fmt.Errorf("staging workspace for session %q has no pending changes to promote", sessionID)
	}

	o.staging.mu.Lock()
	meta, err := o.staging.loadMetaLocked(sessionID)
	o.staging.mu.Unlock()
	if err != nil {
		return nil, err
	}

	applied := make([]string, 0, len(meta.Files))
	deleted := make([]string, 0, len(meta.Deleted))

	// 1. Apply staged file writes to live workspace
	filePaths := make([]string, 0, len(meta.Files))
	for p := range meta.Files {
		filePaths = append(filePaths, p)
	}
	sort.Strings(filePaths)
	for _, norm := range filePaths {
		liveAbs, _, rErr := o.resolveSiteWorkspacePath(norm)
		if rErr != nil {
			return nil, fmt.Errorf("promote %s: %w", norm, rErr)
		}
		stagedPath, sErr := security.SafeJoin(o.staging.filesDir(sessionID), filepath.FromSlash(norm))
		if sErr != nil {
			return nil, sErr
		}
		raw, rErr := os.ReadFile(stagedPath)
		if rErr != nil {
			return nil, rErr
		}
		if err := os.MkdirAll(filepath.Dir(liveAbs), 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(liveAbs, raw, 0o644); err != nil {
			return nil, err
		}
		applied = append(applied, norm)
	}

	// 2. Apply staged file deletions to live workspace
	delPaths := make([]string, 0, len(meta.Deleted))
	for p := range meta.Deleted {
		delPaths = append(delPaths, p)
	}
	sort.Strings(delPaths)
	for _, norm := range delPaths {
		liveAbs, _, rErr := o.resolveSiteWorkspacePath(norm)
		if rErr != nil {
			return nil, fmt.Errorf("delete %s: %w", norm, rErr)
		}
		if err := os.Remove(liveAbs); err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		deleted = append(deleted, norm)
	}

	// 3. Auto-pack & hot-swap touched modules if bundleDir is available
	reloaded := make([]map[string]any, 0, len(diff.TouchedModules))
	repoRoot, _ := filepath.Abs(".")
	bundleDir := o.engine.Cfg.BundleDir
	if bundleDir == "" {
		bundleDir = filepath.Join(repoRoot, "bundles")
	}
	for _, tm := range diff.TouchedModules {
		rec := map[string]any{"kind": tm.Kind, "slug": tm.Slug}
		if tm.Kind == "plugin" {
			src := o.findPluginSourceDir(tm.Slug)
			if src != "" {
				if isNativeTSPluginDir(src) {
					out, packErr := o.packNativeTSPluginToDir(ctx, tm.Slug, src, filepath.Join(bundleDir, "plugins", tm.Slug))
					if packErr != nil {
						rec["pack_warning"] = packErr.Error()
					} else {
						rec["packed"] = out
						o.hotSwapIfActive(ctx, filepath.Join(bundleDir, "plugins", tm.Slug), rec)
					}
				} else if entry := discoverPluginEntryPHP(src, tm.Slug); entry != "" {
					man, rep, packErr := packer.BuildPluginModule(ctx, repoRoot, bundleDir, packer.PluginSpec{
						Slug:     tm.Slug,
						Source:   src,
						EntryRel: entry,
					}, "")
					if packErr != nil {
						rec["pack_warning"] = packErr.Error()
					} else {
						rec["packed"] = map[string]any{"clean_files": rep.CleanFiles, "total_files": rep.TotalFiles, "cas_kb": man.CASBytes / 1024}
						o.hotSwapIfActive(ctx, filepath.Join(bundleDir, "plugins", tm.Slug), rec)
					}
				}
			}
		} else if tm.Kind == "theme" {
			src := o.findThemeSourceDir(tm.Slug)
			if src != "" {
				if _, err := os.Stat(filepath.Join(src, "functions.php")); err == nil {
					man, rep, packErr := packer.BuildThemeModule(ctx, repoRoot, bundleDir, packer.ThemeSpec{Slug: tm.Slug, Source: src}, packer.ThemeSpec{}, "")
					if packErr != nil {
						rec["pack_warning"] = packErr.Error()
					} else {
						rec["packed"] = map[string]any{"clean_files": rep.CleanFiles, "total_files": rep.TotalFiles, "cas_kb": man.CASBytes / 1024}
						o.hotSwapIfActive(ctx, filepath.Join(bundleDir, "themes", tm.Slug), rec)
					}
				}
			}
		}
		reloaded = append(reloaded, rec)
	}

	// 4. Purge caches & reset staging overlay
	o.engine.PurgePageCache()
	_, _ = o.staging.Rollback(sessionID, "live")

	return map[string]any{
		"promoted":         true,
		"session_id":       sessionID,
		"files_applied":    applied,
		"files_deleted":    deleted,
		"modules_reloaded": reloaded,
	}, nil
}

func (o *Orchestrator) hotSwapIfActive(ctx context.Context, modDir string, rec map[string]any) {
	if o.sandboxMgr == nil {
		return
	}
	if tel, err := o.sandboxMgr.HotSwapModule(ctx, modDir); err == nil && tel != nil {
		rec["hot_swapped"] = true
		rec["boot_ms"] = tel.BootMs
	} else if err != nil {
		rec["hot_swap_warning"] = err.Error()
	}
}

func moduleFromNormPath(norm string) (TouchedModule, bool) {
	parts := strings.Split(filepath.ToSlash(strings.TrimPrefix(norm, "/")), "/")
	if len(parts) < 2 {
		return TouchedModule{}, false
	}
	switch parts[0] {
	case "plugins":
		return TouchedModule{Kind: "plugin", Slug: parts[1]}, true
	case "themes":
		return TouchedModule{Kind: "theme", Slug: parts[1]}, true
	}
	return TouchedModule{}, false
}

func buildSimpleUnifiedDiff(path, oldText, newText string) (string, int, int) {
	oldLines := splitNonEmptyLines(oldText)
	newLines := splitNonEmptyLines(newText)
	var b strings.Builder
	fmt.Fprintf(&b, "--- a/%s\n+++ b/%s\n", path, path)

	// Find common prefix and suffix to keep diffs focused & readable
	prefix := 0
	for prefix < len(oldLines) && prefix < len(newLines) && oldLines[prefix] == newLines[prefix] {
		prefix++
	}
	oldEnd := len(oldLines)
	newEnd := len(newLines)
	for oldEnd > prefix && newEnd > prefix && oldLines[oldEnd-1] == newLines[newEnd-1] {
		oldEnd--
		newEnd--
	}

	ctxStart := prefix - 2
	if ctxStart < 0 {
		ctxStart = 0
	}
	ctxOldEnd := oldEnd + 2
	if ctxOldEnd > len(oldLines) {
		ctxOldEnd = len(oldLines)
	}
	ctxNewEnd := newEnd + 2
	if ctxNewEnd > len(newLines) {
		ctxNewEnd = len(newLines)
	}

	fmt.Fprintf(&b, "@@ -%d,%d +%d,%d @@\n", ctxStart+1, ctxOldEnd-ctxStart, ctxStart+1, ctxNewEnd-ctxStart)
	for i := ctxStart; i < prefix; i++ {
		b.WriteString(" " + oldLines[i] + "\n")
	}
	removed := 0
	for i := prefix; i < oldEnd; i++ {
		b.WriteString("-" + oldLines[i] + "\n")
		removed++
	}
	added := 0
	for i := prefix; i < newEnd; i++ {
		b.WriteString("+" + newLines[i] + "\n")
		added++
	}
	for i := oldEnd; i < ctxOldEnd; i++ {
		b.WriteString(" " + oldLines[i] + "\n")
	}
	out := b.String()
	if len(out) > 4000 {
		out = out[:4000] + "\n... (diff truncated)\n"
	}
	return out, added, removed
}

func splitNonEmptyLines(s string) []string {
	if s == "" {
		return nil
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

func copyDirRecursive(src, dst string) error {
	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return os.MkdirAll(dst, 0o755)
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			if info.Name() == ".git" || info.Name() == "node_modules" {
				return filepath.SkipDir
			}
			return os.MkdirAll(target, 0o755)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.Create(target)
		if err != nil {
			return err
		}
		defer out.Close()
		_, err = io.Copy(out, in)
		return err
	})
}

func (o *Orchestrator) findPluginSourceDir(slug string) string {
	for _, c := range []string{
		filepath.Join(o.engine.Cfg.ContentDir, "plugins", slug),
		filepath.Join(o.engine.Cfg.ContentDir, "wordpress", "wp-content", "plugins", slug),
	} {
		if st, err := os.Stat(c); err == nil && st.IsDir() {
			return c
		}
	}
	return ""
}

func (o *Orchestrator) findThemeSourceDir(slug string) string {
	for _, c := range []string{
		filepath.Join(".", "themes", slug),
		filepath.Join(o.engine.Cfg.ContentDir, "themes", slug),
		filepath.Join(o.engine.Cfg.ContentDir, "wordpress", "wp-content", "themes", slug),
	} {
		if st, err := os.Stat(c); err == nil && st.IsDir() {
			return c
		}
	}
	return ""
}

func discoverPluginEntryPHP(src, slug string) string {
	entry := slug + ".php"
	if _, err := os.Stat(filepath.Join(src, entry)); err == nil {
		return entry
	}
	if ents, err := os.ReadDir(src); err == nil {
		for _, e := range ents {
			if !e.IsDir() && strings.HasSuffix(e.Name(), ".php") {
				return e.Name()
			}
		}
	}
	return ""
}

func isNativeTSPluginDir(src string) bool {
	if _, err := os.Stat(filepath.Join(src, "index.ts")); err == nil {
		return true
	}
	if _, err := os.Stat(filepath.Join(src, "plugin.json")); err == nil {
		return true
	}
	return false
}

// packNativeTSPluginToDir checks & packs a GoPress Native TypeScript plugin into a zero-trust .cas bundle + manifest.json.
func (o *Orchestrator) packNativeTSPluginToDir(ctx context.Context, slug, srcDir, outModDir string) (map[string]any, error) {
	entryPath := filepath.Join(srcDir, "index.ts")
	if _, err := os.Stat(entryPath); err != nil {
		return nil, fmt.Errorf("native TS plugin %q requires index.ts", slug)
	}
	// 1. Static syntax check via `slice check`
	checkOut, checkErr := gpruntime.RunSliceCLI(ctx, "", "check", entryPath)
	if checkErr != nil {
		return nil, fmt.Errorf("slice check failed: %v\n%s", checkErr, strings.TrimSpace(checkOut))
	}
	// 2. Pack into Zero-Stat BLAKE3 .cas
	if err := os.MkdirAll(outModDir, 0o755); err != nil {
		return nil, err
	}
	casOut := filepath.Join(outModDir, "plugin.cas")
	packOut, err := gpruntime.PackCAS(ctx, srcDir, casOut, "")
	if err != nil {
		return nil, fmt.Errorf("%w (%s)", err, strings.TrimSpace(packOut))
	}
	st, _ := os.Stat(casOut)
	var casBytes int64
	if st != nil {
		casBytes = st.Size()
	}
	// 3. Emit/update manifest.json so SandboxManager can load it cleanly
	man := gpruntime.ModuleManifest{
		Kind:      "plugin",
		Slug:      slug,
		Name:      slug,
		Version:   "1.0.0",
		EntryFile: slug + "/index.ts",
		CASFile:   "plugin.cas",
		CASBytes:  casBytes,
		BuiltAt:   time.Now().UTC(),
		OCap: gpruntime.ModuleOCap{
			AllowNet:     []string{},
			FuelLimit:    200_000_000,
			MemoryMB:     256,
			AllowDBWrite: true,
			AllowMail:    false,
		},
	}
	if rawCfg, rErr := os.ReadFile(filepath.Join(srcDir, "plugin.json")); rErr == nil {
		var pcfg struct {
			Name        string `json:"name"`
			Version     string `json:"version"`
			Description string `json:"description"`
		}
		if json.Unmarshal(rawCfg, &pcfg) == nil {
			if pcfg.Name != "" {
				man.Name = pcfg.Name
			}
			if pcfg.Version != "" {
				man.Version = pcfg.Version
			}
		}
	}
	rawMan, _ := json.MarshalIndent(man, "", "  ")
	_ = os.WriteFile(filepath.Join(outModDir, "manifest.json"), rawMan, 0o644)

	return map[string]any{
		"ok":       true,
		"kind":     "native_ts_plugin",
		"slug":     slug,
		"cas_path": casOut,
		"cas_kb":   casBytes / 1024,
	}, nil
}
