package admin

import (
	"strings"
	"testing"

	"github.com/gopress/gopress/internal/lifecycle"
)

func TestExtractDollyQuoteIsolatesDollyParagraph(t *testing.T) {
	notices := `<style>#dolly { float: right; }</style>` +
		`<div class="notice notice-error"><p>You have installed a development version of WooCommerce.</p></div>` +
		`<p id='dolly'><span class="screen-reader-text">Quote from Hello Dolly song, by Jerry Herman: </span><span dir="ltr" lang="en">Hello, Dolly</span></p>` +
		`<div class="notice notice-warning"><p>Another unrelated plugin notice.</p></div>`

	got := extractDollyQuote(notices)
	if got != "Hello, Dolly" {
		t.Fatalf("expected isolated lyric %q, got %q", "Hello, Dolly", got)
	}
	if strings.Contains(got, "WooCommerce") || strings.Contains(got, "unrelated") {
		t.Fatalf("unrelated admin notices bled into dolly quote: %q", got)
	}

	if empty := extractDollyQuote(`<div class="notice notice-error"><p>No dolly here</p></div>`); empty != "" {
		t.Fatalf("expected empty quote when #dolly absent, got %q", empty)
	}
}

func TestCoreAssetDependencyGraphResolution(t *testing.T) {
	res := &lifecycle.AdminPageResult{
		Scripts: []lifecycle.EnqueuedAsset{
			{
				Handle: "plugin-app",
				Src:    "/wp-content/plugins/example/app.js",
				Deps:   []string{"wp-components", "wp-api-fetch", "wp-color-picker"},
			},
		},
	}

	head := renderPluginAssetsHead(res, "test-nonce-123")

	mustContain := []string{
		"/wp-includes/css/dashicons.min.css",
		"/wp-includes/css/dist/components/style.min.css",
		"/wp-admin/css/color-picker.min.css",
		"/wp-includes/js/dist/vendor/react.min.js",
		"/wp-includes/js/dist/vendor/react-dom.min.js",
		"/wp-includes/js/dist/element.min.js",
		"/wp-includes/js/dist/private-apis.min.js",
		"/wp-includes/js/dist/components.min.js",
		"/wp-includes/js/dist/api-fetch.min.js",
		"createNonceMiddleware(\"test-nonce-123\")",
		"/wp-admin/js/iris.min.js",
		"/wp-admin/js/color-picker.min.js",
		"/wp-content/plugins/example/app.js",
	}
	for _, needle := range mustContain {
		if !strings.Contains(head, needle) {
			t.Errorf("expected head assets to contain %q", needle)
		}
	}

	// Verify topological ordering: react before wp-element before wp-components before plugin-app,
	// and wp-private-apis BEFORE both wp-api-fetch and wp-compose (WordPress 6.7+ requirement).
	idxReact := strings.Index(head, "react.min.js")
	idxElem := strings.Index(head, "element.min.js")
	idxPriv := strings.Index(head, "private-apis.min.js")
	idxApiFetch := strings.Index(head, "api-fetch.min.js")
	idxCompose := strings.Index(head, "compose.min.js")
	idxComp := strings.Index(head, "components.min.js")
	idxApp := strings.Index(head, "/wp-content/plugins/example/app.js")
	if !(idxReact < idxElem && idxElem < idxComp && idxComp < idxApp) {
		t.Fatalf("core scripts emitted out of topological order: react=%d elem=%d comp=%d app=%d",
			idxReact, idxElem, idxComp, idxApp)
	}
	if !(idxPriv >= 0 && idxPriv < idxApiFetch && idxPriv < idxCompose) {
		t.Fatalf("wp-private-apis must load before api-fetch and compose: priv=%d apiFetch=%d compose=%d",
			idxPriv, idxApiFetch, idxCompose)
	}
}

func TestFormatEmbeddedNoticesCollapsesMultiErrorStacks(t *testing.T) {
	single := `<div class="notice notice-success"><p>Settings saved.</p></div>`
	if got := formatEmbeddedNotices(single); strings.Contains(got, "<details") {
		t.Fatalf("single notice should not collapse: %s", got)
	}

	multi := `<div class="notice notice-error"><p>Err 1</p></div>` +
		`<div class="notice notice-error"><p>Err 2</p></div>` +
		`<div class="notice notice-warning"><p>Warn 3</p></div>`
	got := formatEmbeddedNotices(multi)
	if !strings.Contains(got, `<details class="gopress-notices-collapse">`) || !strings.Contains(got, "3 System Notices") {
		t.Fatalf("expected 3 notices collapsed into disclosure bar, got: %s", got)
	}
}

func TestMenuURLForPreservesQueryCarryingSlugs(t *testing.T) {
	got := menuURLFor(lifecycle.AdminMenuItem{
		Slug:       "wc-admin&path=/extensions",
		ParentSlug: "woocommerce",
	})
	want := "/wp-admin/admin.php?page=wc-admin&path=/extensions"
	if got != want {
		t.Fatalf("menuURLFor(&-slug) = %q, want %q", got, want)
	}

	gotSimple := menuURLFor(lifecycle.AdminMenuItem{
		Slug:       "wpcf7-integration",
		ParentSlug: "wpcf7",
	})
	if gotSimple != "/wp-admin/admin.php?page=wpcf7-integration" {
		t.Fatalf("menuURLFor(simple) = %q", gotSimple)
	}
}
