package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/gopress/gopress/internal/rest"
	gpruntime "github.com/gopress/gopress/internal/runtime"
	"github.com/gopress/gopress/internal/security"
	"github.com/gopress/gopress/transpiler/packer"
)

// SandboxController connects the Admin REST API to the live warm SandboxManager (for hot-swapping,
// toggling, telemetry, saved TS inspection, and live .zip plugin uploads).
type SandboxController struct {
	api       *API
	mgr       *gpruntime.SandboxManager
	repoRoot  string
	bundleDir string
}

// NewSandboxController wires per-module sandbox management endpoints.
func NewSandboxController(api *API, mgr *gpruntime.SandboxManager, repoRoot, bundleDir string) *SandboxController {
	return &SandboxController{
		api:       api,
		mgr:       mgr,
		repoRoot:  repoRoot,
		bundleDir: bundleDir,
	}
}

// RegisterREST mounts /wp-json/gopress/v1/sandboxes* and /security/audit routes.
func (s *SandboxController) RegisterREST(srv *rest.Server) {
	_ = srv.RegisterRoute("gopress/v1", "/sandboxes", []string{"GET"}, s.api.requireAuth("activate_plugins", s.handleListSandboxes))
	_ = srv.RegisterRoute("gopress/v1", "/sandboxes/source", []string{"GET"}, s.api.requireAuth("activate_plugins", s.handleReadModuleSource))
	_ = srv.RegisterRoute("gopress/v1", "/sandboxes/toggle", []string{"POST"}, s.api.requireWrite("activate_plugins", s.handleLiveToggle))
	_ = srv.RegisterRoute("gopress/v1", `/sandboxes/(?P<slug>[a-zA-Z0-9_-]+)/policy`, []string{"GET"}, s.api.requireAuth("manage_options", s.handleGetPolicy))
	_ = srv.RegisterRoute("gopress/v1", `/sandboxes/(?P<slug>[a-zA-Z0-9_-]+)/policy`, []string{"PUT", "POST"}, s.api.requireWrite("manage_options", s.handleUpdatePolicy))
	_ = srv.RegisterRoute("gopress/v1", "/security/audit", []string{"GET"}, s.api.requireAuth("manage_options", s.handleSecurityAudit))
}

func (s *SandboxController) handleListSandboxes(_ context.Context, _ *rest.Request) (*rest.Response, error) {
	if s.mgr == nil {
		return &rest.Response{Status: 200, Data: []any{}}, nil
	}
	return &rest.Response{Status: 200, Data: s.mgr.ListSandboxes()}, nil
}

// handleReadModuleSource lets admins inspect the saved TypeScript files (`ts/mods/...`) & manifest of any module.
func (s *SandboxController) handleReadModuleSource(_ context.Context, req *rest.Request) (*rest.Response, error) {
	kind := req.Query["kind"]
	if kind != "plugin" && kind != "theme" {
		return &rest.Response{Status: 400, Data: map[string]any{"error": "kind must be 'plugin' or 'theme'"}}, nil
	}
	slug := req.Query["slug"]
	sub := "plugins"
	if kind == "theme" {
		sub = "themes"
	}
	modDir, err := security.SafeJoin(filepath.Join(s.bundleDir, sub), slug)
	if err != nil {
		return &rest.Response{Status: 400, Data: map[string]any{"error": "invalid module slug"}}, nil
	}
	files, err := gpruntime.ListModuleTSFiles(modDir)
	if err != nil {
		return &rest.Response{Status: 404, Data: map[string]any{"error": "module TypeScript directory not found"}}, nil
	}
	selected := req.Query["file"]
	if selected == "" && len(files) > 0 {
		selected = files[0]
	}
	code := ""
	if selected != "" {
		absFile, err := security.SafeJoin(filepath.Join(modDir, "ts", "mods"), selected)
		if err == nil {
			if raw, err := os.ReadFile(absFile); err == nil {
				if len(raw) > 120_000 {
					code = string(raw[:120_000]) + "\n// ... truncated for preview ..."
				} else {
					code = string(raw)
				}
			}
		}
	}
	man, _ := gpruntime.LoadModuleManifest(modDir)
	return &rest.Response{
		Status: 200,
		Data: map[string]any{
			"kind":     kind,
			"slug":     slug,
			"manifest": man,
			"files":    files,
			"selected": selected,
			"code":     code,
		},
	}, nil
}

// handleLiveToggle activates or deactivates a plugin with zero-downtime SliceVM sandbox hot-swap!
func (s *SandboxController) handleLiveToggle(ctx context.Context, req *rest.Request) (*rest.Response, error) {
	slug := strings.TrimSpace(fmt.Sprint(req.Body["slug"]))
	entryFile := strings.TrimSpace(fmt.Sprint(req.Body["entry_file"]))
	active, _ := req.Body["active"].(bool)
	if slug == "" {
		return &rest.Response{Status: 400, Data: map[string]any{"error": "missing slug"}}, nil
	}
	modDir, err := security.SafeJoin(filepath.Join(s.bundleDir, "plugins"), slug)
	if err != nil {
		return &rest.Response{Status: 400, Data: map[string]any{"error": "invalid slug"}}, nil
	}
	if entryFile == "" {
		if man, err := gpruntime.LoadModuleManifest(modDir); err == nil {
			entryFile = man.EntryFile
		}
	}

	// Update wp_options.active_plugins
	cur := s.api.engine.ActivePlugins()
	var next []string
	found := false
	for _, p := range cur {
		if p == entryFile {
			found = true
			if !active {
				continue
			}
		}
		next = append(next, p)
	}
	if active && !found && entryFile != "" {
		next = append(next, entryFile)
	}
	sort.Strings(next)
	_ = s.api.engine.Options.Update(ctx, "active_plugins", next)
	s.api.engine.ReloadSiteState(ctx)

	var tel *gpruntime.SandboxTelemetry
	if s.mgr != nil {
		if active {
			t, err := s.mgr.HotSwapModule(ctx, modDir)
			if err != nil {
				return &rest.Response{Status: 500, Data: map[string]any{"error": err.Error()}}, nil
			}
			tel = t
			if entryFile != "" {
				s.api.engine.FirePluginActivationHook(ctx, entryFile, true)
			}
		} else {
			if entryFile != "" {
				s.api.engine.FirePluginActivationHook(ctx, entryFile, false)
			}
			s.mgr.DeactivateModule(ctx, "plugin", slug)
		}
	} else if entryFile != "" {
		s.api.engine.FirePluginActivationHook(ctx, entryFile, active)
	}
	s.api.engine.PurgePageCache()

	return &rest.Response{
		Status: 200,
		Data: map[string]any{
			"slug":           slug,
			"active":         active,
			"active_plugins": next,
			"sandbox":        tel,
		},
	}, nil
}

// ServePluginZipUpload handles POST /wp-json/gopress/v1/plugins/upload (multipart .zip):
// safely extracts -> AST transpiles -> saves ts/ + packs standalone plugin.cas -> hot-swaps warm sandbox live!
func (s *SandboxController) ServePluginZipUpload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}
	user := s.api.authUserFromHTTP(r)
	if user == nil || !user.Can("activate_plugins") {
		http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
		return
	}
	nonce := r.Header.Get("X-WP-Nonce")
	if s.api.engine.Auth.VerifyNonce(nonce, "wp_rest", user.ID, "", time.Now()) == 0 {
		http.Error(w, `{"error":"invalid CSRF nonce"}`, http.StatusForbidden)
		return
	}
	if err := r.ParseMultipartForm(packer.MaxPluginZipBytes); err != nil {
		http.Error(w, fmt.Sprintf(`{"error":%q}`, err.Error()), http.StatusBadRequest)
		return
	}
	file, hdr, err := r.FormFile("file")
	if err != nil {
		http.Error(w, `{"error":"missing file field"}`, http.StatusBadRequest)
		return
	}
	defer file.Close()
	if !strings.HasSuffix(strings.ToLower(hdr.Filename), ".zip") {
		http.Error(w, `{"error":"only .zip WordPress plugin archives are supported"}`, http.StatusBadRequest)
		return
	}
	zipBytes, err := io.ReadAll(io.LimitReader(file, packer.MaxPluginZipBytes+1))
	if err != nil {
		http.Error(w, fmt.Sprintf(`{"error":%q}`, err.Error()), http.StatusBadRequest)
		return
	}

	t0 := time.Now()
	man, err := packer.InstallPluginZip(r.Context(), s.repoRoot, s.bundleDir, hdr.Filename, zipBytes, "")
	if err != nil {
		http.Error(w, fmt.Sprintf(`{"error":%q}`, err.Error()), http.StatusBadRequest)
		return
	}

	// Automatically activate in wp_options + hot-swap warm SliceVM sandbox with zero restart!
	cur := s.api.engine.ActivePlugins()
	exists := false
	for _, p := range cur {
		if p == man.EntryFile {
			exists = true
			break
		}
	}
	if !exists && man.EntryFile != "" {
		cur = append(cur, man.EntryFile)
		sort.Strings(cur)
		_ = s.api.engine.Options.Update(r.Context(), "active_plugins", cur)
		s.api.engine.ReloadSiteState(r.Context())
	}

	var tel *gpruntime.SandboxTelemetry
	if s.mgr != nil {
		modDir := filepath.Join(s.bundleDir, "plugins", man.Slug)
		t, err := s.mgr.HotSwapModule(r.Context(), modDir)
		if err != nil {
			http.Error(w, fmt.Sprintf(`{"error":%q}`, "packed .cas ok, warm boot failed: "+err.Error()), http.StatusInternalServerError)
			return
		}
		tel = t
	}
	if man.EntryFile != "" {
		s.api.engine.FirePluginActivationHook(r.Context(), man.EntryFile, true)
	}
	s.api.engine.PurgePageCache()

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok":          true,
		"manifest":    man,
		"sandbox":     tel,
		"duration_ms": time.Since(t0).Milliseconds(),
	})
}

func (s *SandboxController) handleGetPolicy(_ context.Context, req *rest.Request) (*rest.Response, error) {
	slug := strings.TrimSpace(req.Params["slug"])
	modDir, err := security.SafeJoin(filepath.Join(s.bundleDir, "plugins"), slug)
	if err != nil {
		return &rest.Response{Status: 400, Data: map[string]any{"error": "invalid slug"}}, nil
	}
	man, err := gpruntime.LoadModuleManifest(modDir)
	if err != nil {
		return &rest.Response{Status: 404, Data: map[string]any{"error": "module manifest not found"}}, nil
	}
	return &rest.Response{Status: 200, Data: map[string]any{"slug": slug, "name": man.Name, "ocap": man.OCap}}, nil
}

func (s *SandboxController) handleUpdatePolicy(ctx context.Context, req *rest.Request) (*rest.Response, error) {
	slug := strings.TrimSpace(req.Params["slug"])
	modDir, err := security.SafeJoin(filepath.Join(s.bundleDir, "plugins"), slug)
	if err != nil {
		return &rest.Response{Status: 400, Data: map[string]any{"error": "invalid slug"}}, nil
	}
	man, err := gpruntime.LoadModuleManifest(modDir)
	if err != nil {
		return &rest.Response{Status: 404, Data: map[string]any{"error": "module manifest not found"}}, nil
	}

	next := man.OCap
	if v, ok := req.Body["allow_db_write"].(bool); ok {
		next.AllowDBWrite = v
	}
	if v, ok := req.Body["allow_mail"].(bool); ok {
		next.AllowMail = v
	}
	if v, ok := req.Body["fuel_limit"].(float64); ok && v >= 1_000_000 && v <= 5_000_000_000 {
		next.FuelLimit = uint64(v)
	}
	if v, ok := req.Body["memory_mb"].(float64); ok && v >= 64 && v <= 2048 {
		next.MemoryMB = uint64(v)
	}
	if rawNet, ok := req.Body["allow_net"].([]any); ok {
		cleanNet := make([]string, 0, len(rawNet))
		for _, item := range rawNet {
			host := strings.TrimSpace(fmt.Sprint(item))
			if host != "" && !strings.ContainsAny(host, " \t\r\n/\\") {
				cleanNet = append(cleanNet, host)
			}
		}
		next.AllowNet = cleanNet
	}
	man.OCap = next

	rawMan, err := json.MarshalIndent(man, "", "  ")
	if err != nil {
		return &rest.Response{Status: 500, Data: map[string]any{"error": err.Error()}}, nil
	}
	if err := os.WriteFile(filepath.Join(modDir, "manifest.json"), rawMan, 0o644); err != nil {
		return &rest.Response{Status: 500, Data: map[string]any{"error": "failed to save policy: " + err.Error()}}, nil
	}

	security.DefaultAudit().Record(security.AuditEvent{
		EventType:  "policy_update",
		PluginSlug: slug,
		Capability: "ocap_policy",
		Target:     fmt.Sprintf("db_write=%v mail=%v net=%v fuel=%d mem=%dMB", next.AllowDBWrite, next.AllowMail, next.AllowNet, next.FuelLimit, next.MemoryMB),
		Action:     "updated",
		Detail:     "Admin updated OCap sandbox capability policy",
	})

	// Hot-restart sandbox if currently active so new OCap policy applies immediately
	var tel *gpruntime.SandboxTelemetry
	if s.mgr != nil {
		for _, sb := range s.mgr.ListSandboxes() {
			if sb.Kind == "plugin" && sb.Slug == slug && sb.Active {
				if t, err := s.mgr.HotSwapModule(ctx, modDir); err == nil {
					tel = t
				}
				break
			}
		}
	}

	return &rest.Response{
		Status: 200,
		Data: map[string]any{
			"ok":      true,
			"slug":    slug,
			"ocap":    next,
			"sandbox": tel,
		},
	}, nil
}

func (s *SandboxController) handleSecurityAudit(_ context.Context, req *rest.Request) (*rest.Response, error) {
	slug := strings.TrimSpace(req.Query["slug"])
	evType := strings.TrimSpace(req.Query["type"])
	events := security.DefaultAudit().List(slug, evType, 200)
	counts := security.DefaultAudit().Counts()
	return &rest.Response{
		Status: 200,
		Data: map[string]any{
			"events": events,
			"counts": counts,
		},
	}, nil
}
