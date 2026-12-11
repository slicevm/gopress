package observability

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gopress/gopress/internal/config"
	"github.com/gopress/gopress/internal/db"
	"github.com/gopress/gopress/internal/lifecycle"
	"github.com/gopress/gopress/internal/security"
)

func TestHealthzReadyzAndPrometheusMetrics(t *testing.T) {
	ctx := context.Background()
	wpdb, err := db.Open("sqlite", ":memory:", "wp_")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = wpdb.Close() })
	_ = wpdb.InitSQLiteSchema(ctx)

	cfg := config.FromEnv()
	cfg.MailHost = ""
	eng, err := lifecycle.NewEngine(ctx, cfg, wpdb)
	if err != nil {
		t.Fatal(err)
	}

	security.DefaultAudit().Record(security.AuditEvent{
		EventType:  "ocap_mail",
		PluginSlug: "test-plugin",
		Capability: "allow_mail",
		Action:     "blocked",
		Detail:     "test denial",
	})

	h := NewHandler(eng, nil)

	// /healthz
	wH := httptest.NewRecorder()
	h.ServeHealthz(wH, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if wH.Code != 200 || !strings.Contains(wH.Body.String(), `"status":"ok"`) {
		t.Fatalf("unexpected /healthz: %d %s", wH.Code, wH.Body.String())
	}

	// /readyz
	wR := httptest.NewRecorder()
	h.ServeReadyz(wR, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if wR.Code != 200 || !strings.Contains(wR.Body.String(), `"db_ok":true`) {
		t.Fatalf("unexpected /readyz: %d %s", wR.Code, wR.Body.String())
	}

	// /metrics
	wM := httptest.NewRecorder()
	h.ServeMetrics(wM, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if wM.Code != 200 {
		t.Fatalf("unexpected /metrics status: %d", wM.Code)
	}
	body := wM.Body.String()
	for _, want := range []string{
		"gopress_uptime_seconds",
		"gopress_go_alloc_bytes",
		"gopress_page_cache_events_total",
		"gopress_object_cache_events_total",
		`gopress_security_audit_events_total{event_type="ocap_mail"}`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("expected /metrics to contain %q", want)
		}
	}
}
