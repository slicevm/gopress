package lifecycle

import (
	"context"
	"strconv"
	"sync"
	"sync/atomic"

	"github.com/gopress/gopress/internal/auth"
	"github.com/gopress/gopress/internal/query"
)

// RedirectInfo represents an HTTP redirect issued by a WordPress plugin/theme (e.g. wp_redirect()).
type RedirectInfo struct {
	Location string            `json:"location"`
	Status   int               `json:"status"`
	Headers  map[string]string `json:"headers,omitempty"`
}

// RequestContext carries live per-request WordPress state across Go hooks and isolated SliceVM sandboxes.
type RequestContext struct {
	ID         string
	Method     string
	URL        string
	Headers    map[string]string
	Cookies    map[string]string
	GetParams  map[string]string
	PostParams map[string]string
	User       *auth.User

	mu       sync.RWMutex
	query    *query.WPQuery
	redirect *RedirectInfo
}

var nextReqID atomic.Uint64

// NewRequestContext creates a new RequestContext with a unique ID for cross-sandbox correlation.
func NewRequestContext(method, url string) *RequestContext {
	return &RequestContext{
		ID:     "req_" + strconv.FormatUint(nextReqID.Add(1), 10),
		Method: method,
		URL:    url,
	}
}

func (rc *RequestContext) SetQuery(q *query.WPQuery) {
	if rc == nil {
		return
	}
	rc.mu.Lock()
	rc.query = q
	rc.mu.Unlock()
}

func (rc *RequestContext) Query() *query.WPQuery {
	if rc == nil {
		return nil
	}
	rc.mu.RLock()
	defer rc.mu.RUnlock()
	return rc.query
}

func (rc *RequestContext) SetRedirect(r *RedirectInfo) {
	if rc == nil || r == nil || r.Location == "" {
		return
	}
	rc.mu.Lock()
	if rc.redirect == nil {
		rc.redirect = r
	}
	rc.mu.Unlock()
}

func (rc *RequestContext) Redirect() *RedirectInfo {
	if rc == nil {
		return nil
	}
	rc.mu.RLock()
	defer rc.mu.RUnlock()
	return rc.redirect
}

type reqCtxKey struct{}

// WithRequestContext attaches a RequestContext to a Go context.
func WithRequestContext(ctx context.Context, rc *RequestContext) context.Context {
	return context.WithValue(ctx, reqCtxKey{}, rc)
}

// RequestContextFrom retrieves the active RequestContext from ctx, or nil if absent.
func RequestContextFrom(ctx context.Context) *RequestContext {
	if ctx == nil {
		return nil
	}
	rc, _ := ctx.Value(reqCtxKey{}).(*RequestContext)
	return rc
}
