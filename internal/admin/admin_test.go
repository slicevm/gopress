package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gopress/gopress/internal/auth"
	"github.com/gopress/gopress/internal/config"
	"github.com/gopress/gopress/internal/db"
	"github.com/gopress/gopress/internal/lifecycle"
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
