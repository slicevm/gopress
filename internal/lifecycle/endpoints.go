package lifecycle

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gopress/gopress/internal/assets"
	"github.com/gopress/gopress/internal/auth"
	"github.com/gopress/gopress/internal/content"
	"github.com/gopress/gopress/internal/hooks"
	"github.com/gopress/gopress/internal/query"
	"github.com/gopress/gopress/internal/security"
)

func (e *Engine) postPermalink(p query.Post) string {
	if p.PostType == "post" && len(p.PostDate) >= 7 {
		return fmt.Sprintf("%s/%s/%s/%s/", e.Cfg.HomeURL, p.PostDate[0:4], p.PostDate[5:7], p.PostName)
	}
	return fmt.Sprintf("%s/%s/", e.Cfg.HomeURL, p.PostName)
}

func (e *Engine) handleRSSFeed(ctx context.Context, w http.ResponseWriter, _ *http.Request, args query.QueryArgs, h *hooks.Registry) {
	wpq, err := e.Repo.Execute(ctx, args, h, true)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/rss+xml; charset=UTF-8")
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?><rss version="2.0"><channel>`)
	fmt.Fprintf(&b, "<title>%s</title><link>%s</link><description>%s</description>",
		content.EscHTML(e.Options.GetString(ctx, "blogname", "GoPress")),
		content.EscHTML(e.Cfg.HomeURL),
		content.EscHTML(e.Options.GetString(ctx, "blogdescription", "")))
	for _, p := range wpq.Posts {
		fmt.Fprintf(&b, "<item><title>%s</title><link>%s</link><guid>%s</guid><description><![CDATA[%s]]></description></item>",
			content.EscHTML(p.PostTitle), content.EscHTML(e.postPermalink(p)), content.EscHTML(p.GUID), p.PostExcerpt)
	}
	b.WriteString(`</channel></rss>`)
	_, _ = w.Write([]byte(b.String()))
}

func (e *Engine) handleLogin(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("action") == "logout" {
		http.SetCookie(w, &http.Cookie{
			Name:     e.Auth.LoggedInCookieName(),
			Value:    "",
			Path:     "/",
			HttpOnly: true,
			MaxAge:   -1,
		})
		http.Redirect(w, r, "/wp-login.php?loggedout=true", http.StatusFound)
		return
	}
	errMsg := ""
	if r.Method == http.MethodPost {
		_ = r.ParseForm()
		userLogin := r.FormValue("log")
		userPass := r.FormValue("pwd")
		u, err := e.Auth.GetUserByLogin(ctx, userLogin)
		if err == nil && u != nil && auth.CheckPassword(userPass, u.PasswordHash) {
			exp := time.Now().Add(48 * time.Hour).Unix()
			cookieVal := e.Auth.GenerateAuthCookie(u, exp, "gopress_sess", "logged_in")
			http.SetCookie(w, &http.Cookie{
				Name:     e.Auth.LoggedInCookieName(),
				Value:    cookieVal,
				Path:     "/",
				HttpOnly: true,
				SameSite: http.SameSiteLaxMode,
				Expires:  time.Unix(exp, 0),
			})
			http.Redirect(w, r, "/wp-admin/", http.StatusFound)
			return
		}
		errMsg = `<div class="login-error"><strong>Error:</strong> Invalid username or password.</div>`
		w.WriteHeader(http.StatusUnauthorized)
	}
	siteName := content.EscHTML(e.Options.GetString(ctx, "blogname", "GoPress"))
	w.Header().Set("Content-Type", "text/html; charset=UTF-8")
	fmt.Fprintf(w, `<!doctype html><html lang="en-US"><head><meta charset="UTF-8"/><meta name="viewport" content="width=device-width, initial-scale=1"/><title>Log In &lsaquo; %s &#8212; GoPress</title><style>
body{margin:0;background:#f0f0f1;color:#3c434a;font-family:-apple-system,BlinkMacSystemFont,"Segoe UI",Roboto,sans-serif;display:flex;align-items:center;justify-content:center;min-height:100vh}
.login-box{width:320px}
.login-logo{text-align:center;margin-bottom:18px;font-size:22px;font-weight:600;color:#1d2327}
.login-logo span{display:inline-block;padding:4px 10px;border-radius:6px;background:#2271b1;color:#fff;font-size:12px;margin-left:6px;vertical-align:2px}
form{background:#fff;border:1px solid #c3c4c7;padding:24px;box-shadow:0 1px 3px rgba(0,0,0,.04)}
label{display:block;font-size:14px;margin-bottom:14px}
input[type=text],input[type=password]{width:100%%;box-sizing:border-box;padding:8px 10px;margin-top:4px;border:1px solid #8c8f94;border-radius:4px;font-size:15px}
button{width:100%%;padding:9px;background:#2271b1;color:#fff;border:none;border-radius:3px;font-size:14px;font-weight:600;cursor:pointer}
button:hover{background:#135e96}
.login-error{background:#fff;border-left:4px solid #d63638;padding:10px 12px;margin-bottom:14px;font-size:13px}
.login-hint{text-align:center;font-size:12px;color:#646970;margin-top:14px}
</style></head><body><div class="login-box"><div class="login-logo">%s <span>GoPress</span></div>%s<form method="post" action="/wp-login.php"><label>Username or Email Address<input type="text" name="log" value="admin" required /></label><label>Password<input type="password" name="pwd" placeholder="gopress_admin_pass" required /></label><button type="submit">Log In</button></form><p class="login-hint"><a href="/">&larr; Go to %s</a> &middot; <a href="/_gopress/">Inspector</a></p></div></body></html>`,
		siteName, siteName, errMsg, siteName)
}

func (e *Engine) handleAdminAjax(ctx context.Context, w http.ResponseWriter, r *http.Request, reqHooks *hooks.Registry, user *auth.User) {
	if strings.Contains(strings.ToLower(r.Header.Get("Content-Type")), "multipart/form-data") {
		_ = r.ParseMultipartForm(8 << 20)
	} else {
		_ = r.ParseForm()
	}
	rc := RequestContextFrom(ctx)
	if rc != nil {
		rc.IsAjax = true
		rc.CaptureOutput = true
		if len(r.PostForm) > 0 {
			rc.PostParams = flattenPostForm(r)
		}
	}
	action := r.FormValue("action")
	if action == "" {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte("0"))
		return
	}
	// Canonical WordPress Core built-in admin-ajax actions (wp-admin/includes/ajax-actions.php)
	if action == "heartbeat" {
		resp := map[string]any{}
		nested := parseNestedFormValues(r.PostForm)
		hbData, _ := nested["data"].(map[string]any)
		if hbData == nil {
			hbData = map[string]any{}
		}
		screenID := r.FormValue("screen_id")
		if user != nil {
			if adminRT, ok := e.Runtime.(AdminRuntimeBridge); ok {
				if filtered, err := adminRT.ApplyAdminFilter(ctx, "heartbeat_received", resp, []any{hbData, screenID}); err == nil {
					if m, ok := filtered.(map[string]any); ok {
						resp = m
					}
				}
			}
			if reqHooks.HasFilter("heartbeat_received") {
				if filtered, err := reqHooks.ApplyFilters(ctx, "heartbeat_received", resp, hbData, screenID); err == nil {
					if m, ok := filtered.(map[string]any); ok {
						resp = m
					}
				}
			}
		} else if reqHooks.HasFilter("heartbeat_nopriv_received") {
			if filtered, err := reqHooks.ApplyFilters(ctx, "heartbeat_nopriv_received", resp, hbData, screenID); err == nil {
				if m, ok := filtered.(map[string]any); ok {
					resp = m
				}
			}
		}
		resp["server_time"] = time.Now().Unix()
		w.Header().Set("Content-Type", "application/json; charset=UTF-8")
		_ = json.NewEncoder(w).Encode(resp)
		return
	}
	if action == "rest-nonce" && user != nil {
		w.Header().Set("Content-Type", "text/plain; charset=UTF-8")
		_, _ = w.Write([]byte(e.Auth.CreateNonce("wp_rest", user.ID, "", time.Now())))
		return
	}
	// Canonical WordPress admin-ajax.php order: fire admin_init before wp_ajax_{$action}
	if rc != nil {
		rc.RecordAction("admin_init")
	}
	_ = reqHooks.DoAction(ctx, "admin_init")
	hookTag := "wp_ajax_nopriv_" + action
	if user != nil {
		hookTag = "wp_ajax_" + action
	}
	if !reqHooks.HasFilter(hookTag) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte("0"))
		return
	}
	if err := reqHooks.DoAction(ctx, hookTag); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if rc != nil {
		rc.FlushHeaders(w)
		if w.Header().Get("Content-Type") == "" {
			w.Header().Set("Content-Type", "text/html; charset=UTF-8")
		}
		st := rc.StatusCode()
		if st != http.StatusOK {
			w.WriteHeader(st)
		}
		_, _ = w.Write([]byte(security.RedactSecrets(rc.CapturedOutput(), e.Cfg.SecretList())))
		return
	}
	_, _ = w.Write([]byte("0"))
}

func (e *Engine) handleAdminShell(ctx context.Context, w http.ResponseWriter, r *http.Request, reqHooks *hooks.Registry, _ *assets.Queue, user *auth.User) {
	if user == nil {
		http.Redirect(w, r, "/wp-login.php", http.StatusFound)
		return
	}
	_ = reqHooks.DoAction(ctx, "admin_init")
	notices := ""
	e.mu.RLock()
	rt := e.Runtime
	e.mu.RUnlock()
	if rt != nil {
		if n, err := rt.InvokeAdminNotices(ctx); err == nil {
			notices = n
		}
	}
	_ = reqHooks.DoAction(ctx, "admin_notices")
	w.Header().Set("Content-Type", "text/html; charset=UTF-8")
	fmt.Fprintf(w, `<!doctype html><html><head><title>Dashboard &lsaquo; GoPress</title></head><body><h1>GoPress Admin</h1><div class="admin-notices">%s</div><p>Logged in as %s</p><p>Active theme: %s | Active plugins: %s</p></body></html>`,
		notices, content.EscHTML(user.DisplayName), content.EscHTML(e.activeTheme), content.EscHTML(strings.Join(e.activePlugs, ", ")))
}

func (e *Engine) serveStaticAsset(w http.ResponseWriter, r *http.Request) {
	// Security: NEVER expose PHP source code or dotfiles over static asset handler!
	lower := strings.ToLower(r.URL.Path)
	if strings.HasSuffix(lower, ".php") || strings.HasSuffix(lower, ".phtml") || strings.Contains(lower, "/.") {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}

	rel := strings.TrimPrefix(r.URL.Path, "/")
	roots := []string{
		".",
		filepath.Dir(e.Cfg.ContentDir),
		filepath.Join(e.Cfg.ContentDir, "wordpress"),
		e.Cfg.ContentDir,
	}
	if strings.HasPrefix(rel, "wp-includes/") || strings.HasPrefix(rel, "wp-admin/") {
		for up, dir := 0, "."; up <= 4; up, dir = up+1, filepath.Join(dir, "..") {
			ref := filepath.Join(dir, "reference", "wordpress")
			if st, err := os.Stat(ref); err == nil && st.IsDir() {
				roots = append(roots, ref)
				break
			}
		}
	}
	relAlt := strings.TrimPrefix(rel, "wp-content/")
	for _, root := range roots {
		for _, candidate := range []string{rel, relAlt} {
			abs, err := security.SafeJoin(root, candidate)
			if err != nil {
				continue
			}
			if st, err := os.Stat(abs); err == nil && !st.IsDir() {
				http.ServeFile(w, r, abs)
				return
			}
		}
	}
	// General plugin asset fallback: when a plugin seeded a `<plugin>-<asset>` attachment in wp_posts
	// (e.g. from an imported DB) whose file wasn't synced into uploads yet, check plugins/<plugin>/assets/images/<asset>.
	if strings.HasPrefix(rel, "wp-content/uploads/") {
		base := filepath.Base(rel)
		if dash := strings.IndexByte(base, '-'); dash > 0 && dash < len(base)-1 {
			plugSlug := base[:dash]
			imgName := base[dash+1:]
			for _, root := range roots {
				if abs, err := security.SafeJoin(root, filepath.Join("plugins", plugSlug, "assets", "images", imgName)); err == nil {
					if st, err := os.Stat(abs); err == nil && !st.IsDir() {
						http.ServeFile(w, r, abs)
						return
					}
				}
			}
		}
	}
	http.NotFound(w, r)
}

func flattenQuery(r *http.Request) map[string]string {
	out := make(map[string]string)
	for k, vals := range r.URL.Query() {
		if len(vals) > 0 {
			out[k] = vals[0]
		}
	}
	return out
}

func flattenPostForm(r *http.Request) map[string]string {
	out := make(map[string]string)
	for k, vals := range r.PostForm {
		if len(vals) > 0 {
			out[k] = vals[0]
		}
	}
	return out
}

// parseNestedFormValues decodes PHP-style bracketed form keys (e.g. `data[elementor_post_lock][post_ID]=100`)
// into nested map[string]any structures matching PHP's $_POST / parse_str semantics.
func parseNestedFormValues(vals url.Values) map[string]any {
	root := make(map[string]any)
	for rawKey, vs := range vals {
		if len(vs) == 0 {
			continue
		}
		val := vs[len(vs)-1]
		if !strings.Contains(rawKey, "[") {
			root[rawKey] = val
			continue
		}
		var keys []string
		if br := strings.IndexByte(rawKey, '['); br > 0 {
			keys = append(keys, rawKey[:br])
			rest := rawKey[br:]
			for len(rest) > 0 && rest[0] == '[' {
				end := strings.IndexByte(rest, ']')
				if end < 0 {
					break
				}
				keys = append(keys, rest[1:end])
				rest = rest[end+1:]
			}
		}
		if len(keys) == 0 {
			root[rawKey] = val
			continue
		}
		cur := root
		for i := 0; i < len(keys)-1; i++ {
			k := keys[i]
			next, ok := cur[k].(map[string]any)
			if !ok {
				next = make(map[string]any)
				cur[k] = next
			}
			cur = next
		}
		cur[keys[len(keys)-1]] = val
	}
	return root
}

func flattenHeaders(r *http.Request) map[string]string {
	out := make(map[string]string, len(r.Header)+1)
	if r.Host != "" {
		out["host"] = r.Host
	}
	for k, vals := range r.Header {
		if len(vals) > 0 {
			out[strings.ToLower(k)] = vals[0]
		}
	}
	return out
}

func flattenCookies(r *http.Request) map[string]string {
	out := make(map[string]string)
	for _, c := range r.Cookies() {
		// Match PHP's $_COOKIE superglobal behavior: URL-decode cookie values (e.g. %7C -> | in WooCommerce sessions).
		if dec, err := url.QueryUnescape(c.Value); err == nil {
			out[c.Name] = dec
		} else {
			out[c.Name] = c.Value
		}
	}
	return out
}

func writeRedirectResponse(w http.ResponseWriter, redir *RedirectInfo) {
	status := redir.Status
	if status < 300 || status >= 400 {
		status = http.StatusFound
	}
	for k, v := range redir.Headers {
		if k != "" && v != "" {
			w.Header().Set(k, v)
		}
	}
	if redir.Location != "" {
		w.Header().Set("Location", redir.Location)
	}
	w.WriteHeader(status)
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (sw *statusWriter) WriteHeader(code int) {
	sw.status = code
	sw.ResponseWriter.WriteHeader(code)
}

// MarshalJSONBytes ensures RequestTrace serializes cleanly.
func (rt RequestTrace) MarshalJSONBytes() ([]byte, error) {
	return json.Marshal(rt)
}
