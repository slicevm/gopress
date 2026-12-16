package admin

import (
	"io/fs"
	"net/http"
	"path"
	"strings"

	"github.com/gopress/gopress/internal/lifecycle"
)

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
	actParam := strings.TrimSpace(r.URL.Query().Get("action"))
	isCustomAdminAction := (rel == "post.php" || rel == "admin.php" || rel == "admin-post.php" || rel == "edit.php") &&
		actParam != "" && actParam != "edit" && actParam != "post" && actParam != "editpost" && actParam != "trash" && actParam != "untrash" && actParam != "delete"
	isPluginAdminPage := rel == "admin.php" || rel == "admin-post.php" || isCustomAdminAction || (strings.HasSuffix(rel, ".php") && r.URL.Query().Get("page") != "")
	if r.URL.Query().Get("classic") == "1" || rel == "options.php" || isPluginAdminPage {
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
