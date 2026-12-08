package admin

import (
	"net/http"
	"time"

	"github.com/gopress/gopress/internal/auth"
	"github.com/gopress/gopress/internal/lifecycle"
)

// authenticateCookie validates the WordPress logged_in cookie from an incoming HTTP request.
// Single shared auth helper used by SPAHandler, API, and legacy SSR Handler.
func authenticateCookie(eng *lifecycle.Engine, r *http.Request) (*auth.User, string) {
	c, err := r.Cookie(eng.Auth.LoggedInCookieName())
	if err != nil || c.Value == "" {
		return nil, ""
	}
	u, tok, ok := eng.Auth.ValidateAuthCookie(r.Context(), c.Value, "logged_in", time.Now())
	if !ok || u == nil {
		return nil, ""
	}
	return u, tok
}
