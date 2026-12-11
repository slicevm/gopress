package admin

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/gopress/gopress/internal/auth"
	"github.com/gopress/gopress/internal/content"
	"github.com/gopress/gopress/internal/lifecycle"
)

type navItem struct {
	ID    string
	Label string
	Href  string
	Icon  string
}

var coreNav = []navItem{
	{"dashboard", "Dashboard", "/wp-admin/", "&#x2302;"},
	{"posts", "Posts", "/wp-admin/edit.php", "&#x270E;"},
	{"pages", "Pages", "/wp-admin/edit.php?post_type=page", "&#x25A4;"},
	{"comments", "Comments", "/wp-admin/edit-comments.php", "&#x2709;"},
	{"themes", "Appearance", "/wp-admin/themes.php", "&#x2726;"},
	{"plugins", "Plugins", "/wp-admin/plugins.php", "&#x2699;"},
	{"users", "Users", "/wp-admin/users.php", "&#x263A;"},
	{"settings", "Settings", "/wp-admin/options-general.php", "&#x2630;"},
}

func renderAdminShell(siteName, pageTitle, activeNav string, user *auth.User, noticesHTML, bodyHTML string) string {
	var nav strings.Builder
	for _, item := range coreNav {
		cls := ""
		if item.ID == activeNav {
			cls = ` class="current"`
		}
		fmt.Fprintf(&nav, `<li%s><a href="%s"><span class="wp-menu-icon">%s</span><span>%s</span></a></li>`,
			cls, item.Href, item.Icon, content.EscHTML(item.Label))
	}

	userLabel := "admin"
	if user != nil && user.DisplayName != "" {
		userLabel = user.DisplayName
	}

	return fmt.Sprintf(`<!doctype html>
<html lang="en-US">
<head>
<meta charset="UTF-8" />
<meta name="viewport" content="width=device-width, initial-scale=1" />
<title>%s &lsaquo; %s &#8212; GoPress Admin</title>
<style>
  * { box-sizing: border-box; }
  body { margin: 0; font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, Oxygen-Sans, Ubuntu, Cantarell, "Helvetica Neue", sans-serif; background: #f0f0f1; color: #1d2327; font-size: 13px; line-height: 1.4; }
  a { color: #2271b1; text-decoration: none; }
  a:hover { color: #135e96; }
  #wpadminbar { position: fixed; top: 0; left: 0; right: 0; height: 32px; background: #1d2327; color: #f0f0f1; display: flex; justify-content: space-between; align-items: center; padding: 0 14px; z-index: 9999; font-size: 13px; }
  #wpadminbar a { color: #f0f0f1; margin-right: 14px; }
  #wpadminbar a:hover { color: #72aee6; }
  #adminmenumain { position: fixed; top: 32px; left: 0; bottom: 0; width: 168px; background: #1d2327; color: #f0f0f1; padding-top: 10px; overflow-y: auto; }
  #adminmenu { list-style: none; margin: 0; padding: 0; }
  #adminmenu li a { display: flex; align-items: center; gap: 8px; padding: 8px 12px; color: #f0f0f1; font-size: 13px; border-left: 4px solid transparent; }
  #adminmenu li a:hover { background: #2c3338; color: #72aee6; }
  #adminmenu li.current a { background: #2271b1; color: #fff; font-weight: 600; border-left-color: #72aee6; }
  .wp-menu-icon { width: 16px; text-align: center; opacity: 0.85; }
  #wpcontent { margin-left: 168px; padding: 48px 24px 32px; }
  .wrap h1 { font-size: 23px; font-weight: 400; margin: 0 0 16px; display: inline-block; }
  .page-title-action { display: inline-block; margin-left: 10px; padding: 4px 10px; border: 1px solid #2271b1; border-radius: 3px; background: #f6f7f7; color: #2271b1; font-size: 13px; font-weight: 600; vertical-align: 2px; }
  .page-title-action:hover { background: #f0f0f1; border-color: #0a4b78; color: #0a4b78; }
  .wp-notices { margin: 0 0 14px; }
  .notice { background: #fff; border: 1px solid #c3c4c7; border-left-width: 4px; padding: 10px 14px; margin: 8px 0; box-shadow: 0 1px 1px rgba(0,0,0,.04); }
  .notice-success { border-left-color: #00a32a; }
  .notice-info { border-left-color: #72aee6; }
  .notice-error { border-left-color: #d63638; }
  #dolly { float: right; margin: 0; padding: 4px 10px; font-size: 12px; color: #50575e; font-style: italic; }
  .postbox-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(300px, 1fr)); gap: 16px; margin-top: 12px; }
  .postbox { background: #fff; border: 1px solid #c3c4c7; box-shadow: 0 1px 1px rgba(0,0,0,.04); }
  .postbox-header { padding: 10px 14px; border-bottom: 1px solid #c3c4c7; font-weight: 600; font-size: 14px; }
  .postbox .inside { padding: 14px; }
  .wp-list-table { width: 100%%; border-collapse: collapse; background: #fff; border: 1px solid #c3c4c7; box-shadow: 0 1px 1px rgba(0,0,0,.04); }
  .wp-list-table th, .wp-list-table td { text-align: left; padding: 10px 12px; border-bottom: 1px solid #f0f0f1; vertical-align: top; }
  .wp-list-table thead th { background: #fff; border-bottom: 1px solid #c3c4c7; font-weight: 600; color: #2c3338; }
  .wp-list-table tbody tr:nth-child(odd) { background: #f6f7f7; }
  .wp-list-table tr.active-plugin { background: #f0f6fc !important; border-left: 4px solid #72aee6; }
  .button, .button-primary { display: inline-block; padding: 6px 14px; border-radius: 3px; font-size: 13px; cursor: pointer; border: 1px solid #2271b1; }
  .button { background: #f6f7f7; color: #2271b1; }
  .button-primary { background: #2271b1; color: #fff; border-color: #2271b1; }
  .button-primary:hover { background: #135e96; }
  .button-link-delete { color: #b32d2e; background: none; border: none; padding: 0; cursor: pointer; font-size: 12px; }
  .form-table { width: 100%%; max-width: 720px; border-collapse: collapse; }
  .form-table th { width: 200px; text-align: left; padding: 12px 10px 12px 0; vertical-align: top; font-weight: 600; }
  .form-table td { padding: 10px 0; }
  input[type="text"], input[type="email"], textarea, select { padding: 6px 10px; border: 1px solid #8c8f94; border-radius: 4px; font-size: 14px; width: 100%%; max-width: 520px; background: #fff; }
  textarea { min-height: 180px; font-family: inherit; }
  .badge { display: inline-block; padding: 2px 7px; border-radius: 3px; font-size: 11px; font-weight: 600; background: #dcdcde; color: #2c3338; }
  .badge.active { background: #00a32a22; color: #007017; }
  .badge.sandbox { background: #2271b122; color: #135e96; }
  .themes-grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(260px, 1fr)); gap: 16px; }
  .theme-card { background: #fff; border: 1px solid #c3c4c7; overflow: hidden; }
  .theme-card.active { border-color: #2271b1; box-shadow: 0 0 0 1px #2271b1; }
  .theme-preview { height: 130px; background: linear-gradient(135deg, #d1e4dd, #28303d); display: flex; align-items: center; justify-content: center; color: #fff; font-weight: 600; font-size: 16px; }
  .theme-footer { padding: 10px 12px; display: flex; justify-content: space-between; align-items: center; }
  .row-actions { font-size: 12px; color: #646970; margin-top: 4px; }
</style>
</head>
<body class="wp-admin">
<div id="wpadminbar">
  <div>
    <a href="/"><strong>%s</strong> (Visit Site)</a>
    <a href="/wp-admin/post-new.php">+ New Post</a>
    <a href="/_gopress/" style="color:#72aee6">GoPress Inspector</a>
  </div>
  <div>
    <span>Howdy, <strong>%s</strong></span>
    <a href="/wp-login.php?action=logout" style="margin-left:12px">Log Out</a>
  </div>
</div>
<div id="adminmenumain">
  <ul id="adminmenu">
    %s
  </ul>
</div>
<div id="wpcontent">
  <div class="wrap">
    <div class="wp-notices">%s</div>
    %s
  </div>
</div>
</body>
</html>`,
		content.EscHTML(pageTitle), content.EscHTML(siteName),
		content.EscHTML(siteName), content.EscHTML(userLabel),
		nav.String(), noticesHTML, bodyHTML)
}

func appendAssetVersion(src, ver string) string {
	if src == "" || ver == "" {
		return src
	}
	u, err := url.Parse(src)
	if err != nil {
		return src
	}
	q := u.Query()
	if q.Get("ver") == "" {
		q.Set("ver", ver)
		u.RawQuery = q.Encode()
	}
	return u.String()
}

type coreScriptDef struct {
	Src  string
	Deps []string
}

// coreWPScripts maps standard WordPress Core script handles to their /wp-includes/js/ paths
// so plugins declaring `deps: ['jquery', 'wp-util', 'underscore', ...]` resolve cleanly.
var coreWPScripts = map[string]coreScriptDef{
	"jquery-core":        {Src: "/wp-includes/js/jquery/jquery.min.js"},
	"jquery-migrate":     {Src: "/wp-includes/js/jquery/jquery-migrate.min.js", Deps: []string{"jquery-core"}},
	"jquery":             {Deps: []string{"jquery-core", "jquery-migrate"}},
	"underscore":         {Src: "/wp-includes/js/underscore.min.js"},
	"backbone":           {Src: "/wp-includes/js/backbone.min.js", Deps: []string{"underscore", "jquery"}},
	"wp-util":            {Src: "/wp-includes/js/wp-util.min.js", Deps: []string{"underscore", "jquery"}},
	"wp-hooks":           {Src: "/wp-includes/js/dist/hooks.min.js"},
	"wp-i18n":            {Src: "/wp-includes/js/dist/i18n.min.js", Deps: []string{"wp-hooks"}},
	"wp-dom-ready":       {Src: "/wp-includes/js/dist/dom-ready.min.js"},
	"wp-url":             {Src: "/wp-includes/js/dist/url.min.js"},
	"wp-api-fetch":       {Src: "/wp-includes/js/dist/api-fetch.min.js", Deps: []string{"wp-hooks", "wp-i18n", "wp-url"}},
	"jquery-ui-core":     {Src: "/wp-includes/js/jquery/ui/core.min.js", Deps: []string{"jquery"}},
	"jquery-ui-mouse":    {Src: "/wp-includes/js/jquery/ui/mouse.min.js", Deps: []string{"jquery-ui-core"}},
	"jquery-ui-sortable": {Src: "/wp-includes/js/jquery/ui/sortable.min.js", Deps: []string{"jquery-ui-core", "jquery-ui-mouse"}},
	"jquery-ui-datepicker": {Src: "/wp-includes/js/jquery/ui/datepicker.min.js", Deps: []string{"jquery-ui-core"}},
}

func emitCoreScriptDeps(b *strings.Builder, scripts []lifecycle.EnqueuedAsset) {
	emitted := make(map[string]bool)
	visiting := make(map[string]bool)
	var emit func(handle string)
	emit = func(handle string) {
		if emitted[handle] || visiting[handle] {
			return
		}
		def, ok := coreWPScripts[handle]
		if !ok {
			return
		}
		visiting[handle] = true
		for _, dep := range def.Deps {
			emit(dep)
		}
		visiting[handle] = false
		emitted[handle] = true
		if def.Src != "" {
			fmt.Fprintf(b, `<script src="%s" id="%s-js"></script>`+"\n", content.EscAttr(def.Src), content.EscAttr(handle))
		}
	}
	for _, sc := range scripts {
		if _, isCore := coreWPScripts[sc.Handle]; isCore && sc.Src == "" {
			emit(sc.Handle)
		}
		for _, dep := range sc.Deps {
			emit(dep)
		}
	}
}

func renderPluginAssetsHead(res *lifecycle.AdminPageResult, restNonce string) string {
	var b strings.Builder
	// Expose standard WordPress admin JS globals (ajaxurl, wpApiSettings, wp.i18n, wp.hooks) for interactive plugin UIs
	fmt.Fprintf(&b, `<script>window.ajaxurl="/wp-admin/admin-ajax.php";window.wpApiSettings={root:"/wp-json/",nonce:%q,versionString:"wp/v2/"};window.wp=window.wp||{};window.wp.i18n=window.wp.i18n||{__:function(t){return t;},_x:function(t){return t;},_n:function(s,p,n){return n===1?s:p;},_nx:function(s,p,n){return n===1?s:p;},sprintf:function(f){var a=Array.prototype.slice.call(arguments,1),i=0;return String(f).replace(/%%[sd]/g,function(){return i<a.length?a[i++]:"";});},setLocaleData:function(){}};</script>`+"\n", restNonce)
	if res == nil {
		return b.String()
	}
	// Resolve and load WordPress Core script dependencies (jQuery, underscore, wp-util, wp-i18n, wp-api-fetch, etc.)
	// before any plugin scripts execute.
	emitCoreScriptDeps(&b, res.Scripts)
	for _, st := range res.Styles {
		if st.Src != "" {
			media := st.Media
			if media == "" {
				media = "all"
			}
			fmt.Fprintf(&b, `<link rel="stylesheet" id="%s-css" href="%s" media="%s" />`+"\n",
				content.EscAttr(st.Handle), content.EscAttr(appendAssetVersion(st.Src, st.Ver)), content.EscAttr(media))
		}
		for _, inline := range res.InlineStyles[st.Handle] {
			if strings.TrimSpace(inline) != "" {
				fmt.Fprintf(&b, `<style id="%s-inline-css">%s</style>`+"\n", content.EscAttr(st.Handle), inline)
			}
		}
	}
	// Emit localized scripts (wp_localize_script)
	for _, loc := range res.Localized {
		if loc.ObjectName == "" {
			continue
		}
		raw, err := json.Marshal(loc.Data)
		if err != nil {
			continue
		}
		fmt.Fprintf(&b, `<script id="%s-js-extra">var %s = %s;</script>`+"\n",
			content.EscAttr(loc.Handle), loc.ObjectName, string(raw))
	}
	// Head scripts (inFooter == false)
	for _, sc := range res.Scripts {
		if sc.InFooter {
			continue
		}
		writeScriptTag(&b, sc, res.InlineScripts[sc.Handle])
	}
	if strings.TrimSpace(res.HeadHTML) != "" {
		b.WriteString(res.HeadHTML)
		b.WriteString("\n")
	}
	return b.String()
}

func renderPluginAssetsFooter(res *lifecycle.AdminPageResult) string {
	if res == nil {
		return ""
	}
	var b strings.Builder
	for _, sc := range res.Scripts {
		if !sc.InFooter {
			continue
		}
		writeScriptTag(&b, sc, res.InlineScripts[sc.Handle])
	}
	if strings.TrimSpace(res.FooterHTML) != "" {
		b.WriteString(res.FooterHTML)
		b.WriteString("\n")
	}
	return b.String()
}

func writeScriptTag(b *strings.Builder, sc lifecycle.EnqueuedAsset, inline lifecycle.InlineScriptBlock) {
	for _, before := range inline.Before {
		if strings.TrimSpace(before) != "" {
			fmt.Fprintf(b, `<script id="%s-js-before">%s</script>`+"\n", content.EscAttr(sc.Handle), before)
		}
	}
	if sc.Src != "" {
		fmt.Fprintf(b, `<script src="%s" id="%s-js"></script>`+"\n",
			content.EscAttr(appendAssetVersion(sc.Src, sc.Ver)), content.EscAttr(sc.Handle))
	}
	for _, after := range inline.After {
		if strings.TrimSpace(after) != "" {
			fmt.Fprintf(b, `<script id="%s-js-after">%s</script>`+"\n", content.EscAttr(sc.Handle), after)
		}
	}
}

// renderEmbeddedPluginScreen renders a standalone WordPress-compatible admin document for hosting
// inside GoPress's React 19 Admin SPA iframe (?embedded=1), preserving WP CSS conventions,
// plugin styles/scripts, form submissions, and intra-admin navigation.
func renderEmbeddedPluginScreen(siteName, pageTitle, restNonce, noticesHTML, bodyHTML string, res *lifecycle.AdminPageResult, darkMode bool) string {
	headAssets := renderPluginAssetsHead(res, restNonce)
	footerAssets := renderPluginAssetsFooter(res)
	themeAttr := "light"
	if darkMode {
		themeAttr = "dark"
	}
	return fmt.Sprintf(`<!doctype html>
<html lang="en-US" data-theme="%s">
<head>
<meta charset="UTF-8" />
<meta name="viewport" content="width=device-width, initial-scale=1" />
<title>%s &lsaquo; %s &#8212; GoPress</title>
<style>
  :root {
    --wp-bg: #f6f7f9;
    --wp-surface: #ffffff;
    --wp-surface-alt: #f8fafc;
    --wp-border: #dcdcde;
    --wp-text: #1d2327;
    --wp-muted: #50575e;
    --wp-primary: #2271b1;
    --wp-primary-hover: #135e96;
    --wp-input-bg: #ffffff;
    --wp-input-border: #8c8f94;
  }
  html[data-theme="dark"] {
    --wp-bg: #0f172a;
    --wp-surface: #1e293b;
    --wp-surface-alt: #162033;
    --wp-border: #334155;
    --wp-text: #f1f5f9;
    --wp-muted: #94a3b8;
    --wp-primary: #38bdf8;
    --wp-primary-hover: #0ea5e9;
    --wp-input-bg: #0f172a;
    --wp-input-border: #475569;
  }
  * { box-sizing: border-box; }
  body.wp-admin { margin: 0; padding: 18px 22px 40px; font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, Oxygen-Sans, Ubuntu, Cantarell, "Helvetica Neue", sans-serif; background: var(--wp-bg); color: var(--wp-text); font-size: 13.5px; line-height: 1.5; }
  a { color: var(--wp-primary); text-decoration: none; }
  a:hover { color: var(--wp-primary-hover); text-decoration: underline; }
  .wrap { max-width: 1240px; margin: 0 auto; }
  .wrap h1, .wrap h2 { font-weight: 600; color: var(--wp-text); }
  .wrap > h1, .wrap h1.wp-heading-inline { font-size: 22px; margin: 0 0 14px; display: inline-block; }
  .wp-header-end { visibility: hidden; margin: -2px 0 0; }
  .page-title-action { display: inline-block; margin-left: 10px; padding: 5px 11px; border: 1px solid var(--wp-primary); border-radius: 5px; background: var(--wp-surface); color: var(--wp-primary); font-size: 12.5px; font-weight: 600; vertical-align: 2px; }
  .page-title-action:hover { background: var(--wp-primary); color: #fff; text-decoration: none; }
  .notice, div.updated, div.error { background: var(--wp-surface); border: 1px solid var(--wp-border); border-left-width: 4px; border-radius: 6px; padding: 10px 14px; margin: 10px 0 14px; box-shadow: 0 1px 2px rgba(0,0,0,.04); }
  .notice-success, div.updated { border-left-color: #00a32a; }
  .notice-info { border-left-color: #2271b1; }
  .notice-warning { border-left-color: #dba617; }
  .notice-error, div.error { border-left-color: #d63638; }
  .nav-tab-wrapper, h2.nav-tab-wrapper { display: flex; flex-wrap: wrap; gap: 4px; border-bottom: 1px solid var(--wp-border); margin: 14px 0 18px; padding: 0; }
  .nav-tab { display: inline-block; padding: 8px 14px; border: 1px solid var(--wp-border); border-bottom: none; border-radius: 6px 6px 0 0; background: var(--wp-surface-alt); color: var(--wp-muted); font-size: 13px; font-weight: 600; text-decoration: none; margin-bottom: -1px; }
  .nav-tab:hover { color: var(--wp-text); text-decoration: none; }
  .nav-tab-active, .nav-tab-active:hover { background: var(--wp-surface); color: var(--wp-text); border-bottom: 1px solid var(--wp-surface); }
  .subsubsub { list-style: none; margin: 8px 0 12px; padding: 0; font-size: 13px; display: flex; flex-wrap: wrap; gap: 6px; }
  .subsubsub li { display: inline-block; }
  .subsubsub a.current { font-weight: 700; color: var(--wp-text); }
  .postbox, .card, .metabox-holder .postbox { background: var(--wp-surface); border: 1px solid var(--wp-border); border-radius: 8px; margin-bottom: 16px; box-shadow: 0 1px 2px rgba(0,0,0,.04); }
  .postbox-header, .postbox .hndle { padding: 11px 16px; border-bottom: 1px solid var(--wp-border); font-weight: 600; font-size: 14px; margin: 0; }
  .postbox .inside, .card { padding: 14px 16px; }
  .form-table { width: 100%%; border-collapse: collapse; margin-top: 8px; background: var(--wp-surface); border: 1px solid var(--wp-border); border-radius: 8px; overflow: hidden; }
  .form-table th { width: 220px; text-align: left; padding: 14px 16px; vertical-align: top; font-weight: 600; color: var(--wp-text); border-bottom: 1px solid var(--wp-border); }
  .form-table td { padding: 12px 16px; vertical-align: top; border-bottom: 1px solid var(--wp-border); }
  .form-table tr:last-child th, .form-table tr:last-child td { border-bottom: none; }
  .form-table .description, p.description { color: var(--wp-muted); font-size: 12.5px; margin: 5px 0 0; }
  .widefat, .wp-list-table { width: 100%%; border-collapse: collapse; background: var(--wp-surface); border: 1px solid var(--wp-border); border-radius: 8px; overflow: hidden; box-shadow: 0 1px 2px rgba(0,0,0,.04); }
  .widefat th, .widefat td, .wp-list-table th, .wp-list-table td { text-align: left; padding: 10px 12px; border-bottom: 1px solid var(--wp-border); vertical-align: top; }
  .widefat thead th, .wp-list-table thead th, .widefat tfoot th, .wp-list-table tfoot th { background: var(--wp-surface-alt); font-weight: 600; color: var(--wp-text); }
  .striped > tbody > :nth-child(odd) { background: var(--wp-surface-alt); }
  .tablenav { display: flex; justify-content: space-between; align-items: center; flex-wrap: wrap; gap: 8px; margin: 10px 0; }
  .search-box { float: right; margin: 0 0 10px; display: flex; gap: 6px; }
  .row-actions { font-size: 12px; color: var(--wp-muted); margin-top: 4px; }
  .button, .button-secondary, .button-primary, input[type="submit"], button.button { display: inline-flex; align-items: center; gap: 6px; padding: 6px 14px; border-radius: 6px; font-size: 13px; font-weight: 600; cursor: pointer; border: 1px solid var(--wp-primary); line-height: 1.4; text-decoration: none; }
  .button, .button-secondary { background: var(--wp-surface); color: var(--wp-primary); }
  .button:hover, .button-secondary:hover { background: var(--wp-surface-alt); text-decoration: none; }
  .button-primary, input[type="submit"].button-primary { background: var(--wp-primary); color: #fff; border-color: var(--wp-primary); }
  .button-primary:hover { background: var(--wp-primary-hover); border-color: var(--wp-primary-hover); color: #fff; }
  input[type="text"], input[type="email"], input[type="url"], input[type="number"], input[type="password"], input[type="search"], textarea, select { padding: 7px 10px; border: 1px solid var(--wp-input-border); border-radius: 6px; font-size: 13.5px; background: var(--wp-input-bg); color: var(--wp-text); max-width: 100%%; }
  input.regular-text { width: 25em; max-width: 100%%; }
  input.large-text, textarea.large-text { width: 100%%; }
  textarea { min-height: 120px; font-family: inherit; }
  p.submit { margin: 16px 0 0; }
  .screen-reader-text { position: absolute; width: 1px; height: 1px; padding: 0; margin: -1px; overflow: hidden; clip: rect(0,0,0,0); border: 0; }
  .clear { clear: both; }
</style>
%s
</head>
<body class="wp-admin wp-core-ui gopress-embedded-screen">
<div class="wp-notices">%s</div>
%s
%s
<script>
(function(){
  var params = new URLSearchParams(window.location.search);
  var theme = params.get("theme") || "";
  function ensureEmbedded(rawUrl) {
    if (!rawUrl || rawUrl.startsWith("#") || rawUrl.startsWith("javascript:")) return rawUrl;
    try {
      var u = new URL(rawUrl, window.location.origin);
      if (u.origin !== window.location.origin) return rawUrl;
      if (!u.pathname.startsWith("/wp-admin/")) return rawUrl;
      if (!u.searchParams.has("embedded")) u.searchParams.set("embedded", "1");
      if (theme && !u.searchParams.has("theme")) u.searchParams.set("theme", theme);
      return u.pathname + u.search + u.hash;
    } catch (e) { return rawUrl; }
  }
  document.addEventListener("click", function(ev) {
    var a = ev.target && ev.target.closest ? ev.target.closest("a[href]") : null;
    if (!a || a.target === "_blank") return;
    var next = ensureEmbedded(a.getAttribute("href"));
    if (next && next !== a.getAttribute("href")) a.setAttribute("href", next);
  }, true);
  document.addEventListener("submit", function(ev) {
    var form = ev.target;
    if (!form || form.tagName !== "FORM") return;
    var act = form.getAttribute("action") || window.location.pathname + window.location.search;
    if (form.method && form.method.toLowerCase() === "get") {
      if (!form.querySelector('input[name="embedded"]')) {
        var inp = document.createElement("input");
        inp.type = "hidden"; inp.name = "embedded"; inp.value = "1";
        form.appendChild(inp);
      }
      if (theme && !form.querySelector('input[name="theme"]')) {
        var ti = document.createElement("input");
        ti.type = "hidden"; ti.name = "theme"; ti.value = theme;
        form.appendChild(ti);
      }
    } else {
      form.setAttribute("action", ensureEmbedded(act));
    }
  }, true);
  function notifyHeight() {
    if (window.parent && window.parent !== window) {
      window.parent.postMessage({
        type: "gopress-plugin-screen",
        height: Math.max(document.body.scrollHeight, document.documentElement.scrollHeight, 480),
        title: document.title,
        url: window.location.pathname + window.location.search
      }, window.location.origin);
    }
  }
  window.addEventListener("load", notifyHeight);
  window.addEventListener("resize", notifyHeight);
  if (typeof ResizeObserver !== "undefined") {
    new ResizeObserver(notifyHeight).observe(document.body);
  }
  setTimeout(notifyHeight, 120);
})();
</script>
</body>
</html>`,
		themeAttr,
		content.EscHTML(pageTitle), content.EscHTML(siteName),
		headAssets,
		noticesHTML,
		bodyHTML,
		footerAssets,
	)
}
