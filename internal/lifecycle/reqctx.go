package lifecycle

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/gopress/gopress/internal/assets"
	"github.com/gopress/gopress/internal/auth"
	"github.com/gopress/gopress/internal/query"
)

// RedirectInfo represents an HTTP redirect issued by a WordPress plugin/theme (e.g. wp_redirect()).
type RedirectInfo struct {
	Location string            `json:"location"`
	Status   int               `json:"status"`
	Headers  map[string]string `json:"headers,omitempty"`
}

// ResponseHeader represents a single HTTP response header (preserving multi-value headers like Set-Cookie).
type ResponseHeader struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// RequestContext carries live per-request WordPress state across Go hooks and isolated SliceVM sandboxes.
type RequestContext struct {
	ID            string
	Method        string
	URL           string
	Headers       map[string]string
	Cookies       map[string]string
	GetParams     map[string]string
	PostParams    map[string]string
	RawBody       string
	User          *auth.User
	Assets        *assets.Queue
	IsAjax        bool
	CaptureOutput bool

	mu              sync.RWMutex
	query           *query.WPQuery
	redirect        *RedirectInfo
	responseHeaders []ResponseHeader
	statusCode      int
	earlyExit       bool
	capturedOutput  strings.Builder
	activeSandboxes map[string]int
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

// EnterSandbox marks a sandbox slug as actively executing on this request's synchronous call stack
// to prevent reentrant cross-sandbox deadlocks (e.g. theme -> elementor -> woocommerce -> elementor).
func (rc *RequestContext) EnterSandbox(slug string) {
	if rc == nil || slug == "" {
		return
	}
	rc.mu.Lock()
	if rc.activeSandboxes == nil {
		rc.activeSandboxes = make(map[string]int, 4)
	}
	rc.activeSandboxes[slug]++
	rc.mu.Unlock()
}

// LeaveSandbox pops a sandbox slug from this request's active call stack.
func (rc *RequestContext) LeaveSandbox(slug string) {
	if rc == nil || slug == "" {
		return
	}
	rc.mu.Lock()
	if rc.activeSandboxes != nil {
		if rc.activeSandboxes[slug] <= 1 {
			delete(rc.activeSandboxes, slug)
		} else {
			rc.activeSandboxes[slug]--
		}
	}
	rc.mu.Unlock()
}

// IsSandboxActive reports whether slug is already executing synchronously on this request's call stack.
func (rc *RequestContext) IsSandboxActive(slug string) bool {
	if rc == nil || slug == "" {
		return false
	}
	rc.mu.RLock()
	defer rc.mu.RUnlock()
	return rc.activeSandboxes[slug] > 0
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

// AddResponseHeaders appends HTTP response headers (including multiple Set-Cookie headers) emitted by sandboxes.
func (rc *RequestContext) AddResponseHeaders(hdrs []ResponseHeader) {
	if rc == nil || len(hdrs) == 0 {
		return
	}
	rc.mu.Lock()
	for _, h := range hdrs {
		if h.Name != "" {
			rc.responseHeaders = append(rc.responseHeaders, h)
		}
	}
	rc.mu.Unlock()
}

// AddResponseHeaderMap merges single-value headers (e.g. bridge.pendingHeaders).
func (rc *RequestContext) AddResponseHeaderMap(hdrs map[string]string) {
	if rc == nil || len(hdrs) == 0 {
		return
	}
	rc.mu.Lock()
	for k, v := range hdrs {
		if k != "" && v != "" {
			rc.responseHeaders = append(rc.responseHeaders, ResponseHeader{Name: k, Value: v})
		}
	}
	rc.mu.Unlock()
}

// FlushHeaders writes all accumulated sandbox response headers (Set-Cookie via Add, others via Set) onto w.
func (rc *RequestContext) FlushHeaders(w http.ResponseWriter) {
	if rc == nil || w == nil {
		return
	}
	rc.mu.RLock()
	hdrs := make([]ResponseHeader, len(rc.responseHeaders))
	copy(hdrs, rc.responseHeaders)
	rc.mu.RUnlock()
	for _, h := range hdrs {
		if strings.EqualFold(h.Name, "Set-Cookie") {
			w.Header().Add("Set-Cookie", h.Value)
		} else {
			w.Header().Set(h.Name, h.Value)
		}
	}
}

func (rc *RequestContext) SetStatusCode(code int) {
	if rc == nil || code <= 0 {
		return
	}
	rc.mu.Lock()
	if code != http.StatusOK || rc.statusCode == 0 {
		rc.statusCode = code
	}
	rc.mu.Unlock()
}

func (rc *RequestContext) StatusCode() int {
	if rc == nil {
		return http.StatusOK
	}
	rc.mu.RLock()
	defer rc.mu.RUnlock()
	if rc.statusCode <= 0 {
		return http.StatusOK
	}
	return rc.statusCode
}

func (rc *RequestContext) AppendOutput(out string) {
	if rc == nil || out == "" {
		return
	}
	rc.mu.Lock()
	rc.capturedOutput.WriteString(out)
	rc.mu.Unlock()
}

func (rc *RequestContext) RecordEarlyExit(out string) {
	if rc == nil {
		return
	}
	rc.mu.Lock()
	if out != "" {
		rc.capturedOutput.WriteString(out)
	}
	rc.earlyExit = true
	rc.mu.Unlock()
}

func (rc *RequestContext) EarlyExit() (bool, string) {
	if rc == nil {
		return false, ""
	}
	rc.mu.RLock()
	defer rc.mu.RUnlock()
	return rc.earlyExit, rc.capturedOutput.String()
}

func (rc *RequestContext) CapturedOutput() string {
	if rc == nil {
		return ""
	}
	rc.mu.RLock()
	defer rc.mu.RUnlock()
	return rc.capturedOutput.String()
}

// TakeOutput drains and resets captured hook output cleanly.
func (rc *RequestContext) TakeOutput() string {
	if rc == nil {
		return ""
	}
	rc.mu.Lock()
	defer rc.mu.Unlock()
	out := rc.capturedOutput.String()
	rc.capturedOutput.Reset()
	return out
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
