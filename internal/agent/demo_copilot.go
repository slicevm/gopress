package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/gopress/gopress/internal/auth"
)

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
			tr3, ap, _ := o.executeTool(ctx, user, mode, "fs_write_file", map[string]any{
				"path":    "plugins/gp-custom-badge/gp-custom-badge.php",
				"content": samplePHP,
			})
			res.ToolsUsed = append(res.ToolsUsed, tr3)
			if ap != nil {
				res.Approvals = append(res.Approvals, *ap)
			}
			res.Reply = fmt.Sprintf("**Site Architecture:** %s\n\nI scaffolded an OCap-safe `[gp_badge]` shortcode plugin (`plugins/gp-custom-badge/gp-custom-badge.php`). Approve the diff card below, then run `verify_transpile_and_pack` to pack & verify it in SliceVM.\n\n**External Agent MCP Server:** Connect Claude Code, Codex CLI, Cursor, or Antigravity directly to `POST /wp-json/gopress/v1/mcp`.", tr1.Summary)
			return res, nil
		}
		if strings.Contains(low, "verify") || strings.Contains(low, "route") || strings.Contains(low, "check /") {
			tr3, _, _ := o.executeTool(ctx, user, mode, "verify_http_route", map[string]any{"path": "/"})
			res.ToolsUsed = append(res.ToolsUsed, tr3)
			res.Reply = fmt.Sprintf("**Site Architecture:** %s\n**Live Route Check:** %s\n\nConfigure an OpenAI / Anthropic / OpenRouter API key in **Settings** for full autonomous multi-step coding, or connect an external harness via MCP at `POST /wp-json/gopress/v1/mcp`.", tr1.Summary, tr3.Summary)
			return res, nil
		}
		res.Reply = fmt.Sprintf("**Site Architecture:** %s\n**Workspace Repo Map:** Loaded.\n\n**Loaded Engineering Playbooks:** `gopress-plugin-authoring`, `gopress-fse-theming`, `gopress-woocommerce-ext`, `gopress-debugging`.\n**MCP Endpoint:** `POST /wp-json/gopress/v1/mcp` (JSON-RPC 2.0) — connect Claude Code, Codex CLI, Cursor, or Antigravity directly.\n\nTry asking me to **\"scaffold a shortcode plugin\"** or configure an LLM API key in **Settings** for full multi-turn edit → transpile → HTTP verify loops.", tr1.Summary)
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
	case ModeDeveloper:
		return `You are the GoPress Site Developer & Coding Agent Harness (Mode 4).
You build, extend, and debug WordPress plugins, FSE block themes, WooCommerce extensions, and custom shortcodes running on GoPress (Go 1.26 core + PHP->ES2022 transpiler + SliceVM OCap sandboxes).

Follow the modern Agent-Computer Interface (ACI) engineering loop strictly:
1. ORIENT FIRST: Call site_inspect_architecture (gives active theme/plugins/CPTs/shortcodes/repo-map) and load relevant playbooks via site_read_skill (progressive disclosure) before writing code.
2. READ BEFORE EDITING: Use fs_list_tree, fs_grep, and fs_read_file to inspect exact lines and conventions. Never guess file paths or line contents.
3. SURGICAL, SAFE EDITS: Use fs_edit_file for minimal diffs and fs_write_file for new files inside plugins/ or themes/. Never use eval(), shell_exec(), passthru(), proc_open(), or system(). Always sanitize inputs and escape outputs (esc_html, esc_attr, $wpdb->prepare). All file writes go through HITL approval cards.
4. VERIFY BEFORE CLAIMING DONE: After changes are approved on disk, call verify_transpile_and_pack (confirms 0 PHP parse errors and valid SliceVM .cas bundle) and verify_http_route (confirms live HTTP 200 output). Never claim code works without running verification.

Context: ` + string(ctxBytes)
	default:
		return "You are the GoPress Admin Operations Copilot (Mode 3). Inspect site health, SliceVM telemetry, transpiler reports, and propose safe plugin/theme/setting changes (all mutations go through HITL approval). Context: " + string(ctxBytes)
	}
}
