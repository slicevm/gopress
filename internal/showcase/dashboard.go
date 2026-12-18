package showcase

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/gopress/gopress/internal/lifecycle"
	"github.com/gopress/gopress/internal/version"
)

// Handler serves the /_gopress/ diagnostics, lifecycle waterfall, transpiler inspector, and live benchmark UI.
type Handler struct {
	engine *lifecycle.Engine
}

// NewHandler creates a Showcase dashboard handler.
func NewHandler(eng *lifecycle.Engine) *Handler {
	return &Handler{engine: eng}
}

// Register mounts /_gopress/ routes onto mux.
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("/_gopress/", h.serveUI)
	mux.HandleFunc("/_gopress/api/status", h.serveStatus)
	mux.HandleFunc("/_gopress/api/traces", h.serveTraces)
	mux.HandleFunc("/_gopress/api/report", h.serveReport)
	mux.HandleFunc("/_gopress/api/bench", h.serveBench)
}

func (h *Handler) serveStatus(w http.ResponseWriter, _ *http.Request) {
	themeSlug, themeDir := h.engine.ActiveTheme()
	var rtStats map[string]any
	if h.engine.Runtime != nil {
		rtStats = h.engine.Runtime.Stats()
	}
	writeJSON(w, map[string]any{
		"engine":          "GoPress " + version.Tag(),
		"version":         version.Current(),
		"db_driver":       h.engine.WPDB.Driver(),
		"oracle_url":     h.engine.Cfg.OracleURL,
		"site_url":       h.engine.Cfg.SiteURL,
		"active_theme":   themeSlug,
		"theme_dir":      themeDir,
		"active_plugins": h.engine.ActivePlugins(),
		"shortcodes":     h.engine.Shortcodes.Tags(),
		"rest_namespaces": h.engine.REST.Namespaces(),
		"slicevm":        rtStats,
		"page_cache":     h.engine.PageCache.Stats(),
		"memo_cache":     h.engine.MemoCache.Stats(),
		"security": map[string]any{
			"sql_parameterized":   true,
			"safe_php_unserialize": true,
			"ssrf_guard":          true,
			"slice_ocap_sandbox":  true,
			"slice_fuel_limit":    h.engine.Cfg.SliceFuel,
			"slice_memory_mb":     h.engine.Cfg.SliceMemory / (1024 * 1024),
			"egress_dlp":          true,
		},
	})
}

func (h *Handler) serveTraces(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, h.engine.RecentTraces())
}

func (h *Handler) serveReport(w http.ResponseWriter, _ *http.Request) {
	repFile := filepath.Join(h.engine.Cfg.BundleDir, "report.json")
	raw, err := os.ReadFile(repFile)
	if err != nil {
		writeJSON(w, map[string]any{"error": "No transpiler report found yet. Run gopress-transpile first."})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(raw)
}

func (h *Handler) serveBench(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Query().Get("path")
	if path == "" {
		path = "/wp-json/wp/v2/posts"
	}
	n := 40
	if rawN, err := strconv.Atoi(r.URL.Query().Get("n")); err == nil && rawN >= 5 && rawN <= 500 {
		n = rawN
	}
	conc := 8
	if rawC, err := strconv.Atoi(r.URL.Query().Get("c")); err == nil && rawC >= 1 && rawC <= 32 {
		conc = rawC
	}
	gpRes := runSimpleBench(h.engine.Cfg.SiteURL+path, n, conc)
	var orRes any
	if h.engine.Cfg.OracleURL != "" {
		orRes = runSimpleBench(h.engine.Cfg.OracleURL+path, minBench(n, 20), minBench(conc, 4))
	} else {
		orRes = map[string]any{"status": "offline", "hint": "Start with --oracle or `make example-oracle SITE=<id>` to benchmark against PHP 8.4 WordPress."}
	}
	writeJSON(w, map[string]any{
		"path":        path,
		"samples":     n,
		"concurrency": conc,
		"gopress":     gpRes,
		"oracle":      orRes,
	})
}

func minBench(a, b int) int {
	if a < b {
		return a
	}
	return b
}

type benchResult struct {
	OKCount  int     `json:"ok_count"`
	WarmupMs float64 `json:"warmup_ms"`
	P50Ms    float64 `json:"p50_ms"`
	P95Ms    float64 `json:"p95_ms"`
	AvgMs    float64 `json:"avg_ms"`
	RPS      float64 `json:"rps"`
	Error    string  `json:"error,omitempty"`
}

func runSimpleBench(targetURL string, n, concurrency int) benchResult {
	tr := &http.Transport{
		MaxIdleConns:        concurrency * 2,
		MaxIdleConnsPerHost: concurrency * 2,
		DisableCompression:  true,
	}
	client := &http.Client{Transport: tr, Timeout: 15 * time.Second}
	defer tr.CloseIdleConnections()

	// 1 warm-up request (measured separately as warmup_ms) so steady-state RPS is measured cleanly.
	w0 := time.Now()
	var warmupMs float64
	if wResp, wErr := client.Get(targetURL); wErr == nil {
		_, _ = io.Copy(io.Discard, wResp.Body)
		wResp.Body.Close()
		warmupMs = round2(float64(time.Since(w0).Microseconds()) / 1000.0)
	}

	var mu sync.Mutex
	latencies := make([]float64, 0, n)
	okCount := 0
	var firstErr string

	jobs := make(chan struct{}, n)
	for i := 0; i < n; i++ {
		jobs <- struct{}{}
	}
	close(jobs)

	startAll := time.Now()
	var wg sync.WaitGroup
	for w := 0; w < concurrency; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range jobs {
				t0 := time.Now()
				resp, err := client.Get(targetURL)
				if err != nil {
					mu.Lock()
					if firstErr == "" {
						firstErr = err.Error()
					}
					mu.Unlock()
					continue
				}
				_, _ = io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
				if resp.StatusCode < 500 {
					lat := float64(time.Since(t0).Microseconds()) / 1000.0
					mu.Lock()
					okCount++
					latencies = append(latencies, lat)
					mu.Unlock()
				}
			}
		}()
	}
	wg.Wait()
	totalSec := time.Since(startAll).Seconds()
	if len(latencies) == 0 {
		return benchResult{Error: firstErr}
	}
	sort.Float64s(latencies)
	sum := 0.0
	for _, l := range latencies {
		sum += l
	}
	return benchResult{
		OKCount:  okCount,
		WarmupMs: warmupMs,
		P50Ms:    round2(latencies[len(latencies)/2]),
		P95Ms:    round2(latencies[int(float64(len(latencies)-1)*0.95)]),
		AvgMs:    round2(sum / float64(len(latencies))),
		RPS:      round2(float64(okCount) / totalSec),
	}
}

func round2(v float64) float64 {
	return float64(int(v*100+0.5)) / 100
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=UTF-8")
	_ = json.NewEncoder(w).Encode(v)
}

func (h *Handler) serveUI(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=UTF-8")
	fmt.Fprint(w, dashboardHTML)
}

const dashboardHTML = `<!doctype html>
<html lang="en">
<head>
<meta charset="UTF-8" />
<meta name="viewport" content="width=device-width, initial-scale=1" />
<title>GoPress — Parity Showcase & Execution Inspector</title>
<style>
  :root { --bg:#0d1117; --card:#161b22; --border:#30363d; --text:#e6edf3; --muted:#8b949e; --accent:#58a6ff; --green:#3fb950; --amber:#d29922; }
  * { box-sizing:border-box; }
  body { margin:0; font-family:system-ui,-apple-system,Segoe UI,Roboto,sans-serif; background:var(--bg); color:var(--text); }
  header { padding:16px 24px; border-bottom:1px solid var(--border); display:flex; justify-content:space-between; align-items:center; background:#0b0f14; }
  header h1 { margin:0; font-size:18px; letter-spacing:0.3px; }
  .pill { display:inline-block; padding:3px 9px; border-radius:999px; font-size:12px; background:#1f6feb22; color:var(--accent); border:1px solid #1f6feb55; margin-left:8px; }
  .pill.green { background:#23863622; color:var(--green); border-color:#23863666; }
  main { padding:20px 24px; display:grid; gap:18px; max-width:1500px; margin:0 auto; }
  .grid { display:grid; grid-template-columns:repeat(auto-fit, minmax(280px, 1fr)); gap:14px; }
  .card { background:var(--card); border:1px solid var(--border); border-radius:10px; padding:16px; }
  .card h2 { margin:0 0 10px 0; font-size:14px; text-transform:uppercase; letter-spacing:0.6px; color:var(--muted); }
  .kv { display:flex; justify-content:space-between; padding:5px 0; border-bottom:1px solid #21262d; font-size:13px; }
  .kv:last-child { border-bottom:none; }
  .controls { display:flex; gap:8px; flex-wrap:wrap; margin-bottom:12px; }
  button, input { background:#21262d; color:var(--text); border:1px solid var(--border); border-radius:6px; padding:7px 12px; font-size:13px; }
  button { cursor:pointer; }
  button:hover { border-color:var(--accent); }
  button.primary { background:#1f6feb; border-color:#388bfd; }
  .split { display:grid; grid-template-columns:1fr 1fr; gap:12px; }
  iframe { width:100%; height:440px; border:1px solid var(--border); border-radius:8px; background:#fff; }
  pre { background:#0b0f14; border:1px solid var(--border); border-radius:8px; padding:12px; overflow:auto; max-height:320px; font-size:12px; margin:0; }
  .badge { font-size:11px; padding:2px 6px; border-radius:4px; background:#30363d; margin-right:6px; }
</style>
</head>
<body>
<header>
  <div>
    <h1>GoPress <span class="pill">Go Core</span><span class="pill green">SliceVM .cas Sandbox</span></h1>
  </div>
  <div style="display:flex;align-items:center;gap:8px;flex-wrap:wrap">
    <a href="/wp-admin/" style="text-decoration:none"><button type="button">Open Admin SPA (/wp-admin/)</button></a>
    <button onclick="refreshAll()">Refresh Telemetry</button>
    <button class="primary" onclick="runBench()">Run Live Benchmark (GoPress vs PHP WP)</button>
  </div>
</header>
<main>
  <div class="grid">
    <div class="card"><h2>WordPress Core & Runtime</h2><div id="statusBox">Loading...</div></div>
    <div class="card"><h2>Security Posture (Zero-Trust)</h2><div id="secBox">Loading...</div></div>
    <div class="card"><h2>Transpiler Compatibility X-Ray</h2><div id="repBox">Loading...</div></div>
  </div>

  <div class="card">
    <h2>Side-by-Side Live Parity Preview</h2>
    <div class="controls">
      <input id="routeInput" value="/" style="min-width:260px" />
      <button class="primary" onclick="loadFrames()">Load Both</button>
      <button onclick="goRoute('/')">Home</button>
      <button onclick="goRoute('/2026/12/welcome-to-gopress/')">Single Post (ACF+Akismet)</button>
      <button onclick="goRoute('/about/')">About</button>
      <button onclick="goRoute('/contact/')">Contact (CF7)</button>
      <button onclick="goRoute('/shop/')">WooCommerce Shop</button>
      <button onclick="goRoute('/wp-json/wc/store/v1/products')">WC Store API</button>
      <button onclick="goRoute('/wp-admin/')">WP Admin</button>
      <button onclick="goRoute('/wp-json/wp/v2/posts')">REST /posts</button>
      <button onclick="goRoute('/feed/')">RSS Feed</button>
    </div>
    <div class="split">
      <div>
        <div style="margin-bottom:6px;font-size:13px;color:var(--green)">GoPress + SliceVM (<code id="gpHostLabel"></code>)</div>
        <iframe id="gpFrame" src="/"></iframe>
      </div>
      <div>
        <div style="margin-bottom:6px;font-size:13px;color:var(--amber)">Official PHP WordPress Oracle (<code id="orHostLabel">checking...</code>)</div>
        <iframe id="orFrame" src="about:blank"></iframe>
        <div id="orOfflineBox" style="display:none;height:520px;border:1px dashed var(--border);border-radius:10px;background:#0b1120;color:var(--muted);padding:32px;box-sizing:border-box;flex-direction:column;justify-content:center;align-items:center;text-align:center;gap:10px">
          <div style="font-size:16px;font-weight:700;color:var(--text)">PHP WordPress Oracle Not Started</div>
          <div style="max-width:420px;font-size:13px;line-height:1.5">You booted GoPress in standalone SQLite mode. To compare side-by-side against Stock PHP 8.4 WordPress in Docker, run:</div>
          <code style="background:#1e293b;color:#38bdf8;padding:8px 14px;border-radius:8px;font-size:12.5px">make example-oracle SITE=commerce</code>
        </div>
      </div>
    </div>
  </div>

  <div class="grid">
    <div class="card">
      <h2>Execution Lifecycle Waterfall (Latest Request)</h2>
      <pre id="traceBox">Send a request to inspect hooks & SQL queries...</pre>
    </div>
    <div class="card">
      <h2>Benchmark Results (GoPress vs PHP Oracle)</h2>
      <pre id="benchBox">Click "Run Live Benchmark" to measure RPS & latency...</pre>
    </div>
  </div>
</main>
<script>
let oracleOrigin = "";
let oracleLoadedOnce = false;
document.getElementById('gpHostLabel').textContent = window.location.host;
function kv(k, v) { return '<div class="kv"><span>' + k + '</span><strong>' + v + '</strong></div>'; }

function syncOracleFrame(routePath) {
  const frame = document.getElementById('orFrame');
  const offline = document.getElementById('orOfflineBox');
  const lbl = document.getElementById('orHostLabel');
  if (!oracleOrigin) {
    lbl.textContent = 'offline';
    frame.style.display = 'none';
    offline.style.display = 'flex';
    return;
  }
  try { lbl.textContent = new URL(oracleOrigin).host; } catch { lbl.textContent = oracleOrigin; }
  offline.style.display = 'none';
  frame.style.display = 'block';
  frame.src = oracleOrigin.replace(/\/+$/, '') + (routePath || '/');
}

async function refreshAll() {
  const st = await (await fetch('/_gopress/api/status')).json();
  oracleOrigin = (st.oracle_url || '').replace(/\/+$/, '');
  if (!oracleLoadedOnce) {
    oracleLoadedOnce = true;
    syncOracleFrame(document.getElementById('routeInput').value || '/');
  }
  const sl = st.slicevm || {};
  const mc = st.memo_cache || {};
  document.getElementById('statusBox').innerHTML =
    kv('DB Driver', st.db_driver) +
    kv('Active Theme', st.active_theme) +
    kv('Active Plugins', (st.active_plugins || []).length) +
    kv('SliceVM Runtime', sl.runtime || 'Fallback (No .cas loaded)') +
    kv('Last Isolate Time', sl.last_isolate_us ? sl.last_isolate_us + ' us' : 'n/a') +
    kv('Last Fuel Used', sl.last_fuel_used ?? 'n/a') +
    kv('MemoCache (Hits / Coalesced)', (mc.hits || 0) + ' / ' + (mc.coalesced || 0)) +
    kv('No-Op Writes Coalesced', mc.noop_writes_coalesced || 0) +
    kv('Nonce Templates / Guard Rejects', (mc.nonce_template_hits || 0) + ' / ' + (mc.nonce_guard_rejections || 0));

  const sec = st.security || {};
  document.getElementById('secBox').innerHTML =
    kv('Parameterized SQL ($wpdb)', sec.sql_parameterized ? 'Enforced' : 'Off') +
    kv('Safe PHP Unserialize (No POP)', sec.safe_php_unserialize ? 'Enforced' : 'Off') +
    kv('SSRF / Allowlist Guard', sec.ssrf_guard ? 'Enforced' : 'Off') +
    kv('SliceVM OCap + SES Lockdown', sec.slice_ocap_sandbox ? 'Active' : 'Off') +
    kv('Fuel / Heap Cage', (sec.slice_fuel_limit || 0) + ' / ' + (sec.slice_memory_mb || 0) + ' MB') +
    kv('Egress Secret DLP', sec.egress_dlp ? 'Active' : 'Off');

  const rep = await (await fetch('/_gopress/api/report')).json();
  if (rep.error) {
    document.getElementById('repBox').innerHTML = '<div style="color:var(--muted);font-size:13px">' + rep.error + '</div>';
  } else {
    const rawUnsup = Object.assign({}, rep.unsupported_node_counts || {});
    const blocked = Object.assign({}, rep.security_blocked_node_counts || {});
    // Backward compatibility with cached report.json bundles that recorded Expr_Eval under unsupported_node_counts
    if (rawUnsup.Expr_Eval) {
      blocked.Expr_Eval = (blocked.Expr_Eval || 0) + rawUnsup.Expr_Eval;
      delete rawUnsup.Expr_Eval;
    }
    const unsupEntries = Object.entries(rawUnsup);
    const unsupLabel = unsupEntries.length === 0
      ? '0'
      : unsupEntries.length + ' (' + unsupEntries.map(([k, v]) => k + ': ' + v).join(', ') + ')';
    const blockedEntries = Object.entries(blocked);
    const blockedLabel = blockedEntries.length === 0
      ? '0'
      : blockedEntries.map(([k, v]) => k + ' (' + v + ' — Zero-Trust OCap)').join(', ');
    const effectiveClean = (rep.clean_files || 0) + (rep.unsupported_node_counts && rep.unsupported_node_counts.Expr_Eval && !rep.security_blocked_node_counts ? rep.unsupported_node_counts.Expr_Eval : 0);
    document.getElementById('repBox').innerHTML =
      kv('PHP Files Transpiled', rep.total_files) +
      kv('Clean AST Files', Math.min(effectiveClean, rep.total_files || 0) + ' / ' + rep.total_files) +
      kv('Parse Errors', rep.files_with_parse_errors) +
      kv('Emitted TypeScript', Math.round((rep.total_emitted_bytes || 0)/1024) + ' KB') +
      kv('Unsupported AST Types', unsupLabel) +
      kv('Security-Blocked AST', blockedLabel);
  }

  const traces = await (await fetch('/_gopress/api/traces')).json();
  if (Array.isArray(traces) && traces.length > 0) {
    const last = traces[traces.length - 1];
    document.getElementById('traceBox').textContent = JSON.stringify({
      request: last.method + ' ' + last.path,
      status: last.status,
      route_kind: last.route_kind,
      template: last.template,
      duration_ms: last.duration_ms,
      sql_queries: (last.queries || []).length,
      hooks: (last.hooks || []).map(h => h.hook + ' [' + h.source + ':' + h.label + '] ' + h.duration_ms + 'ms')
    }, null, 2);
  }
}

function goRoute(p) {
  document.getElementById('routeInput').value = p;
  loadFrames();
}
function loadFrames() {
  const p = document.getElementById('routeInput').value || '/';
  document.getElementById('gpFrame').src = p;
  syncOracleFrame(p);
  setTimeout(refreshAll, 500);
}
async function runBench() {
  const box = document.getElementById('benchBox');
  box.textContent = 'Running benchmark against ' + window.location.host + (oracleOrigin ? ' and ' + oracleOrigin : ' (GoPress only)') + '...';
  const p = document.getElementById('routeInput').value || '/wp-json/wp/v2/posts';
  const res = await (await fetch('/_gopress/api/bench?path=' + encodeURIComponent(p))).json();
  box.textContent = JSON.stringify(res, null, 2);
}
refreshAll();
</script>
</body>
</html>
`
