package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/gopress/gopress/internal/auth"
	"github.com/gopress/gopress/internal/content"
	"github.com/gopress/gopress/internal/importer"
	"github.com/gopress/gopress/internal/query"
)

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
	case ModeDeveloper:
		return []ToolDef{
			fn("site_inspect_architecture", "Inspect live GoPress architecture: active/parent theme, active plugins, CPTs, shortcodes, REST namespaces, workspace repo map, and available GoPress engineering skills.", map[string]any{}, nil),
			fn("site_read_skill", "Load a GoPress progressive-disclosure engineering skill playbook (e.g. gopress-plugin-authoring, gopress-fse-theming, gopress-woocommerce-ext, gopress-debugging).",
				map[string]any{"name": map[string]any{"type": "string"}}, []string{"name"}),
			fn("fs_list_tree", "List files and directories inside the jailed site workspace (plugins/ or themes/). Leave path empty for the full workspace repo map.",
				map[string]any{"path": map[string]any{"type": "string"}, "max_depth": map[string]any{"type": "integer"}}, nil),
			fn("fs_grep", "Search for a regex or literal string across site plugins/ or themes/ files (returns file, line number, and snippet).",
				map[string]any{"pattern": map[string]any{"type": "string"}, "path": map[string]any{"type": "string"}}, []string{"pattern"}),
			fn("fs_read_file", "Read numbered lines from a file inside plugins/ or themes/ (max 250 lines per call).",
				map[string]any{"path": map[string]any{"type": "string"}, "start_line": map[string]any{"type": "integer"}, "end_line": map[string]any{"type": "integer"}}, []string{"path"}),
			fn("fs_edit_file", "Propose an exact search/replace patch to an existing file in plugins/ or themes/ (gated behind HITL approval).",
				map[string]any{"path": map[string]any{"type": "string"}, "target": map[string]any{"type": "string"}, "replacement": map[string]any{"type": "string"}}, []string{"path", "target", "replacement"}),
			fn("fs_write_file", "Propose creating or overwriting a file in plugins/ or themes/ with OCap static safety checks (gated behind HITL approval).",
				map[string]any{"path": map[string]any{"type": "string"}, "content": map[string]any{"type": "string"}}, []string{"path", "content"}),
			fn("verify_transpile_and_pack", "Run GoPress PHP->ES2022 transpiler & SliceVM .cas packer on a plugin or theme to verify zero parse errors and bundle size.",
				map[string]any{"kind": map[string]any{"type": "string", "enum": []string{"plugin", "theme"}}, "slug": map[string]any{"type": "string"}}, []string{"slug"}),
			fn("verify_http_route", "Execute a live in-process HTTP GET against GoPress (e.g. '/', '/shop/', '/wp-json/wp/v2/posts') and inspect status, headers, and HTML preview.",
				map[string]any{"path": map[string]any{"type": "string"}}, []string{"path"}),
			fn("admin_transpiler_xray", "Read transpiler compatibility metrics (clean files, unsupported nodes, top API calls).", map[string]any{}, nil),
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

	case "site_inspect_architecture", "site_read_skill", "fs_list_tree", "fs_read_file", "fs_grep", "fs_edit_file", "fs_write_file", "verify_transpile_and_pack", "verify_http_route":
		return o.executeCodingTool(ctx, user, mode, name, args)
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

	case "fs_edit_file", "fs_write_file":
		return o.executeApprovedCodingMutation(ap)
	}
	return nil, fmt.Errorf("unsupported approved mutation: %s", ap.Tool)
}
