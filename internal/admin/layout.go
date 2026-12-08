package admin

import (
	"fmt"
	"strings"

	"github.com/gopress/gopress/internal/auth"
	"github.com/gopress/gopress/internal/content"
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
