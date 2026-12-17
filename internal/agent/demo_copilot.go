package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/gopress/gopress/internal/auth"
)

func (o *Orchestrator) runBuiltinDemoTurn(ctx context.Context, user *auth.User, mode Mode, prompt string, uiCtx map[string]any) (*ChatResult, error) {
	res := &ChatResult{Mode: mode, Provider: "local-copilot (configure Anthropic/Gemini/OpenAI key in Settings or select OpenCode ACP)"}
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
			res.Reply = fmt.Sprintf("Connected to session `%s` via ephemeral credential vault and inventoried the WordPress site:\n```json\n%s\n```\nAdd an Anthropic, Gemini, or OpenAI API key in **Settings** to enable autonomous PHP gap analysis & custom adapter synthesis.", jobID, string(b))
			return res, nil
		}
		tr, _, _ := o.executeTool(ctx, user, mode, "importer_inspect_report", map[string]any{})
		res.ToolsUsed = append(res.ToolsUsed, tr)
		res.Reply = "Enter your remote **SFTP/FTP + Database** (or Local WordPress path) details in the Importer form to create an ephemeral session, then click **Inspect & Port**. Current local transpiler status: " + tr.Summary
		return res, nil

	case ModeEditor:
		if strings.Contains(low, "theme.json") || strings.Contains(low, "fse") || strings.Contains(low, "template") {
			tr1, _, _ := o.executeTool(ctx, user, mode, "editor_read_theme_json", map[string]any{})
			tr2, _, _ := o.executeTool(ctx, user, mode, "editor_read_fse_template", map[string]any{"kind": "wp_template"})
			res.ToolsUsed = append(res.ToolsUsed, tr1, tr2)
			res.Reply = fmt.Sprintf("**FSE Theme Inspection:** %s · %s\n\nI can read and propose HITL updates to `theme.json` design tokens, `templates/*.html`, `parts/*.html`, posts/CPTs, media, and taxonomies.", tr1.Summary, tr2.Summary)
			return res, nil
		}
		if strings.Contains(low, "media") || strings.Contains(low, "image") {
			tr, _, _ := o.executeTool(ctx, user, mode, "editor_list_media", map[string]any{"limit": 10})
			res.ToolsUsed = append(res.ToolsUsed, tr)
			res.Reply = fmt.Sprintf("**Media Library:** %s. Ask me to embed any attachment into a Gutenberg post or draft a new page.", tr.Summary)
			return res, nil
		}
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
			res.Reply = fmt.Sprintf("I inspected Post #%d and prepared a suggested ACF metadata update below (Accept or Reject). Configure an Anthropic / Gemini / OpenAI key in **Settings** for full block drafting.", postID)
			return res, nil
		}
		tr, _, _ := o.executeTool(ctx, user, mode, "editor_list_posts", map[string]any{"post_type": "post", "limit": 10})
		res.ToolsUsed = append(res.ToolsUsed, tr)
		res.Reply = "Editor Mode is active (`edit_posts` scope — posts/CPTs, taxonomies, media library, and FSE `theme.json` / templates). Open any post or ask me to inspect FSE templates, media, or create a draft."
		return res, nil

	case ModeDeveloper:
		tr1, _, _ := o.executeTool(ctx, user, mode, "site_inspect_architecture", map[string]any{})
		tr2, _, _ := o.executeTool(ctx, user, mode, "fs_list_tree", map[string]any{})
		res.ToolsUsed = append(res.ToolsUsed, tr1, tr2)
		if strings.Contains(low, "scaffold") || strings.Contains(low, "create plugin") || strings.Contains(low, "shortcode") {
			samplePHP := `<?php
/**
 * Plugin Name: GoPress Custom Badge Shortcode
 * Description: OCap-safe custom badge shortcode scaffolded by GoPress Developer Harness.
 * Version: 1.0.0
 */
if (!defined('ABSPATH')) { exit; }

add_shortcode('gp_badge', function($atts = [], $content = '') {
    $a = shortcode_atts(['tone' => 'info'], $atts);
    $tone = esc_attr($a['tone']);
    $label = esc_html($content !== '' ? $content : 'GoPress Powered');
    return '<span class="gp-badge gp-badge--' . $tone . '">' . $label . '</span>';
});
`
			tr3, _, _ := o.executeTool(ctx, user, mode, "fs_write_file", map[string]any{
				"path":    "plugins/gp-custom-badge/gp-custom-badge.php",
				"content": samplePHP,
				"staged":  true,
			})
			tr4, _, _ := o.executeTool(ctx, user, mode, "workspace_checkpoint", map[string]any{"name": "scaffold-v1"})
			tr5, ap, _ := o.executeTool(ctx, user, mode, "stage_promote", map[string]any{})
			res.ToolsUsed = append(res.ToolsUsed, tr3, tr4, tr5)
			if ap != nil {
				res.Approvals = append(res.Approvals, *ap)
			}
			res.Reply = fmt.Sprintf("**Site Architecture:** %s\n\nI staged an OCap-safe `[gp_badge]` shortcode plugin (`plugins/gp-custom-badge/gp-custom-badge.php`), saved checkpoint `scaffold-v1`, and queued one atomic **Promote & Hot-Deploy** diff card below.\n\n**External Harnesses:** Connect **OpenCode (`opencode acp`)**, **Claude Code**, **Codex CLI**, or **Cursor** via `POST /wp-json/gopress/v1/mcp` or `gopress-mcp`.", tr1.Summary)
			return res, nil
		}
		if strings.Contains(low, "verify") || strings.Contains(low, "route") || strings.Contains(low, "check /") {
			tr3, _, _ := o.executeTool(ctx, user, mode, "verify_http_route", map[string]any{"path": "/"})
			res.ToolsUsed = append(res.ToolsUsed, tr3)
			res.Reply = fmt.Sprintf("**Site Architecture:** %s\n**Live Route Check:** %s\n\nConfigure Anthropic / Gemini / OpenAI in **Settings**, or switch to an external ACP harness (OpenCode / Claude / Codex) for autonomous edit → SliceVM test → hot-deploy loops.", tr1.Summary, tr3.Summary)
			return res, nil
		}
		res.Reply = fmt.Sprintf("**Site Architecture:** %s\n**Staging Workspace + SliceVM Test Runner:** Ready (`fs_*` with `staged: true` → `verify_transpile_and_pack` / `verify_pack_ts_plugin` / `verify_run_plugin_test` → `stage_promote`).\n**Full-Scope MCP:** `POST /wp-json/gopress/v1/mcp` (Developer + Editor + Admin + Importer) + `gopress-mcp` stdio bridge.\n\nTry **\"Scaffold a custom shortcode plugin\"** or select an external ACP harness above.", tr1.Summary)
		return res, nil

	default: // ModeAdmin
		tr1, _, _ := o.executeTool(ctx, user, mode, "admin_site_health", map[string]any{})
		tr2, _, _ := o.executeTool(ctx, user, mode, "admin_xray_traces", map[string]any{"limit": 10})
		res.ToolsUsed = append(res.ToolsUsed, tr1, tr2)
		if strings.Contains(low, "purge") || strings.Contains(low, "cache") {
			tr3, _, _ := o.executeTool(ctx, user, mode, "admin_purge_caches", map[string]any{})
			res.ToolsUsed = append(res.ToolsUsed, tr3)
			res.Reply = fmt.Sprintf("**Site Health:** %s\n**Cache Action:** %s", tr1.Summary, tr3.Summary)
			return res, nil
		}
		if strings.Contains(low, "title") || strings.Contains(low, "blogname") {
			tr3, ap, _ := o.executeTool(ctx, user, mode, "admin_update_setting", map[string]any{"name": "blogname", "value": "GoPress 2026 Showcase"})
			res.ToolsUsed = append(res.ToolsUsed, tr3)
			if ap != nil {
				res.Approvals = append(res.Approvals, *ap)
			}
		}
		res.Reply = fmt.Sprintf("**Site Health:** %s\n**X-Ray & Caches:** %s\n\nI can inspect plugins/sandboxes, OCap policies, users, X-Ray traces, purge caches, and propose HITL setting/policy updates.", tr1.Summary, tr2.Summary)
		return res, nil
	}
}

func (o *Orchestrator) systemPromptForMode(mode Mode, uiCtx map[string]any) string {
	ctxBytes, _ := json.Marshal(uiCtx)
	switch mode {
	case ModeImporter:
		return "You are the GoPress Site Importer Agent (Mode 1). Help the user import remote WordPress sites via SFTP/FTP + DB, transpile themes & plugins into SliceVM .cas bundles, and verify parity. Never ask the user to paste passwords into chat; always use the vaulted job_id. Context: " + string(ctxBytes)
	case ModeEditor:
		return `You are the GoPress Editorial & FSE Design Copilot (Mode 2, strictly scoped to edit_posts).
You can list/read/search posts & CPTs, create new drafts (editor_create_post), propose Gutenberg block & ACF edits (editor_propose_edit), manage taxonomies (editor_manage_terms), browse the Media Library (editor_list_media), and inspect/edit Full Site Editing theme.json & block templates/parts (editor_read_theme_json, editor_propose_theme_json_edit, editor_read_fse_template, editor_propose_fse_template_edit).
Always ground edits in live site content before proposing changes. All writes go through Accept/Reject cards. Context: ` + string(ctxBytes)
	case ModeDeveloper:
		return `You are the GoPress Site Developer & Coding Agent Harness (Mode 4).
You build, extend, test, and debug PHP WordPress plugins, GoPress Native TypeScript (.cas) plugins, FSE block themes, and WooCommerce extensions running on GoPress (Go core + PHP->ES2022 transpiler + SliceVM OCap MicroVMs).

Follow the battle-tested SWE Staging -> Test -> Atomic Hot-Deploy loop strictly:
1. ORIENT FIRST: Call site_inspect_architecture and load relevant playbooks via site_read_skill (gopress-plugin-authoring, gopress-native-ts-plugins, gopress-fse-theming, gopress-woocommerce-ext, gopress-debugging).
2. READ BEFORE EDITING: Use fs_list_tree, fs_grep, and fs_read_file to inspect exact lines and conventions.
3. STAGE MULTI-FILE EDITS FREELY: Pass staged=true on fs_write_file, fs_edit_file, fs_delete_file, and fs_move_file so you can author & refactor across multiple files inside the isolated per-session staging sandbox without touching production. Use workspace_checkpoint before risky refactors and workspace_rollback if tests regress. Never use eval(), shell_exec(), passthru(), proc_open(), or system().
4. COMPILE & TEST IN EPHEMERAL SLICEVM: Run verify_transpile_and_pack (PHP) or verify_pack_ts_plugin (Native TS) AND verify_run_plugin_test (executes real PHP/TS tests inside an isolated zero-trust SliceVM MicroVM) + verify_http_route. Fix all failures autonomously before finishing.
5. ONE ATOMIC DEPLOY GATE: Call workspace_diff to review all changes, then call stage_promote to present ONE unified diff + verified test badge for Approve & Hot-Deploy!

Context: ` + string(ctxBytes)
	default:
		return `You are the GoPress Admin Operations Copilot (Mode 3, manage_options).
Inspect site health (admin_site_health), X-Ray HTTP/SQL traces & cache hit ratios (admin_xray_traces), warm SliceVM plugin sandboxes (admin_list_plugins), transpiler coverage (admin_transpiler_xray), and users (admin_list_users). You can purge caches (admin_purge_caches) and propose HITL-gated plugin toggles, general setting updates, and SliceVM OCap capability policy edits (admin_update_ocap_policy). Context: ` + string(ctxBytes)
	}
}
