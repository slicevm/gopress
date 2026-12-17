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
	activeSandboxes    map[string]int
	didActions         map[string]int
	preRenderedContent map[int64]string
	extraBodyClasses   []string
	purityStack        []*PurityScope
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

// RecordAction records that a canonical WordPress Core lifecycle action fired on this request
// so every isolated plugin/theme sandbox sees accurate did_action() counts even if it registered no callback.
func (rc *RequestContext) RecordAction(tag string) {
	if rc == nil || tag == "" {
		return
	}
	rc.mu.Lock()
	if rc.didActions == nil {
		rc.didActions = make(map[string]int, 8)
	}
	rc.didActions[tag]++
	rc.mu.Unlock()
}

// DidActionsSnapshot returns a shallow copy of the request's canonical lifecycle action counts.
func (rc *RequestContext) DidActionsSnapshot() map[string]int {
	if rc == nil {
		return nil
	}
	rc.mu.RLock()
	defer rc.mu.RUnlock()
	if len(rc.didActions) == 0 {
		return nil
	}
	out := make(map[string]int, len(rc.didActions))
	for k, v := range rc.didActions {
		out[k] = v
	}
	return out
}

// SetPreRenderedContent caches the filtered `the_content` output for a post on this request
// (evaluated directly from Go so themes avoid nested synchronous RPC timeouts and duplicate work).
func (rc *RequestContext) SetPreRenderedContent(postID int64, html string) {
	if rc == nil || postID <= 0 {
		return
	}
	rc.mu.Lock()
	if rc.preRenderedContent == nil {
		rc.preRenderedContent = make(map[int64]string, 2)
	}
	rc.preRenderedContent[postID] = html
	rc.mu.Unlock()
}

// PreRenderedContent returns the cached filtered `the_content` for postID if already computed.
func (rc *RequestContext) PreRenderedContent(postID int64) (string, bool) {
	if rc == nil || postID <= 0 {
		return "", false
	}
	rc.mu.RLock()
	defer rc.mu.RUnlock()
	v, ok := rc.preRenderedContent[postID]
	return v, ok
}

// SetExtraBodyClasses stores plugin-contributed body classes (e.g. woocommerce, woocommerce-page)
// evaluated prior to plugin template rendering so delegated theme headers include them cleanly.
func (rc *RequestContext) SetExtraBodyClasses(classes []string) {
	if rc == nil {
		return
	}
	rc.mu.Lock()
	rc.extraBodyClasses = append([]string(nil), classes...)
	rc.mu.Unlock()
}

// ExtraBodyClasses returns a copy of any pre-computed plugin body classes.
func (rc *RequestContext) ExtraBodyClasses() []string {
	if rc == nil {
		return nil
	}
	rc.mu.RLock()
	defer rc.mu.RUnlock()
	if len(rc.extraBodyClasses) == 0 {
		return nil
	}
	return append([]string(nil), rc.extraBodyClasses...)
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

// PushPurityScope opens a nested purity tracking scope for a hook, fragment, REST, or AJAX call.
func (rc *RequestContext) PushPurityScope() *PurityScope {
	if rc == nil {
		return nil
	}
	sc := NewPurityScope()
	rc.mu.Lock()
	rc.purityStack = append(rc.purityStack, sc)
	rc.mu.Unlock()
	return sc
}

// PopPurityScope closes the active purity scope and merges its side effects upward into any parent scope.
func (rc *RequestContext) PopPurityScope() *PurityScope {
	if rc == nil {
		return nil
	}
	rc.mu.Lock()
	n := len(rc.purityStack)
	if n == 0 {
		rc.mu.Unlock()
		return nil
	}
	top := rc.purityStack[n-1]
	rc.purityStack = rc.purityStack[:n-1]
	var parent *PurityScope
	if n > 1 {
		parent = rc.purityStack[n-2]
	}
	rc.mu.Unlock()
	if parent != nil {
		parent.MergeFrom(top)
	}
	return top
}

// CurrentPurityScope returns the innermost active PurityScope on this request, or nil.
func (rc *RequestContext) CurrentPurityScope() *PurityScope {
	if rc == nil {
		return nil
	}
	rc.mu.RLock()
	n := len(rc.purityStack)
	var top *PurityScope
	if n > 0 {
		top = rc.purityStack[n-1]
	}
	rc.mu.RUnlock()
	return top
}

// ResponseHeadersSnapshot returns a copy of accumulated sandbox response headers.
func (rc *RequestContext) ResponseHeadersSnapshot() []ResponseHeader {
	if rc == nil {
		return nil
	}
	rc.mu.RLock()
	defer rc.mu.RUnlock()
	if len(rc.responseHeaders) == 0 {
		return nil
	}
	out := make([]ResponseHeader, len(rc.responseHeaders))
	copy(out, rc.responseHeaders)
	return out
}

func (rc *RequestContext) SetRedirect(r *RedirectInfo) {
	if rc == nil || r == nil || r.Location == "" {
		return
	}
	rc.mu.Lock()
	if rc.redirect == nil {
		rc.redirect = r
	}
	var ps *PurityScope
	if n := len(rc.purityStack); n > 0 {
		ps = rc.purityStack[n-1]
	}
	rc.mu.Unlock()
	if ps != nil {
		ps.MarkImpure(ImpureRedirectOrExit)
	}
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
	hasSetCookie := false
	rc.mu.Lock()
	for _, h := range hdrs {
		if h.Name != "" {
			rc.responseHeaders = append(rc.responseHeaders, h)
			if strings.EqualFold(h.Name, "Set-Cookie") {
				hasSetCookie = true
			}
		}
	}
	var ps *PurityScope
	if hasSetCookie && len(rc.purityStack) > 0 {
		ps = rc.purityStack[len(rc.purityStack)-1]
	}
	rc.mu.Unlock()
	if ps != nil {
		ps.MarkImpure(ImpureRedirectOrExit)
	}
}

// AddResponseHeaderMap merges single-value headers (e.g. bridge.pendingHeaders).
func (rc *RequestContext) AddResponseHeaderMap(hdrs map[string]string) {
	if rc == nil || len(hdrs) == 0 {
		return
	}
	hasSetCookie := false
	rc.mu.Lock()
	for k, v := range hdrs {
		if k != "" && v != "" {
			rc.responseHeaders = append(rc.responseHeaders, ResponseHeader{Name: k, Value: v})
			if strings.EqualFold(k, "Set-Cookie") {
				hasSetCookie = true
			}
		}
	}
	var ps *PurityScope
	if hasSetCookie && len(rc.purityStack) > 0 {
		ps = rc.purityStack[len(rc.purityStack)-1]
	}
	rc.mu.Unlock()
	if ps != nil {
		ps.MarkImpure(ImpureRedirectOrExit)
	}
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
	var ps *PurityScope
	if code != http.StatusOK && len(rc.purityStack) > 0 {
		ps = rc.purityStack[len(rc.purityStack)-1]
	}
	rc.mu.Unlock()
	if ps != nil {
		ps.MarkImpure(ImpureRedirectOrExit)
	}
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
