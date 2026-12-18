package admin

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"strings"

	"github.com/gopress/gopress/internal/lifecycle"
)

// isPluginAdminRequest returns true when a /wp-admin/ path+query targets a WordPress plugin
// or classic PHP screen that should be rendered by the GoPress WP Admin host handler rather
// than the React 19 Admin SPA shell.
func isPluginAdminRequest(rel string, q url.Values) bool {
	if rel == "options.php" || rel == "admin.php" || rel == "admin-post.php" {
		return true
	}
	actParam := strings.TrimSpace(q.Get("action"))
	isCustomAdminAction := (rel == "post.php" || rel == "admin.php" || rel == "admin-post.php" || rel == "edit.php") &&
		actParam != "" && actParam != "edit" && actParam != "post" && actParam != "editpost" && actParam != "trash" && actParam != "untrash" && actParam != "delete"
	if isCustomAdminAction {
		return true
	}
	return strings.HasSuffix(rel, ".php") && q.Get("page") != ""
}

// isNonPluginAdminURL reports whether a redirect or link URL points to a core /wp-admin/ screen
// handled natively by the GoPress Admin SPA (e.g. edit.php?post_type=shop_coupon, plugins.php).
func isNonPluginAdminURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	if !strings.HasPrefix(u.Path, "/wp-admin") {
		return false
	}
	rel := strings.TrimPrefix(strings.TrimPrefix(u.Path, "/wp-admin"), "/")
	if rel == "" {
		return true
	}
	return !isPluginAdminRequest(rel, u.Query())
}

// renderEmbeddedNavigateBridge emits a lightweight postMessage handoff document instead of
// ever serving the React Admin SPA inside an embedded plugin iframe (preventing SPA-inside-iframe inception).
func renderEmbeddedNavigateBridge(w http.ResponseWriter, targetURL string) {
	cleaned := targetURL
	if u, err := url.Parse(targetURL); err == nil {
		q := u.Query()
		q.Del("embedded")
		q.Del("theme")
		q.Del("_r")
		u.RawQuery = q.Encode()
		cleaned = u.RequestURI()
		if u.Fragment != "" {
			cleaned += "#" + u.Fragment
		}
	}
	encoded, _ := json.Marshal(cleaned)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = fmt.Fprintf(w, `<!doctype html><html><head><meta charset="utf-8"><title>Redirecting…</title></head><body style="margin:0;padding:24px;font-family:system-ui,sans-serif;color:#64748b;font-size:13px">Opening screen…<script>(function(){var target=%s;if(window.parent&&window.parent!==window){window.parent.postMessage({type:"gopress-admin-navigate",url:target},window.location.origin);}else{window.location.replace(target);}})();</script></body></html>`, string(encoded))
}

// SPAHandler serves the modern React 19 Slack+Asana+2026 WordPress Admin SPA at /wp-admin/
// while preserving authentication redirects and legacy /wp-admin/admin-ajax.php compatibility.
type SPAHandler struct {
	engine  *lifecycle.Engine
	distFS  fs.FS
	fileSrv http.Handler
	legacy  *Handler
}

// NewSPAHandler constructs the embedded SPA handler mounted at /wp-admin/.
func NewSPAHandler(eng *lifecycle.Engine, distFS fs.FS) *SPAHandler {
	return &SPAHandler{
		engine:  eng,
		distFS:  distFS,
		fileSrv: http.FileServer(http.FS(distFS)),
		legacy:  NewHandler(eng),
	}
}

func (s *SPAHandler) isAuthenticated(r *http.Request) bool {
	u, _ := authenticateCookie(s.engine, r)
	return u != nil
}

// ServeHTTP enforces WordPress cookie authentication, serves static Vite assets,
// and falls back to index.html for client-side navigation.
func (s *SPAHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	rel := strings.TrimPrefix(r.URL.Path, "/wp-admin")
	rel = strings.TrimPrefix(rel, "/")

	// Delegate classic SSR admin (?classic=1), WordPress Settings API (/wp-admin/options.php),
	// custom plugin admin_action_{$action} routes (e.g. /wp-admin/post.php?post=100&action=elementor),
	// and all WordPress plugin admin pages (/wp-admin/admin.php, options-general.php?page=..., tools.php?page=..., etc.)
	// directly to the WordPress Admin host handler.
	if r.URL.Query().Get("classic") == "1" || isPluginAdminRequest(rel, r.URL.Query()) {
		s.legacy.ServeHTTP(w, r)
		return
	}

	// Enforce WordPress cookie auth on all /wp-admin/ screens (allow static assets if already authenticated or JS/CSS)
	isStaticAsset := strings.HasPrefix(rel, "assets/")
	if !isStaticAsset && !s.isAuthenticated(r) {
		http.Redirect(w, r, "/wp-login.php?redirect_to="+r.URL.RequestURI(), http.StatusFound)
		return
	}

	// Serve static bundle assets (JS/CSS/icons) cleanly
	if rel != "" {
		clean := path.Clean(rel)
		if !strings.HasPrefix(clean, "..") {
			if f, err := s.distFS.Open(clean); err == nil {
				st, statErr := f.Stat()
				_ = f.Close()
				if statErr == nil && !st.IsDir() {
					r2 := r.Clone(r.Context())
					r2.URL.Path = "/" + clean
					s.fileSrv.ServeHTTP(w, r2)
					return
				}
			}
		}
	}

	// Never nest the React Admin SPA inside a plugin screen iframe (?embedded=1):
	// hand navigation cleanly back to the parent Admin SPA shell.
	if r.URL.Query().Get("embedded") == "1" {
		renderEmbeddedNavigateBridge(w, r.URL.RequestURI())
		return
	}

	// SPA fallback: serve index.html
	idx, err := fs.ReadFile(s.distFS, "index.html")
	if err != nil {
		s.legacy.ServeHTTP(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(idx)
}
