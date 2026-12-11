package observability

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/gopress/gopress/internal/lifecycle"
	gpruntime "github.com/gopress/gopress/internal/runtime"
	"github.com/gopress/gopress/internal/security"
)

// Handler serves Prometheus-format /metrics plus Kubernetes-compatible /healthz and /readyz probes.
type Handler struct {
	engine     *lifecycle.Engine
	sandboxMgr *gpruntime.SandboxManager
	startTime  time.Time
	token      string
}

// NewHandler constructs an observability handler wired to GoPress Engine and SandboxManager.
func NewHandler(eng *lifecycle.Engine, mgr *gpruntime.SandboxManager) *Handler {
	return &Handler{
		engine:     eng,
		sandboxMgr: mgr,
		startTime:  time.Now(),
		token:      strings.TrimSpace(os.Getenv("GOPRESS_METRICS_TOKEN")),
	}
}

// Register mounts /healthz, /readyz, and /metrics on mux.
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("/healthz", h.ServeHealthz)
	mux.HandleFunc("/readyz", h.ServeReadyz)
	mux.HandleFunc("/metrics", h.ServeMetrics)
}

// ServeHealthz reports process liveness (HTTP 200 OK).
func (h *Handler) ServeHealthz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprintf(w, `{"status":"ok","uptime_seconds":%.1f}`, time.Since(h.startTime).Seconds())
}

// ServeReadyz checks live DB connectivity and warm sandbox readiness (HTTP 200 or 503).
func (h *Handler) ServeReadyz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()

	dbOK := true
	dbErr := ""
	if h.engine != nil && h.engine.WPDB != nil {
		if _, err := h.engine.WPDB.GetVar(ctx, "SELECT 1"); err != nil {
			dbOK = false
			dbErr = err.Error()
		}
	}

	warmSandboxes := 0
	if h.sandboxMgr != nil {
		for _, sb := range h.sandboxMgr.ListSandboxes() {
			if sb.WarmReady {
				warmSandboxes++
			}
		}
	}

	w.Header().Set("Content-Type", "application/json")
	if !dbOK {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = fmt.Fprintf(w, `{"status":"not_ready","db_ok":false,"error":%q}`, dbErr)
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprintf(w, `{"status":"ready","db_ok":true,"warm_sandboxes":%d}`, warmSandboxes)
}

// ServeMetrics emits Prometheus 0.0.4 text exposition format metrics.
func (h *Handler) ServeMetrics(w http.ResponseWriter, r *http.Request) {
	if h.token != "" {
		authHdr := strings.TrimSpace(r.Header.Get("Authorization"))
		if authHdr != "Bearer "+h.token {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
	}

	var b strings.Builder
	b.WriteString("# HELP gopress_uptime_seconds Seconds since GoPress server started.\n")
	b.WriteString("# TYPE gopress_uptime_seconds gauge\n")
	fmt.Fprintf(&b, "gopress_uptime_seconds %.3f\n", time.Since(h.startTime).Seconds())

	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	b.WriteString("# HELP gopress_go_alloc_bytes Current Go heap bytes allocated.\n")
	b.WriteString("# TYPE gopress_go_alloc_bytes gauge\n")
	fmt.Fprintf(&b, "gopress_go_alloc_bytes %d\n", ms.Alloc)
	b.WriteString("# HELP gopress_go_goroutines Current number of Go goroutines.\n")
	b.WriteString("# TYPE gopress_go_goroutines gauge\n")
	fmt.Fprintf(&b, "gopress_go_goroutines %d\n", runtime.NumGoroutine())

	if h.engine != nil {
		if h.engine.PageCache != nil {
			pc := h.engine.PageCache.Stats()
			b.WriteString("# HELP gopress_page_cache_events_total Full-page edge cache events by result.\n")
			b.WriteString("# TYPE gopress_page_cache_events_total counter\n")
			fmt.Fprintf(&b, "gopress_page_cache_events_total{result=\"hit\"} %d\n", pc.Hits)
			fmt.Fprintf(&b, "gopress_page_cache_events_total{result=\"miss\"} %d\n", pc.Misses)
			fmt.Fprintf(&b, "gopress_page_cache_events_total{result=\"bypass\"} %d\n", pc.Bypasses)
			fmt.Fprintf(&b, "gopress_page_cache_events_total{result=\"purge\"} %d\n", pc.Purges)
		}
		if h.engine.Cache != nil {
			oc := h.engine.Cache.Stats()
			b.WriteString("# HELP gopress_object_cache_events_total WordPress object cache hits and misses.\n")
			b.WriteString("# TYPE gopress_object_cache_events_total counter\n")
			fmt.Fprintf(&b, "gopress_object_cache_events_total{result=\"hit\"} %d\n", oc.Hits)
			fmt.Fprintf(&b, "gopress_object_cache_events_total{result=\"miss\"} %d\n", oc.Misses)
			b.WriteString("# HELP gopress_object_cache_entries Current cached entries.\n")
			b.WriteString("# TYPE gopress_object_cache_entries gauge\n")
			fmt.Fprintf(&b, "gopress_object_cache_entries %d\n", oc.Entries)
		}
	}

	if h.sandboxMgr != nil {
		sbs := h.sandboxMgr.ListSandboxes()
		warmCount := 0
		b.WriteString("# HELP gopress_sandbox_calls_total Total RPC calls executed per sandbox.\n")
		b.WriteString("# TYPE gopress_sandbox_calls_total counter\n")
		for _, sb := range sbs {
			if sb.WarmReady {
				warmCount++
			}
			fmt.Fprintf(&b, "gopress_sandbox_calls_total{slug=%q,kind=%q} %d\n", sb.Slug, sb.Kind, sb.TotalCalls)
		}
		b.WriteString("# HELP gopress_sandbox_cas_bytes Size in bytes of each module .cas archive.\n")
		b.WriteString("# TYPE gopress_sandbox_cas_bytes gauge\n")
		for _, sb := range sbs {
			fmt.Fprintf(&b, "gopress_sandbox_cas_bytes{slug=%q,kind=%q} %d\n", sb.Slug, sb.Kind, sb.CASBytes)
		}
		b.WriteString("# HELP gopress_sandbox_warm_count Number of currently warm SliceVM sandboxes.\n")
		b.WriteString("# TYPE gopress_sandbox_warm_count gauge\n")
		fmt.Fprintf(&b, "gopress_sandbox_warm_count %d\n", warmCount)
	}

	auditCounts := security.DefaultAudit().Counts()
	if len(auditCounts) > 0 {
		b.WriteString("# HELP gopress_security_audit_events_total Security enforcement events by type.\n")
		b.WriteString("# TYPE gopress_security_audit_events_total counter\n")
		keys := make([]string, 0, len(auditCounts))
		for k := range auditCounts {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(&b, "gopress_security_audit_events_total{event_type=%q} %d\n", k, auditCounts[k])
		}
	}

	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(b.String()))
}
