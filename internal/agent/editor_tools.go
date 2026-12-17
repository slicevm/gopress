package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gopress/gopress/internal/auth"
	"github.com/gopress/gopress/internal/content"
	"github.com/gopress/gopress/internal/query"
	"github.com/gopress/gopress/internal/security"
)

func (o *Orchestrator) executeEditorTool(ctx context.Context, user *auth.User, mode Mode, name string, args map[string]any) (ToolTrace, *PendingApproval, any) {
	switch name {
	case "editor_list_posts":
		pt := strings.TrimSpace(strField(args, "post_type"))
		if pt == "" {
			pt = "post"
		}
		st := strings.TrimSpace(strField(args, "status"))
		statuses := []string{"publish", "draft", "pending", "private"}
		if st != "" && st != "any" {
			statuses = []string{st}
		}
		limit := int(int64Field(args, "limit"))
		if limit <= 0 || limit > 50 {
			limit = 20
		}
		q, err := o.engine.Repo.Execute(ctx, query.QueryArgs{
			PostType:     []string{pt},
			PostStatus:   statuses,
			Search:       strField(args, "search"),
			PostsPerPage: limit,
		}, nil, false)
		if err != nil {
			return ToolTrace{Tool: name, Status: "error", Summary: err.Error()}, nil, map[string]any{"error": err.Error()}
		}
		items := make([]map[string]any, 0, len(q.Posts))
		for _, p := range q.Posts {
			items = append(items, map[string]any{
				"id":       p.ID,
				"title":    p.PostTitle,
				"slug":     p.PostName,
				"type":     p.PostType,
				"status":   p.PostStatus,
				"excerpt":  truncateStr(p.PostExcerpt, 140),
				"modified": p.PostModified,
			})
		}
		return ToolTrace{Tool: name, Status: "ok", Summary: fmt.Sprintf("Listed %d %s(s)", len(items), pt), Data: items}, nil, map[string]any{
			"post_type": pt,
			"count":     len(items),
			"posts":     items,
		}

	case "editor_create_post":
		title := strings.TrimSpace(strField(args, "title"))
		if title == "" {
			return ToolTrace{Tool: name, Status: "error", Summary: "title is required"}, nil, map[string]any{"error": "title is required"}
		}
		pt := strings.TrimSpace(strField(args, "post_type"))
		if pt == "" {
			pt = "post"
		}
		status := strings.TrimSpace(strField(args, "status"))
		if status == "" {
			status = "draft"
		}
		body := strField(args, "content")
		excerpt := strField(args, "excerpt")
		ap := o.queueApproval(
			user, mode, name,
			fmt.Sprintf("Create %s: %s", pt, truncateStr(title, 60)),
			fmt.Sprintf("Creates a new %s (%s) with Gutenberg block content.", pt, status),
			nil,
			map[string]any{"post_type": pt, "status": status, "title": title, "content_preview": truncateStr(body, 280), "excerpt": excerpt},
			args,
		)
		return ToolTrace{Tool: name, Status: "pending_approval", Summary: fmt.Sprintf("Queued new %s %q for Accept/Reject", pt, title)}, ap, map[string]any{
			"pending_approval_id": ap.ID,
			"post_type":           pt,
			"status":              status,
		}

	case "editor_manage_terms":
		action := strings.ToLower(strings.TrimSpace(strField(args, "action")))
		if action == "" {
			action = "list"
		}
		tax := strings.TrimSpace(strField(args, "taxonomy"))
		if tax == "" {
			tax = "category"
		}
		switch action {
		case "list":
			terms, err := o.engine.Repo.GetTerms(ctx, tax)
			if err != nil {
				return ToolTrace{Tool: name, Status: "error", Summary: err.Error()}, nil, map[string]any{"error": err.Error()}
			}
			out := make([]map[string]any, 0, len(terms))
			for _, t := range terms {
				out = append(out, map[string]any{"id": t.TermID, "name": t.Name, "slug": t.Slug, "count": t.Count, "taxonomy": t.Taxonomy})
			}
			return ToolTrace{Tool: name, Status: "ok", Summary: fmt.Sprintf("Listed %d %s terms", len(out), tax), Data: out}, nil, map[string]any{"taxonomy": tax, "terms": out}

		case "create", "assign":
			termName := strings.TrimSpace(strField(args, "name"))
			postID := int64Field(args, "post_id")
			if action == "create" && termName == "" {
				return ToolTrace{Tool: name, Status: "error", Summary: "name is required to create a term"}, nil, map[string]any{"error": "name is required"}
			}
			if action == "assign" && postID <= 0 {
				return ToolTrace{Tool: name, Status: "error", Summary: "post_id is required to assign terms"}, nil, map[string]any{"error": "post_id is required"}
			}
			title := fmt.Sprintf("Create %s term %q", tax, termName)
			if action == "assign" {
				title = fmt.Sprintf("Assign %s term(s) to Post #%d", tax, postID)
			}
			ap := o.queueApproval(user, mode, name, title, "Updates WordPress taxonomy terms safely.", nil, args, args)
			return ToolTrace{Tool: name, Status: "pending_approval", Summary: title + " (awaiting confirmation)"}, ap, map[string]any{"pending_approval_id": ap.ID}

		default:
			return ToolTrace{Tool: name, Status: "error", Summary: "unsupported action " + action}, nil, map[string]any{"error": "action must be list, create, or assign"}
		}

	case "editor_list_media":
		search := strField(args, "search")
		limit := int(int64Field(args, "limit"))
		if limit <= 0 || limit > 50 {
			limit = 20
		}
		q, err := o.engine.Repo.Execute(ctx, query.QueryArgs{
			PostType:     []string{"attachment"},
			PostStatus:   []string{"inherit", "publish"},
			Search:       search,
			PostsPerPage: limit,
		}, nil, false)
		if err != nil {
			return ToolTrace{Tool: name, Status: "error", Summary: err.Error()}, nil, map[string]any{"error": err.Error()}
		}
		items := make([]map[string]any, 0, len(q.Posts))
		for _, p := range q.Posts {
			alt, _ := o.engine.Repo.GetPostMeta(ctx, p.ID, "_wp_attachment_image_alt", true)
			items = append(items, map[string]any{
				"id":        p.ID,
				"title":     p.PostTitle,
				"url":       p.GUID,
				"mime_type": p.PostMimeType,
				"alt_text":  alt,
				"date":      p.PostDate,
			})
		}
		return ToolTrace{Tool: name, Status: "ok", Summary: fmt.Sprintf("Found %d media attachment(s)", len(items)), Data: items}, nil, map[string]any{"count": len(items), "media": items}

	case "editor_read_theme_json":
		slug, themeDir := o.activeThemeDir()
		if themeDir == "" {
			return ToolTrace{Tool: name, Status: "error", Summary: "Active theme directory not found"}, nil, map[string]any{"error": "active theme directory not found", "active_theme": slug}
		}
		tjPath := filepath.Join(themeDir, "theme.json")
		raw, err := os.ReadFile(tjPath)
		if err != nil {
			return ToolTrace{Tool: name, Status: "error", Summary: "No theme.json found for theme " + slug}, nil, map[string]any{"error": err.Error(), "active_theme": slug}
		}
		var parsed map[string]any
		_ = json.Unmarshal(raw, &parsed)
		return ToolTrace{Tool: name, Status: "ok", Summary: fmt.Sprintf("Loaded theme.json for %s (%d bytes)", slug, len(raw)), Data: parsed}, nil, map[string]any{
			"active_theme": slug,
			"raw":          string(raw),
			"theme_json":   parsed,
		}

	case "editor_propose_theme_json_edit":
		slug, themeDir := o.activeThemeDir()
		if themeDir == "" {
			return ToolTrace{Tool: name, Status: "error", Summary: "Active theme directory not found"}, nil, map[string]any{"error": "active theme directory not found"}
		}
		rawJSON := strings.TrimSpace(strField(args, "theme_json"))
		if rawJSON == "" {
			if obj, ok := args["theme_json"].(map[string]any); ok {
				b, _ := json.MarshalIndent(obj, "", "  ")
				rawJSON = string(b)
			}
		}
		var check map[string]any
		if err := json.Unmarshal([]byte(rawJSON), &check); err != nil {
			return ToolTrace{Tool: name, Status: "error", Summary: "Invalid theme.json JSON: " + err.Error()}, nil, map[string]any{"error": "invalid JSON: " + err.Error()}
		}
		tjPath := filepath.Join(themeDir, "theme.json")
		oldBytes, _ := os.ReadFile(tjPath)
		ap := o.queueApproval(
			user, mode, name,
			fmt.Sprintf("Update FSE theme.json (%s)", slug),
			"Updates Full Site Editing theme.json tokens (colors, typography, spacing, layout) and purges caches.",
			map[string]any{"theme": slug, "bytes": len(oldBytes)},
			map[string]any{"theme": slug, "bytes": len(rawJSON), "preview": truncateStr(rawJSON, 360)},
			map[string]any{"theme": slug, "abs_path": tjPath, "content": rawJSON},
		)
		return ToolTrace{Tool: name, Status: "pending_approval", Summary: "Queued theme.json update for Accept/Reject"}, ap, map[string]any{"pending_approval_id": ap.ID}

	case "editor_read_fse_template":
		slug, themeDir := o.activeThemeDir()
		tplSlug := strings.TrimSpace(strField(args, "slug"))
		kind := strings.TrimSpace(strField(args, "kind")) // "wp_template" or "wp_template_part"
		if kind == "" {
			kind = "wp_template"
		}
		subDir := "templates"
		if kind == "wp_template_part" || kind == "part" {
			kind = "wp_template_part"
			subDir = "parts"
		}
		if tplSlug == "" {
			// List available templates/parts
			var names []string
			if themeDir != "" {
				if ents, err := os.ReadDir(filepath.Join(themeDir, subDir)); err == nil {
					for _, e := range ents {
						if !e.IsDir() && strings.HasSuffix(strings.ToLower(e.Name()), ".html") {
							names = append(names, strings.TrimSuffix(e.Name(), ".html"))
						}
					}
				}
			}
			return ToolTrace{Tool: name, Status: "ok", Summary: fmt.Sprintf("Listed %d %s(s) in %s", len(names), subDir, slug)}, nil, map[string]any{
				"active_theme": slug,
				"kind":         kind,
				"slugs":        names,
			}
		}
		// Check DB override first, then theme file
		source := "theme"
		var body string
		if p, err := o.engine.Repo.GetPostByPath(ctx, tplSlug, kind); err == nil && p != nil {
			body = p.PostContent
			source = "custom_db_override"
		} else if themeDir != "" {
			if abs, err := security.SafeJoin(filepath.Join(themeDir, subDir), tplSlug+".html"); err == nil {
				if raw, rErr := os.ReadFile(abs); rErr == nil {
					body = string(raw)
				}
			}
		}
		if body == "" {
			return ToolTrace{Tool: name, Status: "error", Summary: fmt.Sprintf("Template %q (%s) not found", tplSlug, kind)}, nil, map[string]any{"error": "template not found"}
		}
		return ToolTrace{Tool: name, Status: "ok", Summary: fmt.Sprintf("Loaded %s %q (%s, %d bytes)", kind, tplSlug, source, len(body))}, nil, map[string]any{
			"active_theme": slug,
			"kind":         kind,
			"slug":         tplSlug,
			"source":       source,
			"content":      body,
		}

	case "editor_propose_fse_template_edit":
		tplSlug := strings.TrimSpace(strField(args, "slug"))
		kind := strings.TrimSpace(strField(args, "kind"))
		body := strField(args, "content")
		if tplSlug == "" || body == "" {
			return ToolTrace{Tool: name, Status: "error", Summary: "slug and content are required"}, nil, map[string]any{"error": "slug and content are required"}
		}
		if kind == "" || kind == "template" {
			kind = "wp_template"
		} else if kind == "part" {
			kind = "wp_template_part"
		}
		title := strField(args, "title")
		if title == "" {
			title = tplSlug
		}
		ap := o.queueApproval(
			user, mode, name,
			fmt.Sprintf("Update FSE %s: %s", kind, tplSlug),
			"Saves a WordPress FSE template/part override in the database and purges caches.",
			map[string]any{"kind": kind, "slug": tplSlug},
			map[string]any{"kind": kind, "slug": tplSlug, "bytes": len(body), "preview": truncateStr(body, 320)},
			map[string]any{"kind": kind, "slug": tplSlug, "title": title, "content": body},
		)
		return ToolTrace{Tool: name, Status: "pending_approval", Summary: fmt.Sprintf("Queued FSE %s %q edit for Accept/Reject", kind, tplSlug)}, ap, map[string]any{"pending_approval_id": ap.ID}
	}

	return ToolTrace{Tool: name, Status: "error", Summary: "Unknown editor tool"}, nil, map[string]any{"error": "unknown editor tool"}
}

func (o *Orchestrator) executeApprovedEditorMutation(ctx context.Context, user *auth.User, ap *PendingApproval) (any, error) {
	switch ap.Tool {
	case "editor_create_post":
		title := content.SanitizeTextField(strField(ap.Args, "title"))
		pt := strings.TrimSpace(strField(ap.Args, "post_type"))
		if pt == "" {
			pt = "post"
		}
		status := strings.TrimSpace(strField(ap.Args, "status"))
		if status == "" {
			status = "draft"
		}
		slug := content.SanitizeTitle(title)
		now := time.Now().UTC().Format("2006-01-02 15:04:05")
		id, err := o.engine.Repo.InsertPost(ctx, query.Post{
			PostAuthor:    user.ID,
			PostDate:      now,
			PostDateGMT:   now,
			PostContent:   strField(ap.Args, "content"),
			PostTitle:     title,
			PostExcerpt:   strField(ap.Args, "excerpt"),
			PostStatus:    status,
			CommentStatus: "open",
			PingStatus:    "open",
			PostName:      slug,
			PostModified:  now,
			PostType:      pt,
		})
		if err != nil {
			return nil, err
		}
		if metaMap, ok := ap.Args["meta"].(map[string]any); ok {
			for k, v := range metaMap {
				_ = o.engine.Repo.UpdatePostMeta(ctx, id, k, fmt.Sprint(v))
			}
		}
		o.engine.PurgePageCache()
		return map[string]any{"post_id": id, "slug": slug, "post_type": pt, "status": status}, nil

	case "editor_manage_terms":
		action := strings.ToLower(strings.TrimSpace(strField(ap.Args, "action")))
		tax := strings.TrimSpace(strField(ap.Args, "taxonomy"))
		if tax == "" {
			tax = "category"
		}
		if action == "create" {
			tName := content.SanitizeTextField(strField(ap.Args, "name"))
			slug := content.SanitizeTitle(strField(ap.Args, "slug"))
			if slug == "" {
				slug = content.SanitizeTitle(tName)
			}
			term, err := o.engine.Repo.InsertTerm(ctx, tName, tax, slug, strField(ap.Args, "description"), 0)
			if err != nil {
				return nil, err
			}
			o.engine.PurgePageCache()
			return map[string]any{"term_id": term.TermID, "term_taxonomy_id": term.TermTaxonomyID, "taxonomy": tax, "name": term.Name}, nil
		}
		if action == "assign" {
			postID := int64Field(ap.Args, "post_id")
			var terms []string
			if raw, ok := ap.Args["terms"].([]any); ok {
				for _, item := range raw {
					terms = append(terms, strings.TrimSpace(fmt.Sprint(item)))
				}
			} else if n := strings.TrimSpace(strField(ap.Args, "name")); n != "" {
				terms = []string{n}
			}
			if _, err := o.engine.Repo.SetObjectTerms(ctx, postID, terms, tax, boolField(ap.Args, "append")); err != nil {
				return nil, err
			}
			o.engine.PurgePageCache()
			return map[string]any{"post_id": postID, "taxonomy": tax, "terms": terms}, nil
		}
		return nil, fmt.Errorf("unsupported term action: %s", action)

	case "editor_propose_theme_json_edit":
		abs := strField(ap.Args, "abs_path")
		body := strField(ap.Args, "content")
		if err := os.WriteFile(abs, []byte(body), 0o644); err != nil {
			return nil, err
		}
		o.engine.PurgePageCache()
		return map[string]any{"theme": strField(ap.Args, "theme"), "updated": "theme.json", "bytes": len(body)}, nil

	case "editor_propose_fse_template_edit":
		kind := strField(ap.Args, "kind")
		tplSlug := content.SanitizeTitle(strField(ap.Args, "slug"))
		title := content.SanitizeTextField(strField(ap.Args, "title"))
		body := strField(ap.Args, "content")
		now := time.Now().UTC().Format("2006-01-02 15:04:05")
		if existing, err := o.engine.Repo.GetPostByPath(ctx, tplSlug, kind); err == nil && existing != nil {
			if _, err := o.engine.WPDB.Update(ctx, o.engine.WPDB.MustTable("posts"), map[string]any{
				"post_title":        title,
				"post_content":      body,
				"post_modified":     now,
				"post_modified_gmt": now,
			}, map[string]any{"ID": existing.ID}); err != nil {
				return nil, err
			}
			o.engine.PurgePageCache()
			return map[string]any{"updated": true, "post_id": existing.ID, "kind": kind, "slug": tplSlug}, nil
		}
		id, err := o.engine.Repo.InsertPost(ctx, query.Post{
			PostAuthor:   user.ID,
			PostDate:     now,
			PostDateGMT:  now,
			PostContent:  body,
			PostTitle:    title,
			PostStatus:   "publish",
			PostName:     tplSlug,
			PostModified: now,
			PostType:     kind,
		})
		if err != nil {
			return nil, err
		}
		o.engine.PurgePageCache()
		return map[string]any{"created": true, "post_id": id, "kind": kind, "slug": tplSlug}, nil
	}
	return nil, fmt.Errorf("unsupported editor mutation: %s", ap.Tool)
}

func (o *Orchestrator) activeThemeDir() (string, string) {
	slug, _ := o.engine.ActiveTheme()
	return slug, o.findThemeSourceDir(slug)
}
