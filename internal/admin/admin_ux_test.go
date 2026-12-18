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

func TestAdminScriptDeduplicationAndStandaloneCSSPrimitives(t *testing.T) {
	res := &lifecycle.AdminPageResult{
		Found: true,
		Scripts: []lifecycle.EnqueuedAsset{
			{Handle: "wp-private-apis", Src: "/wp-includes/js/dist/private-apis.min.js", InFooter: false},
			{Handle: "wp-data", Src: "/wp-includes/js/dist/data.min.js", Deps: []string{"wp-private-apis"}, InFooter: true},
			{Handle: "wp-core-data", Src: "/wp-includes/js/dist/core-data.min.js", Deps: []string{"wp-data"}, InFooter: true},
			{Handle: "plugin-app", Src: "/wp-content/plugins/sample/app.js", Deps: []string{"plugin-lib", "wp-commands", "wp-core-data"}, InFooter: false},
			{Handle: "plugin-lib", Src: "/wp-content/plugins/sample/lib.js", InFooter: true},
		},
	}
	head, emitted := renderPluginAssetsHeadTracked(res, "nonce-456")
	footer := renderPluginAssetsFooter(res, emitted)
	combined := head + "\n" + footer

	// Core scripts MUST be emitted ONCE (never duplicated between head and footer -> prevents Yjs / private-apis crashes)
	for _, src := range []string{"/private-apis.min.js", "/data.min.js", "/rich-text.min.js", "/components.min.js", "/preferences.min.js", "/commands.min.js", "/block-editor.min.js", "/core-data.min.js"} {
		if cnt := strings.Count(combined, src); cnt != 1 {
			t.Errorf("expected %q emitted exactly once across head+footer, got %d", src, cnt)
		}
	}
	// Canonical WordPress dependency ordering:
	// data -> rich-text -> components -> preferences -> commands -> block-editor -> core-data
	order := []string{
		"/private-apis.min.js",
		"/data.min.js",
		"/rich-text.min.js",
		"/components.min.js",
		"/preferences.min.js",
		"/commands.min.js",
		"/block-editor.min.js",
		"/core-data.min.js",
	}
	for i := 0; i < len(order)-1; i++ {
		a, b := strings.Index(combined, order[i]), strings.Index(combined, order[i+1])
		if a < 0 || b < 0 || a >= b {
			t.Fatalf("core script order violation: %s (%d) must precede %s (%d)", order[i], a, order[i+1], b)
		}
	}
	// Plugin dependency promoted to head and emitted BEFORE dependent plugin script
	libIdx := strings.Index(head, "/sample/lib.js")
	appIdx := strings.Index(head, "/sample/app.js")
	if libIdx < 0 || appIdx < 0 || libIdx >= appIdx {
		t.Fatalf("expected plugin-lib promoted to head before plugin-app: lib=%d app=%d", libIdx, appIdx)
	}
	if strings.Contains(footer, "/sample/lib.js") {
		t.Fatalf("promoted plugin-lib must not be re-emitted in footer")
	}

	// Standalone renderAdminShell must include .nav-tab and .hidden primitives
	shell := renderAdminShell("Site", "Settings", "plugins", nil, "", "<div class=\"wrap\"></div>")
	for _, css := range []string{".nav-tab-wrapper", ".nav-tab-active", ".hidden, .hide-if-js"} {
		if !strings.Contains(shell, css) {
			t.Errorf("standalone renderAdminShell missing WP core CSS rule %q", css)
		}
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

	gotFull := menuURLFor(lifecycle.AdminMenuItem{
		Slug:       "http://127.0.0.1:8099/wp-admin/admin.php?page=elementor-app&ver=4.0.0#/kit-library",
		ParentSlug: "elementor",
	})
	if gotFull != "/wp-admin/admin.php?page=elementor-app&ver=4.0.0#/kit-library" {
		t.Fatalf("menuURLFor(full-url) = %q", gotFull)
	}
}

func TestEmbeddedNavigateBridgeAndLodashInit(t *testing.T) {
	if !isNonPluginAdminURL("/wp-admin/edit.php?post_type=shop_coupon") {
		t.Fatalf("expected edit.php?post_type=shop_coupon to be classified as non-plugin core SPA route")
	}
	if isNonPluginAdminURL("/wp-admin/admin.php?page=wc-settings") {
		t.Fatalf("expected admin.php?page=wc-settings to be classified as plugin route")
	}
	if got := navTargetIDForMenuSlug("edit.php?post_type=elementor_library"); got != "cpt:elementor_library" {
		t.Fatalf("navTargetIDForMenuSlug(cpt) = %q, want cpt:elementor_library", got)
	}

	var b strings.Builder
	emitCoreScriptDeps(&b, []lifecycle.EnqueuedAsset{{Handle: "wc-admin-app", Src: "/app.js", Deps: []string{"lodash", "wp-date"}}}, "nonce123")
	out := b.String()
	if !strings.Contains(out, "window.lodash = _.noConflict();") {
		t.Fatalf("expected lodash noConflict init script after lodash.min.js, got:\n%s", out)
	}
	if !strings.Contains(out, "wp.date.setSettings") {
		t.Fatalf("expected wp-date settings init script, got:\n%s", out)
	}
}
