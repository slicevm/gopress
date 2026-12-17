package codegen

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gopress/gopress/transpiler/astbridge"
)

// TestPlan04_L0FragmentMemoizationAndDirtyGuardInSliceVM verifies inside a live SliceVM v0.17.2
// MicroVM that:
//  1. Pure shortcodes with asset enqueues hit L0 Slice.kv (<1us) on repeat calls, replaying exact
//     CSS/JS assets without re-executing PHP.
//  2. Changing data_epoch instantly invalidates the L0 fragment and re-executes PHP cleanly.
//  3. Shortcodes that mutate boot-snapshotted PHP singletons/statics trip DirtyTracker
//     (frag_dirty_skips > 0) and are NEVER cached in Slice.kv.
//  4. Non-deterministic shortcodes calling mt_rand() are NEVER cached in Slice.kv.
func TestPlan04_L0FragmentMemoizationAndDirtyGuardInSliceVM(t *testing.T) {
	ctx := context.Background()
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	phpSrc := `<?php
class GP04_State {
	public static $count = 0;
	public $inst_count = 0;
}
$GLOBALS['gp04_singleton'] = new GP04_State();

add_shortcode('gp04_pure', function($atts, $content = '') {
	$title = isset($atts['title']) ? $atts['title'] : 'Default';
	wp_enqueue_style('gp04-card-css', '/assets/card.css', array(), '1.0');
	return '<div class="gp04-card">' . esc_html($title) . '|' . esc_html($content) . '</div>';
});

add_shortcode('gp04_dirty_obj', function($atts) {
	$s = $GLOBALS['gp04_singleton'];
	$s->inst_count = $s->inst_count + 1;
	return 'OBJ:' . $s->inst_count;
});

add_shortcode('gp04_dirty_static', function($atts) {
	GP04_State::$count = GP04_State::$count + 1;
	return 'STAT:' . GP04_State::$count;
});

add_shortcode('gp04_random', function($atts) {
	return 'RND:' . mt_rand(1, 999999);
});
`
	p := astbridge.NewNikicParser(repoRoot)
	astFile, err := p.ParseSource(ctx, "plugins/gp04/gp04.php", phpSrc)
	if err != nil {
		t.Fatalf("parse php: %v", err)
	}
	if len(astFile.Errors) > 0 {
		t.Fatalf("php parse errors: %v", astFile.Errors)
	}
	tmpDir := t.TempDir()
	for _, sub := range []string{"php-rt", "wp-sdk", "worker"} {
		srcDir := filepath.Join(repoRoot, "runtime", sub)
		dstDir := filepath.Join(tmpDir, "runtime", sub)
		if err := os.MkdirAll(dstDir, 0o755); err != nil {
			t.Fatal(err)
		}
		ents, err := os.ReadDir(srcDir)
		if err != nil {
			t.Fatal(err)
		}
		for _, ent := range ents {
			if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".ts") {
				continue
			}
			b, err := os.ReadFile(filepath.Join(srcDir, ent.Name()))
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dstDir, ent.Name()), b, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	tsCode, rep := EmitFile(*astFile, "plugins/gp04/gp04.php", "./runtime/php-rt/context.ts")
	if len(rep.UnsupportedNodes) > 0 {
		t.Fatalf("unexpected unsupported nodes: %v", rep.UnsupportedNodes)
	}

	sliceBin := filepath.Join(repoRoot, "bin", "slice")
	if runtime.GOOS == "windows" {
		sliceBin += ".exe"
	}
	if _, err := os.Stat(sliceBin); err != nil {
		t.Skipf("slice binary not found at %s", sliceBin)
	}

	modPath := filepath.Join(tmpDir, "gp04.ts")
	entryPath := filepath.Join(tmpDir, "index.ts")
	casPath := filepath.Join(tmpDir, "test.cas")
	if err := os.WriteFile(modPath, []byte(tsCode), 0o644); err != nil {
		t.Fatal(err)
	}

	entryTS := `import { createGoPressWorker } from "./runtime/worker/index.ts";
import type { PhpContext } from "./runtime/php-rt/context.ts";
import { register as reg_gp04 } from "./gp04.ts";

const worker = createGoPressWorker({
  moduleSlug: "gp04",
  moduleKind: "plugin",
  themeSlug: "test",
  pluginEntries: [{ slug: "gp04", entry: "plugins/gp04/gp04.php" }],
  registerAll(ctx: PhpContext) {
    reg_gp04(ctx);
  },
}, "test-token");

export default worker;
`
	if err := os.WriteFile(entryPath, []byte(entryTS), 0o644); err != nil {
		t.Fatal(err)
	}
	packCmd := exec.Command(sliceBin, "pack", entryPath, casPath)
	if out, err := packCmd.CombinedOutput(); err != nil {
		t.Fatalf("slice pack failed: %v\n%s", err, string(out))
	}

	hostSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"data":null}`))
	}))
	defer hostSrv.Close()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := fmt.Sprintf("%d", ln.Addr().(*net.TCPAddr).Port)
	_ = ln.Close()

	sctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	srvCmd := exec.CommandContext(sctx, sliceBin, "serve", casPath,
		"--port="+port,
		"--workers=1",
		"--allow-net=127.0.0.1",
		"--allow-private-networks",
		"--allow-env=GOPRESS_BRIDGE_ID,GOPRESS_MEMO_FRAGMENTS",
	)
	srvCmd.Env = append(os.Environ(), "GOPRESS_BRIDGE_ID=test-token", "GOPRESS_MEMO_FRAGMENTS=always")
	var srvStderr strings.Builder
	srvCmd.Stderr = &srvStderr
	if err := srvCmd.Start(); err != nil {
		t.Fatalf("slice serve start: %v", err)
	}
	defer func() {
		_ = srvCmd.Process.Kill()
		_ = srvCmd.Wait()
	}()

	baseURL := "http://127.0.0.1:" + port
	callWorker := func(payload map[string]any) map[string]any {
		body, _ := json.Marshal(payload)
		var resp *http.Response
		var lastErr error
		for i := 0; i < 40; i++ {
			req, _ := http.NewRequest(http.MethodPost, baseURL, strings.NewReader(string(body)))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-GoPress-Token", "test-token")
			resp, lastErr = http.DefaultClient.Do(req)
			if lastErr == nil {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		if lastErr != nil {
			t.Fatalf("worker HTTP call failed: %v\nstderr:\n%s", lastErr, srvStderr.String())
		}
		defer resp.Body.Close()
		var out map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatalf("decode worker response: %v", err)
		}
		return out
	}

	bootRes := callWorker(map[string]any{
		"op":      "boot",
		"rpc_url": hostSrv.URL,
	})
	if ok, _ := bootRes["ok"].(bool); !ok {
		t.Fatalf("boot failed: %v", bootRes)
	}

	// 1. Pure shortcode Call #1 (epoch v1) -> MISS, enqueues gp04-card-css
	sc1 := callWorker(map[string]any{
		"op":         "invoke_shortcode",
		"req_id":     "r1",
		"rpc_url":    hostSrv.URL,
		"data_epoch": "v1",
		"tag":        "gp04_pure",
		"atts":       map[string]string{"title": "Hero"},
		"inner":      "Body",
	})
	if sc1["html"] != `<div class="gp04-card">Hero|Body</div>` {
		t.Fatalf("sc1 unexpected html: %v", sc1["html"])
	}
	if sc1["frag_l0_misses"] != float64(1) {
		t.Fatalf("expected sc1 frag_l0_misses=1, got %v", sc1["frag_l0_misses"])
	}
	styles1, _ := sc1["enqueued_styles"].([]any)
	if len(styles1) != 1 {
		t.Fatalf("expected 1 enqueued style on MISS, got %v", styles1)
	}

	// 2. Pure shortcode Call #2 (same epoch v1) -> L0 Slice.kv HIT + exact asset replay!
	sc2 := callWorker(map[string]any{
		"op":         "invoke_shortcode",
		"req_id":     "r2",
		"rpc_url":    hostSrv.URL,
		"data_epoch": "v1",
		"tag":        "gp04_pure",
		"atts":       map[string]string{"title": "Hero"},
		"inner":      "Body",
	})
	if sc2["html"] != sc1["html"] {
		t.Fatalf("sc2 html mismatch: got %v want %v", sc2["html"], sc1["html"])
	}
	if sc2["frag_l0_hits"] != float64(1) {
		t.Fatalf("expected sc2 frag_l0_hits=1, got %v (full=%v)", sc2["frag_l0_hits"], sc2)
	}
	styles2, _ := sc2["enqueued_styles"].([]any)
	if len(styles2) != 1 {
		t.Fatalf("expected 1 replayed enqueued style on L0 HIT, got %v", styles2)
	}

	// 3. Pure shortcode Call #3 (bumped epoch v2) -> instant invalidation -> MISS!
	sc3 := callWorker(map[string]any{
		"op":         "invoke_shortcode",
		"req_id":     "r3",
		"rpc_url":    hostSrv.URL,
		"data_epoch": "v2",
		"tag":        "gp04_pure",
		"atts":       map[string]string{"title": "Hero"},
		"inner":      "Body",
	})
	if sc3["frag_l0_misses"] != float64(1) || sc3["frag_l0_hits"] != nil {
		t.Fatalf("expected epoch bump to invalidate L0 cache: got %v", sc3)
	}

	// 4. Singleton-mutating shortcode -> DirtyTracker skips caching!
	d1 := callWorker(map[string]any{
		"op":         "invoke_shortcode",
		"req_id":     "r_dirty_obj",
		"rpc_url":    hostSrv.URL,
		"data_epoch": "v2",
		"tag":        "gp04_dirty_obj",
	})
	if d1["html"] != "OBJ:1" || d1["frag_dirty_skips"] != float64(1) {
		t.Fatalf("expected OBJ:1 with frag_dirty_skips=1, got %v", d1)
	}
	d2 := callWorker(map[string]any{
		"op":         "invoke_shortcode",
		"req_id":     "r_dirty_obj",
		"rpc_url":    hostSrv.URL,
		"data_epoch": "v2",
		"tag":        "gp04_dirty_obj",
	})
	if d2["html"] != "OBJ:2" {
		t.Fatalf("expected uncached second call OBJ:2, got %v", d2)
	}

	// 5. Static class property mutation -> DirtyTracker skips caching!
	s1 := callWorker(map[string]any{
		"op":         "invoke_shortcode",
		"req_id":     "r_dirty_stat",
		"rpc_url":    hostSrv.URL,
		"data_epoch": "v2",
		"tag":        "gp04_dirty_static",
	})
	if s1["html"] != "STAT:1" || s1["frag_dirty_skips"] != float64(1) {
		t.Fatalf("expected STAT:1 with frag_dirty_skips=1, got %v", s1)
	}
	s2 := callWorker(map[string]any{
		"op":         "invoke_shortcode",
		"req_id":     "r_dirty_stat",
		"rpc_url":    hostSrv.URL,
		"data_epoch": "v2",
		"tag":        "gp04_dirty_static",
	})
	if s2["html"] != "STAT:2" {
		t.Fatalf("expected uncached STAT:2, got %v", s2)
	}

	// 6. Random shortcode -> purity flag prevents L0 caching!
	r1 := callWorker(map[string]any{
		"op":         "invoke_shortcode",
		"req_id":     "r_rnd1",
		"rpc_url":    hostSrv.URL,
		"data_epoch": "v2",
		"tag":        "gp04_random",
	})
	r2 := callWorker(map[string]any{
		"op":         "invoke_shortcode",
		"req_id":     "r_rnd2",
		"rpc_url":    hostSrv.URL,
		"data_epoch": "v2",
		"tag":        "gp04_random",
	})
	if r2["frag_l0_hits"] != nil {
		t.Fatalf("SECURITY/CORRECTNESS FAILURE: mt_rand() shortcode was cached in L0 Slice.kv! %v %v", r1, r2)
	}
}
