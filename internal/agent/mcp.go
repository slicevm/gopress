package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/gopress/gopress/internal/auth"
	"github.com/gopress/gopress/internal/rest"
	"github.com/gopress/gopress/internal/version"
)

// mcpAllowedModes returns the agent modes an authenticated WordPress user is permitted to invoke over MCP,
// optionally narrowed by `?modes=editor,admin,developer`. Strictly enforces WordPress RBAC!
func mcpAllowedModes(user *auth.User, filterParam string) []Mode {
	if user == nil {
		return nil
	}
	canAdmin := user.Can("manage_options")
	canEdit := user.Can("edit_posts")

	requested := map[Mode]bool{}
	if strings.TrimSpace(filterParam) != "" {
		for _, tok := range strings.Split(strings.ToLower(filterParam), ",") {
			tok = strings.TrimSpace(tok)
			if tok != "" {
				requested[Mode(tok)] = true
			}
		}
	}
	want := func(m Mode) bool {
		return len(requested) == 0 || requested[m]
	}

	var modes []Mode
	if canAdmin && want(ModeDeveloper) {
		modes = append(modes, ModeDeveloper)
	}
	if canEdit && want(ModeEditor) {
		modes = append(modes, ModeEditor)
	}
	if canAdmin && want(ModeAdmin) {
		modes = append(modes, ModeAdmin)
	}
	if canAdmin && want(ModeImporter) {
		modes = append(modes, ModeImporter)
	}
	return modes
}

func (o *Orchestrator) mcpToolsForUser(user *auth.User, filterParam string) ([]ToolDef, map[string]Mode) {
	modes := mcpAllowedModes(user, filterParam)
	seen := map[string]bool{}
	owner := map[string]Mode{}
	var out []ToolDef
	for _, m := range modes {
		for _, td := range o.toolsForMode(m) {
			if seen[td.Function.Name] {
				continue
			}
			seen[td.Function.Name] = true
			owner[td.Function.Name] = m
			out = append(out, td)
		}
	}
	return out, owner
}

type mcpPromptDef struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Template    string `json:"-"`
}

var builtinMCPPrompts = []mcpPromptDef{
	{
		Name:        "build-php-plugin",
		Description: "Scaffold, transpile, test in SliceVM, and stage-promote a new OCap-safe WordPress PHP plugin.",
		Template:    "1. Call site_inspect_architecture and site_read_skill(name='gopress-plugin-authoring').\n2. Write plugin files using fs_write_file(..., staged=true) under plugins/<slug>/.\n3. Call verify_transpile_and_pack(kind='plugin', slug='<slug>') and verify_run_plugin_test(slug='<slug>', language='php').\n4. Fix any issues until green, then call stage_promote() for atomic hot-deploy.",
	},
	{
		Name:        "build-native-ts-plugin",
		Description: "Author, syntax-check, pack, and Time-Travel test a GoPress Native TypeScript plugin (.cas).",
		Template:    "1. Call site_read_skill(name='gopress-native-ts-plugins').\n2. Write plugins/<slug>/index.ts, plugin.json, and <slug>.test.ts with staged=true.\n3. Run verify_pack_ts_plugin(slug='<slug>') and verify_run_plugin_test(slug='<slug>', language='ts').\n4. Call stage_promote() once all SliceVM tests pass.",
	},
	{
		Name:        "audit-site-performance",
		Description: "Inspect GoPress X-Ray traces, cache hit rates, active sandboxes, and transpiler coverage.",
		Template:    "1. Call admin_site_health, admin_xray_traces, admin_list_plugins, and admin_transpiler_xray.\n2. Identify slow routes, MemoCache/PageCache misses, or overly permissive OCap policies.\n3. Propose targeted optimizations.",
	},
	{
		Name:        "edit-fse-theme",
		Description: "Inspect and update Full Site Editing theme.json tokens, block templates, and content safely.",
		Template:    "1. Call editor_read_theme_json and editor_read_fse_template.\n2. Propose validated updates via editor_propose_theme_json_edit or editor_propose_fse_template_edit.\n3. Verify rendered output via verify_http_route.",
	},
}

// handleMCPHTTP implements a standards-compliant Model Context Protocol (MCP) JSON-RPC 2.0 server
// at POST /wp-json/gopress/v1/mcp exposing Developer, Editor, Admin, and Importer capabilities
// strictly gated by the authenticated user's WordPress permissions.
func (o *Orchestrator) handleMCPHTTP(ctx context.Context, req *rest.Request) (*rest.Response, error) {
	if req.User == nil {
		return &rest.Response{Status: 401, Data: map[string]any{"error": "authentication required"}}, nil
	}
	modes := mcpAllowedModes(req.User, req.Query["modes"])
	if len(modes) == 0 {
		return &rest.Response{Status: 403, Data: map[string]any{"error": "insufficient WordPress capabilities for MCP access"}}, nil
	}

	id := req.Body["id"]
	method := strField(req.Body, "method")
	params, _ := req.Body["params"].(map[string]any)
	if params == nil {
		params = map[string]any{}
	}

	rpcOK := func(result any) (*rest.Response, error) {
		return &rest.Response{
			Status: 200,
			Data: map[string]any{
				"jsonrpc": "2.0",
				"id":      id,
				"result":  result,
			},
		}, nil
	}
	rpcErr := func(code int, msg string) (*rest.Response, error) {
		return &rest.Response{
			Status: 200,
			Data: map[string]any{
				"jsonrpc": "2.0",
				"id":      id,
				"error": map[string]any{
					"code":    code,
					"message": msg,
				},
			},
		}, nil
	}

	switch method {
	case "initialize":
		return rpcOK(map[string]any{
			"protocolVersion": "2024-11-05",
			"capabilities": map[string]any{
				"tools":     map[string]any{"listChanged": false},
				"resources": map[string]any{"subscribe": false, "listChanged": false},
				"prompts":   map[string]any{"listChanged": false},
			},
			"serverInfo": map[string]any{
				"name":    "gopress-mcp",
				"version": version.Version,
			},
		})

	case "notifications/initialized", "ping":
		return rpcOK(map[string]any{})

	case "tools/list":
		defs, _ := o.mcpToolsForUser(req.User, req.Query["modes"])
		mcpTools := make([]map[string]any, 0, len(defs))
		for _, d := range defs {
			mcpTools = append(mcpTools, map[string]any{
				"name":        d.Function.Name,
				"description": d.Function.Description,
				"inputSchema": d.Function.Parameters,
			})
		}
		return rpcOK(map[string]any{"tools": mcpTools})

	case "tools/call":
		toolName := strField(params, "name")
		args, _ := params["arguments"].(map[string]any)
		if args == nil {
			args = map[string]any{}
		}
		_, ownerMap := o.mcpToolsForUser(req.User, req.Query["modes"])
		toolMode, ok := ownerMap[toolName]
		if !ok {
			return rpcErr(-32602, fmt.Sprintf("tool %q not permitted or not available on gopress-mcp for user %s", toolName, req.User.Login))
		}
		callCtx := ctx
		if sid := strings.TrimSpace(req.Headers["x-gopress-session"]); sid != "" {
			callCtx = withAgentSessionID(callCtx, sid)
		}
		trace, approval, out := o.executeTool(callCtx, req.User, toolMode, toolName, args)
		payload := map[string]any{"trace": trace, "data": out}
		if approval != nil {
			payload["pending_approval"] = approval
		}
		raw, _ := json.MarshalIndent(payload, "", "  ")
		return rpcOK(map[string]any{
			"content": []map[string]any{
				{"type": "text", "text": string(raw)},
			},
			"isError": trace.Status == "error" || trace.Status == "blocked",
		})

	case "prompts/list":
		out := make([]map[string]any, 0, len(builtinMCPPrompts))
		for _, p := range builtinMCPPrompts {
			out = append(out, map[string]any{
				"name":        p.Name,
				"description": p.Description,
			})
		}
		return rpcOK(map[string]any{"prompts": out})

	case "prompts/get":
		pName := strField(params, "name")
		for _, p := range builtinMCPPrompts {
			if p.Name == pName {
				return rpcOK(map[string]any{
					"description": p.Description,
					"messages": []map[string]any{
						{
							"role":    "user",
							"content": map[string]any{"type": "text", "text": p.Template},
						},
					},
				})
			}
		}
		return rpcErr(-32602, fmt.Sprintf("prompt not found: %s", pName))

	case "resources/list":
		skills := ListSkills()
		resources := make([]map[string]any, 0, len(skills)+2)
		if req.User.Can("manage_options") {
			resources = append(resources, map[string]any{
				"uri":         "gopress://site/architecture",
				"name":        "Live GoPress Site Architecture & Repo Map",
				"mimeType":    "application/json",
				"description": "Active theme, plugins, CPTs, shortcodes, REST namespaces, and workspace tree.",
			})
		}
		for _, s := range skills {
			resources = append(resources, map[string]any{
				"uri":         "gopress://skills/" + s["name"],
				"name":        s["name"],
				"mimeType":    "text/markdown",
				"description": s["description"],
			})
		}
		return rpcOK(map[string]any{"resources": resources})

	case "resources/read":
		uri := strField(params, "uri")
		if uri == "gopress://site/architecture" {
			if !req.User.Can("manage_options") {
				return rpcErr(-32001, "manage_options capability required for site architecture resource")
			}
			_, _, data := o.executeCodingTool(ctx, req.User, ModeDeveloper, "site_inspect_architecture", map[string]any{})
			raw, _ := json.MarshalIndent(data, "", "  ")
			return rpcOK(map[string]any{
				"contents": []map[string]any{
					{"uri": uri, "mimeType": "application/json", "text": string(raw)},
				},
			})
		}
		if strings.HasPrefix(uri, "gopress://skills/") {
			name := strings.TrimPrefix(uri, "gopress://skills/")
			if doc, ok := ReadSkill(name); ok {
				return rpcOK(map[string]any{
					"contents": []map[string]any{
						{"uri": uri, "mimeType": "text/markdown", "text": doc.Content},
					},
				})
			}
		}
		return rpcErr(-32002, fmt.Sprintf("resource not found: %s", uri))

	default:
		return rpcErr(-32601, fmt.Sprintf("unsupported MCP method: %s", method))
	}
}
