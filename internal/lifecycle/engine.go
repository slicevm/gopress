package lifecycle

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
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
	"github.com/gopress/gopress/internal/i18n"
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
	PageCache  *cache.PageCache
	MemoCache  *cache.MemoCache
	Versions   VersionVector
	Cron       *cron.Runner
	Rewrite    *rewrite.Router
	I18n       *i18n.Manager
	Runtime    RuntimeBridge

	mu                 sync.RWMutex
	inFlightReqs       atomic.Int32
	activeTheme        string
	themeDir           string
	parentTheme        string
	parentThemeDir     string
	activePlugs        []string
	recentTraces       []RequestTrace
	adminHandler       http.Handler
	registeredSettings map[string]map[string]bool // option_group -> set(option_name)
	themeSupports      map[string]bool            // cross-sandbox add_theme_support() registry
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
	var objCache cache.ObjectCache
	if cfg.CacheURL != "" {
		rc, err := cache.NewRESPCache(cache.RESPConfig{
			URL:       cfg.CacheURL,
			KeyPrefix: cfg.CachePrefix,
		})
		if err != nil {
			log.Printf("[gopress:cache] WARNING: Valkey/Redis (%s) unavailable (%v) — falling back to Go LRU memory cache", cfg.CacheURL, err)
			objCache = cache.NewMemoryCache(10_000)
		} else {
			log.Printf("[gopress:cache] Connected to RESP Object Cache: %s", rc.Stats().Backend)
			objCache = rc
		}
	} else {
		objCache = cache.NewMemoryCache(10_000)
	}
	pageCache := cache.NewPageCache(objCache, cfg.PageCacheTTL)
	memoCache := cache.NewMemoCache(objCache, cfg.MemoCacheEnabled, cfg.MemoCacheTTL, cfg.MemoCacheMaxMB)
	cronRunner := cron.NewRunner(opts, baseHooks)
	rewriteRouter := rewrite.NewRouter(
		opts.GetString(ctx, "permalink_structure", "/%year%/%monthnum%/%postname%/"),
		opts.GetString(ctx, "category_base", ""),
		opts.GetString(ctx, "tag_base", ""),
	)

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
		PageCache:  pageCache,
		MemoCache:  memoCache,
		Cron:       cronRunner,
		Rewrite:    rewriteRouter,
		I18n:       i18n.NewManager(),
		registeredSettings: map[string]map[string]bool{
			"general":    {"blogname": true, "blogdescription": true, "admin_email": true, "users_can_register": true, "default_role": true, "timezone_string": true, "date_format": true, "time_format": true, "start_of_week": true},
			"reading":    {"posts_per_page": true, "posts_per_rss": true, "rss_use_excerpt": true, "show_on_front": true, "page_on_front": true, "page_for_posts": true, "blog_public": true},
			"discussion": {"default_comment_status": true, "default_ping_status": true, "comment_moderation": true, "comment_registration": true},
			"permalink":  {"permalink_structure": true, "category_base": true, "tag_base": true},
		},
	}

	// Universal cache invalidation: every post/meta/term/comment mutation automatically advances
	// the multi-domain VersionVector so MemoCache and PageCache invalidate in O(1) with zero staleness.
	repo.SetOnMutate(func(domain string) {
		switch domain {
		case "posts":
			e.Versions.BumpPosts()
		case "terms":
			e.Versions.BumpTerms()
		case "comments":
			e.Versions.BumpPosts()
		case "users":
			e.Versions.BumpUsers()
		default:
			e.Versions.BumpMutation()
		}
	})
	pageCache.SetVersionFunc(e.MemoVersionStamp)

	// Auto-purge edge page cache whenever core site options change
	for _, opt := range []string{"blogname", "blogdescription", "stylesheet", "template", "active_plugins", "posts_per_page"} {
		baseHooks.AddAction("update_option_"+opt, "core:cache", 10, func(_ context.Context, _ ...any) error {
			e.PurgePageCache()
			return nil
		})
	}
	// Auto-recompile WP_Rewrite whenever permalink_structure, category_base, or tag_base changes
	for _, opt := range []string{"permalink_structure", "category_base", "tag_base"} {
		baseHooks.AddAction("update_option_"+opt, "core:rewrite", 10, func(hookCtx context.Context, _ ...any) error {
			e.Rewrite.SetConfig(
				e.Options.GetString(hookCtx, "permalink_structure", "/%year%/%monthnum%/%postname%/"),
				e.Options.GetString(hookCtx, "category_base", ""),
				e.Options.GetString(hookCtx, "tag_base", ""),
			)
			e.PurgePageCache()
			return nil
		})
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

// PurgePageCache invalidates all cached anonymous pages, REST fragments, and memoized pure outputs.
func (e *Engine) PurgePageCache() {
	e.Versions.BumpMutation()
	if e.PageCache != nil {
		e.PageCache.PurgeAll()
	}
	if e.MemoCache != nil {
		e.MemoCache.PurgeAll()
	}
}

// ReloadSiteState refreshes active theme and active plugin list from wp_options (e.g. after toggling in /wp-admin/).
func (e *Engine) ReloadSiteState(ctx context.Context) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.activePlugs = nil
	e.detectThemeAndPluginsLocked(ctx)
}

// RegisterSetting records an allowed (option_group, option_name) pair registered via WordPress's register_setting().
func (e *Engine) RegisterSetting(group, optionName string) {
	if group == "" || optionName == "" {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.registeredSettings == nil {
		e.registeredSettings = make(map[string]map[string]bool)
	}
	if e.registeredSettings[group] == nil {
		e.registeredSettings[group] = make(map[string]bool)
	}
	e.registeredSettings[group][optionName] = true
}

// UnregisterSetting removes an option from a registered setting group.
func (e *Engine) UnregisterSetting(group, optionName string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if m := e.registeredSettings[group]; m != nil {
		delete(m, optionName)
	}
}

// AllowedOptionsForGroup returns the allowlisted option names registered under option_group.
func (e *Engine) AllowedOptionsForGroup(group string) []string {
	e.mu.RLock()
	defer e.mu.RUnlock()
	m := e.registeredSettings[group]
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// FirePluginActivationHook invokes WordPress's activate_{plugin} / deactivate_{plugin} lifecycle actions.
func (e *Engine) FirePluginActivationHook(ctx context.Context, pluginFile string, activate bool) {
	if pluginFile == "" || e.BaseHooks == nil {
		return
	}
	if activate {
		_ = e.BaseHooks.DoAction(ctx, "activate_"+pluginFile)
		_ = e.BaseHooks.DoAction(ctx, "activated_plugin", pluginFile, false)
	} else {
		_ = e.BaseHooks.DoAction(ctx, "deactivate_"+pluginFile)
		_ = e.BaseHooks.DoAction(ctx, "deactivated_plugin", pluginFile, false)
	}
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
		s := fmt.Sprint(v)
		if strings.Contains(s, "wp-block-") || strings.Contains(s, "<!-- wp:") {
			return s, nil
		}
		return content.WPAutop(s), nil
	})
	e.BaseHooks.AddFilter("the_content", "do_shortcode", 11, func(ctx context.Context, v any, _ ...any) (any, error) {
		return e.Shortcodes.DoShortcode(ctx, fmt.Sprint(v))
	})
	e.BaseHooks.AddFilter("the_title", "wptexturize", 10, func(_ context.Context, v any, _ ...any) (any, error) {
		return content.WPTexturize(fmt.Sprint(v)), nil
	})
}

// InFlightRequests returns the number of active dynamic HTTP requests currently executing.
func (e *Engine) InFlightRequests() int32 {
	return e.inFlightReqs.Load()
}

// AddThemeSupport records a feature registered via add_theme_support() so isolated plugin sandboxes
// can accurately query current_theme_supports() (e.g. 'woocommerce', 'post-thumbnails').
func (e *Engine) AddThemeSupport(feature string) {
	if feature == "" {
		return
	}
	e.mu.Lock()
	if e.themeSupports == nil {
		e.themeSupports = make(map[string]bool)
	}
	e.themeSupports[feature] = true
	e.mu.Unlock()
}

// ThemeSupports returns all features registered by the active theme via add_theme_support().
func (e *Engine) ThemeSupports() []string {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if len(e.themeSupports) == 0 {
		return nil
	}
	out := make([]string, 0, len(e.themeSupports))
	for k := range e.themeSupports {
		out = append(out, k)
	}
	return out
}

// IsBlockTheme mirrors WordPress Core wp_is_block_theme(), returning true when the active
// theme (or its parent) provides an FSE block template canvas (templates/index.html).
func (e *Engine) IsBlockTheme() bool {
	e.mu.RLock()
	dirs := []string{e.themeDir}
	if e.parentThemeDir != "" && e.parentThemeDir != e.themeDir {
		dirs = append(dirs, e.parentThemeDir)
	}
	e.mu.RUnlock()
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		for _, sub := range []string{"templates", "block-templates"} {
			if st, err := os.Stat(filepath.Join(dir, sub, "index.html")); err == nil && !st.IsDir() {
				return true
			}
		}
	}
	return false
}

// LocateBlockTemplate mirrors WordPress Core locate_block_template(), resolving the first
// existing FSE .html block template matching the provided PHP/slug candidate hierarchy.
func (e *Engine) LocateBlockTemplate(candidates []string) string {
	e.mu.RLock()
	dirs := []string{e.themeDir}
	if e.parentThemeDir != "" && e.parentThemeDir != e.themeDir {
		dirs = append(dirs, e.parentThemeDir)
	}
	e.mu.RUnlock()
	for _, raw := range candidates {
		slug := strings.TrimSpace(raw)
		if slug == "" {
			continue
		}
		slug = strings.TrimPrefix(strings.ReplaceAll(slug, `\`, "/"), "/")
		slug = filepath.Base(slug)
		slug = strings.TrimSuffix(slug, ".php")
		slug = strings.TrimSuffix(slug, ".html")
		if slug == "" || slug == "." || strings.Contains(slug, "..") {
			continue
		}
		for _, dir := range dirs {
			if dir == "" {
				continue
			}
			for _, sub := range []string{"templates", "block-templates"} {
				cand := filepath.Join(dir, sub, slug+".html")
				if st, err := os.Stat(cand); err == nil && !st.IsDir() {
					return cand
				}
			}
		}
	}
	return ""
}

// ServeHTTP executes the full WordPress request lifecycle for every incoming HTTP request.
func (e *Engine) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	ctx := r.Context()

	// Static assets (/wp-content/*, /wp-includes/*, /wp-admin/{js,css,images}/*) — strictly jailed & never serve .php source!
	if strings.HasPrefix(r.URL.Path, "/wp-content/") ||
		strings.HasPrefix(r.URL.Path, "/wp-includes/") ||
		strings.HasPrefix(r.URL.Path, "/wp-admin/js/") ||
		strings.HasPrefix(r.URL.Path, "/wp-admin/css/") ||
		strings.HasPrefix(r.URL.Path, "/wp-admin/images/") {
		e.serveStaticAsset(w, r)
		return
	}

	e.inFlightReqs.Add(1)
	defer e.inFlightReqs.Add(-1)

	// Clone per-request hook registry and enable tracing
	reqHooks := e.BaseHooks.Clone()
	reqHooks.EnableTrace(true)
	reqAssets := assets.NewQueue()
	siteBase := strings.TrimRight(e.Cfg.SiteURL, "/")
	reqAssets.RegisterDefaultWordPressAssets(siteBase)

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

	// Build live RequestContext so every isolated plugin/theme sandbox sees the real URL, query, POST, headers, cookies, and redirect channel.
	rc := NewRequestContext(r.Method, r.URL.RequestURI())
	defer e.WPDB.RollbackTxScope(rc.ID)
	defer func() {
		e.mu.RLock()
		rt := e.Runtime
		e.mu.RUnlock()
		if rel, ok := rt.(interface{ ReleaseRequest(string) }); ok {
			rel.ReleaseRequest(rc.ID)
		}
	}()
	rc.Headers = flattenHeaders(r)
	rc.Cookies = flattenCookies(r)
	rc.GetParams = flattenQuery(r)
	if (r.Method == http.MethodPost || r.Method == http.MethodPut || r.Method == http.MethodPatch) &&
		!strings.HasPrefix(r.URL.Path, "/wp-json/") {
		ct := strings.ToLower(r.Header.Get("Content-Type"))
		if strings.Contains(ct, "application/x-www-form-urlencoded") {
			_ = r.ParseForm()
			rc.PostParams = flattenPostForm(r)
		} else if strings.Contains(ct, "multipart/form-data") {
			if err := r.ParseMultipartForm(16 << 20); err == nil && r.MultipartForm != nil {
				postMap := make(map[string]string, len(r.MultipartForm.Value))
				for k, vals := range r.MultipartForm.Value {
					if len(vals) > 0 {
						postMap[k] = vals[0]
					}
				}
				rc.PostParams = postMap
			}
		} else if r.Body != nil {
			if rawBytes, err := io.ReadAll(io.LimitReader(r.Body, 4<<20)); err == nil {
				rc.RawBody = string(rawBytes)
				r.Body = io.NopCloser(bytes.NewReader(rawBytes))
			}
		}
	}
	rc.User = curUser
	rc.Assets = reqAssets
	ctx = WithRequestContext(ctx, rc)

	// Stage 1: Parse Request & Route (WP::parse_request + WP_Rewrite)
	match := e.Rewrite.ParseRequest(r.URL.Path, r.URL.Query())
	if match.Kind == "ajax" {
		rc.IsAjax = true
	}

	// Layer 1A Pre-Hook Full-Page MemoCache Fast-Path:
	// For verified-pure frontend pages (anonymous OR logged-in with per-user nonce re-hydration),
	// serve directly in <1ms without dispatching 34 sandbox init/template_redirect/shutdown RPCs.
	// Keyed by MemoVersionStamp() so ANY DB, option, post, term, comment, plugin, theme, or upload
	// mutation invalidates instantly in O(1).
	var preHookKey string
	var preHookVerBefore string
	var preHookPS *PurityScope
	if match.Kind == "front" {
		if cachedFront, pk, hit := e.lookupPreHookFrontRender(r, curUser); hit {
			for _, h := range cachedFront.Headers {
				w.Header().Set(h.Name, h.Value)
			}
			if cachedFront.ContentType != "" {
				w.Header().Set("Content-Type", cachedFront.ContentType)
			} else if w.Header().Get("Content-Type") == "" {
				w.Header().Set("Content-Type", "text/html; charset=UTF-8")
			}
			if curUser != nil {
				w.Header().Set("Cache-Control", "private, no-cache, must-revalidate")
			}
			w.Header().Set("X-GoPress-Memo", "HIT")
			_, _ = w.Write([]byte(cachedFront.HTML))
			e.recordRequestTrace(RequestTrace{
				Timestamp:  start,
				Method:     r.Method,
				Path:       r.URL.RequestURI(),
				Status:     http.StatusOK,
				RouteKind:  "front:memo-hit",
				DurationMs: float64(time.Since(start).Microseconds()) / 1000.0,
			})
			return
		} else if pk != "" {
			preHookKey = pk
			preHookVerBefore = e.MemoVersionStamp()
			preHookPS = rc.PushPurityScope()
		}
	}

	// Stage 2: Request Init hooks (canonical WordPress order on front and feed requests).
	// Fast-path REST (/wp-json/*), AJAX (/wp-admin/admin-ajax.php), and /wp-admin/* screens:
	// REST and AJAX handlers initialize ONLY their owning plugin sandbox on demand (eliminating
	// cross-plugin lock contention under parallel editor/SPA requests), while admin screens run
	// their own full WP_ADMIN lifecycle inside the owning sandbox.
	skipFrontLifecycle := match.Kind == "rest" || match.Kind == "ajax" || match.Kind == "admin"
	if !skipFrontLifecycle && (match.Kind == "front" || match.Kind == "feed") {
		rc.RecordAction("init")
		_ = reqHooks.DoAction(ctx, "init")
		if redir := rc.Redirect(); redir != nil {
			rc.FlushHeaders(w)
			writeRedirectResponse(w, redir)
			_ = reqHooks.DoAction(ctx, "shutdown")
			e.recordRequestTrace(RequestTrace{
				Timestamp:  start,
				Method:     r.Method,
				Path:       r.URL.RequestURI(),
				Status:     redir.Status,
				RouteKind:  "redirect",
				DurationMs: float64(time.Since(start).Microseconds()) / 1000.0,
				Hooks:      reqHooks.Traces(),
			})
			return
		}
		if exited, out := rc.EarlyExit(); exited {
			rc.FlushHeaders(w)
			if w.Header().Get("Content-Type") == "" {
				w.Header().Set("Content-Type", "text/html; charset=UTF-8")
			}
			w.WriteHeader(rc.StatusCode())
			_, _ = w.Write([]byte(security.RedactSecrets(out, e.Cfg.SecretList())))
			_ = reqHooks.DoAction(ctx, "shutdown")
			return
		}
	}
	if !skipFrontLifecycle {
		rc.RecordAction("widgets_init")
		_ = reqHooks.DoAction(ctx, "widgets_init")
		rc.RecordAction("wp_loaded")
		_ = reqHooks.DoAction(ctx, "wp_loaded")
		rc.RecordAction("parse_request")
		_ = reqHooks.DoAction(ctx, "parse_request", &match)
		rc.RecordAction("send_headers")
		_ = reqHooks.DoAction(ctx, "send_headers")
	}

	statusCapture := &statusWriter{ResponseWriter: w, status: http.StatusOK}
	resolvedTplName := ""

	switch match.Kind {
	case "rest":
		e.serveMemoizedREST(ctx, match.RestRoute, statusCapture, r, reqHooks, curUser)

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
		rc.SetQuery(wpq)
		rc.RecordAction("wp")
		_ = reqHooks.DoAction(ctx, "wp", wpq)

		// Stage 4: Template Resolution (template_redirect -> template_include)
		rc.RecordAction("template_redirect")
		_ = reqHooks.DoAction(ctx, "template_redirect")
		if redir := rc.Redirect(); redir != nil {
			rc.FlushHeaders(statusCapture)
			writeRedirectResponse(statusCapture, redir)
			break
		}
		if exited, out := rc.EarlyExit(); exited {
			rc.FlushHeaders(statusCapture)
			if statusCapture.Header().Get("Content-Type") == "" {
				statusCapture.Header().Set("Content-Type", "text/html; charset=UTF-8")
			}
			statusCapture.WriteHeader(rc.StatusCode())
			_, _ = statusCapture.Write([]byte(security.RedactSecrets(out, e.Cfg.SecretList())))
			break
		}
		if wpq.Is404 {
			rc.FlushHeaders(statusCapture)
			statusCapture.WriteHeader(http.StatusNotFound)
		}

		// Layer 1A: Purity-tracked full frontend render memoization (captures the_content + wp_head + wp_footer
		// + late inline configs together so MISS and HIT produce byte-for-byte identical HTML & assets!).
		if cachedFront, frontKey, hit := e.lookupCachedFrontRender(r, wpq, curUser); hit {
			if preHookPS != nil {
				preHookPS = rc.PopPurityScope()
				if preHookKey != "" && preHookVerBefore == e.MemoVersionStamp() && preHookPS != nil && preHookPS.IsPureExceptNonces() {
					_ = e.storeCachedFrontRender(preHookKey, cachedFront.HTML, cachedFront.ContentType, cachedFront.Headers, preHookPS)
				}
			}
			for _, h := range cachedFront.Headers {
				statusCapture.Header().Set(h.Name, h.Value)
			}
			if cachedFront.ContentType != "" {
				statusCapture.Header().Set("Content-Type", cachedFront.ContentType)
			} else if statusCapture.Header().Get("Content-Type") == "" {
				statusCapture.Header().Set("Content-Type", "text/html; charset=UTF-8")
			}
			if curUser != nil && statusCapture.Header().Get("Cache-Control") == "" {
				statusCapture.Header().Set("Cache-Control", "private, no-cache, must-revalidate")
			}
			statusCapture.Header().Set("X-GoPress-Memo", "HIT")
			_, _ = statusCapture.Write([]byte(cachedFront.HTML))
			break
		} else {
			var frontPS *PurityScope
			if frontKey != "" {
				frontPS = rc.PushPurityScope()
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
					norm := strings.ReplaceAll(s, `\`, "/")
					if idx := strings.Index(norm, "plugins/"); idx >= 0 {
						resolved.RelPath = norm[idx:]
						resolved.Kind = "php"
						resolvedTplName = resolved.RelPath
					} else if idx := strings.Index(norm, "themes/"); idx >= 0 {
						parts := strings.SplitN(norm[idx+len("themes/"):], "/", 2)
						if len(parts) == 2 {
							resolved.RelPath = parts[1]
							if strings.HasSuffix(strings.ToLower(parts[1]), ".html") {
								resolved.Kind = "block"
							} else {
								resolved.Kind = "php"
							}
							resolvedTplName = resolved.RelPath
						}
					}
				}
			}

			// Stage 5: Render Template
			// WordPress Core template-canvas.php order: for FSE block themes, blocks/shortcodes render FIRST
			// so block-enqueued styles precede theme wp_enqueue_scripts (preserving theme CSS cascade priority).
			if resolved.Kind == "php" {
				rc.RecordAction("wp_enqueue_scripts")
				rc.RecordAction("wp_enqueue_scripts")
				_ = reqHooks.DoAction(ctx, "wp_enqueue_scripts", reqAssets)
				// Pre-evaluate external `the_content` filters (e.g. page builders) directly from Go on singular
				// views so theme templates avoid nested synchronous RPC timeouts and late-enqueued assets
				// (inline configs, widget CSS) are already queued before wp_head()/wp_footer() print.
				if wpq.IsSingular && len(wpq.Posts) == 1 && reqHooks.HasExternalFilter("the_content") {
					if filtered, err := reqHooks.ApplyFilters(ctx, "the_content", wpq.Posts[0].PostContent); err == nil {
						if s, ok := filtered.(string); ok {
							rc.SetPreRenderedContent(wpq.Posts[0].ID, s)
						}
					}
				}
				// When rendering a plugin-owned template via template_include (e.g. WooCommerce archive-product.php),
				// pre-collect plugin body_class filters before entering the plugin sandbox so delegated theme
				// headers (get_header()) still receive plugin body classes without re-entrant deadlocks.
				if strings.HasPrefix(resolved.RelPath, "plugins/") && reqHooks.HasExternalFilter("body_class") {
					if bc, err := reqHooks.ApplyFilters(ctx, "body_class", []any{}); err == nil {
						var clsList []string
						switch v := bc.(type) {
						case []any:
							for _, item := range v {
								if s := strings.TrimSpace(fmt.Sprint(item)); s != "" {
									clsList = append(clsList, s)
								}
							}
						case []string:
							clsList = v
						}
						if len(clsList) > 0 {
							rc.SetExtraBodyClasses(clsList)
						}
					}
				}
			}
			htmlOut, err := e.renderFrontend(ctx, r, wpq, resolved, reqHooks, reqAssets, curUser)
			if frontKey != "" {
				frontPS = rc.PopPurityScope()
			}
			if preHookPS != nil {
				preHookPS = rc.PopPurityScope()
			}
			if err != nil {
				http.Error(statusCapture, "Render error: "+err.Error(), http.StatusInternalServerError)
				break
			}
			// Security DLP: redact any secret keys/salts before storing or sending response bytes
			htmlOut = security.RedactSecrets(htmlOut, e.Cfg.SecretList())
			rc.FlushHeaders(statusCapture)
			if statusCapture.Header().Get("Content-Type") == "" {
				statusCapture.Header().Set("Content-Type", "text/html; charset=UTF-8")
			}
			if curUser != nil && statusCapture.Header().Get("Cache-Control") == "" {
				statusCapture.Header().Set("Cache-Control", "private, no-cache, must-revalidate")
			}
			if st := rc.StatusCode(); st != http.StatusOK && !wpq.Is404 {
				statusCapture.WriteHeader(st)
			} else if !wpq.Is404 && rc.Redirect() == nil {
				ct := statusCapture.Header().Get("Content-Type")
				respHdrs := rc.ResponseHeadersSnapshot()
				memoHdr := ""
				if preHookKey != "" && preHookPS != nil && preHookVerBefore == e.MemoVersionStamp() && preHookPS.IsPureExceptNonces() {
					memoHdr = e.storeCachedFrontRender(preHookKey, htmlOut, ct, respHdrs, preHookPS)
				}
				if frontKey != "" {
					fHdr := e.storeCachedFrontRender(frontKey, htmlOut, ct, respHdrs, frontPS)
					if memoHdr == "" {
						memoHdr = fHdr
					}
				}
				if memoHdr != "" {
					statusCapture.Header().Set("X-GoPress-Memo", memoHdr)
				}
			}
			_, _ = statusCapture.Write([]byte(htmlOut))
		}
	}

	// Stage 6: Shutdown
	if !skipFrontLifecycle {
		_ = reqHooks.DoAction(ctx, "shutdown")
	}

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
	// WordPress Reading Settings: Static Front Page (show_on_front = 'page' + page_on_front > 0)
	isRootHome := args.PageName == "" && args.Name == "" && args.P == 0 && args.PageID == 0 &&
		args.CategoryName == "" && args.Tag == "" && args.AuthorName == "" && args.Search == "" &&
		args.Year == 0 && args.MonthNum == 0 && args.Day == 0 && len(args.PostType) == 0 && len(args.TaxQuery) == 0
	if isRootHome && e.Options.GetString(ctx, "show_on_front", "posts") == "page" {
		var frontID int64
		_, _ = fmt.Sscan(strings.TrimSpace(e.Options.GetString(ctx, "page_on_front", "0")), &frontID)
		if frontID > 0 {
			frontArgs := args
			frontArgs.PageID = frontID
			frontArgs.PostType = []string{"page"}
			frontArgs.PostStatus = []string{"publish"}
			if frontQ, err := e.Repo.Execute(ctx, frontArgs, h, true); err == nil && frontQ.PostCount > 0 {
				frontQ.IsFrontPage = true
				frontQ.IsHome = false
				return frontQ, nil
			}
		}
	}

	// WordPress Core WP_Rewrite priority: a public Custom Post Type with an explicit has_archive
	// slug (e.g. WooCommerce `product` with has_archive = 'shop') takes precedence over a generic post/page slug
	// regardless of whether the router matched PageName or Name (e.g. after flush_rewrite_rules).
	singleSlug := args.PageName
	if singleSlug == "" {
		singleSlug = args.Name
	}
	if singleSlug != "" && !strings.Contains(singleSlug, "/") && len(args.PostType) == 0 {
		cleanSlug := strings.Trim(singleSlug, "/")
		for _, pt := range e.Repo.PostTypes() {
			if !pt.Public || pt.Name == "post" || pt.Name == "page" || pt.Name == "attachment" {
				continue
			}
			if pt.HasArchive != "" && strings.Trim(pt.HasArchive, "/") == cleanSlug {
				archArgs := args
				archArgs.PageName = ""
				archArgs.Name = ""
				archArgs.PostType = []string{pt.Name}
				if archQ, err2 := e.Repo.Execute(ctx, archArgs, h, true); err2 == nil {
					archQ.IsArchive = true
					archQ.IsPostTypeArchive = true
					archQ.ArchivePostType = pt.Name
					archQ.IsPage = false
					archQ.IsSingular = false
					archQ.IsHome = false
					archQ.Is404 = false
					return archQ, nil
				}
			}
		}
	}

	wpq, err := e.Repo.Execute(ctx, args, h, true)
	if err != nil {
		return nil, err
	}

	// If top-level slug wasn't found as a page, check if it matches a post (supports /%postname%/ permalinks)
	if wpq.Is404 && args.PageName != "" && args.Name == "" {
		if !strings.Contains(args.PageName, "/") {
			fallback := args
			fallback.Name = args.PageName
			fallback.PageName = ""
			fallback.PostType = []string{"post"}
			if alt, err2 := e.Repo.Execute(ctx, fallback, h, true); err2 == nil && alt.PostCount > 0 {
				return alt, nil
			}
			// Check if single segment matches a registered public Custom Post Type archive (e.g. /property/, /listing/)
			for _, pt := range e.Repo.PostTypes() {
				if !pt.Public || pt.Name == "post" || pt.Name == "page" || pt.Name == "attachment" {
					continue
				}
				if pt.RewriteSlug == args.PageName || pt.Name == args.PageName || (pt.RestBase != "" && pt.RestBase == args.PageName) {
					archArgs := args
					archArgs.PageName = ""
					archArgs.PostType = []string{pt.Name}
					if archQ, err2 := e.Repo.Execute(ctx, archArgs, h, true); err2 == nil {
						archQ.IsArchive = true
						archQ.IsPostTypeArchive = true
						archQ.ArchivePostType = pt.Name
						archQ.IsHome = false
						archQ.Is404 = false
						return archQ, nil
					}
				}
			}
		} else {
			// Generic Custom Post Type single permalink resolution supporting both single-segment
			// (/{cpt_slug}/{post_name}/) and multi-segment (/{base}/{cpt_slug}/{post_name}/) rewrite slugs
			cleanPath := strings.Trim(args.PageName, "/")
			for _, pt := range e.Repo.PostTypes() {
				if !pt.Public || pt.Name == "post" || pt.Name == "page" || pt.Name == "attachment" {
					continue
				}
				for _, pfx := range []string{pt.RewriteSlug, pt.Name, pt.RestBase} {
					pfx = strings.Trim(pfx, "/")
					if pfx == "" || !strings.HasPrefix(cleanPath, pfx+"/") {
						continue
					}
					slug := strings.Trim(strings.TrimPrefix(cleanPath, pfx+"/"), "/")
					if slug == "" || strings.Contains(slug, "/") {
						continue
					}
					cptArgs := args
					cptArgs.PageName = ""
					cptArgs.Name = slug
					cptArgs.PostType = []string{pt.Name}
					if cptQ, err2 := e.Repo.Execute(ctx, cptArgs, h, true); err2 == nil && cptQ.PostCount > 0 {
						return cptQ, nil
					}
				}
			}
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
			PostParams:  RequestContextFrom(ctx).PostParams,
		})
		if err == nil && out != "" {
			return out, nil
		}
		if err != nil {
			fmt.Printf("[gopress] RenderTemplate(%s) error: %v\n", resolved.RelPath, err)
		}
	}

	// 2. If Block Theme HTML template resolved (or wp_template Site Editor DB override exists), render blocks natively
	if resolved.Kind == "block" {
		var tplMarkup string
		// Check wp_template DB overrides first (Site Editor customizations take precedence over theme files)
		for _, cand := range resolved.Candidates {
			candSlug := strings.TrimSuffix(strings.TrimPrefix(cand, "templates/"), ".html")
			if p, err := e.Repo.GetPostByPath(ctx, candSlug, "wp_template"); err == nil && p != nil && strings.TrimSpace(p.PostContent) != "" {
				tplMarkup = p.PostContent
				break
			}
		}
		if tplMarkup == "" && resolved.AbsPath != "" {
			if raw, err := os.ReadFile(resolved.AbsPath); err == nil {
				tplMarkup = string(raw)
			}
		}
		if tplMarkup != "" {
			body, err := e.Blocks.DoBlocks(ctx, tplMarkup)
			if err == nil {
				return e.wrapHTMLDocument(ctx, wpq, `<div class="wp-site-blocks">`+body+`</div>`, reqHooks, reqAssets), nil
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
	// WordPress FSE template-canvas.php runs wp_enqueue_scripts AFTER block template rendering
	// so theme stylesheets enqueued on wp_enqueue_scripts always cascade after plugin/block base CSS.
	_ = reqHooks.DoAction(ctx, "wp_enqueue_scripts", reqAssets)

	siteName := content.EscHTML(e.Options.GetString(ctx, "blogname", "GoPress"))
	siteDesc := content.EscHTML(e.Options.GetString(ctx, "blogdescription", ""))
	docTitle := siteName
	if wpq.IsFrontPage || wpq.IsHome {
		if siteDesc != "" {
			docTitle = siteName + " &#8211; " + siteDesc
		}
	} else if cur := wpq.CurrentPost(); cur != nil && (wpq.IsSingle || wpq.IsPage) {
		docTitle = content.EscHTML(cur.PostTitle) + " &#8211; " + siteName
	}

	var headExtra strings.Builder
	e.mu.RLock()
	tSlug, tDir, pDir := e.activeTheme, e.themeDir, e.parentThemeDir
	e.mu.RUnlock()
	// WordPress Core block-library layout primitives loaded BEFORE theme Global Styles (exact WP <head> cascade)
	headExtra.WriteString(coreBlockLayoutCSS)
	if tDir != "" || pDir != "" {
		var userStylesJSON string
		if gs, err := e.Repo.GetPostByPath(ctx, "wp-global-styles-"+tSlug, "wp_global_styles"); err == nil && gs != nil {
			userStylesJSON = gs.PostContent
		}
		if tj, err := template.LoadThemeJSONMerged(tDir, pDir, userStylesJSON); err == nil {
			themeURL := strings.TrimRight(e.Cfg.SiteURL, "/") + "/wp-content/themes/" + tSlug
			if css := tj.GenerateGlobalStylesCSS(themeURL); css != "" {
				headExtra.WriteString("<style id=\"global-styles-inline-css\">\n")
				headExtra.WriteString(css)
				headExtra.WriteString("</style>\n")
			}
		}
		// Ensure active block theme's style.css is enqueued even if wp_enqueue_scripts ran without a PHP sandbox
		if tDir != "" {
			if _, err := os.Stat(filepath.Join(tDir, "style.css")); err == nil && !reqAssets.HasStyleContaining("/themes/"+tSlug+"/style.css") {
				styleURL := strings.TrimRight(e.Cfg.SiteURL, "/") + "/wp-content/themes/" + tSlug + "/style.css"
				reqAssets.EnqueueStyle(tSlug+"-style", styleURL, nil, "", "all")
			}
		}
	}
	headExtra.WriteString(reqAssets.RenderStyles())
	headExtra.WriteString(reqAssets.RenderScripts(false))
	if filteredHead, err := reqHooks.ApplyFilters(ctx, "gopress_wp_head_buffer", ""); err == nil && filteredHead != nil {
		headExtra.WriteString(fmt.Sprint(filteredHead))
	}
	if rc := RequestContextFrom(ctx); rc != nil {
		rc.CaptureOutput = true
		_ = reqHooks.DoAction(ctx, "wp_head")
		headExtra.WriteString(rc.TakeOutput())
		rc.CaptureOutput = false
	} else {
		_ = reqHooks.DoAction(ctx, "wp_head")
	}

	var footExtra strings.Builder
	footExtra.WriteString(reqAssets.RenderScripts(true))
	if rc := RequestContextFrom(ctx); rc != nil {
		rc.CaptureOutput = true
		_ = reqHooks.DoAction(ctx, "wp_footer")
		footExtra.WriteString(rc.TakeOutput())
		rc.CaptureOutput = false
	} else {
		_ = reqHooks.DoAction(ctx, "wp_footer")
	}

	return fmt.Sprintf(`<!doctype html>
<html lang="en-US">
<head>
<meta charset="UTF-8" />
<meta name="viewport" content="width=device-width, initial-scale=1" />
<title>%s</title>
%s
</head>
<body class="gopress wp-embed-responsive">
%s
%s
</body>
</html>`, docTitle, headExtra.String(), body, footExtra.String())
}

// coreBlockLayoutCSS provides WordPress Core's standard wp-block-library base layout rules
// (wp-block-cover, is-layout-flex, is-layout-grid, wp-block-post-template, screen-reader-text)
// loaded before active theme stylesheets.
const coreBlockLayoutCSS = `<style id="wp-block-library-css">
*,*::before,*::after{box-sizing:border-box}
body{margin:0;overflow-x:hidden}
img,video{max-width:100%;height:auto}
figure{margin:0}
.screen-reader-text{border:0;clip:rect(1px,1px,1px,1px);clip-path:inset(50%);height:1px;margin:-1px;overflow:hidden;padding:0;position:absolute;width:1px;word-wrap:normal!important}
.wp-block-cover{position:relative;display:flex;justify-content:center;align-items:center;min-height:430px;padding:1em;overflow:hidden;background-position:50%;background-size:cover}
.wp-block-cover__image-background,.wp-block-cover__video-background{position:absolute;inset:0;width:100%;height:100%;object-fit:cover;z-index:0;margin:0;padding:0;border:none;max-width:none}
.wp-block-cover__background{position:absolute;inset:0;z-index:1;opacity:.5}
.wp-block-cover__background.has-background-dim-0{opacity:0}
.wp-block-cover__background.has-background-dim-10{opacity:.1}
.wp-block-cover__background.has-background-dim-20{opacity:.2}
.wp-block-cover__background.has-background-dim-30{opacity:.3}
.wp-block-cover__background.has-background-dim-40{opacity:.4}
.wp-block-cover__background.has-background-dim-50{opacity:.5}
.wp-block-cover__background.has-background-dim-60{opacity:.6}
.wp-block-cover__background.has-background-dim-70{opacity:.7}
.wp-block-cover__background.has-background-dim-80{opacity:.8}
.wp-block-cover__background.has-background-dim-90{opacity:.9}
.wp-block-cover__background.has-background-dim-100{opacity:1}
.wp-block-cover__inner-container{position:relative;z-index:2;width:100%;color:inherit}
.is-layout-constrained>:where(:not(.alignleft):not(.alignright):not(.alignfull)){max-width:var(--wp--style--global--content-size,1140px);margin-left:auto!important;margin-right:auto!important}
.is-layout-constrained>.alignwide{max-width:var(--wp--style--global--wide-size,1280px);margin-left:auto!important;margin-right:auto!important}
.is-layout-constrained>.alignfull{max-width:none}
.has-text-align-center{text-align:center}
.has-text-align-right{text-align:right}
.has-text-align-left{text-align:left}
.wp-block-site-title a{text-decoration:none;color:inherit}
[style*="border-top-width"]{border-top-style:solid}
[style*="border-bottom-width"]{border-bottom-style:solid}
[style*="border-left-width"]{border-left-style:solid}
[style*="border-right-width"]{border-right-style:solid}
.wp-block-social-links{display:flex;flex-wrap:wrap;gap:.5rem;list-style:none;padding:0;margin:0}
.wp-social-link a{display:inline-flex;align-items:center;justify-content:center;width:36px;height:36px;border-radius:9999px;background:#14111f;color:#fff;text-decoration:none}
.wp-social-link svg{width:18px;height:18px;fill:currentColor}
.is-layout-flex{display:flex;flex-wrap:wrap;align-items:center;gap:1rem}
.is-layout-flex.is-nowrap{flex-wrap:nowrap}
.is-layout-flex.is-content-justification-space-between{justify-content:space-between}
.is-layout-flex.is-content-justification-right{justify-content:flex-end}
.is-layout-flex.is-content-justification-center{justify-content:center}
.is-layout-grid{display:grid;gap:1.5rem}
.is-layout-grid.columns-2{grid-template-columns:repeat(2,minmax(0,1fr))}
.is-layout-grid.columns-3{grid-template-columns:repeat(3,minmax(0,1fr))}
.is-layout-grid.columns-4{grid-template-columns:repeat(4,minmax(0,1fr))}
@media (max-width:900px){.is-layout-grid.columns-3,.is-layout-grid.columns-4{grid-template-columns:repeat(2,minmax(0,1fr))}}
@media (max-width:600px){.is-layout-grid.columns-2,.is-layout-grid.columns-3,.is-layout-grid.columns-4{grid-template-columns:1fr}}
.wp-block-post-template{list-style:none;margin:0;padding:0}
.wp-block-columns{display:flex;flex-wrap:nowrap;gap:2rem}
.wp-block-column{flex:1 1 0;min-width:0}
@media (max-width:781px){.wp-block-columns{flex-wrap:wrap}.wp-block-column{flex-basis:100%}}
.wp-block-post-featured-image img{width:100%;height:auto;display:block;object-fit:cover}
.wp-block-navigation,.wp-block-navigation .wp-block-navigation__container{display:flex;flex-wrap:wrap;align-items:center;gap:1.5rem;list-style:none;margin:0;padding:0}
.wp-block-navigation.items-justified-right{justify-content:flex-end}
.wp-block-navigation-item__content{display:inline-flex;align-items:center;text-decoration:none}
.wp-block-search__inside-wrapper{display:flex;align-items:center}
.wp-block-search__button-only .wp-block-search__input{display:none}
.wp-block-search__button.has-icon{display:inline-flex;align-items:center;justify-content:center;background:transparent;border:none;color:inherit;cursor:pointer;padding:6px;min-width:auto;min-height:auto}
.wp-block-search__button.has-icon svg{fill:currentColor;width:20px;height:20px}
.wp-block-buttons{display:flex;flex-wrap:wrap;gap:.75rem}
.wp-block-button__link{display:inline-block;text-decoration:none;cursor:pointer}
</style>
`
