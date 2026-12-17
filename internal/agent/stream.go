package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/gopress/gopress/internal/auth"
	"github.com/gopress/gopress/internal/rest"
	"github.com/gopress/gopress/internal/security"
)

// StreamEvent is emitted over Server-Sent Events (POST /wp-json/gopress/v1/agent/stream).
type StreamEvent struct {
	Type      string           `json:"type"` // "session", "token", "tool_start", "tool_done", "test_result", "approval_required", "done", "error"
	SessionID string           `json:"session_id,omitempty"`
	Provider  string           `json:"provider,omitempty"`
	Delta     string           `json:"delta,omitempty"`
	Tool      *ToolTrace       `json:"tool,omitempty"`
	Approval  *PendingApproval `json:"approval,omitempty"`
	Result    *ChatResult      `json:"result,omitempty"`
	Error     string           `json:"error,omitempty"`
}

// StreamEmitter receives live streaming events during an agent turn.
type StreamEmitter func(ev StreamEvent)

// handleStreamHTTP serves POST /wp-json/gopress/v1/agent/stream using standard Server-Sent Events (SSE).
func (o *Orchestrator) handleStreamHTTP(ctx context.Context, w http.ResponseWriter, _ *http.Request, req *rest.Request) {
	mode := Mode(strField(req.Body, "mode"))
	if errResp := o.requireModeAuth(req, mode, true); errResp != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(errResp.Status)
		_ = json.NewEncoder(w).Encode(errResp.Data)
		return
	}
	prompt := strings.TrimSpace(strField(req.Body, "message"))
	if prompt == "" {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": "message is required"})
		return
	}

	contextMap, _ := req.Body["context"].(map[string]any)
	if contextMap == nil {
		contextMap = map[string]any{}
	}
	if sid := strField(req.Body, "session_id"); sid != "" && strField(contextMap, "session_id") == "" {
		contextMap["session_id"] = sid
	}
	if harness := strField(req.Body, "harness"); harness != "" {
		contextMap["harness"] = harness
	}

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	flusher, _ := w.(http.Flusher)
	emit := func(ev StreamEvent) {
		b, err := json.Marshal(ev)
		if err != nil {
			return
		}
		_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Type, string(b))
		if flusher != nil {
			flusher.Flush()
		}
	}

	res, err := o.RunChatStream(ctx, req.User, mode, prompt, contextMap, emit)
	if err != nil {
		emit(StreamEvent{Type: "error", Error: security.RedactSecrets(err.Error(), o.engine.Cfg.SecretList())})
		return
	}
	emit(StreamEvent{Type: "done", SessionID: res.SessionID, Provider: res.Provider, Result: res})
}

// RunChatStream executes an agent turn (via either an external ACP harness or the Native Go Harness)
// and streams structured progress events (tool starts/completions, SliceVM test badges, HITL approvals,
// and assistant text) to emit in real time.
func (o *Orchestrator) RunChatStream(
	ctx context.Context,
	user *auth.User,
	mode Mode,
	userPrompt string,
	uiCtx map[string]any,
	emit StreamEmitter,
) (*ChatResult, error) {
	sess := o.sessions.GetOrCreate(strField(uiCtx, "session_id"), user.ID, mode)
	callCtx := withAgentSessionID(ctx, sess.ID)

	// Optional external ACP harness dispatch (e.g., harness="opencode", "claude-acp", "codex-acp", "custom-acp")
	if harnessID := strings.TrimSpace(strField(uiCtx, "harness")); harnessID != "" && harnessID != "native" {
		if emit != nil {
			emit(StreamEvent{Type: "session", SessionID: sess.ID, Provider: "acp/" + harnessID})
		}
		acpRes, err := o.RunACPTurn(callCtx, user, mode, harnessID, sess.ID, userPrompt, emit)
		if err != nil {
			return nil, err
		}
		o.sessions.AppendAndCompact(sess,
			Message{Role: "user", Content: userPrompt},
			Message{Role: "assistant", Content: acpRes.Reply},
		)
		return acpRes, nil
	}

	tools := o.toolsForMode(mode)
	allowedNames := make(map[string]bool, len(tools))
	for _, t := range tools {
		allowedNames[t.Function.Name] = true
	}

	prov, provLabel := o.resolveProvider(callCtx)
	res := &ChatResult{Mode: mode, SessionID: sess.ID, Provider: provLabel}
	if emit != nil {
		emit(StreamEvent{Type: "session", SessionID: sess.ID, Provider: provLabel})
	}

	// Built-in deterministic copilot when no LLM API key is configured
	if prov == nil {
		demoRes, err := o.runBuiltinDemoTurn(callCtx, user, mode, userPrompt, uiCtx)
		if err != nil {
			return nil, err
		}
		demoRes.SessionID = sess.ID
		if emit != nil {
			for i := range demoRes.ToolsUsed {
				tr := demoRes.ToolsUsed[i]
				emit(StreamEvent{Type: "tool_done", Tool: &tr})
			}
			for i := range demoRes.Approvals {
				ap := demoRes.Approvals[i]
				emit(StreamEvent{Type: "approval_required", Approval: &ap})
			}
			emit(StreamEvent{Type: "token", Delta: demoRes.Reply})
		}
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
	maxSteps := 24
	secrets := o.engine.Cfg.SecretList()

	for step := 0; step < maxSteps; step++ {
		comp, err := prov.Complete(callCtx, msgs, tools)
		if err != nil {
			return nil, err
		}
		if len(comp.ToolCalls) == 0 {
			res.Reply = security.RedactSecrets(comp.Content, secrets)
			if emit != nil && res.Reply != "" {
				emit(StreamEvent{Type: "token", Delta: res.Reply})
			}
			turnMsgs = append(turnMsgs, Message{Role: "assistant", Content: res.Reply})
			o.sessions.AppendAndCompact(sess, turnMsgs...)
			return res, nil
		}

		if emit != nil && strings.TrimSpace(comp.Content) != "" {
			emit(StreamEvent{Type: "token", Delta: security.RedactSecrets(comp.Content, secrets) + "\n"})
		}

		assistantMsg := Message{Role: "assistant", Content: comp.Content, ToolCalls: comp.ToolCalls}
		msgs = append(msgs, assistantMsg)
		turnMsgs = append(turnMsgs, assistantMsg)

		for _, tc := range comp.ToolCalls {
			toolName := tc.Function.Name
			if emit != nil {
				startTrace := ToolTrace{Tool: toolName, Status: "running", Summary: "Running " + toolName + "..."}
				emit(StreamEvent{Type: "tool_start", Tool: &startTrace})
			}

			// CRITICAL SECURITY CHECK: Server-side mode tool boundary (immune to prompt injection!)
			if !allowedNames[toolName] {
				o.logAudit(user, mode, toolName, "blocked", "Tool not permitted in "+string(mode)+" mode")
				trace := ToolTrace{
					Tool:    toolName,
					Status:  "blocked",
					Summary: fmt.Sprintf("Blocked: tool %q is not permitted in %s mode", toolName, mode),
				}
				res.ToolsUsed = append(res.ToolsUsed, trace)
				if emit != nil {
					emit(StreamEvent{Type: "tool_done", Tool: &trace})
				}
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

			var hookErr error
			for _, h := range hooks {
				if err := h.PreToolUse(callCtx, mode, toolName, args); err != nil {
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
				trace, approval, toolOut = o.executeTool(callCtx, user, mode, toolName, args)
			}

			for _, h := range hooks {
				h.PostToolUse(callCtx, mode, toolName, trace)
			}

			res.ToolsUsed = append(res.ToolsUsed, trace)
			if emit != nil {
				evType := "tool_done"
				if strings.HasPrefix(toolName, "verify_") {
					evType = "test_result"
				}
				emit(StreamEvent{Type: evType, Tool: &trace})
			}
			if approval != nil {
				res.Approvals = append(res.Approvals, *approval)
				if emit != nil {
					emit(StreamEvent{Type: "approval_required", Approval: approval})
				}
			}

			outBytes, _ := json.Marshal(toolOut)
			outStr := security.RedactSecrets(string(outBytes), secrets)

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
		if emit != nil {
			emit(StreamEvent{Type: "token", Delta: res.Reply})
		}
	}
	turnMsgs = append(turnMsgs, Message{Role: "assistant", Content: res.Reply})
	o.sessions.AppendAndCompact(sess, turnMsgs...)
	return res, nil
}
