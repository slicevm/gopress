package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gopress/gopress/internal/auth"
	"github.com/gopress/gopress/internal/security"
	"github.com/gopress/gopress/internal/version"
)

// HarnessInfo describes an available agent execution engine (Built-In Native Go or external ACP harness).
type HarnessInfo struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Kind        string   `json:"kind"` // "native" or "acp"
	Available   bool     `json:"available"`
	Command     string   `json:"command,omitempty"`
	Args        []string `json:"args,omitempty"`
	Description string   `json:"description"`
}

// ListHarnesses discovers the built-in Native Go Harness plus any battle-tested external ACP coding harnesses
// installed on the host machine (OpenCode ACP, Claude Code ACP, Codex CLI ACP, or custom GOPRESS_ACP_CMD).
func (o *Orchestrator) ListHarnesses() []HarnessInfo {
	out := []HarnessInfo{
		{
			ID:          "native",
			Name:        "GoPress Native Harness",
			Kind:        "native",
			Available:   true,
			Description: "Built-in multi-provider engine (Anthropic / Gemini / OpenAI / OpenRouter / Ollama) with staging workspace, SliceVM test runner, and HITL gates.",
		},
	}

	// Custom user-configured ACP command takes top priority if set
	if custom := strings.TrimSpace(os.Getenv("GOPRESS_ACP_CMD")); custom != "" {
		parts := strings.Fields(custom)
		if len(parts) > 0 {
			_, err := exec.LookPath(parts[0])
			out = append(out, HarnessInfo{
				ID:          "custom-acp",
				Name:        "Custom ACP Harness",
				Kind:        "acp",
				Available:   err == nil || filepath.IsAbs(parts[0]),
				Command:     parts[0],
				Args:        parts[1:],
				Description: "Custom Agent Client Protocol binary configured via GOPRESS_ACP_CMD.",
			})
		}
	}

	candidates := []struct {
		id   string
		name string
		bin  string
		args []string
		desc string
	}{
		{
			id:   "opencode",
			name: "OpenCode (ACP)",
			bin:  "opencode",
			args: []string{"acp"},
			desc: "Battle-tested open-source coding agent with LSP diagnostics, multi-provider routing, and native ACP + GoPress MCP integration.",
		},
		{
			id:   "claude-acp",
			name: "Claude Code (ACP)",
			bin:  "claude-code-acp",
			args: nil,
			desc: "Claude Code ACP adapter with auto-injected GoPress MCP server and bridged HITL permission gates.",
		},
		{
			id:   "codex-acp",
			name: "Codex CLI (ACP)",
			bin:  "codex-acp",
			args: nil,
			desc: "OpenAI Codex ACP adapter with auto-injected GoPress MCP server and bridged HITL permission gates.",
		},
	}

	for _, c := range candidates {
		path, err := exec.LookPath(c.bin)
		out = append(out, HarnessInfo{
			ID:          c.id,
			Name:        c.name,
			Kind:        "acp",
			Available:   err == nil && path != "",
			Command:     path,
			Args:        c.args,
			Description: c.desc,
		})
	}
	return out
}

// ACPClient implements a lightweight, zero-dependency Agent Client Protocol (ACP) JSON-RPC 2.0 host
// over stdio pipes, enabling GoPress to drive OpenCode (`opencode acp`), Claude Code ACP, Codex ACP,
// or any compliant ACP coding agent inside a jailed workspace with GoPress MCP auto-injection.
type ACPClient struct {
	cmd       *exec.Cmd
	stdin     io.WriteCloser
	stdout    *bufio.Scanner
	writeMu   sync.Mutex
	nextID    atomic.Int64
	pendingMu sync.Mutex
	pending   map[int64]chan acpRPCMessage
}

type acpRPCMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

// ACPPermissionHandler decides how to respond to an ACP `session/request_permission` prompt.
type ACPPermissionHandler func(req map[string]any) (optionID string)

// ACPUpdateHandler receives streaming ACP `session/update` notifications.
type ACPUpdateHandler func(update map[string]any)

// StartACPClient spawns an ACP agent process in workDir and starts its JSON-RPC read loop.
func StartACPClient(ctx context.Context, command string, args []string, workDir string, env []string) (*ACPClient, error) {
	cmd := exec.CommandContext(ctx, command, args...)
	if workDir != "" {
		_ = os.MkdirAll(workDir, 0o755)
		cmd.Dir = workDir
	}
	cmd.Env = append(os.Environ(), env...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("acp stdin pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("acp stdout pipe: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("acp start %q: %w", command, err)
	}
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 64*1024), 8*1024*1024)
	return &ACPClient{
		cmd:     cmd,
		stdin:   stdin,
		stdout:  sc,
		pending: make(map[int64]chan acpRPCMessage),
	}, nil
}

// Close terminates the ACP subprocess cleanly.
func (c *ACPClient) Close() error {
	_ = c.stdin.Close()
	if c.cmd != nil && c.cmd.Process != nil {
		_ = c.cmd.Process.Kill()
		_, _ = c.cmd.Process.Wait()
	}
	return nil
}

func (c *ACPClient) writeJSON(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_, err = c.stdin.Write(append(b, '\n'))
	return err
}

func (c *ACPClient) startReadLoop(onUpdate ACPUpdateHandler, onPerm ACPPermissionHandler) {
	go func() {
		defer func() {
			c.pendingMu.Lock()
			for id, ch := range c.pending {
				close(ch)
				delete(c.pending, id)
			}
			c.pendingMu.Unlock()
		}()
		for c.stdout.Scan() {
			line := strings.TrimSpace(c.stdout.Text())
			if line == "" {
				continue
			}
			var msg acpRPCMessage
			if err := json.Unmarshal([]byte(line), &msg); err != nil {
				continue
			}

			// 1. Server-to-client notification (no ID, e.g. session/update)
			if msg.Method != "" && len(msg.ID) == 0 {
				if msg.Method == "session/update" && onUpdate != nil {
					var params map[string]any
					if json.Unmarshal(msg.Params, &params) == nil {
						onUpdate(params)
					}
				}
				continue
			}

			// 2. Server-to-client request (has both method and ID, e.g. session/request_permission)
			if msg.Method != "" && len(msg.ID) > 0 {
				var reqParams map[string]any
				_ = json.Unmarshal(msg.Params, &reqParams)
				var result any
				switch msg.Method {
				case "session/request_permission":
					optID := "reject_once"
					if onPerm != nil {
						optID = onPerm(reqParams)
					}
					result = map[string]any{
						"outcome": map[string]any{
							"outcome":  "selected",
							"optionId": optID,
						},
					}
				default:
					result = map[string]any{}
				}
				var rawID any
				_ = json.Unmarshal(msg.ID, &rawID)
				_ = c.writeJSON(map[string]any{
					"jsonrpc": "2.0",
					"id":      rawID,
					"result":  result,
				})
				continue
			}

			// 3. Response to an outgoing client request
			if len(msg.ID) > 0 {
				var idNum int64
				if json.Unmarshal(msg.ID, &idNum) == nil {
					c.pendingMu.Lock()
					ch, ok := c.pending[idNum]
					if ok {
						delete(c.pending, idNum)
					}
					c.pendingMu.Unlock()
					if ok {
						ch <- msg
					}
				}
			}
		}
	}()
}

// Call invokes an ACP JSON-RPC method and waits for its response.
func (c *ACPClient) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	id := c.nextID.Add(1)
	ch := make(chan acpRPCMessage, 1)
	c.pendingMu.Lock()
	c.pending[id] = ch
	c.pendingMu.Unlock()

	if err := c.writeJSON(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
		"params":  params,
	}); err != nil {
		c.pendingMu.Lock()
		delete(c.pending, id)
		c.pendingMu.Unlock()
		return nil, err
	}

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case resp, ok := <-ch:
		if !ok {
			return nil, fmt.Errorf("acp process closed before responding to %s", method)
		}
		if resp.Error != nil {
			return nil, fmt.Errorf("acp error %d: %s", resp.Error.Code, resp.Error.Message)
		}
		return resp.Result, nil
	}
}

// RunACPTurn runs a complete ACP turn (`initialize` -> `session/new` with GoPress MCP -> `session/prompt`),
// bridging permission requests into GoPress's HITL approval queue and streaming updates via emit.
func (o *Orchestrator) RunACPTurn(
	ctx context.Context,
	user *auth.User,
	mode Mode,
	harnessID string,
	sessionID string,
	prompt string,
	emit StreamEmitter,
) (*ChatResult, error) {
	var cmdPath string
	var cmdArgs []string
	var harnessName string

	// Allow test override for deterministic ACP unit tests
	if o.overrideACPCmd != "" {
		cmdPath = o.overrideACPCmd
		cmdArgs = o.overrideACPArgs
		harnessName = "acp/" + harnessID
	} else {
		for _, h := range o.ListHarnesses() {
			if h.ID == harnessID && h.Kind == "acp" && h.Available {
				cmdPath = h.Command
				cmdArgs = h.Args
				harnessName = h.Name
				break
			}
		}
	}
	if cmdPath == "" {
		return nil, fmt.Errorf("ACP harness %q is not installed or unavailable on PATH", harnessID)
	}

	workDir := o.staging.sessionDir(sessionID)
	_ = os.MkdirAll(workDir, 0o755)

	acpCtx, cancel := context.WithTimeout(ctx, 180*time.Second)
	defer cancel()

	client, err := StartACPClient(acpCtx, cmdPath, cmdArgs, workDir, nil)
	if err != nil {
		return nil, err
	}
	defer client.Close()

	res := &ChatResult{
		Mode:      mode,
		SessionID: sessionID,
		Provider:  harnessName,
	}

	var replyBuf strings.Builder
	var mu sync.Mutex
	secrets := o.engine.Cfg.SecretList()

	onUpdate := func(params map[string]any) {
		upd, _ := params["update"].(map[string]any)
		if upd == nil {
			upd = params
		}
		kind := strField(upd, "sessionUpdate")
		switch kind {
		case "agent_message_chunk":
			text := ""
			if contentMap, ok := upd["content"].(map[string]any); ok {
				text = strField(contentMap, "text")
			} else {
				text = strField(upd, "text")
			}
			text = security.RedactSecrets(text, secrets)
			if text != "" {
				mu.Lock()
				replyBuf.WriteString(text)
				mu.Unlock()
				if emit != nil {
					emit(StreamEvent{Type: "token", Delta: text})
				}
			}
		case "tool_call", "tool_call_update":
			tName := strField(upd, "title")
			if tName == "" {
				tName = strField(upd, "toolCallId")
			}
			st := strField(upd, "status")
			if st == "" {
				st = "running"
			}
			tr := ToolTrace{
				Tool:    tName,
				Status:  mapACPStatus(st),
				Summary: security.RedactSecrets(fmt.Sprintf("ACP %s (%s)", tName, st), secrets),
			}
			if kind == "tool_call" {
				if emit != nil {
					emit(StreamEvent{Type: "tool_start", Tool: &tr})
				}
			} else {
				mu.Lock()
				res.ToolsUsed = append(res.ToolsUsed, tr)
				mu.Unlock()
				if emit != nil {
					emit(StreamEvent{Type: "tool_done", Tool: &tr})
				}
			}
		}
	}

	onPerm := func(req map[string]any) string {
		// Bridge ACP permission prompts into GoPress's HITL approval queue (fail-closed by default unless read-only)
		toolCall, _ := req["toolCall"].(map[string]any)
		title := strField(toolCall, "title")
		if title == "" {
			title = "ACP External Action"
		}
		kind := strings.ToLower(strField(toolCall, "kind"))
		// Allow safe read-only inspections automatically; gate writes/execs behind HITL
		if kind == "read" || kind == "search" {
			return pickACPOption(req, "allow_once", "allow")
		}
		ap := o.queueApproval(
			user, mode, "acp_permission",
			"ACP Action Request: "+title,
			"External ACP harness requested permission for a mutating action. Review and use GoPress MCP staging/promote for safe deployment.",
			nil, toolCall, map[string]any{"acp_tool_call": toolCall},
		)
		mu.Lock()
		res.Approvals = append(res.Approvals, *ap)
		mu.Unlock()
		if emit != nil {
			emit(StreamEvent{Type: "approval_required", Approval: ap})
		}
		return pickACPOption(req, "reject_once", "reject")
	}

	client.startReadLoop(onUpdate, onPerm)

	// 1. ACP initialize
	if _, err := client.Call(acpCtx, "initialize", map[string]any{
		"protocolVersion": 1,
		"clientCapabilities": map[string]any{
			"fs": map[string]any{"readTextFile": false, "writeTextFile": false},
		},
		"clientInfo": map[string]any{
			"name":    "gopress-admin-host",
			"version": version.Version,
		},
	}); err != nil {
		return nil, fmt.Errorf("acp initialize: %w", err)
	}

	// 2. ACP session/new with auto-injected GoPress MCP server
	mcpURL := strings.TrimRight(o.engine.Cfg.SiteURL, "/") + "/wp-json/gopress/v1/mcp?modes=" + string(mode)
	mcpServers := []map[string]any{
		{
			"name": "gopress",
			"type": "http",
			"url":  mcpURL,
			"headers": []map[string]string{
				{"name": "X-GoPress-Session", "value": sessionID},
			},
		},
	}
	sessRaw, err := client.Call(acpCtx, "session/new", map[string]any{
		"cwd":        workDir,
		"mcpServers": mcpServers,
	})
	if err != nil {
		return nil, fmt.Errorf("acp session/new: %w", err)
	}
	var sessResp struct {
		SessionID string `json:"sessionId"`
	}
	_ = json.Unmarshal(sessRaw, &sessResp)
	if sessResp.SessionID == "" {
		sessResp.SessionID = sessionID
	}

	// 3. ACP session/prompt
	promptRaw, err := client.Call(acpCtx, "session/prompt", map[string]any{
		"sessionId": sessResp.SessionID,
		"prompt": []map[string]any{
			{"type": "text", "text": prompt},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("acp session/prompt: %w", err)
	}

	mu.Lock()
	res.Reply = security.RedactSecrets(strings.TrimSpace(replyBuf.String()), secrets)
	mu.Unlock()
	if res.Reply == "" {
		var pRes struct {
			StopReason string `json:"stopReason"`
			Text       string `json:"text"`
		}
		_ = json.Unmarshal(promptRaw, &pRes)
		if pRes.Text != "" {
			res.Reply = security.RedactSecrets(pRes.Text, secrets)
		} else {
			res.Reply = fmt.Sprintf("ACP harness completed (%s).", pRes.StopReason)
		}
	}

	o.logAudit(user, mode, "acp_turn", "ok", fmt.Sprintf("Completed turn via %s (%d tool calls)", harnessName, len(res.ToolsUsed)))
	return res, nil
}

func mapACPStatus(s string) string {
	switch strings.ToLower(s) {
	case "completed", "ok", "done":
		return "ok"
	case "failed", "error":
		return "error"
	case "blocked", "rejected":
		return "blocked"
	default:
		return "ok"
	}
}

func pickACPOption(req map[string]any, preferredKind, fallbackSubstr string) string {
	opts, _ := req["options"].([]any)
	for _, raw := range opts {
		m, _ := raw.(map[string]any)
		if m == nil {
			continue
		}
		if strings.EqualFold(strField(m, "kind"), preferredKind) {
			if id := strField(m, "optionId"); id != "" {
				return id
			}
		}
	}
	for _, raw := range opts {
		m, _ := raw.(map[string]any)
		if m == nil {
			continue
		}
		if strings.Contains(strings.ToLower(strField(m, "kind")), fallbackSubstr) {
			if id := strField(m, "optionId"); id != "" {
				return id
			}
		}
	}
	return preferredKind
}
