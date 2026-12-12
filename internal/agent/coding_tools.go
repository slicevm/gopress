package agent

import (
	"bufio"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/gopress/gopress/internal/auth"
	"github.com/gopress/gopress/internal/security"
	"github.com/gopress/gopress/transpiler/packer"
)

// resolveSiteWorkspacePath strictly jails all coding-agent filesystem access inside the site's
// wp-content / themes / plugins workspace (blocking .env, .git, secrets, and directory escapes).
func (o *Orchestrator) resolveSiteWorkspacePath(rel string) (string, string, error) {
	clean := strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(rel)), "/")
	if clean == "" {
		clean = "."
	}
	if strings.Contains(clean, "..") {
		return "", "", fmt.Errorf("path escape blocked: %q", rel)
	}
	lower := strings.ToLower(clean)
	if strings.Contains(lower, ".env") || strings.Contains(lower, ".git/") || strings.HasSuffix(lower, ".key") || strings.HasSuffix(lower, ".pem") {
		return "", "", fmt.Errorf("sensitive path blocked by harness policy: %q", rel)
	}

	// Allowed workspace roots: site themes/plugins inside ContentDir or repo ./themes
	roots := []struct {
		prefix string
		dir    string
	}{
		{"themes/", filepath.Join(".", "themes")},
		{"themes/", filepath.Join(o.engine.Cfg.ContentDir, "themes")},
		{"plugins/", filepath.Join(o.engine.Cfg.ContentDir, "plugins")},
		{"wp-content/themes/", filepath.Join(o.engine.Cfg.ContentDir, "themes")},
		{"wp-content/plugins/", filepath.Join(o.engine.Cfg.ContentDir, "plugins")},
		{"wp-content/", filepath.Join(o.engine.Cfg.ContentDir, "wordpress", "wp-content")},
	}

	if clean == "." {
		base := o.engine.Cfg.ContentDir
		if base == "" {
			base = "."
		}
		abs, err := filepath.Abs(base)
		return abs, ".", err
	}

	// First try existing path across allowed roots
	for _, r := range roots {
		if strings.HasPrefix(clean, r.prefix) {
			sub := strings.TrimPrefix(clean, r.prefix)
			if abs, err := security.SafeJoin(r.dir, sub); err == nil {
				if _, statErr := os.Stat(abs); statErr == nil {
					return abs, clean, nil
				}
			}
		}
	}

	// For new writes, default plugins/* -> ContentDir/plugins/* and themes/* -> ./themes/*
	if strings.HasPrefix(clean, "plugins/") {
		sub := strings.TrimPrefix(clean, "plugins/")
		base := filepath.Join(o.engine.Cfg.ContentDir, "plugins")
		abs, err := security.SafeJoin(base, sub)
		return abs, clean, err
	}
	if strings.HasPrefix(clean, "wp-content/plugins/") {
		sub := strings.TrimPrefix(clean, "wp-content/plugins/")
		base := filepath.Join(o.engine.Cfg.ContentDir, "plugins")
		abs, err := security.SafeJoin(base, sub)
		return abs, "plugins/" + sub, err
	}
	if strings.HasPrefix(clean, "themes/") {
		sub := strings.TrimPrefix(clean, "themes/")
		base := filepath.Join(o.engine.Cfg.ContentDir, "themes")
		if _, err := os.Stat(base); err != nil {
			base = filepath.Join(".", "themes")
		}
		abs, err := security.SafeJoin(base, sub)
		return abs, clean, err
	}
	if strings.HasPrefix(clean, "wp-content/themes/") {
		sub := strings.TrimPrefix(clean, "wp-content/themes/")
		base := filepath.Join(o.engine.Cfg.ContentDir, "themes")
		if _, err := os.Stat(base); err != nil {
			base = filepath.Join(".", "themes")
		}
		abs, err := security.SafeJoin(base, sub)
		return abs, "themes/" + sub, err
	}

	return "", "", fmt.Errorf("path %q must be inside plugins/ or themes/ (example: plugins/my-plugin/my-plugin.php or themes/twentytwentyone-showcase/functions.php)", rel)
}

func (o *Orchestrator) executeCodingTool(ctx context.Context, user *auth.User, mode Mode, name string, args map[string]any) (ToolTrace, *PendingApproval, any) {
	switch name {
	case "site_inspect_architecture":
		theme, parent := o.engine.ActiveTheme()
		var cpts []map[string]any
		for _, pt := range o.engine.Repo.PostTypes() {
			cpts = append(cpts, map[string]any{
				"name":          pt.Name,
				"label":         pt.Label,
				"singular_name": pt.SingularName,
				"public":        pt.Public,
				"show_in_rest":  pt.ShowInRest,
			})
		}
		var rt map[string]any
		if o.engine.Runtime != nil {
			rt = o.engine.Runtime.Stats()
		}
		data := map[string]any{
			"active_theme":      theme,
			"parent_theme":      parent,
			"active_plugins":    o.engine.ActivePlugins(),
			"shortcodes":        o.engine.Shortcodes.Tags(),
			"rest_namespaces":   o.engine.REST.Namespaces(),
			"post_types":        cpts,
			"repo_map":          BuildWorkspaceRepoMap(o.engine.Cfg.ContentDir, 60),
			"available_skills":  ListSkills(),
			"slicevm":           rt,
			"recent_trace_cnt":  len(o.engine.RecentTraces()),
		}
		o.logAudit(user, mode, name, "ok", "Inspected GoPress site architecture & repo map")
		return ToolTrace{Tool: name, Status: "ok", Summary: fmt.Sprintf("Theme=%s, %d plugins, %d CPTs, %d shortcodes", theme, len(o.engine.ActivePlugins()), len(cpts), len(o.engine.Shortcodes.Tags())), Data: data}, nil, data

	case "site_read_skill":
		skillName := strField(args, "name")
		doc, ok := ReadSkill(skillName)
		if !ok {
			return ToolTrace{Tool: name, Status: "error", Summary: "Skill not found"}, nil, map[string]any{
				"error":            fmt.Sprintf("unknown skill %q", skillName),
				"available_skills": ListSkills(),
			}
		}
		return ToolTrace{Tool: name, Status: "ok", Summary: "Loaded skill playbook: " + doc.Name, Data: doc}, nil, doc

	case "fs_list_tree":
		rel := strField(args, "path")
		if rel == "" {
			rm := BuildWorkspaceRepoMap(o.engine.Cfg.ContentDir, 80)
			return ToolTrace{Tool: name, Status: "ok", Summary: "Listed site workspace repo map"}, nil, map[string]any{"repo_map": rm}
		}
		abs, norm, err := o.resolveSiteWorkspacePath(rel)
		if err != nil {
			return ToolTrace{Tool: name, Status: "blocked", Summary: err.Error()}, nil, map[string]any{"error": err.Error()}
		}
		maxDepth := int(int64Field(args, "max_depth"))
		if maxDepth <= 0 || maxDepth > 4 {
			maxDepth = 2
		}
		var entries []string
		baseDepth := strings.Count(filepath.ToSlash(abs), "/")
		_ = filepath.Walk(abs, func(p string, info os.FileInfo, wErr error) error {
			if wErr != nil || len(entries) >= 120 {
				return nil
			}
			if info.IsDir() && (info.Name() == ".git" || info.Name() == "node_modules") {
				return filepath.SkipDir
			}
			depth := strings.Count(filepath.ToSlash(p), "/") - baseDepth
			if depth > maxDepth {
				if info.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			rPath, _ := filepath.Rel(abs, p)
			if rPath == "." {
				return nil
			}
			suffix := ""
			if info.IsDir() {
				suffix = "/"
			}
			entries = append(entries, filepath.ToSlash(rPath)+suffix)
			return nil
		})
		sort.Strings(entries)
		return ToolTrace{Tool: name, Status: "ok", Summary: fmt.Sprintf("Listed %d entries under %s", len(entries), norm)}, nil, map[string]any{
			"path":    norm,
			"entries": entries,
		}

	case "fs_read_file":
		rel := strField(args, "path")
		abs, norm, err := o.resolveSiteWorkspacePath(rel)
		if err != nil {
			return ToolTrace{Tool: name, Status: "blocked", Summary: err.Error()}, nil, map[string]any{"error": err.Error()}
		}
		raw, err := os.ReadFile(abs)
		if err != nil {
			return ToolTrace{Tool: name, Status: "error", Summary: err.Error()}, nil, map[string]any{
				"error": fmt.Sprintf("could not read %q: %v. Use fs_list_tree to verify exact path.", norm, err),
			}
		}
		lines := strings.Split(string(raw), "\n")
		start := int(int64Field(args, "start_line"))
		end := int(int64Field(args, "end_line"))
		if start <= 0 {
			start = 1
		}
		if end <= 0 || end-start > 250 {
			end = start + 249
		}
		if start > len(lines) {
			start = len(lines)
		}
		if end > len(lines) {
			end = len(lines)
		}
		var b strings.Builder
		for i := start; i <= end && i <= len(lines); i++ {
			fmt.Fprintf(&b, "%4d | %s\n", i, lines[i-1])
		}
		return ToolTrace{Tool: name, Status: "ok", Summary: fmt.Sprintf("Read %s lines %d-%d of %d", norm, start, end, len(lines))}, nil, map[string]any{
			"path":        norm,
			"total_lines": len(lines),
			"start_line":  start,
			"end_line":    end,
			"content":     b.String(),
		}

	case "fs_grep":
		pattern := strField(args, "pattern")
		if pattern == "" {
			return ToolTrace{Tool: name, Status: "error", Summary: "pattern is required"}, nil, map[string]any{"error": "pattern is required"}
		}
		rel := strField(args, "path")
		if rel == "" {
			rel = "themes"
		}
		abs, norm, err := o.resolveSiteWorkspacePath(rel)
		if err != nil {
			return ToolTrace{Tool: name, Status: "blocked", Summary: err.Error()}, nil, map[string]any{"error": err.Error()}
		}
		re, err := regexp.Compile("(?i)" + pattern)
		if err != nil {
			re = regexp.MustCompile("(?i)" + regexp.QuoteMeta(pattern))
		}
		type matchItem struct {
			File string `json:"file"`
			Line int    `json:"line"`
			Text string `json:"text"`
		}
		var matches []matchItem
		_ = filepath.Walk(abs, func(p string, info os.FileInfo, wErr error) error {
			if wErr != nil || len(matches) >= 40 {
				return nil
			}
			if info.IsDir() {
				if info.Name() == ".git" || info.Name() == "node_modules" || info.Name() == "vendor" {
					return filepath.SkipDir
				}
				return nil
			}
			if info.Size() > 512*1024 {
				return nil
			}
			f, err := os.Open(p)
			if err != nil {
				return nil
			}
			defer f.Close()
			sc := bufio.NewScanner(f)
			lineNo := 0
			for sc.Scan() {
				lineNo++
				txt := sc.Text()
				if re.MatchString(txt) {
					rFile, _ := filepath.Rel(abs, p)
					matches = append(matches, matchItem{
						File: filepath.ToSlash(filepath.Join(norm, rFile)),
						Line: lineNo,
						Text: truncateStr(txt, 160),
					})
					if len(matches) >= 40 {
						break
					}
				}
			}
			return nil
		})
		return ToolTrace{Tool: name, Status: "ok", Summary: fmt.Sprintf("Found %d matches for %q in %s", len(matches), pattern, norm)}, nil, map[string]any{
			"pattern": pattern,
			"matches": matches,
		}

	case "fs_edit_file":
		rel := strField(args, "path")
		target := strField(args, "target")
		replacement := strField(args, "replacement")
		if rel == "" || target == "" {
			return ToolTrace{Tool: name, Status: "error", Summary: "path and target are required"}, nil, map[string]any{
				"error": "both path and non-empty target are required",
			}
		}
		abs, norm, err := o.resolveSiteWorkspacePath(rel)
		if err != nil {
			return ToolTrace{Tool: name, Status: "blocked", Summary: err.Error()}, nil, map[string]any{"error": err.Error()}
		}
		raw, err := os.ReadFile(abs)
		if err != nil {
			return ToolTrace{Tool: name, Status: "error", Summary: err.Error()}, nil, map[string]any{
				"error": fmt.Sprintf("file %q does not exist (%v). Use fs_write_file to create a new file or fs_list_tree to verify path.", norm, err),
			}
		}
		src := string(raw)
		cnt := strings.Count(src, target)
		if cnt == 0 {
			return ToolTrace{Tool: name, Status: "error", Summary: "target text not found"}, nil, map[string]any{
				"error": fmt.Sprintf("target text was not found verbatim in %s. Call fs_read_file(%q) to inspect exact lines and whitespace before retrying.", norm, norm),
			}
		}
		if cnt > 1 {
			return ToolTrace{Tool: name, Status: "error", Summary: "target text ambiguous"}, nil, map[string]any{
				"error": fmt.Sprintf("target text appeared %d times in %s. Include 2-3 surrounding lines in target to make the replacement unique.", cnt, norm),
			}
		}
		ap := o.queueApproval(
			user, mode, name,
			fmt.Sprintf("Patch File %s", norm),
			"Review exact search/replace diff before writing to disk inside the site workspace.",
			map[string]any{"path": norm, "target": target},
			map[string]any{"path": norm, "replacement": replacement},
			map[string]any{"path": norm, "abs_path": abs, "target": target, "replacement": replacement},
		)
		return ToolTrace{Tool: name, Status: "pending_approval", Summary: "File patch queued for Accept/Reject: " + norm}, ap, map[string]any{
			"pending_approval_id": ap.ID,
			"path":                norm,
			"status":              "awaiting_human_approval",
		}

	case "fs_write_file":
		rel := strField(args, "path")
		body := strField(args, "content")
		if rel == "" {
			return ToolTrace{Tool: name, Status: "error", Summary: "path is required"}, nil, map[string]any{"error": "path is required"}
		}
		abs, norm, err := o.resolveSiteWorkspacePath(rel)
		if err != nil {
			return ToolTrace{Tool: name, Status: "blocked", Summary: err.Error()}, nil, map[string]any{"error": err.Error()}
		}
		// Security static check: reject dangerous PHP primitives in agent-authored plugins/themes
		lowerBody := strings.ToLower(body)
		for _, banned := range []string{"eval(", "shell_exec(", "passthru(", "proc_open(", "system("} {
			if strings.Contains(lowerBody, banned) {
				o.logAudit(user, mode, name, "blocked", "Blocked unsafe PHP primitive "+banned+" in "+norm)
				return ToolTrace{Tool: name, Status: "blocked", Summary: "Blocked unsafe PHP primitive: " + banned}, nil, map[string]any{
					"error": fmt.Sprintf("security_policy: %s is disallowed in GoPress OCap sandboxes. Rewrite using safe WordPress/PHP APIs.", banned),
				}
			}
		}
		existed := false
		if _, statErr := os.Stat(abs); statErr == nil {
			existed = true
		}
		verb := "Create"
		if existed {
			verb = "Overwrite"
		}
		ap := o.queueApproval(
			user, mode, name,
			fmt.Sprintf("%s File %s", verb, norm),
			"Review generated code before writing to disk inside the site workspace.",
			map[string]any{"path": norm, "existed": existed},
			map[string]any{"path": norm, "bytes": len(body), "preview": truncateStr(body, 320)},
			map[string]any{"path": norm, "abs_path": abs, "content": body},
		)
		return ToolTrace{Tool: name, Status: "pending_approval", Summary: verb + " file queued for Accept/Reject: " + norm}, ap, map[string]any{
			"pending_approval_id": ap.ID,
			"path":                norm,
			"bytes":               len(body),
		}

	case "verify_transpile_and_pack":
		kind := strField(args, "kind")
		slug := strField(args, "slug")
		if slug == "" {
			return ToolTrace{Tool: name, Status: "error", Summary: "slug is required"}, nil, map[string]any{"error": "slug is required"}
		}
		if kind != "theme" {
			kind = "plugin"
		}
		repoRoot, _ := filepath.Abs(".")
		bundleDir := o.engine.Cfg.BundleDir
		if bundleDir == "" {
			bundleDir = filepath.Join(repoRoot, "bundles")
		}
		if kind == "plugin" {
			src := filepath.Join(o.engine.Cfg.ContentDir, "plugins", slug)
			if _, err := os.Stat(src); err != nil {
				src = filepath.Join(o.engine.Cfg.ContentDir, "wordpress", "wp-content", "plugins", slug)
			}
			entry := slug + ".php"
			if _, err := os.Stat(filepath.Join(src, entry)); err != nil {
				// Auto-discover main plugin php file
				if ents, rErr := os.ReadDir(src); rErr == nil {
					for _, e := range ents {
						if !e.IsDir() && strings.HasSuffix(e.Name(), ".php") {
							entry = e.Name()
							break
						}
					}
				}
			}
			man, rep, err := packer.BuildPluginModule(ctx, repoRoot, bundleDir, packer.PluginSpec{
				Slug:     slug,
				Source:   src,
				EntryRel: entry,
			}, "")
			if err != nil {
				return ToolTrace{Tool: name, Status: "error", Summary: "Transpile failed: " + err.Error()}, nil, map[string]any{
					"ok":    false,
					"error": err.Error(),
				}
			}
			out := map[string]any{
				"ok":          rep.FilesWithParseErr == 0,
				"kind":        "plugin",
				"slug":        slug,
				"clean_files": rep.CleanFiles,
				"total_files": rep.TotalFiles,
				"parse_errs":  rep.FilesWithParseErr,
				"cas_kb":      man.CASBytes / 1024,
			}
			o.logAudit(user, mode, name, "ok", fmt.Sprintf("Verified plugin %s (%d/%d clean PHP files)", slug, rep.CleanFiles, rep.TotalFiles))
			return ToolTrace{Tool: name, Status: "ok", Summary: fmt.Sprintf("Verified %s: %d/%d clean PHP files (%d KB .cas)", slug, rep.CleanFiles, rep.TotalFiles, man.CASBytes/1024), Data: out}, nil, out
		}

		// Theme verification
		src := filepath.Join(".", "themes", slug)
		if _, err := os.Stat(src); err != nil {
			src = filepath.Join(o.engine.Cfg.ContentDir, "themes", slug)
		}
		man, rep, err := packer.BuildThemeModule(ctx, repoRoot, bundleDir, packer.ThemeSpec{Slug: slug, Source: src}, packer.ThemeSpec{}, "")
		if err != nil {
			return ToolTrace{Tool: name, Status: "error", Summary: "Theme transpile failed: " + err.Error()}, nil, map[string]any{
				"ok":    false,
				"error": err.Error(),
			}
		}
		out := map[string]any{
			"ok":          rep.FilesWithParseErr == 0,
			"kind":        "theme",
			"slug":        slug,
			"clean_files": rep.CleanFiles,
			"total_files": rep.TotalFiles,
			"parse_errs":  rep.FilesWithParseErr,
			"cas_kb":      man.CASBytes / 1024,
		}
		o.logAudit(user, mode, name, "ok", fmt.Sprintf("Verified theme %s (%d/%d clean PHP files)", slug, rep.CleanFiles, rep.TotalFiles))
		return ToolTrace{Tool: name, Status: "ok", Summary: fmt.Sprintf("Verified theme %s: %d/%d clean PHP files (%d KB .cas)", slug, rep.CleanFiles, rep.TotalFiles, man.CASBytes/1024), Data: out}, nil, out

	case "verify_http_route":
		routePath := strField(args, "path")
		if routePath == "" {
			routePath = "/"
		}
		if !strings.HasPrefix(routePath, "/") {
			routePath = "/" + routePath
		}
		req := httptest.NewRequest(http.MethodGet, routePath, nil)
		rec := httptest.NewRecorder()
		o.engine.ServeHTTP(rec, req)
		body := rec.Body.String()
		out := map[string]any{
			"path":         routePath,
			"status":       rec.Code,
			"content_type": rec.Header().Get("Content-Type"),
			"bytes":        len(body),
			"preview":      truncateStr(body, 400),
		}
		status := "ok"
		if rec.Code >= 500 {
			status = "error"
		}
		return ToolTrace{Tool: name, Status: status, Summary: fmt.Sprintf("GET %s -> HTTP %d (%d bytes)", routePath, rec.Code, len(body)), Data: out}, nil, out
	}

	return ToolTrace{Tool: name, Status: "error", Summary: "Unknown coding tool"}, nil, map[string]any{"error": "unknown coding tool"}
}

func (o *Orchestrator) executeApprovedCodingMutation(ap *PendingApproval) (any, error) {
	switch ap.Tool {
	case "fs_edit_file":
		abs := strField(ap.Args, "abs_path")
		norm := strField(ap.Args, "path")
		target := strField(ap.Args, "target")
		replacement := strField(ap.Args, "replacement")
		raw, err := os.ReadFile(abs)
		if err != nil {
			return nil, err
		}
		src := string(raw)
		if strings.Count(src, target) != 1 {
			return nil, fmt.Errorf("file changed since approval was queued; target no longer matches uniquely in %s", norm)
		}
		next := strings.Replace(src, target, replacement, 1)
		if err := os.WriteFile(abs, []byte(next), 0o644); err != nil {
			return nil, err
		}
		o.engine.PurgePageCache()
		return map[string]any{"patched": norm, "bytes": len(next)}, nil

	case "fs_write_file":
		abs := strField(ap.Args, "abs_path")
		norm := strField(ap.Args, "path")
		body := strField(ap.Args, "content")
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(abs, []byte(body), 0o644); err != nil {
			return nil, err
		}
		o.engine.PurgePageCache()
		return map[string]any{"written": norm, "bytes": len(body)}, nil
	}
	return nil, fmt.Errorf("unsupported coding mutation: %s", ap.Tool)
}
