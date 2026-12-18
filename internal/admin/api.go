package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gopress/gopress/internal/auth"
	"github.com/gopress/gopress/internal/content"
	"github.com/gopress/gopress/internal/lifecycle"
	"github.com/gopress/gopress/internal/media"
	"github.com/gopress/gopress/internal/query"
	"github.com/gopress/gopress/internal/rest"
	"github.com/gopress/gopress/internal/version"
)

// API registers authenticated, CSRF-protected /wp-json/gopress/v1/* Admin REST endpoints
// powering the modern Slack+Asana+2026 WordPress Admin SPA and AI Agent.
type API struct {
	engine   *lifecycle.Engine
	mediaSvc *media.Service
}

// NewAPI constructs an Admin REST API controller.
func NewAPI(eng *lifecycle.Engine, mediaSvc *media.Service) *API {
	return &API{engine: eng, mediaSvc: mediaSvc}
}

// RegisterREST mounts all /wp-json/gopress/v1/* endpoints on the WordPress REST server.
func (a *API) RegisterREST(srv *rest.Server) {
	_ = srv.RegisterRoute("gopress/v1", "/bootstrap", []string{"GET"}, a.requireAuth("read", a.handleBootstrap))
	_ = srv.RegisterRoute("gopress/v1", "/version", []string{"GET"}, a.requireAuth("read", a.handleVersion))
	_ = srv.RegisterRoute("gopress/v1", "/posts", []string{"GET"}, a.requireAuth("edit_posts", a.handleListPosts))
	_ = srv.RegisterRoute("gopress/v1", "/posts", []string{"POST"}, a.requireWrite("edit_posts", a.handleCreatePost))
	_ = srv.RegisterRoute("gopress/v1", `/posts/(?P<id>\d+)`, []string{"GET"}, a.requireAuth("edit_posts", a.handleGetPost))
	_ = srv.RegisterRoute("gopress/v1", `/posts/(?P<id>\d+)`, []string{"PUT", "POST"}, a.requireWrite("edit_posts", a.handleUpdatePost))
	_ = srv.RegisterRoute("gopress/v1", `/posts/(?P<id>\d+)`, []string{"DELETE"}, a.requireWrite("edit_posts", a.handleTrashPost))
	_ = srv.RegisterRoute("gopress/v1", `/posts/(?P<id>\d+)/revisions`, []string{"GET"}, a.requireAuth("edit_posts", a.handlePostRevisions))
	_ = srv.RegisterRoute("gopress/v1", "/comments", []string{"GET"}, a.requireAuth("moderate_comments", a.handleListComments))
	_ = srv.RegisterRoute("gopress/v1", `/comments/(?P<id>\d+)/status`, []string{"POST"}, a.requireWrite("moderate_comments", a.handleModerateComment))
	_ = srv.RegisterRoute("gopress/v1", "/media", []string{"GET"}, a.requireAuth("upload_files", a.handleListMedia))
	_ = srv.RegisterRoute("gopress/v1", "/themes", []string{"GET"}, a.requireAuth("switch_themes", a.handleListThemes))
	_ = srv.RegisterRoute("gopress/v1", "/themes/activate", []string{"POST"}, a.requireWrite("switch_themes", a.handleActivateTheme))
	_ = srv.RegisterRoute("gopress/v1", "/plugins", []string{"GET"}, a.requireAuth("activate_plugins", a.handleListPlugins))
	_ = srv.RegisterRoute("gopress/v1", "/plugins/toggle", []string{"POST"}, a.requireWrite("activate_plugins", a.handleTogglePlugin))
	_ = srv.RegisterRoute("gopress/v1", "/users", []string{"GET"}, a.requireAuth("list_users", a.handleListUsers))
	_ = srv.RegisterRoute("gopress/v1", "/settings", []string{"GET"}, a.requireAuth("manage_options", a.handleGetSettings))
	_ = srv.RegisterRoute("gopress/v1", "/settings", []string{"POST", "PUT"}, a.requireWrite("manage_options", a.handleSaveSettings))
	_ = srv.RegisterRoute("gopress/v1", "/plugin-menus", []string{"GET"}, a.requireAuth("read", a.handlePluginMenus))
	_ = srv.RegisterRoute("gopress/v1", "/plugin-screen", []string{"GET"}, a.requireAuth("manage_options", a.handlePluginScreen))
	_ = srv.RegisterRoute("gopress/v1", "/traces", []string{"GET"}, a.requireAuth("manage_options", a.handleTraces))
	_ = srv.RegisterRoute("gopress/v1", "/transpiler-report", []string{"GET"}, a.requireAuth("manage_options", a.handleTranspilerReport))
	_ = srv.RegisterRoute("gopress/v1", "/cache/purge", []string{"POST"}, a.requireWrite("manage_options", a.handlePurgeCache))
	a.registerFSERoutes(srv)
}

// ServeMediaUpload handles multipart/form-data file uploads at POST /wp-json/gopress/v1/media/upload.
func (a *API) ServeMediaUpload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}
	user := a.authUserFromHTTP(r)
	if user == nil || !user.Can("upload_files") {
		http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
		return
	}
	nonce := r.Header.Get("X-WP-Nonce")
	if a.engine.Auth.VerifyNonce(nonce, "wp_rest", user.ID, "", time.Now()) == 0 {
		http.Error(w, `{"error":"invalid CSRF nonce"}`, http.StatusForbidden)
		return
	}
	if err := r.ParseMultipartForm(media.MaxUploadBytes); err != nil {
		http.Error(w, fmt.Sprintf(`{"error":%q}`, err.Error()), http.StatusBadRequest)
		return
	}
	file, hdr, err := r.FormFile("file")
	if err != nil {
		http.Error(w, `{"error":"missing file field"}`, http.StatusBadRequest)
		return
	}
	defer file.Close()
	item, err := a.mediaSvc.HandleUpload(r.Context(), user.ID, hdr.Filename, file)
	if err != nil {
		http.Error(w, fmt.Sprintf(`{"error":%q}`, err.Error()), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(item)
}

func (a *API) authUserFromHTTP(r *http.Request) *auth.User {
	u, _ := authenticateCookie(a.engine, r)
	return u
}

func (a *API) requireAuth(cap string, fn rest.HandlerFunc) rest.HandlerFunc {
	return func(ctx context.Context, req *rest.Request) (*rest.Response, error) {
		if req.User == nil {
			return &rest.Response{Status: 401, Data: map[string]any{"code": "rest_not_logged_in", "message": "Authentication required."}}, nil
		}
		if cap != "" && cap != "read" && !req.User.Can(cap) {
			return &rest.Response{Status: 403, Data: map[string]any{"code": "rest_forbidden", "message": "Insufficient capability: " + cap}}, nil
		}
		return fn(ctx, req)
	}
}

func (a *API) requireWrite(cap string, fn rest.HandlerFunc) rest.HandlerFunc {
	return a.requireAuth(cap, func(ctx context.Context, req *rest.Request) (*rest.Response, error) {
		nonce := req.Headers["x-wp-nonce"]
		if a.engine.Auth.VerifyNonce(nonce, "wp_rest", req.User.ID, "", time.Now()) == 0 {
			return &rest.Response{Status: 403, Data: map[string]any{"code": "rest_cookie_invalid_nonce", "message": "Invalid X-WP-Nonce CSRF token."}}, nil
		}
		return fn(ctx, req)
	})
}

func (a *API) handleBootstrap(ctx context.Context, req *rest.Request) (*rest.Response, error) {
	postsQ, _ := a.engine.Repo.Execute(ctx, query.QueryArgs{PostType: []string{"post"}, PostStatus: []string{"publish", "draft", "pending"}, PostsPerPage: 100}, nil, false)
	pagesQ, _ := a.engine.Repo.Execute(ctx, query.QueryArgs{PostType: []string{"page"}, PostStatus: []string{"publish", "draft"}, PostsPerPage: 100}, nil, false)
	comments, _ := a.engine.Repo.GetComments(ctx, 0, false)
	mediaItems, _ := a.mediaSvc.List(ctx, 100)

	themeSlug, _ := a.engine.ActiveTheme()
	noticesHTML := ""
	var rtStats map[string]any
	if a.engine.Runtime != nil {
		rtStats = a.engine.Runtime.Stats()
		if n, err := a.engine.Runtime.InvokeAdminNotices(ctx); err == nil {
			noticesHTML = n
		}
	}

	// Extract ONLY the <p id="dolly">...</p> lyric element so unrelated admin notices never bleed into the top bar pill.
	dollyQuote := extractDollyQuote(noticesHTML)

	nonce := a.engine.Auth.CreateNonce("wp_rest", req.User.ID, "", time.Now())
	countsMap := map[string]int{
		"posts":    postsQ.FoundPosts,
		"pages":    pagesQ.FoundPosts,
		"comments": len(comments),
		"media":    len(mediaItems),
	}
	activePlugs := a.engine.ActivePlugins()
	adminMenus, menuGroups, customPostTypes, adminNav := a.buildAdminMenusAndCPTs(ctx, req.User, countsMap, len(activePlugs))

	return &rest.Response{
		Status: 200,
		Data: map[string]any{
			"nonce":             nonce,
			"user":              req.User,
			"site_name":         a.engine.Options.GetString(ctx, "blogname", "GoPress"),
			"site_desc":         a.engine.Options.GetString(ctx, "blogdescription", ""),
			"site_url":          a.engine.Cfg.SiteURL,
			"oracle_url":        a.engine.Cfg.OracleURL,
			"active_theme":      themeSlug,
			"active_plugins":    activePlugs,
			"shortcodes":        a.engine.Shortcodes.Tags(),
			"rest_namespaces":   a.engine.REST.Namespaces(),
			"dolly_quote":       dollyQuote,
			"slicevm":           rtStats,
			"object_cache":      a.engine.Cache.Stats(),
			"page_cache":        a.engine.PageCache.Stats(),
			"memo_cache":        a.engine.MemoCache.Stats(),
			"wp_cron":           a.engine.Cron.Stats(),
			"admin_menus":       adminMenus,
			"menu_groups":       menuGroups,
			"custom_post_types": customPostTypes,
			"admin_nav":         adminNav,
			"counts":            countsMap,
			"version":           version.Current(),
			"ai_configured":     os.Getenv("OPENAI_API_KEY") != "" || os.Getenv("ANTHROPIC_API_KEY") != "" || os.Getenv("GEMINI_API_KEY") != "" || os.Getenv("GOOGLE_API_KEY") != "" || a.engine.Options.GetString(ctx, "gopress_ai_api_key", "") != "",
		},
	}, nil
}

func (a *API) handleVersion(_ context.Context, _ *rest.Request) (*rest.Response, error) {
	return &rest.Response{
		Status: 200,
		Data:   version.Current(),
	}, nil
}

func (a *API) handleListPosts(ctx context.Context, req *rest.Request) (*rest.Response, error) {
	pt := req.Query["post_type"]
	if pt == "" {
		pt = "post"
	}
	statuses := []string{"publish", "draft", "pending", "private"}
	if st := req.Query["status"]; st != "" && st != "any" {
		statuses = []string{st}
	}
	q, err := a.engine.Repo.Execute(ctx, query.QueryArgs{
		PostType:     []string{pt},
		PostStatus:   statuses,
		Search:       req.Query["search"],
		PostsPerPage: 100,
	}, nil, false)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(q.Posts))
	for _, p := range q.Posts {
		out = append(out, a.enrichPost(ctx, p))
	}
	return &rest.Response{Status: 200, Data: out}, nil
}

func (a *API) handleGetPost(ctx context.Context, req *rest.Request) (*rest.Response, error) {
	id, _ := strconv.ParseInt(req.Params["id"], 10, 64)
	p, err := a.engine.Repo.GetPost(ctx, id)
	if err != nil || p == nil {
		return &rest.Response{Status: 404, Data: map[string]any{"error": "post not found"}}, nil
	}
	return &rest.Response{Status: 200, Data: a.enrichPost(ctx, *p)}, nil
}

func (a *API) handleCreatePost(ctx context.Context, req *rest.Request) (*rest.Response, error) {
	title := content.SanitizeTextField(fmt.Sprint(req.Body["title"]))
	if title == "" {
		title = "Untitled"
	}
	pt := strings.TrimSpace(fmt.Sprint(req.Body["post_type"]))
	if pt == "" || pt == "<nil>" {
		pt = "post"
	}
	if pt != "post" && pt != "page" {
		allowed := false
		for _, def := range a.engine.Repo.PostTypes() {
			if def.Name == pt {
				allowed = true
				break
			}
		}
		if !allowed {
			pt = "post"
		}
	}
	status := safePostStatus(fmt.Sprint(req.Body["status"]))
	slug := content.SanitizeTitle(fmt.Sprint(req.Body["slug"]))
	if slug == "" {
		slug = content.SanitizeTitle(title)
	}
	bodyStr := ""
	if v, ok := req.Body["content"]; ok && v != nil {
		bodyStr = fmt.Sprint(v)
	}
	excerpt := ""
	if v, ok := req.Body["excerpt"]; ok && v != nil {
		excerpt = fmt.Sprint(v)
	}

	id, err := a.engine.Repo.InsertPost(ctx, query.Post{
		PostAuthor:  req.User.ID,
		PostTitle:   title,
		PostName:    slug,
		PostContent: bodyStr,
		PostExcerpt: excerpt,
		PostStatus:  status,
		PostType:    pt,
	})
	if err != nil {
		return nil, err
	}
	a.savePostMetaMap(ctx, id, req.Body["meta"])
	a.engine.PurgePageCache()
	p, _ := a.engine.Repo.GetPost(ctx, id)
	return &rest.Response{Status: 201, Data: a.enrichPost(ctx, *p)}, nil
}

func (a *API) handleUpdatePost(ctx context.Context, req *rest.Request) (*rest.Response, error) {
	id, _ := strconv.ParseInt(req.Params["id"], 10, 64)
	existing, err := a.engine.Repo.GetPost(ctx, id)
	if err != nil || existing == nil {
		return &rest.Response{Status: 404, Data: map[string]any{"error": "post not found"}}, nil
	}

	// Save a native WordPress revision snapshot before updating!
	_, _ = a.engine.Repo.InsertPost(ctx, query.Post{
		PostAuthor:  req.User.ID,
		PostTitle:   existing.PostTitle,
		PostName:    fmt.Sprintf("%d-revision-v1", existing.ID),
		PostContent: existing.PostContent,
		PostExcerpt: existing.PostExcerpt,
		PostStatus:  "inherit",
		PostType:    "revision",
		PostParent:  existing.ID,
	})

	updates := map[string]any{
		"post_modified":     time.Now().UTC().Format("2006-01-02 15:04:05"),
		"post_modified_gmt": time.Now().UTC().Format("2006-01-02 15:04:05"),
	}
	if v, ok := req.Body["title"]; ok && v != nil {
		updates["post_title"] = content.SanitizeTextField(fmt.Sprint(v))
	}
	if v, ok := req.Body["slug"]; ok && v != nil && fmt.Sprint(v) != "" {
		updates["post_name"] = content.SanitizeTitle(fmt.Sprint(v))
	}
	if v, ok := req.Body["content"]; ok && v != nil {
		updates["post_content"] = fmt.Sprint(v)
	}
	if v, ok := req.Body["excerpt"]; ok && v != nil {
		updates["post_excerpt"] = fmt.Sprint(v)
	}
	if v, ok := req.Body["status"]; ok && v != nil {
		updates["post_status"] = safePostStatus(fmt.Sprint(v))
	}

	if _, err := a.engine.WPDB.Update(ctx, a.engine.WPDB.MustTable("posts"), updates, map[string]any{"ID": id}); err != nil {
		return nil, err
	}
	a.savePostMetaMap(ctx, id, req.Body["meta"])
	a.engine.PurgePageCache()
	updated, _ := a.engine.Repo.GetPost(ctx, id)
	return &rest.Response{Status: 200, Data: a.enrichPost(ctx, *updated)}, nil
}

func (a *API) handleTrashPost(ctx context.Context, req *rest.Request) (*rest.Response, error) {
	id, _ := strconv.ParseInt(req.Params["id"], 10, 64)
	_, err := a.engine.WPDB.Update(ctx, a.engine.WPDB.MustTable("posts"), map[string]any{"post_status": "trash"}, map[string]any{"ID": id})
	if err != nil {
		return nil, err
	}
	a.engine.PurgePageCache()
	return &rest.Response{Status: 200, Data: map[string]any{"id": id, "status": "trash"}}, nil
}

func (a *API) handlePostRevisions(ctx context.Context, req *rest.Request) (*rest.Response, error) {
	id, _ := strconv.ParseInt(req.Params["id"], 10, 64)
	q, err := a.engine.Repo.Execute(ctx, query.QueryArgs{
		PostType:     []string{"revision"},
		PostStatus:   []string{"inherit"},
		PostParent:   &id,
		PostsPerPage: 20,
	}, nil, false)
	if err != nil {
		return nil, err
	}
	return &rest.Response{Status: 200, Data: q.Posts}, nil
}

func (a *API) handleListComments(ctx context.Context, _ *rest.Request) (*rest.Response, error) {
	comments, err := a.engine.Repo.GetComments(ctx, 0, false)
	if err != nil {
		return nil, err
	}
	return &rest.Response{Status: 200, Data: comments}, nil
}

func (a *API) handleModerateComment(ctx context.Context, req *rest.Request) (*rest.Response, error) {
	id, _ := strconv.ParseInt(req.Params["id"], 10, 64)
	act := fmt.Sprint(req.Body["action"])
	tbl := a.engine.WPDB.MustTable("comments")
	switch act {
	case "approve":
		_, _ = a.engine.WPDB.Update(ctx, tbl, map[string]any{"comment_approved": "1"}, map[string]any{"comment_ID": id})
	case "hold":
		_, _ = a.engine.WPDB.Update(ctx, tbl, map[string]any{"comment_approved": "0"}, map[string]any{"comment_ID": id})
	case "spam":
		_, _ = a.engine.WPDB.Update(ctx, tbl, map[string]any{"comment_approved": "spam"}, map[string]any{"comment_ID": id})
	case "delete":
		_, _ = a.engine.WPDB.Delete(ctx, tbl, map[string]any{"comment_ID": id})
	default:
		return &rest.Response{Status: 400, Data: map[string]any{"error": "unknown action"}}, nil
	}
	a.engine.PurgePageCache()
	return &rest.Response{Status: 200, Data: map[string]any{"id": id, "action": act}}, nil
}

func (a *API) handleListMedia(ctx context.Context, _ *rest.Request) (*rest.Response, error) {
	items, err := a.mediaSvc.List(ctx, 100)
	if err != nil {
		return nil, err
	}
	return &rest.Response{Status: 200, Data: items}, nil
}

func findThemeScreenshotURL(contentDir, slug string) string {
	dirs := []string{
		filepath.Join(contentDir, "themes", slug),
		filepath.Join(contentDir, "wordpress", "wp-content", "themes", slug),
	}
	for _, dir := range dirs {
		for _, name := range []string{"screenshot.png", "screenshot.webp", "screenshot.jpg", "screenshot.jpeg"} {
			if st, err := os.Stat(filepath.Join(dir, name)); err == nil && !st.IsDir() {
				return "/wp-content/themes/" + slug + "/" + name
			}
		}
	}
	return ""
}

func (a *API) handleListThemes(_ context.Context, _ *rest.Request) (*rest.Response, error) {
	activeSlug, _ := a.engine.ActiveTheme()
	discovered := discoverThemes(a.engine.Cfg.ContentDir)
	out := make([]map[string]any, 0, len(discovered))
	for _, th := range discovered {
		out = append(out, map[string]any{
			"slug":       th.Slug,
			"name":       th.Name,
			"parent":     th.Parent,
			"active":     th.Slug == activeSlug,
			"screenshot": findThemeScreenshotURL(a.engine.Cfg.ContentDir, th.Slug),
		})
	}
	return &rest.Response{Status: 200, Data: out}, nil
}

func (a *API) handleActivateTheme(ctx context.Context, req *rest.Request) (*rest.Response, error) {
	slug := content.SanitizeTitle(fmt.Sprint(req.Body["slug"]))
	parent := content.SanitizeTitle(fmt.Sprint(req.Body["parent"]))
	if parent == "" {
		parent = slug
	}
	if slug == "" {
		return &rest.Response{Status: 400, Data: map[string]any{"error": "missing slug"}}, nil
	}
	_ = a.engine.Options.Update(ctx, "stylesheet", slug)
	_ = a.engine.Options.Update(ctx, "template", parent)
	a.engine.ReloadSiteState(ctx)
	return &rest.Response{Status: 200, Data: map[string]any{"active_theme": slug, "parent": parent}}, nil
}

func (a *API) handleListPlugins(_ context.Context, _ *rest.Request) (*rest.Response, error) {
	activeMap := map[string]bool{}
	for _, p := range a.engine.ActivePlugins() {
		activeMap[p] = true
	}
	known := []map[string]any{
		{"file": "hello.php", "slug": "hello", "name": "Hello Dolly", "version": "1.7.2", "category": "Bundled", "description": "Ambient lyric quotes in the Admin bar via SliceVM admin_notices/admin_head."},
		{"file": "akismet/akismet.php", "slug": "akismet", "name": "Akismet Anti-Spam", "version": "5.3", "category": "Bundled", "description": "Anti-spam protection, /wp-json/akismet/v1/ REST routes, and Contact Form 7 honeypot hooks."},
		{"file": "contact-form-7/wp-contact-form-7.php", "slug": "contact-form-7", "name": "Contact Form 7", "version": "6.2.6", "category": "Challenging", "description": "CPTs, [contact-form-7] shortcode, PHP generators HTML formatter, /wp-json/contact-form-7/v1/ REST API."},
		{"file": "advanced-custom-fields/acf.php", "slug": "advanced-custom-fields", "name": "Advanced Custom Fields (ACF Free)", "version": "6.3", "category": "Challenging", "description": "Custom field groups, [acf] shortcode, get_field() template integration, serialized postmeta."},
	}
	for _, p := range known {
		p["active"] = activeMap[p["file"].(string)]
		p["sandbox"] = "SliceVM OCap (.cas)"
	}
	return &rest.Response{Status: 200, Data: known}, nil
}

func (a *API) handleTogglePlugin(ctx context.Context, req *rest.Request) (*rest.Response, error) {
	file := fmt.Sprint(req.Body["file"])
	active, _ := req.Body["active"].(bool)
	cur := a.engine.ActivePlugins()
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
	_ = a.engine.Options.Update(ctx, "active_plugins", next)
	a.engine.ReloadSiteState(ctx)
	if file != "" {
		a.engine.FirePluginActivationHook(ctx, file, active)
	}
	return &rest.Response{Status: 200, Data: map[string]any{"active_plugins": next}}, nil
}

func (a *API) handleListUsers(ctx context.Context, _ *rest.Request) (*rest.Response, error) {
	rows, err := a.engine.WPDB.GetResults(ctx, "SELECT ID, user_login, display_name, user_email, user_registered FROM `"+a.engine.WPDB.MustTable("users")+"` ORDER BY ID ASC")
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		uid, _ := strconv.ParseInt(fmt.Sprint(row["ID"]), 10, 64)
		var roles []string
		if uid > 0 {
			if u, uErr := a.engine.Auth.GetUserByID(ctx, uid); uErr == nil && u != nil && len(u.Roles) > 0 {
				roles = u.Roles
			}
		}
		if len(roles) == 0 {
			roles = []string{"subscriber"}
		}
		row["roles"] = roles
		row["role"] = roles[0]
	}
	return &rest.Response{Status: 200, Data: rows}, nil
}

func (a *API) handleGetSettings(ctx context.Context, _ *rest.Request) (*rest.Response, error) {
	apiKeySet := os.Getenv("OPENAI_API_KEY") != "" || os.Getenv("ANTHROPIC_API_KEY") != "" || os.Getenv("GEMINI_API_KEY") != "" || os.Getenv("GOOGLE_API_KEY") != "" || a.engine.Options.GetString(ctx, "gopress_ai_api_key", "") != ""
	provider := a.engine.Options.GetString(ctx, "gopress_ai_provider", os.Getenv("GOPRESS_AI_PROVIDER"))
	if provider == "" {
		provider = "auto"
	}
	baseURL := a.engine.Options.GetString(ctx, "gopress_ai_base_url", os.Getenv("OPENAI_BASE_URL"))
	if baseURL == "" {
		baseURL = "https://openrouter.ai/api/v1"
	}
	model := a.engine.Options.GetString(ctx, "gopress_ai_model", os.Getenv("OPENAI_MODEL"))
	if model == "" {
		model = "openai/gpt-4o-mini"
	}
	return &rest.Response{
		Status: 200,
		Data: map[string]any{
			"blogname":            a.engine.Options.GetString(ctx, "blogname", "GoPress"),
			"blogdescription":     a.engine.Options.GetString(ctx, "blogdescription", ""),
			"permalink_structure": a.engine.Options.GetString(ctx, "permalink_structure", "/%year%/%monthnum%/%postname%/"),
			"posts_per_page":      a.engine.Options.GetString(ctx, "posts_per_page", "10"),
			"ai_provider":         provider,
			"ai_base_url":         baseURL,
			"ai_model":            model,
			"ai_api_key_set":      apiKeySet,
		},
	}, nil
}

func (a *API) handleSaveSettings(ctx context.Context, req *rest.Request) (*rest.Response, error) {
	strKeys := []string{"blogname", "blogdescription", "posts_per_page", "gopress_ai_provider", "gopress_ai_base_url", "gopress_ai_model"}
	mapAliases := map[string]string{
		"ai_provider": "gopress_ai_provider",
		"ai_base_url": "gopress_ai_base_url",
		"ai_model":    "gopress_ai_model",
	}
	for k, optName := range mapAliases {
		if v, ok := req.Body[k]; ok && v != nil {
			_ = a.engine.Options.Update(ctx, optName, strings.TrimSpace(fmt.Sprint(v)))
		}
	}
	for _, k := range strKeys {
		if v, ok := req.Body[k]; ok && v != nil {
			_ = a.engine.Options.Update(ctx, k, content.SanitizeTextField(fmt.Sprint(v)))
		}
	}
	if key, ok := req.Body["ai_api_key"]; ok && key != nil && strings.TrimSpace(fmt.Sprint(key)) != "" {
		_ = a.engine.Options.Update(ctx, "gopress_ai_api_key", strings.TrimSpace(fmt.Sprint(key)))
	}
	return a.handleGetSettings(ctx, req)
}

// AdminMenuGroup represents a top-level plugin admin menu and its nested submenus for the SPA sidebar.
type AdminMenuGroup struct {
	Slug       string                    `json:"slug"`
	Title      string                    `json:"title"`
	MenuTitle  string                    `json:"menu_title"`
	ModuleSlug string                    `json:"module_slug"`
	ModuleName string                    `json:"module_name"`
	ParentFile string                    `json:"parent_file"`
	Icon       string                    `json:"icon,omitempty"`
	Position   float64                   `json:"position"`
	URL        string                    `json:"url"`
	HasPage    bool                      `json:"has_page"`
	Children   []lifecycle.AdminMenuItem `json:"children"`
}

// CustomPostTypeSummary represents a plugin-registered Custom Post Type for dynamic admin navigation.
type CustomPostTypeSummary struct {
	Name         string  `json:"name"`
	Label        string  `json:"label"`
	SingularName string  `json:"singular_name,omitempty"`
	Public       bool    `json:"public"`
	ShowUI       bool    `json:"show_ui"`
	ShowInMenu   bool    `json:"show_in_menu"`
	MenuParent   string  `json:"menu_parent,omitempty"`
	MenuIcon     string  `json:"menu_icon,omitempty"`
	MenuPosition float64 `json:"menu_position,omitempty"`
	Count        int     `json:"count"`
}

var dollyParagraphRe = regexp.MustCompile(`(?is)<p\b[^>]*\bid=["']dolly["'][^>]*>(.*?)</p>`)

// extractDollyQuote isolates ONLY the #dolly paragraph from admin_notices HTML so other plugins'
// banners or notices can never leak into the ambient top-bar lyric pill.
func extractDollyQuote(noticesHTML string) string {
	m := dollyParagraphRe.FindStringSubmatch(noticesHTML)
	if len(m) < 2 {
		return ""
	}
	stripped := strings.Join(strings.Fields(content.StripTags(m[1])), " ")
	if colon := strings.Index(stripped, ":"); colon >= 0 && strings.Contains(strings.ToLower(stripped[:colon]), "hello dolly") {
		stripped = strings.TrimSpace(stripped[colon+1:])
	}
	return stripped
}

var wpMenuBadgeRe = regexp.MustCompile(`(?is)<span[^>]*class="[^"]*(?:update-plugins|awaiting-mod|plugin-count|count-\d+)[^"]*"[^>]*>.*?</span>`)
var wpBadgeNumRe = regexp.MustCompile(`\d+`)

// cleanMenuTitleAndBadge strips WordPress HTML badge spans (e.g. <span class="update-plugins count-0"><span class="plugin-count">0</span></span>)
// out of menu titles and extracts any positive numeric badge count cleanly.
func cleanMenuTitleAndBadge(raw string) (string, int) {
	badge := 0
	if loc := wpMenuBadgeRe.FindString(raw); loc != "" {
		if m := wpBadgeNumRe.FindString(content.StripTags(loc)); m != "" {
			if n, err := strconv.Atoi(m); err == nil && n > 0 {
				badge = n
			}
		}
		raw = wpMenuBadgeRe.ReplaceAllString(raw, " ")
	}
	cleaned := strings.Join(strings.Fields(content.StripTags(raw)), " ")
	if cleaned == "" {
		cleaned = strings.TrimSpace(raw)
	}
	return cleaned, badge
}

func cleanMenuTitle(s string) string {
	c, _ := cleanMenuTitleAndBadge(s)
	return c
}

func menuURLFor(item lifecycle.AdminMenuItem) string {
	if strings.HasPrefix(item.Slug, "http://") || strings.HasPrefix(item.Slug, "https://") {
		if u, err := url.Parse(item.Slug); err == nil && strings.HasPrefix(u.Path, "/wp-admin/") {
			out := u.RequestURI()
			if u.Fragment != "" {
				out += "#" + u.Fragment
			}
			return out
		}
		return item.Slug
	}
	if strings.HasPrefix(item.Slug, "edit.php") || strings.HasPrefix(item.Slug, "post-new.php") {
		return "/wp-admin/" + item.Slug
	}
	parent := "admin.php"
	if strings.HasSuffix(item.ParentSlug, ".php") && !strings.Contains(item.ParentSlug, "?") {
		parent = item.ParentSlug
	}
	// Preserve query-carrying slugs (e.g. `wc-admin&path=/extensions`) without double-encoding `&`
	slugPart := item.Slug
	if amp := strings.IndexByte(slugPart, '&'); amp >= 0 {
		slugPart = url.QueryEscape(slugPart[:amp]) + slugPart[amp:]
	} else {
		slugPart = url.QueryEscape(slugPart)
	}
	return "/wp-admin/" + parent + "?page=" + slugPart
}

func navTargetIDForMenuSlug(slug string) string {
	switch slug {
	case "index.php":
		return "dashboard"
	case "edit.php":
		return "posts"
	case "upload.php":
		return "media"
	case "edit-comments.php":
		return "comments"
	case "themes.php":
		return "themes"
	case "plugins.php":
		return "plugins"
	case "users.php":
		return "users"
	case "tools.php":
		return "tools"
	case "options-general.php":
		return "settings"
	}
	if strings.HasPrefix(slug, "edit.php?") || strings.HasPrefix(slug, "post-new.php?") {
		if u, err := url.Parse("/wp-admin/" + slug); err == nil && u.Query().Get("page") == "" {
			pt := u.Query().Get("post_type")
			if pt == "" || pt == "post" {
				return "posts"
			}
			if pt == "page" {
				return "pages"
			}
			return "cpt:" + pt
		}
	}
	return "plugin:" + slug
}

func (a *API) buildAdminMenusAndCPTs(
	ctx context.Context,
	user *auth.User,
	counts map[string]int,
	activePluginsCount int,
) ([]lifecycle.AdminMenuItem, []AdminMenuGroup, []CustomPostTypeSummary, []lifecycle.AdminNavNode) {
	var discovered []lifecycle.AdminMenuItem
	if a.engine.Runtime != nil {
		if adminRT, ok := a.engine.Runtime.(lifecycle.AdminRuntimeBridge); ok {
			if items, err := adminRT.DiscoverAdminMenus(ctx, user); err == nil {
				discovered = items
			}
		}
	}

	// Filter by user capability & sanitize HTML badges out of menu labels
	filtered := make([]lifecycle.AdminMenuItem, 0, len(discovered))
	badgeByKey := make(map[string]int)
	for _, it := range discovered {
		capNeeded := it.Capability
		if capNeeded == "" {
			capNeeded = "manage_options"
		}
		if user != nil && !user.Can(capNeeded) && !user.Can("manage_options") {
			continue
		}
		cleanLabel, badge := cleanMenuTitleAndBadge(it.MenuTitle)
		it.MenuTitle = cleanLabel
		it.Title = cleanMenuTitle(it.Title)
		if it.MenuTitle == "" {
			it.MenuTitle = it.Title
		}
		if it.MenuTitle == "" {
			it.MenuTitle = it.Slug
		}
		if badge > 0 {
			badgeByKey[it.ParentSlug+"\x00"+it.Slug] = badge
		}
		filtered = append(filtered, it)
	}

	// Build hierarchical menu_groups (preserved for backward-compatible callers)
	groupBySlug := make(map[string]*AdminMenuGroup)
	var groupOrder []string
	for _, it := range filtered {
		if it.ParentSlug != "" {
			continue
		}
		g := &AdminMenuGroup{
			Slug:       it.Slug,
			Title:      it.Title,
			MenuTitle:  it.MenuTitle,
			ModuleSlug: it.ModuleSlug,
			ModuleName: it.ModuleName,
			ParentFile: "admin.php",
			Icon:       it.Icon,
			Position:   it.Position,
			URL:        menuURLFor(it),
			HasPage:    it.HasCallback,
			Children:   []lifecycle.AdminMenuItem{},
		}
		groupBySlug[it.Slug] = g
		groupOrder = append(groupOrder, it.Slug)
	}
	for _, it := range filtered {
		if it.ParentSlug == "" {
			continue
		}
		if parent, ok := groupBySlug[it.ParentSlug]; ok {
			if it.Slug == parent.Slug {
				if it.HasCallback {
					parent.HasPage = true
				}
				continue
			}
			parent.Children = append(parent.Children, it)
			continue
		}
		if !it.HasCallback && !strings.HasPrefix(it.Slug, "edit.php") {
			continue
		}
		if _, dup := groupBySlug[it.Slug]; dup {
			continue
		}
		g := &AdminMenuGroup{
			Slug:       it.Slug,
			Title:      it.Title,
			MenuTitle:  it.MenuTitle,
			ModuleSlug: it.ModuleSlug,
			ModuleName: it.ModuleName,
			ParentFile: it.ParentSlug,
			Icon:       it.Icon,
			Position:   it.Position,
			URL:        menuURLFor(it),
			HasPage:    it.HasCallback,
			Children:   []lifecycle.AdminMenuItem{},
		}
		groupBySlug[it.Slug] = g
		groupOrder = append(groupOrder, it.Slug)
	}
	groups := make([]AdminMenuGroup, 0, len(groupOrder))
	for _, slug := range groupOrder {
		g := groupBySlug[slug]
		if !g.HasPage && len(g.Children) == 0 && !strings.HasPrefix(g.Slug, "edit.php") {
			continue
		}
		groups = append(groups, *g)
	}

	// Collect plugin-registered Custom Post Types (excluding built-in WordPress core types)
	builtinPT := map[string]bool{
		"post": true, "page": true, "attachment": true, "revision": true,
		"nav_menu_item": true, "custom_css": true, "customize_changeset": true,
		"oembed_cache": true, "user_request": true, "wp_block": true,
		"wp_template": true, "wp_template_part": true, "wp_global_styles": true,
		"wp_navigation": true, "wp_font_family": true, "wp_font_face": true,
	}
	var cpts []CustomPostTypeSummary
	for _, def := range a.engine.Repo.PostTypes() {
		if builtinPT[def.Name] {
			continue
		}
		if !def.ShowInMenu && !def.ShowUI && !def.Public {
			continue
		}
		q, _ := a.engine.Repo.Execute(ctx, query.QueryArgs{
			PostType:     []string{def.Name},
			PostStatus:   []string{"publish", "draft", "pending", "private", "wc-processing", "wc-completed", "wc-on-hold", "wc-pending"},
			PostsPerPage: 1,
		}, nil, false)
		cnt := 0
		if q != nil {
			cnt = q.FoundPosts
		}
		label := def.Label
		if label == "" {
			label = def.Name
		}
		cpts = append(cpts, CustomPostTypeSummary{
			Name:         def.Name,
			Label:        label,
			SingularName: def.SingularName,
			Public:       def.Public,
			ShowUI:       def.ShowUI,
			ShowInMenu:   def.ShowInMenu,
			MenuParent:   def.MenuParent,
			MenuIcon:     def.MenuIcon,
			MenuPosition: def.MenuPosition,
			Count:        cnt,
		})
	}
	sort.Slice(cpts, func(i, j int) bool { return strings.ToLower(cpts[i].Label) < strings.ToLower(cpts[j].Label) })

	// Build unified WordPress-canonical AdminNavNode tree (exact WP core slots + parent_slug + show_in_menu + position)
	adminNav := buildWordPressAdminNav(counts, activePluginsCount, filtered, badgeByKey, cpts)
	return filtered, groups, cpts, adminNav
}

// buildWordPressAdminNav assembles the complete sidebar navigation tree following WordPress Core's
// wp-admin/menu.php architecture: core menus at canonical positions (2..80), plugin top-level menus
// and CPTs at their declared positions, and submenus attached to their exact parent_slug (including
// core parents like options-general.php -> Settings, tools.php -> Tools, edit.php?post_type=product -> Products).
func buildWordPressAdminNav(
	counts map[string]int,
	activePluginsCount int,
	menus []lifecycle.AdminMenuItem,
	badgeByKey map[string]int,
	cpts []CustomPostTypeSummary,
) []lifecycle.AdminNavNode {
	nodeBySlug := make(map[string]*lifecycle.AdminNavNode)
	var nodes []*lifecycle.AdminNavNode
	addNode := func(n *lifecycle.AdminNavNode) {
		nodeBySlug[n.Slug] = n
		nodes = append(nodes, n)
	}

	// 1. Canonical WordPress Core Menu Slots
	addNode(&lifecycle.AdminNavNode{ID: "dashboard", Slug: "index.php", Label: "Dashboard", Kind: "core", Section: "core", Position: 2, Icon: "dashicons-dashboard", HasPage: true})
	addNode(&lifecycle.AdminNavNode{ID: "posts", Slug: "edit.php", Label: "Posts", Kind: "core", Section: "core", Position: 5, Icon: "dashicons-admin-post", BadgeCount: counts["posts"], HasPage: true})
	addNode(&lifecycle.AdminNavNode{ID: "media", Slug: "upload.php", Label: "Media", Kind: "core", Section: "core", Position: 10, Icon: "dashicons-admin-media", BadgeCount: counts["media"], HasPage: true})
	addNode(&lifecycle.AdminNavNode{ID: "pages", Slug: "edit.php?post_type=page", Label: "Pages", Kind: "core", Section: "core", Position: 20, Icon: "dashicons-admin-page", BadgeCount: counts["pages"], HasPage: true})
	addNode(&lifecycle.AdminNavNode{ID: "comments", Slug: "edit-comments.php", Label: "Comments", Kind: "core", Section: "core", Position: 25, Icon: "dashicons-admin-comments", BadgeCount: counts["comments"], HasPage: true})

	addNode(&lifecycle.AdminNavNode{ID: "themes", Slug: "themes.php", Label: "Appearance", Kind: "core", Section: "system", Position: 60, Icon: "dashicons-admin-appearance", HasPage: true})
	addNode(&lifecycle.AdminNavNode{ID: "plugins", Slug: "plugins.php", Label: "Plugins", Kind: "core", Section: "system", Position: 65, Icon: "dashicons-admin-plugins", BadgeCount: activePluginsCount, HasPage: true})
	addNode(&lifecycle.AdminNavNode{ID: "users", Slug: "users.php", Label: "Users", Kind: "core", Section: "system", Position: 70, Icon: "dashicons-admin-users", HasPage: true})
	addNode(&lifecycle.AdminNavNode{ID: "tools", Slug: "tools.php", Label: "Tools", Kind: "core", Section: "system", Position: 75, Icon: "dashicons-admin-tools", HasPage: true})
	addNode(&lifecycle.AdminNavNode{ID: "settings", Slug: "options-general.php", Label: "Settings", Kind: "core", Section: "system", Position: 80, Icon: "dashicons-admin-settings", HasPage: true})

	// 2. Top-level plugin menus (add_menu_page)
	for _, it := range menus {
		if it.ParentSlug != "" {
			continue
		}
		pos := it.Position
		if pos <= 0 {
			pos = 58
		}
		targetID := navTargetIDForMenuSlug(it.Slug)
		n := &lifecycle.AdminNavNode{
			ID:         targetID,
			Slug:       it.Slug,
			Label:      it.MenuTitle,
			Title:      it.Title,
			Kind:       "plugin",
			Section:    "extensions",
			Position:   pos,
			Icon:       it.Icon,
			ModuleSlug: it.ModuleSlug,
			ModuleName: it.ModuleName,
			ParentFile: "admin.php",
			URL:        menuURLFor(it),
			BadgeCount: badgeByKey["\x00"+it.Slug],
			HasPage:    it.HasCallback || strings.HasPrefix(it.Slug, "edit.php"),
		}
		// If a plugin registers a top-level menu whose slug is already a CPT edit.php slug (e.g. ACF),
		// keep the plugin's custom menu label & icon!
		nodeBySlug[n.Slug] = n
		nodes = append(nodes, n)
	}

	// 3. Top-level Custom Post Types (register_post_type with show_in_menu = true and no parent menu)
	for _, cpt := range cpts {
		if !cpt.ShowInMenu || cpt.MenuParent != "" {
			continue
		}
		cptSlug := "edit.php?post_type=" + cpt.Name
		if existing, ok := nodeBySlug[cptSlug]; ok {
			if existing.BadgeCount == 0 && cpt.Count > 0 {
				existing.BadgeCount = cpt.Count
			}
			continue
		}
		pos := cpt.MenuPosition
		if pos <= 0 {
			pos = 56
		}
		addNode(&lifecycle.AdminNavNode{
			ID:         "cpt:" + cpt.Name,
			Slug:       cptSlug,
			Label:      cpt.Label,
			Title:      cpt.Label,
			Kind:       "cpt",
			Section:    "extensions",
			Position:   pos,
			Icon:       cpt.MenuIcon,
			ParentFile: cptSlug,
			URL:        "/wp-admin/" + cptSlug,
			BadgeCount: cpt.Count,
			HasPage:    true,
		})
	}

	// 4. Attach submenu CPTs (register_post_type with show_in_menu = "<parent_slug>", e.g. shop_order -> woocommerce)
	for _, cpt := range cpts {
		if !cpt.ShowInMenu || cpt.MenuParent == "" {
			continue
		}
		parent := nodeBySlug[cpt.MenuParent]
		if parent == nil {
			continue
		}
		cptSlug := "edit.php?post_type=" + cpt.Name
		parent.Children = append(parent.Children, lifecycle.AdminNavNode{
			ID:         "cpt:" + cpt.Name,
			Slug:       cptSlug,
			Label:      cpt.Label,
			Title:      cpt.Label,
			Kind:       "cpt",
			Section:    parent.Section,
			Position:   cpt.MenuPosition,
			Icon:       cpt.MenuIcon,
			ParentFile: cpt.MenuParent,
			URL:        "/wp-admin/" + cptSlug,
			BadgeCount: cpt.Count,
			HasPage:    true,
		})
	}

	// 5. Attach plugin submenus (add_submenu_page, add_options_page, add_management_page, etc.)
	coreFirstChildLabel := map[string]string{
		"index.php":           "Home",
		"edit.php":            "All Posts",
		"upload.php":          "Library",
		"edit.php?post_type=page": "All Pages",
		"edit-comments.php":   "All Comments",
		"themes.php":          "Themes",
		"plugins.php":         "Installed Plugins",
		"users.php":           "All Users",
		"tools.php":           "Available Tools",
		"options-general.php": "General & AI",
	}
	ensureBuiltInFirstChild := func(parent *lifecycle.AdminNavNode) {
		if len(parent.Children) > 0 {
			return
		}
		if parent.Kind == "core" {
			lbl := coreFirstChildLabel[parent.Slug]
			if lbl == "" {
				lbl = parent.Label
			}
			parent.Children = append(parent.Children, lifecycle.AdminNavNode{
				ID:       parent.ID,
				Slug:     parent.Slug,
				Label:    lbl,
				Kind:     "core",
				Section:  parent.Section,
				Position: 0,
				HasPage:  true,
			})
		} else if parent.Kind == "cpt" {
			parent.Children = append(parent.Children, lifecycle.AdminNavNode{
				ID:         parent.ID,
				Slug:       parent.Slug,
				Label:      "All " + parent.Label,
				Kind:       "cpt",
				Section:    parent.Section,
				Position:   0,
				BadgeCount: parent.BadgeCount,
				HasPage:    true,
			})
		}
	}

	for _, it := range menus {
		if it.ParentSlug == "" {
			continue
		}
		// WordPress hidden/unattached utility pages (e.g. parent_slug = "options.php" or nonexistent)
		// stay accessible by URL / Cmd+K without cluttering the sidebar.
		parent := nodeBySlug[it.ParentSlug]
		if parent == nil {
			continue
		}
		// Self-referencing first submenu (e.g. Contact -> Dashboard with same slug wpcf7-dashboard):
		// WordPress renames the first submenu item rather than duplicating it.
		if it.Slug == parent.Slug {
			if it.HasCallback {
				parent.HasPage = true
			}
			// Insert as the first child if its label differs from parent's label (e.g. "Dashboard" under "Contact")
			if !strings.EqualFold(it.MenuTitle, parent.Label) {
				already := false
				for _, c := range parent.Children {
					if c.Slug == it.Slug {
						already = true
						break
					}
				}
				if !already {
					child := lifecycle.AdminNavNode{
						ID:         navTargetIDForMenuSlug(it.Slug),
						Slug:       it.Slug,
						Label:      it.MenuTitle,
						Title:      it.Title,
						Kind:       "plugin",
						Section:    parent.Section,
						Position:   -1,
						ModuleSlug: it.ModuleSlug,
						ModuleName: it.ModuleName,
						ParentFile: it.ParentSlug,
						URL:        menuURLFor(it),
						BadgeCount: badgeByKey[it.ParentSlug+"\x00"+it.Slug],
						HasPage:    it.HasCallback,
					}
					parent.Children = append([]lifecycle.AdminNavNode{child}, parent.Children...)
				}
			}
			continue
		}

		// Skip non-clickable placeholder/section-header submenus that register no callback and aren't
		// direct WP core files, external URLs, or query-routed SPA subpages (e.g. `elementor-templates` divider)
		isRoutableSubmenu := it.HasCallback ||
			strings.HasPrefix(it.Slug, "edit.php") ||
			strings.HasPrefix(it.Slug, "post-new.php") ||
			strings.HasPrefix(it.Slug, "http://") ||
			strings.HasPrefix(it.Slug, "https://") ||
			strings.Contains(it.Slug, "&path=")
		if !isRoutableSubmenu {
			continue
		}

		// Skip duplicate child slug or duplicate destination URL under the same parent
		childURL := menuURLFor(it)
		dup := false
		for _, c := range parent.Children {
			if c.Slug == it.Slug || (childURL != "" && c.URL == childURL) {
				dup = true
				break
			}
		}
		if dup {
			continue
		}

		ensureBuiltInFirstChild(parent)
		parent.Children = append(parent.Children, lifecycle.AdminNavNode{
			ID:         navTargetIDForMenuSlug(it.Slug),
			Slug:       it.Slug,
			Label:      it.MenuTitle,
			Title:      it.Title,
			Kind:       "plugin",
			Section:    parent.Section,
			Position:   it.Position,
			ModuleSlug: it.ModuleSlug,
			ModuleName: it.ModuleName,
			ParentFile: it.ParentSlug,
			URL:        childURL,
			BadgeCount: badgeByKey[it.ParentSlug+"\x00"+it.Slug],
			HasPage:    true,
		})
	}

	// 6. Drop empty plugin parent nodes that have neither a callback nor any children, and sort cleanly
	sectionRank := map[string]int{"core": 0, "extensions": 1, "system": 2}
	out := make([]lifecycle.AdminNavNode, 0, len(nodes))
	for _, n := range nodes {
		if n.Kind == "plugin" && !n.HasPage && len(n.Children) == 0 {
			continue
		}
		// If a plugin parent has no direct callback of its own (e.g. WooCommerce), point its default click to its first child
		if !n.HasPage && len(n.Children) > 0 {
			n.ID = n.Children[0].ID
		}
		out = append(out, *n)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if sectionRank[out[i].Section] != sectionRank[out[j].Section] {
			return sectionRank[out[i].Section] < sectionRank[out[j].Section]
		}
		if out[i].Position != out[j].Position {
			return out[i].Position < out[j].Position
		}
		return strings.ToLower(out[i].Label) < strings.ToLower(out[j].Label)
	})
	return out
}

func (a *API) handlePluginMenus(ctx context.Context, req *rest.Request) (*rest.Response, error) {
	postsQ, _ := a.engine.Repo.Execute(ctx, query.QueryArgs{PostType: []string{"post"}, PostStatus: []string{"publish", "draft", "pending"}, PostsPerPage: 1}, nil, false)
	pagesQ, _ := a.engine.Repo.Execute(ctx, query.QueryArgs{PostType: []string{"page"}, PostStatus: []string{"publish", "draft"}, PostsPerPage: 1}, nil, false)
	comments, _ := a.engine.Repo.GetComments(ctx, 0, false)
	mediaItems, _ := a.mediaSvc.List(ctx, 100)
	countsMap := map[string]int{
		"posts":    postsQ.FoundPosts,
		"pages":    pagesQ.FoundPosts,
		"comments": len(comments),
		"media":    len(mediaItems),
	}
	menus, groups, cpts, adminNav := a.buildAdminMenusAndCPTs(ctx, req.User, countsMap, len(a.engine.ActivePlugins()))
	return &rest.Response{
		Status: 200,
		Data: map[string]any{
			"admin_menus":       menus,
			"menu_groups":       groups,
			"custom_post_types": cpts,
			"admin_nav":         adminNav,
		},
	}, nil
}

func (a *API) handlePluginScreen(ctx context.Context, req *rest.Request) (*rest.Response, error) {
	slug := req.Query["page"]
	if slug == "" {
		return &rest.Response{Status: 200, Data: map[string]any{"page": "", "found": false, "html": "<p>Select a plugin screen from the sidebar.</p>"}}, nil
	}
	if a.engine.Runtime != nil {
		if adminRT, ok := a.engine.Runtime.(lifecycle.AdminRuntimeBridge); ok {
			res, err := adminRT.RenderAdminPage(ctx, lifecycle.AdminPageRequest{
				PageSlug:  slug,
				PageNow:   "admin.php",
				Method:    http.MethodGet,
				URL:       "/wp-admin/admin.php?page=" + slug,
				User:      req.User,
				GetParams: req.Query,
			})
			if err == nil && res != nil {
				return &rest.Response{
					Status: 200,
					Data: map[string]any{
						"page":         slug,
						"found":        res.Found,
						"module_slug":  res.ModuleSlug,
						"title":        res.Title,
						"html":         res.HTML,
						"notices_html": res.NoticesHTML,
					},
				}, nil
			}
		}
		if rendered, err := a.engine.Runtime.InvokeAdminPage(ctx, slug); err == nil && rendered != "" {
			return &rest.Response{Status: 200, Data: map[string]any{"page": slug, "found": true, "html": rendered}}, nil
		}
	}
	return &rest.Response{Status: 200, Data: map[string]any{"page": slug, "found": false, "html": "<p>Plugin screen not found.</p>"}}, nil
}

func (a *API) handleTraces(_ context.Context, _ *rest.Request) (*rest.Response, error) {
	return &rest.Response{Status: 200, Data: a.engine.RecentTraces()}, nil
}

func (a *API) handleTranspilerReport(_ context.Context, _ *rest.Request) (*rest.Response, error) {
	raw, err := os.ReadFile(filepath.Join(a.engine.Cfg.BundleDir, "report.json"))
	if err != nil {
		return &rest.Response{Status: 200, Data: map[string]any{"error": "No report found"}}, nil
	}
	var parsed any
	_ = json.Unmarshal(raw, &parsed)
	return &rest.Response{Status: 200, Data: parsed}, nil
}

func (a *API) handlePurgeCache(_ context.Context, _ *rest.Request) (*rest.Response, error) {
	a.engine.PurgePageCache()
	return &rest.Response{
		Status: 200,
		Data: map[string]any{
			"ok":           true,
			"page_cache":   a.engine.PageCache.Stats(),
			"memo_cache":   a.engine.MemoCache.Stats(),
			"object_cache": a.engine.Cache.Stats(),
		},
	}, nil
}

func (a *API) enrichPost(ctx context.Context, p query.Post) map[string]any {
	sub, _ := a.engine.Repo.GetPostMeta(ctx, p.ID, "article_subtitle", true)
	mins, _ := a.engine.Repo.GetPostMeta(ctx, p.ID, "reading_minutes", true)
	urlStr := "/" + p.PostName + "/"
	if p.PostType == "post" && len(p.PostDate) >= 7 {
		urlStr = fmt.Sprintf("/%s/%s/%s/", p.PostDate[0:4], p.PostDate[5:7], p.PostName)
	} else if p.PostType != "page" && p.PostType != "post" {
		for _, def := range a.engine.Repo.PostTypes() {
			if def.Name == p.PostType {
				if def.RewriteSlug != "" {
					urlStr = "/" + strings.Trim(def.RewriteSlug, "/") + "/" + p.PostName + "/"
				}
				break
			}
		}
	}
	return map[string]any{
		"id":        p.ID,
		"title":     p.PostTitle,
		"slug":      p.PostName,
		"content":   p.PostContent,
		"excerpt":   p.PostExcerpt,
		"status":    p.PostStatus,
		"post_type": p.PostType,
		"date":      p.PostDate,
		"modified":  p.PostModified,
		"url":       urlStr,
		"meta": map[string]any{
			"article_subtitle": cleanMetaStr(sub),
			"reading_minutes":  cleanMetaStr(mins),
		},
	}
}

func (a *API) savePostMetaMap(ctx context.Context, postID int64, raw any) {
	m, ok := raw.(map[string]any)
	if !ok {
		return
	}
	for k, v := range m {
		if k == "" || strings.HasPrefix(k, "_wp_") {
			continue
		}
		_ = a.engine.Repo.UpdatePostMeta(ctx, postID, k, fmt.Sprint(v))
	}
}

func safePostStatus(s string) string {
	switch s {
	case "publish", "draft", "pending", "private", "trash":
		return s
	default:
		return "draft"
	}
}

func cleanMetaStr(v any) string {
	if v == nil {
		return ""
	}
	s := fmt.Sprint(v)
	if s == "<nil>" {
		return ""
	}
	return s
}
