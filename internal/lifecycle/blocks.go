package lifecycle

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/gopress/gopress/internal/content"
	"github.com/gopress/gopress/internal/query"
	"github.com/gopress/gopress/internal/rewrite"
	"github.com/gopress/gopress/internal/security"
)

type blockPostCtxKey struct{}

// WithBlockPost binds a specific Post to ctx for nested Gutenberg blocks (e.g. inside core/post-template).
func WithBlockPost(ctx context.Context, p *query.Post) context.Context {
	return context.WithValue(ctx, blockPostCtxKey{}, p)
}

func (e *Engine) currentBlockPost(ctx context.Context) *query.Post {
	if p, ok := ctx.Value(blockPostCtxKey{}).(*query.Post); ok && p != nil {
		return p
	}
	if rc := RequestContextFrom(ctx); rc != nil {
		if q := rc.Query(); q != nil {
			if cur := q.CurrentPost(); cur != nil {
				return cur
			}
		}
	}
	return nil
}

func (e *Engine) postPermalinkForBlock(ctx context.Context, p query.Post) string {
	permStruct := e.Options.GetString(ctx, "permalink_structure", "/%year%/%monthnum%/%postname%/")
	primaryCat := ""
	if p.PostType == "post" && strings.Contains(permStruct, "%category%") {
		if cats, err := e.Repo.GetObjectTerms(ctx, p.ID, "category"); err == nil && len(cats) > 0 {
			primaryCat = cats[0].Slug
		}
	}
	return rewrite.FormatPostPermalink(e.Cfg.HomeURL, permStruct, p, primaryCat, "")
}

func attrStr(attrs map[string]any, key, def string) string {
	if attrs == nil {
		return def
	}
	v, ok := attrs[key]
	if !ok || v == nil {
		return def
	}
	return fmt.Sprint(v)
}

func attrInt(attrs map[string]any, key string, def int) int {
	if attrs == nil {
		return def
	}
	v, ok := attrs[key]
	if !ok || v == nil {
		return def
	}
	switch x := v.(type) {
	case int:
		return x
	case float64:
		return int(x)
	default:
		return def
	}
}

func attrBool(attrs map[string]any, key string, def bool) bool {
	if attrs == nil {
		return def
	}
	v, ok := attrs[key]
	if !ok || v == nil {
		return def
	}
	if b, ok := v.(bool); ok {
		return b
	}
	return def
}

// registerCoreBlocks registers WordPress Core Gutenberg & Full Site Editing (FSE) blocks.
func (e *Engine) registerCoreBlocks() {
	e.Blocks.Register("core/shortcode", func(ctx context.Context, _ map[string]any, inner string, _ content.Block) (string, error) {
		return e.Shortcodes.DoShortcode(ctx, inner)
	})

	e.Blocks.Register("core/site-title", func(ctx context.Context, attrs map[string]any, _ string, _ content.Block) (string, error) {
		name := content.EscHTML(e.Options.GetString(ctx, "blogname", "GoPress"))
		lvl := attrInt(attrs, "level", 1)
		tag := "h1"
		if lvl >= 1 && lvl <= 6 {
			tag = fmt.Sprintf("h%d", lvl)
		} else if lvl == 0 {
			tag = "p"
		}
		inner := name
		if attrBool(attrs, "isLink", true) {
			inner = fmt.Sprintf(`<a href="%s" rel="home">%s</a>`, content.EscURL(e.Cfg.HomeURL+"/"), name)
		}
		return fmt.Sprintf(`<%s class="wp-block-site-title">%s</%s>`, tag, inner, tag), nil
	})

	e.Blocks.Register("core/site-tagline", func(ctx context.Context, _ map[string]any, _ string, _ content.Block) (string, error) {
		desc := content.EscHTML(e.Options.GetString(ctx, "blogdescription", ""))
		return fmt.Sprintf(`<p class="wp-block-site-tagline">%s</p>`, desc), nil
	})

	e.Blocks.Register("core/post-title", func(ctx context.Context, attrs map[string]any, _ string, _ content.Block) (string, error) {
		p := e.currentBlockPost(ctx)
		if p == nil {
			return "", nil
		}
		lvl := attrInt(attrs, "level", 2)
		tag := "h2"
		if lvl >= 1 && lvl <= 6 {
			tag = fmt.Sprintf("h%d", lvl)
		}
		title := content.EscHTML(p.PostTitle)
		if attrBool(attrs, "isLink", false) {
			title = fmt.Sprintf(`<a href="%s">%s</a>`, content.EscURL(e.postPermalinkForBlock(ctx, *p)), title)
		}
		return fmt.Sprintf(`<%s class="wp-block-post-title">%s</%s>`, tag, title, tag), nil
	})

	e.Blocks.Register("core/post-content", func(ctx context.Context, _ map[string]any, _ string, _ content.Block) (string, error) {
		p := e.currentBlockPost(ctx)
		if p == nil {
			return "", nil
		}
		rendered, err := e.Blocks.DoBlocks(ctx, p.PostContent)
		if err != nil {
			rendered = p.PostContent
		}
		rendered = content.WPAutop(rendered)
		rendered, _ = e.Shortcodes.DoShortcode(ctx, rendered)
		return fmt.Sprintf(`<div class="entry-content wp-block-post-content">%s</div>`, rendered), nil
	})

	e.Blocks.Register("core/post-excerpt", func(ctx context.Context, attrs map[string]any, _ string, _ content.Block) (string, error) {
		p := e.currentBlockPost(ctx)
		if p == nil {
			return "", nil
		}
		ex := p.PostExcerpt
		if ex == "" {
			plain := strings.TrimSpace(stripHTMLSimple(p.PostContent))
			maxLen := attrInt(attrs, "excerptLength", 180)
			if len(plain) > maxLen {
				plain = plain[:maxLen] + "..."
			}
			ex = plain
		}
		more := ""
		if mt := attrStr(attrs, "moreText", ""); mt != "" {
			more = fmt.Sprintf(` <a class="wp-block-post-excerpt__more-link" href="%s">%s</a>`,
				content.EscURL(e.postPermalinkForBlock(ctx, *p)), content.EscHTML(mt))
		}
		return fmt.Sprintf(`<div class="wp-block-post-excerpt"><p class="wp-block-post-excerpt__excerpt">%s%s</p></div>`, content.EscHTML(ex), more), nil
	})

	e.Blocks.Register("core/post-date", func(ctx context.Context, attrs map[string]any, _ string, _ content.Block) (string, error) {
		p := e.currentBlockPost(ctx)
		if p == nil || p.PostDate == "" {
			return "", nil
		}
		disp := p.PostDate
		if len(disp) >= 10 {
			disp = disp[:10]
		}
		inner := fmt.Sprintf(`<time datetime="%s">%s</time>`, content.EscHTML(p.PostDate), content.EscHTML(disp))
		if attrBool(attrs, "isLink", false) {
			inner = fmt.Sprintf(`<a href="%s">%s</a>`, content.EscURL(e.postPermalinkForBlock(ctx, *p)), inner)
		}
		return fmt.Sprintf(`<div class="wp-block-post-date">%s</div>`, inner), nil
	})

	e.Blocks.Register("core/post-featured-image", func(ctx context.Context, attrs map[string]any, _ string, _ content.Block) (string, error) {
		p := e.currentBlockPost(ctx)
		if p == nil {
			return "", nil
		}
		thumbRaw, err := e.Repo.GetPostMeta(ctx, p.ID, "_thumbnail_id", true)
		if err != nil || thumbRaw == nil || fmt.Sprint(thumbRaw) == "" {
			return "", nil
		}
		var thumbID int64
		_, _ = fmt.Sscan(fmt.Sprint(thumbRaw), &thumbID)
		if thumbID <= 0 {
			return "", nil
		}
		att, err := e.Repo.GetPost(ctx, thumbID)
		if err != nil || att == nil {
			return "", nil
		}
		attURL := att.GUID
		if f, err := e.Repo.GetPostMeta(ctx, thumbID, "_wp_attached_file", true); err == nil && f != nil && fmt.Sprint(f) != "" {
			attURL = strings.TrimRight(e.Cfg.SiteURL, "/") + "/wp-content/uploads/" + strings.TrimLeft(fmt.Sprint(f), "/")
		}
		img := fmt.Sprintf(`<img src="%s" alt="%s" class="wp-post-image" />`, content.EscURL(attURL), content.EscHTML(att.PostTitle))
		if attrBool(attrs, "isLink", false) {
			img = fmt.Sprintf(`<a href="%s">%s</a>`, content.EscURL(e.postPermalinkForBlock(ctx, *p)), img)
		}
		return fmt.Sprintf(`<figure class="wp-block-post-featured-image">%s</figure>`, img), nil
	})

	e.Blocks.Register("core/query", func(ctx context.Context, attrs map[string]any, _ string, blk content.Block) (string, error) {
		qa := query.QueryArgs{PostType: []string{"post"}, PostStatus: []string{"publish"}, PostsPerPage: 10}
		if qMap, ok := attrs["query"].(map[string]any); ok {
			if pp := attrInt(qMap, "perPage", 0); pp > 0 {
				qa.PostsPerPage = pp
			}
			if pt := attrStr(qMap, "postType", ""); pt != "" {
				qa.PostType = []string{pt}
			}
			if ob := attrStr(qMap, "orderBy", ""); ob != "" {
				qa.OrderBy = ob
			}
			if ord := attrStr(qMap, "order", ""); ord != "" {
				qa.Order = ord
			}
		}
		var posts []query.Post
		if qMap, ok := attrs["query"].(map[string]any); ok && attrBool(qMap, "inherit", false) {
			if rc := RequestContextFrom(ctx); rc != nil {
				if q := rc.Query(); q != nil {
					posts = q.Posts
				}
			}
		} else {
			if wpq, err := e.Repo.Execute(ctx, qa, nil, false); err == nil {
				posts = wpq.Posts
			}
		}
		var out strings.Builder
		out.WriteString(`<div class="wp-block-query">`)
		for _, child := range blk.InnerBlocks {
			if child.BlockName == "core/post-template" {
				out.WriteString(`<ul class="wp-block-post-template">`)
				for i := range posts {
					p := posts[i]
					pCtx := WithBlockPost(ctx, &p)
					out.WriteString(fmt.Sprintf(`<li class="wp-block-post post-%d">`, p.ID))
					for _, tplChild := range child.InnerBlocks {
						h, err := e.Blocks.RenderBlock(pCtx, tplChild)
						if err == nil {
							out.WriteString(h)
						}
					}
					out.WriteString(`</li>`)
				}
				out.WriteString(`</ul>`)
			} else {
				h, err := e.Blocks.RenderBlock(ctx, child)
				if err == nil {
					out.WriteString(h)
				}
			}
		}
		out.WriteString(`</div>`)
		return out.String(), nil
	})

	e.Blocks.Register("core/template-part", func(ctx context.Context, attrs map[string]any, _ string, _ content.Block) (string, error) {
		slug := attrStr(attrs, "slug", "")
		if slug == "" {
			return "", nil
		}
		_, themeDir := e.ActiveTheme()
		if themeDir == "" {
			return "", nil
		}
		partPath, err := security.SafeJoin(themeDir, filepath.Join("parts", slug+".html"))
		if err != nil {
			return "", nil
		}
		raw, err := os.ReadFile(partPath)
		if err != nil {
			return "", nil
		}
		rendered, err := e.Blocks.DoBlocks(ctx, string(raw))
		if err != nil {
			return "", err
		}
		tag := attrStr(attrs, "tagName", "div")
		if tag != "header" && tag != "footer" && tag != "main" && tag != "aside" && tag != "section" {
			tag = "div"
		}
		return fmt.Sprintf(`<%s class="wp-block-template-part">%s</%s>`, tag, rendered, tag), nil
	})

	e.Blocks.Register("core/navigation", func(ctx context.Context, _ map[string]any, inner string, _ content.Block) (string, error) {
		if strings.TrimSpace(inner) != "" {
			return fmt.Sprintf(`<nav class="wp-block-navigation">%s</nav>`, inner), nil
		}
		wpq, err := e.Repo.Execute(ctx, query.QueryArgs{PostType: []string{"page"}, PostStatus: []string{"publish"}, PostsPerPage: 10, OrderBy: "menu_order", Order: "ASC"}, nil, false)
		if err != nil {
			return `<nav class="wp-block-navigation"></nav>`, nil
		}
		var b strings.Builder
		b.WriteString(`<nav class="wp-block-navigation"><ul class="wp-block-navigation__container">`)
		for _, pg := range wpq.Posts {
			b.WriteString(fmt.Sprintf(`<li class="wp-block-navigation-item"><a href="%s">%s</a></li>`,
				content.EscURL(e.postPermalinkForBlock(ctx, pg)), content.EscHTML(pg.PostTitle)))
		}
		b.WriteString(`</ul></nav>`)
		return b.String(), nil
	})

	e.Blocks.Register("core/search", func(_ context.Context, attrs map[string]any, _ string, _ content.Block) (string, error) {
		label := content.EscHTML(attrStr(attrs, "label", "Search"))
		btn := content.EscHTML(attrStr(attrs, "buttonText", "Search"))
		return fmt.Sprintf(`<form role="search" method="get" action="%s/" class="wp-block-search"><label class="wp-block-search__label">%s</label><input type="search" class="wp-block-search__input" name="s" /><button type="submit" class="wp-block-search__button">%s</button></form>`,
			content.EscURL(e.Cfg.HomeURL), label, btn), nil
	})

	for _, wrapDef := range []struct{ block, cls, defTag string }{
		{"core/group", "wp-block-group", "div"},
		{"core/columns", "wp-block-columns", "div"},
		{"core/column", "wp-block-column", "div"},
	} {
		wd := wrapDef
		e.Blocks.Register(wd.block, func(_ context.Context, attrs map[string]any, inner string, _ content.Block) (string, error) {
			if strings.Contains(inner, wd.cls) {
				return inner, nil
			}
			tag := attrStr(attrs, "tagName", wd.defTag)
			if tag != "div" && tag != "section" && tag != "main" && tag != "header" && tag != "footer" && tag != "article" && tag != "aside" {
				tag = wd.defTag
			}
			cls := wd.cls
			if extra := attrStr(attrs, "className", ""); extra != "" {
				cls += " " + extra
			}
			if align := attrStr(attrs, "align", ""); align != "" {
				cls += " align" + align
			}
			return fmt.Sprintf(`<%s class="%s">%s</%s>`, tag, content.EscHTML(cls), inner, tag), nil
		})
	}
}

func stripHTMLSimple(s string) string {
	var b strings.Builder
	inTag := false
	for i := 0; i < len(s); i++ {
		if s[i] == '<' {
			inTag = true
			continue
		}
		if s[i] == '>' {
			inTag = false
			continue
		}
		if !inTag {
			b.WriteByte(s[i])
		}
	}
	return b.String()
}
