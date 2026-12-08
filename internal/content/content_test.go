package content

import (
	"context"
	"strings"
	"testing"
)

func TestFormattingAndSecurityEscaping(t *testing.T) {
	if got := EscURL("javascript:alert(1)"); got != "" {
		t.Fatalf("EscURL must block javascript: scheme, got %q", got)
	}
	if got := EscURL("https://example.com/a?x=1&y=2"); got != "https://example.com/a?x=1&amp;y=2" {
		t.Fatalf("unexpected EscURL: %q", got)
	}
	if got := SanitizeTitle("Hello, World! GoPress_2026"); got != "hello-world-gopress-2026" {
		t.Fatalf("unexpected slug: %q", got)
	}
	if got := WPAutop("Line 1\n\nLine 2"); !strings.Contains(got, "<p>Line 1</p>") || !strings.Contains(got, "<p>Line 2</p>") {
		t.Fatalf("unexpected wpautop: %q", got)
	}
}

func TestShortcodesAndBlocks(t *testing.T) {
	ctx := context.Background()
	sc := NewShortcodeRegistry()
	sc.Add("contact-form-7", func(_ context.Context, atts map[string]string, _ string, _ string) (string, error) {
		return `<form data-id="` + atts["id"] + `" data-title="` + atts["title"] + `"></form>`, nil
	})
	sc.Add("wrap", func(_ context.Context, _ map[string]string, inner string, _ string) (string, error) {
		return "<div>" + inner + "</div>", nil
	})

	in := `Before [contact-form-7 id="5" title="GoPress Contact Form"] [[contact-form-7 id="escaped"]] [wrap]hi[/wrap]`
	out, err := sc.DoShortcode(ctx, in)
	if err != nil {
		t.Fatalf("do_shortcode: %v", err)
	}
	if !strings.Contains(out, `<form data-id="5" data-title="GoPress Contact Form"></form>`) {
		t.Fatalf("missing rendered shortcode: %s", out)
	}
	if !strings.Contains(out, `[contact-form-7 id="escaped"]`) {
		t.Fatalf("escaped shortcode not preserved: %s", out)
	}
	if !strings.Contains(out, `<div>hi</div>`) {
		t.Fatalf("enclosing shortcode failed: %s", out)
	}

	br := NewBlockRegistry()
	br.Register("core/site-title", func(_ context.Context, _ map[string]any, _ string, _ Block) (string, error) {
		return `<h1>GoPress</h1>`, nil
	})
	blockSrc := "<!-- wp:group --><div class=\"wp-block-group\"><!-- wp:site-title /--><!-- wp:paragraph --><p>Hello</p><!-- /wp:paragraph --></div><!-- /wp:group -->"
	rendered, err := br.DoBlocks(ctx, blockSrc)
	if err != nil {
		t.Fatalf("do_blocks: %v", err)
	}
	if rendered != `<div class="wp-block-group"><h1>GoPress</h1><p>Hello</p></div>` {
		t.Fatalf("unexpected block output: %q", rendered)
	}
}
