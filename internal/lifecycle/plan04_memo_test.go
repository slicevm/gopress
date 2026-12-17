package lifecycle

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gopress/gopress/internal/auth"
	"github.com/gopress/gopress/internal/query"
)

func newPlan04TestEngine(t *testing.T) *Engine {
	t.Helper()
	eng, cleanup := newMemoTestEngine(t)
	t.Cleanup(cleanup)
	eng.Cfg.ContentDir = t.TempDir()
	if err := os.MkdirAll(filepath.Join(eng.Cfg.ContentDir, "uploads"), 0o755); err != nil {
		t.Fatal(err)
	}
	return eng
}

func TestPlan04_NoopWriteCoalescingAndStrictTypes(t *testing.T) {
	eng := newPlan04TestEngine(t)
	ctx := context.Background()

	// Seed an option and a post + post meta
	if err := eng.Options.Update(ctx, "gp_test_opt", "hello"); err != nil {
		t.Fatal(err)
	}
	postID, err := eng.Repo.InsertPost(ctx, query.Post{
		PostTitle:   "Plan 04 Post",
		PostName:    "plan04-post",
		PostContent: "Hello world",
		PostStatus:  "publish",
		PostType:    "post",
		PostAuthor:  1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.Repo.UpdatePostMeta(ctx, postID, "gp_flag", "1"); err != nil {
		t.Fatal(err)
	}

	// Verify strict type comparison helper directly
	if metaValuesIdentical("1", 1) {
		t.Fatal(`expected metaValuesIdentical("1", 1) == false`)
	}
	if metaValuesIdentical("", false) {
		t.Fatal(`expected metaValuesIdentical("", false) == false`)
	}
	if !metaValuesIdentical("hello", "hello") {
		t.Fatal(`expected metaValuesIdentical("hello", "hello") == true`)
	}

	rc := NewRequestContext(http.MethodGet, "/wp-admin/admin.php?page=test")
	rctx := WithRequestContext(ctx, rc)

	// 1. Identical update_option -> coalesced, stays pure, no version bump!
	stampBefore := eng.MemoVersionStamp()
	ps := rc.PushPurityScope()
	resp := eng.HandleHostCall(rctx, HostCallRequest{
		Op:     "update_option",
		Params: map[string]any{"name": "gp_test_opt", "value": "hello"},
	})
	if !resp.OK {
		t.Fatalf("update_option failed: %s", resp.Error)
	}
	if !ps.IsPure() {
		t.Fatalf("expected identical update_option to remain pure, got reason=%s", ps.Reason())
	}
	if got := eng.MemoVersionStamp(); got != stampBefore {
		t.Fatalf("expected no version bump on identical update_option: before=%s after=%s", stampBefore, got)
	}
	if st := eng.MemoCache.Stats(); st.NoopWritesCoalesced < 1 {
		t.Fatalf("expected NoopWritesCoalesced >= 1, got %d", st.NoopWritesCoalesced)
	}

	// 2. Identical update_post_meta -> coalesced, stays pure, no version bump!
	resp = eng.HandleHostCall(rctx, HostCallRequest{
		Op:     "update_post_meta",
		Params: map[string]any{"post_id": postID, "key": "gp_flag", "value": "1"},
	})
	if !resp.OK {
		t.Fatalf("update_post_meta failed: %s", resp.Error)
	}
	if !ps.IsPure() {
		t.Fatalf("expected identical update_post_meta to remain pure, got reason=%s", ps.Reason())
	}
	if got := eng.MemoVersionStamp(); got != stampBefore {
		t.Fatalf("expected no version bump on identical update_post_meta: before=%s after=%s", stampBefore, got)
	}

	// 3. Identical write_upload_file -> first write creates file & marks impure, second identical write coalesces!
	rc.PopPurityScope()
	psWrite1 := rc.PushPurityScope()
	resp = eng.HandleHostCall(rctx, HostCallRequest{
		Op:     "write_upload_file",
		Params: map[string]any{"rel": "elementor/css/post-1.css", "content": ".hero{color:red}"},
	})
	if !resp.OK {
		t.Fatalf("write_upload_file #1 failed: %s", resp.Error)
	}
	if psWrite1.IsPure() {
		t.Fatal("expected first write_upload_file to mark scope impure")
	}
	rc.PopPurityScope()

	psWrite2 := rc.PushPurityScope()
	resp = eng.HandleHostCall(rctx, HostCallRequest{
		Op:     "write_upload_file",
		Params: map[string]any{"rel": "elementor/css/post-1.css", "content": ".hero{color:red}"},
	})
	if !resp.OK {
		t.Fatalf("write_upload_file #2 failed: %s", resp.Error)
	}
	if !psWrite2.IsPure() {
		t.Fatalf("expected byte-identical write_upload_file to coalesce and remain pure, got %s", psWrite2.Reason())
	}
	rc.PopPurityScope()

	// 3b. Atomic temp upload file (e.g. base-desktop.css.tmp-Ab12Cd34) MUST be allowed, while .php.tmp-Ab12Cd34 MUST be denied!
	respTmpOK := eng.HandleHostCall(rctx, HostCallRequest{
		Op:     "write_upload_file",
		Params: map[string]any{"rel": "elementor/css/base-desktop.css.tmp-Ab12Cd34", "content": ".base{display:flex}"},
	})
	if !respTmpOK.OK {
		t.Fatalf("expected atomic .css.tmp-* upload write to succeed, got: %s", respTmpOK.Error)
	}
	respTmpDeny := eng.HandleHostCall(rctx, HostCallRequest{
		Op:     "write_upload_file",
		Params: map[string]any{"rel": "evil/shell.php.tmp-Ab12Cd34", "content": "<?php echo 1;"},
	})
	if respTmpDeny.OK {
		t.Fatal("SECURITY FAILURE: .php.tmp-* upload write MUST be rejected by OCap extension allowlist")
	}

	// 4. Real value change on update_option -> MUST bump version and mark impure!
	psReal := rc.PushPurityScope()
	resp = eng.HandleHostCall(rctx, HostCallRequest{
		Op:     "update_option",
		Params: map[string]any{"name": "gp_test_opt", "value": "world"},
	})
	if !resp.OK {
		t.Fatalf("real update_option failed: %s", resp.Error)
	}
	if psReal.IsPure() {
		t.Fatal("expected real update_option mutation to poison PurityScope")
	}
	if got := eng.MemoVersionStamp(); got == stampBefore {
		t.Fatal("expected real update_option mutation to bump MemoVersionStamp")
	}
	rc.PopPurityScope()
}

func TestPlan04_AdminNonceSplitEditLockAndSecurityGuards(t *testing.T) {
	eng := newPlan04TestEngine(t)
	ctx := context.Background()

	postID, err := eng.Repo.InsertPost(ctx, query.Post{
		PostTitle:   "Builder Page",
		PostName:    "builder-page",
		PostContent: "Hello builder",
		PostStatus:  "publish",
		PostType:    "page",
		PostAuthor:  1,
	})
	if err != nil {
		t.Fatal(err)
	}

	adminA := &auth.User{ID: 1, Login: "admin_a", Roles: []string{"administrator"}}
	adminB := &auth.User{ID: 2, Login: "admin_b", Roles: []string{"administrator"}}

	// Simulate Elementor Site Builder shell MISS for Admin A:
	// creates 2 nonces (elementor_ajax + wp_rest) + writes advisory _edit_lock!
	rc := NewRequestContext(http.MethodGet, "/wp-admin/post.php?post=1&action=elementor")
	rc.User = adminA
	rctx := WithRequestContext(ctx, rc)
	ps := rc.PushPurityScope()

	stampBefore := eng.MemoVersionStamp()
	nAjaxResp := eng.HandleHostCall(rctx, HostCallRequest{
		Op:     "wp_create_nonce",
		Params: map[string]any{"action": "elementor_ajax", "user_id": adminA.ID},
	})
	nRestResp := eng.HandleHostCall(rctx, HostCallRequest{
		Op:     "wp_create_nonce",
		Params: map[string]any{"action": "wp_rest", "user_id": adminA.ID},
	})
	tokAjaxA, _ := nAjaxResp.Data.(string)
	tokRestA, _ := nRestResp.Data.(string)
	if len(tokAjaxA) != 10 || len(tokRestA) != 10 {
		t.Fatalf("expected 10-char WP nonces, got %q and %q", tokAjaxA, tokRestA)
	}

	// Advisory _edit_lock write must NOT poison purity or bump frontend MemoVersionStamp
	lockResp := eng.HandleHostCall(rctx, HostCallRequest{
		Op:     "update_post_meta",
		Params: map[string]any{"post_id": postID, "key": "_edit_lock", "value": "1700000000:1"},
	})
	if !lockResp.OK {
		t.Fatalf("_edit_lock update failed: %s", lockResp.Error)
	}
	if !ps.IsPureExceptNonces() {
		t.Fatalf("expected builder scope with nonces + _edit_lock to be pure-except-nonces, got %s", ps.Reason())
	}
	if got := eng.MemoVersionStamp(); got != stampBefore {
		t.Fatalf("expected advisory _edit_lock NOT to bump frontend MemoVersionStamp: before=%s after=%s", stampBefore, got)
	}
	if locks := ps.EditLockPostIDs(); len(locks) != 1 || locks[0] != postID {
		t.Fatalf("expected EditLockPostIDs=[%d], got %v", postID, locks)
	}
	rc.PopPurityScope()

	// Include a fake attacker-injected sentinel string to prove it passes through untouched
	fakeSentinel := "__GP_NS_deadbeefdeadbeef_0__"
	reqA := AdminPageRequest{
		PageSlug:  "admin_action:elementor",
		PageNow:   "post.php",
		Method:    http.MethodGet,
		URL:       "/wp-admin/post.php?post=1&action=elementor",
		User:      adminA,
		GetParams: map[string]string{"post": "1", "action": "elementor"},
	}
	resA := &AdminPageResult{
		Found:      true,
		ModuleSlug: "elementor",
		Title:      "Elementor",
		HTML:       `<div data-nonce="` + tokAjaxA + `" data-fake="` + fakeSentinel + `">Editor</div>`,
		Localized: []LocalizedScript{
			{Handle: "elementor-editor", ObjectName: "ElementorConfig", Data: map[string]any{"nonce": tokAjaxA, "restNonce": tokRestA}},
		},
	}

	keyA := eng.AdminPageMemoKey(reqA)
	if keyA == "" {
		t.Fatal("expected non-empty AdminPageMemoKey for GET")
	}
	blob, stored := eng.StoreCachedAdminPage(keyA, resA, ps)
	if !stored || len(blob) == 0 {
		t.Fatal("expected StoreCachedAdminPage to succeed")
	}
	// Stored blob must NOT contain Admin A's raw nonce tokens!
	if strings.Contains(string(blob), tokAjaxA) || strings.Contains(string(blob), tokRestA) {
		t.Fatal("SECURITY FAILURE: cached blob retained raw nonce token instead of per-boot sentinel")
	}

	// HIT for Admin A: valid nonces, fake sentinel untouched, zero leaked bootNoncePrefix
	hitA, _, okA := eng.LookupCachedAdminPage(ctx, reqA)
	if !okA || hitA == nil {
		t.Fatal("expected LookupCachedAdminPage HIT for Admin A")
	}
	if !strings.Contains(hitA.HTML, fakeSentinel) {
		t.Fatal("expected fake placeholder in user content to remain untouched")
	}
	if strings.Contains(hitA.HTML, bootNoncePrefix) {
		t.Fatal("SECURITY FAILURE: raw bootNoncePrefix leaked into HTML")
	}
	cfgA, _ := hitA.Localized[0].Data.(map[string]any)
	stampedAjaxA, _ := cfgA["nonce"].(string)
	stampedRestA, _ := cfgA["restNonce"].(string)
	now := time.Now()
	if eng.Auth.VerifyNonce(stampedAjaxA, "elementor_ajax", adminA.ID, "", now) == 0 {
		t.Fatalf("stamped elementor_ajax nonce %q failed VerifyNonce for Admin A", stampedAjaxA)
	}
	if eng.Auth.VerifyNonce(stampedRestA, "wp_rest", adminA.ID, "", now) == 0 {
		t.Fatalf("stamped wp_rest nonce %q failed VerifyNonce for Admin A", stampedRestA)
	}

	// Cross-user isolation: hydrate the same template for Admin B -> MUST produce Admin B's OWN distinct valid nonces
	// and refresh _edit_lock in SQLite to Admin B's user ID!
	reqB := reqA
	reqB.User = adminB
	hitB, okB := eng.HydrateCachedAdminPage(ctx, blob, reqB)
	if !okB || hitB == nil {
		t.Fatal("expected HydrateCachedAdminPage to succeed for Admin B")
	}
	cfgB, _ := hitB.Localized[0].Data.(map[string]any)
	stampedAjaxB, _ := cfgB["nonce"].(string)
	if stampedAjaxB == stampedAjaxA {
		t.Fatalf("SECURITY FAILURE: Admin B received Admin A's nonce token %q!", stampedAjaxB)
	}
	if eng.Auth.VerifyNonce(stampedAjaxB, "elementor_ajax", adminB.ID, "", now) == 0 {
		t.Fatalf("stamped nonce %q failed VerifyNonce for Admin B", stampedAjaxB)
	}
	if eng.Auth.VerifyNonce(stampedAjaxB, "elementor_ajax", adminA.ID, "", now) != 0 {
		t.Fatalf("SECURITY FAILURE: Admin B's nonce %q verified as Admin A!", stampedAjaxB)
	}
	// Verify _edit_lock was refreshed live to ":2" (Admin B's ID)
	lockMeta, _ := eng.Repo.GetPostMeta(ctx, postID, "_edit_lock", true)
	if !strings.HasSuffix(fmt.Sprint(lockMeta), ":2") {
		t.Fatalf("expected _edit_lock refreshed to Admin B (:2), got %q", lockMeta)
	}

	// Fail-closed leak guard: corrupt cached entry with an unmapped bootNoncePrefix sentinel -> MUST reject!
	corruptEntry := cachedAdminPage{
		ResultJSON:     `{"found":true,"html":"<p>` + nonceSentinel(99) + `</p>"}`,
		NonceTemplates: []string{"elementor_ajax"},
	}
	corruptBlob, _ := json.Marshal(corruptEntry)
	if _, okCorrupt := eng.HydrateCachedAdminPage(ctx, corruptBlob, reqA); okCorrupt {
		t.Fatal("SECURITY FAILURE: fail-closed leak guard allowed unmapped bootNoncePrefix sentinel!")
	}
	if st := eng.MemoCache.Stats(); st.NonceGuardRejections < 1 {
		t.Fatalf("expected NonceGuardRejections >= 1, got %d", st.NonceGuardRejections)
	}

	// POST and Cache-Control: no-cache must bypass AdminPageMemoKey
	postReq := reqA
	postReq.Method = http.MethodPost
	if k := eng.AdminPageMemoKey(postReq); k != "" {
		t.Fatalf("expected empty AdminPageMemoKey for POST, got %q", k)
	}
	noCacheReq := reqA
	noCacheReq.Headers = map[string]string{"Cache-Control": "no-cache"}
	if k := eng.AdminPageMemoKey(noCacheReq); k != "" {
		t.Fatalf("expected empty AdminPageMemoKey for Cache-Control: no-cache, got %q", k)
	}

	// Set-Cookie must refuse caching
	resCookie := *resA
	resCookie.Headers = map[string]string{"Set-Cookie": "foo=bar"}
	if _, okCookie := eng.StoreCachedAdminPage(keyA+":cookie", &resCookie, ps); okCookie {
		t.Fatal("expected Set-Cookie admin response NOT to be cached")
	}
}

func TestMemoCookieAwarenessIgnoresAnalyticsAndBypassesSessions(t *testing.T) {
	// Client-side analytics/attribution cookies (e.g. WooCommerce sourcebuster sbjs_session, GA4 _ga_session)
	// MUST NOT disable MemoCache!
	for _, name := range []string{"sbjs_session", "sbjs_current", "sbjs_migrations", "_ga", "_ga_session_1234", "_fbp", "_clsk", "__utma"} {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.AddCookie(&http.Cookie{Name: name, Value: "abc"})
		if requestHasVolatileSessionCookie(req) {
			t.Errorf("analytics cookie %q must NOT bypass MemoCache", name)
		}
	}
	// Real stateful cart/session/comment/postpass cookies MUST bypass MemoCache!
	for _, name := range []string{"wp_woocommerce_session_abc123", "woocommerce_items_in_cart", "woocommerce_cart_hash", "comment_author_xyz", "wp-postpass_abc", "PHPSESSID", "edd_items_in_cart"} {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.AddCookie(&http.Cookie{Name: name, Value: "1"})
		if !requestHasVolatileSessionCookie(req) {
			t.Errorf("stateful session/cart cookie %q MUST bypass MemoCache", name)
		}
	}
}
