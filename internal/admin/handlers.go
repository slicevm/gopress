package admin

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gopress/gopress/internal/auth"
	"github.com/gopress/gopress/internal/content"
	"github.com/gopress/gopress/internal/lifecycle"
	"github.com/gopress/gopress/internal/query"
	"github.com/gopress/gopress/internal/security"
)

// Handler serves the WordPress-compatible /wp-admin/ control panel with CSRF nonce enforcement.
type Handler struct {
	engine *lifecycle.Engine
}

// NewHandler creates a modular WordPress Admin handler bound to Engine.
func NewHandler(eng *lifecycle.Engine) *Handler {
	return &Handler{engine: eng}
}

func (h *Handler) currentUser(r *http.Request) (*auth.User, string) {
	return authenticateCookie(h.engine, r)
}

func (h *Handler) makeNonce(action string, u *auth.User, tok string) string {
	var uid int64
	if u != nil {
		uid = u.ID
	}
	return h.engine.Auth.CreateNonce(action, uid, tok, time.Now())
}

func (h *Handler) verifyNonce(nonce, action string, u *auth.User, tok string) bool {
	var uid int64
	if u != nil {
		uid = u.ID
	}
	return h.engine.Auth.VerifyNonce(nonce, action, uid, tok, time.Now()) > 0
}

// ServeHTTP routes all /wp-admin/* screens.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	user, tok := h.currentUser(r)
	if user == nil {
		http.Redirect(w, r, "/wp-login.php?redirect_to="+r.URL.RequestURI(), http.StatusFound)
		return
	}

	ctx := r.Context()
	path := strings.TrimPrefix(r.URL.Path, "/wp-admin")
	path = strings.Trim(path, "/")

	siteName := h.engine.Options.GetString(ctx, "blogname", "GoPress")

	// Direct WordPress Settings API POST handler (/wp-admin/options.php)
	if path == "options.php" {
		h.handleOptionsPost(ctx, w, r, user, tok)
		return
	}

	// Any WordPress plugin admin screen (/wp-admin/admin.php?page=... or parent.php?page=...)
	// or custom WordPress admin_action_{$action} handler (e.g. /wp-admin/post.php?post=100&action=elementor)
	actParam := strings.TrimSpace(r.URL.Query().Get("action"))
	isCustomAdminAction := (path == "post.php" || path == "admin.php" || path == "admin-post.php" || path == "edit.php") &&
		actParam != "" && actParam != "edit" && actParam != "post" && actParam != "editpost" && actParam != "trash" && actParam != "untrash" && actParam != "delete"
	if path == "admin.php" || path == "admin-post.php" || isCustomAdminAction || r.URL.Query().Get("page") != "" {
		h.handlePluginPage(ctx, w, r, user, tok, siteName, path)
		return
	}

	// Gather live plugin admin notices (e.g., Hello Dolly lyric via SliceVM admin_notices + admin_head!)
	notices := ""
	if h.engine.Runtime != nil {
		if n, err := h.engine.Runtime.InvokeAdminNotices(ctx); err == nil {
			notices = n
		}
	}
	if msg := r.URL.Query().Get("msg"); msg != "" {
		notices += fmt.Sprintf(`<div class="notice notice-success"><p>%s</p></div>`, content.EscHTML(msg))
	}

	switch path {
	case "", "index.php":
		h.handleDashboard(ctx, w, r, user, tok, siteName, notices)
	case "edit.php":
		h.handleEditList(ctx, w, r, user, tok, siteName, notices)
	case "post-new.php", "post.php":
		h.handlePostEditor(ctx, w, r, user, tok, siteName, notices)
	case "edit-comments.php":
		h.handleComments(ctx, w, r, user, tok, siteName, notices)
	case "themes.php":
		h.handleThemes(ctx, w, r, user, tok, siteName, notices)
	case "plugins.php":
		h.handlePlugins(ctx, w, r, user, tok, siteName, notices)
	case "users.php":
		h.handleUsers(ctx, w, r, user, siteName, notices)
	case "options-general.php":
		h.handleSettings(ctx, w, r, user, tok, siteName, notices)
	default:
		h.handleDashboard(ctx, w, r, user, tok, siteName, notices)
	}
}

func (h *Handler) handleDashboard(ctx context.Context, w http.ResponseWriter, r *http.Request, user *auth.User, tok, siteName, notices string) {
	if r.Method == http.MethodPost {
		_ = r.ParseForm()
		if !h.verifyNonce(r.FormValue("_wpnonce"), "gopress_quick_draft", user, tok) {
			http.Error(w, "Invalid security nonce", http.StatusForbidden)
			return
		}
		title := content.SanitizeTextField(r.FormValue("post_title"))
		body := r.FormValue("content")
		if title != "" {
			_, _ = h.engine.Repo.InsertPost(ctx, query.Post{
				PostAuthor:  user.ID,
				PostTitle:   title,
				PostName:    content.SanitizeTitle(title),
				PostContent: body,
				PostStatus:  "draft",
				PostType:    "post",
			})
			http.Redirect(w, r, "/wp-admin/?msg=Draft+saved+to+database", http.StatusSeeOther)
			return
		}
	}

	postsQ, _ := h.engine.Repo.Execute(ctx, query.QueryArgs{PostType: []string{"post"}, PostStatus: []string{"publish", "draft"}, PostsPerPage: 100}, nil, false)
	pagesQ, _ := h.engine.Repo.Execute(ctx, query.QueryArgs{PostType: []string{"page"}, PostStatus: []string{"publish"}, PostsPerPage: 100}, nil, false)
	comments, _ := h.engine.Repo.GetComments(ctx, 0, false)
	themeSlug, _ := h.engine.ActiveTheme()
	nonce := h.makeNonce("gopress_quick_draft", user, tok)

	rtInfo := "Go Core Mode"
	if h.engine.Runtime != nil {
		st := h.engine.Runtime.Stats()
		rtInfo = fmt.Sprintf("%v (last isolate: %v &micro;s, fuel: %v)", st["runtime"], st["last_isolate_us"], st["last_fuel_used"])
	}

	body := fmt.Sprintf(`
<h1>Dashboard</h1>
<div class="postbox-grid">
  <div class="postbox">
    <div class="postbox-header">At a Glance</div>
    <div class="inside">
      <p><a href="/wp-admin/edit.php"><strong>%d Posts</strong></a> &nbsp;&middot;&nbsp;
         <a href="/wp-admin/edit.php?post_type=page"><strong>%d Pages</strong></a> &nbsp;&middot;&nbsp;
         <a href="/wp-admin/edit-comments.php"><strong>%d Comments</strong></a></p>
      <p>Theme: <strong>%s</strong></p>
      <p>Active Plugins: <strong>%d</strong> (%s)</p>
      <p>Shortcodes Registered: <code>%s</code></p>
      <p>REST Namespaces: <code>%s</code></p>
      <p>Sandbox Runtime: <span class="badge sandbox">%s</span></p>
    </div>
  </div>
  <div class="postbox">
    <div class="postbox-header">Quick Draft</div>
    <div class="inside">
      <form method="post" action="/wp-admin/">
        <input type="hidden" name="_wpnonce" value="%s" />
        <p><label>Title<br /><input type="text" name="post_title" placeholder="What's on your mind?" required /></label></p>
        <p><label>Content<br /><textarea name="content" style="min-height:90px" placeholder="Write a quick draft..."></textarea></label></p>
        <button type="submit" class="button-primary">Save Draft</button>
      </form>
    </div>
  </div>
</div>`,
		postsQ.FoundPosts, pagesQ.FoundPosts, len(comments),
		content.EscHTML(themeSlug),
		len(h.engine.ActivePlugins()), content.EscHTML(strings.Join(h.engine.ActivePlugins(), ", ")),
		content.EscHTML(strings.Join(h.engine.Shortcodes.Tags(), ", ")),
		content.EscHTML(strings.Join(h.engine.REST.Namespaces(), ", ")),
		rtInfo, nonce)

	writeAdminHTML(w, renderAdminShell(siteName, "Dashboard", "dashboard", user, notices, body))
}

func (h *Handler) handleEditList(ctx context.Context, w http.ResponseWriter, r *http.Request, user *auth.User, tok, siteName, notices string) {
	postType := r.URL.Query().Get("post_type")
	if postType != "page" {
		postType = "post"
	}

	// Handle Trash action via POST with CSRF nonce
	if r.Method == http.MethodPost {
		_ = r.ParseForm()
		if !h.verifyNonce(r.FormValue("_wpnonce"), "gopress_trash_post", user, tok) {
			http.Error(w, "Invalid security nonce", http.StatusForbidden)
			return
		}
		if id, err := strconv.ParseInt(r.FormValue("post_id"), 10, 64); err == nil && id > 0 {
			_, _ = h.engine.WPDB.Update(ctx, h.engine.WPDB.MustTable("posts"), map[string]any{"post_status": "trash"}, map[string]any{"ID": id})
			http.Redirect(w, r, "/wp-admin/edit.php?post_type="+postType+"&msg=Moved+to+Trash", http.StatusSeeOther)
			return
		}
	}

	q, _ := h.engine.Repo.Execute(ctx, query.QueryArgs{
		PostType:     []string{postType},
		PostStatus:   []string{"publish", "draft", "pending", "private"},
		PostsPerPage: 50,
	}, nil, false)

	navID := "posts"
	heading := "Posts"
	if postType == "page" {
		navID = "pages"
		heading = "Pages"
	}

	trashNonce := h.makeNonce("gopress_trash_post", user, tok)
	var rows strings.Builder
	for _, p := range q.Posts {
		viewURL := "/" + p.PostName + "/"
		if p.PostType == "post" && len(p.PostDate) >= 7 {
			viewURL = fmt.Sprintf("/%s/%s/%s/", p.PostDate[0:4], p.PostDate[5:7], p.PostName)
		}
		fmt.Fprintf(&rows, `<tr>
  <td>
    <strong><a href="/wp-admin/post.php?post=%d&action=edit">%s</a></strong>
    <div class="row-actions">
      <a href="/wp-admin/post.php?post=%d&action=edit">Edit</a> |
      <a href="%s" target="_blank">View</a> |
      <form method="post" action="/wp-admin/edit.php?post_type=%s" style="display:inline">
        <input type="hidden" name="_wpnonce" value="%s" />
        <input type="hidden" name="post_id" value="%d" />
        <button type="submit" class="button-link-delete">Trash</button>
      </form>
    </div>
  </td>
  <td><span class="badge">%s</span></td>
  <td><code>%s</code></td>
  <td>%s</td>
</tr>`,
			p.ID, content.EscHTML(p.PostTitle), p.ID, content.EscURL(viewURL), postType, trashNonce, p.ID,
			content.EscHTML(p.PostStatus), content.EscHTML(p.PostName), content.EscHTML(p.PostDate))
	}

	body := fmt.Sprintf(`
<h1>%s</h1>
<a href="/wp-admin/post-new.php?post_type=%s" class="page-title-action">Add New</a>
<table class="wp-list-table">
  <thead><tr><th>Title</th><th>Status</th><th>Slug</th><th>Date</th></tr></thead>
  <tbody>%s</tbody>
</table>`, heading, postType, rows.String())

	writeAdminHTML(w, renderAdminShell(siteName, heading, navID, user, notices, body))
}

func (h *Handler) handlePostEditor(ctx context.Context, w http.ResponseWriter, r *http.Request, user *auth.User, tok, siteName, notices string) {
	postType := r.URL.Query().Get("post_type")
	if postType == "" {
		postType = "post"
	}
	postID, _ := strconv.ParseInt(r.URL.Query().Get("post"), 10, 64)

	if r.Method == http.MethodPost {
		_ = r.ParseForm()
		if !h.verifyNonce(r.FormValue("_wpnonce"), "gopress_save_post", user, tok) {
			http.Error(w, "Invalid security nonce", http.StatusForbidden)
			return
		}
		postID, _ = strconv.ParseInt(r.FormValue("post_id"), 10, 64)
		postType = r.FormValue("post_type")
		if postType != "page" {
			postType = "post"
		}
		title := content.SanitizeTextField(r.FormValue("post_title"))
		slug := content.SanitizeTitle(r.FormValue("post_name"))
		if slug == "" {
			slug = content.SanitizeTitle(title)
		}
		status := r.FormValue("post_status")
		if status != "publish" && status != "draft" && status != "private" {
			status = "publish"
		}
		bodyContent := r.FormValue("post_content")

		if postID > 0 {
			_, _ = h.engine.WPDB.Update(ctx, h.engine.WPDB.MustTable("posts"), map[string]any{
				"post_title":    title,
				"post_name":     slug,
				"post_content":  bodyContent,
				"post_status":   status,
				"post_modified": time.Now().UTC().Format("2006-01-02 15:04:05"),
			}, map[string]any{"ID": postID})
		} else {
			var err error
			postID, err = h.engine.Repo.InsertPost(ctx, query.Post{
				PostAuthor:  user.ID,
				PostTitle:   title,
				PostName:    slug,
				PostContent: bodyContent,
				PostStatus:  status,
				PostType:    postType,
			})
			if err != nil {
				http.Error(w, "Save failed: "+err.Error(), http.StatusInternalServerError)
				return
			}
		}

		// Save optional ACF / custom fields meta if submitted
		if sub := r.FormValue("acf_article_subtitle"); sub != "" || r.Form.Has("acf_article_subtitle") {
			_ = h.engine.Repo.UpdatePostMeta(ctx, postID, "article_subtitle", sub)
		}
		if mins := r.FormValue("acf_reading_minutes"); mins != "" || r.Form.Has("acf_reading_minutes") {
			_ = h.engine.Repo.UpdatePostMeta(ctx, postID, "reading_minutes", mins)
		}

		http.Redirect(w, r, fmt.Sprintf("/wp-admin/post.php?post=%d&action=edit&msg=Saved+successfully", postID), http.StatusSeeOther)
		return
	}

	var cur query.Post
	cur.PostType = postType
	cur.PostStatus = "publish"
	var acfSub, acfMin string
	heading := "Add New " + strings.ToUpper(postType[:1]) + postType[1:]
	if postID > 0 {
		if loaded, err := h.engine.Repo.GetPost(ctx, postID); err == nil && loaded != nil {
			cur = *loaded
			heading = "Edit " + strings.ToUpper(cur.PostType[:1]) + cur.PostType[1:]
			if v, _ := h.engine.Repo.GetPostMeta(ctx, postID, "article_subtitle", true); v != nil {
				acfSub = fmt.Sprint(v)
			}
			if v, _ := h.engine.Repo.GetPostMeta(ctx, postID, "reading_minutes", true); v != nil {
				acfMin = fmt.Sprint(v)
			}
		}
	}

	navID := "posts"
	if cur.PostType == "page" {
		navID = "pages"
	}
	nonce := h.makeNonce("gopress_save_post", user, tok)

	selPub, selDraft := "", ""
	if cur.PostStatus == "draft" {
		selDraft = "selected"
	} else {
		selPub = "selected"
	}

	body := fmt.Sprintf(`
<h1>%s</h1>
<form method="post" action="/wp-admin/post.php">
  <input type="hidden" name="_wpnonce" value="%s" />
  <input type="hidden" name="post_id" value="%d" />
  <input type="hidden" name="post_type" value="%s" />
  <table class="form-table">
    <tr><th>Title</th><td><input type="text" name="post_title" value="%s" required /></td></tr>
    <tr><th>Slug</th><td><input type="text" name="post_name" value="%s" placeholder="auto-generated-from-title" /></td></tr>
    <tr><th>Status</th><td><select name="post_status"><option value="publish" %s>Published</option><option value="draft" %s>Draft</option></select></td></tr>
    <tr><th>Content (HTML / Blocks / Shortcodes)</th><td><textarea name="post_content">%s</textarea></td></tr>
    <tr><th>ACF: Subtitle</th><td><input type="text" name="acf_article_subtitle" value="%s" /></td></tr>
    <tr><th>ACF: Reading Minutes</th><td><input type="text" name="acf_reading_minutes" value="%s" /></td></tr>
  </table>
  <p><button type="submit" class="button-primary">Save Changes</button> <a class="button" href="/wp-admin/edit.php?post_type=%s">Back to List</a></p>
</form>`,
		content.EscHTML(heading), nonce, cur.ID, content.EscAttr(cur.PostType),
		content.EscAttr(cur.PostTitle), content.EscAttr(cur.PostName), selPub, selDraft,
		content.EscHTML(cur.PostContent), content.EscAttr(acfSub), content.EscAttr(acfMin),
		content.EscAttr(cur.PostType))

	writeAdminHTML(w, renderAdminShell(siteName, heading, navID, user, notices, body))
}

func (h *Handler) handleComments(ctx context.Context, w http.ResponseWriter, r *http.Request, user *auth.User, tok, siteName, notices string) {
	if r.Method == http.MethodPost {
		_ = r.ParseForm()
		if !h.verifyNonce(r.FormValue("_wpnonce"), "gopress_comment_mod", user, tok) {
			http.Error(w, "Invalid security nonce", http.StatusForbidden)
			return
		}
		cid, _ := strconv.ParseInt(r.FormValue("comment_id"), 10, 64)
		act := r.FormValue("mod_action")
		if cid > 0 {
			tbl := h.engine.WPDB.MustTable("comments")
			switch act {
			case "approve":
				_, _ = h.engine.WPDB.Update(ctx, tbl, map[string]any{"comment_approved": "1"}, map[string]any{"comment_ID": cid})
			case "spam":
				_, _ = h.engine.WPDB.Update(ctx, tbl, map[string]any{"comment_approved": "spam"}, map[string]any{"comment_ID": cid})
			case "delete":
				_, _ = h.engine.WPDB.Delete(ctx, tbl, map[string]any{"comment_ID": cid})
			}
			http.Redirect(w, r, "/wp-admin/edit-comments.php?msg=Comment+updated", http.StatusSeeOther)
			return
		}
	}

	comments, _ := h.engine.Repo.GetComments(ctx, 0, false)
	nonce := h.makeNonce("gopress_comment_mod", user, tok)
	var rows strings.Builder
	for _, c := range comments {
		fmt.Fprintf(&rows, `<tr>
  <td><strong>%s</strong><br/><small>%s</small></td>
  <td>%s
    <div class="row-actions">
      <form method="post" action="/wp-admin/edit-comments.php" style="display:inline">
        <input type="hidden" name="_wpnonce" value="%s" />
        <input type="hidden" name="comment_id" value="%d" />
        <button class="button" name="mod_action" value="approve">Approve</button>
        <button class="button" name="mod_action" value="spam">Spam</button>
        <button class="button-link-delete" name="mod_action" value="delete">Delete</button>
      </form>
    </div>
  </td>
  <td><span class="badge">%s</span></td>
  <td>%s</td>
</tr>`,
			content.EscHTML(c.CommentAuthor), content.EscHTML(c.CommentAuthorEmail),
			content.EscHTML(c.CommentContent), nonce, c.CommentID,
			content.EscHTML(c.CommentApproved), content.EscHTML(c.CommentDate))
	}

	body := fmt.Sprintf(`<h1>Comments</h1><table class="wp-list-table"><thead><tr><th>Author</th><th>Comment</th><th>Status</th><th>Date</th></tr></thead><tbody>%s</tbody></table>`, rows.String())
	writeAdminHTML(w, renderAdminShell(siteName, "Comments", "comments", user, notices, body))
}

func (h *Handler) handleThemes(ctx context.Context, w http.ResponseWriter, r *http.Request, user *auth.User, tok, siteName, notices string) {
	if r.Method == http.MethodPost {
		_ = r.ParseForm()
		if !h.verifyNonce(r.FormValue("_wpnonce"), "gopress_switch_theme", user, tok) {
			http.Error(w, "Invalid security nonce", http.StatusForbidden)
			return
		}
		slug := content.SanitizeTitle(r.FormValue("stylesheet"))
		parent := content.SanitizeTitle(r.FormValue("template"))
		if parent == "" {
			parent = slug
		}
		if slug != "" {
			_ = h.engine.Options.Update(ctx, "stylesheet", slug)
			_ = h.engine.Options.Update(ctx, "template", parent)
			h.engine.ReloadSiteState(ctx)
			http.Redirect(w, r, "/wp-admin/themes.php?msg=Theme+activated", http.StatusSeeOther)
			return
		}
	}

	activeSlug, _ := h.engine.ActiveTheme()
	nonce := h.makeNonce("gopress_switch_theme", user, tok)

	discovered := discoverThemes(h.engine.Cfg.ContentDir)
	var cards strings.Builder
	for _, th := range discovered {
		isAct := th.Slug == activeSlug
		cls := "theme-card"
		btn := fmt.Sprintf(`<form method="post" action="/wp-admin/themes.php"><input type="hidden" name="_wpnonce" value="%s"/><input type="hidden" name="stylesheet" value="%s"/><input type="hidden" name="template" value="%s"/><button class="button-primary">Activate</button></form>`,
			nonce, content.EscAttr(th.Slug), content.EscAttr(th.Parent))
		if isAct {
			cls += " active"
			btn = `<span class="badge active">Active</span>`
		}
		fmt.Fprintf(&cards, `<div class="%s"><div class="theme-preview">%s</div><div class="theme-footer"><div><strong>%s</strong><br/><small>%s</small></div>%s</div></div>`,
			cls, content.EscHTML(th.Name), content.EscHTML(th.Name), content.EscHTML(th.Slug), btn)
	}

	body := fmt.Sprintf(`<h1>Themes</h1><div class="themes-grid">%s</div>`, cards.String())
	writeAdminHTML(w, renderAdminShell(siteName, "Themes", "themes", user, notices, body))
}

func (h *Handler) handlePlugins(ctx context.Context, w http.ResponseWriter, r *http.Request, user *auth.User, tok, siteName, notices string) {
	if r.Method == http.MethodPost {
		_ = r.ParseForm()
		if !h.verifyNonce(r.FormValue("_wpnonce"), "gopress_toggle_plugin", user, tok) {
			http.Error(w, "Invalid security nonce", http.StatusForbidden)
			return
		}
		plugFile := r.FormValue("plugin_file")
		action := r.FormValue("plugin_action")
		cur := h.engine.ActivePlugins()
		var next []string
		found := false
		for _, p := range cur {
			if p == plugFile {
				found = true
				if action == "deactivate" {
					continue
				}
			}
			next = append(next, p)
		}
		if action == "activate" && !found && plugFile != "" {
			next = append(next, plugFile)
		}
		sort.Strings(next)
		_ = h.engine.Options.Update(ctx, "active_plugins", next)
		h.engine.ReloadSiteState(ctx)
		if plugFile != "" {
			h.engine.FirePluginActivationHook(ctx, plugFile, action == "activate")
		}
		http.Redirect(w, r, "/wp-admin/plugins.php?msg=Plugin+status+updated", http.StatusSeeOther)
		return
	}

	activeMap := map[string]bool{}
	for _, p := range h.engine.ActivePlugins() {
		activeMap[p] = true
	}
	known := []struct{ File, Name, Desc string }{
		{"hello.php", "Hello Dolly", "Bundled WordPress plugin displaying lyrics in /wp-admin/ via admin_notices & admin_head."},
		{"akismet/akismet.php", "Akismet Anti-Spam", "Bundled anti-spam plugin with /wp-json/akismet/v1/ REST routes and comment hooks."},
		{"contact-form-7/wp-contact-form-7.php", "Contact Form 7", "Challenging plugin: CPTs, [contact-form-7] shortcode, /wp-json/contact-form-7/v1/ REST API, wp_mail."},
		{"advanced-custom-fields/acf.php", "Advanced Custom Fields (ACF Free)", "Challenging plugin: custom field groups, [acf] shortcode, get_field() template API, serialized postmeta."},
	}
	nonce := h.makeNonce("gopress_toggle_plugin", user, tok)
	var rows strings.Builder
	for _, p := range known {
		isAct := activeMap[p.File]
		trCls := ""
		actLabel := "Activate"
		actVal := "activate"
		badge := `<span class="badge">Inactive</span>`
		if isAct {
			trCls = ` class="active-plugin"`
			actLabel = "Deactivate"
			actVal = "deactivate"
			badge = `<span class="badge active">Active</span> <span class="badge sandbox">SliceVM .cas</span>`
		}
		fmt.Fprintf(&rows, `<tr%s>
  <td><strong>%s</strong><br/><code>%s</code>
    <div class="row-actions">
      <form method="post" action="/wp-admin/plugins.php" style="display:inline">
        <input type="hidden" name="_wpnonce" value="%s" />
        <input type="hidden" name="plugin_file" value="%s" />
        <input type="hidden" name="plugin_action" value="%s" />
        <button type="submit" class="button">%s</button>
      </form>
    </div>
  </td>
  <td>%s</td>
  <td>%s</td>
</tr>`, trCls, content.EscHTML(p.Name), content.EscHTML(p.File), nonce, content.EscAttr(p.File), actVal, actLabel, badge, content.EscHTML(p.Desc))
	}

	body := fmt.Sprintf(`<h1>Plugins</h1><table class="wp-list-table"><thead><tr><th>Plugin</th><th>Status</th><th>Description</th></tr></thead><tbody>%s</tbody></table>`, rows.String())
	writeAdminHTML(w, renderAdminShell(siteName, "Plugins", "plugins", user, notices, body))
}

func (h *Handler) handleUsers(ctx context.Context, w http.ResponseWriter, _ *http.Request, user *auth.User, siteName, notices string) {
	rowsData, _ := h.engine.WPDB.GetResults(ctx, "SELECT ID, user_login, display_name, user_email FROM `"+h.engine.WPDB.MustTable("users")+"` ORDER BY ID ASC")
	var rows strings.Builder
	for _, r := range rowsData {
		fmt.Fprintf(&rows, `<tr><td>%v</td><td><strong>%s</strong></td><td>%s</td><td>%s</td></tr>`,
			r["ID"], content.EscHTML(fmt.Sprint(r["user_login"])),
			content.EscHTML(fmt.Sprint(r["display_name"])), content.EscHTML(fmt.Sprint(r["user_email"])))
	}
	body := fmt.Sprintf(`<h1>Users</h1><table class="wp-list-table"><thead><tr><th>ID</th><th>Username</th><th>Display Name</th><th>Email</th></tr></thead><tbody>%s</tbody></table>`, rows.String())
	writeAdminHTML(w, renderAdminShell(siteName, "Users", "users", user, notices, body))
}

func (h *Handler) handleSettings(ctx context.Context, w http.ResponseWriter, r *http.Request, user *auth.User, tok, siteName, notices string) {
	if r.Method == http.MethodPost {
		_ = r.ParseForm()
		if !h.verifyNonce(r.FormValue("_wpnonce"), "gopress_general_settings", user, tok) {
			http.Error(w, "Invalid security nonce", http.StatusForbidden)
			return
		}
		_ = h.engine.Options.Update(ctx, "blogname", content.SanitizeTextField(r.FormValue("blogname")))
		_ = h.engine.Options.Update(ctx, "blogdescription", content.SanitizeTextField(r.FormValue("blogdescription")))
		http.Redirect(w, r, "/wp-admin/options-general.php?msg=Settings+saved", http.StatusSeeOther)
		return
	}

	nonce := h.makeNonce("gopress_general_settings", user, tok)
	blogDesc := h.engine.Options.GetString(ctx, "blogdescription", "")
	permalink := h.engine.Options.GetString(ctx, "permalink_structure", "/%year%/%monthnum%/%postname%/")

	body := fmt.Sprintf(`
<h1>General Settings</h1>
<form method="post" action="/wp-admin/options-general.php">
  <input type="hidden" name="_wpnonce" value="%s" />
  <table class="form-table">
    <tr><th>Site Title</th><td><input type="text" name="blogname" value="%s" /></td></tr>
    <tr><th>Tagline</th><td><input type="text" name="blogdescription" value="%s" /></td></tr>
    <tr><th>Permalink Structure</th><td><input type="text" value="%s" disabled /></td></tr>
  </table>
  <p><button type="submit" class="button-primary">Save Changes</button></p>
</form>`, nonce, content.EscAttr(siteName), content.EscAttr(blogDesc), content.EscAttr(permalink))

	writeAdminHTML(w, renderAdminShell(siteName, "General Settings", "settings", user, notices, body))
}

func preserveEmbeddedQuery(target string, embedded bool, theme string) string {
	if !embedded || target == "" {
		return target
	}
	u, err := url.Parse(target)
	if err != nil {
		return target
	}
	if u.Host != "" && !strings.HasPrefix(u.Path, "/wp-admin/") {
		return target
	}
	if !strings.HasPrefix(u.Path, "/wp-admin/") {
		return target
	}
	q := u.Query()
	if q.Get("embedded") == "" {
		q.Set("embedded", "1")
	}
	if theme != "" && q.Get("theme") == "" {
		q.Set("theme", theme)
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func (h *Handler) handlePluginPage(ctx context.Context, w http.ResponseWriter, r *http.Request, user *auth.User, _ string, siteName, pagenow string) {
	slug := r.URL.Query().Get("page")
	if slug == "" {
		if act := strings.TrimSpace(r.URL.Query().Get("action")); act != "" {
			slug = "admin_action:" + act
		}
	}
	embedded := r.URL.Query().Get("embedded") == "1"
	themeParam := r.URL.Query().Get("theme")
	darkMode := themeParam == "dark"
	if pagenow == "" {
		pagenow = "admin.php"
	}

	getParams := make(map[string]string, len(r.URL.Query()))
	for k, vals := range r.URL.Query() {
		if len(vals) > 0 {
			getParams[k] = vals[0]
		}
	}
	postParams := make(map[string]string)
	var rawBody string
	if r.Method == http.MethodPost || r.Method == http.MethodPut || r.Method == http.MethodPatch {
		ct := strings.ToLower(r.Header.Get("Content-Type"))
		if strings.HasPrefix(ct, "multipart/form-data") {
			_ = r.ParseMultipartForm(16 << 20)
			for k, vals := range r.PostForm {
				if len(vals) > 0 {
					postParams[k] = vals[0]
				}
			}
		} else if strings.HasPrefix(ct, "application/x-www-form-urlencoded") || ct == "" {
			_ = r.ParseForm()
			for k, vals := range r.PostForm {
				if len(vals) > 0 {
					postParams[k] = vals[0]
				}
			}
		} else if r.Body != nil {
			b, _ := io.ReadAll(io.LimitReader(r.Body, 4<<20))
			rawBody = string(b)
		}
	}
	cookies := make(map[string]string)
	for _, c := range r.Cookies() {
		cookies[c.Name] = c.Value
	}
	headers := make(map[string]string, len(r.Header))
	for k, vals := range r.Header {
		if len(vals) > 0 {
			headers[strings.ToLower(k)] = vals[0]
		}
	}
	if headers["host"] == "" {
		headers["host"] = r.Host
	}

	var res *lifecycle.AdminPageResult
	var renderErr error
	if h.engine.Runtime != nil && slug != "" {
		if adminRT, ok := h.engine.Runtime.(lifecycle.AdminRuntimeBridge); ok {
			res, renderErr = adminRT.RenderAdminPage(ctx, lifecycle.AdminPageRequest{
				PageSlug:   slug,
				PageNow:    pagenow,
				Method:     r.Method,
				URL:        r.URL.RequestURI(),
				User:       user,
				GetParams:  getParams,
				PostParams: postParams,
				Cookies:    cookies,
				Headers:    headers,
				RawBody:    rawBody,
			})
		} else {
			rendered, err := h.engine.Runtime.InvokeAdminPage(ctx, slug)
			renderErr = err
			if rendered != "" {
				res = &lifecycle.AdminPageResult{Found: true, Title: slug, HTML: rendered}
			}
		}
	}

	if renderErr != nil {
		w.WriteHeader(http.StatusInternalServerError)
		errHTML := fmt.Sprintf(`<div class="wrap"><h1>Plugin Admin Error</h1><div class="notice notice-error"><p>%s</p></div></div>`, content.EscHTML(renderErr.Error()))
		if embedded {
			restNonce := h.engine.Auth.CreateNonce("wp_rest", user.ID, "", time.Now())
			writeAdminHTML(w, renderEmbeddedPluginScreen(siteName, slug, restNonce, "", errHTML, nil, darkMode))
		} else {
			writeAdminHTML(w, renderAdminShell(siteName, slug, "plugins", user, "", errHTML))
		}
		return
	}

	// Enforce plugin-declared capability (defaults to manage_options)
	capNeeded := "manage_options"
	if res != nil && res.Capability != "" {
		capNeeded = res.Capability
	}
	if !user.Can(capNeeded) && !user.Can("manage_options") {
		http.Error(w, "Sorry, you are not allowed to access this page.", http.StatusForbidden)
		return
	}

	// Apply sandbox response headers & Set-Cookie headers
	if res != nil {
		if res.MemoStatus != "" {
			w.Header().Set("X-GoPress-Memo", res.MemoStatus)
		}
		for k, v := range res.Headers {
			if k != "" && !strings.EqualFold(k, "Content-Type") {
				w.Header().Set(k, v)
			}
		}
		for _, hdr := range res.ResponseHeaders {
			if strings.EqualFold(hdr.Name, "Set-Cookie") {
				w.Header().Add("Set-Cookie", hdr.Value)
			} else if hdr.Name != "" && !strings.EqualFold(hdr.Name, "Content-Type") {
				w.Header().Set(hdr.Name, hdr.Value)
			}
		}
		// Handle plugin redirects (e.g. after POST form save, or legacy slug -> CPT redirect like coupons-moved -> edit.php?post_type=shop_coupon)
		if res.Redirect != nil && res.Redirect.Location != "" {
			h.engine.PurgePageCache()
			if embedded && isNonPluginAdminURL(res.Redirect.Location) {
				renderEmbeddedNavigateBridge(w, res.Redirect.Location)
				return
			}
			status := res.Redirect.Status
			if status < 300 || status >= 400 {
				status = http.StatusFound
			}
			loc := preserveEmbeddedQuery(res.Redirect.Location, embedded, themeParam)
			http.Redirect(w, r, loc, status)
			return
		}
	}

	notices := ""
	if r.URL.Query().Get("settings-updated") == "true" {
		notices += `<div class="notice notice-success is-dismissible"><p><strong>Settings saved.</strong></p></div>`
	}
	if msg := r.URL.Query().Get("msg"); msg != "" {
		notices += fmt.Sprintf(`<div class="notice notice-success"><p>%s</p></div>`, content.EscHTML(msg))
	}

	title := slug
	body := fmt.Sprintf(`<div class="wrap"><h1>%s</h1><div class="notice notice-info"><p>Plugin screen <code>%s</code> was not found or returned empty output.</p></div></div>`, content.EscHTML(slug), content.EscHTML(slug))
	if res != nil && (res.Found || strings.TrimSpace(res.HTML) != "") {
		if res.Title != "" {
			title = res.Title
		}
		if res.NoticesHTML != "" {
			notices += res.NoticesHTML
		}
		body = res.HTML
		if strings.TrimSpace(body) == "" {
			body = fmt.Sprintf(`<div class="wrap"><h1>%s</h1><p>This plugin admin page registered no visible HTML output.</p></div>`, content.EscHTML(title))
		}
	}

	if res != nil && res.StatusCode >= 400 {
		w.WriteHeader(res.StatusCode)
	}
	// Full standalone HTML documents emitted by custom admin_action_{$action} handlers (e.g. Elementor
	// visual builder at /wp-admin/post.php?post=ID&action=elementor) render directly without double-wrapping.
	trimmedBody := strings.TrimSpace(body)
	if strings.HasPrefix(slug, "admin_action:") &&
		(strings.HasPrefix(strings.ToLower(trimmedBody), "<!doctype") || strings.HasPrefix(strings.ToLower(trimmedBody), "<html")) {
		outHTML := security.RedactSecrets(body, h.engine.Cfg.SecretList())
		writeAdminHTML(w, outHTML)
		return
	}
	restNonce := h.engine.Auth.CreateNonce("wp_rest", user.ID, "", time.Now())
	if embedded {
		outHTML := security.RedactSecrets(renderEmbeddedPluginScreen(siteName, title, restNonce, notices, body, res, darkMode), h.engine.Cfg.SecretList())
		writeAdminHTML(w, outHTML)
		return
	}
	headAssets, emittedScripts := renderPluginAssetsHeadTracked(res, restNonce)
	fullBody := headAssets + body + renderPluginAssetsFooter(res, emittedScripts)
	outHTML := security.RedactSecrets(renderAdminShell(siteName, title, "plugins", user, notices, fullBody), h.engine.Cfg.SecretList())
	writeAdminHTML(w, outHTML)
}

// handleOptionsPost implements WordPress's /wp-admin/options.php Settings API POST handler.
// Enforces manage_options capability, CSRF nonce ({option_page}-options), and strict per-group option allowlisting.
func (h *Handler) handleOptionsPost(ctx context.Context, w http.ResponseWriter, r *http.Request, user *auth.User, tok string) {
	if !user.Can("manage_options") {
		http.Error(w, "Sorry, you are not allowed to manage options for this site.", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost {
		http.Redirect(w, r, "/wp-admin/options-general.php", http.StatusSeeOther)
		return
	}
	_ = r.ParseForm()
	optionPage := strings.TrimSpace(r.FormValue("option_page"))
	if optionPage == "" {
		http.Error(w, "Missing option_page parameter", http.StatusBadRequest)
		return
	}
	nonce := r.FormValue("_wpnonce")
	nonceAction := optionPage + "-options"
	nonceOK := h.verifyNonce(nonce, nonceAction, user, tok) ||
		h.engine.Auth.VerifyNonce(nonce, nonceAction, user.ID, "", time.Now()) > 0
	if !nonceOK {
		http.Error(w, "The link you followed has expired.", http.StatusForbidden)
		return
	}

	allowed := h.engine.AllowedOptionsForGroup(optionPage)
	if len(allowed) == 0 {
		http.Error(w, fmt.Sprintf("Error: Options page %s not found in the allowed options list.", optionPage), http.StatusForbidden)
		return
	}
	for _, optName := range allowed {
		if _, present := r.PostForm[optName]; !present {
			continue
		}
		var val any = strings.TrimSpace(r.PostForm.Get(optName))
		if h.engine.BaseHooks != nil {
			if filtered, err := h.engine.BaseHooks.ApplyFilters(ctx, "sanitize_option_"+optName, val, optName, val); err == nil {
				val = filtered
			}
		}
		_ = h.engine.Options.Update(ctx, optName, val)
	}
	h.engine.PurgePageCache()

	ref := strings.TrimSpace(r.FormValue("_wp_http_referer"))
	if !strings.HasPrefix(ref, "/") || strings.HasPrefix(ref, "//") {
		ref = "/wp-admin/options-general.php"
	}
	fromEmbedded := strings.Contains(ref, "embedded=1") || strings.Contains(r.Referer(), "embedded=1") || r.URL.Query().Get("embedded") == "1"
	ref = preserveEmbeddedQuery(ref, fromEmbedded, r.URL.Query().Get("theme"))
	sep := "?"
	if strings.Contains(ref, "?") {
		sep = "&"
	}
	http.Redirect(w, r, ref+sep+"settings-updated=true", http.StatusSeeOther)
}

type themeInfo struct {
	Slug   string
	Name   string
	Parent string
}

func discoverThemes(contentDir string) []themeInfo {
	dirs := []string{
		"themes",
		filepath.Join(contentDir, "themes"),
		filepath.Join(contentDir, "wordpress", "wp-content", "themes"),
	}
	seen := map[string]bool{}
	var out []themeInfo
	for _, root := range dirs {
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, ent := range entries {
			if !ent.IsDir() || seen[ent.Name()] {
				continue
			}
			cssPath := filepath.Join(root, ent.Name(), "style.css")
			raw, err := os.ReadFile(cssPath)
			if err != nil {
				continue
			}
			seen[ent.Name()] = true
			name := ent.Name()
			parent := ent.Name()
			for _, line := range strings.Split(string(raw[:min(len(raw), 1024)]), "\n") {
				l := strings.TrimSpace(line)
				if strings.HasPrefix(l, "Theme Name:") {
					name = strings.TrimSpace(strings.TrimPrefix(l, "Theme Name:"))
				} else if strings.HasPrefix(l, "Template:") {
					parent = strings.TrimSpace(strings.TrimPrefix(l, "Template:"))
				}
			}
			out = append(out, themeInfo{Slug: ent.Name(), Name: name, Parent: parent})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Slug < out[j].Slug })
	return out
}

func writeAdminHTML(w http.ResponseWriter, html string) {
	w.Header().Set("Content-Type", "text/html; charset=UTF-8")
	_, _ = w.Write([]byte(html))
}
