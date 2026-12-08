package agent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gopress/gopress/internal/auth"
	"github.com/gopress/gopress/internal/content"
	"github.com/gopress/gopress/internal/importer"
	"github.com/gopress/gopress/internal/lifecycle"
	"github.com/gopress/gopress/internal/media"
	"github.com/gopress/gopress/internal/query"
	"github.com/gopress/gopress/internal/rest"
	"github.com/gopress/gopress/internal/security"
)

// Mode identifies one of the 3 strictly isolated GoPress AI Agent modes.
type Mode string

const (
	ModeImporter Mode = "importer"
	ModeEditor   Mode = "editor"
	ModeAdmin    Mode = "admin"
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
	Reply     string            `json:"reply"`
	Provider  string            `json:"provider"`
	ToolsUsed []ToolTrace       `json:"tools_used"`
	Approvals []PendingApproval `json:"approvals,omitempty"`
}

// Orchestrator enforces mode-scoped RBAC, tool isolation, HITL approvals, and audit logging.
type Orchestrator struct {
	engine           *lifecycle.Engine
	mediaSvc         *media.Service
	vault            *importer.Vault
	overrideProvider Provider // Used in tests to inject a deterministic mock LLM

	mu          sync.RWMutex
	approvals   map[string]*PendingApproval
	inventories map[string]*importer.SiteInventory
	audit       []AuditEntry
}

// NewOrchestrator creates the 3-Mode AI Agent orchestrator.
func NewOrchestrator(eng *lifecycle.Engine, mediaSvc *media.Service) *Orchestrator {
	return &Orchestrator{
		engine:      eng,
		mediaSvc:    mediaSvc,
		vault:       importer.NewVault(30 * time.Minute),
		approvals:   make(map[string]*PendingApproval),
		inventories: make(map[string]*importer.SiteInventory),
	}
}

// SetProvider overrides the LLM provider (used for deterministic unit & security tests).
func (o *Orchestrator) SetProvider(p Provider) {
	o.overrideProvider = p
}

// RegisterREST mounts /wp-json/gopress/v1/agent/* endpoints on WP_REST_Server.
func (o *Orchestrator) RegisterREST(srv *rest.Server) {
	_ = srv.RegisterRoute("gopress/v1", "/agent/chat", []string{"POST"}, o.handleChatHTTP)
	_ = srv.RegisterRoute("gopress/v1", "/agent/approve", []string{"POST"}, o.handleApproveHTTP)
	_ = srv.RegisterRoute("gopress/v1", "/agent/import/session", []string{"POST"}, o.handleCreateImportSession)
	_ = srv.RegisterRoute("gopress/v1", "/agent/audit", []string{"GET"}, o.handleAuditHTTP)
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
	case ModeAdmin, ModeImporter:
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

// RunChat executes a single user turn in the requested Mode with strict server-side tool allowlisting.
func (o *Orchestrator) RunChat(ctx context.Context, user *auth.User, mode Mode, userPrompt string, uiCtx map[string]any) (*ChatResult, error) {
	tools := o.toolsForMode(mode)
	allowedNames := make(map[string]bool, len(tools))
	for _, t := range tools {
		allowedNames[t.Function.Name] = true
	}

	prov, provLabel := o.resolveProvider(ctx)
	res := &ChatResult{Mode: mode, Provider: provLabel}

	// If no API key is configured, run the deterministic built-in tool copilot so users can test every workflow immediately!
	if prov == nil {
		return o.runBuiltinDemoTurn(ctx, user, mode, userPrompt, uiCtx)
	}

	sysPrompt := o.systemPromptForMode(mode, uiCtx)
	msgs := []Message{
		{Role: "system", Content: sysPrompt},
		{Role: "user", Content: userPrompt},
	}

	// Up to 4 tool-calling rounds
	for step := 0; step < 4; step++ {
		comp, err := prov.Complete(ctx, msgs, tools)
		if err != nil {
			return nil, err
		}
		if len(comp.ToolCalls) == 0 {
			res.Reply = security.RedactSecrets(comp.Content, o.engine.Cfg.SecretList())
			return res, nil
		}

		msgs = append(msgs, Message{Role: "assistant", Content: comp.Content, ToolCalls: comp.ToolCalls})
		for _, tc := range comp.ToolCalls {
			toolName := tc.Function.Name
			// CRITICAL SECURITY CHECK: Server-side mode tool boundary (immune to prompt injection!)
			if !allowedNames[toolName] {
				o.logAudit(user, mode, toolName, "blocked", "Tool not permitted in "+string(mode)+" mode")
				res.ToolsUsed = append(res.ToolsUsed, ToolTrace{
					Tool:    toolName,
					Status:  "blocked",
					Summary: fmt.Sprintf("Blocked: tool %q is not permitted in %s mode", toolName, mode),
				})
				msgs = append(msgs, Message{
					Role:       "tool",
					ToolCallID: tc.ID,
					Name:       toolName,
					Content:    `{"error":"permission_denied: tool is outside current mode allowlist"}`,
				})
				continue
			}

			var args map[string]any
			_ = json.Unmarshal([]byte(tc.Function.Arguments), &args)
			if args == nil {
				args = map[string]any{}
			}
			trace, approval, toolOut := o.executeTool(ctx, user, mode, toolName, args)
			res.ToolsUsed = append(res.ToolsUsed, trace)
			if approval != nil {
				res.Approvals = append(res.Approvals, *approval)
			}
			outBytes, _ := json.Marshal(toolOut)
			msgs = append(msgs, Message{
				Role:       "tool",
				ToolCallID: tc.ID,
				Name:       toolName,
				Content:    security.RedactSecrets(string(outBytes), o.engine.Cfg.SecretList()),
			})
		}
	}

	if res.Reply == "" {
		res.Reply = "Completed tool execution. Review any pending confirmation cards below."
	}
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

func (o *Orchestrator) toolsForMode(mode Mode) []ToolDef {
	fn := func(name, desc string, props map[string]any, req []string) ToolDef {
		return ToolDef{
			Type: "function",
			Function: ToolFunctionDef{
				Name:        name,
				Description: desc,
				Parameters: map[string]any{
					"type":       "object",
					"properties": props,
					"required":   req,
				},
			},
		}
	}

	switch mode {
	case ModeImporter:
		return []ToolDef{
			fn("importer_inspect_remote", "Connect read-only via vaulted job_id (SFTP/FTP/local + optional remote DB) to inventory themes, plugins, and posts.",
				map[string]any{"job_id": map[string]any{"type": "string"}}, []string{"job_id"}),
			fn("importer_sync_staging", "Download active theme and plugins safely into an isolated staging folder for transpilation.",
				map[string]any{"job_id": map[string]any{"type": "string"}}, []string{"job_id"}),
			fn("importer_inspect_report", "Inspect the latest transpiler compatibility X-Ray report.", map[string]any{}, nil),
		}
	case ModeEditor:
		return []ToolDef{
			fn("editor_get_post", "Read a post or page by ID including Gutenberg content and ACF custom fields.",
				map[string]any{"post_id": map[string]any{"type": "integer"}}, []string{"post_id"}),
			fn("editor_search_posts", "Search existing posts/pages on this site for internal links or tone matching.",
				map[string]any{"query": map[string]any{"type": "string"}}, nil),
			fn("editor_propose_edit", "Propose updated title, Gutenberg block content, or ACF metadata as an Accept/Reject draft card.",
				map[string]any{
					"post_id":          map[string]any{"type": "integer"},
					"title":            map[string]any{"type": "string"},
					"content":          map[string]any{"type": "string"},
					"article_subtitle": map[string]any{"type": "string"},
					"reading_minutes":  map[string]any{"type": "string"},
				}, []string{"post_id"}),
		}
	case ModeAdmin:
		return []ToolDef{
			fn("admin_site_health", "Inspect GoPress site health, DB counts, SliceVM isolate telemetry, active theme/plugins, and recent traces.", map[string]any{}, nil),
			fn("admin_transpiler_xray", "Read transpiler compatibility metrics (clean files, unsupported nodes, top API calls).", map[string]any{}, nil),
			fn("admin_toggle_plugin", "Propose activating or deactivating a WordPress plugin (requires human approval).",
				map[string]any{"file": map[string]any{"type": "string"}, "active": map[string]any{"type": "boolean"}}, []string{"file", "active"}),
			fn("admin_update_setting", "Propose updating a WordPress general option like blogname or blogdescription (requires human approval).",
				map[string]any{"name": map[string]any{"type": "string"}, "value": map[string]any{"type": "string"}}, []string{"name", "value"}),
		}
	}
	return nil
}

func (o *Orchestrator) executeTool(ctx context.Context, user *auth.User, mode Mode, name string, args map[string]any) (ToolTrace, *PendingApproval, any) {
	switch name {
	case "importer_inspect_remote":
		jobID := strField(args, "job_id")
		creds, err := o.vault.Get(jobID)
		if err != nil {
			return ToolTrace{Tool: name, Status: "error", Summary: err.Error()}, nil, map[string]any{"error": err.Error()}
		}
		inv, err := importer.Inspect(ctx, jobID, creds)
		if err != nil {
			return ToolTrace{Tool: name, Status: "error", Summary: err.Error()}, nil, map[string]any{"error": err.Error()}
		}
		o.mu.Lock()
		o.inventories[jobID] = inv
		o.mu.Unlock()
		o.logAudit(user, mode, name, "ok", fmt.Sprintf("Inspected %s (%d themes, %d plugins)", creds.Protocol, len(inv.ThemesFound), len(inv.PluginsFound)))
		return ToolTrace{Tool: name, Status: "ok", Summary: fmt.Sprintf("Found %d themes, %d plugins, active=%s", len(inv.ThemesFound), len(inv.PluginsFound), inv.ActiveTheme), Data: inv}, nil, inv

	case "importer_sync_staging":
		jobID := strField(args, "job_id")
		creds, err := o.vault.Get(jobID)
		if err != nil {
			return ToolTrace{Tool: name, Status: "error", Summary: err.Error()}, nil, map[string]any{"error": err.Error()}
		}
		o.mu.RLock()
		inv := o.inventories[jobID]
		o.mu.RUnlock()
		if inv == nil {
			inv, err = importer.Inspect(ctx, jobID, creds)
			if err != nil {
				return ToolTrace{Tool: name, Status: "error", Summary: err.Error()}, nil, map[string]any{"error": err.Error()}
			}
		}
		res, err := importer.SyncToStaging(ctx, jobID, creds, inv, filepath.Join("bundles", "imports"))
		if err != nil {
			return ToolTrace{Tool: name, Status: "error", Summary: err.Error()}, nil, map[string]any{"error": err.Error()}
		}
		o.logAudit(user, mode, name, "ok", fmt.Sprintf("Synced %d files into staging %s", res.FilesDownloaded, res.StagingDir))
		return ToolTrace{Tool: name, Status: "ok", Summary: fmt.Sprintf("Downloaded %d files into isolated staging", res.FilesDownloaded), Data: res}, nil, res

	case "importer_inspect_report", "admin_transpiler_xray":
		raw, err := os.ReadFile(filepath.Join(o.engine.Cfg.BundleDir, "report.json"))
		if err != nil {
			return ToolTrace{Tool: name, Status: "error", Summary: "No report.json found"}, nil, map[string]any{"error": "no report"}
		}
		var rep map[string]any
		_ = json.Unmarshal(raw, &rep)
		summary := map[string]any{
			"total_files":             rep["total_files"],
			"clean_files":             rep["clean_files"],
			"files_with_parse_errors": rep["files_with_parse_errors"],
			"unsupported_node_counts": rep["unsupported_node_counts"],
		}
		o.logAudit(user, mode, name, "ok", "Inspected transpiler report")
		return ToolTrace{Tool: name, Status: "ok", Summary: fmt.Sprintf("Transpiled %v/%v PHP files cleanly", summary["clean_files"], summary["total_files"]), Data: summary}, nil, summary

	case "editor_get_post":
		id := int64Field(args, "post_id")
		p, err := o.engine.Repo.GetPost(ctx, id)
		if err != nil || p == nil {
			return ToolTrace{Tool: name, Status: "error", Summary: "Post not found"}, nil, map[string]any{"error": "not found"}
		}
		sub, _ := o.engine.Repo.GetPostMeta(ctx, id, "article_subtitle", true)
		mins, _ := o.engine.Repo.GetPostMeta(ctx, id, "reading_minutes", true)
		data := map[string]any{"id": p.ID, "title": p.PostTitle, "content": p.PostContent, "status": p.PostStatus, "article_subtitle": sub, "reading_minutes": mins}
		return ToolTrace{Tool: name, Status: "ok", Summary: fmt.Sprintf("Loaded post #%d (%s)", p.ID, p.PostTitle), Data: data}, nil, data

	case "editor_search_posts":
		qStr := strField(args, "query")
		q, _ := o.engine.Repo.Execute(ctx, query.QueryArgs{PostType: []string{"post", "page"}, PostStatus: []string{"publish", "draft"}, Search: qStr, PostsPerPage: 10}, nil, false)
		var items []map[string]any
		for _, p := range q.Posts {
			items = append(items, map[string]any{"id": p.ID, "title": p.PostTitle, "slug": p.PostName, "type": p.PostType, "status": p.PostStatus})
		}
		return ToolTrace{Tool: name, Status: "ok", Summary: fmt.Sprintf("Found %d matching posts/pages", len(items)), Data: items}, nil, items

	case "editor_propose_edit":
		id := int64Field(args, "post_id")
		cur, _ := o.engine.Repo.GetPost(ctx, id)
		before := map[string]any{}
		if cur != nil {
			before["title"] = cur.PostTitle
			before["content_len"] = len(cur.PostContent)
		}
		ap := o.queueApproval(user, mode, name, fmt.Sprintf("Apply Editor Draft to Post #%d", id), "Review proposed content and ACF metadata updates before saving a new revision.", before, args, args)
		return ToolTrace{Tool: name, Status: "pending_approval", Summary: "Draft edit queued for Accept/Reject"}, ap, map[string]any{"pending_approval_id": ap.ID}

	case "admin_site_health":
		theme, _ := o.engine.ActiveTheme()
		var rt map[string]any
		if o.engine.Runtime != nil {
			rt = o.engine.Runtime.Stats()
		}
		health := map[string]any{
			"db_driver":       o.engine.WPDB.Driver(),
			"active_theme":    theme,
			"active_plugins":  o.engine.ActivePlugins(),
			"shortcodes":      o.engine.Shortcodes.Tags(),
			"rest_namespaces": o.engine.REST.Namespaces(),
			"slicevm":         rt,
			"recent_traces":   len(o.engine.RecentTraces()),
		}
		o.logAudit(user, mode, name, "ok", "Inspected site health & SliceVM sandbox")
		return ToolTrace{Tool: name, Status: "ok", Summary: fmt.Sprintf("Healthy: theme=%s, %d plugins, %d shortcodes", theme, len(o.engine.ActivePlugins()), len(o.engine.Shortcodes.Tags())), Data: health}, nil, health

	case "admin_toggle_plugin":
		file := strField(args, "file")
		active, _ := args["active"].(bool)
		verb := "Deactivate"
		if active {
			verb = "Activate"
		}
		ap := o.queueApproval(user, mode, name, fmt.Sprintf("%s Plugin %s", verb, file), "Updates wp_options.active_plugins safely.", map[string]any{"active_plugins": o.engine.ActivePlugins()}, map[string]any{"file": file, "active": active}, args)
		return ToolTrace{Tool: name, Status: "pending_approval", Summary: "Awaiting admin confirmation"}, ap, map[string]any{"pending_approval_id": ap.ID}

	case "admin_update_setting":
		optName := strField(args, "name")
		optVal := strField(args, "value")
		oldVal := o.engine.Options.GetString(ctx, optName, "")
		ap := o.queueApproval(user, mode, name, fmt.Sprintf("Update Setting %q", optName), "Modifies wp_options in the WordPress database.", map[string]any{optName: oldVal}, map[string]any{optName: optVal}, args)
		return ToolTrace{Tool: name, Status: "pending_approval", Summary: "Awaiting admin confirmation"}, ap, map[string]any{"pending_approval_id": ap.ID}
	}
	return ToolTrace{Tool: name, Status: "error", Summary: "Unknown tool"}, nil, map[string]any{"error": "unknown tool"}
}

func (o *Orchestrator) executeApprovedMutation(ctx context.Context, user *auth.User, ap *PendingApproval) (any, error) {
	switch ap.Tool {
	case "admin_update_setting":
		name := content.SanitizeTextField(strField(ap.Args, "name"))
		val := content.SanitizeTextField(strField(ap.Args, "value"))
		if name != "blogname" && name != "blogdescription" && name != "posts_per_page" {
			return nil, fmt.Errorf("setting %q is not in agent-editable allowlist", name)
		}
		if err := o.engine.Options.Update(ctx, name, val); err != nil {
			return nil, err
		}
		return map[string]any{"updated": name, "value": val}, nil

	case "admin_toggle_plugin":
		file := strField(ap.Args, "file")
		active, _ := ap.Args["active"].(bool)
		cur := o.engine.ActivePlugins()
		var next []string
		found := false
		for _, p := range cur {
			if p == file {
				found = true
				if !active {
					continue
				}
			}
			next = append(next, p)
		}
		if active && !found && file != "" {
			next = append(next, file)
		}
		sort.Strings(next)
		if err := o.engine.Options.Update(ctx, "active_plugins", next); err != nil {
			return nil, err
		}
		o.engine.ReloadSiteState(ctx)
		return map[string]any{"active_plugins": next}, nil

	case "editor_propose_edit":
		id := int64Field(ap.Args, "post_id")
		updates := map[string]any{"post_modified": time.Now().UTC().Format("2006-01-02 15:04:05")}
		if t := strField(ap.Args, "title"); t != "" {
			updates["post_title"] = content.SanitizeTextField(t)
		}
		if c := strField(ap.Args, "content"); c != "" {
			updates["post_content"] = c
		}
		if len(updates) > 1 {
			if _, err := o.engine.WPDB.Update(ctx, o.engine.WPDB.MustTable("posts"), updates, map[string]any{"ID": id}); err != nil {
				return nil, err
			}
		}
		if sub := strField(ap.Args, "article_subtitle"); sub != "" {
			_ = o.engine.Repo.UpdatePostMeta(ctx, id, "article_subtitle", sub)
		}
		if mins := strField(ap.Args, "reading_minutes"); mins != "" {
			_ = o.engine.Repo.UpdatePostMeta(ctx, id, "reading_minutes", mins)
		}
		_ = user
		return map[string]any{"post_id": id, "saved": true}, nil
	}
	return nil, fmt.Errorf("unsupported approved mutation: %s", ap.Tool)
}

func (o *Orchestrator) runBuiltinDemoTurn(ctx context.Context, user *auth.User, mode Mode, prompt string, uiCtx map[string]any) (*ChatResult, error) {
	res := &ChatResult{Mode: mode, Provider: "local-copilot (configure OpenAI/OpenRouter API key in Settings for full LLM)"}
	low := strings.ToLower(prompt)

	switch mode {
	case ModeImporter:
		jobID := strField(uiCtx, "job_id")
		if jobID != "" {
			tr, _, data := o.executeTool(ctx, user, mode, "importer_inspect_remote", map[string]any{"job_id": jobID})
			res.ToolsUsed = append(res.ToolsUsed, tr)
			if strings.Contains(low, "sync") || strings.Contains(low, "import") {
				tr2, _, _ := o.executeTool(ctx, user, mode, "importer_sync_staging", map[string]any{"job_id": jobID})
				res.ToolsUsed = append(res.ToolsUsed, tr2)
			}
			b, _ := json.MarshalIndent(data, "", "  ")
			res.Reply = fmt.Sprintf("Connected to session `%s` via ephemeral credential vault and inventoried the WordPress site:\n```json\n%s\n```\nAdd an OpenAI or OpenRouter API key in **Settings** to enable autonomous PHP gap analysis & custom adapter synthesis.", jobID, string(b))
			return res, nil
		}
		tr, _, _ := o.executeTool(ctx, user, mode, "importer_inspect_report", map[string]any{})
		res.ToolsUsed = append(res.ToolsUsed, tr)
		res.Reply = "Enter your remote **SFTP/FTP + Database** (or Local WordPress path) details in the Importer form to create an ephemeral session, then click **Inspect & Port**. Current local transpiler status: " + tr.Summary
		return res, nil

	case ModeEditor:
		postID := int64Field(uiCtx, "post_id")
		if postID > 0 {
			tr, _, _ := o.executeTool(ctx, user, mode, "editor_get_post", map[string]any{"post_id": postID})
			res.ToolsUsed = append(res.ToolsUsed, tr)
			tr2, ap, _ := o.executeTool(ctx, user, mode, "editor_propose_edit", map[string]any{
				"post_id":          postID,
				"article_subtitle": "Refined by GoPress Editor Copilot",
				"reading_minutes":  "4",
			})
			res.ToolsUsed = append(res.ToolsUsed, tr2)
			if ap != nil {
				res.Approvals = append(res.Approvals, *ap)
			}
			res.Reply = fmt.Sprintf("I inspected Post #%d and prepared a suggested ACF metadata update below (Accept or Reject). Configure your OpenAI / OpenRouter API key in **Settings** for full GPT/Claude/Gemini block drafting.", postID)
			return res, nil
		}
		tr, _, _ := o.executeTool(ctx, user, mode, "editor_search_posts", map[string]any{"query": ""})
		res.ToolsUsed = append(res.ToolsUsed, tr)
		res.Reply = "Editor Mode is active (strictly scoped to `edit_posts`—no access to plugins, settings, or FTP). Open any post in the Content workspace to draft blocks, suggest ACF fields, or audit SEO."
		return res, nil

	default: // ModeAdmin
		tr1, _, _ := o.executeTool(ctx, user, mode, "admin_site_health", map[string]any{})
		tr2, _, _ := o.executeTool(ctx, user, mode, "admin_transpiler_xray", map[string]any{})
		res.ToolsUsed = append(res.ToolsUsed, tr1, tr2)
		if strings.Contains(low, "title") || strings.Contains(low, "blogname") {
			tr3, ap, _ := o.executeTool(ctx, user, mode, "admin_update_setting", map[string]any{"name": "blogname", "value": "GoPress 2026 Showcase"})
			res.ToolsUsed = append(res.ToolsUsed, tr3)
			if ap != nil {
				res.Approvals = append(res.Approvals, *ap)
			}
		}
		res.Reply = fmt.Sprintf("**Site Health:** %s\n**Transpiler X-Ray:** %s\n\nAll mutating operations require your explicit approval card below. Configure an OpenAI / OpenRouter key in **Settings** for natural-language operations.", tr1.Summary, tr2.Summary)
		return res, nil
	}
}

func (o *Orchestrator) systemPromptForMode(mode Mode, uiCtx map[string]any) string {
	ctxBytes, _ := json.Marshal(uiCtx)
	switch mode {
	case ModeImporter:
		return "You are the GoPress Site Importer Agent (Mode 1). Help the user import remote WordPress sites via SFTP/FTP + DB, transpile themes & plugins into SliceVM .cas bundles, and verify parity. Never ask the user to paste passwords into chat; always use the vaulted job_id. Context: " + string(ctxBytes)
	case ModeEditor:
		return "You are the GoPress Editorial Copilot (Mode 2). Help draft clean WordPress Gutenberg blocks, refine copy, suggest ACF custom fields, and link internal posts. Use editor_propose_edit for changes so the user can Accept/Reject. Context: " + string(ctxBytes)
	default:
		return "You are the GoPress Admin Operations Copilot (Mode 3). Inspect site health, SliceVM telemetry, transpiler reports, and propose safe plugin/theme/setting changes (all mutations go through HITL approval). Context: " + string(ctxBytes)
	}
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
