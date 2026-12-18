package lifecycle

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/gopress/gopress/internal/assets"
	"github.com/gopress/gopress/internal/auth"
	"github.com/gopress/gopress/internal/hooks"
	"github.com/gopress/gopress/internal/query"
	"github.com/gopress/gopress/internal/security"
)

type cachedFragment struct {
	Output         string           `json:"o"`
	AssetOps       []assets.QueueOp `json:"a,omitempty"`
	NonceTemplates []string         `json:"nt,omitempty"`
}

type cachedAjaxResponse struct {
	Status         int              `json:"s"`
	ContentType    string           `json:"ct"`
	Body           string           `json:"b"`
	Headers        []ResponseHeader `json:"h,omitempty"`
	VerifiedNonces []string         `json:"vn,omitempty"`
	NonceTemplates []string         `json:"nt,omitempty"`
}

type cachedRESTResponse struct {
	Status         int               `json:"s"`
	ContentType    string            `json:"ct"`
	Headers        map[string]string `json:"h,omitempty"`
	Body           string            `json:"b"`
	VerifiedNonces []string          `json:"vn,omitempty"`
	NonceTemplates []string          `json:"nt,omitempty"`
}

// bootNoncePrefix is a per-process 64-bit CSPRNG prefix for nonce-placeholder sentinels.
// Strictly alphanumeric + underscore so it is 100% invariant under esc_html, esc_attr,
// urlencode, and JSON encoding, and unguessable by untrusted user content.
var bootNoncePrefix = func() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "__GP_NS_fallback_"
	}
	return "__GP_NS_" + hex.EncodeToString(b[:]) + "_"
}()

func nonceSentinel(idx int) string {
	return fmt.Sprintf("%s%d__", bootNoncePrefix, idx)
}

func nonceSplitEnabled() bool {
	return os.Getenv("GOPRESS_MEMO_NONCE_SPLIT") != "0"
}

// templateNonces replaces any generated 10-char WordPress nonce tokens present in body with unique
// per-boot CSPRNG sentinels so pure outputs containing nonces can be cached safely and re-hydrated
// with fresh user-bound nonces. Unused nonces (generated in hooks but never emitted) are ignored.
func templateNonces(body string, created []NonceRecord) (templated string, actions []string, ok bool) {
	if len(created) == 0 {
		return body, nil, true
	}
	if !nonceSplitEnabled() {
		return "", nil, false
	}
	if strings.Contains(body, bootNoncePrefix) {
		return "", nil, false
	}
	out := body
	seenTok := make(map[string]int, len(created))
	for _, rec := range created {
		if len(rec.Token) != 10 {
			return "", nil, false
		}
		if !strings.Contains(out, rec.Token) {
			continue
		}
		if _, dup := seenTok[rec.Token]; dup {
			continue
		}
		idx := len(actions)
		sentinel := nonceSentinel(idx)
		out = strings.ReplaceAll(out, rec.Token, sentinel)
		seenTok[rec.Token] = idx
		actions = append(actions, rec.Action)
	}
	return out, actions, true
}

// injectFreshNonces substitutes every nonce sentinel with a newly generated user-bound WordPress nonce
// and runs a fail-closed leak guard ensuring zero raw placeholders ever escape to the wire.
func (e *Engine) injectFreshNonces(body string, actions []string, user *auth.User) string {
	if len(actions) == 0 || e.Auth == nil {
		return body
	}
	var uid int64
	if user != nil {
		uid = user.ID
	}
	now := time.Now()
	pairs := make([]string, 0, len(actions)*2)
	for i, act := range actions {
		fresh := e.Auth.CreateNonce(act, uid, "", now)
		pairs = append(pairs, nonceSentinel(i), fresh)
	}
	out := strings.NewReplacer(pairs...).Replace(body)
	if e.MemoCache != nil {
		e.MemoCache.RecordNonceTemplateHit(len(actions))
	}
	return out
}

// HasLeakedNonceSentinel returns true if any raw boot nonce sentinel survived stamping (fail-closed guard).
func (e *Engine) HasLeakedNonceSentinel(out string) bool {
	if strings.Contains(out, bootNoncePrefix) {
		if e.MemoCache != nil {
			e.MemoCache.RecordNonceGuardRejection()
		}
		return true
	}
	return false
}

func (e *Engine) pluginsHash() string {
	e.mu.RLock()
	theme := e.activeTheme
	plugs := append([]string(nil), e.activePlugs...)
	e.mu.RUnlock()
	sort.Strings(plugs)
	sum := sha256.Sum256([]byte(theme + "|" + strings.Join(plugs, ",")))
	return hex.EncodeToString(sum[:6])
}

func (e *Engine) memoVersionStamp() string {
	return e.MemoVersionStamp()
}

// MemoVersionStamp returns the canonical multi-domain data epoch string used to key L0/L1/L2 caches.
func (e *Engine) MemoVersionStamp() string {
	var optVer uint64
	if e.Options != nil {
		optVer = e.Options.Version()
	}
	return e.Versions.Stamp(optVer, e.pluginsHash())
}

type cachedAdminPage struct {
	ResultJSON      string   `json:"r"`
	NonceTemplates  []string `json:"nt,omitempty"`
	EditLockPostIDs []int64  `json:"el,omitempty"`
}

func (e *Engine) AdminPageMemoKey(req AdminPageRequest) string {
	if e.MemoCache == nil || !e.MemoCache.Enabled() {
		return ""
	}
	if req.Method != "" && req.Method != http.MethodGet && req.Method != http.MethodHead {
		return ""
	}
	if req.PageSlug == "" {
		return ""
	}
	for k, v := range req.Headers {
		if strings.EqualFold(k, "Cache-Control") && (strings.Contains(strings.ToLower(v), "no-cache") || strings.Contains(strings.ToLower(v), "no-store")) {
			return ""
		}
	}
	keys := make([]string, 0, len(req.GetParams))
	for k := range req.GetParams {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var qb strings.Builder
	for _, k := range keys {
		qb.WriteString(k)
		qb.WriteByte('=')
		qb.WriteString(req.GetParams[k])
		qb.WriteByte('&')
	}
	return fmt.Sprintf("admin:%s:%s:%s:%s:%s",
		req.PageSlug, req.PageNow, shortSHA256(qb.String()), e.MemoVersionStamp(), memoUserScope(req.User))
}

// HydrateCachedAdminPage decodes a cached admin page payload, stamps fresh user-bound nonces,
// verifies fail-closed that no raw sentinel leaked, and refreshes advisory _edit_lock post meta.
func (e *Engine) HydrateCachedAdminPage(ctx context.Context, raw []byte, req AdminPageRequest) (*AdminPageResult, bool) {
	var cached cachedAdminPage
	if json.Unmarshal(raw, &cached) != nil || cached.ResultJSON == "" {
		return nil, false
	}
	stamped := e.injectFreshNonces(cached.ResultJSON, cached.NonceTemplates, req.User)
	if e.HasLeakedNonceSentinel(stamped) {
		return nil, false
	}
	var res AdminPageResult
	if json.Unmarshal([]byte(stamped), &res) != nil {
		return nil, false
	}
	if len(cached.EditLockPostIDs) > 0 && req.User != nil && e.Repo != nil {
		lockVal := fmt.Sprintf("%d:%d", time.Now().Unix(), req.User.ID)
		for _, pid := range cached.EditLockPostIDs {
			_ = e.Repo.UpdatePostMeta(ctx, pid, "_edit_lock", lockVal)
		}
	}
	return &res, true
}

// LookupCachedAdminPage retrieves a purity-memoized plugin admin page (such as Elementor Settings,
// Elementor Site Builder shell, or WooCommerce admin screens), stamps fresh per-user nonces across
// all HTML/script/localized fields, and refreshes any advisory _edit_lock post timestamps in Go.
func (e *Engine) LookupCachedAdminPage(ctx context.Context, req AdminPageRequest) (*AdminPageResult, string, bool) {
	key := e.AdminPageMemoKey(req)
	if key == "" {
		return nil, "", false
	}
	raw, ok := e.MemoCache.Get(key)
	if !ok {
		return nil, key, false
	}
	res, ok := e.HydrateCachedAdminPage(ctx, raw, req)
	if !ok {
		return nil, key, false
	}
	return res, key, true
}

// StoreCachedAdminPage persists a pure (modulo nonces & advisory _edit_lock) AdminPageResult into MemoCache
// and returns the marshaled bytes for SingleFlight publication.
func (e *Engine) StoreCachedAdminPage(key string, res *AdminPageResult, ps *PurityScope) ([]byte, bool) {
	if e.MemoCache == nil || !e.MemoCache.Enabled() || key == "" || res == nil {
		return nil, false
	}
	if !res.Found || res.Redirect != nil || (res.StatusCode >= 400 && res.StatusCode != 0) || strings.TrimSpace(res.HTML) == "" {
		return nil, false
	}
	for _, h := range res.ResponseHeaders {
		if strings.EqualFold(h.Name, "Set-Cookie") {
			e.MemoCache.RecordImpure("set_cookie")
			return nil, false
		}
	}
	for k := range res.Headers {
		if strings.EqualFold(k, "Set-Cookie") {
			e.MemoCache.RecordImpure("set_cookie")
			return nil, false
		}
	}
	if ps == nil || !ps.IsPureExceptNonces() {
		if ps != nil && !ps.IsPure() {
			e.MemoCache.RecordImpure(ps.Reason().String())
		}
		return nil, false
	}
	rawRes, err := json.Marshal(res)
	if err != nil {
		return nil, false
	}
	if ps.HasEscapedDateIn(string(rawRes)) {
		ps.MarkImpure(ImpureNonDeterministic)
		e.MemoCache.RecordImpure(ps.Reason().String())
		return nil, false
	}
	templated, nonceActs, okT := templateNonces(string(rawRes), ps.CreatedNoncesSnapshot())
	if !okT {
		e.MemoCache.RecordImpure("nonce_collision")
		return nil, false
	}
	entry := cachedAdminPage{
		ResultJSON:      templated,
		NonceTemplates:  nonceActs,
		EditLockPostIDs: ps.EditLockPostIDs(),
	}
	if blob, err := json.Marshal(entry); err == nil {
		e.MemoCache.Set(key, blob)
		return blob, true
	}
	return nil, false
}

func requestHasNoCacheHeader(r *http.Request) bool {
	if r == nil {
		return false
	}
	cc := strings.ToLower(r.Header.Get("Cache-Control"))
	if strings.Contains(cc, "no-cache") || strings.Contains(cc, "no-store") {
		return true
	}
	return strings.Contains(strings.ToLower(r.Header.Get("Pragma")), "no-cache")
}

func requestHasVolatileSessionCookie(r *http.Request) bool {
	if r == nil {
		return false
	}
	for _, c := range r.Cookies() {
		name := strings.ToLower(c.Name)
		// Never let client-side analytics/attribution cookies (e.g. WooCommerce Sourcebuster
		// `sbjs_session`, GA `_ga*`, Clarity `_clsk`, Meta `_fbp`) disable MemoCache!
		if strings.HasPrefix(name, "sbjs_") ||
			strings.HasPrefix(name, "_ga") ||
			strings.HasPrefix(name, "_gid") ||
			strings.HasPrefix(name, "_fb") ||
			strings.HasPrefix(name, "_cl") ||
			strings.HasPrefix(name, "__utm") {
			continue
		}
		if name == "woocommerce_items_in_cart" ||
			name == "phpsessid" ||
			name == "edd_items_in_cart" ||
			strings.HasPrefix(name, "wp_woocommerce_session_") ||
			strings.HasPrefix(name, "woocommerce_cart_hash") ||
			strings.HasPrefix(name, "wp-postpass_") ||
			strings.HasPrefix(name, "comment_author_") ||
			strings.HasPrefix(name, "yith_wcwl_session_") ||
			strings.HasPrefix(name, "wp_session") ||
			strings.HasPrefix(name, "wc_cart_") {
			return true
		}
	}
	return false
}

func (e *Engine) isFragmentMemoEligible(r *http.Request) bool {
	if e.MemoCache == nil || !e.MemoCache.Enabled() || r == nil {
		return false
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	if requestHasNoCacheHeader(r) || requestHasVolatileSessionCookie(r) {
		return false
	}
	q := r.URL.Query()
	for _, k := range []string{"nocache", "preview", "elementor-preview", "customize_changeset_uuid", "add-to-cart", "remove_item", "wc-ajax", "apply_coupon"} {
		if q.Get(k) != "" {
			return false
		}
	}
	return true
}

func memoUserScope(user *auth.User) string {
	if user == nil {
		return "anon"
	}
	return fmt.Sprintf("u%d", user.ID)
}

func shortSHA256(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:8])
}

type cachedFrontRender struct {
	HTML           string           `json:"h"`
	ContentType    string           `json:"ct,omitempty"`
	Headers        []ResponseHeader `json:"hdr,omitempty"`
	NonceTemplates []string         `json:"nt,omitempty"`
}

func (e *Engine) preHookFrontMemoKey(r *http.Request, user *auth.User) string {
	return fmt.Sprintf("prefront:%s:%s:%s:%s",
		r.URL.Path, canonicalQueryHash(r), e.memoVersionStamp(), memoUserScope(user))
}

func (e *Engine) lookupPreHookFrontRender(r *http.Request, user *auth.User) (cachedFrontRender, string, bool) {
	if !e.isFragmentMemoEligible(r) {
		return cachedFrontRender{}, "", false
	}
	p := r.URL.Path
	if strings.HasPrefix(p, "/cart") || strings.HasPrefix(p, "/checkout") || strings.HasPrefix(p, "/my-account") {
		return cachedFrontRender{}, "", false
	}
	key := e.preHookFrontMemoKey(r, user)
	raw, ok := e.MemoCache.Get(key)
	if !ok {
		return cachedFrontRender{}, key, false
	}
	var entry cachedFrontRender
	if json.Unmarshal(raw, &entry) != nil {
		return cachedFrontRender{}, key, false
	}
	entry.HTML = e.injectFreshNonces(entry.HTML, entry.NonceTemplates, user)
	if e.HasLeakedNonceSentinel(entry.HTML) {
		return cachedFrontRender{}, key, false
	}
	return entry, key, true
}

func (e *Engine) frontRenderMemoKey(r *http.Request, wpq *query.WPQuery, user *auth.User) string {
	var postSig string
	if wpq != nil && len(wpq.Posts) > 0 {
		p := wpq.Posts[0]
		postSig = fmt.Sprintf("%d:%d:%s", p.ID, len(wpq.Posts), shortSHA256(p.PostModified))
	} else {
		postSig = "empty"
	}
	return fmt.Sprintf("front:%s:%s:%s:%s:%s",
		r.URL.Path, canonicalQueryHash(r), postSig, e.memoVersionStamp(), memoUserScope(user))
}

func (e *Engine) lookupCachedFrontRender(r *http.Request, wpq *query.WPQuery, user *auth.User) (cachedFrontRender, string, bool) {
	if !e.isFragmentMemoEligible(r) || (wpq != nil && wpq.Is404) {
		return cachedFrontRender{}, "", false
	}
	key := e.frontRenderMemoKey(r, wpq, user)
	raw, ok := e.MemoCache.Get(key)
	if !ok {
		return cachedFrontRender{}, key, false
	}
	var entry cachedFrontRender
	if json.Unmarshal(raw, &entry) != nil {
		return cachedFrontRender{}, key, false
	}
	entry.HTML = e.injectFreshNonces(entry.HTML, entry.NonceTemplates, user)
	if e.HasLeakedNonceSentinel(entry.HTML) {
		return cachedFrontRender{}, key, false
	}
	return entry, key, true
}

func (e *Engine) storeCachedFrontRender(key, htmlOut, contentType string, hdrs []ResponseHeader, ps *PurityScope) string {
	if e.MemoCache == nil || !e.MemoCache.Enabled() || key == "" {
		return ""
	}
	for _, h := range hdrs {
		if strings.EqualFold(h.Name, "Set-Cookie") {
			e.MemoCache.RecordImpure("set_cookie")
			return "IMPURE:set_cookie"
		}
	}
	if ps != nil && ps.HasEscapedDateIn(htmlOut) {
		ps.MarkImpure(ImpureNonDeterministic)
	}
	if ps == nil || !ps.IsPureExceptNonces() {
		reason := "unknown"
		if ps != nil {
			reason = ps.Reason().String()
		}
		e.MemoCache.RecordImpure(reason)
		return "IMPURE:" + reason
	}
	templated, nonceActs, okT := templateNonces(htmlOut, ps.CreatedNoncesSnapshot())
	if !okT {
		e.MemoCache.RecordImpure("nonce_collision")
		return "IMPURE:nonce_collision"
	}
	safeHdrs := make([]ResponseHeader, 0, len(hdrs))
	for _, h := range hdrs {
		if !strings.EqualFold(h.Name, "Set-Cookie") {
			safeHdrs = append(safeHdrs, h)
		}
	}
	if blob, err := json.Marshal(cachedFrontRender{
		HTML:           templated,
		ContentType:    contentType,
		Headers:        safeHdrs,
		NonceTemplates: nonceActs,
	}); err == nil {
		e.MemoCache.Set(key, blob)
	}
	return "MISS"
}

// applyMemoizedContentFilter runs `the_content` through Layer 1A purity-tracked memoization,
// capturing and replaying every asset enqueue/inline/localize delta losslessly.
func (e *Engine) applyMemoizedContentFilter(ctx context.Context, r *http.Request, reqHooks *hooks.Registry, post query.Post, user *auth.User) (string, string, error) {
	rc := RequestContextFrom(ctx)
	if !e.isFragmentMemoEligible(r) {
		if e.MemoCache != nil {
			e.MemoCache.RecordBypass()
		}
		v, err := reqHooks.ApplyFilters(ctx, "the_content", post.PostContent)
		if err != nil {
			return "", "BYPASS", err
		}
		s, _ := v.(string)
		return s, "BYPASS", nil
	}

	key := fmt.Sprintf("frag:the_content:%d:%s:%s:%s",
		post.ID, shortSHA256(post.PostModified+"|"+post.PostContent), e.memoVersionStamp(), memoUserScope(user))

	if raw, ok := e.MemoCache.Get(key); ok {
		var frag cachedFragment
		if json.Unmarshal(raw, &frag) == nil {
			stamped := e.injectFreshNonces(frag.Output, frag.NonceTemplates, user)
			if !e.HasLeakedNonceSentinel(stamped) {
				if rc != nil && rc.Assets != nil && len(frag.AssetOps) > 0 {
					rc.Assets.ReplayOps(frag.AssetOps)
				}
				return stamped, "HIT", nil
			}
		}
	}

	leader, wait, finish := e.MemoCache.SingleFlight(key)
	if !leader {
		if raw, ok := wait(); ok {
			var frag cachedFragment
			if json.Unmarshal(raw, &frag) == nil {
				stamped := e.injectFreshNonces(frag.Output, frag.NonceTemplates, user)
				if !e.HasLeakedNonceSentinel(stamped) {
					if rc != nil && rc.Assets != nil && len(frag.AssetOps) > 0 {
						rc.Assets.ReplayOps(frag.AssetOps)
					}
					return stamped, "HIT", nil
				}
			}
		}
		// Leader failed or was impure -> execute live
		v, err := reqHooks.ApplyFilters(ctx, "the_content", post.PostContent)
		if err != nil {
			return "", "MISS", err
		}
		s, _ := v.(string)
		return s, "MISS", nil
	}

	var publishedBytes []byte
	publishedOK := false
	defer func() { finish(publishedBytes, publishedOK) }()

	assetMark := 0
	if rc != nil && rc.Assets != nil {
		assetMark = rc.Assets.Mark()
	}
	var ps *PurityScope
	if rc != nil {
		ps = rc.PushPurityScope()
	}

	v, err := reqHooks.ApplyFilters(ctx, "the_content", post.PostContent)

	if rc != nil {
		ps = rc.PopPurityScope()
	}
	if err != nil {
		return "", "MISS", err
	}
	outStr, _ := v.(string)

	if ps != nil && ps.HasEscapedDateIn(outStr) {
		ps.MarkImpure(ImpureNonDeterministic)
	}
	if ps != nil && ps.IsPureExceptNonces() {
		if templated, nonceActs, okT := templateNonces(outStr, ps.CreatedNoncesSnapshot()); okT {
			var ops []assets.QueueOp
			if rc != nil && rc.Assets != nil {
				ops = rc.Assets.OpsSince(assetMark)
			}
			if blob, mErr := json.Marshal(cachedFragment{Output: templated, AssetOps: ops, NonceTemplates: nonceActs}); mErr == nil {
				e.MemoCache.Set(key, blob)
				publishedBytes = blob
				publishedOK = true
			}
			return outStr, "MISS", nil
		}
	}
	reason := "unknown"
	if ps != nil {
		reason = ps.Reason().String()
	}
	e.MemoCache.RecordImpure(reason)
	return outStr, "IMPURE:" + reason, nil
}

// canonicalFormKey hashes all query + POST parameters excluding known nonce fields,
// and returns the list of nonce field names present in the request (for live re-verification on HIT).
func canonicalAjaxPayload(r *http.Request) (keyHash string, presentNonceVals map[string]string) {
	nonceKeys := map[string]bool{
		"_nonce": true, "nonce": true, "_ajax_nonce": true, "_wpnonce": true, "security": true,
	}
	presentNonceVals = make(map[string]string, 2)
	var parts []string

	collect := func(prefix string, vals map[string][]string) {
		keys := make([]string, 0, len(vals))
		for k := range vals {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			vs := vals[k]
			lowK := strings.ToLower(k)
			if nonceKeys[lowK] {
				if len(vs) > 0 && vs[0] != "" {
					presentNonceVals[k] = vs[0]
				}
				continue
			}
			cp := append([]string(nil), vs...)
			sort.Strings(cp)
			parts = append(parts, prefix+k+"="+strings.Join(cp, "\x1f"))
		}
	}
	collect("q:", r.URL.Query())
	collect("p:", r.PostForm)
	return shortSHA256(strings.Join(parts, "\x1e")), presentNonceVals
}

// verifyAllNoncesLive re-verifies every nonce action that PHP verified during the cached MISS execution.
// Security invariant: NEVER serve a cached POST AJAX entry unless every required nonce verifies live!
func (e *Engine) verifyAllNoncesLive(actions []string, reqNonces map[string]string, user *auth.User) bool {
	if len(actions) == 0 {
		return true
	}
	if len(reqNonces) == 0 || e.Auth == nil {
		return false
	}
	var uid int64
	if user != nil {
		uid = user.ID
	}
	now := time.Now()
	for _, act := range actions {
		verified := false
		for _, tok := range reqNonces {
			if e.Auth.VerifyNonce(tok, act, uid, "", now) > 0 {
				verified = true
				break
			}
		}
		if !verified {
			return false
		}
	}
	return true
}

func canonicalQueryHash(r *http.Request) string {
	q := r.URL.Query()
	if len(q) == 0 {
		return "empty"
	}
	keys := make([]string, 0, len(q))
	for k := range q {
		// Exclude WordPress REST cache-busting nonce query arg ONLY after Go has verified auth
		if k == "_wpnonce" {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		vs := append([]string(nil), q[k]...)
		sort.Strings(vs)
		parts = append(parts, k+"="+strings.Join(vs, "\x1f"))
	}
	return shortSHA256(strings.Join(parts, "\x1e"))
}

// memoResponseRecorder captures an HTTP response (status, headers, body, Set-Cookie presence)
// so pure GET REST routes can be memoized safely without double-writing to the underlying writer.
type memoResponseRecorder struct {
	header       http.Header
	status       int
	body         bytes.Buffer
	hasSetCookie bool
}

func newMemoResponseRecorder() *memoResponseRecorder {
	return &memoResponseRecorder{
		header: make(http.Header),
		status: http.StatusOK,
	}
}

func (m *memoResponseRecorder) Header() http.Header { return m.header }

func (m *memoResponseRecorder) WriteHeader(code int) {
	m.status = code
}

func (m *memoResponseRecorder) Write(p []byte) (int, error) {
	return m.body.Write(p)
}

func (m *memoResponseRecorder) flushTo(w http.ResponseWriter, memoHdr string) {
	for k, vals := range m.header {
		if strings.EqualFold(k, "Set-Cookie") {
			m.hasSetCookie = true
		}
		for _, v := range vals {
			w.Header().Add(k, v)
		}
	}
	if memoHdr != "" {
		w.Header().Set("X-GoPress-Memo", memoHdr)
	}
	if m.status > 0 && m.status != http.StatusOK {
		w.WriteHeader(m.status)
	}
	_, _ = w.Write(m.body.Bytes())
}

// serveMemoizedREST executes Layer 1B purity-tracked memoization for read-only GET/HEAD REST routes.
func (e *Engine) serveMemoizedREST(ctx context.Context, restRoute string, w http.ResponseWriter, r *http.Request, reqHooks *hooks.Registry, curUser *auth.User) {
	// Canonical WordPress rest_cookie_check_errors() BEFORE any cache lookup:
	// an invalid or cross-user X-WP-Nonce/_wpnonce MUST always fail closed with 403.
	if curUser != nil && e.Auth != nil {
		presented := r.Header.Get("X-WP-Nonce")
		if presented == "" {
			presented = r.URL.Query().Get("_wpnonce")
		}
		if presented != "" && e.Auth.VerifyNonce(presented, "wp_rest", curUser.ID, "", time.Now()) == 0 {
			w.Header().Set("Content-Type", "application/json; charset=UTF-8")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"code":"rest_cookie_invalid_nonce","message":"Cookie check failed","data":{"status":403}}`))
			return
		}
	}
	rc := RequestContextFrom(ctx)
	normRoute := "/" + strings.TrimLeft(restRoute, "/")
	eligible := e.MemoCache != nil && e.MemoCache.Enabled() &&
		(r.Method == http.MethodGet || r.Method == http.MethodHead) &&
		!strings.HasPrefix(normRoute, "/gopress/v1/") &&
		!requestHasNoCacheHeader(r) &&
		(curUser != nil || !requestHasVolatileSessionCookie(r))

	if !eligible {
		if e.MemoCache != nil && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
			e.MemoCache.RecordBypass()
		}
		if rc != nil {
			rc.RecordAction("rest_api_init")
		}
		_ = reqHooks.DoAction(ctx, "rest_api_init", e.REST)
		if rc != nil {
			rc.FlushHeaders(w)
		}
		e.REST.ServeREST(ctx, restRoute, w, r, curUser)
		return
	}

	reqNonces := make(map[string]string, 2)
	if h := r.Header.Get("X-WP-Nonce"); h != "" {
		reqNonces["X-WP-Nonce"] = h
	}
	if qn := r.URL.Query().Get("_wpnonce"); qn != "" {
		reqNonces["_wpnonce"] = qn
	}

	key := fmt.Sprintf("rest:%s:%s:%s:%s",
		normRoute, canonicalQueryHash(r), e.memoVersionStamp(), memoUserScope(curUser))

	writeCached := func(raw []byte) bool {
		var cached cachedRESTResponse
		if json.Unmarshal(raw, &cached) != nil {
			return false
		}
		if len(cached.VerifiedNonces) > 0 && !e.verifyAllNoncesLive(cached.VerifiedNonces, reqNonces, curUser) {
			return false
		}
		stamped := e.injectFreshNonces(cached.Body, cached.NonceTemplates, curUser)
		if e.HasLeakedNonceSentinel(stamped) {
			return false
		}
		for k, v := range cached.Headers {
			w.Header().Set(k, v)
		}
		if cached.ContentType != "" {
			w.Header().Set("Content-Type", cached.ContentType)
		}
		w.Header().Set("X-GoPress-Memo", "HIT")
		if cached.Status > 0 && cached.Status != http.StatusOK {
			w.WriteHeader(cached.Status)
		}
		_, _ = w.Write([]byte(stamped))
		return true
	}

	if raw, ok := e.MemoCache.Get(key); ok {
		if writeCached(raw) {
			return
		}
	}

	leader, wait, finish := e.MemoCache.SingleFlight(key)
	if !leader {
		if raw, ok := wait(); ok {
			if writeCached(raw) {
				return
			}
		}
		if rc != nil {
			rc.RecordAction("rest_api_init")
		}
		_ = reqHooks.DoAction(ctx, "rest_api_init", e.REST)
		if rc != nil {
			rc.FlushHeaders(w)
		}
		e.REST.ServeREST(ctx, restRoute, w, r, curUser)
		return
	}

	var publishedBytes []byte
	publishedOK := false
	defer func() { finish(publishedBytes, publishedOK) }()

	var ps *PurityScope
	if rc != nil {
		ps = rc.PushPurityScope()
		rc.RecordAction("rest_api_init")
	}
	_ = reqHooks.DoAction(ctx, "rest_api_init", e.REST)

	rec := newMemoResponseRecorder()
	if rc != nil {
		rc.FlushHeaders(rec)
	}
	e.REST.ServeREST(ctx, restRoute, rec, r, curUser)

	if rc != nil {
		ps = rc.PopPurityScope()
	}

	if ps != nil && ps.HasEscapedDateIn(rec.body.String()) {
		ps.MarkImpure(ImpureNonDeterministic)
	}
	hasSetCookie := len(rec.header.Values("Set-Cookie")) > 0
	memoHdr := "MISS"
	if rec.status == http.StatusOK && !hasSetCookie && rec.body.Len() > 0 && ps != nil && ps.IsPureExceptNonces() {
		if templated, nonceActs, okT := templateNonces(rec.body.String(), ps.CreatedNoncesSnapshot()); okT {
			hdrs := make(map[string]string, len(rec.header))
			for k, vs := range rec.header {
				if len(vs) > 0 && !strings.EqualFold(k, "Set-Cookie") && !strings.EqualFold(k, "Content-Type") {
					hdrs[k] = vs[0]
				}
			}
			entry := cachedRESTResponse{
				Status:         rec.status,
				ContentType:    rec.header.Get("Content-Type"),
				Headers:        hdrs,
				Body:           templated,
				VerifiedNonces: ps.VerifiedNonceActions(),
				NonceTemplates: nonceActs,
			}
			if blob, err := json.Marshal(entry); err == nil {
				e.MemoCache.Set(key, blob)
				publishedBytes = blob
				publishedOK = true
			}
		} else {
			e.MemoCache.RecordImpure("nonce_collision")
			memoHdr = "IMPURE:nonce_collision"
		}
	} else if ps != nil && !ps.IsPure() {
		reason := ps.Reason().String()
		e.MemoCache.RecordImpure(reason)
		memoHdr = "IMPURE:" + reason
	} else {
		memoHdr = "BYPASS"
	}
	rec.flushTo(w, memoHdr)
}

// serveMemoizedPluginAjax executes Layer 1B purity-tracked memoization for plugin admin-ajax actions,
// enforcing live nonce re-verification on every cache HIT before serving cached bytes.
func (e *Engine) serveMemoizedPluginAjax(ctx context.Context, w http.ResponseWriter, r *http.Request, reqHooks *hooks.Registry, user *auth.User, action, hookTag string) {
	rc := RequestContextFrom(ctx)
	isMultipart := strings.Contains(strings.ToLower(r.Header.Get("Content-Type")), "multipart/form-data")
	eligible := e.MemoCache != nil && e.MemoCache.Enabled() &&
		!isMultipart &&
		!requestHasNoCacheHeader(r) &&
		(user != nil || !requestHasVolatileSessionCookie(r))

	if !eligible {
		if e.MemoCache != nil {
			e.MemoCache.RecordBypass()
		}
		e.executePluginAjaxLive(ctx, w, reqHooks, hookTag, "BYPASS")
		return
	}

	payloadHash, reqNonces := canonicalAjaxPayload(r)
	key := fmt.Sprintf("ajax:%s:%s:%s:%s:%s",
		r.Method, action, payloadHash, e.memoVersionStamp(), memoUserScope(user))

	writeCached := func(raw []byte) (bool, string) {
		var cached cachedAjaxResponse
		if json.Unmarshal(raw, &cached) != nil {
			return false, "unmarshal_err"
		}
		// Security invariant: if the cached execution verified any nonce(s), OR if this is a POST
		// carrying nonce fields, re-verify EVERY required nonce action live before serving cached bytes!
		if !e.verifyAllNoncesLive(cached.VerifiedNonces, reqNonces, user) {
			return false, "nonce_verify_failed:" + strings.Join(cached.VerifiedNonces, ",")
		}
		stamped := e.injectFreshNonces(cached.Body, cached.NonceTemplates, user)
		if e.HasLeakedNonceSentinel(stamped) {
			return false, "nonce_guard_rejected"
		}
		for _, h := range cached.Headers {
			if h.Name != "" && !strings.EqualFold(h.Name, "Set-Cookie") {
				w.Header().Set(h.Name, h.Value)
			}
		}
		if cached.ContentType != "" {
			w.Header().Set("Content-Type", cached.ContentType)
		} else if w.Header().Get("Content-Type") == "" {
			w.Header().Set("Content-Type", "text/html; charset=UTF-8")
		}
		w.Header().Set("X-GoPress-Memo", "HIT")
		if cached.Status > 0 && cached.Status != http.StatusOK {
			w.WriteHeader(cached.Status)
		}
		_, _ = w.Write([]byte(stamped))
		return true, ""
	}

	if raw, ok := e.MemoCache.Get(key); ok {
		if served, why := writeCached(raw); served {
			return
		} else if why != "" {
			w.Header().Set("X-GoPress-Memo-Detail", why)
		}
	}

	leader, wait, finish := e.MemoCache.SingleFlight(key)
	if !leader {
		if raw, ok := wait(); ok {
			if served, _ := writeCached(raw); served {
				return
			}
		}
		e.executePluginAjaxLive(ctx, w, reqHooks, hookTag, "MISS")
		return
	}

	var publishedBytes []byte
	publishedOK := false
	defer func() { finish(publishedBytes, publishedOK) }()

	var ps *PurityScope
	if rc != nil {
		ps = rc.PushPurityScope()
		rc.RecordAction("admin_init")
	}
	_ = reqHooks.DoAction(ctx, "admin_init")
	if !reqHooks.HasFilter(hookTag) {
		if rc != nil {
			rc.PopPurityScope()
		}
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte("0"))
		return
	}
	if err := reqHooks.DoAction(ctx, hookTag); err != nil {
		if rc != nil {
			rc.PopPurityScope()
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if rc != nil {
		ps = rc.PopPurityScope()
	}

	if rc == nil {
		_, _ = w.Write([]byte("0"))
		return
	}
	redactedBody := security.RedactSecrets(rc.CapturedOutput(), e.Cfg.SecretList())
	st := rc.StatusCode()
	hdrs := rc.ResponseHeadersSnapshot()
	hasSetCookie := false
	ct := ""
	for _, h := range hdrs {
		if strings.EqualFold(h.Name, "Set-Cookie") {
			hasSetCookie = true
		} else if strings.EqualFold(h.Name, "Content-Type") {
			ct = h.Value
		}
	}

	if ps != nil && ps.HasEscapedDateIn(redactedBody) {
		ps.MarkImpure(ImpureNonDeterministic)
	}
	memoHdr := "MISS"
	verifiedActions := ps.VerifiedNonceActions()
	// Fail-safe: never cache a POST that supplied a nonce field unless wp_verify_nonce was observed & recorded.
	untrackedPostNonce := r.Method == http.MethodPost && len(reqNonces) > 0 && len(verifiedActions) == 0
	if st == http.StatusOK && !hasSetCookie && len(redactedBody) > 0 && ps != nil && ps.IsPureExceptNonces() && !untrackedPostNonce {
		if templated, nonceActs, okT := templateNonces(redactedBody, ps.CreatedNoncesSnapshot()); okT {
			safeHdrs := make([]ResponseHeader, 0, len(hdrs))
			for _, h := range hdrs {
				if !strings.EqualFold(h.Name, "Set-Cookie") {
					safeHdrs = append(safeHdrs, h)
				}
			}
			entry := cachedAjaxResponse{
				Status:         st,
				ContentType:    ct,
				Body:           templated,
				Headers:        safeHdrs,
				VerifiedNonces: verifiedActions,
				NonceTemplates: nonceActs,
			}
			if blob, err := json.Marshal(entry); err == nil {
				e.MemoCache.Set(key, blob)
				publishedBytes = blob
				publishedOK = true
			}
		} else {
			e.MemoCache.RecordImpure("nonce_collision")
			memoHdr = "IMPURE:nonce_collision"
		}
	} else if untrackedPostNonce {
		e.MemoCache.RecordImpure("untracked_post_nonce")
		memoHdr = "IMPURE:untracked_post_nonce"
	} else if ps != nil && !ps.IsPure() {
		reason := ps.Reason().String()
		e.MemoCache.RecordImpure(reason)
		memoHdr = "IMPURE:" + reason
	} else {
		memoHdr = "BYPASS"
	}

	rc.FlushHeaders(w)
	if w.Header().Get("Content-Type") == "" {
		w.Header().Set("Content-Type", "text/html; charset=UTF-8")
	}
	w.Header().Set("X-GoPress-Memo", memoHdr)
	if st != http.StatusOK {
		w.WriteHeader(st)
	}
	_, _ = w.Write([]byte(redactedBody))
}

func (e *Engine) executePluginAjaxLive(ctx context.Context, w http.ResponseWriter, reqHooks *hooks.Registry, hookTag, memoHdr string) {
	rc := RequestContextFrom(ctx)
	if rc != nil {
		rc.RecordAction("admin_init")
	}
	_ = reqHooks.DoAction(ctx, "admin_init")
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
		if memoHdr != "" {
			w.Header().Set("X-GoPress-Memo", memoHdr)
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
