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
			fn("editor_list_posts", "List posts, pages, or custom post types with optional status and search filters.",
				map[string]any{
					"post_type": map[string]any{"type": "string"},
					"status":    map[string]any{"type": "string"},
					"search":    map[string]any{"type": "string"},
					"limit":     map[string]any{"type": "integer"},
				}, nil),
			fn("editor_get_post", "Read a post or page by ID including Gutenberg content and ACF custom fields.",
				map[string]any{"post_id": map[string]any{"type": "integer"}}, []string{"post_id"}),
			fn("editor_search_posts", "Search existing posts/pages on this site for internal links or tone matching.",
				map[string]any{"query": map[string]any{"type": "string"}}, nil),
			fn("editor_create_post", "Propose creating a new post, page, or custom post type with Gutenberg block markup (HITL Accept/Reject).",
				map[string]any{
					"title":     map[string]any{"type": "string"},
					"content":   map[string]any{"type": "string"},
					"excerpt":   map[string]any{"type": "string"},
					"post_type": map[string]any{"type": "string"},
					"status":    map[string]any{"type": "string", "enum": []string{"draft", "publish", "pending", "private"}},
				}, []string{"title"}),
			fn("editor_propose_edit", "Propose updated title, Gutenberg block content, or ACF metadata as an Accept/Reject draft card.",
				map[string]any{
					"post_id":          map[string]any{"type": "integer"},
					"title":            map[string]any{"type": "string"},
					"content":          map[string]any{"type": "string"},
					"article_subtitle": map[string]any{"type": "string"},
					"reading_minutes":  map[string]any{"type": "string"},
				}, []string{"post_id"}),
			fn("editor_manage_terms", "List, create, or assign WordPress categories, tags, or custom taxonomy terms.",
				map[string]any{
					"action":   map[string]any{"type": "string", "enum": []string{"list", "create", "assign"}},
					"taxonomy": map[string]any{"type": "string"},
					"name":     map[string]any{"type": "string"},
					"slug":     map[string]any{"type": "string"},
					"post_id":  map[string]any{"type": "integer"},
					"terms":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				}, []string{"action"}),
			fn("editor_list_media", "Search WordPress Media Library attachments (URLs, alt text, MIME types) for embedding in Gutenberg blocks.",
				map[string]any{"search": map[string]any{"type": "string"}, "limit": map[string]any{"type": "integer"}}, nil),
			fn("editor_read_theme_json", "Read the active FSE theme's theme.json v2/v3 design tokens (palette, typography, spacing, layout).", map[string]any{}, nil),
			fn("editor_propose_theme_json_edit", "Propose an updated FSE theme.json JSON document (HITL Accept/Reject).",
				map[string]any{"theme_json": map[string]any{"type": "string"}}, []string{"theme_json"}),
			fn("editor_read_fse_template", "List or read active FSE block templates (templates/*.html) or template parts (parts/*.html).",
				map[string]any{"kind": map[string]any{"type": "string", "enum": []string{"wp_template", "wp_template_part"}}, "slug": map[string]any{"type": "string"}}, nil),
			fn("editor_propose_fse_template_edit", "Propose updating an FSE block template or template part override (HITL Accept/Reject).",
				map[string]any{
					"kind":    map[string]any{"type": "string", "enum": []string{"wp_template", "wp_template_part"}},
					"slug":    map[string]any{"type": "string"},
					"title":   map[string]any{"type": "string"},
					"content": map[string]any{"type": "string"},
				}, []string{"slug", "content"}),
		}
	case ModeAdmin:
		return []ToolDef{
			fn("admin_site_health", "Inspect GoPress site health, DB counts, SliceVM isolate telemetry, active theme/plugins, and recent traces.", map[string]any{}, nil),
			fn("admin_transpiler_xray", "Read transpiler compatibility metrics (clean files, unsupported nodes, top API calls).", map[string]any{}, nil),
			fn("admin_xray_traces", "Inspect recent GoPress HTTP request traces, SQL query counts, latency, and L1/Valkey/MemoCache hit rates.",
				map[string]any{"limit": map[string]any{"type": "integer"}}, nil),
			fn("admin_list_plugins", "List active plugins, warm SliceVM sandbox telemetry, fuel/memory caps, shortcodes, and REST namespaces.", map[string]any{}, nil),
			fn("admin_toggle_plugin", "Propose activating or deactivating a WordPress plugin (requires human approval).",
				map[string]any{"file": map[string]any{"type": "string"}, "active": map[string]any{"type": "boolean"}}, []string{"file", "active"}),
			fn("admin_update_ocap_policy", "Propose updating a plugin's SliceVM zero-trust OCap capability policy (allow_net, fuel_limit, memory_mb, allow_db_write, allow_mail).",
				map[string]any{
					"slug":           map[string]any{"type": "string"},
					"allow_net":      map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"fuel_limit":     map[string]any{"type": "integer"},
					"memory_mb":      map[string]any{"type": "integer"},
					"allow_db_write": map[string]any{"type": "boolean"},
					"allow_mail":     map[string]any{"type": "boolean"},
				}, []string{"slug"}),
			fn("admin_purge_caches", "Purge GoPress L1/Valkey PageCache, MemoCache, and ObjectCache immediately.", map[string]any{}, nil),
			fn("admin_list_users", "List WordPress users and their roles (strictly read-only, zero password hashes).", map[string]any{}, nil),
			fn("admin_update_setting", "Propose updating a WordPress general option like blogname or blogdescription (requires human approval).",
				map[string]any{"name": map[string]any{"type": "string"}, "value": map[string]any{"type": "string"}}, []string{"name", "value"}),
		}
	case ModeDeveloper:
		return []ToolDef{
			fn("site_inspect_architecture", "Inspect live GoPress architecture: active/parent theme, active plugins, CPTs, shortcodes, REST namespaces, workspace repo map, available skills, and external ACP harnesses.", map[string]any{}, nil),
			fn("site_read_skill", "Load a GoPress progressive-disclosure engineering skill playbook (e.g. gopress-plugin-authoring, gopress-native-ts-plugins, gopress-fse-theming, gopress-woocommerce-ext, gopress-debugging).",
				map[string]any{"name": map[string]any{"type": "string"}}, []string{"name"}),
			fn("fs_list_tree", "List files and directories inside the jailed site workspace (plugins/ or themes/, overlaid with staging edits).",
				map[string]any{"path": map[string]any{"type": "string"}, "max_depth": map[string]any{"type": "integer"}}, nil),
			fn("fs_grep", "Search for a regex or literal string across site plugins/ or themes/ files (including staged edits).",
				map[string]any{"pattern": map[string]any{"type": "string"}, "path": map[string]any{"type": "string"}}, []string{"pattern"}),
			fn("fs_read_file", "Read numbered lines from a file inside plugins/ or themes/ (reads staging overlay first if modified).",
				map[string]any{"path": map[string]any{"type": "string"}, "start_line": map[string]any{"type": "integer"}, "end_line": map[string]any{"type": "integer"}}, []string{"path"}),
			fn("fs_edit_file", "Patch an existing file in plugins/ or themes/. Pass staged=true to edit inside the isolated session staging sandbox without interrupting for per-file approval, then call verify_* and stage_promote.",
				map[string]any{"path": map[string]any{"type": "string"}, "target": map[string]any{"type": "string"}, "replacement": map[string]any{"type": "string"}, "staged": map[string]any{"type": "boolean"}}, []string{"path", "target", "replacement"}),
			fn("fs_write_file", "Create or overwrite a file in plugins/ or themes/ with OCap safety checks. Pass staged=true to write freely into the isolated staging sandbox before testing and calling stage_promote.",
				map[string]any{"path": map[string]any{"type": "string"}, "content": map[string]any{"type": "string"}, "staged": map[string]any{"type": "boolean"}}, []string{"path", "content"}),
			fn("fs_delete_file", "Delete a file inside plugins/ or themes/ (supports staged=true inside the session staging sandbox).",
				map[string]any{"path": map[string]any{"type": "string"}, "staged": map[string]any{"type": "boolean"}}, []string{"path"}),
			fn("fs_move_file", "Move or rename a file inside plugins/ or themes/ (supports staged=true inside the session staging sandbox).",
				map[string]any{"from": map[string]any{"type": "string"}, "to": map[string]any{"type": "string"}, "staged": map[string]any{"type": "boolean"}}, []string{"from", "to"}),
			fn("workspace_checkpoint", "Save a named snapshot of the current staging workspace so you can safely experiment and roll back if tests fail.",
				map[string]any{"name": map[string]any{"type": "string"}}, nil),
			fn("workspace_diff", "Inspect unified diffs of all pending staged file changes vs live site disk plus latest verification status.", map[string]any{}, nil),
			fn("workspace_rollback", "Roll back the staging workspace to a named checkpoint, or pass 'live' (or empty) to discard all staged edits.",
				map[string]any{"checkpoint": map[string]any{"type": "string"}}, nil),
			fn("stage_promote", "Queue ONE atomic HITL approval card containing the full multi-file unified diff + test badge. Upon Approve & Hot-Deploy, writes to live disk, packs .cas modules, hot-swaps warm SliceVM sandboxes, and purges caches.", map[string]any{}, nil),
			fn("verify_transpile_and_pack", "Run GoPress PHP->ES2022 transpiler & SliceVM .cas packer on a plugin or theme (automatically tests staged edits if present) to verify zero parse errors.",
				map[string]any{"kind": map[string]any{"type": "string", "enum": []string{"plugin", "theme"}}, "slug": map[string]any{"type": "string"}}, []string{"slug"}),
			fn("verify_pack_ts_plugin", "Syntax-check (`slice check`) and pack (`slice pack`) a GoPress Native TypeScript plugin into a zero-trust .cas archive (tests staged edits automatically).",
				map[string]any{"slug": map[string]any{"type": "string"}}, []string{"slug"}),
			fn("verify_run_plugin_test", "Run a PHP or TypeScript plugin test inside an ephemeral zero-trust SliceVM MicroVM (deterministic fuel/memory cap, deny-all network) against staged or live plugin code.",
				map[string]any{
					"slug":      map[string]any{"type": "string"},
					"language":  map[string]any{"type": "string", "enum": []string{"ts", "php"}},
					"test_file": map[string]any{"type": "string"},
					"test_code": map[string]any{"type": "string"},
				}, nil),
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

	case "editor_list_posts", "editor_create_post", "editor_manage_terms", "editor_list_media",
		"editor_read_theme_json", "editor_propose_theme_json_edit", "editor_read_fse_template", "editor_propose_fse_template_edit":
		return o.executeEditorTool(ctx, user, mode, name, args)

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

	case "admin_xray_traces", "admin_list_plugins", "admin_update_ocap_policy", "admin_purge_caches", "admin_list_users":
		return o.executeAdminTool(ctx, user, mode, name, args)

	case "site_inspect_architecture", "site_read_skill", "fs_list_tree", "fs_read_file", "fs_grep",
		"fs_edit_file", "fs_write_file", "fs_delete_file", "fs_move_file",
		"workspace_checkpoint", "workspace_diff", "workspace_rollback", "stage_promote",
		"verify_transpile_and_pack", "verify_pack_ts_plugin", "verify_run_plugin_test", "verify_http_route":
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

	case "admin_update_ocap_policy":
		return o.executeApprovedAdminMutation(ctx, ap)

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

	case "editor_create_post", "editor_manage_terms", "editor_propose_theme_json_edit", "editor_propose_fse_template_edit":
		return o.executeApprovedEditorMutation(ctx, user, ap)

	case "fs_edit_file", "fs_write_file", "fs_delete_file", "fs_move_file", "stage_promote":
		return o.executeApprovedCodingMutation(ctx, ap)
	}
	return nil, fmt.Errorf("unsupported approved mutation: %s", ap.Tool)
}
