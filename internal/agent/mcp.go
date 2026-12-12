package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/gopress/gopress/internal/rest"
)

// handleMCPHTTP implements a standards-compliant Model Context Protocol (MCP) JSON-RPC 2.0 server
// at POST /wp-json/gopress/v1/mcp so external frontier coding harnesses (Claude Code, Codex CLI,
// Cursor, Windsurf, Antigravity) can directly inspect, extend, transpile, and verify a live GoPress site!
func (o *Orchestrator) handleMCPHTTP(ctx context.Context, req *rest.Request) (*rest.Response, error) {
	if errResp := o.requireModeAuth(req, ModeDeveloper, false); errResp != nil {
		return errResp, nil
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
			},
			"serverInfo": map[string]any{
				"name":    "gopress-mcp",
				"version": "1.0.0",
			},
		})

	case "tools/list":
		defs := o.toolsForMode(ModeDeveloper)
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
		allowed := make(map[string]bool)
		for _, t := range o.toolsForMode(ModeDeveloper) {
			allowed[t.Function.Name] = true
		}
		if !allowed[toolName] {
			return rpcErr(-32602, fmt.Sprintf("tool %q not available on gopress-mcp", toolName))
		}
		trace, approval, out := o.executeTool(ctx, req.User, ModeDeveloper, toolName, args)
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

	case "resources/list":
		skills := ListSkills()
		resources := make([]map[string]any, 0, len(skills)+1)
		resources = append(resources, map[string]any{
			"uri":         "gopress://site/architecture",
			"name":        "Live GoPress Site Architecture & Repo Map",
			"mimeType":    "application/json",
			"description": "Active theme, plugins, CPTs, shortcodes, REST namespaces, and workspace tree.",
		})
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
