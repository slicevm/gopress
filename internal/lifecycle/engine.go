package lifecycle

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/gopress/gopress/internal/assets"
	"github.com/gopress/gopress/internal/auth"
	"github.com/gopress/gopress/internal/cache"
	"github.com/gopress/gopress/internal/config"
	"github.com/gopress/gopress/internal/content"
	"github.com/gopress/gopress/internal/cron"
	"github.com/gopress/gopress/internal/db"
	"github.com/gopress/gopress/internal/hooks"
	"github.com/gopress/gopress/internal/httpapi"
	"github.com/gopress/gopress/internal/options"
	"github.com/gopress/gopress/internal/phpser"
	"github.com/gopress/gopress/internal/query"
	"github.com/gopress/gopress/internal/rest"
	"github.com/gopress/gopress/internal/rewrite"
	"github.com/gopress/gopress/internal/security"
	"github.com/gopress/gopress/internal/template"
)

// TemplateExecRequest is sent to the SliceVM runtime to render a resolved classic PHP theme template.
type TemplateExecRequest struct {
	TemplateRel string            `json:"template_rel"`
	ThemeSlug   string            `json:"theme_slug"`
	Query       *query.WPQuery    `json:"query"`
	User        *auth.User        `json:"user,omitempty"`
	Options     map[string]string `json:"options"`
	Method      string            `json:"method"`
	URL         string            `json:"url"`
	Headers     map[string]string `json:"headers"`
	Cookies     map[string]string `json:"cookies"`
	GetParams   map[string]string `json:"get"`
	PostParams  map[string]string `json:"post"`
}

// RuntimeBridge is the clean interface between GoPress Core and the SliceVM isolate pool.
type RuntimeBridge interface {
	hooks.ExternalDispatcher
	RenderTemplate(ctx context.Context, req TemplateExecRequest) (string, error)
	InvokeShortcode(ctx context.Context, tag string, atts map[string]string, inner string) (string, error)
	InvokeREST(ctx context.Context, callbackID string, req *rest.Request) (*rest.Response, error)
	InvokeAdminNotices(ctx context.Context) (string, error)
	InvokeAdminPage(ctx context.Context, pageSlug string) (string, error)
	Stats() map[string]any
}

// RequestTrace records the complete execution trace of an HTTP request for the /_gopress/ showcase UI.
type RequestTrace struct {
	Timestamp  time.Time          `json:"timestamp"`
	Method     string             `json:"method"`
	Path       string             `json:"path"`
	Status     int                `json:"status"`
	RouteKind  string             `json:"route_kind"`
	Template   string             `json:"template,omitempty"`
	DurationMs float64            `json:"duration_ms"`
	Hooks      []hooks.TraceEvent `json:"hooks"`
	Queries    []db.QueryTrace    `json:"queries"`
}

// Engine is the complete GoPress WordPress execution engine.
type Engine struct {
	Cfg        *config.Config
	WPDB       *db.WPDB
	BaseHooks  *hooks.Registry
	Options    *options.Store
	Auth       *auth.Service
	Repo       *query.Repo
	Shortcodes *content.ShortcodeRegistry
	Blocks     *content.BlockRegistry
	REST       *rest.Server
	HTTPClient *httpapi.Client
	Mailer     *httpapi.Mailer
	Cache      cache.ObjectCache
	Cron       *cron.Runner
	Runtime    RuntimeBridge

	mu              sync.RWMutex
	activeTheme     string
	themeDir        string
	parentTheme     string
	parentThemeDir  string
	activePlugs     []string
	recentTraces    []RequestTrace
	adminHandler    http.Handler
}

// NewEngine initializes all WordPress Core subsystems and runs the boot-time lifecycle sequence.
func NewEngine(ctx context.Context, cfg *config.Config, wpdb *db.WPDB) (*Engine, error) {
	baseHooks := hooks.New()
	opts := options.NewStore(wpdb, baseHooks)
	if err := opts.LoadAutoload(ctx); err != nil {
		return nil, fmt.Errorf("lifecycle: load autoloaded options: %w", err)
	}

	authSvc := auth.NewService(wpdb, opts, cfg)
	repo := query.NewRepo(wpdb)
	sc := content.NewShortcodeRegistry()
	blk := content.NewBlockRegistry()
	restSrv := rest.NewServer(repo, opts, authSvc, cfg.SiteURL)
	httpClient := httpapi.NewClient(security.OutboundPolicy{
		AllowPrivateNetworks: false,
		AllowAnyPublic:       false, // Default-deny; plugin capability policies expand explicitly
		AllowedHosts:         []string{"*.akismet.com", "api.wordpress.org"},
	})
	mailer := httpapi.NewMailer(cfg.MailHost, cfg.MailPort, cfg.MailFrom)
	objCache := cache.NewMemoryCache(10_000)
	cronRunner := cron.NewRunner(opts, baseHooks)

	e := &Engine{
		Cfg:        cfg,
		WPDB:       wpdb,
		BaseHooks:  baseHooks,
		Options:    opts,
		Auth:       authSvc,
		Repo:       repo,
		Shortcodes: sc,
		Blocks:     blk,
		REST:       restSrv,
		HTTPClient: httpClient,
		Mailer:     mailer,
		Cache:      objCache,
		Cron:       cronRunner,
	}

	e.registerCoreContentFilters()
	e.registerCoreBlocks()
	e.detectThemeAndPlugins(ctx)

	return e, nil
}

// Boot executes the WordPress wp-settings.php startup hooks in exact canonical order.
func (e *Engine) Boot(ctx context.Context) error {
	for _, hookName := range []string{
		"muplugins_loaded",
		"plugins_loaded",
		"sanitize_comment_cookies",
		"setup_theme",
		"after_setup_theme",
	} {
		if err := e.BaseHooks.DoAction(ctx, hookName); err != nil {
			return fmt.Errorf("lifecycle: boot hook %s: %w", hookName, err)
		}
	}
	return nil
}

// SetRuntime attaches the SliceVM execution bridge.
func (e *Engine) SetRuntime(rt RuntimeBridge) {
	e.mu.Lock()
	e.Runtime = rt
	e.mu.Unlock()
	e.BaseHooks.SetDispatcher(rt)
}

// ActiveTheme returns the active theme slug and directory.
func (e *Engine) ActiveTheme() (slug string, dir string) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.activeTheme, e.themeDir
}

// ActivePlugins returns the list of active plugin entry files from wp_options.active_plugins.
func (e *Engine) ActivePlugins() []string {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := make([]string, len(e.activePlugs))
	copy(out, e.activePlugs)
	return out
}

// RecentTraces returns the last N recorded request execution traces.
func (e *Engine) RecentTraces() []RequestTrace {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := make([]RequestTrace, len(e.recentTraces))
	copy(out, e.recentTraces)
	return out
}

func (e *Engine) recordRequestTrace(tr RequestTrace) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.recentTraces = append(e.recentTraces, tr)
	if len(e.recentTraces) > 50 {
		e.recentTraces = e.recentTraces[len(e.recentTraces)-50:]
	}
}

// SetAdminHandler mounts the modular WordPress /wp-admin/ handler.
func (e *Engine) SetAdminHandler(h http.Handler) {
	e.mu.Lock()
	e.adminHandler = h
	e.mu.Unlock()
}

// ReloadSiteState refreshes active theme and active plugin list from wp_options (e.g. after toggling in /wp-admin/).
func (e *Engine) ReloadSiteState(ctx context.Context) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.activePlugs = nil
	e.detectThemeAndPluginsLocked(ctx)
}

func (e *Engine) detectThemeAndPlugins(ctx context.Context) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.detectThemeAndPluginsLocked(ctx)
}

func (e *Engine) findThemeDir(slug string) string {
	if slug == "" {
		return ""
	}
	candidates := []string{
		filepath.Join("themes", slug),
		filepath.Join(e.Cfg.ContentDir, "themes", slug),
		filepath.Join(e.Cfg.ContentDir, "wordpress", "wp-content", "themes", slug),
	}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && st.IsDir() {
			return c
		}
	}
	return ""
}

func (e *Engine) detectThemeAndPluginsLocked(ctx context.Context) {
	stylesheet := e.Options.GetString(ctx, "stylesheet", "")
	parent := e.Options.GetString(ctx, "template", "")
	if stylesheet == "" {
		stylesheet = parent
	}
	if stylesheet == "" {
		stylesheet = "twentytwentyone"
	}
	if parent == "" {
		parent = stylesheet
	}
	e.activeTheme = stylesheet
	e.parentTheme = parent
	e.themeDir = e.findThemeDir(stylesheet)
	e.parentThemeDir = e.findThemeDir(parent)

	rawPlugs, _ := e.Options.Get(ctx, "active_plugins", nil)
	if om, ok := rawPlugs.(*phpser.OrderedMap); ok {
		for _, entry := range om.Entries {
			e.activePlugs = append(e.activePlugs, fmt.Sprint(entry.Value))
		}
	}
}

func (e *Engine) registerCoreContentFilters() {
	// WordPress core default the_content pipeline (exact priority order):
	// do_blocks (9) -> wptexturize (10) -> wpautop (10) -> do_shortcode (11)
	e.BaseHooks.AddFilter("the_content", "do_blocks", 9, func(ctx context.Context, v any, _ ...any) (any, error) {
		return e.Blocks.DoBlocks(ctx, fmt.Sprint(v))
	})
	e.BaseHooks.AddFilter("the_content", "wptexturize", 10, func(_ context.Context, v any, _ ...any) (any, error) {
		return content.WPTexturize(fmt.Sprint(v)), nil
	})
	e.BaseHooks.AddFilter("the_content", "wpautop", 10, func(_ context.Context, v any, _ ...any) (any, error) {
		return content.WPAutop(fmt.Sprint(v)), nil
	})
	e.BaseHooks.AddFilter("the_content", "do_shortcode", 11, func(ctx context.Context, v any, _ ...any) (any, error) {
		return e.Shortcodes.DoShortcode(ctx, fmt.Sprint(v))
	})
	e.BaseHooks.AddFilter("the_title", "wptexturize", 10, func(_ context.Context, v any, _ ...any) (any, error) {
		return content.WPTexturize(fmt.Sprint(v)), nil
	})
}

func (e *Engine) registerCoreBlocks() {
	e.Blocks.Register("core/shortcode", func(ctx context.Context, _ map[string]any, inner string, _ content.Block) (string, error) {
		return e.Shortcodes.DoShortcode(ctx, inner)
	})
	e.Blocks.Register("core/site-title", func(ctx context.Context, _ map[string]any, _ string, _ content.Block) (string, error) {
		name := content.EscHTML(e.Options.GetString(ctx, "blogname", "GoPress"))
		return fmt.Sprintf(`<h1 class="wp-block-site-title"><a href="%s">%s</a></h1>`, content.EscURL(e.Cfg.HomeURL+"/"), name), nil
	})
	e.Blocks.Register("core/site-tagline", func(ctx context.Context, _ map[string]any, _ string, _ content.Block) (string, error) {
		desc := content.EscHTML(e.Options.GetString(ctx, "blogdescription", ""))
		return fmt.Sprintf(`<p class="wp-block-site-tagline">%s</p>`, desc), nil
	})
}

// ServeHTTP executes the full WordPress request lifecycle for every incoming HTTP request.
func (e *Engine) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	ctx := r.Context()

	// Static assets (/wp-content/*, /wp-includes/*) — strictly jailed & never serve .php source!
	if strings.HasPrefix(r.URL.Path, "/wp-content/") || strings.HasPrefix(r.URL.Path, "/wp-includes/") {
		e.serveStaticAsset(w, r)
		return
	}

	// Clone per-request hook registry and enable tracing
	reqHooks := e.BaseHooks.Clone()
	reqHooks.EnableTrace(true)
	reqAssets := assets.NewQueue()

	var qTraces []db.QueryTrace
	var qMu sync.Mutex
	e.WPDB.SetTracer(func(qt db.QueryTrace) {
		qMu.Lock()
		qTraces = append(qTraces, qt)
		qMu.Unlock()
	})
	defer e.WPDB.SetTracer(nil)

	// Authenticate WordPress logged_in cookie if present
	var curUser *auth.User
	if c, err := r.Cookie(e.Auth.LoggedInCookieName()); err == nil && c.Value != "" {
		if u, _, ok := e.Auth.ValidateAuthCookie(ctx, c.Value, "logged_in", time.Now()); ok {
			curUser = u
		}
	}

	// Stage 1: Request Init hooks (init -> widgets_init -> wp_loaded)
	_ = reqHooks.DoAction(ctx, "init")
	_ = reqHooks.DoAction(ctx, "widgets_init")
	_ = reqHooks.DoAction(ctx, "wp_loaded")

	// Stage 2: Parse Request & Route (WP::parse_request)
	match := rewrite.ParseRequest(r.URL.Path, r.URL.Query())
	_ = reqHooks.DoAction(ctx, "parse_request", &match)
	_ = reqHooks.DoAction(ctx, "send_headers")

	statusCapture := &statusWriter{ResponseWriter: w, status: http.StatusOK}
	resolvedTplName := ""

	switch match.Kind {
	case "rest":
		_ = reqHooks.DoAction(ctx, "rest_api_init", e.REST)
		e.REST.ServeREST(ctx, match.RestRoute, statusCapture, r, curUser)

	case "login":
		e.handleLogin(ctx, statusCapture, r)

	case "ajax":
		e.handleAdminAjax(ctx, statusCapture, r, reqHooks, curUser)

	case "admin":
		e.mu.RLock()
		ah := e.adminHandler
		e.mu.RUnlock()
		if ah != nil {
			ah.ServeHTTP(statusCapture, r)
		} else {
			e.handleAdminShell(ctx, statusCapture, r, reqHooks, reqAssets, curUser)
		}

	case "feed":
		e.handleRSSFeed(ctx, statusCapture, r, match.QueryArgs, reqHooks)

	default:
		// Stage 3: Execute Main WP_Query
		wpq, err := e.executeMainQuery(ctx, match.QueryArgs, reqHooks)
		if err != nil {
			http.Error(statusCapture, "Database error: "+err.Error(), http.StatusInternalServerError)
			break
		}
		_ = reqHooks.DoAction(ctx, "wp", wpq)

		// Stage 4: Template Resolution (template_redirect -> template_include)
		_ = reqHooks.DoAction(ctx, "template_redirect")
		if wpq.Is404 {
			statusCapture.WriteHeader(http.StatusNotFound)
		}

		e.mu.RLock()
		themeDir := e.themeDir
		parentDir := e.parentThemeDir
		e.mu.RUnlock()
		resolved := template.Resolve(themeDir, wpq)
		if resolved.Kind == "fallback" && parentDir != "" && parentDir != themeDir {
			resolved = template.Resolve(parentDir, wpq)
		}
		resolvedTplName = resolved.RelPath
		if filteredTpl, err := reqHooks.ApplyFilters(ctx, "template_include", resolved.AbsPath); err == nil {
			if s, ok := filteredTpl.(string); ok && s != "" && s != resolved.AbsPath {
				resolved.AbsPath = s
			}
		}

		// Stage 5: Render Template
		_ = reqHooks.DoAction(ctx, "wp_enqueue_scripts", reqAssets)
		htmlOut, err := e.renderFrontend(ctx, r, wpq, resolved, reqHooks, reqAssets, curUser)
		if err != nil {
			http.Error(statusCapture, "Render error: "+err.Error(), http.StatusInternalServerError)
			break
		}
		// Security DLP: redact any secret keys/salts before sending response bytes
		htmlOut = security.RedactSecrets(htmlOut, e.Cfg.SecretList())
		statusCapture.Header().Set("Content-Type", "text/html; charset=UTF-8")
		_, _ = statusCapture.Write([]byte(htmlOut))
	}

	// Stage 6: Shutdown
	_ = reqHooks.DoAction(ctx, "shutdown")

	qMu.Lock()
	copiedQ := append([]db.QueryTrace{}, qTraces...)
	qMu.Unlock()

	e.recordRequestTrace(RequestTrace{
		Timestamp:  start,
		Method:     r.Method,
		Path:       r.URL.RequestURI(),
		Status:     statusCapture.status,
		RouteKind:  match.Kind,
		Template:   resolvedTplName,
		DurationMs: float64(time.Since(start).Microseconds()) / 1000.0,
		Hooks:      reqHooks.Traces(),
		Queries:    copiedQ,
	})
}

func (e *Engine) executeMainQuery(ctx context.Context, args query.QueryArgs, h *hooks.Registry) (*query.WPQuery, error) {
	wpq, err := e.Repo.Execute(ctx, args, h, true)
	if err != nil {
		return nil, err
	}
	// If top-level slug wasn't found as a page, check if it matches a post (supports /%postname%/ permalinks)
	if wpq.Is404 && args.PageName != "" && args.Name == "" {
		fallback := args
		fallback.Name = args.PageName
		fallback.PageName = ""
		fallback.PostType = []string{"post"}
		if alt, err2 := e.Repo.Execute(ctx, fallback, h, true); err2 == nil && alt.PostCount > 0 {
			return alt, nil
		}
	}
	return wpq, nil
}

func (e *Engine) renderFrontend(
	ctx context.Context,
	r *http.Request,
	wpq *query.WPQuery,
	resolved template.ResolvedTemplate,
	reqHooks *hooks.Registry,
	reqAssets *assets.Queue,
	user *auth.User,
) (string, error) {
	// 1. If SliceVM runtime is attached and a classic PHP template resolved, execute it in SliceVM!
	e.mu.RLock()
	rt := e.Runtime
	themeSlug := e.activeTheme
	e.mu.RUnlock()

	if rt != nil && resolved.Kind == "php" {
		out, err := rt.RenderTemplate(ctx, TemplateExecRequest{
			TemplateRel: resolved.RelPath,
			ThemeSlug:   themeSlug,
			Query:       wpq,
			User:        user,
			Options:     e.Options.Snapshot(),
			Method:      r.Method,
			URL:         r.URL.RequestURI(),
			GetParams:   flattenQuery(r),
		})
		if err == nil && out != "" {
			return out, nil
		}
		if err != nil {
			fmt.Printf("[gopress] RenderTemplate(%s) error: %v\n", resolved.RelPath, err)
		}
	}

	// 2. If Block Theme HTML template resolved, render blocks natively
	if resolved.Kind == "block" && resolved.AbsPath != "" {
		raw, err := os.ReadFile(resolved.AbsPath)
		if err == nil {
			body, err := e.Blocks.DoBlocks(ctx, string(raw))
			if err == nil {
				return e.wrapHTMLDocument(ctx, wpq, body, reqHooks, reqAssets), nil
			}
		}
	}

	// 3. Clean Semantic WordPress Core Fallback Renderer (ensures working pages even before theme transpilation)
	var body strings.Builder
	siteName := content.EscHTML(e.Options.GetString(ctx, "blogname", "GoPress"))
	siteDesc := content.EscHTML(e.Options.GetString(ctx, "blogdescription", ""))

	fmt.Fprintf(&body, `<header id="masthead" class="site-header"><div class="site-branding"><h1 class="site-title"><a href="%s/">%s</a></h1>`,
		content.EscURL(e.Cfg.HomeURL), siteName)
	if siteDesc != "" {
		fmt.Fprintf(&body, `<p class="site-description">%s</p>`, siteDesc)
	}
	body.WriteString(`</div></header><main id="main" class="site-main">`)

	if wpq.Is404 {
		body.WriteString(`<section class="error-404 not-found"><h1>Nothing here</h1><p>It looks like nothing was found at this location.</p></section>`)
	} else {
		for wpq.HavePosts() {
			p := wpq.ThePost()
			titleAny, _ := reqHooks.ApplyFilters(ctx, "the_title", p.PostTitle, p.ID)
			contentAny, _ := reqHooks.ApplyFilters(ctx, "the_content", p.PostContent)
			permalink := e.postPermalink(*p)

			fmt.Fprintf(&body, `<article id="post-%d" class="post type-%s status-%s">`, p.ID, content.EscAttr(p.PostType), content.EscAttr(p.PostStatus))
			fmt.Fprintf(&body, `<header class="entry-header"><h2 class="entry-title"><a href="%s">%s</a></h2></header>`,
				content.EscURL(permalink), fmt.Sprint(titleAny))
			fmt.Fprintf(&body, `<div class="entry-content">%s</div>`, fmt.Sprint(contentAny))
			body.WriteString(`</article>`)
		}
	}
	body.WriteString(`</main><footer id="colophon" class="site-footer"><div class="site-info">Powered by GoPress (WordPress-Compatible Go + SliceVM)</div></footer>`)

	return e.wrapHTMLDocument(ctx, wpq, body.String(), reqHooks, reqAssets), nil
}

func (e *Engine) wrapHTMLDocument(ctx context.Context, wpq *query.WPQuery, body string, reqHooks *hooks.Registry, reqAssets *assets.Queue) string {
	siteName := content.EscHTML(e.Options.GetString(ctx, "blogname", "GoPress"))
	docTitle := siteName
	if cur := wpq.CurrentPost(); cur != nil && (wpq.IsSingle || wpq.IsPage) {
		docTitle = content.EscHTML(cur.PostTitle) + " &#8211; " + siteName
	}

	var headExtra strings.Builder
	headExtra.WriteString(reqAssets.RenderStyles())
	headExtra.WriteString(reqAssets.RenderScripts(false))
	if filteredHead, err := reqHooks.ApplyFilters(ctx, "gopress_wp_head_buffer", ""); err == nil && filteredHead != nil {
		headExtra.WriteString(fmt.Sprint(filteredHead))
	}
	_ = reqHooks.DoAction(ctx, "wp_head")

	var footExtra strings.Builder
	footExtra.WriteString(reqAssets.RenderScripts(true))
	_ = reqHooks.DoAction(ctx, "wp_footer")

	return fmt.Sprintf(`<!doctype html>
<html lang="en-US">
<head>
<meta charset="UTF-8" />
<meta name="viewport" content="width=device-width, initial-scale=1" />
<title>%s</title>
%s
</head>
<body class="gopress">
%s
%s
</body>
</html>`, docTitle, headExtra.String(), body, footExtra.String())
}

func (e *Engine) postPermalink(p query.Post) string {
	if p.PostType == "post" && len(p.PostDate) >= 7 {
		return fmt.Sprintf("%s/%s/%s/%s/", e.Cfg.HomeURL, p.PostDate[0:4], p.PostDate[5:7], p.PostName)
	}
	return fmt.Sprintf("%s/%s/", e.Cfg.HomeURL, p.PostName)
}

func (e *Engine) handleRSSFeed(ctx context.Context, w http.ResponseWriter, _ *http.Request, args query.QueryArgs, h *hooks.Registry) {
	wpq, err := e.Repo.Execute(ctx, args, h, true)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/rss+xml; charset=UTF-8")
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?><rss version="2.0"><channel>`)
	fmt.Fprintf(&b, "<title>%s</title><link>%s</link><description>%s</description>",
		content.EscHTML(e.Options.GetString(ctx, "blogname", "GoPress")),
		content.EscHTML(e.Cfg.HomeURL),
		content.EscHTML(e.Options.GetString(ctx, "blogdescription", "")))
	for _, p := range wpq.Posts {
		fmt.Fprintf(&b, "<item><title>%s</title><link>%s</link><guid>%s</guid><description><![CDATA[%s]]></description></item>",
			content.EscHTML(p.PostTitle), content.EscHTML(e.postPermalink(p)), content.EscHTML(p.GUID), p.PostExcerpt)
	}
	b.WriteString(`</channel></rss>`)
	_, _ = w.Write([]byte(b.String()))
}

func (e *Engine) handleLogin(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("action") == "logout" {
		http.SetCookie(w, &http.Cookie{
			Name:     e.Auth.LoggedInCookieName(),
			Value:    "",
			Path:     "/",
			HttpOnly: true,
			MaxAge:   -1,
		})
		http.Redirect(w, r, "/wp-login.php?loggedout=true", http.StatusFound)
		return
	}
	errMsg := ""
	if r.Method == http.MethodPost {
		_ = r.ParseForm()
		userLogin := r.FormValue("log")
		userPass := r.FormValue("pwd")
		u, err := e.Auth.GetUserByLogin(ctx, userLogin)
		if err == nil && u != nil && auth.CheckPassword(userPass, u.PasswordHash) {
			exp := time.Now().Add(48 * time.Hour).Unix()
			cookieVal := e.Auth.GenerateAuthCookie(u, exp, "gopress_sess", "logged_in")
			http.SetCookie(w, &http.Cookie{
				Name:     e.Auth.LoggedInCookieName(),
				Value:    cookieVal,
				Path:     "/",
				HttpOnly: true,
				SameSite: http.SameSiteLaxMode,
				Expires:  time.Unix(exp, 0),
			})
			http.Redirect(w, r, "/wp-admin/", http.StatusFound)
			return
		}
		errMsg = `<div class="login-error"><strong>Error:</strong> Invalid username or password.</div>`
		w.WriteHeader(http.StatusUnauthorized)
	}
	siteName := content.EscHTML(e.Options.GetString(ctx, "blogname", "GoPress"))
	w.Header().Set("Content-Type", "text/html; charset=UTF-8")
	fmt.Fprintf(w, `<!doctype html><html lang="en-US"><head><meta charset="UTF-8"/><meta name="viewport" content="width=device-width, initial-scale=1"/><title>Log In &lsaquo; %s &#8212; GoPress</title><style>
body{margin:0;background:#f0f0f1;color:#3c434a;font-family:-apple-system,BlinkMacSystemFont,"Segoe UI",Roboto,sans-serif;display:flex;align-items:center;justify-content:center;min-height:100vh}
.login-box{width:320px}
.login-logo{text-align:center;margin-bottom:18px;font-size:22px;font-weight:600;color:#1d2327}
.login-logo span{display:inline-block;padding:4px 10px;border-radius:6px;background:#2271b1;color:#fff;font-size:12px;margin-left:6px;vertical-align:2px}
form{background:#fff;border:1px solid #c3c4c7;padding:24px;box-shadow:0 1px 3px rgba(0,0,0,.04)}
label{display:block;font-size:14px;margin-bottom:14px}
input[type=text],input[type=password]{width:100%%;box-sizing:border-box;padding:8px 10px;margin-top:4px;border:1px solid #8c8f94;border-radius:4px;font-size:15px}
button{width:100%%;padding:9px;background:#2271b1;color:#fff;border:none;border-radius:3px;font-size:14px;font-weight:600;cursor:pointer}
button:hover{background:#135e96}
.login-error{background:#fff;border-left:4px solid #d63638;padding:10px 12px;margin-bottom:14px;font-size:13px}
.login-hint{text-align:center;font-size:12px;color:#646970;margin-top:14px}
</style></head><body><div class="login-box"><div class="login-logo">%s <span>GoPress</span></div>%s<form method="post" action="/wp-login.php"><label>Username or Email Address<input type="text" name="log" value="admin" required /></label><label>Password<input type="password" name="pwd" placeholder="gopress_admin_pass" required /></label><button type="submit">Log In</button></form><p class="login-hint"><a href="/">&larr; Go to %s</a> &middot; <a href="/_gopress/">Inspector</a></p></div></body></html>`,
		siteName, siteName, errMsg, siteName)
}

func (e *Engine) handleAdminAjax(ctx context.Context, w http.ResponseWriter, r *http.Request, reqHooks *hooks.Registry, user *auth.User) {
	_ = r.ParseForm()
	action := r.FormValue("action")
	if action == "" {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte("0"))
		return
	}
	hookTag := "wp_ajax_nopriv_" + action
	if user != nil {
		hookTag = "wp_ajax_" + action
	}
	if !reqHooks.HasFilter(hookTag) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte("0"))
		return
	}
	res, err := reqHooks.ApplyFilters(ctx, hookTag, "", r.Form)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	_, _ = w.Write([]byte(fmt.Sprint(res)))
}

func (e *Engine) handleAdminShell(ctx context.Context, w http.ResponseWriter, r *http.Request, reqHooks *hooks.Registry, _ *assets.Queue, user *auth.User) {
	if user == nil {
		http.Redirect(w, r, "/wp-login.php", http.StatusFound)
		return
	}
	_ = reqHooks.DoAction(ctx, "admin_init")
	notices := ""
	e.mu.RLock()
	rt := e.Runtime
	e.mu.RUnlock()
	if rt != nil {
		if n, err := rt.InvokeAdminNotices(ctx); err == nil {
			notices = n
		}
	}
	_ = reqHooks.DoAction(ctx, "admin_notices")
	w.Header().Set("Content-Type", "text/html; charset=UTF-8")
	fmt.Fprintf(w, `<!doctype html><html><head><title>Dashboard &lsaquo; GoPress</title></head><body><h1>GoPress Admin</h1><div class="admin-notices">%s</div><p>Logged in as %s</p><p>Active theme: %s | Active plugins: %s</p></body></html>`,
		notices, content.EscHTML(user.DisplayName), content.EscHTML(e.activeTheme), content.EscHTML(strings.Join(e.activePlugs, ", ")))
}

func (e *Engine) serveStaticAsset(w http.ResponseWriter, r *http.Request) {
	// Security: NEVER expose PHP source code or dotfiles over static asset handler!
	lower := strings.ToLower(r.URL.Path)
	if strings.HasSuffix(lower, ".php") || strings.HasSuffix(lower, ".phtml") || strings.Contains(lower, "/.") {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}

	rel := strings.TrimPrefix(r.URL.Path, "/")
	roots := []string{
		".",
		filepath.Join(e.Cfg.ContentDir, "wordpress"),
		e.Cfg.ContentDir,
	}
	// Also map /wp-content/themes/... and /wp-content/plugins/... directly to reference/themes & reference/plugins
	relAlt := strings.TrimPrefix(rel, "wp-content/")
	for _, root := range roots {
		for _, candidate := range []string{rel, relAlt} {
			abs, err := security.SafeJoin(root, candidate)
			if err != nil {
				continue
			}
			if st, err := os.Stat(abs); err == nil && !st.IsDir() {
				http.ServeFile(w, r, abs)
				return
			}
		}
	}
	http.NotFound(w, r)
}

func flattenQuery(r *http.Request) map[string]string {
	out := make(map[string]string)
	for k, vals := range r.URL.Query() {
		if len(vals) > 0 {
			out[k] = vals[0]
		}
	}
	return out
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (sw *statusWriter) WriteHeader(code int) {
	sw.status = code
	sw.ResponseWriter.WriteHeader(code)
}

// MarshalJSON helper ensures RequestTrace serializes cleanly.
func (rt RequestTrace) MarshalJSONBytes() ([]byte, error) {
	return json.Marshal(rt)
}
