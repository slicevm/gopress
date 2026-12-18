package admin

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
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
  /* WordPress core admin navigation tabs, visibility & classic layout primitives */
  .nav-tab-wrapper, h2.nav-tab-wrapper { display: flex; flex-wrap: wrap; gap: 4px; border-bottom: 1px solid #c3c4c7; margin: 14px 0 18px; padding: 0; }
  .nav-tab { display: inline-block; padding: 8px 14px; border: 1px solid #c3c4c7; border-bottom: none; border-radius: 4px 4px 0 0; background: #e5e7eb; color: #50575e; font-size: 13px; font-weight: 600; text-decoration: none; margin-bottom: -1px; }
  .nav-tab:hover { color: #1d2327; background: #fff; text-decoration: none; }
  .nav-tab-active, .nav-tab-active:hover { background: #f0f0f1; color: #1d2327; border-bottom: 1px solid #f0f0f1; }
  .subsubsub { list-style: none; margin: 8px 0 12px; padding: 0; font-size: 13px; display: flex; flex-wrap: wrap; gap: 6px; }
  .subsubsub li { display: inline-block; }
  .subsubsub a.current { font-weight: 700; color: #1d2327; }
  .widefat { width: 100%%; border-collapse: collapse; background: #fff; border: 1px solid #c3c4c7; box-shadow: 0 1px 1px rgba(0,0,0,.04); }
  .widefat th, .widefat td { text-align: left; padding: 10px 12px; border-bottom: 1px solid #f0f0f1; vertical-align: top; }
  .card { background: #fff; border: 1px solid #c3c4c7; padding: 14px 16px; margin-bottom: 16px; box-shadow: 0 1px 1px rgba(0,0,0,.04); }
  .screen-reader-text { position: absolute; width: 1px; height: 1px; padding: 0; margin: -1px; overflow: hidden; clip: rect(0,0,0,0); border: 0; }
  .clear { clear: both; }
  .hidden, .hide-if-js, #lost-connection-notice, .wp-auth-check-wrap { display: none; }
  #lost-connection-notice.is-open, .wp-auth-check-wrap.is-open { display: block; }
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

type coreStyleDef struct {
	Src  string
	Deps []string
}

// coreWPStyles maps standard WordPress Core stylesheet handles to their /wp-includes/ or /wp-admin/ paths.
var coreWPStyles = map[string]coreStyleDef{
	"dashicons":       {Src: "/wp-includes/css/dashicons.min.css"},
	"wp-color-picker": {Src: "/wp-admin/css/color-picker.min.css"},
	"wp-components":   {Src: "/wp-includes/css/dist/components/style.min.css", Deps: []string{"dashicons"}},
}

// coreWPScripts maps standard WordPress Core script handles to their /wp-includes/ or /wp-admin/ paths
// with their real WordPress dependency graph so modern React/Gutenberg and classic jQuery plugins resolve cleanly.
var coreWPScripts = map[string]coreScriptDef{
	// Vendor / jQuery / Backbone
	"jquery-core":           {Src: "/wp-includes/js/jquery/jquery.min.js"},
	"jquery-migrate":        {Src: "/wp-includes/js/jquery/jquery-migrate.min.js", Deps: []string{"jquery-core"}},
	"jquery":                {Deps: []string{"jquery-core", "jquery-migrate"}},
	"underscore":            {Src: "/wp-includes/js/underscore.min.js"},
	"backbone":              {Src: "/wp-includes/js/backbone.min.js", Deps: []string{"underscore", "jquery"}},
	"wp-util":               {Src: "/wp-includes/js/wp-util.min.js", Deps: []string{"underscore", "jquery"}},
	"lodash":                {Src: "/wp-includes/js/dist/vendor/lodash.min.js"},
	"moment":                {Src: "/wp-includes/js/dist/vendor/moment.min.js"},
	"regenerator-runtime":   {Src: "/wp-includes/js/dist/vendor/regenerator-runtime.min.js"},
	"wp-polyfill":           {Src: "/wp-includes/js/dist/vendor/wp-polyfill.min.js", Deps: []string{"regenerator-runtime"}},
	"react":                 {Src: "/wp-includes/js/dist/vendor/react.min.js"},
	"react-dom":             {Src: "/wp-includes/js/dist/vendor/react-dom.min.js", Deps: []string{"react"}},
	"react-jsx-runtime":     {Src: "/wp-includes/js/dist/vendor/react-jsx-runtime.min.js", Deps: []string{"react"}},
	// jQuery UI & Color Picker / Admin Core
	"jquery-ui-core":        {Src: "/wp-includes/js/jquery/ui/core.min.js", Deps: []string{"jquery"}},
	"jquery-ui-mouse":       {Src: "/wp-includes/js/jquery/ui/mouse.min.js", Deps: []string{"jquery-ui-core"}},
	"jquery-ui-draggable":   {Src: "/wp-includes/js/jquery/ui/draggable.min.js", Deps: []string{"jquery-ui-core", "jquery-ui-mouse"}},
	"jquery-ui-droppable":   {Src: "/wp-includes/js/jquery/ui/droppable.min.js", Deps: []string{"jquery-ui-draggable"}},
	"jquery-ui-resizable":   {Src: "/wp-includes/js/jquery/ui/resizable.min.js", Deps: []string{"jquery-ui-core", "jquery-ui-mouse"}},
	"jquery-ui-selectable":  {Src: "/wp-includes/js/jquery/ui/selectable.min.js", Deps: []string{"jquery-ui-core", "jquery-ui-mouse"}},
	"jquery-ui-sortable":    {Src: "/wp-includes/js/jquery/ui/sortable.min.js", Deps: []string{"jquery-ui-core", "jquery-ui-mouse"}},
	"jquery-ui-slider":      {Src: "/wp-includes/js/jquery/ui/slider.min.js", Deps: []string{"jquery-ui-core", "jquery-ui-mouse"}},
	"jquery-ui-datepicker":  {Src: "/wp-includes/js/jquery/ui/datepicker.min.js", Deps: []string{"jquery-ui-core"}},
	"jquery-ui-dialog":      {Src: "/wp-includes/js/jquery/ui/dialog.min.js", Deps: []string{"jquery-ui-core", "jquery-ui-draggable", "jquery-ui-resizable"}},
	"jquery-ui-tabs":        {Src: "/wp-includes/js/jquery/ui/tabs.min.js", Deps: []string{"jquery-ui-core"}},
	"jquery-ui-tooltip":     {Src: "/wp-includes/js/jquery/ui/tooltip.min.js", Deps: []string{"jquery-ui-core"}},
	"jquery-ui-autocomplete": {Src: "/wp-includes/js/jquery/ui/autocomplete.min.js", Deps: []string{"jquery-ui-core", "jquery-ui-menu"}},
	"jquery-ui-menu":        {Src: "/wp-includes/js/jquery/ui/menu.min.js", Deps: []string{"jquery-ui-core"}},
	"jquery-ui-accordion":   {Src: "/wp-includes/js/jquery/ui/accordion.min.js", Deps: []string{"jquery-ui-core"}},
	"jquery-ui-button":      {Src: "/wp-includes/js/jquery/ui/button.min.js", Deps: []string{"jquery-ui-core"}},
	"jquery-ui-progressbar": {Src: "/wp-includes/js/jquery/ui/progressbar.min.js", Deps: []string{"jquery-ui-core"}},
	"jquery-ui-spinner":     {Src: "/wp-includes/js/jquery/ui/spinner.min.js", Deps: []string{"jquery-ui-core", "jquery-ui-button"}},
	"jquery-ui-widget":      {Deps: []string{"jquery-ui-core"}},
	"jquery-ui-position":    {Deps: []string{"jquery-ui-core"}},
	"iris":                  {Src: "/wp-admin/js/iris.min.js", Deps: []string{"jquery-ui-draggable", "jquery-ui-slider"}},
	"wp-color-picker":       {Src: "/wp-admin/js/color-picker.min.js", Deps: []string{"iris", "wp-i18n"}},
	"postbox":               {Src: "/wp-admin/js/postbox.min.js", Deps: []string{"jquery-ui-sortable", "wp-a11y"}},
	"wp-lists":              {Src: "/wp-includes/js/wp-lists.min.js", Deps: []string{"jquery", "wp-a11y"}},
	"common":                {Src: "/wp-admin/js/common.min.js", Deps: []string{"jquery", "wp-a11y"}},
	// WordPress Block / Admin JS Packages (@wordpress/*)
	"wp-hooks":            {Src: "/wp-includes/js/dist/hooks.min.js"},
	"wp-i18n":             {Src: "/wp-includes/js/dist/i18n.min.js", Deps: []string{"wp-hooks"}},
	"wp-dom-ready":        {Src: "/wp-includes/js/dist/dom-ready.min.js"},
	"wp-url":              {Src: "/wp-includes/js/dist/url.min.js"},
	"wp-escape-html":      {Src: "/wp-includes/js/dist/escape-html.min.js"},
	"wp-html-entities":    {Src: "/wp-includes/js/dist/html-entities.min.js"},
	"wp-is-shallow-equal": {Src: "/wp-includes/js/dist/is-shallow-equal.min.js"},
	"wp-deprecated":       {Src: "/wp-includes/js/dist/deprecated.min.js", Deps: []string{"wp-hooks"}},
	"wp-warning":          {Src: "/wp-includes/js/dist/warning.min.js"},
	"wp-priority-queue":   {Src: "/wp-includes/js/dist/priority-queue.min.js"},
	"wp-private-apis":     {Src: "/wp-includes/js/dist/private-apis.min.js"},
	"wp-a11y":             {Src: "/wp-includes/js/dist/a11y.min.js", Deps: []string{"wp-dom-ready", "wp-i18n"}},
	"wp-dom":              {Src: "/wp-includes/js/dist/dom.min.js", Deps: []string{"wp-deprecated"}},
	"wp-keycodes":         {Src: "/wp-includes/js/dist/keycodes.min.js", Deps: []string{"wp-i18n"}},
	"wp-blob":             {Src: "/wp-includes/js/dist/blob.min.js"},
	"wp-undo-manager":     {Src: "/wp-includes/js/dist/undo-manager.min.js", Deps: []string{"wp-is-shallow-equal"}},
	"wp-theme":            {Src: "/wp-includes/js/dist/theme.min.js", Deps: []string{"react-jsx-runtime", "wp-compose", "wp-deprecated", "wp-element", "wp-private-apis"}},
	"wp-element":          {Src: "/wp-includes/js/dist/element.min.js", Deps: []string{"react", "react-dom", "react-jsx-runtime", "wp-escape-html"}},
	"wp-primitives":       {Src: "/wp-includes/js/dist/primitives.min.js", Deps: []string{"react-jsx-runtime", "wp-element"}},
	"wp-compose":          {Src: "/wp-includes/js/dist/compose.min.js", Deps: []string{"react", "react-jsx-runtime", "wp-deprecated", "wp-dom", "wp-element", "wp-is-shallow-equal", "wp-keycodes", "wp-priority-queue", "wp-private-apis", "wp-undo-manager"}},
	"wp-redux-routine":    {Src: "/wp-includes/js/dist/redux-routine.min.js"},
	"wp-data":             {Src: "/wp-includes/js/dist/data.min.js", Deps: []string{"react-jsx-runtime", "wp-compose", "wp-deprecated", "wp-element", "wp-is-shallow-equal", "wp-priority-queue", "wp-private-apis", "wp-redux-routine"}},
	"wp-data-controls":    {Src: "/wp-includes/js/dist/data-controls.min.js", Deps: []string{"wp-api-fetch", "wp-data", "wp-deprecated"}},
	"wp-api-fetch":        {Src: "/wp-includes/js/dist/api-fetch.min.js", Deps: []string{"wp-hooks", "wp-i18n", "wp-private-apis", "wp-url"}},
	"wp-date":             {Src: "/wp-includes/js/dist/date.min.js", Deps: []string{"moment", "wp-deprecated"}},
	"wp-rich-text":        {Src: "/wp-includes/js/dist/rich-text.min.js", Deps: []string{"wp-a11y", "wp-compose", "wp-data", "wp-deprecated", "wp-dom", "wp-element", "wp-escape-html", "wp-i18n", "wp-keycodes", "wp-private-apis"}},
	"wp-components":       {Src: "/wp-includes/js/dist/components.min.js", Deps: []string{"react", "react-dom", "react-jsx-runtime", "wp-a11y", "wp-compose", "wp-date", "wp-deprecated", "wp-dom", "wp-element", "wp-escape-html", "wp-hooks", "wp-html-entities", "wp-i18n", "wp-is-shallow-equal", "wp-keycodes", "wp-primitives", "wp-private-apis", "wp-rich-text", "wp-theme", "wp-warning"}},
	"wp-notices":          {Src: "/wp-includes/js/dist/notices.min.js", Deps: []string{"react-jsx-runtime", "wp-components", "wp-data"}},
	"wp-preferences-persistence": {Src: "/wp-includes/js/dist/preferences-persistence.min.js", Deps: []string{"wp-api-fetch"}},
	"wp-preferences":      {Src: "/wp-includes/js/dist/preferences.min.js", Deps: []string{"react-jsx-runtime", "wp-a11y", "wp-components", "wp-compose", "wp-data", "wp-deprecated", "wp-element", "wp-i18n", "wp-preferences-persistence", "wp-primitives", "wp-private-apis"}},
	"wp-upload-media":     {Src: "/wp-includes/js/dist/upload-media.min.js", Deps: []string{"react-jsx-runtime", "wp-blob", "wp-compose", "wp-data", "wp-element", "wp-i18n", "wp-private-apis", "wp-url"}},
	"wp-block-serialization-default-parser": {Src: "/wp-includes/js/dist/block-serialization-default-parser.min.js"},
	"wp-style-engine":     {Src: "/wp-includes/js/dist/style-engine.min.js"},
	"wp-blocks":           {Src: "/wp-includes/js/dist/blocks.min.js", Deps: []string{"react-jsx-runtime", "wp-autop", "wp-blob", "wp-block-serialization-default-parser", "wp-data", "wp-deprecated", "wp-dom", "wp-element", "wp-hooks", "wp-html-entities", "wp-i18n", "wp-is-shallow-equal", "wp-private-apis", "wp-rich-text", "wp-shortcode", "wp-warning"}},
	"wp-keyboard-shortcuts": {Src: "/wp-includes/js/dist/keyboard-shortcuts.min.js", Deps: []string{"react-jsx-runtime", "wp-data", "wp-element", "wp-keycodes"}},
	"wp-commands":         {Src: "/wp-includes/js/dist/commands.min.js", Deps: []string{"react", "react-dom", "react-jsx-runtime", "wp-components", "wp-data", "wp-element", "wp-i18n", "wp-keyboard-shortcuts", "wp-preferences", "wp-primitives", "wp-private-apis"}},
	"wp-block-editor":     {Src: "/wp-includes/js/dist/block-editor.min.js", Deps: []string{"react", "react-dom", "react-jsx-runtime", "wp-a11y", "wp-blob", "wp-block-serialization-default-parser", "wp-blocks", "wp-commands", "wp-components", "wp-compose", "wp-data", "wp-date", "wp-deprecated", "wp-dom", "wp-element", "wp-hooks", "wp-html-entities", "wp-i18n", "wp-is-shallow-equal", "wp-keyboard-shortcuts", "wp-keycodes", "wp-notices", "wp-preferences", "wp-primitives", "wp-priority-queue", "wp-private-apis", "wp-rich-text", "wp-style-engine", "wp-theme", "wp-token-list", "wp-upload-media", "wp-url", "wp-warning"}},
	"wp-core-data":        {Src: "/wp-includes/js/dist/core-data.min.js", Deps: []string{"react-jsx-runtime", "wp-api-fetch", "wp-block-editor", "wp-blocks", "wp-compose", "wp-data", "wp-deprecated", "wp-element", "wp-hooks", "wp-html-entities", "wp-i18n", "wp-private-apis", "wp-rich-text", "wp-undo-manager", "wp-url", "wp-warning"}},
	"wp-media-utils":      {Src: "/wp-includes/js/dist/media-utils.min.js", Deps: []string{"react", "react-dom", "react-jsx-runtime", "wp-a11y", "wp-api-fetch", "wp-blob", "wp-components", "wp-compose", "wp-core-data", "wp-data", "wp-date", "wp-deprecated", "wp-element", "wp-i18n", "wp-keycodes", "wp-notices", "wp-preferences", "wp-primitives", "wp-private-apis", "wp-rich-text", "wp-theme", "wp-url", "wp-warning"}},
	"wp-plugins":          {Src: "/wp-includes/js/dist/plugins.min.js", Deps: []string{"react-jsx-runtime", "wp-compose", "wp-deprecated", "wp-element", "wp-hooks", "wp-is-shallow-equal", "wp-primitives"}},
	"wp-viewport":         {Src: "/wp-includes/js/dist/viewport.min.js", Deps: []string{"wp-compose", "wp-data", "wp-element"}},
	"wp-wordcount":        {Src: "/wp-includes/js/dist/wordcount.min.js"},
	"wp-router":           {Src: "/wp-includes/js/dist/router.min.js", Deps: []string{"react-jsx-runtime", "wp-compose", "wp-element", "wp-private-apis", "wp-url"}},
	"wp-core-commands":    {Src: "/wp-includes/js/dist/core-commands.min.js", Deps: []string{"react-jsx-runtime", "wp-commands", "wp-compose", "wp-core-data", "wp-data", "wp-element", "wp-html-entities", "wp-i18n", "wp-primitives", "wp-private-apis", "wp-router", "wp-url"}},
	"wp-shortcode":        {Src: "/wp-includes/js/dist/shortcode.min.js"},
	"wp-autop":            {Src: "/wp-includes/js/dist/autop.min.js"},
	"wp-token-list":       {Src: "/wp-includes/js/dist/token-list.min.js"},
	"wp-server-side-render": {Src: "/wp-includes/js/dist/server-side-render.min.js", Deps: []string{"react-jsx-runtime", "wp-api-fetch", "wp-blocks", "wp-components", "wp-compose", "wp-data", "wp-element", "wp-i18n", "wp-url"}},
	"wp-patterns":         {Src: "/wp-includes/js/dist/patterns.min.js", Deps: []string{"react", "react-dom", "react-jsx-runtime", "wp-a11y", "wp-block-editor", "wp-blocks", "wp-components", "wp-compose", "wp-core-data", "wp-data", "wp-element", "wp-html-entities", "wp-i18n", "wp-notices", "wp-primitives", "wp-private-apis", "wp-theme", "wp-url"}},
	"wp-widgets":          {Src: "/wp-includes/js/dist/widgets.min.js", Deps: []string{"react-jsx-runtime", "wp-api-fetch", "wp-block-editor", "wp-blocks", "wp-components", "wp-compose", "wp-core-data", "wp-data", "wp-element", "wp-i18n", "wp-notices", "wp-primitives"}},
	"wp-editor":           {Src: "/wp-includes/js/dist/editor.min.js", Deps: []string{"react", "react-dom", "react-jsx-runtime", "wp-a11y", "wp-api-fetch", "wp-blob", "wp-block-editor", "wp-block-serialization-default-parser", "wp-blocks", "wp-commands", "wp-components", "wp-compose", "wp-core-data", "wp-data", "wp-date", "wp-deprecated", "wp-dom", "wp-element", "wp-hooks", "wp-html-entities", "wp-i18n", "wp-keyboard-shortcuts", "wp-keycodes", "wp-media-utils", "wp-notices", "wp-patterns", "wp-plugins", "wp-preferences", "wp-primitives", "wp-private-apis", "wp-rich-text", "wp-server-side-render", "wp-style-engine", "wp-theme", "wp-upload-media", "wp-url", "wp-viewport", "wp-warning", "wp-wordcount"}},
}

func emitCoreStyleDeps(b *strings.Builder, styles []lifecycle.EnqueuedAsset, scripts []lifecycle.EnqueuedAsset) {
	emitted := make(map[string]bool)
	visiting := make(map[string]bool)
	var emit func(handle string)
	emit = func(handle string) {
		if emitted[handle] || visiting[handle] {
			return
		}
		def, ok := coreWPStyles[handle]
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
			fmt.Fprintf(b, `<link rel="stylesheet" id="%s-css" href="%s" media="all" />`+"\n", content.EscAttr(handle), content.EscAttr(def.Src))
		}
	}
	// WordPress always loads dashicons on /wp-admin/ screens
	emit("dashicons")
	for _, st := range styles {
		if _, isCore := coreWPStyles[st.Handle]; isCore && st.Src == "" {
			emit(st.Handle)
		}
		for _, dep := range st.Deps {
			emit(dep)
		}
	}
	// Automatically include wp-components / wp-color-picker stylesheets if their JS handles are used
	for _, sc := range scripts {
		if sc.Handle == "wp-components" || sc.Handle == "wp-color-picker" {
			emit(sc.Handle)
		}
		for _, dep := range sc.Deps {
			if dep == "wp-components" || dep == "wp-color-picker" {
				emit(dep)
			}
		}
	}
}

func emitCoreScriptDeps(b *strings.Builder, scripts []lifecycle.EnqueuedAsset, restNonce string) map[string]bool {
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
		// Mirror WordPress core script-loader.php inline initializations
		switch handle {
		case "lodash":
			b.WriteString(`<script id="lodash-js-after">window.lodash = _.noConflict();</script>` + "\n")
		case "wp-i18n":
			b.WriteString(`<script id="wp-i18n-js-after">if(window.wp&&window.wp.i18n&&window.wp.i18n.setLocaleData){window.wp.i18n.setLocaleData({'text direction\u0004ltr':['ltr']});}</script>` + "\n")
		case "wp-date":
			b.WriteString(`<script id="wp-date-js-after">if(window.wp&&window.wp.date&&window.wp.date.setSettings){window.wp.date.setSettings({l10n:{locale:"en_US",months:["January","February","March","April","May","June","July","August","September","October","November","December"],monthsShort:["Jan","Feb","Mar","Apr","May","Jun","Jul","Aug","Sep","Oct","Nov","Dec"],weekdays:["Sunday","Monday","Tuesday","Wednesday","Thursday","Friday","Saturday"],weekdaysShort:["Sun","Mon","Tue","Wed","Thu","Fri","Sat"],meridiem:{am:"am",pm:"pm",AM:"AM",PM:"PM"},relative:{future:"%s from now",past:"%s ago",s:"a second",ss:"%d seconds",m:"a minute",mm:"%d minutes",h:"an hour",hh:"%d hours",d:"a day",dd:"%d days",M:"a month",MM:"%d months",y:"a year",yy:"%d years"},startOfWeek:1},formats:{time:"g:i a",date:"F j, Y",datetime:"F j, Y g:i a",datetimeAbbreviated:"M j, Y g:i a"},timezone:{offset:0,offsetFormatted:"0",string:"UTC",abbr:"UTC"}});}</script>` + "\n")
		case "wp-api-fetch":
			fmt.Fprintf(b, `<script id="wp-api-fetch-js-after">if(window.wp&&window.wp.apiFetch){window.wp.apiFetch.use(window.wp.apiFetch.createRootURLMiddleware("/wp-json/"));window.wp.apiFetch.nonceMiddleware=window.wp.apiFetch.createNonceMiddleware(%q);window.wp.apiFetch.use(window.wp.apiFetch.nonceMiddleware);window.wp.apiFetch.nonceEndpoint="/wp-admin/admin-ajax.php?action=rest-nonce";}</script>`+"\n", restNonce)
		}
	}
	// Always ensure jQuery is available on classic & modern WP admin screens (matches wp-admin/admin-header.php)
	if len(scripts) > 0 {
		emit("jquery")
	}
	for _, sc := range scripts {
		if _, isCore := coreWPScripts[sc.Handle]; isCore {
			emit(sc.Handle)
		}
		for _, dep := range sc.Deps {
			emit(dep)
		}
	}
	return emitted
}

// orderPluginScripts topologically sorts plugin-enqueued scripts by their declared Deps
// and promotes any footer script depended upon by a head script to the head (mirroring WP_Scripts::all_deps).
func orderPluginScripts(scripts []lifecycle.EnqueuedAsset) []lifecycle.EnqueuedAsset {
	if len(scripts) <= 1 {
		return scripts
	}
	byHandle := make(map[string]lifecycle.EnqueuedAsset, len(scripts))
	for _, sc := range scripts {
		if _, exists := byHandle[sc.Handle]; !exists {
			byHandle[sc.Handle] = sc
		}
	}
	forceHead := make(map[string]bool)
	var markHead func(h string)
	markHead = func(h string) {
		if forceHead[h] {
			return
		}
		forceHead[h] = true
		if sc, ok := byHandle[h]; ok {
			for _, d := range sc.Deps {
				markHead(d)
			}
		}
	}
	for _, sc := range scripts {
		if !sc.InFooter {
			markHead(sc.Handle)
		}
	}
	out := make([]lifecycle.EnqueuedAsset, 0, len(scripts))
	seen := make(map[string]bool, len(scripts))
	visiting := make(map[string]bool)
	var visit func(h string)
	visit = func(h string) {
		if seen[h] || visiting[h] {
			return
		}
		sc, ok := byHandle[h]
		if !ok {
			return
		}
		visiting[h] = true
		for _, dep := range sc.Deps {
			visit(dep)
		}
		visiting[h] = false
		seen[h] = true
		if forceHead[h] && sc.InFooter {
			sc.InFooter = false
		}
		out = append(out, sc)
	}
	for _, sc := range scripts {
		visit(sc.Handle)
	}
	return out
}

func renderPluginAssetsHead(res *lifecycle.AdminPageResult, restNonce string) string {
	head, _ := renderPluginAssetsHeadTracked(res, restNonce)
	return head
}

func renderPluginAssetsHeadTracked(res *lifecycle.AdminPageResult, restNonce string) (string, map[string]bool) {
	var b strings.Builder
	// Expose standard WordPress admin JS globals (ajaxurl, wpApiSettings, wp.i18n) for interactive plugin UIs
	// and ensure window "load" listeners always run after jQuery.ready completes even on sub-millisecond localhost loads.
	fmt.Fprintf(&b, `<script>window.ajaxurl="/wp-admin/admin-ajax.php";window.wpApiSettings={root:"/wp-json/",nonce:%q,versionString:"wp/v2/"};window.wp=window.wp||{};window.wp.i18n=window.wp.i18n||{__:function(t){return t;},_x:function(t){return t;},_n:function(s,p,n){return n===1?s:p;},_nx:function(s,p,n){return n===1?s:p;},sprintf:function(f){var a=Array.prototype.slice.call(arguments,1),i=0;return String(f).replace(/%%[sd]/g,function(){return i<a.length?a[i++]:"";});},setLocaleData:function(){}};(function(){var orig=window.addEventListener;window.addEventListener=function(t,fn,o){if(t==="load"&&typeof fn==="function"){return orig.call(this,t,function(ev){if(window.jQuery){var s=this;window.jQuery(function(){fn.call(s,ev);});return;}return fn.call(this,ev);},o);}return orig.apply(this,arguments);};})();</script>`+"\n", restNonce)
	if res == nil {
		emitCoreStyleDeps(&b, nil, nil)
		return b.String(), nil
	}
	orderedScripts := orderPluginScripts(res.Scripts)
	// Resolve and load WordPress Core stylesheets & script dependencies in topological order
	// before any plugin assets execute.
	emitCoreStyleDeps(&b, res.Styles, orderedScripts)
	emittedCore := emitCoreScriptDeps(&b, orderedScripts, restNonce)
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
	// Head scripts (inFooter == false): never re-emit core script src tags already emitted above
	// (prevents duplicate loading of wp-private-apis, wp-data, wp-core-data/Yjs!).
	for _, sc := range orderedScripts {
		if sc.InFooter {
			continue
		}
		if emittedCore[sc.Handle] {
			writeScriptTag(&b, lifecycle.EnqueuedAsset{Handle: sc.Handle}, res.InlineScripts[sc.Handle])
			continue
		}
		emittedCore[sc.Handle] = true
		writeScriptTag(&b, sc, res.InlineScripts[sc.Handle])
	}
	if strings.TrimSpace(res.HeadHTML) != "" {
		b.WriteString(res.HeadHTML)
		b.WriteString("\n")
	}
	return b.String(), emittedCore
}

func renderPluginAssetsFooter(res *lifecycle.AdminPageResult, alreadyEmitted ...map[string]bool) string {
	if res == nil {
		return ""
	}
	var emitted map[string]bool
	if len(alreadyEmitted) > 0 {
		emitted = alreadyEmitted[0]
	}
	var b strings.Builder
	for _, sc := range orderPluginScripts(res.Scripts) {
		if !sc.InFooter {
			continue
		}
		if emitted != nil && emitted[sc.Handle] {
			// Core/head script tag already emitted; still flush any plugin-attached inline scripts once
			writeScriptTag(&b, lifecycle.EnqueuedAsset{Handle: sc.Handle}, res.InlineScripts[sc.Handle])
			continue
		}
		if emitted != nil {
			emitted[sc.Handle] = true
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

var noticeBlockRe = regexp.MustCompile(`(?is)<div\b[^>]*class=["'][^"']*\b(?:notice|updated|error)\b[^"']*["'][^>]*>`)

// formatEmbeddedNotices collapses noisy multi-banner admin notice stacks (2+ notices) into a sleek
// expandable disclosure bar so plugin workspaces always appear immediately above the fold,
// while preserving single notices and "Settings saved." success confirmations inline.
func formatEmbeddedNotices(noticesHTML string) string {
	trimmed := strings.TrimSpace(noticesHTML)
	if trimmed == "" {
		return ""
	}
	matches := noticeBlockRe.FindAllStringIndex(trimmed, -1)
	if len(matches) < 2 {
		return trimmed
	}
	// Keep explicit settings-saved confirmation visible if present
	hasOnlySuccess := !strings.Contains(trimmed, "notice-error") && !strings.Contains(trimmed, "notice-warning") && !strings.Contains(trimmed, `class="error`)
	if hasOnlySuccess {
		return trimmed
	}
	return fmt.Sprintf(`<details class="gopress-notices-collapse"><summary><span class="gp-notice-dot"></span><strong>%d System Notices</strong><span class="gp-notice-hint">Click to view details</span></summary><div class="gopress-notices-body">%s</div></details>`,
		len(matches), trimmed)
}

// renderEmbeddedPluginScreen renders a standalone WordPress-compatible admin document for hosting
// inside GoPress's React 19 Admin SPA iframe (?embedded=1), preserving WP CSS conventions,
// plugin styles/scripts, form submissions, and intra-admin navigation.
func renderEmbeddedPluginScreen(siteName, pageTitle, restNonce, noticesHTML, bodyHTML string, res *lifecycle.AdminPageResult, darkMode bool) string {
	headAssets, emittedScripts := renderPluginAssetsHeadTracked(res, restNonce)
	footerAssets := renderPluginAssetsFooter(res, emittedScripts)
	formattedNotices := formatEmbeddedNotices(noticesHTML)
	themeAttr := "light"
	if darkMode {
		themeAttr = "dark"
	}
	bodyClass := "wp-admin wp-core-ui js gopress-embedded-screen"
	if res != nil && res.HookSuffix != "" {
		safeHook := strings.Map(func(r rune) rune {
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
				return r
			}
			return '-'
		}, res.HookSuffix)
		if safeHook != "" {
			bodyClass += " " + safeHook
		}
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
  ul { list-style: none; }
  ul.ul-disc { list-style: disc outside; padding-left: 20px; }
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
  .tablenav .actions { display: flex; align-items: center; flex-wrap: wrap; gap: 6px; }
  .tablenav select { min-width: 120px; }
  .search-box { float: right; margin: 0 0 10px; display: flex; gap: 6px; }
  /* WordPress core 2-column taxonomy/attribute admin forms (#col-container, .form-wrap, .form-field) */
  #col-container { display: flex; flex-wrap: wrap; gap: 24px; align-items: flex-start; margin-top: 12px; }
  #col-left { flex: 0 0 360px; max-width: 100%%; order: 1; }
  #col-right { flex: 1 1 480px; min-width: 0; order: 2; }
  #col-left .col-wrap, #col-right .col-wrap { padding: 0; }
  .form-wrap { background: var(--wp-surface); border: 1px solid var(--wp-border); border-radius: 8px; padding: 18px 20px; box-shadow: 0 1px 2px rgba(0,0,0,.04); }
  .form-wrap h2 { margin: 0 0 10px; font-size: 16px; }
  .form-wrap p { color: var(--wp-muted); font-size: 12.5px; margin: 4px 0 12px; }
  .form-wrap .form-field { margin: 0 0 16px; }
  .form-wrap .form-field label { display: block; font-weight: 600; font-size: 13px; color: var(--wp-text); margin-bottom: 5px; }
  .form-wrap .form-field input[type="text"],
  .form-wrap .form-field input[type="email"],
  .form-wrap .form-field input[type="url"],
  .form-wrap .form-field input[type="number"],
  .form-wrap .form-field select,
  .form-wrap .form-field textarea { width: 100%%; display: block; }
  .form-wrap .form-field input[type="checkbox"] { width: auto; display: inline-block; margin-right: 6px; vertical-align: middle; }
  .form-wrap .form-field label:has(input[type="checkbox"]) { display: inline-flex; align-items: center; gap: 6px; font-weight: 600; cursor: pointer; }
  .form-wrap .form-field .description, .form-wrap .form-field p { margin: 5px 0 0; font-size: 12px; color: var(--wp-muted); }
  @media (max-width: 900px) { #col-left, #col-right { flex: 1 1 100%%; } }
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
  /* WordPress core visibility & classic 2-column admin edit layout primitives */
  .hidden, .hide-if-js, #lost-connection-notice, .wp-auth-check-wrap { display: none; }
  #lost-connection-notice.is-open, .wp-auth-check-wrap.is-open { display: block; }
  #poststuff { padding-top: 10px; min-width: 0; }
  #post-body.columns-2 { display: grid; grid-template-columns: minmax(0, 1fr) 280px; gap: 20px; align-items: start; }
  #post-body.columns-2 #post-body-content { min-width: 0; width: 100%%; float: none; margin: 0; }
  #post-body.columns-2 #postbox-container-1 { width: 100%%; float: none; margin: 0; }
  #post-body.columns-2 #postbox-container-2 { min-width: 0; width: 100%%; float: none; grid-column: 1; }
  @media (max-width: 860px) { #post-body.columns-2 { grid-template-columns: 1fr; } }
  .metabox-holder .postbox-container { width: 100%%; }
  /* Collapsible system notices disclosure bar when 2+ notices stack above the fold */
  details.gopress-notices-collapse { background: var(--wp-surface); border: 1px solid var(--wp-border); border-left: 4px solid #d97706; border-radius: 8px; margin: 0 0 16px; overflow: hidden; box-shadow: 0 1px 2px rgba(0,0,0,.04); }
  details.gopress-notices-collapse > summary { list-style: none; display: flex; align-items: center; gap: 8px; padding: 9px 14px; cursor: pointer; font-size: 12.5px; color: var(--wp-text); user-select: none; }
  details.gopress-notices-collapse > summary::-webkit-details-marker { display: none; }
  details.gopress-notices-collapse .gp-notice-dot { width: 8px; height: 8px; border-radius: 999px; background: #d97706; flex-shrink: 0; }
  details.gopress-notices-collapse .gp-notice-hint { margin-left: auto; font-size: 11.5px; color: var(--wp-muted); }
  details.gopress-notices-collapse[open] > summary { border-bottom: 1px solid var(--wp-border); background: var(--wp-surface-alt); }
  details.gopress-notices-collapse .gopress-notices-body { padding: 8px 14px 10px; }
  details.gopress-notices-collapse .gopress-notices-body .notice,
  details.gopress-notices-collapse .gopress-notices-body div.error,
  details.gopress-notices-collapse .gopress-notices-body div.updated { margin: 8px 0; }
</style>
%s
</head>
<body class="%s">
<div id="wpwrap">
<div id="adminmenumain" role="navigation" aria-label="Main menu" style="display:none"><div id="adminmenuback"></div><div id="adminmenuwrap"><ul id="adminmenu"></ul></div></div>
<div id="wpcontent">
<div id="wpadminbar" style="display:none"></div>
<div id="wpbody" role="main">
<div id="wpbody-content">
<div class="wp-notices">%s</div>
%s
</div>
</div>
</div>
</div>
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
  function isCoreSpaAdminUrl(u) {
    var rel = u.pathname.replace(/^\/wp-admin\/?/, "");
    if (!rel) return true;
    if (rel === "admin.php" || rel === "admin-post.php" || rel === "options.php") return false;
    if (u.searchParams.get("page")) return false;
    var act = (u.searchParams.get("action") || "").trim();
    if ((rel === "post.php" || rel === "edit.php") && act && ["edit","post","editpost","trash","untrash","delete"].indexOf(act) === -1) return false;
    return true;
  }
  document.addEventListener("click", function(ev) {
    var a = ev.target && ev.target.closest ? ev.target.closest("a[href]") : null;
    if (!a || a.target === "_blank") return;
    var raw = a.getAttribute("href");
    if (raw && !raw.startsWith("#") && !raw.startsWith("javascript:")) {
      try {
        var u = new URL(raw, window.location.origin);
        if (u.origin === window.location.origin && u.pathname.startsWith("/wp-admin/") && isCoreSpaAdminUrl(u) && window.parent && window.parent !== window) {
          ev.preventDefault();
          window.parent.postMessage({ type: "gopress-admin-navigate", url: u.pathname + u.search + u.hash }, window.location.origin);
          return;
        }
      } catch (e) {}
    }
    var next = ensureEmbedded(raw);
    if (next && next !== raw) a.setAttribute("href", next);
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
		content.EscAttr(bodyClass),
		formattedNotices,
		bodyHTML,
		footerAssets,
	)
}
