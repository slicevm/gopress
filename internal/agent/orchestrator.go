package agent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gopress/gopress/internal/auth"
	"github.com/gopress/gopress/internal/importer"
	"github.com/gopress/gopress/internal/lifecycle"
	"github.com/gopress/gopress/internal/media"
	"github.com/gopress/gopress/internal/rest"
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
	Status  string `json:"status"` // "ok", "pending_approval", "blocked", "error"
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

// ChatResult is returned by POST /wp-json/gopress/v1/agent/chat.
type ChatResult struct {
	Mode      Mode              `json:"mode"`
	SessionID string            `json:"session_id,omitempty"`
	Reply     string            `json:"reply"`
	Provider  string            `json:"provider"`
	ToolsUsed []ToolTrace       `json:"tools_used"`
	Approvals []PendingApproval `json:"approvals,omitempty"`
}

// Orchestrator enforces mode-scoped RBAC, tool isolation, HITL approvals, multi-turn sessions, hooks, and audit logging.
type Orchestrator struct {
	engine           *lifecycle.Engine
	mediaSvc         *media.Service
	vault            *importer.Vault
	sessions         *SessionStore
	overrideProvider Provider // Used in tests to inject a deterministic mock LLM

	mu          sync.RWMutex
	hooks       []ToolHook
	approvals   map[string]*PendingApproval
	inventories map[string]*importer.SiteInventory
	audit       []AuditEntry
}

// NewOrchestrator creates the 4-Mode AI Agent orchestrator with stateful session compaction & MCP support.
func NewOrchestrator(eng *lifecycle.Engine, mediaSvc *media.Service) *Orchestrator {
	return &Orchestrator{
		engine:      eng,
		mediaSvc:    mediaSvc,
		vault:       importer.NewVault(30 * time.Minute),
		sessions:    NewSessionStore(28),
		approvals:   make(map[string]*PendingApproval),
		inventories: make(map[string]*importer.SiteInventory),
	}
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
	_ = srv.RegisterRoute("gopress/v1", "/agent/approve", []string{"POST"}, o.handleApproveHTTP)
	_ = srv.RegisterRoute("gopress/v1", "/agent/import/session", []string{"POST"}, o.handleCreateImportSession)
	_ = srv.RegisterRoute("gopress/v1", "/agent/audit", []string{"GET"}, o.handleAuditHTTP)
	_ = srv.RegisterRoute("gopress/v1", "/agent/skills", []string{"GET"}, o.handleSkillsHTTP)
	_ = srv.RegisterRoute("gopress/v1", "/agent/sessions/(?P<id>[a-zA-Z0-9_-]+)", []string{"DELETE"}, o.handleDeleteSessionHTTP)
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

func (o *Orchestrator) handleDeleteSessionHTTP(_ context.Context, req *rest.Request) (*rest.Response, error) {
	if req.User == nil {
		return &rest.Response{Status: 401, Data: map[string]any{"error": "authentication required"}}, nil
	}
	if o.engine.Auth.VerifyNonce(req.Headers["x-wp-nonce"], "wp_rest", req.User.ID, "", time.Now()) == 0 {
		return &rest.Response{Status: 403, Data: map[string]any{"error": "invalid CSRF X-WP-Nonce"}}, nil
	}
	sid := req.Params["id"]
	deleted := o.sessions.Delete(sid, req.User.ID)
	return &rest.Response{Status: 200, Data: map[string]any{"deleted": deleted, "session_id": sid}}, nil
}

// RunChat executes a user turn in the requested Mode with strict server-side tool allowlisting,
// multi-turn session compaction, PreToolUse/PostToolUse hooks, and doom-loop protection.
func (o *Orchestrator) RunChat(ctx context.Context, user *auth.User, mode Mode, userPrompt string, uiCtx map[string]any) (*ChatResult, error) {
	tools := o.toolsForMode(mode)
	allowedNames := make(map[string]bool, len(tools))
	for _, t := range tools {
		allowedNames[t.Function.Name] = true
	}

	sess := o.sessions.GetOrCreate(strField(uiCtx, "session_id"), user.ID, mode)
	prov, provLabel := o.resolveProvider(ctx)
	res := &ChatResult{Mode: mode, SessionID: sess.ID, Provider: provLabel}

	// If no API key is configured, run the deterministic built-in tool copilot so users can test every workflow immediately!
	if prov == nil {
		demoRes, err := o.runBuiltinDemoTurn(ctx, user, mode, userPrompt, uiCtx)
		if err != nil {
			return nil, err
		}
		demoRes.SessionID = sess.ID
		o.sessions.AppendAndCompact(sess,
			Message{Role: "user", Content: userPrompt},
			Message{Role: "assistant", Content: demoRes.Reply},
		)
		return demoRes, nil
	}

	sysPrompt := o.systemPromptForMode(mode, uiCtx)
	msgs := make([]Message, 0, len(sess.Messages)+2)
	msgs = append(msgs, Message{Role: "system", Content: sysPrompt})
	msgs = append(msgs, sess.Messages...)
	userMsg := Message{Role: "user", Content: userPrompt}
	msgs = append(msgs, userMsg)
	turnMsgs := []Message{userMsg}

	o.mu.RLock()
	hooks := append([]ToolHook{}, o.hooks...)
	o.mu.RUnlock()

	var loopDetector DoomLoopDetector
	maxSteps := 12

	for step := 0; step < maxSteps; step++ {
		comp, err := prov.Complete(ctx, msgs, tools)
		if err != nil {
			return nil, err
		}
		if len(comp.ToolCalls) == 0 {
			res.Reply = security.RedactSecrets(comp.Content, o.engine.Cfg.SecretList())
			turnMsgs = append(turnMsgs, Message{Role: "assistant", Content: res.Reply})
			o.sessions.AppendAndCompact(sess, turnMsgs...)
			return res, nil
		}

		assistantMsg := Message{Role: "assistant", Content: comp.Content, ToolCalls: comp.ToolCalls}
		msgs = append(msgs, assistantMsg)
		turnMsgs = append(turnMsgs, assistantMsg)

		for _, tc := range comp.ToolCalls {
			toolName := tc.Function.Name
			// CRITICAL SECURITY CHECK: Server-side mode tool boundary (immune to prompt injection!)
			if !allowedNames[toolName] {
				o.logAudit(user, mode, toolName, "blocked", "Tool not permitted in "+string(mode)+" mode")
				trace := ToolTrace{
					Tool:    toolName,
					Status:  "blocked",
					Summary: fmt.Sprintf("Blocked: tool %q is not permitted in %s mode", toolName, mode),
				}
				res.ToolsUsed = append(res.ToolsUsed, trace)
				tMsg := Message{
					Role:       "tool",
					ToolCallID: tc.ID,
					Name:       toolName,
					Content:    `{"error":"permission_denied: tool is outside current mode allowlist"}`,
				}
				msgs = append(msgs, tMsg)
				turnMsgs = append(turnMsgs, tMsg)
				continue
			}

			var args map[string]any
			_ = json.Unmarshal([]byte(tc.Function.Arguments), &args)
			if args == nil {
				args = map[string]any{}
			}

			// Run PreToolUse hooks
			var hookErr error
			for _, h := range hooks {
				if err := h.PreToolUse(ctx, mode, toolName, args); err != nil {
					hookErr = err
					break
				}
			}

			var trace ToolTrace
			var approval *PendingApproval
			var toolOut any
			if hookErr != nil {
				o.logAudit(user, mode, toolName, "blocked", "PreToolUse hook blocked: "+hookErr.Error())
				trace = ToolTrace{Tool: toolName, Status: "blocked", Summary: hookErr.Error()}
				toolOut = map[string]any{"error": "hook_blocked: " + hookErr.Error()}
			} else {
				trace, approval, toolOut = o.executeTool(ctx, user, mode, toolName, args)
			}

			// Run PostToolUse hooks
			for _, h := range hooks {
				h.PostToolUse(ctx, mode, toolName, trace)
			}

			res.ToolsUsed = append(res.ToolsUsed, trace)
			if approval != nil {
				res.Approvals = append(res.Approvals, *approval)
			}
			outBytes, _ := json.Marshal(toolOut)
			outStr := security.RedactSecrets(string(outBytes), o.engine.Cfg.SecretList())

			if loopDetector.Record(toolName, tc.Function.Arguments, trace.Status) {
				outStr += "\n[HARNESS NOTICE] Identical failing tool call repeated consecutively. Stop repeating this call; inspect the exact file or architecture using fs_read_file, fs_list_tree, or site_read_skill before trying a different approach."
			}

			tMsg := Message{
				Role:       "tool",
				ToolCallID: tc.ID,
				Name:       toolName,
				Content:    outStr,
			}
			msgs = append(msgs, tMsg)
			turnMsgs = append(turnMsgs, tMsg)
		}
	}

	if res.Reply == "" {
		res.Reply = "Completed tool execution. Review any pending confirmation cards below."
	}
	turnMsgs = append(turnMsgs, Message{Role: "assistant", Content: res.Reply})
	o.sessions.AppendAndCompact(sess, turnMsgs...)
	return res, nil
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
		return map[string]any{"status": "rejected", "id": approvalID}, nil
	}

	// Execute approved mutating tool
	result, err := o.executeApprovedMutation(ctx, user, ap)
	if err != nil {
		o.logAudit(user, ap.Mode, ap.Tool, "error", err.Error())
		return nil, err
	}
	o.logAudit(user, ap.Mode, ap.Tool, "approved_and_executed", ap.Title)
	return map[string]any{"status": "executed", "id": approvalID, "result": result}, nil
}

func (o *Orchestrator) resolveProvider(ctx context.Context) (Provider, string) {
	if o.overrideProvider != nil {
		return o.overrideProvider, "mock/test"
	}
	apiKey := o.engine.Options.GetString(ctx, "gopress_ai_api_key", os.Getenv("OPENAI_API_KEY"))
	if apiKey == "" {
		return nil, "local-copilot (set OpenAI/OpenRouter API key in Settings for full LLM)"
	}
	baseURL := o.engine.Options.GetString(ctx, "gopress_ai_base_url", os.Getenv("OPENAI_BASE_URL"))
	if baseURL == "" {
		baseURL = "https://openrouter.ai/api/v1"
	}
	model := o.engine.Options.GetString(ctx, "gopress_ai_model", os.Getenv("OPENAI_MODEL"))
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
