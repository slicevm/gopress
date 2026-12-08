package runtime

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gopress/gopress/internal/config"
	"github.com/gopress/gopress/internal/db"
	"github.com/gopress/gopress/internal/lifecycle"
	"github.com/gopress/gopress/internal/query"
)

func copyRuntimeFiles(t *testing.T, dstRoot string) {
	t.Helper()
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("abs repo root: %v", err)
	}
	err = filepath.WalkDir(filepath.Join(repoRoot, "runtime"), func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if d.Name() == "node_modules" || d.Name() == "target" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(strings.ToLower(d.Name()), ".ts") {
			return nil
		}
		rel, err := filepath.Rel(repoRoot, p)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		out := filepath.Join(dstRoot, rel)
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			return err
		}
		return os.WriteFile(out, data, 0o644)
	})
	if err != nil {
		t.Fatalf("copy runtime files: %v", err)
	}
}

func TestSliceVMCASIntegrationAndBidirectionalSyncRPC(t *testing.T) {
	ctx := context.Background()

	// 1. Prepare SQLite GoPress Core Engine with a seeded post + postmeta
	wpdb, err := db.Open("sqlite", ":memory:", "wp_")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer wpdb.Close()
	if err := wpdb.InitSQLiteSchema(ctx); err != nil {
		t.Fatalf("schema: %v", err)
	}

	tmpThemeRoot := t.TempDir()
	themeDir := filepath.Join(tmpThemeRoot, "themes", "testtheme")
	_ = os.MkdirAll(themeDir, 0o755)
	_ = os.WriteFile(filepath.Join(themeDir, "index.php"), []byte("<?php // marker"), 0o644)

	cfg := config.FromEnv()
	cfg.ContentDir = tmpThemeRoot
	cfg.MailHost = ""

	eng, err := lifecycle.NewEngine(ctx, cfg, wpdb)
	if err != nil {
		t.Fatalf("new engine: %v", err)
	}
	_ = eng.Options.Update(ctx, "blogname", "SliceVM Live Test")
	_ = eng.Options.Update(ctx, "stylesheet", "testtheme")
	// Refresh active theme detection
	eng, err = lifecycle.NewEngine(ctx, cfg, wpdb)
	if err != nil {
		t.Fatalf("re-init engine: %v", err)
	}

	pid, _ := eng.Repo.InsertPost(ctx, query.Post{
		PostTitle:   "Hello SliceVM",
		PostName:    "hello-slicevm",
		PostContent: "Body with [demo_badge label=\"ZeroTrust\"]",
		PostStatus:  "publish",
		PostType:    "post",
	})
	_ = eng.Repo.UpdatePostMeta(ctx, pid, "custom_tagline", "Fetched Synchronously Over Slice.fetchSync!")

	// 2. Build a real TypeScript bundle using @gopress/php-rt + @gopress/wp-sdk + worker
	bundleDir := t.TempDir()
	copyRuntimeFiles(t, bundleDir)

	entryTS := `
import { createGoPressWorker } from "./runtime/worker/index.ts";
import { PhpArray, PhpContext, phpStr } from "./runtime/php-rt/context.ts";

export default createGoPressWorker({
  themeSlug: "testtheme",
  pluginEntries: [{ slug: "demo-plugin", entry: "plugins/demo/demo.php" }],
  registerAll(ctx: PhpContext) {
    // Simulated transpiled plugin registering a shortcode, a REST route, and an admin notice
    ctx.registerModule("plugins/demo/demo.php", (c) => {
      c.callFn("add_shortcode", ["demo_badge", (atts: any) => {
        const label = phpStr(PhpArray.from(atts).get("label"));
        return "<span class=\"badge\">" + label + "</span>";
      }]);
      c.callFn("register_rest_route", ["demo/v1", "/echo/(?P<word>[a-z]+)", new PhpArray([
        ["methods", "GET"],
        ["callback", (req: any) => new PhpArray([["echo", req.get_param("word")], ["via", "slicevm"]])]
      ])]);
      c.callFn("add_action", ["admin_notices", () => {
        c.echo("<p class=\"notice\">Hello from SliceVM Admin Notice</p>");
      }]);
    });

    // Simulated transpiled classic theme index.php reading postmeta synchronously via Slice.fetchSync!
    ctx.registerModule("themes/testtheme/index.php", (c) => {
      c.echo("<!doctype html><html><body>");
      while (c.callFn("have_posts")) {
        c.callFn("the_post");
        const id = c.callFn("get_the_ID");
        const tag = c.callFn("get_post_meta", [id, "custom_tagline", true]);
        c.echo("<h1>");
        c.callFn("the_title");
        c.echo("</h1><p class=\"meta\">" + phpStr(tag) + "</p><div class=\"body\">");
        c.callFn("the_content");
        c.echo("</div>");
      }
      c.echo("</body></html>");
    });
  },
});
`
	if err := os.WriteFile(filepath.Join(bundleDir, "index.ts"), []byte(entryTS), 0o644); err != nil {
		t.Fatalf("write index.ts: %v", err)
	}

	// 3. Pack into a real Zero-Stat BLAKE3 .cas archive using `slice pack`
	casPath := filepath.Join(t.TempDir(), "site.cas")
	packOut, err := PackCAS(ctx, bundleDir, casPath, "")
	if err != nil {
		t.Fatalf("PackCAS failed: %v\n%s", err, packOut)
	}
	t.Logf("slice pack output: %s", strings.TrimSpace(packOut))

	// 4. Launch real `slice serve <site.cas>` with OCap security flags
	bridge, err := StartSliceBridge(ctx, eng, casPath, SlicePolicy{
		FuelLimit:    50_000_000,
		MemoryBytes:  64 * 1024 * 1024,
		AuditSecrets: cfg.SecretList(),
	})
	if err != nil {
		t.Fatalf("StartSliceBridge failed: %v", err)
	}
	defer bridge.Close()

	// 5. Security Test: unauthorized request directly to SliceVM without token -> 401
	unauthReq, _ := http.NewRequest(http.MethodPost, bridge.sliceURL, strings.NewReader(`{"op":"boot"}`))
	unauthResp, err := http.DefaultClient.Do(unauthReq)
	if err != nil {
		t.Fatalf("unauth probe error: %v", err)
	}
	_, _ = io.ReadAll(unauthResp.Body)
	unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", unauthResp.StatusCode)
	}

	// 6. Full Frontend Request -> GoPress -> SliceVM template -> Slice.fetchSync(get_post_meta + do_shortcode) -> GoPress -> HTML!
	w := httptest.NewRecorder()
	eng.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
	if w.Code != 200 {
		t.Fatalf("frontend status=%d body=%s", w.Code, w.Body.String())
	}
	html := w.Body.String()
	for _, must := range []string{
		"<h1>Hello SliceVM</h1>",
		"Fetched Synchronously Over Slice.fetchSync!",
		`<span class="badge">ZeroTrust</span>`,
	} {
		if !strings.Contains(html, must) {
			t.Fatalf("missing %q in SliceVM rendered HTML:\n%s", must, html)
		}
	}

	// 7. Custom Plugin REST API route registered by SliceVM plugin!
	wRest := httptest.NewRecorder()
	eng.ServeHTTP(wRest, httptest.NewRequest(http.MethodGet, "/wp-json/demo/v1/echo/gopress", nil))
	if wRest.Code != 200 {
		t.Fatalf("plugin REST route status=%d body=%s", wRest.Code, wRest.Body.String())
	}
	var restPayload map[string]any
	_ = json.Unmarshal(wRest.Body.Bytes(), &restPayload)
	if restPayload["echo"] != "gopress" || restPayload["via"] != "slicevm" {
		t.Fatalf("unexpected plugin REST payload: %#v", restPayload)
	}

	// 8. Admin notice rendered by SliceVM plugin
	noticeHTML, err := bridge.InvokeAdminNotices(ctx)
	if err != nil || !strings.Contains(noticeHTML, "Hello from SliceVM Admin Notice") {
		t.Fatalf("unexpected admin notice: html=%q err=%v", noticeHTML, err)
	}

	t.Logf("SliceVM Live Stats: %#v", bridge.Stats())
}
