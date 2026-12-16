package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/gopress/gopress/internal/auth"
	"github.com/gopress/gopress/internal/config"
	"github.com/gopress/gopress/internal/db"
	"github.com/gopress/gopress/internal/lifecycle"
	"github.com/gopress/gopress/internal/media"
	"github.com/gopress/gopress/internal/query"
	"github.com/gopress/gopress/internal/rest"
)

func setupAdminTest(t *testing.T) (*lifecycle.Engine, *Handler, *http.Cookie, *auth.User) {
	t.Helper()
	ctx := context.Background()
	wpdb, err := db.Open("sqlite", ":memory:", "wp_")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = wpdb.Close() })
	_ = wpdb.InitSQLiteSchema(ctx)

	cfg := config.FromEnv()
	cfg.MailHost = ""
	eng, err := lifecycle.NewEngine(ctx, cfg, wpdb)
	if err != nil {
		t.Fatalf("new engine: %v", err)
	}
	_ = eng.Options.Update(ctx, "blogname", "Admin Test Blog")

	hash, _ := auth.HashPassword("pass123")
	uid, _ := wpdb.Insert(ctx, "wp_users", map[string]any{
		"user_login":   "admin",
		"user_pass":    hash,
		"display_name": "Admin",
	})
	_, _ = wpdb.Insert(ctx, "wp_usermeta", map[string]any{
		"user_id":    uid,
		"meta_key":   "wp_capabilities",
		"meta_value": `a:1:{s:13:"administrator";b:1;}`,
	})
	u, _ := eng.Auth.GetUserByLogin(ctx, "admin")
	cookieVal := eng.Auth.GenerateAuthCookie(u, time.Now().Add(time.Hour).Unix(), "tok1", "logged_in")
	cookie := &http.Cookie{Name: eng.Auth.LoggedInCookieName(), Value: cookieVal}
	return eng, NewHandler(eng), cookie, u
}

func TestAdminAuthGuardCSRFAndSettingsUpdate(t *testing.T) {
	eng, ah, cookie, u := setupAdminTest(t)

	// 1. Unauthenticated /wp-admin/ must redirect to /wp-login.php
	wUnauth := httptest.NewRecorder()
	ah.ServeHTTP(wUnauth, httptest.NewRequest(http.MethodGet, "/wp-admin/", nil))
	if wUnauth.Code != http.StatusFound || !strings.Contains(wUnauth.Header().Get("Location"), "/wp-login.php") {
		t.Fatalf("expected redirect to /wp-login.php, got %d %q", wUnauth.Code, wUnauth.Header().Get("Location"))
	}

	// 2. Authenticated dashboard renders WP admin chrome
	reqDash := httptest.NewRequest(http.MethodGet, "/wp-admin/", nil)
	reqDash.AddCookie(cookie)
	wDash := httptest.NewRecorder()
	ah.ServeHTTP(wDash, reqDash)
	if wDash.Code != 200 || !strings.Contains(wDash.Body.String(), "At a Glance") {
		t.Fatalf("unexpected dashboard response: %d", wDash.Code)
	}

	// 3. CSRF security: POST settings without valid nonce must return 403
	formBad := url.Values{"_wpnonce": {"badnonce00"}, "blogname": {"Hacked"}}
	reqBad := httptest.NewRequest(http.MethodPost, "/wp-admin/options-general.php", strings.NewReader(formBad.Encode()))
	reqBad.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reqBad.AddCookie(cookie)
	wBad := httptest.NewRecorder()
	ah.ServeHTTP(wBad, reqBad)
	if wBad.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on bad nonce, got %d", wBad.Code)
	}

	// 4. Valid nonce updates blogname cleanly
	validNonce := eng.Auth.CreateNonce("gopress_general_settings", u.ID, "tok1", time.Now())
	formOK := url.Values{"_wpnonce": {validNonce}, "blogname": {"Updated GoPress"}, "blogdescription": {"Fast WP"}}
	reqOK := httptest.NewRequest(http.MethodPost, "/wp-admin/options-general.php", strings.NewReader(formOK.Encode()))
	reqOK.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reqOK.AddCookie(cookie)
	wOK := httptest.NewRecorder()
	ah.ServeHTTP(wOK, reqOK)
	if wOK.Code != http.StatusSeeOther {
		t.Fatalf("expected 303 redirect after save, got %d", wOK.Code)
	}
	if got := eng.Options.GetString(context.Background(), "blogname", ""); got != "Updated GoPress" {
		t.Fatalf("expected updated blogname, got %q", got)
	}
}

func TestOptionsPhpSettingsAPIAndActivationHooks(t *testing.T) {
	eng, ah, cookie, u := setupAdminTest(t)
	ctx := context.Background()

	// Register a plugin settings group + sanitize_option filter
	eng.RegisterSetting("my_plugin_opts", "my_plugin_key")
	eng.BaseHooks.AddFilter("sanitize_option_my_plugin_key", "test", 10, func(_ context.Context, v any, _ ...any) (any, error) {
		return strings.ToUpper(v.(string)), nil
	})

	// 1. Bad nonce must 403
	badForm := url.Values{"option_page": {"my_plugin_opts"}, "_wpnonce": {"0000000000"}, "my_plugin_key": {"abc"}}
	reqBad := httptest.NewRequest(http.MethodPost, "/wp-admin/options.php", strings.NewReader(badForm.Encode()))
	reqBad.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reqBad.AddCookie(cookie)
	wBad := httptest.NewRecorder()
	ah.ServeHTTP(wBad, reqBad)
	if wBad.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on bad options.php nonce, got %d", wBad.Code)
	}

	// 2. Valid PHP-style nonce updates allowlisted option (sanitized) & ignores mass-assigned unregistered option
	phpNonce := eng.Auth.CreateNonce("my_plugin_opts-options", u.ID, "", time.Now())
	okForm := url.Values{
		"option_page":      {"my_plugin_opts"},
		"_wpnonce":         {phpNonce},
		"_wp_http_referer": {"/wp-admin/admin.php?page=my-plugin"},
		"my_plugin_key":    {"secret123"},
		"default_role":     {"administrator"},
	}
	reqOK := httptest.NewRequest(http.MethodPost, "/wp-admin/options.php", strings.NewReader(okForm.Encode()))
	reqOK.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reqOK.AddCookie(cookie)
	wOK := httptest.NewRecorder()
	ah.ServeHTTP(wOK, reqOK)
	if wOK.Code != http.StatusSeeOther || !strings.Contains(wOK.Header().Get("Location"), "settings-updated=true") {
		t.Fatalf("expected 303 redirect with settings-updated=true, got %d %q", wOK.Code, wOK.Header().Get("Location"))
	}
	if got := eng.Options.GetString(ctx, "my_plugin_key", ""); got != "SECRET123" {
		t.Fatalf("expected sanitized SECRET123, got %q", got)
	}
	if got := eng.Options.GetString(ctx, "default_role", "subscriber"); got != "subscriber" {
		t.Fatalf("unregistered option was mass-assigned: %q", got)
	}

	// 3. Plugin activation & deactivation lifecycle hooks fire properly
	var fired []string
	eng.BaseHooks.AddAction("activate_demo/demo.php", "t", 10, func(_ context.Context, _ ...any) error {
		fired = append(fired, "activate")
		return nil
	})
	eng.BaseHooks.AddAction("deactivate_demo/demo.php", "t", 10, func(_ context.Context, _ ...any) error {
		fired = append(fired, "deactivate")
		return nil
	})
	eng.FirePluginActivationHook(ctx, "demo/demo.php", true)
	eng.FirePluginActivationHook(ctx, "demo/demo.php", false)
	if len(fired) != 2 || fired[0] != "activate" || fired[1] != "deactivate" {
		t.Fatalf("activation hooks mismatch: %v", fired)
	}
}

type mockAdminRuntime struct {
	menus       []lifecycle.AdminMenuItem
	lastReq     lifecycle.AdminPageRequest
	renderReply func(req lifecycle.AdminPageRequest) *lifecycle.AdminPageResult
}

func (m *mockAdminRuntime) InvokeHook(_ context.Context, _, _ string, v any, _ []any) (any, error) {
	return v, nil
}
func (m *mockAdminRuntime) RenderTemplate(_ context.Context, _ lifecycle.TemplateExecRequest) (string, error) {
	return "", nil
}
func (m *mockAdminRuntime) InvokeShortcode(_ context.Context, _ string, _ map[string]string, _ string) (string, error) {
	return "", nil
}
func (m *mockAdminRuntime) InvokeREST(_ context.Context, _ string, _ *rest.Request) (*rest.Response, error) {
	return nil, nil
}
func (m *mockAdminRuntime) InvokeAdminNotices(_ context.Context) (string, error) { return "", nil }
func (m *mockAdminRuntime) InvokeAdminPage(_ context.Context, _ string) (string, error) {
	return "", nil
}
func (m *mockAdminRuntime) Stats() map[string]any { return map[string]any{"runtime": "mock"} }
func (m *mockAdminRuntime) DiscoverAdminMenus(_ context.Context, _ *auth.User) ([]lifecycle.AdminMenuItem, error) {
	return m.menus, nil
}
func (m *mockAdminRuntime) RenderAdminPage(_ context.Context, req lifecycle.AdminPageRequest) (*lifecycle.AdminPageResult, error) {
	m.lastReq = req
	if m.renderReply != nil {
		return m.renderReply(req), nil
	}
	return &lifecycle.AdminPageResult{Found: false}, nil
}
func (m *mockAdminRuntime) ApplyAdminFilter(_ context.Context, _ string, val any, _ []any) (any, error) {
	return val, nil
}

func TestDynamicPluginAdminHostMenusAndEmbeddedRedirects(t *testing.T) {
	eng, _, cookie, u := setupAdminTest(t)
	ctx := context.Background()

	// Register a plugin Custom Post Type + a submenu CPT attached to a plugin parent
	eng.Repo.RegisterPostType(query.PostTypeDef{
		Name:         "product",
		Label:        "Products",
		Public:       true,
		ShowUI:       true,
		ShowInMenu:   true,
		MenuPosition: 56,
	})
	eng.Repo.RegisterPostType(query.PostTypeDef{
		Name:       "shop_order",
		Label:      "Orders",
		Public:     false,
		ShowUI:     true,
		ShowInMenu: true,
		MenuParent: "demo-shop",
	})

	mockRT := &mockAdminRuntime{
		menus: []lifecycle.AdminMenuItem{
			{
				ModuleSlug:  "demo-shop",
				ModuleName:  "Demo Shop",
				ParentSlug:  "",
				Title:       "Demo Shop",
				MenuTitle:   `Demo Shop <span class="update-plugins count-2"><span class="plugin-count">2</span></span>`,
				Capability:  "manage_options",
				Slug:        "demo-shop",
				Position:    50,
				HasCallback: true,
			},
			{
				ModuleSlug:  "demo-shop",
				ModuleName:  "Demo Shop",
				ParentSlug:  "demo-shop",
				Title:       "Shop Settings",
				MenuTitle:   "Settings",
				Capability:  "manage_options",
				Slug:        "demo-shop-settings",
				Position:    51,
				HasCallback: true,
			},
			{
				ModuleSlug:  "demo-seo",
				ModuleName:  "Demo SEO",
				ParentSlug:  "options-general.php",
				Title:       "SEO Options",
				MenuTitle:   "SEO Options",
				Capability:  "manage_options",
				Slug:        "demo-seo",
				Position:    80,
				HasCallback: true,
			},
			{
				ModuleSlug:  "demo-redir",
				ModuleName:  "Demo Redirects",
				ParentSlug:  "tools.php",
				Title:       "Redirects",
				MenuTitle:   "Redirects",
				Capability:  "manage_options",
				Slug:        "demo-redir",
				Position:    76,
				HasCallback: true,
			},
		},
		renderReply: func(req lifecycle.AdminPageRequest) *lifecycle.AdminPageResult {
			if req.Method == http.MethodPost {
				return &lifecycle.AdminPageResult{
					Found:      true,
					Capability: "manage_options",
					Redirect: &lifecycle.RedirectInfo{
						Location: "/wp-admin/admin.php?page=" + req.PageSlug + "&saved=1",
						Status:   http.StatusFound,
					},
				}
			}
			return &lifecycle.AdminPageResult{
				Found:       true,
				Title:       "Shop Settings",
				Capability:  "manage_options",
				HTML:        `<div class="wrap"><h1>Shop Settings</h1><form method="post"><input name="currency" value="USD"/></form></div>`,
				NoticesHTML: `<div class="notice notice-info"><p>Live plugin notice</p></div>`,
				Styles:      []lifecycle.EnqueuedAsset{{Handle: "shop-admin", Src: "/wp-content/plugins/demo-shop/admin.css", Ver: "1.0"}},
				Scripts:     []lifecycle.EnqueuedAsset{{Handle: "shop-js", Src: "/wp-content/plugins/demo-shop/admin.js", Deps: []string{"jquery"}, InFooter: true}},
				Localized:   []lifecycle.LocalizedScript{{Handle: "shop-js", ObjectName: "shopCfg", Data: map[string]any{"currency": "USD"}}},
			}
		},
	}
	eng.SetRuntime(mockRT)

	// 1. Verify /wp-json/gopress/v1/plugin-menus discovers menus + WP-canonical admin_nav tree!
	mediaSvc := media.NewService(eng.Repo, t.TempDir(), "http://localhost:8080")
	apiCtrl := NewAPI(eng, mediaSvc)
	resp, err := apiCtrl.handlePluginMenus(ctx, &rest.Request{User: u})
	if err != nil || resp.Status != 200 {
		t.Fatalf("handlePluginMenus failed: status=%d err=%v", resp.Status, err)
	}
	data := resp.Data.(map[string]any)
	adminNav := data["admin_nav"].([]lifecycle.AdminNavNode)
	navBySlug := make(map[string]lifecycle.AdminNavNode)
	for _, n := range adminNav {
		navBySlug[n.Slug] = n
	}
	// Demo Shop should have clean label (badge stripped to BadgeCount=2), plus attached Orders CPT and Settings child
	shopNode, ok := navBySlug["demo-shop"]
	if !ok || shopNode.Label != "Demo Shop" || shopNode.BadgeCount != 2 || len(shopNode.Children) != 2 {
		t.Fatalf("unexpected WP-canonical demo-shop nav node: %+v", shopNode)
	}
	// options-general.php (Settings) must nest General & AI + demo-seo
	settingsNode := navBySlug["options-general.php"]
	if len(settingsNode.Children) != 2 || settingsNode.Children[1].Slug != "demo-seo" {
		t.Fatalf("expected demo-seo attached under Settings (options-general.php), got %+v", settingsNode.Children)
	}
	// tools.php (Tools) must nest Available Tools + demo-redir
	toolsNode := navBySlug["tools.php"]
	if len(toolsNode.Children) != 2 || toolsNode.Children[1].Slug != "demo-redir" {
		t.Fatalf("expected demo-redir attached under Tools (tools.php), got %+v", toolsNode.Children)
	}
	// Top-level Products CPT must appear cleanly in extensions section
	if _, hasProducts := navBySlug["edit.php?post_type=product"]; !hasProducts {
		t.Fatalf("expected top-level Products CPT in admin_nav")
	}
	// Submenu CPT Orders must NOT be duplicated at top level
	if _, dupOrders := navBySlug["edit.php?post_type=shop_order"]; dupOrders {
		t.Fatalf("shop_order has MenuParent=demo-shop and must not appear at top level")
	}

	// 2. Verify SPAHandler delegates /wp-admin/admin.php?page=...&embedded=1 and emits jQuery dep + WP assets
	spa := NewSPAHandler(eng, fstest.MapFS{"index.html": {Data: []byte("<html>SPA</html>")}})
	reqGet := httptest.NewRequest(http.MethodGet, "/wp-admin/admin.php?page=demo-shop-settings&tab=payments&embedded=1", nil)
	reqGet.AddCookie(cookie)
	wGet := httptest.NewRecorder()
	spa.ServeHTTP(wGet, reqGet)
	if wGet.Code != http.StatusOK {
		t.Fatalf("expected 200 on embedded plugin screen, got %d", wGet.Code)
	}
	body := wGet.Body.String()
	for _, want := range []string{
		"Shop Settings",
		"Live plugin notice",
		"/wp-includes/js/jquery/jquery.min.js",
		"/wp-content/plugins/demo-shop/admin.css?ver=1.0",
		"/wp-content/plugins/demo-shop/admin.js",
		`var shopCfg = {"currency":"USD"};`,
		"window.wpApiSettings=",
		"gopress-embedded-screen",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("expected embedded plugin screen to contain %q", want)
		}
	}
	if mockRT.lastReq.GetParams["tab"] != "payments" || mockRT.lastReq.User == nil || mockRT.lastReq.User.ID != u.ID {
		t.Fatalf("expected full GET params & user passed into RenderAdminPage, got %+v", mockRT.lastReq)
	}

	// 3. Verify POST to /wp-admin/admin.php?page=...&embedded=1 forwards form body & preserves embedded=1 on redirect
	form := url.Values{"currency": {"EUR"}}
	reqPost := httptest.NewRequest(http.MethodPost, "/wp-admin/admin.php?page=demo-shop-settings&embedded=1&theme=dark", strings.NewReader(form.Encode()))
	reqPost.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reqPost.AddCookie(cookie)
	wPost := httptest.NewRecorder()
	spa.ServeHTTP(wPost, reqPost)
	if wPost.Code != http.StatusFound {
		t.Fatalf("expected 302 redirect after plugin POST, got %d", wPost.Code)
	}
	loc := wPost.Header().Get("Location")
	if !strings.Contains(loc, "saved=1") || !strings.Contains(loc, "embedded=1") || !strings.Contains(loc, "theme=dark") {
		t.Fatalf("expected redirect to preserve saved=1, embedded=1, theme=dark; got %q", loc)
	}
	if mockRT.lastReq.PostParams["currency"] != "EUR" {
		t.Fatalf("expected POST body currency=EUR, got %+v", mockRT.lastReq.PostParams)
	}

	// 4. Verify options-general.php?page=demo-seo is also routed to plugin host (not SPA fallback!)
	reqOpt := httptest.NewRequest(http.MethodGet, "/wp-admin/options-general.php?page=demo-seo&embedded=1", nil)
	reqOpt.AddCookie(cookie)
	wOpt := httptest.NewRecorder()
	spa.ServeHTTP(wOpt, reqOpt)
	if wOpt.Code != http.StatusOK || !strings.Contains(wOpt.Body.String(), "Shop Settings") || mockRT.lastReq.PageNow != "options-general.php" {
		t.Fatalf("expected options-general.php?page=demo-seo to route to plugin screen with pagenow=options-general.php, got status=%d pagenow=%q", wOpt.Code, mockRT.lastReq.PageNow)
	}
}
