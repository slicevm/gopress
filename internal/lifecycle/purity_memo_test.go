package lifecycle

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gopress/gopress/internal/assets"
	"github.com/gopress/gopress/internal/auth"
	"github.com/gopress/gopress/internal/config"
	"github.com/gopress/gopress/internal/db"
	"github.com/gopress/gopress/internal/query"
	"github.com/gopress/gopress/internal/rest"
)

func TestClassifyHostOpAndReadOnlySQL(t *testing.T) {
	pureOps := []string{
		"get_option", "get_transient", "set_transient",
		"wp_cache_get", "wp_cache_set", "wp_cache_add", "wp_cache_replace",
		"get_post", "get_posts", "wp_query",
		"prime_post_cache", "prime_meta_cache", "prime_object_term_cache", "get_post_meta",
		"get_terms", "get_term", "get_term_by", "get_term_meta", "wp_get_object_terms",
		"get_attachment_info", "get_comments", "wpdb_db_version", "wp_verify_nonce",
		"wp_hash", "wp_salt", "get_bundle_descriptor", "load_lazy_module", "get_routing_meta",
		"do_blocks", "load_textdomain", "read_upload_file", "read_module_file", "render_theme_part",
	}
	for _, op := range pureOps {
		reason, userScoped := ClassifyHostOp(op, nil)
		if reason != ImpureNone || userScoped {
			t.Errorf("op %q expected (ImpureNone, false), got (%v, %v)", op, reason, userScoped)
		}
	}

	for _, op := range []string{"get_userdata", "get_user_by", "get_user_meta", "current_user_can"} {
		reason, userScoped := ClassifyHostOp(op, nil)
		if reason != ImpureNone || !userScoped {
			t.Errorf("op %q expected (ImpureNone, true), got (%v, %v)", op, reason, userScoped)
		}
	}

	impureCases := []struct {
		op   string
		want ImpureReason
	}{
		{"update_option", ImpureOptionWrite},
		{"delete_transient", ImpureOptionWrite},
		{"wp_cache_delete", ImpureCacheWrite},
		{"wp_cache_flush", ImpureCacheWrite},
		{"wp_schedule_event", ImpureCronWrite},
		{"wp_insert_post", ImpureDBWrite},
		{"update_post_meta", ImpureDBWrite},
		{"wp_insert_term", ImpureDBWrite},
		{"wpdb_insert", ImpureDBWrite},
		{"wpdb_update", ImpureDBWrite},
		{"wpdb_delete", ImpureDBWrite},
		{"db_delta", ImpureDBWrite},
		{"wp_mail", ImpureMailOrNet},
		{"wp_remote_request", ImpureMailOrNet},
		{"wp_create_nonce", ImpureNonceCreated},
		{"write_upload_file", ImpureFSWrite},
		{"delete_upload_file", ImpureFSWrite},
		{"wp_redirect", ImpureRedirectOrExit},
		{"brand_new_unclassified_rpc", ImpureUnknownRPC}, // Fail-closed invariant!
	}
	for _, tc := range impureCases {
		reason, _ := ClassifyHostOp(tc.op, nil)
		if reason != tc.want {
			t.Errorf("op %q expected %v, got %v", tc.op, tc.want, reason)
		}
	}

	// SQL read-only classification
	sqlCases := []struct {
		sql  string
		pure bool
	}{
		{"SELECT * FROM wp_posts WHERE ID = 1", true},
		{"/* comment */ SELECT post_title FROM wp_posts LIMIT 10;", true},
		{"-- line comment\nSHOW TABLES", true},
		{"SELECT * FROM wp_posts FOR UPDATE", false},
		{"SELECT * FROM wp_posts ORDER BY RAND() LIMIT 1", false},
		{"SELECT NOW()", false},
		{"SELECT 1; DELETE FROM wp_posts", false},
		{"UPDATE wp_posts SET post_title = 'x'", false},
		{"INSERT INTO wp_options VALUES (1,'a','b','yes')", false},
		{"DELETE FROM wp_postmeta WHERE post_id = 1", false},
	}
	for _, tc := range sqlCases {
		reason, _ := ClassifyHostOp("wpdb_query", map[string]any{"sql": tc.sql})
		gotPure := reason == ImpureNone
		if gotPure != tc.pure {
			t.Errorf("wpdb_query(%q): got pure=%v (reason=%v), want %v", tc.sql, gotPure, reason, tc.pure)
		}
	}
}

func TestPurityScopeNestingAndWorkerFlags(t *testing.T) {
	rc := NewRequestContext(http.MethodGet, "/")
	outer := rc.PushPurityScope()
	outer.MarkImpure(ImpureOptionWrite)

	// Child starts clean even though parent had an earlier write
	child := rc.PushPurityScope()
	if !child.IsPure() {
		t.Fatalf("fresh child scope should start pure")
	}
	child.RecordVerifiedNonce("my_action")
	poppedChild := rc.PopPurityScope()
	if !poppedChild.IsPure() {
		t.Fatalf("read-only child should remain pure")
	}

	// Impure child propagates upward into parent on pop
	outer2 := rc.PushPurityScope()
	child2 := rc.PushPurityScope()
	child2.MergeWorkerFlags(map[string]any{"used_random": true, "read_cookie": true})
	rc.PopPurityScope()
	if outer2.IsPure() {
		t.Fatalf("expected child impurity to propagate upward to parent")
	}
	if outer2.Reason()&(ImpureNonDeterministic|ImpureCookieOrSession) != (ImpureNonDeterministic | ImpureCookieOrSession) {
		t.Fatalf("unexpected propagated reason: %v", outer2.Reason())
	}
	rc.PopPurityScope()
	rc.PopPurityScope()
}

func newMemoTestEngine(t *testing.T) (*Engine, func()) {
	t.Helper()
	ctx := context.Background()
	wpdb, err := db.Open("sqlite", ":memory:", "wp_")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := wpdb.InitSQLiteSchema(ctx); err != nil {
		t.Fatalf("schema: %v", err)
	}
	cfg := config.FromEnv()
	cfg.MailHost = ""
	cfg.PageCacheTTL = 0
	cfg.MemoCacheEnabled = true
	cfg.MemoCacheTTL = 300
	cfg.MemoCacheMaxMB = 16

	eng, err := NewEngine(ctx, cfg, wpdb)
	if err != nil {
		t.Fatalf("new engine: %v", err)
	}
	if err := eng.Boot(ctx); err != nil {
		t.Fatalf("boot: %v", err)
	}
	return eng, func() { _ = wpdb.Close() }
}

func TestLayer1AFragmentMemoizationAssetReplayAndInvalidation(t *testing.T) {
	eng, cleanup := newMemoTestEngine(t)
	defer cleanup()
	ctx := context.Background()

	postID, err := eng.Repo.InsertPost(ctx, query.Post{
		PostTitle:    "Landing Page",
		PostName:     "landing-page",
		PostContent:  "raw builder payload",
		PostStatus:   "publish",
		PostType:     "page",
		PostDate:     "2026-12-16 10:00:00",
		PostModified: "2026-12-16 10:00:00",
	})
	if err != nil {
		t.Fatalf("insert post: %v", err)
	}

	var calls atomic.Int32
	eng.BaseHooks.AddFilter("the_content", "plugin:builder", 10, func(hctx context.Context, val any, _ ...any) (any, error) {
		calls.Add(1)
		rc := RequestContextFrom(hctx)
		if rc != nil && rc.Assets != nil {
			rc.Assets.EnqueueStyle("builder-hero", "/builder-hero.css", nil, "1.0", "all")
			rc.Assets.AddInlineStyle("builder-hero", ".hero-banner{padding:40px}")
			rc.Assets.EnqueueScript("builder-front", "/builder-front.js", nil, "1.0", true)
			rc.Assets.LocalizeScript("builder-front", "BuilderData", map[string]any{"post_id": postID})
		}
		metaVal, _ := eng.Repo.GetPostMeta(hctx, postID, "hero_headline", true)
		headline, _ := metaVal.(string)
		if headline == "" {
			headline = "Original Headline"
		}
		return "<section class=\"hero\"><h1>" + headline + "</h1></section>", nil
	})

	post, _ := eng.Repo.GetPost(ctx, postID)

	runOnce := func(req *http.Request) (string, string, string, string) {
		rc := NewRequestContext(req.Method, req.URL.RequestURI())
		rc.Assets = assets.NewQueue()
		rctx := WithRequestContext(ctx, rc)
		reqHooks := eng.BaseHooks.Clone()
		out, hdr, err := eng.applyMemoizedContentFilter(rctx, req, reqHooks, *post, nil)
		if err != nil {
			t.Fatalf("applyMemoizedContentFilter: %v", err)
		}
		return out, hdr, rc.Assets.RenderStyles(), rc.Assets.RenderScripts(true)
	}

	// 1. First request -> MISS
	req1 := httptest.NewRequest(http.MethodGet, "/landing-page/", nil)
	out1, hdr1, head1, foot1 := runOnce(req1)
	if hdr1 != "MISS" || calls.Load() != 1 {
		t.Fatalf("req1 expected MISS & 1 call, got hdr=%q calls=%d", hdr1, calls.Load())
	}

	// 2. Second request -> HIT with byte-identical output AND replayed styles/scripts!
	req2 := httptest.NewRequest(http.MethodGet, "/landing-page/", nil)
	out2, hdr2, head2, foot2 := runOnce(req2)
	if hdr2 != "HIT" || calls.Load() != 1 {
		t.Fatalf("req2 expected HIT & 1 call, got hdr=%q calls=%d", hdr2, calls.Load())
	}
	if out2 != out1 || head2 != head1 || foot2 != foot1 {
		t.Fatalf("HIT mismatch:\nout: %q vs %q\nhead: %q vs %q\nfoot: %q vs %q", out2, out1, head2, head1, foot2, foot1)
	}

	// 3. Preview query param & WooCommerce cart cookie MUST bypass memoization
	reqPrev := httptest.NewRequest(http.MethodGet, "/landing-page/?elementor-preview=1", nil)
	_, hdrPrev, _, _ := runOnce(reqPrev)
	if hdrPrev != "BYPASS" || calls.Load() != 2 {
		t.Fatalf("preview expected BYPASS & calls=2, got hdr=%q calls=%d", hdrPrev, calls.Load())
	}
	reqCart := httptest.NewRequest(http.MethodGet, "/landing-page/", nil)
	reqCart.AddCookie(&http.Cookie{Name: "woocommerce_items_in_cart", Value: "1"})
	_, hdrCart, _, _ := runOnce(reqCart)
	if hdrCart != "BYPASS" || calls.Load() != 3 {
		t.Fatalf("cart cookie expected BYPASS & calls=3, got hdr=%q calls=%d", hdrCart, calls.Load())
	}

	// 4. Mutation via Host RPC update_post_meta IMMEDIATELY invalidates cached fragment!
	resp := eng.HandleHostCall(ctx, HostCallRequest{
		Op:     "update_post_meta",
		Params: map[string]any{"post_id": postID, "key": "hero_headline", "value": "Updated After Edit"},
	})
	if !resp.OK {
		t.Fatalf("update_post_meta failed: %s", resp.Error)
	}
	reqAfter := httptest.NewRequest(http.MethodGet, "/landing-page/", nil)
	outAfter, hdrAfter, _, _ := runOnce(reqAfter)
	if hdrAfter != "MISS" || !strings.Contains(outAfter, "Updated After Edit") {
		t.Fatalf("expected immediate invalidation after update_post_meta, got hdr=%q out=%q", hdrAfter, outAfter)
	}
}

func TestLayer1BAjaxLiveNonceVerificationAndSecurity(t *testing.T) {
	eng, cleanup := newMemoTestEngine(t)
	defer cleanup()
	ctx := context.Background()

	// Seed admin user (ID=1) and subscriber user (ID=2)
	_, _ = eng.WPDB.Exec(ctx, `INSERT INTO wp_users (ID, user_login, user_pass, user_nicename, user_email, display_name) VALUES (1, 'admin', 'x', 'admin', 'a@test.local', 'Admin'), (2, 'sub', 'x', 'sub', 's@test.local', 'Sub')`)
	adminUser := &auth.User{ID: 1, Login: "admin", DisplayName: "Admin", Capabilities: map[string]bool{"manage_options": true}}
	subUser := &auth.User{ID: 2, Login: "sub", DisplayName: "Sub", Capabilities: map[string]bool{"read": true}}

	validNonce := eng.Auth.CreateNonce("builder_ajax", adminUser.ID, "", time.Now())
	subNonce := eng.Auth.CreateNonce("builder_ajax", subUser.ID, "", time.Now())

	var ajaxCalls atomic.Int32
	eng.BaseHooks.AddAction("wp_ajax_get_schema", "plugin:builder", 10, func(hctx context.Context, _ ...any) error {
		ajaxCalls.Add(1)
		rc := RequestContextFrom(hctx)
		uid := int64(0)
		if rc.User != nil {
			uid = rc.User.ID
		}
		tok := rc.PostParams["_nonce"]
		ver := eng.HandleHostCall(hctx, HostCallRequest{
			Op:     "wp_verify_nonce",
			Params: map[string]any{"nonce": tok, "action": "builder_ajax", "uid": uid},
		})
		code, _ := ver.Data.(int)
		if code <= 0 {
			rc.SetStatusCode(http.StatusForbidden)
			rc.AppendOutput(`{"success":false,"error":"invalid_nonce"}`)
			return nil
		}
		rc.AddResponseHeaderMap(map[string]string{"Content-Type": "application/json; charset=UTF-8"})
		rc.AppendOutput(`{"success":true,"uid":` + string(rune('0'+uid)) + `,"schema":"heavy_widgets_json"}`)
		return nil
	})

	// Handler that carries a _nonce param WITHOUT calling wp_verify_nonce (fail-safe must NOT cache!)
	var untrackedCalls atomic.Int32
	eng.BaseHooks.AddAction("wp_ajax_untracked_nonce", "plugin:custom", 10, func(hctx context.Context, _ ...any) error {
		untrackedCalls.Add(1)
		rc := RequestContextFrom(hctx)
		rc.AppendOutput(`{"ok":true}`)
		return nil
	})

	callAjax := func(action, nonce string, user *auth.User) *httptest.ResponseRecorder {
		form := url.Values{"action": {action}, "payload": {"widgets_config"}}
		if nonce != "" {
			form.Set("_nonce", nonce)
		}
		req := httptest.NewRequest(http.MethodPost, "/wp-admin/admin-ajax.php", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rc := NewRequestContext(req.Method, req.URL.RequestURI())
		rc.User = user
		rctx := WithRequestContext(ctx, rc)
		w := httptest.NewRecorder()
		eng.handleAdminAjax(rctx, w, req, eng.BaseHooks.Clone(), user)
		return w
	}

	// 1. Valid admin request #1 -> MISS (executes handler once)
	w1 := callAjax("get_schema", validNonce, adminUser)
	if w1.Code != http.StatusOK || w1.Header().Get("X-GoPress-Memo") != "MISS" || ajaxCalls.Load() != 1 {
		t.Fatalf("req1 failed: code=%d memo=%q calls=%d body=%s", w1.Code, w1.Header().Get("X-GoPress-Memo"), ajaxCalls.Load(), w1.Body.String())
	}

	// 2. Valid admin request #2 -> HIT (skips handler completely!)
	w2 := callAjax("get_schema", validNonce, adminUser)
	if w2.Code != http.StatusOK || w2.Header().Get("X-GoPress-Memo") != "HIT" || ajaxCalls.Load() != 1 {
		t.Fatalf("req2 expected HIT & calls=1, got code=%d memo=%q calls=%d", w2.Code, w2.Header().Get("X-GoPress-Memo"), ajaxCalls.Load())
	}
	if w2.Body.String() != w1.Body.String() {
		t.Fatalf("req2 body mismatch: %q vs %q", w2.Body.String(), w1.Body.String())
	}

	// 3. SECURITY: Tampered / wrong nonce MUST NOT hit cache — must fall through & return 403!
	wBad := callAjax("get_schema", "deadbeef00", adminUser)
	if wBad.Code != http.StatusForbidden || wBad.Header().Get("X-GoPress-Memo") == "HIT" || ajaxCalls.Load() != 2 {
		t.Fatalf("SECURITY FAILURE: bad nonce must not hit cache! code=%d memo=%q calls=%d", wBad.Code, wBad.Header().Get("X-GoPress-Memo"), ajaxCalls.Load())
	}

	// 4. SECURITY: Missing nonce MUST NOT hit cache!
	wMiss := callAjax("get_schema", "", adminUser)
	if wMiss.Code != http.StatusForbidden || wMiss.Header().Get("X-GoPress-Memo") == "HIT" || ajaxCalls.Load() != 3 {
		t.Fatalf("SECURITY FAILURE: missing nonce must not hit cache! code=%d memo=%q calls=%d", wMiss.Code, wMiss.Header().Get("X-GoPress-Memo"), ajaxCalls.Load())
	}

	// 5. SECURITY: Different user MUST NOT receive admin's cached response!
	wSub := callAjax("get_schema", subNonce, subUser)
	if wSub.Code != http.StatusOK || wSub.Header().Get("X-GoPress-Memo") != "MISS" || !strings.Contains(wSub.Body.String(), `"uid":2`) {
		t.Fatalf("SECURITY FAILURE: user isolation violated! code=%d memo=%q body=%s", wSub.Code, wSub.Header().Get("X-GoPress-Memo"), wSub.Body.String())
	}

	// 6. SECURITY: POST carrying _nonce without wp_verify_nonce RPC must fail-safe & NEVER cache!
	wUntracked1 := callAjax("untracked_nonce", validNonce, adminUser)
	wUntracked2 := callAjax("untracked_nonce", validNonce, adminUser)
	if wUntracked1.Header().Get("X-GoPress-Memo") != "IMPURE:untracked_post_nonce" || untrackedCalls.Load() != 2 || wUntracked2.Header().Get("X-GoPress-Memo") == "HIT" {
		t.Fatalf("expected untracked_post_nonce fail-safe, got hdr1=%q hdr2=%q calls=%d",
			wUntracked1.Header().Get("X-GoPress-Memo"), wUntracked2.Header().Get("X-GoPress-Memo"), untrackedCalls.Load())
	}
}

func TestLayer1BRESTMemoizationIsolationAndInvalidation(t *testing.T) {
	eng, cleanup := newMemoTestEngine(t)
	defer cleanup()
	ctx := context.Background()

	var restCalls atomic.Int32
	_ = eng.REST.RegisterRoute("demo/v1", "/catalog", []string{"GET"}, func(rctx context.Context, req *rest.Request) (*rest.Response, error) {
		restCalls.Add(1)
		uid := int64(0)
		if req.User != nil {
			uid = req.User.ID
		}
		return &rest.Response{
			Status: http.StatusOK,
			Data:   map[string]any{"uid": uid, "items": []string{"chair", "lamp"}},
		}, nil
	})

	// Internal /gopress/v1/ telemetry route must NEVER be memoized
	var dashCalls atomic.Int32
	_ = eng.REST.RegisterRoute("gopress/v1", "/live-counter", []string{"GET"}, func(_ context.Context, _ *rest.Request) (*rest.Response, error) {
		return &rest.Response{Status: 200, Data: map[string]any{"n": dashCalls.Add(1)}}, nil
	})

	doREST := func(route string, user *auth.User) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/wp-json/"+route, nil)
		rc := NewRequestContext(req.Method, req.URL.RequestURI())
		rc.User = user
		rctx := WithRequestContext(ctx, rc)
		w := httptest.NewRecorder()
		eng.serveMemoizedREST(rctx, "/"+route, w, req, eng.BaseHooks.Clone(), user)
		return w
	}

	// 1. Anon GET -> MISS then HIT
	w1 := doREST("demo/v1/catalog", nil)
	w2 := doREST("demo/v1/catalog", nil)
	if w1.Header().Get("X-GoPress-Memo") != "MISS" || w2.Header().Get("X-GoPress-Memo") != "HIT" || restCalls.Load() != 1 {
		t.Fatalf("REST memo failed: hdr1=%q hdr2=%q calls=%d", w1.Header().Get("X-GoPress-Memo"), w2.Header().Get("X-GoPress-Memo"), restCalls.Load())
	}

	// 2. Authenticated user MUST get separate cache bucket
	u1 := &auth.User{ID: 7, Login: "editor"}
	wU1 := doREST("demo/v1/catalog", u1)
	if wU1.Header().Get("X-GoPress-Memo") != "MISS" || !strings.Contains(wU1.Body.String(), `"uid":7`) || restCalls.Load() != 2 {
		t.Fatalf("REST user isolation failed: hdr=%q calls=%d body=%s", wU1.Header().Get("X-GoPress-Memo"), restCalls.Load(), wU1.Body.String())
	}

	// 3. Raw SQL write (affecting >=1 row) bumps RawDBVer and immediately invalidates REST cache!
	eng.HandleHostCall(ctx, HostCallRequest{
		Op:     "wpdb_query",
		Params: map[string]any{"mode": "exec", "sql": "INSERT OR REPLACE INTO wp_options (option_name, option_value, autoload) VALUES ('__plan01_raw_probe__', 'x', 'no')"},
	})
	wAfter := doREST("demo/v1/catalog", nil)
	if wAfter.Header().Get("X-GoPress-Memo") != "MISS" || restCalls.Load() != 3 {
		t.Fatalf("expected raw SQL write to invalidate REST cache, got hdr=%q calls=%d", wAfter.Header().Get("X-GoPress-Memo"), restCalls.Load())
	}

	// 4. Internal /gopress/v1/* must ALWAYS bypass memoization
	wLive1 := doREST("gopress/v1/live-counter", nil)
	wLive2 := doREST("gopress/v1/live-counter", nil)
	if dashCalls.Load() != 2 || wLive1.Body.String() == wLive2.Body.String() {
		t.Fatalf("internal /gopress/v1/ route should never be memoized: calls=%d b1=%s b2=%s", dashCalls.Load(), wLive1.Body.String(), wLive2.Body.String())
	}

	// 5. Query parameters (canonicalQueryHash) + _wpnonce exclusion + Cache-Control: no-cache bypass
	reqQ1 := httptest.NewRequest(http.MethodGet, "/wp-json/demo/v1/catalog?b=2&a=1&_wpnonce=aaa", nil)
	rcQ1 := NewRequestContext(reqQ1.Method, reqQ1.URL.RequestURI())
	wQ1 := httptest.NewRecorder()
	eng.serveMemoizedREST(WithRequestContext(ctx, rcQ1), "/demo/v1/catalog", wQ1, reqQ1, eng.BaseHooks.Clone(), nil)

	reqQ2 := httptest.NewRequest(http.MethodGet, "/wp-json/demo/v1/catalog?a=1&b=2&_wpnonce=bbb", nil)
	rcQ2 := NewRequestContext(reqQ2.Method, reqQ2.URL.RequestURI())
	wQ2 := httptest.NewRecorder()
	eng.serveMemoizedREST(WithRequestContext(ctx, rcQ2), "/demo/v1/catalog", wQ2, reqQ2, eng.BaseHooks.Clone(), nil)
	if wQ1.Header().Get("X-GoPress-Memo") != "MISS" || wQ2.Header().Get("X-GoPress-Memo") != "HIT" {
		t.Fatalf("expected canonical query order + _wpnonce strip to HIT, got %q / %q", wQ1.Header().Get("X-GoPress-Memo"), wQ2.Header().Get("X-GoPress-Memo"))
	}

	// 6. Nonce-templated AJAX (creates nonce -> caches cleanly & re-injects fresh nonce!) + no-cache bypass path
	var makeFormCalls atomic.Int32
	eng.BaseHooks.AddAction("wp_ajax_nopriv_make_form", "plugin:form", 10, func(hctx context.Context, _ ...any) error {
		makeFormCalls.Add(1)
		rc := RequestContextFrom(hctx)
		n := eng.HandleHostCall(hctx, HostCallRequest{Op: "wp_create_nonce", Params: map[string]any{"action": "submit_form"}})
		rc.AppendOutput("nonce=" + n.Data.(string))
		return nil
	})
	reqForm1 := httptest.NewRequest(http.MethodGet, "/wp-admin/admin-ajax.php?action=make_form", nil)
	wForm1 := httptest.NewRecorder()
	eng.handleAdminAjax(WithRequestContext(ctx, NewRequestContext(reqForm1.Method, reqForm1.URL.RequestURI())), wForm1, reqForm1, eng.BaseHooks.Clone(), nil)
	reqForm2 := httptest.NewRequest(http.MethodGet, "/wp-admin/admin-ajax.php?action=make_form", nil)
	wForm2 := httptest.NewRecorder()
	eng.handleAdminAjax(WithRequestContext(ctx, NewRequestContext(reqForm2.Method, reqForm2.URL.RequestURI())), wForm2, reqForm2, eng.BaseHooks.Clone(), nil)
	if wForm1.Header().Get("X-GoPress-Memo") != "MISS" || wForm2.Header().Get("X-GoPress-Memo") != "HIT" || makeFormCalls.Load() != 1 {
		t.Fatalf("expected nonce-templated AJAX to MISS then HIT, got %q / %q calls=%d", wForm1.Header().Get("X-GoPress-Memo"), wForm2.Header().Get("X-GoPress-Memo"), makeFormCalls.Load())
	}
	if !strings.HasPrefix(wForm2.Body.String(), "nonce=") || strings.Contains(wForm2.Body.String(), "__GP_NONCE_") {
		t.Fatalf("expected fresh nonce re-injected cleanly, got %q", wForm2.Body.String())
	}
	reqBypass := httptest.NewRequest(http.MethodGet, "/wp-admin/admin-ajax.php?action=make_form", nil)
	reqBypass.Header.Set("Cache-Control", "no-cache")
	rcBypass := NewRequestContext(reqBypass.Method, reqBypass.URL.RequestURI())
	wBypass := httptest.NewRecorder()
	eng.handleAdminAjax(WithRequestContext(ctx, rcBypass), wBypass, reqBypass, eng.BaseHooks.Clone(), nil)
	if wBypass.Header().Get("X-GoPress-Memo") != "BYPASS" {
		t.Fatalf("expected no-cache AJAX to BYPASS, got %q", wBypass.Header().Get("X-GoPress-Memo"))
	}

	// 6b. Truly impure AJAX (writes option with changed value) MUST NEVER be cached!
	eng.BaseHooks.AddAction("wp_ajax_nopriv_write_opt", "plugin:writer", 10, func(hctx context.Context, _ ...any) error {
		rc := RequestContextFrom(hctx)
		eng.HandleHostCall(hctx, HostCallRequest{Op: "update_option", Params: map[string]any{"name": "counter_opt", "value": time.Now().UnixNano()}})
		rc.AppendOutput("written")
		return nil
	})
	reqWr := httptest.NewRequest(http.MethodGet, "/wp-admin/admin-ajax.php?action=write_opt", nil)
	wWr := httptest.NewRecorder()
	eng.handleAdminAjax(WithRequestContext(ctx, NewRequestContext(reqWr.Method, reqWr.URL.RequestURI())), wWr, reqWr, eng.BaseHooks.Clone(), nil)
	if !strings.HasPrefix(wWr.Header().Get("X-GoPress-Memo"), "IMPURE:option_write") {
		t.Fatalf("expected mutating update_option AJAX to be IMPURE:option_write, got %q", wWr.Header().Get("X-GoPress-Memo"))
	}

	// 7. VersionVector domain counters & PurityScope helpers
	eng.Versions.BumpTerms()
	eng.Versions.BumpUsers()
	if eng.Versions.TermsVersion() == 0 || eng.Versions.UsersVersion() == 0 || eng.Versions.RawDBVersion() == 0 {
		t.Fatalf("expected bumped domain versions > 0")
	}
	ps := NewPurityScope()
	ps.MarkUserScoped()
	ps.RecordCreatedNonce("act", "tok")
	if !ps.IsUserScoped() || ps.IsPure() {
		t.Fatalf("expected user-scoped impure scope after RecordCreatedNonce")
	}
}

func TestPreHookMemoFastPathAndBulletproofInvalidation(t *testing.T) {
	ctx := context.Background()
	eng, cleanup := newMemoTestEngine(t)
	defer cleanup()

	var initCalls atomic.Int32
	eng.BaseHooks.AddAction("init", "test:init", 10, func(_ context.Context, _ ...any) error {
		initCalls.Add(1)
		return nil
	})

	postID, err := eng.Repo.InsertPost(ctx, query.Post{
		PostTitle:   "Original Studio Title",
		PostName:    "studio-post",
		PostContent: "Original studio content",
		PostStatus:  "publish",
		PostType:    "post",
	})
	if err != nil {
		t.Fatalf("insert post: %v", err)
	}

	// 1. First anonymous GET -> MISS (runs init), second GET -> pre-hook HIT (ZERO init calls!)
	w1 := httptest.NewRecorder()
	eng.ServeHTTP(w1, httptest.NewRequest(http.MethodGet, "/", nil))
	if w1.Code != 200 || !strings.Contains(w1.Body.String(), "Original Studio Title") {
		t.Fatalf("unexpected first render: code=%d", w1.Code)
	}
	if w1.Header().Get("X-GoPress-Memo") != "MISS" {
		t.Fatalf("expected MISS on first load, got %q", w1.Header().Get("X-GoPress-Memo"))
	}
	hitsAfterFirst := initCalls.Load()

	w2 := httptest.NewRecorder()
	reqWithAnalytics := httptest.NewRequest(http.MethodGet, "/", nil)
	reqWithAnalytics.AddCookie(&http.Cookie{Name: "sbjs_session", Value: "pgs=1"})
	eng.ServeHTTP(w2, reqWithAnalytics)
	if w2.Header().Get("X-GoPress-Memo") != "HIT" {
		t.Fatalf("expected pre-hook HIT with sbjs_session analytics cookie, got %q", w2.Header().Get("X-GoPress-Memo"))
	}
	if initCalls.Load() != hitsAfterFirst {
		t.Fatalf("pre-hook MemoCache HIT must skip init hooks! initCalls before=%d after=%d", hitsAfterFirst, initCalls.Load())
	}

	// 2. Volatile cart cookie MUST bypass pre-hook MemoCache
	wCart := httptest.NewRecorder()
	reqCart := httptest.NewRequest(http.MethodGet, "/", nil)
	reqCart.AddCookie(&http.Cookie{Name: "woocommerce_items_in_cart", Value: "1"})
	eng.ServeHTTP(wCart, reqCart)
	if wCart.Header().Get("X-GoPress-Memo") == "HIT" || initCalls.Load() == hitsAfterFirst {
		t.Fatalf("expected cart cookie to bypass pre-hook MemoCache, got memo=%q initCalls=%d", wCart.Header().Get("X-GoPress-Memo"), initCalls.Load())
	}

	// 3. ?nocache=1 MUST bypass MemoCache
	callsBeforeNC := initCalls.Load()
	wNC := httptest.NewRecorder()
	eng.ServeHTTP(wNC, httptest.NewRequest(http.MethodGet, "/?nocache=1", nil))
	if wNC.Header().Get("X-GoPress-Memo") == "HIT" || initCalls.Load() == callsBeforeNC {
		t.Fatalf("expected ?nocache=1 to bypass MemoCache, got memo=%q", wNC.Header().Get("X-GoPress-Memo"))
	}

	// 4. Direct Repo.UpdatePost (WITHOUT calling PurgePageCache manually!) MUST invalidate immediately!
	if _, err := eng.Repo.UpdatePost(ctx, query.Post{
		ID:        postID,
		PostTitle: "Updated Studio Title",
	}, eng.BaseHooks); err != nil {
		t.Fatalf("update post: %v", err)
	}
	wAfterEdit := httptest.NewRecorder()
	eng.ServeHTTP(wAfterEdit, httptest.NewRequest(http.MethodGet, "/", nil))
	if wAfterEdit.Header().Get("X-GoPress-Memo") != "MISS" || !strings.Contains(wAfterEdit.Body.String(), "Updated Studio Title") {
		t.Fatalf("stale cache after Repo.UpdatePost! memo=%q hasUpdated=%v", wAfterEdit.Header().Get("X-GoPress-Memo"), strings.Contains(wAfterEdit.Body.String(), "Updated Studio Title"))
	}

	// 5. Advisory _edit_lock meta write must NOT invalidate cached page
	if err := eng.Repo.UpdatePostMeta(ctx, postID, "_edit_lock", "1700000000:1"); err != nil {
		t.Fatalf("update _edit_lock: %v", err)
	}
	wAfterLock := httptest.NewRecorder()
	eng.ServeHTTP(wAfterLock, httptest.NewRequest(http.MethodGet, "/", nil))
	if wAfterLock.Header().Get("X-GoPress-Memo") != "HIT" {
		t.Fatalf("advisory _edit_lock should not invalidate cache, got %q", wAfterLock.Header().Get("X-GoPress-Memo"))
	}

	// 6. Regular postmeta edit MUST invalidate immediately!
	if err := eng.Repo.UpdatePostMeta(ctx, postID, "_price", "199"); err != nil {
		t.Fatalf("update _price: %v", err)
	}
	wAfterMeta := httptest.NewRecorder()
	eng.ServeHTTP(wAfterMeta, httptest.NewRequest(http.MethodGet, "/", nil))
	if wAfterMeta.Header().Get("X-GoPress-Memo") != "MISS" {
		t.Fatalf("stale cache after UpdatePostMeta(_price)! got %q", wAfterMeta.Header().Get("X-GoPress-Memo"))
	}

	// 7. Option update MUST invalidate immediately!
	if err := eng.Options.Update(ctx, "blogname", "Fresh GoPress Store"); err != nil {
		t.Fatalf("update option: %v", err)
	}
	wAfterOpt := httptest.NewRecorder()
	eng.ServeHTTP(wAfterOpt, httptest.NewRequest(http.MethodGet, "/", nil))
	if wAfterOpt.Header().Get("X-GoPress-Memo") != "MISS" || !strings.Contains(wAfterOpt.Body.String(), "Fresh GoPress Store") {
		t.Fatalf("stale cache after Options.Update! memo=%q", wAfterOpt.Header().Get("X-GoPress-Memo"))
	}
}
