package lifecycle

import (
	"fmt"
	"log"
	"os"
	"strings"
	"sync"
	"sync/atomic"
)

var debugPurity = os.Getenv("GOPRESS_DEBUG_PURITY") == "1"

// ImpureReason is a bitmask of observed side effects or non-deterministic signals during an execution.
type ImpureReason uint32

const (
	ImpureNone             ImpureReason = 0
	ImpureDBWrite          ImpureReason = 1 << iota // wpdb_insert/update/delete, wp_insert_post, etc.
	ImpureOptionWrite                               // update/add/delete_option, set/delete_transient
	ImpureCacheWrite                                // wp_cache_set/add/replace/delete/flush
	ImpureCronWrite                                 // wp_schedule_* / wp_unschedule_*
	ImpureMailOrNet                                 // wp_mail, wp_remote_request
	ImpureRedirectOrExit                            // wp_redirect, non-200 status, Set-Cookie
	ImpureCookieOrSession                           // PHP read $_COOKIE or $_SESSION with live data
	ImpureNonDeterministic                          // rand/mt_rand/random_*/uniqid/date/wp_date
	ImpureNonceCreated                              // wp_create_nonce called (non-cacheable in Layers 1A/1B)
	ImpureUnknownRPC                                // fail-closed default for unrecognized Host RPC op
	ImpureBypassHeader                              // client Cache-Control: no-cache or preview query param
	ImpureFSWrite                                   // plugin wrote to filesystem/VFS
)

// String returns a human-readable comma-separated summary of all set impurity bits.
func (r ImpureReason) String() string {
	if r == ImpureNone {
		return "none"
	}
	var parts []string
	checks := []struct {
		bit  ImpureReason
		name string
	}{
		{ImpureDBWrite, "db_write"},
		{ImpureOptionWrite, "option_write"},
		{ImpureCacheWrite, "cache_write"},
		{ImpureCronWrite, "cron_write"},
		{ImpureMailOrNet, "mail_or_net"},
		{ImpureRedirectOrExit, "redirect_or_status"},
		{ImpureCookieOrSession, "cookie_or_session"},
		{ImpureNonDeterministic, "non_deterministic"},
		{ImpureNonceCreated, "nonce_created"},
		{ImpureUnknownRPC, "unknown_rpc"},
		{ImpureBypassHeader, "bypass_header"},
		{ImpureFSWrite, "fs_write"},
	}
	for _, c := range checks {
		if r&c.bit != 0 {
			parts = append(parts, c.name)
		}
	}
	return strings.Join(parts, ",")
}

// VersionVector tracks monotonic data-domain mutation counters so purity-memoized entries
// invalidate instantaneously and deterministically on any write across Go or SliceVM.
type VersionVector struct {
	postsVer    atomic.Uint64
	termsVer    atomic.Uint64
	usersVer    atomic.Uint64
	rawDBVer    atomic.Uint64
	mutationVer atomic.Uint64
}

func (v *VersionVector) BumpPosts()    { v.postsVer.Add(1) }
func (v *VersionVector) BumpTerms()    { v.termsVer.Add(1) }
func (v *VersionVector) BumpUsers()    { v.usersVer.Add(1) }
func (v *VersionVector) BumpRawDB()    { v.rawDBVer.Add(1) }
func (v *VersionVector) BumpMutation() { v.mutationVer.Add(1) }

func (v *VersionVector) PostsVersion() uint64    { return v.postsVer.Load() }
func (v *VersionVector) TermsVersion() uint64    { return v.termsVer.Load() }
func (v *VersionVector) UsersVersion() uint64    { return v.usersVer.Load() }
func (v *VersionVector) RawDBVersion() uint64    { return v.rawDBVer.Load() }
func (v *VersionVector) MutationVersion() uint64 { return v.mutationVer.Load() }

// Stamp returns a compact canonical version string incorporating all live mutation domains.
func (v *VersionVector) Stamp(optionsVer uint64, pluginsHash string) string {
	return fmt.Sprintf("o%d:p%d:t%d:u%d:d%d:m%d:%s",
		optionsVer,
		v.postsVer.Load(),
		v.termsVer.Load(),
		v.usersVer.Load(),
		v.rawDBVer.Load(),
		v.mutationVer.Load(),
		pluginsHash,
	)
}

// NonceRecord captures a nonce generated during an execution (for audit & Layer 1C templating).
type NonceRecord struct {
	Action string
	Token  string
}

// PurityScope tracks side effects, user-scoping, and verified nonces for one hook/request execution.
type PurityScope struct {
	mu              sync.Mutex
	impure          ImpureReason
	userScoped      bool
	verifiedNonces  map[string]struct{}
	createdNonces   []NonceRecord
	editLockPostIDs []int64
	dateVals        []string
	rpcCount        int
}

func NewPurityScope() *PurityScope {
	return &PurityScope{}
}

func (p *PurityScope) MarkImpure(r ImpureReason) {
	if p == nil || r == ImpureNone {
		return
	}
	p.mu.Lock()
	p.impure |= r
	p.mu.Unlock()
}

func (p *PurityScope) MarkUserScoped() {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.userScoped = true
	p.mu.Unlock()
}

func (p *PurityScope) RecordVerifiedNonce(action string) {
	if p == nil {
		return
	}
	if action == "" {
		action = "-1"
	}
	p.mu.Lock()
	if p.verifiedNonces == nil {
		p.verifiedNonces = make(map[string]struct{}, 2)
	}
	p.verifiedNonces[action] = struct{}{}
	p.mu.Unlock()
}

func (p *PurityScope) RecordEditLock(postID int64) {
	if p == nil || postID <= 0 {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, existing := range p.editLockPostIDs {
		if existing == postID {
			return
		}
	}
	p.editLockPostIDs = append(p.editLockPostIDs, postID)
}

func (p *PurityScope) EditLockPostIDs() []int64 {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.editLockPostIDs) == 0 {
		return nil
	}
	out := make([]int64, len(p.editLockPostIDs))
	copy(out, p.editLockPostIDs)
	return out
}

func (p *PurityScope) RecordCreatedNonce(action, token string) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.impure |= ImpureNonceCreated
	p.createdNonces = append(p.createdNonces, NonceRecord{Action: action, Token: token})
	p.mu.Unlock()
}

func (p *PurityScope) IsPure() bool {
	if p == nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.impure == ImpureNone
}

// IsPureExceptNonces returns true when the only recorded side effect (if any) was wp_create_nonce,
// allowing safe memoization via fresh per-request nonce templating.
func (p *PurityScope) IsPureExceptNonces() bool {
	if p == nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return (p.impure &^ ImpureNonceCreated) == ImpureNone
}

// CreatedNoncesSnapshot returns a copy of all nonces created during this scope.
func (p *PurityScope) CreatedNoncesSnapshot() []NonceRecord {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.createdNonces) == 0 {
		return nil
	}
	out := make([]NonceRecord, len(p.createdNonces))
	copy(out, p.createdNonces)
	return out
}

func (p *PurityScope) Reason() ImpureReason {
	if p == nil {
		return ImpureUnknownRPC
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.impure
}

func (p *PurityScope) IsUserScoped() bool {
	if p == nil {
		return true
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.userScoped
}

func (p *PurityScope) VerifiedNonceActions() []string {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.verifiedNonces) == 0 {
		return nil
	}
	out := make([]string, 0, len(p.verifiedNonces))
	for act := range p.verifiedNonces {
		out = append(out, act)
	}
	return out
}

// MergeFrom propagates a child scope's impurity and user-scoping upward into a parent scope.
func (p *PurityScope) MergeFrom(child *PurityScope) {
	if p == nil || child == nil {
		return
	}
	child.mu.Lock()
	cImp := child.impure
	cUser := child.userScoped
	cNonces := make([]string, 0, len(child.verifiedNonces))
	for a := range child.verifiedNonces {
		cNonces = append(cNonces, a)
	}
	cCreated := append([]NonceRecord(nil), child.createdNonces...)
	cLocks := append([]int64(nil), child.editLockPostIDs...)
	cDates := append([]string(nil), child.dateVals...)
	cRPCs := child.rpcCount
	child.mu.Unlock()

	p.mu.Lock()
	p.impure |= cImp
	if cUser {
		p.userScoped = true
	}
	for _, a := range cNonces {
		if p.verifiedNonces == nil {
			p.verifiedNonces = make(map[string]struct{}, 2)
		}
		p.verifiedNonces[a] = struct{}{}
	}
	if len(cCreated) > 0 {
		p.createdNonces = append(p.createdNonces, cCreated...)
	}
	for _, pid := range cLocks {
		found := false
		for _, ex := range p.editLockPostIDs {
			if ex == pid {
				found = true
				break
			}
		}
		if !found {
			p.editLockPostIDs = append(p.editLockPostIDs, pid)
		}
	}
	for _, dv := range cDates {
		if len(p.dateVals) < 32 {
			p.dateVals = append(p.dateVals, dv)
		}
	}
	p.rpcCount += cRPCs
	p.mu.Unlock()
}

// HasEscapedDateIn checks whether any current-time date()/gmdate() string generated during this scope
// actually escaped into the rendered output body (value-taint check: internal comparisons like sale
// schedules or cache expiry stay pure, while live clocks like `echo date('H:i:s')` stay impure!).
func (p *PurityScope) HasEscapedDateIn(body string) bool {
	if p == nil || body == "" {
		return false
	}
	p.mu.Lock()
	vals := append([]string(nil), p.dateVals...)
	p.mu.Unlock()
	for _, dv := range vals {
		if len(dv) >= 4 && strings.Contains(body, dv) {
			return true
		}
	}
	return false
}

// MergeWorkerFlags folds worker-reported JS-side impurity flags (cookie/session/random/fs writes) into the scope.
func (p *PurityScope) MergeWorkerFlags(raw map[string]any) {
	if p == nil || len(raw) == 0 {
		return
	}
	var mask ImpureReason
	if b, _ := raw["read_cookie"].(bool); b {
		mask |= ImpureCookieOrSession
	}
	if b, _ := raw["used_random"].(bool); b {
		mask |= ImpureNonDeterministic
	}
	if b, _ := raw["used_date"].(bool); b {
		mask |= ImpureNonDeterministic
	}
	if b, _ := raw["wrote_fs"].(bool); b {
		mask |= ImpureFSWrite
	}
	if rawDates, ok := raw["date_vals"].([]any); ok && len(rawDates) > 0 {
		p.mu.Lock()
		for _, item := range rawDates {
			if s, okS := item.(string); okS && len(s) >= 2 && len(p.dateVals) < 32 {
				p.dateVals = append(p.dateVals, s)
			}
		}
		p.mu.Unlock()
	}
	if mask != ImpureNone {
		if debugPurity {
			log.Printf("[purity-debug] worker_flags=%v -> %s", raw, mask.String())
		}
		p.MarkImpure(mask)
	}
}

// RecordHostOp classifies a Host RPC operation and updates the PurityScope accordingly (fail-closed!).
func (p *PurityScope) RecordHostOp(op string, params map[string]any) {
	if p == nil {
		return
	}
	reason, userScoped := ClassifyHostOp(op, params)
	if debugPurity && reason != ImpureNone && reason != ImpureNonceCreated {
		log.Printf("[purity-debug] host_op=%s reason=%s params=%v", op, reason.String(), params)
	}
	p.mu.Lock()
	p.rpcCount++
	if reason != ImpureNone {
		p.impure |= reason
	}
	if userScoped {
		p.userScoped = true
	}
	p.mu.Unlock()
}

// ClassifyHostOp exhaustively classifies every Host RPC operation.
// Any unrecognized operation fails closed with ImpureUnknownRPC so new ops never silently break cache safety.
func ClassifyHostOp(op string, params map[string]any) (ImpureReason, bool) {
	switch op {
	// Pure read-only database/cache/metadata ops + ephemeral read-through ObjectCache warming
	case "get_option", "get_transient", "set_transient",
		"wp_cache_get", "wp_cache_set", "wp_cache_add", "wp_cache_replace",
		"get_post", "get_posts", "wp_query",
		"prime_post_cache", "prime_meta_cache", "prime_object_term_cache",
		"get_post_meta", "get_terms", "get_term", "get_term_by", "get_term_meta",
		"wp_get_object_terms", "get_attachment_info", "get_comments",
		"wpdb_db_version", "wp_verify_nonce", "wp_hash", "wp_salt",
		"wp_next_scheduled", "get_bundle_descriptor", "load_lazy_module", "get_routing_meta",
		"render_enqueued_assets", "get_theme_supports", "has_shortcode",
		"do_shortcode", "invoke_remote_shortcode", "invoke_remote_fn",
		"apply_remote_filter", "apply_remote_filters", "do_remote_action",
		"get_pre_rendered_content", "get_post_type_object", "get_taxonomies",
		"get_rewrite_rules", "do_blocks", "load_textdomain",
		"read_upload_file", "read_module_file", "render_theme_part", "locate_block_template",
		"zip_inspect", "zip_read_entry", "gd_inspect",
		"enqueue_style", "enqueue_script", "register_style", "register_script",
		"add_inline_style", "add_inline_script", "localize_script",
		"wp_enqueue_style", "wp_enqueue_script", "wp_register_style", "wp_register_script",
		"wp_add_inline_style", "wp_add_inline_script", "wp_localize_script",
		"register_post_type", "register_taxonomy", "register_setting", "register_rest_route",
		"register_block_type", "add_theme_support", "register_nav_menus", "batch_register":
		return ImpureNone, false

	// User-scoped pure reads (safe to cache, MUST be isolated per user)
	case "get_userdata", "get_user_by", "get_user_meta", "current_user_can":
		return ImpureNone, true

	// Conditional SQL: pure ONLY when demonstrably read-only & deterministic
	case "wpdb_query":
		sqlStr, _ := params["sql"].(string)
		if IsReadOnlySQL(sqlStr) {
			return ImpureNone, false
		}
		return ImpureDBWrite, false

	// Durable option & transient invalidation writes
	case "update_option", "add_option", "delete_option", "delete_transient":
		return ImpureOptionWrite, false

	// Object cache invalidations
	case "wp_cache_delete", "wp_cache_flush":
		return ImpureCacheWrite, false

	// Cron mutations
	case "wp_schedule_event", "wp_schedule_single_event", "wp_unschedule_event", "wp_unschedule_hook":
		return ImpureCronWrite, false

	// Post, term, user, raw SQL, and schema writes
	case "wp_insert_post", "wp_update_post", "wp_trash_post", "wp_delete_post",
		"update_post_meta", "add_post_meta", "delete_post_meta",
		"wp_insert_term", "wp_delete_term", "wp_set_object_terms",
		"update_term_meta", "delete_term_meta",
		"update_user_meta", "add_user_meta", "delete_user_meta",
		"wpdb_insert", "wpdb_replace", "wpdb_update", "wpdb_delete", "db_delta":
		return ImpureDBWrite, false

	// External I/O & auth password operations
	case "wp_remote_request", "wp_mail", "wp_hash_password", "wp_check_password":
		return ImpureMailOrNet, false

	// Nonce creation (impure for Layers 1A/1B)
	case "wp_create_nonce":
		return ImpureNonceCreated, true

	// Filesystem / upload writes
	case "write_upload_file", "delete_upload_file", "zip_extract":
		return ImpureFSWrite, false
	case "zip_create":
		if path, _ := params["path"].(string); path != "" {
			return ImpureFSWrite, false
		}
		return ImpureNone, false
	case "gd_transform":
		if outPath, _ := params["out_path"].(string); outPath != "" {
			return ImpureFSWrite, false
		}
		return ImpureNone, false

	// Redirect / header / dynamic rewrite side effects
	case "wp_redirect", "set_header", "set_status",
		"register_theme_support", "register_shortcode", "add_hook",
		"add_rewrite_rule", "add_rewrite_tag", "add_rewrite_endpoint", "flush_rewrite_rules",
		"unregister_setting":
		return ImpureRedirectOrExit, false

	default:
		// Fail closed: any unknown/new RPC op disables caching until explicitly classified.
		return ImpureUnknownRPC, false
	}
}

// IsReadOnlySQL returns true only if sql is a single read-only, deterministic query
// (SELECT / SHOW / DESCRIBE / EXPLAIN without locking, file output, or volatile functions).
func IsReadOnlySQL(sql string) bool {
	s := stripLeadingSQLComments(sql)
	if s == "" {
		return false
	}
	upper := strings.ToUpper(s)
	// Extract first whitespace-delimited SQL verb (handles spaces, tabs, LF, and Windows CRLF!)
	verbEnd := strings.IndexAny(upper, " \t\r\n")
	if verbEnd <= 0 {
		return false
	}
	switch upper[:verbEnd] {
	case "SELECT", "SHOW", "DESCRIBE", "DESC", "EXPLAIN":
	default:
		return false
	}
	// Reject stacked multi-statements (ignore a single trailing semicolon)
	trimmed := strings.TrimRight(upper, " \t\r\n;")
	if strings.Contains(trimmed, ";") {
		return false
	}
	// Reject row-locking, file writes, and non-deterministic SQL functions
	for _, bad := range []string{
		" FOR UPDATE", " LOCK IN SHARE MODE", " INTO OUTFILE", " INTO DUMPFILE",
		"RAND(", "RANDOM(", "UUID(", "NOW(", "CURRENT_TIMESTAMP", "SYSDATE(", "UNIX_TIMESTAMP(",
	} {
		if strings.Contains(trimmed, bad) {
			return false
		}
	}
	return true
}

func stripLeadingSQLComments(s string) string {
	for {
		s = strings.TrimLeft(s, " \t\r\n")
		if strings.HasPrefix(s, "--") {
			if nl := strings.IndexByte(s, '\n'); nl >= 0 {
				s = s[nl+1:]
				continue
			}
			return ""
		}
		if strings.HasPrefix(s, "/*") {
			if end := strings.Index(s[2:], "*/"); end >= 0 {
				s = s[2+end+2:]
				continue
			}
			return ""
		}
		return s
	}
}
