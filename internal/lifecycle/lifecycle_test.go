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
}
