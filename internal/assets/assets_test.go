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
