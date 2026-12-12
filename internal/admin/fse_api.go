package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/gopress/gopress/internal/content"
	"github.com/gopress/gopress/internal/query"
	"github.com/gopress/gopress/internal/rest"
	"github.com/gopress/gopress/internal/template"
)

// FSETemplateItem represents a WordPress block template or template part (theme file + optional DB override).
type FSETemplateItem struct {
	Slug         string `json:"slug"`
	Title        string `json:"title"`
	Kind         string `json:"kind"` // "wp_template" or "wp_template_part"
	Source       string `json:"source"` // "theme" or "custom"
	HasOverride  bool   `json:"has_override"`
	Content      string `json:"content"`
	ThemeDefault string `json:"theme_default"`
}

func (a *API) registerFSERoutes(srv *rest.Server) {
	_ = srv.RegisterRoute("gopress/v1", "/fse/state", []string{"GET"}, a.requireAuth("edit_theme_options", a.handleFSEState))
	_ = srv.RegisterRoute("gopress/v1", "/fse/template", []string{"PUT", "POST"}, a.requireWrite("edit_theme_options", a.handleFSESaveTemplate))
	_ = srv.RegisterRoute("gopress/v1", "/fse/template", []string{"DELETE"}, a.requireWrite("edit_theme_options", a.handleFSEResetTemplate))
	_ = srv.RegisterRoute("gopress/v1", "/fse/global-styles", []string{"PUT", "POST"}, a.requireWrite("edit_theme_options", a.handleFSESaveGlobalStyles))
	_ = srv.RegisterRoute("gopress/v1", "/fse/preview", []string{"POST"}, a.requireAuth("edit_posts", a.handleFSEPreview))
}

func (a *API) resolveThemeDirs() (slug, themeDir, parentDir string) {
	slug, parentSlug := a.engine.ActiveTheme()
	findDir := func(s string) string {
		if s == "" {
			return ""
		}
		for _, c := range []string{
			filepath.Join("themes", s),
			filepath.Join(a.engine.Cfg.ContentDir, "themes", s),
			filepath.Join(a.engine.Cfg.ContentDir, "wordpress", "wp-content", "themes", s),
		} {
			if st, err := os.Stat(c); err == nil && st.IsDir() {
				return c
			}
		}
		return ""
	}
	themeDir = findDir(slug)
	if parentSlug != "" && parentSlug != slug {
		parentDir = findDir(parentSlug)
	}
	return slug, themeDir, parentDir
}

func (a *API) handleFSEState(ctx context.Context, _ *rest.Request) (*rest.Response, error) {
	slug, themeDir, parentDir := a.resolveThemeDirs()
	isBlockTheme := false
	if themeDir != "" {
		if _, err := os.Stat(filepath.Join(themeDir, "templates", "index.html")); err == nil {
			isBlockTheme = true
		} else if _, err := os.Stat(filepath.Join(themeDir, "theme.json")); err == nil {
			isBlockTheme = true
		}
	}

	// Collect theme templates/*.html & parts/*.html (merged with wp_template / wp_template_part DB overrides)
	collectKind := func(subDir, postType string) []FSETemplateItem {
		bySlug := make(map[string]*FSETemplateItem)
		scanDir := func(dir string) {
			if dir == "" {
				return
			}
			entries, err := os.ReadDir(filepath.Join(dir, subDir))
			if err != nil {
				return
			}
			for _, ent := range entries {
				if ent.IsDir() || !strings.HasSuffix(strings.ToLower(ent.Name()), ".html") {
					continue
				}
				s := strings.TrimSuffix(ent.Name(), ".html")
				raw, err := os.ReadFile(filepath.Join(dir, subDir, ent.Name()))
				if err != nil {
					continue
				}
				bySlug[s] = &FSETemplateItem{
					Slug:         s,
					Title:        humanizeSlug(s),
					Kind:         postType,
					Source:       "theme",
					Content:      string(raw),
					ThemeDefault: string(raw),
				}
			}
		}
		scanDir(parentDir)
		scanDir(themeDir)

		// Overlay DB overrides from wp_posts
		q, _ := a.engine.Repo.Execute(ctx, query.QueryArgs{
			PostType:     []string{postType},
			PostStatus:   []string{"publish", "draft"},
			PostsPerPage: 100,
		}, nil, false)
		if q != nil {
			for _, p := range q.Posts {
				if existing, ok := bySlug[p.PostName]; ok {
					existing.Content = p.PostContent
					existing.HasOverride = true
					existing.Source = "custom"
					if p.PostTitle != "" {
						existing.Title = p.PostTitle
					}
				} else {
					bySlug[p.PostName] = &FSETemplateItem{
						Slug:        p.PostName,
						Title:       firstNonEmpty(p.PostTitle, humanizeSlug(p.PostName)),
						Kind:        postType,
						Source:      "custom",
						HasOverride: true,
						Content:     p.PostContent,
					}
				}
			}
		}

		// Provide sensible editable starter templates even for classic themes so Site Editor always works
		if len(bySlug) == 0 && postType == "wp_template" {
			defaultIndex := "<!-- wp:template-part {\"slug\":\"header\"} /-->\n<!-- wp:group {\"layout\":{\"type\":\"constrained\"}} -->\n<div class=\"wp-block-group\">\n<!-- wp:post-title {\"level\":1} /-->\n<!-- wp:post-content /-->\n</div>\n<!-- /wp:group -->\n<!-- wp:template-part {\"slug\":\"footer\"} /-->"
			bySlug["index"] = &FSETemplateItem{
				Slug:         "index",
				Title:        "Index",
				Kind:         postType,
				Source:       "theme",
				Content:      defaultIndex,
				ThemeDefault: defaultIndex,
			}
		}
		if len(bySlug) == 0 && postType == "wp_template_part" {
			defaultHeader := "<!-- wp:group {\"layout\":{\"type\":\"flex\",\"justifyContent\":\"space-between\"}} -->\n<div class=\"wp-block-group\">\n<!-- wp:site-title /-->\n<!-- wp:navigation /-->\n</div>\n<!-- /wp:group -->"
			defaultFooter := "<!-- wp:group {\"layout\":{\"type\":\"constrained\"}} -->\n<div class=\"wp-block-group\">\n<!-- wp:paragraph {\"align\":\"center\"} --><p>Powered by GoPress</p><!-- /wp:paragraph -->\n</div>\n<!-- /wp:group -->"
			bySlug["header"] = &FSETemplateItem{Slug: "header", Title: "Header", Kind: postType, Source: "theme", Content: defaultHeader, ThemeDefault: defaultHeader}
			bySlug["footer"] = &FSETemplateItem{Slug: "footer", Title: "Footer", Kind: postType, Source: "theme", Content: defaultFooter, ThemeDefault: defaultFooter}
		}

		out := make([]FSETemplateItem, 0, len(bySlug))
		for _, it := range bySlug {
			out = append(out, *it)
		}
		sort.Slice(out, func(i, j int) bool { return out[i].Slug < out[j].Slug })
		return out
	}

	templates := collectKind("templates", "wp_template")
	parts := collectKind("parts", "wp_template_part")

	// Load wp_global_styles user JSON + merged theme.json
	var userStylesJSON string
	if gs, err := a.engine.Repo.GetPostByPath(ctx, "wp-global-styles-"+slug, "wp_global_styles"); err == nil && gs != nil {
		userStylesJSON = gs.PostContent
	}
	var mergedThemeJSON map[string]any
	if tj, err := template.LoadThemeJSONMerged(themeDir, parentDir, userStylesJSON); err == nil && tj != nil {
		mergedThemeJSON = map[string]any{
			"version":  tj.Version,
			"settings": tj.Settings,
			"styles":   tj.Styles,
		}
	}
	var userStylesObj map[string]any
	if strings.TrimSpace(userStylesJSON) != "" {
		_ = json.Unmarshal([]byte(userStylesJSON), &userStylesObj)
	}
	if userStylesObj == nil {
		userStylesObj = map[string]any{"version": 3, "styles": map[string]any{}, "settings": map[string]any{}}
	}

	return &rest.Response{
		Status: 200,
		Data: map[string]any{
			"active_theme":   slug,
			"is_block_theme": isBlockTheme,
			"templates":      templates,
			"parts":          parts,
			"theme_json":     mergedThemeJSON,
			"global_styles":  userStylesObj,
		},
	}, nil
}

func (a *API) handleFSESaveTemplate(ctx context.Context, req *rest.Request) (*rest.Response, error) {
	slug := content.SanitizeTitle(fmt.Sprint(req.Body["slug"]))
	kind := fmt.Sprint(req.Body["kind"])
	if kind != "wp_template" && kind != "wp_template_part" {
		kind = "wp_template"
	}
	if slug == "" {
		return &rest.Response{Status: 400, Data: map[string]any{"error": "slug is required"}}, nil
	}
	title := content.SanitizeTextField(fmt.Sprint(req.Body["title"]))
	if title == "" || title == "<nil>" {
		title = humanizeSlug(slug)
	}
	markup := fmt.Sprint(req.Body["content"])
	if markup == "<nil>" {
		markup = ""
	}

	existing, _ := a.engine.Repo.GetPostByPath(ctx, slug, kind)
	if existing != nil {
		now := time.Now().UTC().Format("2006-01-02 15:04:05")
		_, err := a.engine.WPDB.Update(ctx, a.engine.WPDB.MustTable("posts"), map[string]any{
			"post_title":        title,
			"post_content":      markup,
			"post_status":       "publish",
			"post_modified":     now,
			"post_modified_gmt": now,
		}, map[string]any{"ID": existing.ID})
		if err != nil {
			return nil, err
		}
	} else {
		_, err := a.engine.Repo.InsertPost(ctx, query.Post{
			PostAuthor:  req.User.ID,
			PostTitle:   title,
			PostName:    slug,
			PostContent: markup,
			PostStatus:  "publish",
			PostType:    kind,
		})
		if err != nil {
			return nil, err
		}
	}
	a.engine.PurgePageCache()
	return &rest.Response{Status: 200, Data: map[string]any{"ok": true, "slug": slug, "kind": kind}}, nil
}

func (a *API) handleFSEResetTemplate(ctx context.Context, req *rest.Request) (*rest.Response, error) {
	slug := content.SanitizeTitle(req.Query["slug"])
	kind := req.Query["kind"]
	if kind != "wp_template" && kind != "wp_template_part" {
		kind = "wp_template"
	}
	if slug == "" {
		return &rest.Response{Status: 400, Data: map[string]any{"error": "slug query param required"}}, nil
	}
	if existing, _ := a.engine.Repo.GetPostByPath(ctx, slug, kind); existing != nil {
		_, _ = a.engine.WPDB.Delete(ctx, a.engine.WPDB.MustTable("posts"), map[string]any{"ID": existing.ID})
	}
	a.engine.PurgePageCache()
	return &rest.Response{Status: 200, Data: map[string]any{"ok": true, "reset": slug}}, nil
}

func (a *API) handleFSESaveGlobalStyles(ctx context.Context, req *rest.Request) (*rest.Response, error) {
	slug, _, _ := a.resolveThemeDirs()
	postName := "wp-global-styles-" + slug
	stylesPayload := req.Body["global_styles"]
	if stylesPayload == nil {
		stylesPayload = req.Body
	}
	rawJSON, err := json.Marshal(stylesPayload)
	if err != nil {
		return &rest.Response{Status: 400, Data: map[string]any{"error": err.Error()}}, nil
	}

	existing, _ := a.engine.Repo.GetPostByPath(ctx, postName, "wp_global_styles")
	if existing != nil {
		now := time.Now().UTC().Format("2006-01-02 15:04:05")
		_, err = a.engine.WPDB.Update(ctx, a.engine.WPDB.MustTable("posts"), map[string]any{
			"post_content":      string(rawJSON),
			"post_status":       "publish",
			"post_modified":     now,
			"post_modified_gmt": now,
		}, map[string]any{"ID": existing.ID})
	} else {
		_, err = a.engine.Repo.InsertPost(ctx, query.Post{
			PostAuthor:  req.User.ID,
			PostTitle:   "Custom Styles",
			PostName:    postName,
			PostContent: string(rawJSON),
			PostStatus:  "publish",
			PostType:    "wp_global_styles",
		})
	}
	if err != nil {
		return nil, err
	}
	a.engine.PurgePageCache()
	return &rest.Response{Status: 200, Data: map[string]any{"ok": true, "theme": slug}}, nil
}

func (a *API) handleFSEPreview(ctx context.Context, req *rest.Request) (*rest.Response, error) {
	markup := fmt.Sprint(req.Body["content"])
	if markup == "<nil>" {
		markup = ""
	}
	slug, themeDir, parentDir := a.resolveThemeDirs()
	var userStylesJSON string
	if gs, ok := req.Body["global_styles"]; ok && gs != nil {
		if b, err := json.Marshal(gs); err == nil {
			userStylesJSON = string(b)
		}
	} else if existing, err := a.engine.Repo.GetPostByPath(ctx, "wp-global-styles-"+slug, "wp_global_styles"); err == nil && existing != nil {
		userStylesJSON = existing.PostContent
	}

	var globalCSS string
	var themeStyleLink string
	themeURL := strings.TrimRight(a.engine.Cfg.SiteURL, "/") + "/wp-content/themes/" + slug
	if tj, err := template.LoadThemeJSONMerged(themeDir, parentDir, userStylesJSON); err == nil && tj != nil {
		globalCSS = tj.GenerateGlobalStylesCSS(themeURL)
	}
	if themeDir != "" {
		if _, err := os.Stat(filepath.Join(themeDir, "style.css")); err == nil {
			themeStyleLink = fmt.Sprintf(`<link rel="stylesheet" href="%s/style.css" />`, content.EscURL(themeURL))
		}
	}
	rendered, err := a.engine.Blocks.DoBlocks(ctx, markup)
	if err != nil {
		return &rest.Response{Status: 500, Data: map[string]any{"error": err.Error()}}, nil
	}

	siteName := content.EscHTML(a.engine.Options.GetString(ctx, "blogname", "GoPress"))
	doc := fmt.Sprintf(`<!doctype html>
<html lang="en-US">
<head>
<meta charset="UTF-8" />
<meta name="viewport" content="width=device-width, initial-scale=1" />
<title>Preview — %s</title>
<style>
  *, *::before, *::after { box-sizing: border-box; }
  body { margin: 0; font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif; color: #111827; background: #ffffff; line-height: 1.65; overflow-x: hidden; }
  img { max-width: 100%%; height: auto; }
  figure { margin: 0; }
  .screen-reader-text { position: absolute; width: 1px; height: 1px; overflow: hidden; clip: rect(0,0,0,0); }
  .wp-block-cover { position: relative; display: flex; justify-content: center; align-items: center; min-height: 360px; overflow: hidden; }
  .wp-block-cover__image-background { position: absolute; inset: 0; width: 100%%; height: 100%%; object-fit: cover; z-index: 0; }
  .wp-block-cover__inner-container { position: relative; z-index: 2; width: 100%%; }
  .is-layout-flex { display: flex; flex-wrap: wrap; align-items: center; gap: 1rem; }
  .is-layout-flex.is-nowrap { flex-wrap: nowrap; }
  .is-layout-flex.is-content-justification-space-between { justify-content: space-between; }
  .is-layout-grid { display: grid; gap: 1.5rem; }
  .is-layout-grid.columns-3 { grid-template-columns: repeat(3, minmax(0, 1fr)); }
  .wp-block-post-template { list-style: none; margin: 0; padding: 0; }
</style>
<style id="global-styles-inline-css">%s</style>
%s
</head>
<body class="gopress-fse-preview">
<div class="wp-site-blocks">%s</div>
</body>
</html>`, siteName, globalCSS, themeStyleLink, rendered)

	return &rest.Response{
		Status: 200,
		Data: map[string]any{
			"html":       doc,
			"global_css": globalCSS,
		},
	}, nil
}

func humanizeSlug(slug string) string {
	parts := strings.FieldsFunc(slug, func(r rune) bool { return r == '-' || r == '_' })
	for i, p := range parts {
		if len(p) > 0 {
			parts[i] = strings.ToUpper(p[:1]) + p[1:]
		}
	}
	if len(parts) == 0 {
		return slug
	}
	return strings.Join(parts, " ")
}

func firstNonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}
