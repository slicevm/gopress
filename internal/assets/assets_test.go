package assets

import (
	"strings"
	"testing"
)

func TestAssetDependencySortingAndLocalization(t *testing.T) {
	q := NewQueue()
	q.RegisterScript("jquery", "/wp-includes/js/jquery/jquery.min.js", nil, "3.7.1", false)
	q.EnqueueScript("app", "/wp-content/plugins/demo/app.js", []string{"jquery"}, "1.0", false)
	q.LocalizeScript("app", "demoConfig", map[string]any{"restUrl": "/wp-json/demo/v1"})

	out := q.RenderScripts(false)
	jqPos := strings.Index(out, "jquery.min.js")
	appPos := strings.Index(out, "app.js")
	if jqPos < 0 || appPos < 0 || jqPos >= appPos {
		t.Fatalf("expected jquery before app in output:\n%s", out)
	}
	if !strings.Contains(out, `var demoConfig = {"restUrl":"/wp-json/demo/v1"};`) {
		t.Fatalf("missing localized script payload:\n%s", out)
	}
}

func TestRegisterDefaultWordPressAssets(t *testing.T) {
	q := NewQueue()
	q.RegisterDefaultWordPressAssets("http://127.0.0.1:8099")
	q.EnqueueScript("wc-settings", "http://127.0.0.1:8099/wp-content/plugins/woocommerce/wc-settings.js", []string{"wp-hooks", "wp-i18n"}, "1.0", false)

	out := q.RenderScripts(false)
	hooksPos := strings.Index(out, "/wp-includes/js/dist/hooks.min.js")
	i18nPos := strings.Index(out, "/wp-includes/js/dist/i18n.min.js")
	wcPos := strings.Index(out, "wc-settings.js")
	if hooksPos < 0 || i18nPos < 0 || wcPos < 0 || !(hooksPos < i18nPos && i18nPos < wcPos) {
		t.Fatalf("expected hooks -> i18n -> wc-settings topological order, got:\n%s", out)
	}
}
