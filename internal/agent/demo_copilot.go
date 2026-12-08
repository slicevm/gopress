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
