package lifecycle

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gopress/gopress/internal/config"
	"github.com/gopress/gopress/internal/db"
	"github.com/gopress/gopress/internal/query"
)

func TestFullWordPressExecutionLifecycle(t *testing.T) {
	ctx := context.Background()
	wpdb, err := db.Open("sqlite", ":memory:", "wp_")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer wpdb.Close()
	if err := wpdb.InitSQLiteSchema(ctx); err != nil {
		t.Fatalf("schema: %v", err)
	}

	cfg := config.FromEnv()
	cfg.MailHost = "" // In-memory mail recorder

	eng, err := NewEngine(ctx, cfg, wpdb)
	if err != nil {
		t.Fatalf("new engine: %v", err)
	}

	_ = eng.Options.Update(ctx, "blogname", "GoPress Lifecycle Test")
	_, _ = eng.Repo.InsertPost(ctx, query.Post{
		PostTitle:   "Hello GoPress",
		PostName:    "hello-gopress",
		PostContent: "<!-- wp:paragraph --><p>Content with [demo_sc name=\"world\"]</p><!-- /wp:paragraph -->",
		PostStatus:  "publish",
		PostType:    "post",
		PostDate:    "2026-12-07 10:00:00",
	})

	eng.Shortcodes.Add("demo_sc", func(_ context.Context, atts map[string]string, _ string, _ string) (string, error) {
		return "<strong>Hello " + atts["name"] + "</strong>", nil
	})

	var bootOrder []string
	for _, h := range []string{"muplugins_loaded", "plugins_loaded", "setup_theme", "after_setup_theme"} {
		name := h
		eng.BaseHooks.AddAction(name, "track_"+name, 10, func(_ context.Context, _ ...any) error {
			bootOrder = append(bootOrder, name)
			return nil
		})
	}
	if err := eng.Boot(ctx); err != nil {
		t.Fatalf("boot: %v", err)
	}
	if strings.Join(bootOrder, ",") != "muplugins_loaded,plugins_loaded,setup_theme,after_setup_theme" {
		t.Fatalf("unexpected boot hook order: %v", bootOrder)
	}

	// 1. Frontend home page request
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	eng.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "<strong>Hello world</strong>") {
		t.Fatalf("shortcode not expanded in frontend output:\n%s", w.Body.String())
	}

	// 2. Security check: never serve .php source files statically
	wSec := httptest.NewRecorder()
	eng.ServeHTTP(wSec, httptest.NewRequest(http.MethodGet, "/wp-content/plugins/hello.php", nil))
	if wSec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for .php static request, got %d", wSec.Code)
	}

	// 3. Verify request trace captured full WP hook lifecycle
	traces := eng.RecentTraces()
	if len(traces) == 0 {
		t.Fatalf("expected request trace to be recorded")
	}
	var hookNames []string
	for _, h := range traces[len(traces)-1].Hooks {
		hookNames = append(hookNames, h.Hook)
	}
	joined := strings.Join(hookNames, " -> ")
	for _, mustHave := range []string{"init", "wp_loaded", "parse_request", "pre_get_posts", "wp", "template_redirect", "wp_head", "wp_footer", "shutdown"} {
		if !strings.Contains(joined, mustHave) {
			t.Fatalf("missing expected WP lifecycle hook %q in trace: %s", mustHave, joined)
		}
	}

	// 4. Verify generic HostCall bridge (used by SliceVM)
	resp := eng.HandleHostCall(ctx, HostCallRequest{Op: "get_option", Params: map[string]any{"name": "blogname"}})
	if !resp.OK || resp.Data != "GoPress Lifecycle Test" {
		t.Fatalf("host call get_option failed: %#v", resp)
	}

	// 5. Verify Core FSE Blocks (core/query + core/post-template + core/post-title + core/post-excerpt + core/post-date + core/search)
	fseMarkup := `<!-- wp:group {"tagName":"main"} --><!-- wp:site-title {"level":1} /--><!-- wp:search {"buttonText":"Find"} /--><!-- wp:query {"query":{"perPage":5,"postType":"post"}} --><!-- wp:post-template --><!-- wp:post-title {"isLink":true} /--><!-- wp:post-date /--><!-- wp:post-excerpt {"moreText":"Read"} /--><!-- /wp:post-template --><!-- /wp:query --><!-- /wp:group -->`
	fseOut, err := eng.Blocks.DoBlocks(ctx, fseMarkup)
	if err != nil {
		t.Fatalf("FSE DoBlocks failed: %v", err)
	}
	for _, must := range []string{
		`<main class="wp-block-group">`,
		`GoPress Lifecycle Test`,
		`<button type="submit" class="wp-block-search__button">Find</button>`,
		`<ul class="wp-block-post-template">`,
		`Hello GoPress`,
		`wp-block-post-date`,
		`Read</a>`,
	} {
		if !strings.Contains(fseOut, must) {
			t.Errorf("FSE output missing %q:\n%s", must, fseOut)
		}
	}

	// 6. Verify admin-ajax.php action output + Set-Cookie + status code propagation
	eng.BaseHooks.AddAction("wp_ajax_nopriv_ping_cart", "test:ajax", 10, func(actCtx context.Context, _ ...any) error {
		rc := RequestContextFrom(actCtx)
		rc.AddResponseHeaders([]ResponseHeader{
			{Name: "Content-Type", Value: "application/json; charset=UTF-8"},
			{Name: "Set-Cookie", Value: "gp_cart=abc123; Path=/; HttpOnly"},
			{Name: "Set-Cookie", Value: "gp_items=2; Path=/"},
		})
		rc.AppendOutput(`{"ok":true,"items":2}`)
		return nil
	})
	ajaxReq := httptest.NewRequest(http.MethodPost, "/wp-admin/admin-ajax.php", strings.NewReader("action=ping_cart"))
	ajaxReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	wAjax := httptest.NewRecorder()
	eng.ServeHTTP(wAjax, ajaxReq)
	if wAjax.Code != http.StatusOK || !strings.Contains(wAjax.Body.String(), `"items":2`) {
		t.Fatalf("admin-ajax failed: status=%d body=%s", wAjax.Code, wAjax.Body.String())
	}
	if len(wAjax.Result().Cookies()) != 2 {
		t.Fatalf("expected 2 Set-Cookie headers preserved on admin-ajax, got %d", len(wAjax.Result().Cookies()))
	}

	// 7. Verify template_redirect early-exit (e.g. /?wc-ajax= or JSON endpoint calling exit)
	eng.BaseHooks.AddAction("template_redirect", "test:early_ajax", 10, func(actCtx context.Context, _ ...any) error {
		rc := RequestContextFrom(actCtx)
		if rc.GetParams["custom_ajax"] == "1" {
			rc.AddResponseHeaders([]ResponseHeader{{Name: "Content-Type", Value: "application/json"}})
			rc.SetStatusCode(http.StatusCreated)
			rc.RecordEarlyExit(`{"early":true}`)
		}
		return nil
	})
	wEarly := httptest.NewRecorder()
	eng.ServeHTTP(wEarly, httptest.NewRequest(http.MethodGet, "/?custom_ajax=1", nil))
	if wEarly.Code != http.StatusCreated || wEarly.Body.String() != `{"early":true}` {
		t.Fatalf("expected early exit 201 JSON, got status=%d body=%s", wEarly.Code, wEarly.Body.String())
	}

	// 8. Verify shutdown ALWAYS runs after init early-exit & raw JSON POST body is captured
	shutdownCount := 0
	var capturedRaw string
	eng.BaseHooks.AddAction("init", "test:init_early", 10, func(actCtx context.Context, _ ...any) error {
		rc := RequestContextFrom(actCtx)
		if rc.GetParams["init_json"] == "1" {
			capturedRaw = rc.RawBody
			rc.AddResponseHeaders([]ResponseHeader{{Name: "Content-Type", Value: "application/json"}})
			rc.RecordEarlyExit(`{"ok":true}`)
		}
		return nil
	})
	eng.BaseHooks.AddAction("shutdown", "test:shutdown_counter", 10, func(_ context.Context, _ ...any) error {
		shutdownCount++
		return nil
	})
	reqRaw := httptest.NewRequest(http.MethodPost, "/?init_json=1", strings.NewReader(`{"sku":"GP-1"}`))
	reqRaw.Header.Set("Content-Type", "application/json")
	wInit := httptest.NewRecorder()
	eng.ServeHTTP(wInit, reqRaw)
	if wInit.Code != 200 || wInit.Body.String() != `{"ok":true}` || capturedRaw != `{"sku":"GP-1"}` || shutdownCount != 1 {
		t.Fatalf("init early-exit + raw body + shutdown failed: code=%d body=%s raw=%q shutdowns=%d", wInit.Code, wInit.Body.String(), capturedRaw, shutdownCount)
	}
}

func TestParseNestedFormValues(t *testing.T) {
	vals := map[string][]string{
		"action":                            {"heartbeat"},
		"screen_id":                         {"post"},
		"data[elementor_post_lock][post_ID]": {"100"},
		"data[wp_autosave][post_id]":        {"100"},
	}
	parsed := parseNestedFormValues(vals)
	if parsed["action"] != "heartbeat" {
		t.Fatalf("expected action=heartbeat, got %v", parsed["action"])
	}
	dataMap, ok := parsed["data"].(map[string]any)
	if !ok {
		t.Fatalf("expected nested data map, got %T", parsed["data"])
	}
	lockMap, ok := dataMap["elementor_post_lock"].(map[string]any)
	if !ok || lockMap["post_ID"] != "100" {
		t.Fatalf("expected data[elementor_post_lock][post_ID]=100, got %#v", dataMap["elementor_post_lock"])
	}
}
