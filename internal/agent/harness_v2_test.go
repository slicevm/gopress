package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gopress/gopress/internal/auth"
	"github.com/gopress/gopress/internal/rest"
)

func TestStagingWorkspaceCheckpointRollbackAndAtomicPromote(t *testing.T) {
	ctx := context.Background()
	orch, _, adminUser, tmpContent := setupAgentHarnessTest(t)
	callCtx := withAgentSessionID(ctx, "sess_stage_e2e")

	// 1. Stage 2 files without touching live plugins/ directory
	v1Code := "<?php\n/** Plugin Name: Staged Badge */\nfunction gp_staged_v1() { return 'ok-v1'; }\n"
	tr1, ap1, _ := orch.executeTool(callCtx, adminUser, ModeDeveloper, "fs_write_file", map[string]any{
		"path":    "plugins/staged-badge/staged-badge.php",
		"content": v1Code,
		"staged":  true,
	})
	if tr1.Status != "ok" || ap1 != nil {
		t.Fatalf("expected immediate staged write with no HITL block, got trace=%+v ap=%+v", tr1, ap1)
	}
	livePath := filepath.Join(tmpContent, "plugins", "staged-badge", "staged-badge.php")
	if _, err := os.Stat(livePath); !os.IsNotExist(err) {
		t.Fatalf("staged write MUST NOT touch live disk before stage_promote")
	}

	// Subsequent fs_write_file in same session auto-stages without needing staged=true
	tr2, ap2, _ := orch.executeTool(callCtx, adminUser, ModeDeveloper, "fs_write_file", map[string]any{
		"path":    "plugins/staged-badge/helper.php",
		"content": "<?php\nfunction gp_helper() { return 42; }\n",
	})
	if tr2.Status != "ok" || ap2 != nil {
		t.Fatalf("expected auto-staging in active session, got trace=%+v ap=%+v", tr2, ap2)
	}

	// 2. Save checkpoint "v1"
	trCP, _, _ := orch.executeTool(callCtx, adminUser, ModeDeveloper, "workspace_checkpoint", map[string]any{"name": "v1"})
	if trCP.Status != "ok" {
		t.Fatalf("workspace_checkpoint failed: %+v", trCP)
	}

	// 3. Make a broken edit, verify fs_read_file reads the staged overlay, then rollback to v1
	trBad, _, _ := orch.executeTool(callCtx, adminUser, ModeDeveloper, "fs_edit_file", map[string]any{
		"path":        "plugins/staged-badge/staged-badge.php",
		"target":      "ok-v1",
		"replacement": "broken-v2",
		"staged":      true,
	})
	if trBad.Status != "ok" {
		t.Fatalf("staged fs_edit_file failed: %+v", trBad)
	}
	trReadBad, _, readBadOut := orch.executeTool(callCtx, adminUser, ModeDeveloper, "fs_read_file", map[string]any{
		"path": "plugins/staged-badge/staged-badge.php",
	})
	if trReadBad.Status != "ok" || !strings.Contains(fmt.Sprint(readBadOut), "broken-v2") {
		t.Fatalf("fs_read_file should read staged overlay, got %+v %v", trReadBad, readBadOut)
	}

	trRB, _, _ := orch.executeTool(callCtx, adminUser, ModeDeveloper, "workspace_rollback", map[string]any{"checkpoint": "v1"})
	if trRB.Status != "ok" {
		t.Fatalf("workspace_rollback failed: %+v", trRB)
	}
	_, _, readRestored := orch.executeTool(callCtx, adminUser, ModeDeveloper, "fs_read_file", map[string]any{
		"path": "plugins/staged-badge/staged-badge.php",
	})
	if !strings.Contains(fmt.Sprint(readRestored), "ok-v1") {
		t.Fatalf("expected checkpoint v1 restored, got %v", readRestored)
	}

	// 4. Inspect unified diff & queue ONE atomic stage_promote HITL card
	trDiff, _, diffOut := orch.executeTool(callCtx, adminUser, ModeDeveloper, "workspace_diff", map[string]any{})
	if trDiff.Status != "ok" || !strings.Contains(fmt.Sprint(diffOut), "staged-badge.php") {
		t.Fatalf("workspace_diff failed: %+v %v", trDiff, diffOut)
	}

	trProm, apProm, _ := orch.executeTool(callCtx, adminUser, ModeDeveloper, "stage_promote", map[string]any{})
	if trProm.Status != "pending_approval" || apProm == nil {
		t.Fatalf("expected atomic pending_approval for stage_promote, got trace=%+v ap=%+v", trProm, apProm)
	}
	if afterMap, ok := apProm.After.(map[string]any); !ok || !strings.Contains(fmt.Sprint(afterMap["diff"]), "\n+") {
		t.Fatalf("expected stage_promote unified diff to preserve newlines for colored rendering, got %+v", apProm.After)
	}

	// Still untouched on live disk until human clicks Approve
	if _, err := os.Stat(livePath); !os.IsNotExist(err) {
		t.Fatalf("live disk must stay untouched until stage_promote is approved")
	}

	// 5. Approve atomic promote -> live files appear & staging overlay clears
	if _, err := orch.ResolveApproval(ctx, adminUser, apProm.ID, true); err != nil {
		t.Fatalf("ResolveApproval stage_promote failed: %v", err)
	}
	rawLive, err := os.ReadFile(livePath)
	if err != nil || !strings.Contains(string(rawLive), "ok-v1") {
		t.Fatalf("expected promoted file on live disk, err=%v content=%q", err, string(rawLive))
	}
	if orch.staging.HasStagedChanges("sess_stage_e2e") {
		t.Fatalf("expected staging workspace to be clean after promote")
	}
}

func TestNativeTSPluginPackAndSliceVMTestRunner(t *testing.T) {
	// Skip gracefully if slice binary isn't available in CI environment
	if _, err := os.Stat(filepath.Join("..", "..", "bin", "slice.exe")); err != nil {
		if _, err2 := os.Stat(filepath.Join("..", "..", "bin", "slice")); err2 != nil {
			t.Skip("slice binary not present in workspace bin/")
		}
	}
	// Run from repo root so resolveSliceBinary finds bin/slice(.exe)
	origWD, _ := os.Getwd()
	repoRoot, _ := filepath.Abs(filepath.Join("..", ".."))
	if err := os.Chdir(repoRoot); err != nil {
		t.Fatalf("chdir repo root: %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })

	ctx := context.Background()
	orch, _, adminUser, _ := setupAgentHarnessTest(t)
	callCtx := withAgentSessionID(ctx, "sess_ts_plugin")

	tsIndex := `export function formatBadge(label: string): string {
  return "[GP:" + label.trim().toUpperCase() + "]";
}
console.log(formatBadge("ready"));
`
	tsTest := `import { formatBadge } from "./index.ts";
const got = formatBadge("hello");
if (got !== "[GP:HELLO]") {
  throw new Error("expected [GP:HELLO], got " + got);
}
console.log("PASS: formatBadge");
`
	trW1, _, _ := orch.executeTool(callCtx, adminUser, ModeDeveloper, "fs_write_file", map[string]any{
		"path":    "plugins/gp-hello-ts/index.ts",
		"content": tsIndex,
		"staged":  true,
	})
	trW2, _, _ := orch.executeTool(callCtx, adminUser, ModeDeveloper, "fs_write_file", map[string]any{
		"path":    "plugins/gp-hello-ts/plugin.json",
		"content": `{"name":"GoPress Hello TS","version":"1.0.0"}`,
		"staged":  true,
	})
	if trW1.Status != "ok" || trW2.Status != "ok" {
		t.Fatalf("stage TS files failed: %+v %+v", trW1, trW2)
	}

	trPack, _, packOut := orch.executeTool(callCtx, adminUser, ModeDeveloper, "verify_pack_ts_plugin", map[string]any{
		"slug": "gp-hello-ts",
	})
	if trPack.Status != "ok" {
		t.Fatalf("verify_pack_ts_plugin failed: %+v %v", trPack, packOut)
	}

	trTest, _, testOut := orch.executeTool(callCtx, adminUser, ModeDeveloper, "verify_run_plugin_test", map[string]any{
		"slug":      "gp-hello-ts",
		"language":  "ts",
		"test_code": tsTest,
	})
	if trTest.Status != "ok" || !strings.Contains(fmt.Sprint(testOut), "PASS: formatBadge") {
		t.Fatalf("verify_run_plugin_test failed: %+v %v", trTest, testOut)
	}

	// Ensure verification badge propagates into stage_promote
	trProm, apProm, _ := orch.executeTool(callCtx, adminUser, ModeDeveloper, "stage_promote", map[string]any{})
	if trProm.Status != "pending_approval" || apProm == nil || !strings.Contains(apProm.Description, "PASSED") {
		t.Fatalf("expected PASSED verification badge in stage_promote approval, got %+v", apProm)
	}
}

func TestEditorAdminToolsAndFullScopeRBACMCP(t *testing.T) {
	ctx := context.Background()
	orch, _, adminUser, tmpContent := setupAgentHarnessTest(t)

	editorUser := &auth.User{
		ID:           2,
		Login:        "editor_jane",
		Roles:        []string{"editor"},
		Capabilities: map[string]bool{"edit_posts": true},
	}

	// Create a theme.json for FSE editor tests
	themeDir := filepath.Join(tmpContent, "themes", "fse-demo")
	_ = os.MkdirAll(filepath.Join(themeDir, "templates"), 0o755)
	_ = os.WriteFile(filepath.Join(themeDir, "theme.json"), []byte(`{"version":3,"settings":{"color":{"palette":[{"slug":"brand","color":"#3858e9"}]}}}`), 0o644)
	_ = os.WriteFile(filepath.Join(themeDir, "templates", "index.html"), []byte(`<!-- wp:paragraph --><p>Hello FSE</p><!-- /wp:paragraph -->`), 0o644)
	_ = orch.engine.Options.Update(ctx, "stylesheet", "fse-demo")
	_ = orch.engine.Options.Update(ctx, "template", "fse-demo")
	orch.engine.ReloadSiteState(ctx)

	// 1. Editor creates a post via HITL, lists posts, creates & lists category term, reads theme.json & FSE template
	trCreate, apCreate, _ := orch.executeTool(ctx, editorUser, ModeEditor, "editor_create_post", map[string]any{
		"title":   "Gutenberg Agent Guide",
		"content": "<!-- wp:paragraph --><p>Built with GoPress</p><!-- /wp:paragraph -->",
		"status":  "publish",
	})
	if trCreate.Status != "pending_approval" || apCreate == nil {
		t.Fatalf("expected HITL approval for editor_create_post: %+v", trCreate)
	}
	if _, err := orch.ResolveApproval(ctx, editorUser, apCreate.ID, true); err != nil {
		t.Fatalf("approve editor_create_post failed: %v", err)
	}
	trList, _, listOut := orch.executeTool(ctx, editorUser, ModeEditor, "editor_list_posts", map[string]any{"post_type": "post"})
	if trList.Status != "ok" || !strings.Contains(fmt.Sprint(listOut), "Gutenberg Agent Guide") {
		t.Fatalf("editor_list_posts missing created post: %+v %v", trList, listOut)
	}

	trTerm, apTerm, _ := orch.executeTool(ctx, editorUser, ModeEditor, "editor_manage_terms", map[string]any{
		"action":   "create",
		"taxonomy": "category",
		"name":     "AI Engineering",
	})
	if trTerm.Status != "pending_approval" || apTerm == nil {
		t.Fatalf("expected HITL approval for term create: %+v", trTerm)
	}
	if _, err := orch.ResolveApproval(ctx, editorUser, apTerm.ID, true); err != nil {
		t.Fatalf("approve term create failed: %v", err)
	}
	trListTerms, _, termsOut := orch.executeTool(ctx, editorUser, ModeEditor, "editor_manage_terms", map[string]any{"action": "list", "taxonomy": "category"})
	if trListTerms.Status != "ok" || !strings.Contains(fmt.Sprint(termsOut), "AI Engineering") {
		t.Fatalf("expected AI Engineering term, got %+v %v", trListTerms, termsOut)
	}

	trTJ, _, tjOut := orch.executeTool(ctx, editorUser, ModeEditor, "editor_read_theme_json", map[string]any{})
	if trTJ.Status != "ok" || !strings.Contains(fmt.Sprint(tjOut), "#3858e9") {
		t.Fatalf("editor_read_theme_json failed: %+v %v", trTJ, tjOut)
	}

	trTpl, _, tplOut := orch.executeTool(ctx, editorUser, ModeEditor, "editor_read_fse_template", map[string]any{"kind": "wp_template", "slug": "index"})
	if trTpl.Status != "ok" || !strings.Contains(fmt.Sprint(tplOut), "Hello FSE") {
		t.Fatalf("editor_read_fse_template failed: %+v %v", trTpl, tplOut)
	}

	// 2. Admin Ops tools: traces, plugins, cache purge, users
	for _, toolName := range []string{"admin_xray_traces", "admin_list_plugins", "admin_purge_caches", "admin_list_users"} {
		tr, _, _ := orch.executeTool(ctx, adminUser, ModeAdmin, toolName, map[string]any{})
		if tr.Status != "ok" {
			t.Fatalf("admin tool %s failed: %+v", toolName, tr)
		}
	}

	// 3. Full-Scope RBAC-Gated MCP:
	// Editor user MUST see editor tools, MUST NOT see developer/admin tools, and MUST be rejected calling fs_write_file!
	callMCP := func(u *auth.User, query map[string]string, method string, params map[string]any) map[string]any {
		t.Helper()
		resp, err := orch.handleMCPHTTP(ctx, &rest.Request{
			User:  u,
			Query: query,
			Body:  map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params},
		})
		if err != nil || resp.Status != 200 {
			t.Fatalf("MCP %s failed: status=%d err=%v", method, resp.Status, err)
		}
		raw, _ := json.Marshal(resp.Data)
		var out map[string]any
		_ = json.Unmarshal(raw, &out)
		return out
	}

	edTools := callMCP(editorUser, nil, "tools/list", nil)["result"].(map[string]any)["tools"].([]any)
	edNames := fmt.Sprint(edTools)
	if !strings.Contains(edNames, "editor_create_post") || strings.Contains(edNames, "fs_write_file") || strings.Contains(edNames, "admin_update_ocap_policy") {
		t.Fatalf("editor MCP tool boundary violated: %s", edNames)
	}
	edDenied := callMCP(editorUser, nil, "tools/call", map[string]any{"name": "fs_write_file", "arguments": map[string]any{"path": "plugins/x/x.php", "content": "<?php"}})
	if edDenied["error"] == nil {
		t.Fatalf("expected MCP error when editor calls developer tool fs_write_file, got %+v", edDenied)
	}

	// Admin sees full scope (Developer + Editor + Admin + Importer) AND prompts/list + prompts/get!
	admTools := callMCP(adminUser, nil, "tools/list", nil)["result"].(map[string]any)["tools"].([]any)
	admNames := fmt.Sprint(admTools)
	if !strings.Contains(admNames, "stage_promote") || !strings.Contains(admNames, "editor_read_theme_json") || !strings.Contains(admNames, "admin_xray_traces") {
		t.Fatalf("expected full-scope MCP tools for admin, got %d tools", len(admTools))
	}
	promptsRes := callMCP(adminUser, nil, "prompts/list", nil)["result"].(map[string]any)["prompts"].([]any)
	if len(promptsRes) < 4 {
		t.Fatalf("expected >=4 MCP prompts, got %d", len(promptsRes))
	}
	pGet := callMCP(adminUser, nil, "prompts/get", map[string]any{"name": "build-native-ts-plugin"})["result"].(map[string]any)
	if !strings.Contains(fmt.Sprint(pGet), "verify_pack_ts_plugin") {
		t.Fatalf("unexpected prompts/get result: %+v", pGet)
	}
}

func TestMultiProviderWireFormatsAndPersistentSessions(t *testing.T) {
	ctx := context.Background()

	// 1. Native Anthropic Messages API wire format test
	var gotAnthHeader string
	anthSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAnthHeader = r.Header.Get("x-api-key") + "|" + r.Header.Get("anthropic-version")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"model": "claude-sonnet-4-5",
			"content": [
				{"type":"text","text":"Inspecting architecture."},
				{"type":"tool_use","id":"toolu_1","name":"site_inspect_architecture","input":{}}
			]
		}`))
	}))
	defer anthSrv.Close()

	ap := NewAnthropicProvider(anthSrv.URL, "sk-ant-test-key", "claude-sonnet-4-5")
	aResp, err := ap.Complete(ctx, []Message{
		{Role: "system", Content: "You are GoPress."},
		{Role: "user", Content: "Inspect site"},
	}, []ToolDef{{Type: "function", Function: ToolFunctionDef{Name: "site_inspect_architecture", Description: "Inspect"}}})
	if err != nil {
		t.Fatalf("AnthropicProvider failed: %v", err)
	}
	if gotAnthHeader != "sk-ant-test-key|2023-06-01" || len(aResp.ToolCalls) != 1 || aResp.ToolCalls[0].Function.Name != "site_inspect_architecture" {
		t.Fatalf("unexpected Anthropic result: hdr=%q resp=%+v", gotAnthHeader, aResp)
	}

	// 2. Native Gemini API wire format test
	var gotGemPath string
	gemSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotGemPath = r.URL.Path + "?" + r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"candidates": [{
				"content": {
					"parts": [
						{"text": "Checking traces."},
						{"functionCall": {"name": "admin_xray_traces", "args": {"limit": 5}}}
					]
				}
			}]
		}`))
	}))
	defer gemSrv.Close()

	gp := NewGeminiProvider(gemSrv.URL, "gem-test-key", "gemini-2.5-flash")
	gResp, err := gp.Complete(ctx, []Message{
		{Role: "system", Content: "You are GoPress."},
		{Role: "user", Content: "Check traces"},
	}, []ToolDef{{Type: "function", Function: ToolFunctionDef{Name: "admin_xray_traces", Description: "Traces"}}})
	if err != nil {
		t.Fatalf("GeminiProvider failed: %v", err)
	}
	if !strings.Contains(gotGemPath, "gemini-2.5-flash:generateContent?key=gem-test-key") || len(gResp.ToolCalls) != 1 || gResp.ToolCalls[0].Function.Name != "admin_xray_traces" {
		t.Fatalf("unexpected Gemini result: path=%q resp=%+v", gotGemPath, gResp)
	}

	// 3. Persistent SessionStore survives restart
	dir := t.TempDir()
	s1 := NewPersistentSessionStore(20, dir)
	sess := s1.GetOrCreate("sess_persist_1", 1, ModeDeveloper)
	s1.AppendAndCompact(sess, Message{Role: "user", Content: "Build plugin"}, Message{Role: "assistant", Content: "Done"})

	s2 := NewPersistentSessionStore(20, dir)
	reloaded := s2.GetOrCreate("sess_persist_1", 1, ModeDeveloper)
	if len(reloaded.Messages) != 2 || reloaded.Messages[0].Content != "Build plugin" {
		t.Fatalf("expected persisted session messages after reload, got %+v", reloaded.Messages)
	}
	if list := s2.ListForUser(1, ModeDeveloper); len(list) != 1 || list[0].ID != "sess_persist_1" {
		t.Fatalf("expected ListForUser to find persisted session, got %+v", list)
	}
}

// TestHelperACPProcess is executed as a subprocess by TestACPSubprocessAndSSEStreaming to speak
// real Agent Client Protocol (ACP) JSON-RPC 2.0 over stdin/stdout without requiring external binaries.
func TestHelperACPProcess(t *testing.T) {
	if os.Getenv("GOPRESS_RUN_ACP_MOCK") != "1" {
		return
	}
	sc := bufio.NewScanner(os.Stdin)
	write := func(v any) {
		b, _ := json.Marshal(v)
		_, _ = os.Stdout.Write(append(b, '\n'))
	}
	sawMCP := false
	for sc.Scan() {
		var msg map[string]any
		if json.Unmarshal([]byte(sc.Text()), &msg) != nil {
			continue
		}
		method, _ := msg["method"].(string)
		id := msg["id"]
		params, _ := msg["params"].(map[string]any)
		switch method {
		case "initialize":
			write(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"protocolVersion": 1}})
		case "session/new":
			if mcps, ok := params["mcpServers"].([]any); ok && len(mcps) > 0 {
				sawMCP = true
			}
			write(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"sessionId": "acp_sess_99"}})
		case "session/prompt":
			// Emit streaming tool_call + agent_message_chunk + server-to-client permission request
			write(map[string]any{
				"jsonrpc": "2.0",
				"method":  "session/update",
				"params": map[string]any{
					"sessionId": "acp_sess_99",
					"update":    map[string]any{"sessionUpdate": "tool_call", "toolCallId": "tc1", "title": "gopress.site_inspect_architecture", "status": "in_progress"},
				},
			})
			// Request permission for a mutating action -> GoPress bridges to HITL approval!
			write(map[string]any{
				"jsonrpc": "2.0",
				"id":      9001,
				"method":  "session/request_permission",
				"params": map[string]any{
					"sessionId": "acp_sess_99",
					"toolCall":  map[string]any{"toolCallId": "tc2", "title": "Write plugins/acp-demo/acp-demo.php", "kind": "edit"},
					"options": []map[string]any{
						{"optionId": "allow_once", "kind": "allow_once"},
						{"optionId": "reject_once", "kind": "reject_once"},
					},
				},
			})
			// Wait for permission response from GoPress host
			sc.Scan()
			write(map[string]any{
				"jsonrpc": "2.0",
				"method":  "session/update",
				"params": map[string]any{
					"sessionId": "acp_sess_99",
					"update": map[string]any{
						"sessionUpdate": "agent_message_chunk",
						"content":       map[string]any{"type": "text", "text": fmt.Sprintf("ACP completed cleanly (mcp_injected=%v).", sawMCP)},
					},
				},
			})
			write(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"stopReason": "end_turn"}})
			os.Exit(0)
		}
	}
	os.Exit(0)
}

func TestACPSubprocessAndSSEStreaming(t *testing.T) {
	t.Setenv("GOPRESS_RUN_ACP_MOCK", "1")
	ctx := context.Background()
	orch, eng, adminUser, _ := setupAgentHarnessTest(t)
	orch.RegisterREST(eng.REST)
	orch.SetACPCommand(os.Args[0], "-test.run=TestHelperACPProcess")

	nonce := eng.Auth.CreateNonce("wp_rest", adminUser.ID, "", time.Now())
	bodyBytes, _ := json.Marshal(map[string]any{
		"mode":    "developer",
		"harness": "opencode",
		"message": "Inspect architecture via ACP",
	})
	httpReq := httptest.NewRequest(http.MethodPost, "/wp-json/gopress/v1/agent/stream", bytes.NewReader(bodyBytes))
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("X-WP-Nonce", nonce)
	rec := httptest.NewRecorder()

	eng.REST.ServeREST(ctx, "/gopress/v1/agent/stream", rec, httpReq, adminUser)
	if rec.Code != 200 {
		t.Fatalf("expected HTTP 200 SSE stream, got %d: %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/event-stream") {
		t.Fatalf("expected text/event-stream content type, got %q", ct)
	}
	sse := rec.Body.String()
	for _, want := range []string{
		"event: session",
		"event: tool_start",
		"event: approval_required",
		"event: token",
		"mcp_injected=true",
		"event: done",
	} {
		if !strings.Contains(sse, want) {
			t.Fatalf("expected SSE stream to contain %q, got:\n%s", want, sse)
		}
	}
}
