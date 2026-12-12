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
	"github.com/gopress/gopress/internal/template"
)

type blockPostCtxKey struct{}
type blockQueryCtxKey struct{}
type blockCommentCtxKey struct{}

// WithBlockPost binds a specific Post to ctx for nested Gutenberg blocks (e.g. inside core/post-template).
func WithBlockPost(ctx context.Context, p *query.Post) context.Context {
	return context.WithValue(ctx, blockPostCtxKey{}, p)
}

// WithBlockQuery binds an active WPQuery result to ctx for core/query-pagination and core/query-no-results.
func WithBlockQuery(ctx context.Context, q *query.WPQuery) context.Context {
	return context.WithValue(ctx, blockQueryCtxKey{}, q)
}

// WithBlockComment binds a Comment to ctx for nested core/comment-template blocks.
func WithBlockComment(ctx context.Context, c *query.Comment) context.Context {
	return context.WithValue(ctx, blockCommentCtxKey{}, c)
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

func (e *Engine) currentBlockQuery(ctx context.Context) *query.WPQuery {
	if q, ok := ctx.Value(blockQueryCtxKey{}).(*query.WPQuery); ok && q != nil {
		return q
	}
	if rc := RequestContextFrom(ctx); rc != nil {
		return rc.Query()
	}
	return nil
}

func (e *Engine) currentBlockComment(ctx context.Context) *query.Comment {
	if c, ok := ctx.Value(blockCommentCtxKey{}).(*query.Comment); ok && c != nil {
		return c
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

func blockSupportClasses(base string, attrs map[string]any) string {
	cls := []string{base}
	if extra := attrStr(attrs, "className", ""); extra != "" {
		cls = append(cls, extra)
	}
	if align := attrStr(attrs, "align", ""); align != "" {
		cls = append(cls, "align"+align)
	}
	if bg := attrStr(attrs, "backgroundColor", ""); bg != "" {
		cls = append(cls, "has-background", "has-"+bg+"-background-color")
	}
	if tc := attrStr(attrs, "textColor", ""); tc != "" {
		cls = append(cls, "has-text-color", "has-"+tc+"-color")
	}
	if fs := attrStr(attrs, "fontSize", ""); fs != "" {
		cls = append(cls, "has-"+fs+"-font-size")
	}
	if layout, ok := attrs["layout"].(map[string]any); ok {
		if lt := attrStr(layout, "type", ""); lt != "" {
			cls = append(cls, "is-layout-"+lt)
		}
		if cols := attrInt(layout, "columnCount", 0); cols > 0 {
			cls = append(cls, fmt.Sprintf("columns-%d", cols))
		}
		if jc := attrStr(layout, "justifyContent", ""); jc != "" {
			cls = append(cls, "is-content-justification-"+jc)
		}
		if fw := attrStr(layout, "flexWrap", ""); fw == "nowrap" {
			cls = append(cls, "is-nowrap")
		}
	}
	return strings.Join(cls, " ")
}

func (e *Engine) renderInnerBlocks(ctx context.Context, blocks []content.Block) string {
	var b strings.Builder
	for _, child := range blocks {
		if h, err := e.Blocks.RenderBlock(ctx, child); err == nil {
			b.WriteString(h)
		}
	}
	return b.String()
}

// registerCoreBlocks registers WordPress Core Gutenberg & Full Site Editing (FSE) blocks.
func (e *Engine) registerCoreBlocks() {
	e.Blocks.Register("core/shortcode", func(ctx context.Context, _ map[string]any, inner string, _ content.Block) (string, error) {
		return e.Shortcodes.DoShortcode(ctx, inner)
	})

	// FSE Block Patterns (<!-- wp:pattern {"slug":"theme/pattern-slug"} /-->)
	e.Blocks.Register("core/pattern", func(ctx context.Context, attrs map[string]any, _ string, _ content.Block) (string, error) {
		slug := attrStr(attrs, "slug", "")
		if slug == "" {
			return "", nil
		}
		e.mu.RLock()
		themeSlug := e.activeTheme
		themeDir := e.themeDir
		parentDir := e.parentThemeDir
		e.mu.RUnlock()
		patterns := template.LoadThemePatterns(themeDir, parentDir)
		pat, ok := patterns[slug]
		if !ok {
			return "", nil
		}
		themeURL := strings.TrimRight(e.Cfg.SiteURL, "/") + "/wp-content/themes/" + themeSlug
		evaluated := template.EvaluatePatternMarkup(pat.RawBody, themeURL, e.Cfg.HomeURL)
		return e.Blocks.DoBlocks(ctx, evaluated)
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
		return fmt.Sprintf(`<%s class="%s">%s</%s>`, tag, content.EscAttr(blockSupportClasses("wp-block-site-title", attrs)), inner, tag), nil
	})

	e.Blocks.Register("core/site-tagline", func(ctx context.Context, attrs map[string]any, _ string, _ content.Block) (string, error) {
		desc := content.EscHTML(e.Options.GetString(ctx, "blogdescription", ""))
		return fmt.Sprintf(`<p class="%s">%s</p>`, content.EscAttr(blockSupportClasses("wp-block-site-tagline", attrs)), desc), nil
	})

	e.Blocks.Register("core/site-logo", func(ctx context.Context, attrs map[string]any, _ string, _ content.Block) (string, error) {
		logoIDRaw := e.Options.GetString(ctx, "site_logo", "")
		if logoIDRaw == "" {
			return "", nil
		}
		var logoID int64
		_, _ = fmt.Sscan(logoIDRaw, &logoID)
		if logoID <= 0 {
			return "", nil
		}
		att, err := e.Repo.GetPost(ctx, logoID)
		if err != nil || att == nil {
			return "", nil
		}
		attURL := att.GUID
		if f, err := e.Repo.GetPostMeta(ctx, logoID, "_wp_attached_file", true); err == nil && f != nil && fmt.Sprint(f) != "" {
			attURL = strings.TrimRight(e.Cfg.SiteURL, "/") + "/wp-content/uploads/" + strings.TrimLeft(fmt.Sprint(f), "/")
		}
		width := attrInt(attrs, "width", 120)
		img := fmt.Sprintf(`<img src="%s" alt="%s" width="%d" class="custom-logo" />`, content.EscURL(attURL), content.EscAttr(att.PostTitle), width)
		if attrBool(attrs, "isLink", true) {
			img = fmt.Sprintf(`<a href="%s" class="custom-logo-link" rel="home">%s</a>`, content.EscURL(e.Cfg.HomeURL+"/"), img)
		}
		return fmt.Sprintf(`<div class="%s">%s</div>`, content.EscAttr(blockSupportClasses("wp-block-site-logo", attrs)), img), nil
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
		return fmt.Sprintf(`<%s class="%s">%s</%s>`, tag, content.EscAttr(blockSupportClasses("wp-block-post-title", attrs)), title, tag), nil
	})

	e.Blocks.Register("core/post-content", func(ctx context.Context, attrs map[string]any, _ string, _ content.Block) (string, error) {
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
		return fmt.Sprintf(`<div class="%s">%s</div>`, content.EscAttr(blockSupportClasses("entry-content wp-block-post-content", attrs)), rendered), nil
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
		return fmt.Sprintf(`<div class="%s"><p class="wp-block-post-excerpt__excerpt">%s%s</p></div>`,
			content.EscAttr(blockSupportClasses("wp-block-post-excerpt", attrs)), content.EscHTML(ex), more), nil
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
		return fmt.Sprintf(`<div class="%s">%s</div>`, content.EscAttr(blockSupportClasses("wp-block-post-date", attrs)), inner), nil
	})

	e.Blocks.Register("core/post-terms", func(ctx context.Context, attrs map[string]any, _ string, _ content.Block) (string, error) {
		p := e.currentBlockPost(ctx)
		if p == nil {
			return "", nil
		}
		tax := attrStr(attrs, "term", "category")
		terms, err := e.Repo.GetObjectTerms(ctx, p.ID, tax)
		if err != nil || len(terms) == 0 {
			return "", nil
		}
		sep := attrStr(attrs, "separator", ", ")
		prefix := attrStr(attrs, "prefix", "")
		suffix := attrStr(attrs, "suffix", "")
		basePath := "/category/"
		if tax == "post_tag" {
			basePath = "/tag/"
		} else if tax != "category" {
			basePath = "/" + tax + "/"
		}
		var links []string
		for _, t := range terms {
			u := strings.TrimRight(e.Cfg.HomeURL, "/") + basePath + t.Slug + "/"
			links = append(links, fmt.Sprintf(`<a href="%s" rel="tag">%s</a>`, content.EscURL(u), content.EscHTML(t.Name)))
		}
		return fmt.Sprintf(`<div class="%s">%s%s%s</div>`,
			content.EscAttr(blockSupportClasses("taxonomy-"+tax+" wp-block-post-terms", attrs)),
			prefix, strings.Join(links, sep), suffix), nil
	})

	e.Blocks.Register("core/post-author-name", func(ctx context.Context, attrs map[string]any, _ string, _ content.Block) (string, error) {
		p := e.currentBlockPost(ctx)
		if p == nil {
			return "", nil
		}
		name := "Author"
		if u, err := e.Auth.GetUserByID(ctx, p.PostAuthor); err == nil && u != nil && u.DisplayName != "" {
			name = u.DisplayName
		}
		inner := content.EscHTML(name)
		if attrBool(attrs, "isLink", false) {
			inner = fmt.Sprintf(`<a href="%s/author/%d/" class="wp-block-post-author-name__link">%s</a>`,
				content.EscURL(strings.TrimRight(e.Cfg.HomeURL, "/")), p.PostAuthor, inner)
		}
		return fmt.Sprintf(`<div class="%s">%s</div>`, content.EscAttr(blockSupportClasses("wp-block-post-author-name", attrs)), inner), nil
	})

	e.Blocks.Register("core/post-author", func(ctx context.Context, attrs map[string]any, _ string, _ content.Block) (string, error) {
		p := e.currentBlockPost(ctx)
		if p == nil {
			return "", nil
		}
		name := "Author"
		if u, err := e.Auth.GetUserByID(ctx, p.PostAuthor); err == nil && u != nil && u.DisplayName != "" {
			name = u.DisplayName
		}
		byline := attrStr(attrs, "byline", "")
		byHTML := ""
		if byline != "" {
			byHTML = fmt.Sprintf(`<p class="wp-block-post-author__byline">%s</p>`, content.EscHTML(byline))
		}
		return fmt.Sprintf(`<div class="%s"><div class="wp-block-post-author__content">%s<p class="wp-block-post-author__name">%s</p></div></div>`,
			content.EscAttr(blockSupportClasses("wp-block-post-author", attrs)), byHTML, content.EscHTML(name)), nil
	})

	e.Blocks.Register("core/avatar", func(ctx context.Context, attrs map[string]any, _ string, _ content.Block) (string, error) {
		size := attrInt(attrs, "size", 48)
		return fmt.Sprintf(`<div class="%s"><span class="avatar avatar-%d" style="display:inline-flex;align-items:center;justify-content:center;width:%dpx;height:%dpx;border-radius:50%%;background:#e2e8f0;color:#334155;font-weight:600;font-size:%dpx;">A</span></div>`,
			content.EscAttr(blockSupportClasses("wp-block-avatar", attrs)), size, size, size, max(12, size/2)), nil
	})

	e.Blocks.Register("core/read-more", func(ctx context.Context, attrs map[string]any, _ string, _ content.Block) (string, error) {
		p := e.currentBlockPost(ctx)
		if p == nil {
			return "", nil
		}
		label := attrStr(attrs, "content", "Read more")
		return fmt.Sprintf(`<a class="%s" href="%s">%s</a>`,
			content.EscAttr(blockSupportClasses("wp-block-read-more", attrs)),
			content.EscURL(e.postPermalinkForBlock(ctx, *p)), content.EscHTML(label)), nil
	})

	e.Blocks.Register("core/post-navigation-link", func(ctx context.Context, attrs map[string]any, _ string, _ content.Block) (string, error) {
		p := e.currentBlockPost(ctx)
		if p == nil {
			return "", nil
		}
		navType := attrStr(attrs, "type", "next")
		wpq, err := e.Repo.Execute(ctx, query.QueryArgs{
			PostType:     []string{p.PostType},
			PostStatus:   []string{"publish"},
			PostsPerPage: 50,
			OrderBy:      "date",
			Order:        "DESC",
		}, nil, false)
		if err != nil || wpq == nil || len(wpq.Posts) < 2 {
			return "", nil
		}
		idx := -1
		for i := range wpq.Posts {
			if wpq.Posts[i].ID == p.ID {
				idx = i
				break
			}
		}
		if idx < 0 {
			return "", nil
		}
		var target *query.Post
		if navType == "previous" && idx+1 < len(wpq.Posts) {
			target = &wpq.Posts[idx+1]
		} else if navType != "previous" && idx-1 >= 0 {
			target = &wpq.Posts[idx-1]
		}
		if target == nil {
			return "", nil
		}
		label := attrStr(attrs, "label", "")
		if label == "" || attrBool(attrs, "showTitle", false) {
			if label != "" {
				label = label + ": " + target.PostTitle
			} else {
				label = target.PostTitle
			}
		}
		cls := "post-navigation-link-" + navType + " wp-block-post-navigation-link"
		return fmt.Sprintf(`<div class="%s"><a href="%s" rel="%s">%s</a></div>`,
			content.EscAttr(blockSupportClasses(cls, attrs)),
			content.EscURL(e.postPermalinkForBlock(ctx, *target)), content.EscAttr(navType), content.EscHTML(label)), nil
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
		return fmt.Sprintf(`<figure class="%s">%s</figure>`, content.EscAttr(blockSupportClasses("wp-block-post-featured-image", attrs)), img), nil
	})

	e.Blocks.Register("core/query", func(ctx context.Context, attrs map[string]any, _ string, blk content.Block) (string, error) {
		qa := query.QueryArgs{PostType: []string{"post"}, PostStatus: []string{"publish"}, PostsPerPage: 10, Paged: 1}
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
		var activeQ *query.WPQuery
		if qMap, ok := attrs["query"].(map[string]any); ok && attrBool(qMap, "inherit", false) {
			if rc := RequestContextFrom(ctx); rc != nil {
				activeQ = rc.Query()
			}
		}
		if activeQ == nil {
			if wpq, err := e.Repo.Execute(ctx, qa, nil, false); err == nil {
				activeQ = wpq
			}
		}
		var posts []query.Post
		if activeQ != nil {
			posts = activeQ.Posts
		}
		qCtx := WithBlockQuery(ctx, activeQ)
		var out strings.Builder
		fmt.Fprintf(&out, `<div class="%s">`, content.EscAttr(blockSupportClasses("wp-block-query", attrs)))
		for _, child := range blk.InnerBlocks {
			if child.BlockName == "core/post-template" {
				if len(posts) == 0 {
					continue
				}
				fmt.Fprintf(&out, `<ul class="%s">`, content.EscAttr(blockSupportClasses("wp-block-post-template", child.Attrs)))
				for i := range posts {
					p := posts[i]
					pCtx := WithBlockPost(qCtx, &p)
					out.WriteString(fmt.Sprintf(`<li class="wp-block-post post-%d">`, p.ID))
					out.WriteString(e.renderInnerBlocks(pCtx, child.InnerBlocks))
					out.WriteString(`</li>`)
				}
				out.WriteString(`</ul>`)
			} else {
				if h, err := e.Blocks.RenderBlock(qCtx, child); err == nil {
					out.WriteString(h)
				}
			}
		}
		out.WriteString(`</div>`)
		return out.String(), nil
	})

	e.Blocks.Register("core/query-no-results", func(ctx context.Context, _ map[string]any, inner string, blk content.Block) (string, error) {
		q := e.currentBlockQuery(ctx)
		if q != nil && len(q.Posts) > 0 {
			return "", nil
		}
		if len(blk.InnerBlocks) > 0 {
			return e.renderInnerBlocks(ctx, blk.InnerBlocks), nil
		}
		return inner, nil
	})

	e.Blocks.Register("core/query-title", func(ctx context.Context, attrs map[string]any, _ string, _ content.Block) (string, error) {
		q := e.currentBlockQuery(ctx)
		lvl := attrInt(attrs, "level", 1)
		tag := fmt.Sprintf("h%d", min(6, max(1, lvl)))
		title := ""
		if q != nil {
			switch {
			case q.IsSearch:
				title = "Search results: " + q.Args.Search
			case q.IsCategory:
				title = "Category: " + q.Args.CategoryName
			case q.IsTag:
				title = "Tag: " + q.Args.Tag
			case q.IsArchive:
				title = "Archives"
			}
		}
		if title == "" {
			return "", nil
		}
		return fmt.Sprintf(`<%s class="%s">%s</%s>`, tag, content.EscAttr(blockSupportClasses("wp-block-query-title", attrs)), content.EscHTML(title), tag), nil
	})

	e.Blocks.Register("core/query-pagination", func(ctx context.Context, attrs map[string]any, inner string, blk content.Block) (string, error) {
		q := e.currentBlockQuery(ctx)
		if q == nil || q.MaxNumPages <= 1 {
			return "", nil
		}
		body := inner
		if len(blk.InnerBlocks) > 0 {
			body = e.renderInnerBlocks(ctx, blk.InnerBlocks)
		}
		return fmt.Sprintf(`<nav class="%s" aria-label="Pagination">%s</nav>`, content.EscAttr(blockSupportClasses("wp-block-query-pagination", attrs)), body), nil
	})

	e.Blocks.Register("core/query-pagination-previous", func(ctx context.Context, attrs map[string]any, _ string, _ content.Block) (string, error) {
		q := e.currentBlockQuery(ctx)
		cur := 1
		if q != nil && q.Args.Paged > 1 {
			cur = q.Args.Paged
		}
		if cur <= 1 {
			return "", nil
		}
		label := attrStr(attrs, "label", "Previous Page")
		return fmt.Sprintf(`<a href="?paged=%d" class="wp-block-query-pagination-previous">%s</a>`, cur-1, content.EscHTML(label)), nil
	})

	e.Blocks.Register("core/query-pagination-next", func(ctx context.Context, attrs map[string]any, _ string, _ content.Block) (string, error) {
		q := e.currentBlockQuery(ctx)
		if q == nil || q.MaxNumPages <= 1 {
			return "", nil
		}
		cur := max(1, q.Args.Paged)
		if cur >= q.MaxNumPages {
			return "", nil
		}
		label := attrStr(attrs, "label", "Next Page")
		return fmt.Sprintf(`<a href="?paged=%d" class="wp-block-query-pagination-next">%s</a>`, cur+1, content.EscHTML(label)), nil
	})

	e.Blocks.Register("core/query-pagination-numbers", func(ctx context.Context, _ map[string]any, _ string, _ content.Block) (string, error) {
		q := e.currentBlockQuery(ctx)
		if q == nil || q.MaxNumPages <= 1 {
			return "", nil
		}
		cur := max(1, q.Args.Paged)
		var b strings.Builder
		b.WriteString(`<div class="wp-block-query-pagination-numbers">`)
		for i := 1; i <= q.MaxNumPages; i++ {
			if i == cur {
				fmt.Fprintf(&b, `<span aria-current="page" class="page-numbers current">%d</span>`, i)
			} else {
				fmt.Fprintf(&b, `<a class="page-numbers" href="?paged=%d">%d</a>`, i, i)
			}
		}
		b.WriteString(`</div>`)
		return b.String(), nil
	})

	// FSE Comments Blocks
	e.Blocks.Register("core/comments", func(ctx context.Context, attrs map[string]any, inner string, blk content.Block) (string, error) {
		body := inner
		if len(blk.InnerBlocks) > 0 {
			body = e.renderInnerBlocks(ctx, blk.InnerBlocks)
		}
		return fmt.Sprintf(`<div id="comments" class="%s">%s</div>`, content.EscAttr(blockSupportClasses("wp-block-comments", attrs)), body), nil
	})

	e.Blocks.Register("core/comments-title", func(ctx context.Context, attrs map[string]any, _ string, _ content.Block) (string, error) {
		p := e.currentBlockPost(ctx)
		if p == nil {
			return "", nil
		}
		comments, _ := e.Repo.GetComments(ctx, p.ID, true)
		lvl := attrInt(attrs, "level", 2)
		tag := fmt.Sprintf("h%d", min(6, max(1, lvl)))
		label := "Comments"
		if len(comments) == 1 {
			label = fmt.Sprintf("One response to %q", p.PostTitle)
		} else if len(comments) > 1 {
			label = fmt.Sprintf("%d responses to %q", len(comments), p.PostTitle)
		}
		return fmt.Sprintf(`<%s class="%s">%s</%s>`, tag, content.EscAttr(blockSupportClasses("wp-block-comments-title", attrs)), content.EscHTML(label), tag), nil
	})

	e.Blocks.Register("core/comment-template", func(ctx context.Context, _ map[string]any, _ string, blk content.Block) (string, error) {
		p := e.currentBlockPost(ctx)
		if p == nil {
			return "", nil
		}
		comments, err := e.Repo.GetComments(ctx, p.ID, true)
		if err != nil || len(comments) == 0 {
			return "", nil
		}
		var b strings.Builder
		b.WriteString(`<ol class="wp-block-comment-template">`)
		for i := range comments {
			c := comments[i]
			cCtx := WithBlockComment(ctx, &c)
			fmt.Fprintf(&b, `<li id="comment-%d" class="comment">`, c.CommentID)
			b.WriteString(e.renderInnerBlocks(cCtx, blk.InnerBlocks))
			b.WriteString(`</li>`)
		}
		b.WriteString(`</ol>`)
		return b.String(), nil
	})

	e.Blocks.Register("core/comment-author-name", func(ctx context.Context, attrs map[string]any, _ string, _ content.Block) (string, error) {
		c := e.currentBlockComment(ctx)
		if c == nil {
			return "", nil
		}
		return fmt.Sprintf(`<div class="%s">%s</div>`, content.EscAttr(blockSupportClasses("wp-block-comment-author-name", attrs)), content.EscHTML(c.CommentAuthor)), nil
	})

	e.Blocks.Register("core/comment-date", func(ctx context.Context, attrs map[string]any, _ string, _ content.Block) (string, error) {
		c := e.currentBlockComment(ctx)
		if c == nil {
			return "", nil
		}
		return fmt.Sprintf(`<div class="%s"><time datetime="%s">%s</time></div>`,
			content.EscAttr(blockSupportClasses("wp-block-comment-date", attrs)), content.EscHTML(c.CommentDate), content.EscHTML(c.CommentDate)), nil
	})

	e.Blocks.Register("core/comment-content", func(ctx context.Context, attrs map[string]any, _ string, _ content.Block) (string, error) {
		c := e.currentBlockComment(ctx)
		if c == nil {
			return "", nil
		}
		return fmt.Sprintf(`<div class="%s">%s</div>`, content.EscAttr(blockSupportClasses("wp-block-comment-content", attrs)), content.WPAutop(content.EscHTML(c.CommentContent))), nil
	})

	e.Blocks.Register("core/post-comments-form", func(ctx context.Context, attrs map[string]any, _ string, _ content.Block) (string, error) {
		p := e.currentBlockPost(ctx)
		if p == nil || p.CommentStatus == "closed" {
			return "", nil
		}
		return fmt.Sprintf(`<div class="%s"><div id="respond" class="comment-respond"><h3 class="comment-reply-title">Leave a Reply</h3><form action="%s/wp-comments-post.php" method="post" class="comment-form"><input type="hidden" name="comment_post_ID" value="%d" /><p><label for="author">Name</label><input id="author" name="author" type="text" required /></p><p><label for="email">Email</label><input id="email" name="email" type="email" required /></p><p><label for="comment">Comment</label><textarea id="comment" name="comment" rows="5" required></textarea></p><p><button type="submit" class="wp-block-button__link wp-element-button">Post Comment</button></p></form></div></div>`,
			content.EscAttr(blockSupportClasses("wp-block-post-comments-form", attrs)), content.EscURL(strings.TrimRight(e.Cfg.HomeURL, "/")), p.ID), nil
	})

	// DB-First Template Parts (wp_template_part CPT -> child parts/<slug>.html -> parent parts/<slug>.html)
	e.Blocks.Register("core/template-part", func(ctx context.Context, attrs map[string]any, _ string, _ content.Block) (string, error) {
		slug := attrStr(attrs, "slug", "")
		if slug == "" {
			return "", nil
		}
		var rawStr string
		// 1. Check Site Editor DB override (wp_template_part)
		if p, err := e.Repo.GetPostByPath(ctx, slug, "wp_template_part"); err == nil && p != nil && strings.TrimSpace(p.PostContent) != "" {
			rawStr = p.PostContent
		}
		// 2. Fallback to child theme parts/<slug>.html, then parent theme parts/<slug>.html
		if rawStr == "" {
			e.mu.RLock()
			themeDir := e.themeDir
			parentDir := e.parentThemeDir
			e.mu.RUnlock()
			for _, dir := range []string{themeDir, parentDir} {
				if dir == "" {
					continue
				}
				partPath, err := security.SafeJoin(dir, filepath.Join("parts", slug+".html"))
				if err != nil {
					continue
				}
				if raw, err := os.ReadFile(partPath); err == nil {
					rawStr = string(raw)
					break
				}
			}
		}
		if rawStr == "" {
			return "", nil
		}
		rendered, err := e.Blocks.DoBlocks(ctx, rawStr)
		if err != nil {
			return "", err
		}
		tag := attrStr(attrs, "tagName", "div")
		if tag != "header" && tag != "footer" && tag != "main" && tag != "aside" && tag != "section" {
			tag = "div"
		}
		return fmt.Sprintf(`<%s class="%s">%s</%s>`, tag, content.EscAttr(blockSupportClasses("wp-block-template-part", attrs)), rendered, tag), nil
	})

	e.Blocks.Register("core/navigation", func(ctx context.Context, attrs map[string]any, inner string, blk content.Block) (string, error) {
		navCls := blockSupportClasses("wp-block-navigation", attrs)
		if layout, ok := attrs["layout"].(map[string]any); ok {
			if jc := attrStr(layout, "justifyContent", ""); jc != "" {
				navCls += " items-justified-" + jc
			}
		}
		if len(blk.InnerBlocks) > 0 {
			return fmt.Sprintf(`<nav class="%s"><ul class="wp-block-navigation__container is-responsive wp-block-navigation">%s</ul></nav>`,
				content.EscAttr(navCls), e.renderInnerBlocks(ctx, blk.InnerBlocks)), nil
		}
		if strings.TrimSpace(inner) != "" {
			return fmt.Sprintf(`<nav class="%s">%s</nav>`, content.EscAttr(navCls), inner), nil
		}
		wpq, err := e.Repo.Execute(ctx, query.QueryArgs{PostType: []string{"page"}, PostStatus: []string{"publish"}, PostsPerPage: 10, OrderBy: "menu_order", Order: "ASC"}, nil, false)
		if err != nil {
			return `<nav class="wp-block-navigation"></nav>`, nil
		}
		var frontPageID int64
		if e.Options.GetString(ctx, "show_on_front", "posts") == "page" {
			_, _ = fmt.Sscan(strings.TrimSpace(e.Options.GetString(ctx, "page_on_front", "0")), &frontPageID)
		}
		var b strings.Builder
		fmt.Fprintf(&b, `<nav class="%s"><ul class="wp-block-navigation__container is-responsive wp-block-navigation">`, content.EscAttr(navCls))
		for _, pg := range wpq.Posts {
			href := e.postPermalinkForBlock(ctx, pg)
			if frontPageID > 0 && pg.ID == frontPageID {
				href = strings.TrimRight(e.Cfg.HomeURL, "/") + "/"
			}
			b.WriteString(fmt.Sprintf(`<li class="wp-block-navigation-item wp-block-navigation-link"><a class="wp-block-navigation-item__content" href="%s"><span class="wp-block-navigation-item__label">%s</span></a></li>`,
				content.EscURL(href), content.EscHTML(pg.PostTitle)))
		}
		b.WriteString(`</ul></nav>`)
		return b.String(), nil
	})

	e.Blocks.Register("core/navigation-link", func(_ context.Context, attrs map[string]any, _ string, _ content.Block) (string, error) {
		label := attrStr(attrs, "label", "")
		url := attrStr(attrs, "url", "#")
		if label == "" {
			return "", nil
		}
		return fmt.Sprintf(`<li class="wp-block-navigation-item wp-block-navigation-link"><a class="wp-block-navigation-item__content" href="%s"><span class="wp-block-navigation-item__label">%s</span></a></li>`, content.EscURL(url), content.EscHTML(label)), nil
	})

	e.Blocks.Register("core/page-list", func(ctx context.Context, _ map[string]any, _ string, _ content.Block) (string, error) {
		wpq, err := e.Repo.Execute(ctx, query.QueryArgs{PostType: []string{"page"}, PostStatus: []string{"publish"}, PostsPerPage: 20, OrderBy: "menu_order", Order: "ASC"}, nil, false)
		if err != nil {
			return "", nil
		}
		var b strings.Builder
		for _, pg := range wpq.Posts {
			fmt.Fprintf(&b, `<li class="wp-block-pages-list__item wp-block-navigation-item"><a class="wp-block-pages-list__item__link wp-block-navigation-item__content" href="%s">%s</a></li>`,
				content.EscURL(e.postPermalinkForBlock(ctx, pg)), content.EscHTML(pg.PostTitle))
		}
		return b.String(), nil
	})

	e.Blocks.Register("core/search", func(_ context.Context, attrs map[string]any, _ string, _ content.Block) (string, error) {
		label := content.EscHTML(attrStr(attrs, "label", "Search"))
		btn := content.EscHTML(attrStr(attrs, "buttonText", "Search"))
		placeholder := content.EscAttr(attrStr(attrs, "placeholder", ""))
		showLabel := attrBool(attrs, "showLabel", true)
		btnPos := attrStr(attrs, "buttonPosition", "button-outside")
		useIcon := attrBool(attrs, "buttonUseIcon", false)

		baseCls := "wp-block-search"
		if btnPos == "button-only" {
			baseCls += " wp-block-search__button-only wp-block-search__searchfield-hidden"
		} else if btnPos == "button-inside" {
			baseCls += " wp-block-search__button-inside"
		} else {
			baseCls += " wp-block-search__button-outside"
		}
		if useIcon {
			baseCls += " wp-block-search__icon-button"
		} else {
			baseCls += " wp-block-search__text-button"
		}
		labelCls := "wp-block-search__label"
		if !showLabel {
			labelCls += " screen-reader-text"
		}
		btnHTML := fmt.Sprintf(`<button type="submit" class="wp-block-search__button">%s</button>`, btn)
		if useIcon {
			svg := `<svg class="search-icon" viewBox="0 0 24 24" width="24" height="24" aria-hidden="true"><path d="M13 5c-3.3 0-6 2.7-6 6 0 1.4.5 2.7 1.3 3.7l-3.8 3.8 1.1 1.1 3.8-3.8c1 .8 2.3 1.3 3.7 1.3 3.3 0 6-2.7 6-6S16.3 5 13 5zm0 10.5c-2.5 0-4.5-2-4.5-4.5s2-4.5 4.5-4.5 4.5 2 4.5 4.5-2 4.5-4.5 4.5z"></path></svg>`
			btnHTML = fmt.Sprintf(`<button type="submit" aria-label="%s" class="wp-block-search__button has-icon wp-element-button">%s</button>`, btn, svg)
		}
		return fmt.Sprintf(`<form role="search" method="get" action="%s/" class="%s"><label class="%s" for="wp-block-search__input-1">%s</label><div class="wp-block-search__inside-wrapper"><input class="wp-block-search__input" id="wp-block-search__input-1" placeholder="%s" type="search" name="s" required />%s</div></form>`,
			content.EscURL(e.Cfg.HomeURL), content.EscAttr(blockSupportClasses(baseCls, attrs)), labelCls, label, placeholder, btnHTML), nil
	})

	for _, wrapDef := range []struct{ block, cls, defTag string }{
		{"core/group", "wp-block-group", "div"},
		{"core/columns", "wp-block-columns", "div"},
		{"core/column", "wp-block-column", "div"},
		{"core/buttons", "wp-block-buttons", "div"},
	} {
		wd := wrapDef
		e.Blocks.Register(wd.block, func(_ context.Context, attrs map[string]any, inner string, _ content.Block) (string, error) {
			trimmed := strings.TrimSpace(inner)
			openEnd := strings.IndexByte(trimmed, '>')
			if openEnd > 0 && strings.Contains(trimmed[:openEnd], wd.cls) {
				// Inspect ONLY the outer opening tag so nested child flex/grid groups never suppress parent layout classes!
				openTag := trimmed[:openEnd]
				if layout, ok := attrs["layout"].(map[string]any); ok {
					var extra []string
					if lt := attrStr(layout, "type", ""); lt != "" && !strings.Contains(openTag, "is-layout-"+lt) {
						extra = append(extra, "is-layout-"+lt)
					}
					if cols := attrInt(layout, "columnCount", 0); cols > 0 {
						cCls := fmt.Sprintf("columns-%d", cols)
						if !strings.Contains(openTag, cCls) {
							extra = append(extra, cCls)
						}
					}
					if jc := attrStr(layout, "justifyContent", ""); jc != "" && !strings.Contains(openTag, "is-content-justification-"+jc) {
						extra = append(extra, "is-content-justification-"+jc)
					}
					if fw := attrStr(layout, "flexWrap", ""); fw == "nowrap" && !strings.Contains(openTag, "is-nowrap") {
						extra = append(extra, "is-nowrap")
					}
					if len(extra) > 0 {
						openTag = strings.Replace(openTag, wd.cls, wd.cls+" "+strings.Join(extra, " "), 1)
						return openTag + trimmed[openEnd:], nil
					}
				}
				return inner, nil
			}
			tag := attrStr(attrs, "tagName", wd.defTag)
			if tag != "div" && tag != "section" && tag != "main" && tag != "header" && tag != "footer" && tag != "article" && tag != "aside" {
				tag = wd.defTag
			}
			return fmt.Sprintf(`<%s class="%s">%s</%s>`, tag, content.EscAttr(blockSupportClasses(wd.cls, attrs)), inner, tag), nil
		})
	}

	// WordPress Core render_block_{blockName} filter hook (only dispatched when a theme/plugin registered a listener)
	e.Blocks.PostRenderFilter = func(ctx context.Context, blockName, html string, blk content.Block) string {
		filterTag := "render_block_" + blockName
		if !e.BaseHooks.HasFilter(filterTag) {
			return html
		}
		blkMap := map[string]any{
			"blockName": blockName,
			"attrs":     blk.Attrs,
			"innerHTML": blk.InnerHTML,
		}
		if res, err := e.BaseHooks.ApplyFilters(ctx, filterTag, html, blkMap); err == nil && res != nil {
			return fmt.Sprint(res)
		}
		return html
	}

	// WordPress 6.5+ Block Bindings API (metadata.bindings.content) for paragraph & heading blocks
	for _, boundBlock := range []string{"core/paragraph", "core/heading"} {
		e.Blocks.Register(boundBlock, func(ctx context.Context, attrs map[string]any, inner string, _ content.Block) (string, error) {
			val, ok := e.resolveBlockContentBinding(ctx, attrs)
			if !ok {
				return inner, nil
			}
			// Replace inner text of the outer <p ...>...</p> or <hN ...>...</hN> tag cleanly
			openEnd := strings.IndexByte(inner, '>')
			closeStart := strings.LastIndex(inner, "</")
			if openEnd >= 0 && closeStart > openEnd {
				return inner[:openEnd+1] + content.EscHTML(val) + inner[closeStart:], nil
			}
			return inner, nil
		})
	}
}

// resolveBlockContentBinding resolves WordPress 6.5+ metadata.bindings.content for core/post-meta
// and prefixed custom post-meta / taxonomy bindings on the current query loop post.
func (e *Engine) resolveBlockContentBinding(ctx context.Context, attrs map[string]any) (string, bool) {
	metaMap, _ := attrs["metadata"].(map[string]any)
	bindings, _ := metaMap["bindings"].(map[string]any)
	contentBind, _ := bindings["content"].(map[string]any)
	if contentBind == nil {
		return "", false
	}
	source := attrStr(contentBind, "source", "")
	argsMap, _ := contentBind["args"].(map[string]any)
	key := attrStr(argsMap, "key", "")
	if source == "" || key == "" {
		return "", false
	}
	p := e.currentBlockPost(ctx)
	if p == nil {
		return "", false
	}

	// 1. Standard WordPress core/post-meta binding
	if source == "core/post-meta" {
		if raw, err := e.Repo.GetPostMeta(ctx, p.ID, key, true); err == nil && raw != nil {
			return fmt.Sprint(raw), true
		}
		return "", false
	}

	// 2. Custom namespace/entity binding (e.g. "south/property" -> tries "south_<key>", "_<key>", "<key>", or taxonomy "<entity>_<key>")
	nsParts := strings.SplitN(source, "/", 2)
	ns := nsParts[0]
	entity := ""
	if len(nsParts) == 2 {
		entity = nsParts[1]
	}

	// Check matching taxonomy terms first if key matches "<entity>_<key>" (e.g. property_status, property_type, property_city)
	if entity != "" {
		if terms, err := e.Repo.GetObjectTerms(ctx, p.ID, entity+"_"+key); err == nil && len(terms) > 0 {
			return terms[0].Name, true
		}
	}

	for _, metaKey := range []string{ns + "_" + key, "_" + key, key} {
		raw, err := e.Repo.GetPostMeta(ctx, p.ID, metaKey, true)
		if err != nil || raw == nil {
			continue
		}
		s := strings.TrimSpace(fmt.Sprint(raw))
		if key == "new" {
			if s == "1" || strings.EqualFold(s, "true") {
				return " ", true
			}
			return "", true
		}
		if s == "" {
			continue
		}
		if key == "price" {
			var n int64
			if _, scanErr := fmt.Sscan(s, &n); scanErr == nil && n > 0 {
				formatted := "$" + formatIntSpaces(n)
				if entity != "" {
					if terms, tErr := e.Repo.GetObjectTerms(ctx, p.ID, entity+"_status"); tErr == nil {
						for _, tm := range terms {
							if strings.EqualFold(tm.Slug, "rent") {
								formatted += " /mo"
								break
							}
						}
					}
				}
				return formatted, true
			}
		}
		if key == "area" {
			var n int64
			if _, scanErr := fmt.Sscan(s, &n); scanErr == nil && n > 0 {
				return formatIntCommas(n) + " sq ft", true
			}
		}
		return s, true
	}
	return "", false
}

func formatIntSpaces(n int64) string {
	return strings.ReplaceAll(formatIntCommas(n), ",", " ")
}

func formatIntCommas(n int64) string {
	s := fmt.Sprintf("%d", n)
	if len(s) <= 3 {
		return s
	}
	var out []byte
	rem := len(s) % 3
	if rem > 0 {
		out = append(out, s[:rem]...)
	}
	for i := rem; i < len(s); i += 3 {
		if len(out) > 0 {
			out = append(out, ',')
		}
		out = append(out, s[i:i+3]...)
	}
	return string(out)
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
