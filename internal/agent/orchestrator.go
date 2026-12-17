package agent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gopress/gopress/internal/auth"
	"github.com/gopress/gopress/internal/importer"
	"github.com/gopress/gopress/internal/lifecycle"
	"github.com/gopress/gopress/internal/media"
	"github.com/gopress/gopress/internal/rest"
	gpruntime "github.com/gopress/gopress/internal/runtime"
	"github.com/gopress/gopress/internal/security"
)

// Mode identifies one of the 4 strictly isolated GoPress AI Agent modes.
type Mode string

const (
	ModeImporter  Mode = "importer"
	ModeEditor    Mode = "editor"
	ModeAdmin     Mode = "admin"
	ModeDeveloper Mode = "developer"
)

// ToolTrace records a single tool execution returned to the UI for transparency.
type ToolTrace struct {
	Tool    string `json:"tool"`
	Status  string `json:"status"` // "ok", "running", "pending_approval", "blocked", "error"
	Summary string `json:"summary"`
	Data    any    `json:"data,omitempty"`
}

// PendingApproval represents a Human-in-the-Loop (HITL) gated mutating action awaiting explicit user click.
type PendingApproval struct {
	ID          string         `json:"id"`
	UserID      int64          `json:"user_id"`
	Mode        Mode           `json:"mode"`
	Tool        string         `json:"tool"`
	Title       string         `json:"title"`
	Description string         `json:"description"`
	Before      any            `json:"before,omitempty"`
	After       any            `json:"after,omitempty"`
	Args        map[string]any `json:"-"`
	CreatedAt   time.Time      `json:"created_at"`
}

// AuditEntry logs every agent tool call (secrets redacted).
type AuditEntry struct {
	Timestamp time.Time `json:"timestamp"`
	UserLogin string    `json:"user_login"`
	Mode      Mode      `json:"mode"`
	Tool      string    `json:"tool"`
	Outcome   string    `json:"outcome"`
	Summary   string    `json:"summary"`
}

// ChatResult is returned by POST /wp-json/gopress/v1/agent/chat and in the final SSE "done" event.
type ChatResult struct {
	Mode      Mode              `json:"mode"`
	SessionID string            `json:"session_id,omitempty"`
	Reply     string            `json:"reply"`
	Provider  string            `json:"provider"`
	ToolsUsed []ToolTrace       `json:"tools_used"`
	Approvals []PendingApproval `json:"approvals,omitempty"`
}

// Orchestrator enforces mode-scoped RBAC, tool isolation, HITL approvals, staging workspaces,
// persistent multi-turn sessions, pluggable ACP harnesses, SSE streaming, hooks, and audit logging.
type Orchestrator struct {
	engine           *lifecycle.Engine
	mediaSvc         *media.Service
	sandboxMgr       *gpruntime.SandboxManager
	vault            *importer.Vault
	sessions         *SessionStore
	staging          *StagingManager
	overrideProvider Provider // Used in tests to inject a deterministic mock LLM
	overrideACPCmd   string   // Used in tests to inject a deterministic mock ACP binary
	overrideACPArgs  []string

	mu          sync.RWMutex
	hooks       []ToolHook
	approvals   map[string]*PendingApproval
	inventories map[string]*importer.SiteInventory
	audit       []AuditEntry
}

// NewOrchestrator creates the 4-Mode AI Agent orchestrator with staging sandbox, persistent sessions, ACP, and MCP support.
func NewOrchestrator(eng *lifecycle.Engine, mediaSvc *media.Service) *Orchestrator {
	var sessStore *SessionStore
	if eng != nil && eng.Cfg.ContentDir != "" {
		sessStore = NewPersistentSessionStore(40, filepath.Join(eng.Cfg.ContentDir, ".gopress-agent", "sessions"))
	} else {
		sessStore = NewSessionStore(40)
	}
	contentDir := ""
	if eng != nil {
		contentDir = eng.Cfg.ContentDir
	}
	return &Orchestrator{
		engine:      eng,
		mediaSvc:    mediaSvc,
		vault:       importer.NewVault(30 * time.Minute),
		sessions:    sessStore,
		staging:     NewStagingManager(contentDir),
		approvals:   make(map[string]*PendingApproval),
		inventories: make(map[string]*importer.SiteInventory),
	}
}

// SetSandboxManager connects the live per-module SandboxManager for zero-downtime hot-swapping & OCap inspection.
func (o *Orchestrator) SetSandboxManager(mgr *gpruntime.SandboxManager) {
	o.sandboxMgr = mgr
}

// SetACPCommand overrides the ACP subprocess command (used in deterministic tests).
func (o *Orchestrator) SetACPCommand(cmd string, args ...string) {
	o.overrideACPCmd = cmd
	o.overrideACPArgs = args
}

// AddHook registers a PreToolUse / PostToolUse hook executed around every tool invocation.
func (o *Orchestrator) AddHook(h ToolHook) {
	if h == nil {
		return
	}
	o.mu.Lock()
	o.hooks = append(o.hooks, h)
	o.mu.Unlock()
}

// SetProvider overrides the LLM provider (used for deterministic unit & security tests).
func (o *Orchestrator) SetProvider(p Provider) {
	o.overrideProvider = p
}

// RegisterREST mounts /wp-json/gopress/v1/agent/* and /wp-json/gopress/v1/mcp endpoints on WP_REST_Server.
func (o *Orchestrator) RegisterREST(srv *rest.Server) {
	_ = srv.RegisterRoute("gopress/v1", "/agent/chat", []string{"POST"}, o.handleChatHTTP)
	_ = srv.RegisterStreamRoute("gopress/v1", "/agent/stream", []string{"POST"}, o.handleStreamHTTP)
	_ = srv.RegisterRoute("gopress/v1", "/agent/approve", []string{"POST"}, o.handleApproveHTTP)
	_ = srv.RegisterRoute("gopress/v1", "/agent/import/session", []string{"POST"}, o.handleCreateImportSession)
	_ = srv.RegisterRoute("gopress/v1", "/agent/audit", []string{"GET"}, o.handleAuditHTTP)
	_ = srv.RegisterRoute("gopress/v1", "/agent/skills", []string{"GET"}, o.handleSkillsHTTP)
	_ = srv.RegisterRoute("gopress/v1", "/agent/harnesses", []string{"GET"}, o.handleHarnessesHTTP)
	_ = srv.RegisterRoute("gopress/v1", "/agent/sessions", []string{"GET"}, o.handleListSessionsHTTP)
	_ = srv.RegisterRoute("gopress/v1", "/agent/sessions/(?P<id>[a-zA-Z0-9_-]+)", []string{"DELETE"}, o.handleDeleteSessionHTTP)
	_ = srv.RegisterRoute("gopress/v1", "/agent/staging/rollback", []string{"POST"}, o.handleStagingRollbackHTTP)
	_ = srv.RegisterRoute("gopress/v1", "/mcp", []string{"POST"}, o.handleMCPHTTP)
}

func (o *Orchestrator) requireModeAuth(req *rest.Request, mode Mode, verifyNonce bool) *rest.Response {
	if req.User == nil {
		return &rest.Response{Status: 401, Data: map[string]any{"error": "authentication required"}}
	}
	if verifyNonce {
		if o.engine.Auth.VerifyNonce(req.Headers["x-wp-nonce"], "wp_rest", req.User.ID, "", time.Now()) == 0 {
			return &rest.Response{Status: 403, Data: map[string]any{"error": "invalid CSRF X-WP-Nonce"}}
		}
	}
	switch mode {
	case ModeEditor:
		if !req.User.Can("edit_posts") {
			return &rest.Response{Status: 403, Data: map[string]any{"error": "editor mode requires edit_posts capability"}}
		}
	case ModeAdmin, ModeImporter, ModeDeveloper:
		if !req.User.Can("manage_options") {
			return &rest.Response{Status: 403, Data: map[string]any{"error": string(mode) + " mode requires manage_options capability"}}
		}
	default:
		return &rest.Response{Status: 400, Data: map[string]any{"error": "invalid agent mode"}}
	}
	return nil
}

func (o *Orchestrator) handleCreateImportSession(_ context.Context, req *rest.Request) (*rest.Response, error) {
	if errResp := o.requireModeAuth(req, ModeImporter, true); errResp != nil {
		return errResp, nil
	}
	port, _ := strconv.Atoi(fmt.Sprint(req.Body["ftp_port"]))
	dbPort, _ := strconv.Atoi(fmt.Sprint(req.Body["db_port"]))
	creds := importer.Credentials{
		Protocol:     strings.ToLower(fmt.Sprint(req.Body["protocol"])),
		FTPHost:      strings.TrimSpace(fmt.Sprint(req.Body["ftp_host"])),
		FTPPort:      port,
		FTPUser:      strings.TrimSpace(fmt.Sprint(req.Body["ftp_user"])),
		FTPPass:      strField(req.Body, "ftp_pass"),
		RemoteWPPath: strings.TrimSpace(fmt.Sprint(req.Body["remote_wp_path"])),
		DBHost:       strings.TrimSpace(fmt.Sprint(req.Body["db_host"])),
		DBPort:       dbPort,
		DBUser:       strings.TrimSpace(fmt.Sprint(req.Body["db_user"])),
		DBPass:       strField(req.Body, "db_pass"),
		DBName:       strings.TrimSpace(fmt.Sprint(req.Body["db_name"])),
		TablePrefix:  strings.TrimSpace(strField(req.Body, "table_prefix")),
	}
	if creds.Protocol == "" {
		creds.Protocol = "sftp"
	}
	jobID := o.vault.Put(creds)
	o.logAudit(req.User, ModeImporter, "importer_session_created", "ok", fmt.Sprintf("Created ephemeral %s session %s (credentials kept strictly in memory)", creds.Protocol, jobID))
	return &rest.Response{
		Status: 201,
		Data: map[string]any{
			"job_id":   jobID,
			"protocol": creds.Protocol,
			"message":  "Credentials vaulted in ephemeral memory (30m TTL, zero disk persistence). You can now ask the Importer Agent to inspect & port this site.",
		},
	}, nil
}

func (o *Orchestrator) handleChatHTTP(ctx context.Context, req *rest.Request) (*rest.Response, error) {
	mode := Mode(strField(req.Body, "mode"))
	if errResp := o.requireModeAuth(req, mode, true); errResp != nil {
		return errResp, nil
	}
	prompt := strings.TrimSpace(strField(req.Body, "message"))
	if prompt == "" {
		return &rest.Response{Status: 400, Data: map[string]any{"error": "message is required"}}, nil
	}
	contextMap, _ := req.Body["context"].(map[string]any)
	if contextMap == nil {
		contextMap = map[string]any{}
	}
	if sid := strField(req.Body, "session_id"); sid != "" && strField(contextMap, "session_id") == "" {
		contextMap["session_id"] = sid
	}
	if harness := strField(req.Body, "harness"); harness != "" && strField(contextMap, "harness") == "" {
		contextMap["harness"] = harness
	}
	res, err := o.RunChat(ctx, req.User, mode, prompt, contextMap)
	if err != nil {
		return &rest.Response{Status: 500, Data: map[string]any{"error": err.Error()}}, nil
	}
	return &rest.Response{Status: 200, Data: res}, nil
}

func (o *Orchestrator) handleApproveHTTP(ctx context.Context, req *rest.Request) (*rest.Response, error) {
	if req.User == nil {
		return &rest.Response{Status: 401, Data: map[string]any{"error": "authentication required"}}, nil
	}
	if o.engine.Auth.VerifyNonce(req.Headers["x-wp-nonce"], "wp_rest", req.User.ID, "", time.Now()) == 0 {
		return &rest.Response{Status: 403, Data: map[string]any{"error": "invalid CSRF X-WP-Nonce"}}, nil
	}
	approvalID := strField(req.Body, "approval_id")
	decision := strField(req.Body, "decision") // "approve" or "reject"
	res, err := o.ResolveApproval(ctx, req.User, approvalID, decision == "approve")
	if err != nil {
		return &rest.Response{Status: 400, Data: map[string]any{"error": err.Error()}}, nil
	}
	return &rest.Response{Status: 200, Data: res}, nil
}

func (o *Orchestrator) handleAuditHTTP(_ context.Context, req *rest.Request) (*rest.Response, error) {
	if errResp := o.requireModeAuth(req, ModeAdmin, false); errResp != nil {
		return errResp, nil
	}
	o.mu.RLock()
	out := append([]AuditEntry{}, o.audit...)
	o.mu.RUnlock()
	return &rest.Response{Status: 200, Data: out}, nil
}

func (o *Orchestrator) handleSkillsHTTP(_ context.Context, req *rest.Request) (*rest.Response, error) {
	if errResp := o.requireModeAuth(req, ModeDeveloper, false); errResp != nil {
		return errResp, nil
	}
	return &rest.Response{
		Status: 200,
		Data: map[string]any{
			"mcp_endpoint": "/wp-json/gopress/v1/mcp",
			"mcp_protocol": "2024-11-05",
			"skills":       ListSkills(),
		},
	}, nil
}

func (o *Orchestrator) handleHarnessesHTTP(_ context.Context, req *rest.Request) (*rest.Response, error) {
	if req.User == nil || !req.User.Can("edit_posts") {
		return &rest.Response{Status: 403, Data: map[string]any{"error": "authentication required"}}, nil
	}
	siteURL := strings.TrimRight(o.engine.Cfg.SiteURL, "/")
	if siteURL == "" {
		siteURL = "http://localhost:8080"
	}
	mcpURL := siteURL + "/wp-json/gopress/v1/mcp"
	return &rest.Response{
		Status: 200,
		Data: map[string]any{
			"harnesses":    o.ListHarnesses(),
			"mcp_endpoint": mcpURL,
			"mcp_stdio": map[string]any{
				"command": "gopress-mcp",
				"args":    []string{"--url", mcpURL},
				"env": map[string]string{
					"GOPRESS_USER":         req.User.Login,
					"GOPRESS_APP_PASSWORD": "<your-wp-application-password>",
				},
			},
		},
	}, nil
}

func (o *Orchestrator) handleListSessionsHTTP(_ context.Context, req *rest.Request) (*rest.Response, error) {
	if req.User == nil {
		return &rest.Response{Status: 401, Data: map[string]any{"error": "authentication required"}}, nil
	}
	mode := Mode(strings.TrimSpace(req.Query["mode"]))
	return &rest.Response{
		Status: 200,
		Data:   o.sessions.ListForUser(req.User.ID, mode),
	}, nil
}

func (o *Orchestrator) handleDeleteSessionHTTP(_ context.Context, req *rest.Request) (*rest.Response, error) {
	if req.User == nil {
		return &rest.Response{Status: 401, Data: map[string]any{"error": "authentication required"}}, nil
	}
	if o.engine.Auth.VerifyNonce(req.Headers["x-wp-nonce"], "wp_rest", req.User.ID, "", time.Now()) == 0 {
		return &rest.Response{Status: 403, Data: map[string]any{"error": "invalid CSRF X-WP-Nonce"}}, nil
	}
	sid := req.Params["id"]
	deleted := o.sessions.Delete(sid, req.User.ID)
	_, _ = o.staging.Rollback(sid, "live")
	return &rest.Response{Status: 200, Data: map[string]any{"deleted": deleted, "session_id": sid}}, nil
}

func (o *Orchestrator) handleStagingRollbackHTTP(_ context.Context, req *rest.Request) (*rest.Response, error) {
	if errResp := o.requireModeAuth(req, ModeDeveloper, true); errResp != nil {
		return errResp, nil
	}
	sid := strField(req.Body, "session_id")
	if sid == "" {
		sid = "default"
	}
	cp := strField(req.Body, "checkpoint")
	res, err := o.staging.Rollback(sid, cp)
	if err != nil {
		return &rest.Response{Status: 400, Data: map[string]any{"error": err.Error()}}, nil
	}
	o.logAudit(req.User, ModeDeveloper, "workspace_rollback", "ok", fmt.Sprintf("Rolled back staging session %s to %v", sid, res["restored_to"]))
	return &rest.Response{Status: 200, Data: res}, nil
}

// RunChat executes a user turn in the requested Mode using the unified streaming harness engine.
func (o *Orchestrator) RunChat(ctx context.Context, user *auth.User, mode Mode, userPrompt string, uiCtx map[string]any) (*ChatResult, error) {
	return o.RunChatStream(ctx, user, mode, userPrompt, uiCtx, nil)
}

// ResolveApproval approves or rejects a HITL-gated action (enforcing owner user ID).
func (o *Orchestrator) ResolveApproval(ctx context.Context, user *auth.User, approvalID string, approve bool) (map[string]any, error) {
	o.mu.Lock()
	ap, ok := o.approvals[approvalID]
	if ok {
		if ap.UserID != user.ID {
			o.mu.Unlock()
			return nil, fmt.Errorf("approval belongs to another user")
		}
		delete(o.approvals, approvalID)
	}
	o.mu.Unlock()
	if !ok {
		return nil, fmt.Errorf("approval %q not found or already resolved", approvalID)
	}
	if !approve {
		o.logAudit(user, ap.Mode, ap.Tool, "rejected", "User rejected: "+ap.Title)
		return map[string]any{"status": "rejected", "id": approvalID, "summary": "Rejected: " + ap.Title}, nil
	}

	// Execute approved mutating tool
	result, err := o.executeApprovedMutation(ctx, user, ap)
	if err != nil {
		o.logAudit(user, ap.Mode, ap.Tool, "error", err.Error())
		return nil, err
	}
	o.logAudit(user, ap.Mode, ap.Tool, "approved_and_executed", ap.Title)
	return map[string]any{"status": "executed", "id": approvalID, "summary": "Applied: " + ap.Title, "result": result}, nil
}

func (o *Orchestrator) resolveProvider(ctx context.Context) (Provider, string) {
	if o.overrideProvider != nil {
		return o.overrideProvider, "mock/test"
	}

	provHint := strings.ToLower(strings.TrimSpace(o.engine.Options.GetString(ctx, "gopress_ai_provider", os.Getenv("GOPRESS_AI_PROVIDER"))))
	apiKey := strings.TrimSpace(o.engine.Options.GetString(ctx, "gopress_ai_api_key", ""))
	baseURL := strings.TrimSpace(o.engine.Options.GetString(ctx, "gopress_ai_base_url", os.Getenv("OPENAI_BASE_URL")))
	model := strings.TrimSpace(o.engine.Options.GetString(ctx, "gopress_ai_model", os.Getenv("OPENAI_MODEL")))

	// Auto-detect provider from explicit setting, key prefix, baseURL, or provider env vars
	if provHint == "" {
		switch {
		case strings.Contains(strings.ToLower(baseURL), "anthropic.com") || strings.HasPrefix(apiKey, "sk-ant-"):
			provHint = "anthropic"
		case strings.Contains(strings.ToLower(baseURL), "generativelanguage.googleapis.com") || strings.HasPrefix(strings.ToLower(model), "gemini"):
			provHint = "gemini"
		case apiKey == "" && os.Getenv("ANTHROPIC_API_KEY") != "":
			provHint = "anthropic"
		case apiKey == "" && (os.Getenv("GEMINI_API_KEY") != "" || os.Getenv("GOOGLE_API_KEY") != ""):
			provHint = "gemini"
		case strings.Contains(strings.ToLower(baseURL), "11434") || strings.EqualFold(os.Getenv("GOPRESS_AI_PROVIDER"), "ollama"):
			provHint = "ollama"
		}
	}

	switch provHint {
	case "anthropic":
		if apiKey == "" {
			apiKey = strings.TrimSpace(os.Getenv("ANTHROPIC_API_KEY"))
		}
		if apiKey == "" {
			return nil, "local-copilot (configure Anthropic/Gemini/OpenAI API key in Settings)"
		}
		if model == "" {
			model = strings.TrimSpace(os.Getenv("ANTHROPIC_MODEL"))
			if model == "" {
				model = "claude-sonnet-4-5"
			}
		}
		return NewAnthropicProvider(baseURL, apiKey, model), "anthropic/" + model

	case "gemini", "google":
		if apiKey == "" {
			apiKey = strings.TrimSpace(os.Getenv("GEMINI_API_KEY"))
			if apiKey == "" {
				apiKey = strings.TrimSpace(os.Getenv("GOOGLE_API_KEY"))
			}
		}
		if apiKey == "" {
			return nil, "local-copilot (configure Gemini/Anthropic/OpenAI API key in Settings)"
		}
		if model == "" {
			model = strings.TrimSpace(os.Getenv("GEMINI_MODEL"))
			if model == "" {
				model = "gemini-2.5-flash"
			}
		}
		return NewGeminiProvider(baseURL, apiKey, model), "gemini/" + model

	case "ollama":
		if baseURL == "" {
			baseURL = "http://127.0.0.1:11434/v1"
		}
		if model == "" {
			model = "qwen2.5-coder:14b"
		}
		return NewOpenAICompatProvider(baseURL, apiKey, model), "ollama/" + model
	}

	if apiKey == "" {
		apiKey = strings.TrimSpace(os.Getenv("OPENAI_API_KEY"))
	}
	if apiKey == "" {
		return nil, "local-copilot (set Anthropic/Gemini/OpenAI key in Settings or connect OpenCode ACP)"
	}
	if baseURL == "" {
		baseURL = "https://openrouter.ai/api/v1"
	}
	if model == "" {
		model = "openai/gpt-4o-mini"
	}
	return NewOpenAICompatProvider(baseURL, apiKey, model), model
}

func (o *Orchestrator) queueApproval(user *auth.User, mode Mode, tool, title, desc string, before, after any, args map[string]any) *PendingApproval {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	ap := &PendingApproval{
		ID:          "apr_" + hex.EncodeToString(b),
		UserID:      user.ID,
		Mode:        mode,
		Tool:        tool,
		Title:       title,
		Description: desc,
		Before:      before,
		After:       after,
		Args:        args,
		CreatedAt:   time.Now(),
	}
	o.mu.Lock()
	o.approvals[ap.ID] = ap
	o.mu.Unlock()
	o.logAudit(user, mode, tool, "pending_approval", title)
	return ap
}

func (o *Orchestrator) logAudit(user *auth.User, mode Mode, tool, outcome, summary string) {
	login := "anonymous"
	if user != nil {
		login = user.Login
	}
	entry := AuditEntry{
		Timestamp: time.Now(),
		UserLogin: login,
		Mode:      mode,
		Tool:      tool,
		Outcome:   outcome,
		Summary:   security.RedactSecrets(summary, o.engine.Cfg.SecretList()),
	}
	o.mu.Lock()
	o.audit = append(o.audit, entry)
	if len(o.audit) > 100 {
		o.audit = o.audit[len(o.audit)-100:]
	}
	o.mu.Unlock()
}

func strField(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	return fmt.Sprint(v)
}

func int64Field(m map[string]any, key string) int64 {
	if m == nil {
		return 0
	}
	v, ok := m[key]
	if !ok || v == nil {
		return 0
	}
	switch x := v.(type) {
	case float64:
		return int64(x)
	case int64:
		return x
	case int:
		return int64(x)
	default:
		n, _ := strconv.ParseInt(fmt.Sprint(v), 10, 64)
		return n
	}
}
