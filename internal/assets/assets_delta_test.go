package assets

import (
	"strings"
	"testing"
)

func TestQueueDeltaCaptureAndReplay(t *testing.T) {
	orig := NewQueue()
	orig.EnqueueStyle("base-css", "/base.css", nil, "1.0", "all")

	mark := orig.Mark()
	orig.RegisterStyle("widget-dep", "/dep.css", nil, "1.0", "screen")
	orig.EnqueueStyle("widget-css", "/widget.css", []string{"widget-dep"}, "2.0", "all")
	orig.AddInlineStyle("widget-css", ".hero{color:red}")
	orig.RegisterScript("widget-core", "/core.js", nil, "1.0", false)
	orig.EnqueueScript("widget-js", "/widget.js", []string{"widget-core"}, "2.0", true)
	orig.AddInlineScript("widget-js", "window.__pre=1;", "before")
	orig.AddInlineScript("widget-js", "window.__post=2;", "after")
	orig.LocalizeScript("widget-js", "WidgetCfg", map[string]any{"id": 42, "mode": "live"})

	delta := orig.OpsSince(mark)
	if len(delta) != 8 {
		t.Fatalf("expected 8 delta ops, got %d", len(delta))
	}

	replayed := NewQueue()
	replayed.EnqueueStyle("base-css", "/base.css", nil, "1.0", "all")
	replayed.ReplayOps(delta)

	gotHead, wantHead := replayed.RenderStyles()+replayed.RenderScripts(false), orig.RenderStyles()+orig.RenderScripts(false)
	if gotHead != wantHead {
		t.Fatalf("RenderHead mismatch:\ngot:\n%s\nwant:\n%s", gotHead, wantHead)
	}
	gotFoot, wantFoot := replayed.RenderScripts(true), orig.RenderScripts(true)
	if gotFoot != wantFoot {
		t.Fatalf("RenderFooter mismatch:\ngot:\n%s\nwant:\n%s", gotFoot, wantFoot)
	}
	if !strings.Contains(gotHead, ".hero{color:red}") {
		t.Fatalf("missing replayed inline style in RenderHead")
	}
	if !strings.Contains(gotFoot, "WidgetCfg") || !strings.Contains(gotFoot, "window.__post=2;") {
		t.Fatalf("missing replayed localized/inline script in RenderFooter")
	}
}
