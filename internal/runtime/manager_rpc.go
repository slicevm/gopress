package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gopress/gopress/internal/auth"
	"github.com/gopress/gopress/internal/lifecycle"
	"github.com/gopress/gopress/internal/query"
	"github.com/gopress/gopress/internal/rest"
	"github.com/gopress/gopress/internal/security"
)

var profileRPC = os.Getenv("GOPRESS_PROFILE_RPC") == "1"

// basePayload builds a minimal hot-path RPC payload (always includes options when target is unknown).
func (m *SandboxManager) basePayload(op string) map[string]any {
	return m.basePayloadFor(nil, op)
}

// basePayloadFor omits the large wp_options JSON map when the target sandbox already has
// the latest options_ver cached in memory (cutting per-RPC payload from ~50KB to ~300 bytes!).
func (m *SandboxManager) basePayloadFor(inst *SliceInstance, op string) map[string]any {
	optsVer := m.engine.Options.Version()
	p := map[string]any{
		"op":             op,
		"rpc_url":        m.hostRPCURL,
		"site_url":       m.engine.Cfg.SiteURL,
		"home_url":       m.engine.Cfg.HomeURL,
		"options_ver":    optsVer,
		"routing_ver":    m.routingVer.Load(),
		"data_epoch":     m.engine.MemoVersionStamp(),
		"is_block_theme": m.engine.IsBlockTheme(),
	}
	if inst == nil || inst.lastOptionsVer.Load() != optsVer {
		p["options"] = m.engine.Options.Snapshot()
	}
	if ts := m.engine.ThemeSupports(); len(ts) > 0 {
		p["theme_supports"] = ts
	}
	return p
}

func markOptionsSynced(inst *SliceInstance, payload map[string]any) {
	if inst == nil {
		return
	}
	if v, ok := payload["options_ver"].(uint64); ok && v > 0 {
		inst.lastOptionsVer.Store(v)
	}
}

// resolveReplica picks the target replica from primary's SandboxPool (preserving per-req_id affinity)
// BEFORE building basePayloadFor so options_ver / routing_ver tracking stays accurate per replica!
func (m *SandboxManager) resolveReplica(ctx context.Context, primary *SliceInstance) *SliceInstance {
	if primary == nil || primary.pool == nil {
		return primary
	}
	reqID := ""
	if rc := lifecycle.RequestContextFrom(ctx); rc != nil {
		reqID = rc.ID
	}
	if picked := primary.pool.PickCtx(ctx, reqID); picked != nil {
		return picked
	}
	return primary
}

// attachRequestContext enriches a sandbox RPC payload with the live HTTP RequestContext
// (URL, headers, cookies, GET/POST params, user, WPQuery, and cross-sandbox correlation req_id).
func (m *SandboxManager) ensureAdmitSem() chan struct{} {
	m.activeReqMu.Lock()
	defer m.activeReqMu.Unlock()
	if m.admitSem == nil {
		capN := 4
		if raw := strings.TrimSpace(os.Getenv("GOPRESS_MAX_CONCURRENT_SSR")); raw != "" {
			if n, err := strconv.Atoi(raw); err == nil && n >= 1 && n <= 32 {
				capN = n
			}
		}
		m.admitSem = make(chan struct{}, capN)
	}
	return m.admitSem
}

func (m *SandboxManager) attachRequestContext(ctx context.Context, payload map[string]any) func() {
	rc := lifecycle.RequestContextFrom(ctx)
	if rc == nil {
		return func() {}
	}
	m.activeReqMu.Lock()
	if m.activeReqs == nil {
		m.activeReqs = make(map[string]*activeReqEntry)
	}
	ent := m.activeReqs[rc.ID]
	if ent != nil {
		// Re-entrant call for an already-admitted request (e.g., cross-sandbox Host RPC): never block!
		ent.refs++
		m.activeReqMu.Unlock()
	} else {
		m.activeReqMu.Unlock()
		sem := m.ensureAdmitSem()
		admitted := false
		select {
		case sem <- struct{}{}:
			admitted = true
		case <-ctx.Done():
		}
		m.activeReqMu.Lock()
		ent = m.activeReqs[rc.ID]
		if ent == nil {
			ent = &activeReqEntry{rc: rc, refs: 1, admitted: admitted}
			m.activeReqs[rc.ID] = ent
		} else {
			ent.refs++
			if admitted {
				<-sem
			}
		}
		m.activeReqMu.Unlock()
	}
	payload["req_id"] = rc.ID
	if rc.Method != "" {
		payload["method"] = rc.Method
	}
	if rc.URL != "" {
		payload["url"] = rc.URL
	}
	if rc.Headers != nil {
		payload["headers"] = rc.Headers
	}
	if rc.Cookies != nil {
		payload["cookies"] = rc.Cookies
	}
	if rc.GetParams != nil {
		payload["get"] = rc.GetParams
	}
	if rc.PostParams != nil {
		payload["post"] = rc.PostParams
	}
	if rc.RawBody != "" {
		payload["raw_body"] = rc.RawBody
	}
	if rc.User != nil {
		payload["user"] = rc.User
	}
	if rc.IsAjax {
		payload["is_ajax"] = true
	}
	if q := rc.Query(); q != nil {
		payload["query"] = q
	}
	if da := rc.DidActionsSnapshot(); len(da) > 0 {
		payload["did_actions"] = da
	}
	if ebc := rc.ExtraBodyClasses(); len(ebc) > 0 {
		payload["extra_body_classes"] = ebc
	}
	return func() {
		releasePermit := false
		m.activeReqMu.Lock()
		if e := m.activeReqs[rc.ID]; e != nil {
			e.refs--
			if e.refs <= 0 {
				delete(m.activeReqs, rc.ID)
				releasePermit = e.admitted
			}
		}
		sem := m.admitSem
		m.activeReqMu.Unlock()
		if releasePermit && sem != nil {
			<-sem
		}
	}
}

// handleHostRPC authenticates incoming synchronous RPC calls from isolated sandboxes, enforces
// per-module OCap guards, and handles cross-sandbox interop (shortcodes, remote fns, hooks).
func (m *SandboxManager) handleHostRPC(w http.ResponseWriter, r *http.Request) {
	gotTok := r.Header.Get("X-GoPress-Token")
	m.mu.RLock()
	caller := m.byToken[gotTok]
	m.mu.RUnlock()
	if caller == nil || !security.ConstantTimeEqual(gotTok, caller.token) {
		http.Error(w, `{"ok":false,"error":"unauthorized sandbox token"}`, http.StatusUnauthorized)
		return
	}

	var req lifecycle.HostCallRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&req); err != nil {
		http.Error(w, `{"ok":false,"error":"bad json"}`, http.StatusBadRequest)
		return
	}
	var profStart time.Time
	if profileRPC {
		profStart = time.Now()
		defer func() {
			extra := ""
			if req.Op == "load_lazy_module" {
				extra = " path=" + fmt.Sprint(req.Params["path"])
			} else if req.Op == "get_user_meta" || req.Op == "get_option" {
				extra = " key=" + fmt.Sprint(req.Params["key"], req.Params["name"])
			}
			log.Printf("[rpc-prof] mod=%s req=%s op=%s%s dur=%.2fms", caller.Manifest.Slug, req.ReqID, req.Op, extra, float64(time.Since(profStart).Microseconds())/1000.0)
		}()
	}

	// Re-attach the originating HTTP RequestContext so remote cross-sandbox hooks (e.g. wp_head)
	// see the exact live WP_Query, current post, URL, and user!
	reqCtx := r.Context()
	if req.ReqID != "" {
		m.activeReqMu.Lock()
		ent := m.activeReqs[req.ReqID]
		m.activeReqMu.Unlock()
		if ent != nil && ent.rc != nil {
			reqCtx = lifecycle.WithRequestContext(reqCtx, ent.rc)
		}
	}

	// Enforce per-module OCap Host RPC capability guards
	if req.Op == "wp_remote_request" {
		rawURL := fmt.Sprint(req.Params["url"])
		host := ""
		if u, err := url.Parse(rawURL); err == nil {
			host = strings.ToLower(u.Hostname())
		}
		allowed := false
		for _, pat := range caller.Manifest.OCap.AllowNet {
			p := strings.ToLower(strings.TrimSpace(pat))
			if p == "*" || (host != "" && (p == host || (strings.HasPrefix(p, "*.") && strings.HasSuffix(host, p[1:])))) {
				allowed = true
				break
			}
		}
		if !allowed {
			security.DefaultAudit().Record(security.AuditEvent{
				EventType:  "ocap_net",
				PluginSlug: caller.Manifest.Slug,
				Capability: "allow_net",
				Target:     rawURL,
				Action:     "blocked",
				Detail:     "host not in module allow_net allowlist",
			})
			writeJSON(w, lifecycle.HostCallResponse{OK: false, Error: "ocap denied: host not in allow_net allowlist"})
			return
		}
	}
	if req.Op == "wp_mail" && !caller.Manifest.OCap.AllowMail {
		security.DefaultAudit().Record(security.AuditEvent{
			EventType:  "ocap_mail",
			PluginSlug: caller.Manifest.Slug,
			Capability: "allow_mail",
			Target:     fmt.Sprint(req.Params["to"]),
			Action:     "blocked",
			Detail:     "module lacks allow_mail capability",
		})
		writeJSON(w, lifecycle.HostCallResponse{OK: false, Error: "ocap denied: module lacks allow_mail capability"})
		return
	}
	isDBWrite := req.Op == "update_option" || req.Op == "add_option" || req.Op == "delete_option" ||
		req.Op == "update_post_meta" || req.Op == "add_post_meta" || req.Op == "delete_post_meta" ||
		req.Op == "wpdb_insert" || req.Op == "wpdb_replace" || req.Op == "wpdb_update" || req.Op == "wpdb_delete" ||
		req.Op == "db_delta" || req.Op == "write_upload_file" || req.Op == "delete_upload_file" ||
		req.Op == "zip_extract" ||
		(req.Op == "zip_create" && fmt.Sprint(req.Params["path"]) != "" && fmt.Sprint(req.Params["path"]) != "<nil>") ||
		(req.Op == "gd_transform" && fmt.Sprint(req.Params["out_path"]) != "" && fmt.Sprint(req.Params["out_path"]) != "<nil>")
	if !isDBWrite && req.Op == "wpdb_query" && fmt.Sprint(req.Params["mode"]) == "exec" {
		up := strings.ToUpper(strings.TrimSpace(fmt.Sprint(req.Params["sql"])))
		if !strings.HasPrefix(up, "SELECT ") && !strings.HasPrefix(up, "SHOW ") && !strings.HasPrefix(up, "DESCRIBE ") && !strings.HasPrefix(up, "DESC ") && !strings.HasPrefix(up, "EXPLAIN ") {
			isDBWrite = true
		}
	}
	if isDBWrite && !caller.Manifest.OCap.AllowDBWrite {
		security.DefaultAudit().Record(security.AuditEvent{
			EventType:  "ocap_db_write",
			PluginSlug: caller.Manifest.Slug,
			Capability: "allow_db_write",
			Target:     req.Op,
			Action:     "blocked",
			Detail:     "module lacks allow_db_write capability",
		})
		writeJSON(w, lifecycle.HostCallResponse{OK: false, Error: "ocap denied: module lacks allow_db_write capability"})
		return
	}

	switch req.Op {
	case "get_bundle_descriptor":
		if caller.bootDesc == nil {
			writeJSON(w, lifecycle.HostCallResponse{OK: false, Error: "no bundle_descriptor for module"})
			return
		}
		respData := map[string]any{"bundle_descriptor": caller.bootDesc}
		if len(caller.bootInlineMods) > 0 {
			respData["inline_mods"] = caller.bootInlineMods
		}
		writeJSON(w, lifecycle.HostCallResponse{OK: true, Data: respData})
		return

	case "load_lazy_module":
		vfsPath := fmt.Sprint(req.Params["path"])
		if caller.lazyStore == nil || vfsPath == "" {
			writeJSON(w, lifecycle.HostCallResponse{OK: false, Error: "lazy module not found"})
			return
		}
		code, ok := caller.lazyStore.Get(vfsPath)
		if !ok {
			writeJSON(w, lifecycle.HostCallResponse{OK: false, Error: "lazy module not found"})
			return
		}
		m.recordHotLazyMod(caller.Manifest.Slug, vfsPath)
		respData := map[string]any{"code": code}
		if prefetch, _ := req.Params["prefetch"].(bool); prefetch {
			if extra := caller.lazyStore.DirSiblings(vfsPath, 192<<10, 20); len(extra) > 0 {
				respData["extra"] = extra
			}
		}
		writeJSON(w, lifecycle.HostCallResponse{OK: true, Data: respData})
		return

	case "get_routing_meta":
		m.mu.RLock()
		remoteFns := m.allRemoteFns
		remoteClasses := m.allRemoteClasses
		remoteShortcodes := m.allShortcodes
		m.mu.RUnlock()
		caller.mu.RLock()
		otherHooks := caller.otherHooks
		caller.mu.RUnlock()
		writeJSON(w, lifecycle.HostCallResponse{
			OK: true,
			Data: map[string]any{
				"options":           m.engine.Options.Snapshot(),
				"options_ver":       m.engine.Options.Version(),
				"routing_ver":       m.routingVer.Load(),
				"remote_fns":        remoteFns,
				"remote_classes":    remoteClasses,
				"remote_shortcodes": remoteShortcodes,
				"remote_hooks":      otherHooks,
				"theme_supports":    m.engine.ThemeSupports(),
			},
		})
		return

	case "invoke_remote_shortcode":
		tag := fmt.Sprint(req.Params["tag"])
		inner := ""
		if v, ok := req.Params["inner"]; ok && v != nil {
			inner = fmt.Sprint(v)
		}
		atts := map[string]string{}
		if rawAtts, ok := req.Params["atts"].(map[string]any); ok {
			for k, v := range rawAtts {
				atts[k] = fmt.Sprint(v)
			}
		}
		html, err := m.InvokeShortcode(reqCtx, tag, atts, inner)
		if err != nil {
			writeJSON(w, lifecycle.HostCallResponse{OK: false, Error: err.Error()})
			return
		}
		writeJSON(w, lifecycle.HostCallResponse{OK: true, Data: html})
		return

	case "invoke_remote_fn":
		fnName := strings.ToLower(fmt.Sprint(req.Params["fn"]))
		args, _ := req.Params["args"].([]any)
		var postID int64
		if f, ok := req.Params["post_id"].(float64); ok {
			postID = int64(f)
		}
		val, output, err := m.InvokeRemoteFn(reqCtx, fnName, args, postID)
		if err != nil {
			writeJSON(w, lifecycle.HostCallResponse{OK: false, Error: err.Error()})
			return
		}
		writeJSON(w, lifecycle.HostCallResponse{OK: true, Data: map[string]any{"value": val, "output": output}})
		return

	case "apply_remote_filters":
		tag := fmt.Sprint(req.Params["tag"])
		val := req.Params["value"]
		args, _ := req.Params["args"].([]any)
		outVal := m.applyRemoteFilters(reqCtx, tag, val, args, caller.Manifest.Slug)
		writeJSON(w, lifecycle.HostCallResponse{OK: true, Data: map[string]any{"value": outVal}})
		return

	case "do_remote_action":
		tag := fmt.Sprint(req.Params["tag"])
		args, _ := req.Params["args"].([]any)
		outHTML := m.doRemoteAction(reqCtx, tag, args, caller.Manifest.Slug)
		writeJSON(w, lifecycle.HostCallResponse{OK: true, Data: map[string]any{"output": outHTML}})
		return
	}

	writeJSON(w, m.engine.HandleHostCall(reqCtx, req))
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// InvokeRemoteFn routes a cross-sandbox PHP function call (e.g. get_field) to its warm owning plugin sandbox.
func (m *SandboxManager) InvokeRemoteFn(ctx context.Context, fnName string, args []any, postID int64) (any, string, error) {
	m.mu.RLock()
	target := m.fnOwner[strings.ToLower(fnName)]
	m.mu.RUnlock()
	if target == nil {
		return nil, "", fmt.Errorf("remote fn %q not found", fnName)
	}
	if rc := lifecycle.RequestContextFrom(ctx); rc != nil && rc.IsSandboxActive(target.Manifest.Slug) {
		return nil, "", nil
	}
	target = m.resolveReplica(ctx, target)
	payload := m.basePayloadFor(target, "invoke_fn")
	cleanup := m.attachRequestContext(ctx, payload)
	defer cleanup()
	payload["fn"] = fnName
	payload["args"] = args
	if postID > 0 {
		if _, hasQuery := payload["query"]; !hasQuery {
			if p, err := m.engine.Repo.GetPost(ctx, postID); err == nil && p != nil {
				payload["query"] = map[string]any{"Posts": []any{p}}
			}
		}
	}
	var out struct {
		OK     bool   `json:"ok"`
		Value  any    `json:"value"`
		Output string `json:"output"`
		Error  string `json:"error"`
		sandboxResponseMeta
	}
	if err := target.call(ctx, payload, &out); err != nil {
		return nil, "", err
	}
	markOptionsSynced(target, payload)
	applySandboxResponseMeta(ctx, out.sandboxResponseMeta, "")
	if !out.OK {
		return nil, "", fmt.Errorf("remote fn %s: %s", fnName, out.Error)
	}
	return out.Value, out.Output, nil
}

func (m *SandboxManager) applyRemoteFilters(ctx context.Context, tag string, val any, args []any, excludeSlug string) any {
	rc := lifecycle.RequestContextFrom(ctx)
	if tag == "the_content" && rc != nil {
		if q := rc.Query(); q != nil && q.IsSingular && len(q.Posts) == 1 {
			if pre, ok := rc.PreRenderedContent(q.Posts[0].ID); ok {
				if rawStr, isStr := val.(string); isStr && (rawStr == q.Posts[0].PostContent || rawStr == "") {
					return pre
				}
			}
		}
	}
	m.mu.RLock()
	routes := m.hooksByTag[tag]
	m.mu.RUnlock()
	cur := val
	for i := 0; i < len(routes); {
		if ctx.Err() != nil {
			break
		}
		hr := routes[i]
		if hr.moduleSlug == excludeSlug || rc.IsSandboxActive(hr.moduleSlug) {
			i++
			continue
		}
		// Coalesce consecutive routes in the same sandbox into one invoke_hook_batch RPC
		// while preserving exact WordPress priority ordering across sandboxes.
		j := i + 1
		for j < len(routes) && routes[j].moduleSlug == hr.moduleSlug {
			j++
		}
		if j-i == 1 {
			res, err := m.invokeHook(ctx, tag, hr.callbackID, false, cur, args)
			if err == nil && res != nil {
				cur = res
			}
		} else {
			cbIDs := make([]string, 0, j-i)
			for k := i; k < j; k++ {
				cbIDs = append(cbIDs, routes[k].callbackID)
			}
			m.mu.RLock()
			inst := m.hookByCB[hr.callbackID]
			m.mu.RUnlock()
			if inst != nil {
				inst = m.resolveReplica(ctx, inst)
				payload := m.basePayloadFor(inst, "invoke_hook_batch")
				cleanup := m.attachRequestContext(ctx, payload)
				payload["hook"] = tag
				payload["callback_ids"] = cbIDs
				payload["is_action"] = false
				payload["value"] = cur
				payload["args"] = args
				var out struct {
					OK     bool   `json:"ok"`
					Value  any    `json:"value"`
					Output string `json:"output"`
					sandboxResponseMeta
				}
				if err := inst.call(ctx, payload, &out); err == nil {
					markOptionsSynced(inst, payload)
					if out.OK && out.Value != nil {
						cur = out.Value
					}
				}
				cleanup()
				applySandboxResponseMeta(ctx, out.sandboxResponseMeta, out.Output)
			}
		}
		i = j
	}
	return cur
}

type sandboxEnqueuedAsset struct {
	Handle   string   `json:"handle"`
	Src      string   `json:"src"`
	Deps     []string `json:"deps"`
	Ver      string   `json:"ver"`
	Media    string   `json:"media"`
	InFooter bool     `json:"inFooter"`
}

type sandboxLocalizedScript struct {
	Handle     string `json:"handle"`
	ObjectName string `json:"objectName"`
	Data       any    `json:"data"`
}

type sandboxInlineScript struct {
	Before []string `json:"before"`
	After  []string `json:"after"`
}

type sandboxQueryOverride struct {
	Posts             []query.Post `json:"posts,omitempty"`
	HasPosts          bool         `json:"has_posts,omitempty"`
	IsPage            *bool        `json:"is_page,omitempty"`
	IsSingle          *bool        `json:"is_single,omitempty"`
	IsSingular        *bool        `json:"is_singular,omitempty"`
	IsArchive         *bool        `json:"is_archive,omitempty"`
	IsPostTypeArchive *bool        `json:"is_post_type_archive,omitempty"`
	Is404             *bool        `json:"is_404,omitempty"`
	IsHome            *bool        `json:"is_home,omitempty"`
}

type sandboxResponseMeta struct {
	Redirect         *lifecycle.RedirectInfo        `json:"redirect,omitempty"`
	Headers          map[string]string              `json:"headers,omitempty"`
	ResponseHeaders  []lifecycle.ResponseHeader     `json:"response_headers,omitempty"`
	StatusCode       int                            `json:"status_code,omitempty"`
	Exited           bool                           `json:"exited,omitempty"`
	EnqueuedStyles   []sandboxEnqueuedAsset         `json:"enqueued_styles,omitempty"`
	EnqueuedScripts  []sandboxEnqueuedAsset         `json:"enqueued_scripts,omitempty"`
	LocalizedScripts []sandboxLocalizedScript       `json:"localized_scripts,omitempty"`
	InlineStyles     map[string][]string            `json:"inline_styles,omitempty"`
	InlineScripts    map[string]sandboxInlineScript `json:"inline_scripts,omitempty"`
	Purity           map[string]any                 `json:"purity,omitempty"`
	QueryOverride    *sandboxQueryOverride          `json:"query_override,omitempty"`
	FragL0Hits       int64                          `json:"frag_l0_hits,omitempty"`
	FragL0Misses     int64                          `json:"frag_l0_misses,omitempty"`
	FragDirtySkips   int64                          `json:"frag_dirty_skips,omitempty"`
}

func (m *SandboxManager) recordFragL0Meta(meta sandboxResponseMeta) {
	if m != nil && m.engine != nil && m.engine.MemoCache != nil && (meta.FragL0Hits > 0 || meta.FragL0Misses > 0 || meta.FragDirtySkips > 0) {
		m.engine.MemoCache.RecordFragmentL0Stats(meta.FragL0Hits, meta.FragL0Misses, meta.FragDirtySkips)
	}
}

func applySandboxResponseMeta(ctx context.Context, meta sandboxResponseMeta, output string) {
	rc := lifecycle.RequestContextFrom(ctx)
	if rc == nil {
		return
	}
	if len(meta.Purity) > 0 {
		if ps := rc.CurrentPurityScope(); ps != nil {
			ps.MergeWorkerFlags(meta.Purity)
		}
	}
	if qo := meta.QueryOverride; qo != nil {
		if wpq := rc.Query(); wpq != nil {
			if qo.HasPosts {
				wpq.Posts = qo.Posts
				wpq.PostCount = len(qo.Posts)
				wpq.FoundPosts = len(qo.Posts)
			}
			if qo.IsPage != nil {
				wpq.IsPage = *qo.IsPage
			}
			if qo.IsSingle != nil {
				wpq.IsSingle = *qo.IsSingle
			}
			if qo.IsSingular != nil {
				wpq.IsSingular = *qo.IsSingular
			}
			if qo.IsArchive != nil {
				wpq.IsArchive = *qo.IsArchive
			}
			if qo.IsPostTypeArchive != nil {
				wpq.IsPostTypeArchive = *qo.IsPostTypeArchive
			}
			if qo.Is404 != nil {
				wpq.Is404 = *qo.Is404
			}
			if qo.IsHome != nil {
				wpq.IsHome = *qo.IsHome
			}
		}
	}
	if len(meta.Headers) > 0 {
		rc.AddResponseHeaderMap(meta.Headers)
	}
	if len(meta.ResponseHeaders) > 0 {
		rc.AddResponseHeaders(meta.ResponseHeaders)
	}
	if meta.StatusCode > 0 && meta.StatusCode != http.StatusOK {
		rc.SetStatusCode(meta.StatusCode)
	}
	if meta.Redirect != nil {
		rc.SetRedirect(meta.Redirect)
	}
	if rc.Assets != nil {
		for _, st := range meta.EnqueuedStyles {
			rc.Assets.EnqueueStyle(st.Handle, st.Src, st.Deps, st.Ver, st.Media)
		}
		for _, sc := range meta.EnqueuedScripts {
			rc.Assets.EnqueueScript(sc.Handle, sc.Src, sc.Deps, sc.Ver, sc.InFooter)
		}
		for _, loc := range meta.LocalizedScripts {
			rc.Assets.LocalizeScript(loc.Handle, loc.ObjectName, loc.Data)
		}
		for h, list := range meta.InlineStyles {
			for _, css := range list {
				rc.Assets.AddInlineStyle(h, css)
			}
		}
		for h, pair := range meta.InlineScripts {
			for _, code := range pair.Before {
				rc.Assets.AddInlineScript(h, code, "before")
			}
			for _, code := range pair.After {
				rc.Assets.AddInlineScript(h, code, "after")
			}
		}
	}
	if meta.Exited {
		rc.RecordEarlyExit(output)
	} else if rc.CaptureOutput && output != "" {
		rc.AppendOutput(output)
	}
}

func isGoCoreOrchestratedLifecycleHook(tag string) bool {
	switch tag {
	case "plugins_loaded", "after_setup_theme", "init", "wp_loaded", "wp", "template_redirect", "wp_enqueue_scripts", "shutdown", "admin_init", "admin_menu":
		return true
	default:
		return false
	}
}

func (m *SandboxManager) doRemoteAction(ctx context.Context, tag string, args []any, excludeSlug string) string {
	rc := lifecycle.RequestContextFrom(ctx)
	// Go Core orchestrates top-level WordPress lifecycle hooks across all sandboxes in canonical priority
	// order. Never re-fan-out those hooks across sandboxes from inside a single sandbox once Go Core has
	// already dispatched (or is dispatching) them for this request.
	if rc != nil && isGoCoreOrchestratedLifecycleHook(tag) && rc.DidActionsSnapshot()[tag] > 0 {
		return ""
	}
	m.mu.RLock()
	routes := m.hooksByTag[tag]
	m.mu.RUnlock()
	var buf strings.Builder
	for i := 0; i < len(routes); {
		if ctx.Err() != nil {
			break
		}
		hr := routes[i]
		if hr.moduleSlug == excludeSlug || rc.IsSandboxActive(hr.moduleSlug) {
			i++
			continue
		}
		// Coalesce consecutive callbacks targeting the same sandbox into 1 invoke_hook_batch RPC
		// (cuts wp_head / wp_footer / WooCommerce template hook roundtrips by 5x-10x with exact WP priority order).
		j := i + 1
		for j < len(routes) && routes[j].moduleSlug == hr.moduleSlug {
			j++
		}
		m.mu.RLock()
		inst := m.hookByCB[hr.callbackID]
		m.mu.RUnlock()
		if inst == nil {
			i = j
			continue
		}
		inst = m.resolveReplica(ctx, inst)
		op := "invoke_hook"
		if j-i > 1 {
			op = "invoke_hook_batch"
		}
		payload := m.basePayloadFor(inst, op)
		cleanup := m.attachRequestContext(ctx, payload)
		payload["hook"] = tag
		if j-i > 1 {
			cbIDs := make([]string, 0, j-i)
			for k := i; k < j; k++ {
				cbIDs = append(cbIDs, routes[k].callbackID)
			}
			payload["callback_ids"] = cbIDs
		} else {
			payload["callback_id"] = hr.callbackID
		}
		payload["is_action"] = true
		payload["value"] = nil
		payload["args"] = args
		var out struct {
			OK     bool   `json:"ok"`
			Output string `json:"output"`
			sandboxResponseMeta
		}
		if err := inst.call(ctx, payload, &out); err != nil {
			log.Printf("[gopress:sandbox] doRemoteAction(%s -> %s:%s) err: %v", tag, hr.moduleSlug, hr.callbackID, err)
		} else {
			markOptionsSynced(inst, payload)
		}
		cleanup()
		applySandboxResponseMeta(ctx, out.sandboxResponseMeta, out.Output)
		if out.OK && out.Output != "" {
			buf.WriteString(out.Output)
		}
		i = j
	}
	return buf.String()
}

// --- lifecycle.RuntimeBridge Implementation ---

func (m *SandboxManager) InvokeHook(ctx context.Context, hookName, callbackID string, value any, args []any) (any, error) {
	return m.invokeHook(ctx, hookName, callbackID, value == nil, value, args)
}

func (m *SandboxManager) invokeHook(ctx context.Context, hookName, callbackID string, isAction bool, value any, args []any) (any, error) {
	if ctx.Err() != nil {
		return value, ctx.Err()
	}
	m.mu.RLock()
	batch, isBatch := m.hookBatchByCB[callbackID]
	inst := m.hookByCB[callbackID]
	m.mu.RUnlock()
	if isBatch {
		inst = batch.inst
	}
	if inst == nil {
		return value, nil
	}
	if rc := lifecycle.RequestContextFrom(ctx); rc != nil && inst.Manifest != nil && rc.IsSandboxActive(inst.Manifest.Slug) {
		return value, nil
	}
	inst = m.resolveReplica(ctx, inst)
	op := "invoke_hook"
	if isBatch {
		op = "invoke_hook_batch"
	}
	payload := m.basePayloadFor(inst, op)
	cleanup := m.attachRequestContext(ctx, payload)
	defer cleanup()
	payload["hook"] = hookName
	if isBatch {
		payload["callback_ids"] = batch.callbackIDs
		if batch.hasDynRange {
			payload["dyn_min_priority"] = batch.dynMinPrio
			payload["dyn_max_priority"] = batch.dynMaxPrio
		}
	} else {
		payload["callback_id"] = callbackID
	}
	payload["is_action"] = isAction
	payload["value"] = value
	payload["args"] = args
	var preQuery *query.WPQuery
	if hookName == "pre_get_posts" || hookName == "parse_query" {
		if q, ok := value.(*query.WPQuery); ok && q != nil {
			preQuery = q
			payload["query"] = q
			payload["is_action"] = true
		} else if len(args) > 0 {
			if q, ok := args[0].(*query.WPQuery); ok && q != nil {
				preQuery = q
				payload["query"] = q
				payload["is_action"] = true
			}
		}
	}
	var out struct {
		OK        bool           `json:"ok"`
		Value     any            `json:"value"`
		Output    string         `json:"output"`
		Error     string         `json:"error"`
		Prof      []string       `json:"prof,omitempty"`
		QueryVars map[string]any `json:"query_vars,omitempty"`
		sandboxResponseMeta
	}
	if err := inst.call(ctx, payload, &out); err != nil {
		log.Printf("[gopress:sandbox] InvokeHook(%s, %s) FAILED: %v", hookName, callbackID, err)
		return value, err
	}
	if preQuery != nil && len(out.QueryVars) > 0 {
		if preQuery.QueryVars == nil {
			preQuery.QueryVars = make(map[string]any, len(out.QueryVars))
		}
		for k, v := range out.QueryVars {
			preQuery.QueryVars[k] = v
		}
		if ppp, ok := out.QueryVars["posts_per_page"]; ok {
			var n int
			_, _ = fmt.Sscan(fmt.Sprint(ppp), &n)
			if n > 0 || n == -1 {
				preQuery.Args.PostsPerPage = n
			}
		}
		if ord, ok := out.QueryVars["order"].(string); ok && ord != "" {
			preQuery.Args.Order = ord
		}
		if ob, ok := out.QueryVars["orderby"].(string); ok && ob != "" {
			preQuery.Args.OrderBy = ob
		}
	}
	if len(out.Prof) > 0 {
		if profileRPC {
			log.Printf("[hook-prof] %s %s: %s", inst.Manifest.Slug, callbackID, strings.Join(out.Prof, " | "))
		} else {
			for _, p := range out.Prof {
				if strings.HasPrefix(p, "ERR:") {
					log.Printf("[gopress:sandbox] %s %s %s", inst.Manifest.Slug, callbackID, p)
				}
			}
		}
	}
	markOptionsSynced(inst, payload)
	m.recordFragL0Meta(out.sandboxResponseMeta)
	applySandboxResponseMeta(ctx, out.sandboxResponseMeta, out.Output)
	if !out.OK {
		if profileRPC {
			log.Printf("[gopress:sandbox] InvokeHook(%s, %s) not ok: %s", hookName, callbackID, out.Error)
		}
		return value, fmt.Errorf("sandbox hook %s: %s", hookName, out.Error)
	}
	return out.Value, nil
}

func (m *SandboxManager) RenderTemplate(ctx context.Context, req lifecycle.TemplateExecRequest) (string, error) {
	m.mu.RLock()
	slug := req.ThemeSlug
	if slug == "" {
		slug = m.activeTheme
	}
	var inst *SliceInstance
	// Canonical WordPress template_include support: when a plugin filter returns a PHP template inside
	// plugins/<plugSlug>/... (e.g. WooCommerce archive-product.php), execute it inside the owning plugin sandbox
	// while preserving theme_slug so get_header()/get_footer() delegate cleanly back to the active theme sandbox.
	normRel := strings.ReplaceAll(req.TemplateRel, `\`, "/")
	if strings.HasPrefix(normRel, "plugins/") {
		rest := strings.TrimPrefix(normRel, "plugins/")
		if slash := strings.IndexByte(rest, '/'); slash > 0 {
			plugSlug := rest[:slash]
			inst = m.bySlug[plugSlug]
			if inst == nil {
				inst = m.instances["plugin:"+plugSlug]
			}
		}
	}
	if inst == nil {
		inst = m.instances["theme:"+slug]
	}
	if inst == nil {
		inst = m.instances["theme:"+m.activeTheme]
	}
	remoteFns := m.allRemoteFns
	remoteClasses := m.allRemoteClasses
	remoteShortcodes := m.allShortcodes
	m.mu.RUnlock()

	if inst == nil {
		return "", fmt.Errorf("no warm theme sandbox for %q", slug)
	}
	inst = m.resolveReplica(ctx, inst)

	curRoutingVer := m.routingVer.Load()
	payload := m.basePayloadFor(inst, "render_template")
	cleanup := m.attachRequestContext(ctx, payload)
	defer cleanup()
	payload["template_rel"] = normRel
	payload["theme_slug"] = slug
	payload["method"] = req.Method
	payload["url"] = req.URL
	payload["query"] = req.Query
	payload["user"] = req.User
	if req.Options != nil && inst.lastOptionsVer.Load() != m.engine.Options.Version() {
		payload["options"] = req.Options
	}
	payload["get"] = req.GetParams
	payload["post"] = req.PostParams
	if inst.lastRoutingVer.Load() != curRoutingVer {
		inst.mu.RLock()
		otherHooks := inst.otherHooks
		inst.mu.RUnlock()
		payload["remote_fns"] = remoteFns
		payload["remote_classes"] = remoteClasses
		payload["remote_shortcodes"] = remoteShortcodes
		payload["remote_hooks"] = otherHooks
	}

	var out struct {
		OK    bool   `json:"ok"`
		HTML  string `json:"html"`
		Error string `json:"error"`
		Stack string `json:"stack"`
		sandboxResponseMeta
	}
	if err := inst.call(ctx, payload, &out); err != nil {
		return "", err
	}
	markOptionsSynced(inst, payload)
	inst.lastRoutingVer.Store(curRoutingVer)
	m.recordFragL0Meta(out.sandboxResponseMeta)
	applySandboxResponseMeta(ctx, out.sandboxResponseMeta, "")
	if !out.OK {
		return "", fmt.Errorf("sandbox %s (%s): %s\n%s", inst.Manifest.Slug, req.TemplateRel, out.Error, out.Stack)
	}
	return out.HTML, nil
}

// RenderThemePart delegates get_header()/get_footer()/get_sidebar() from a plugin template sandbox
// into the active theme's warm sandbox so plugin templates render the active theme's chrome seamlessly.
func (m *SandboxManager) RenderThemePart(ctx context.Context, kind, name string) (string, error) {
	m.mu.RLock()
	slug := m.activeTheme
	inst := m.instances["theme:"+slug]
	remoteFns := m.allRemoteFns
	remoteClasses := m.allRemoteClasses
	remoteShortcodes := m.allShortcodes
	m.mu.RUnlock()
	if inst == nil {
		return "", nil
	}
	if rc := lifecycle.RequestContextFrom(ctx); rc != nil && rc.IsSandboxActive(inst.Manifest.Slug) {
		return "", nil
	}
	inst = m.resolveReplica(ctx, inst)
	curRoutingVer := m.routingVer.Load()
	payload := m.basePayloadFor(inst, "render_theme_part")
	cleanup := m.attachRequestContext(ctx, payload)
	defer cleanup()
	payload["kind"] = kind
	payload["name"] = name
	payload["theme_slug"] = slug
	if inst.lastRoutingVer.Load() != curRoutingVer {
		inst.mu.RLock()
		otherHooks := inst.otherHooks
		inst.mu.RUnlock()
		payload["remote_fns"] = remoteFns
		payload["remote_classes"] = remoteClasses
		payload["remote_shortcodes"] = remoteShortcodes
		payload["remote_hooks"] = otherHooks
	}
	var out struct {
		OK    bool   `json:"ok"`
		HTML  string `json:"html"`
		Error string `json:"error"`
		sandboxResponseMeta
	}
	if err := inst.call(ctx, payload, &out); err != nil {
		return "", err
	}
	markOptionsSynced(inst, payload)
	inst.lastRoutingVer.Store(curRoutingVer)
	applySandboxResponseMeta(ctx, out.sandboxResponseMeta, "")
	if !out.OK {
		return "", fmt.Errorf("theme part %s(%s): %s", kind, name, out.Error)
	}
	return out.HTML, nil
}

func (m *SandboxManager) InvokeShortcode(ctx context.Context, tag string, atts map[string]string, inner string) (string, error) {
	m.mu.RLock()
	inst := m.shortcodeOwner[tag]
	remoteClasses := m.allRemoteClasses
	m.mu.RUnlock()
	if inst == nil {
		return "", nil
	}
	inst = m.resolveReplica(ctx, inst)

	curRoutingVer := m.routingVer.Load()
	payload := m.basePayloadFor(inst, "invoke_shortcode")
	cleanup := m.attachRequestContext(ctx, payload)
	defer cleanup()
	payload["tag"] = tag
	payload["atts"] = atts
	payload["inner"] = inner
	if inst.lastRoutingVer.Load() != curRoutingVer {
		inst.mu.RLock()
		otherHooks := inst.otherHooks
		inst.mu.RUnlock()
		payload["remote_classes"] = remoteClasses
		payload["remote_hooks"] = otherHooks
	}

	var out struct {
		OK    bool   `json:"ok"`
		HTML  string `json:"html"`
		Error string `json:"error"`
		sandboxResponseMeta
	}
	if err := inst.call(ctx, payload, &out); err != nil {
		return "", err
	}
	markOptionsSynced(inst, payload)
	inst.lastRoutingVer.Store(curRoutingVer)
	m.recordFragL0Meta(out.sandboxResponseMeta)
	applySandboxResponseMeta(ctx, out.sandboxResponseMeta, "")
	if !out.OK {
		log.Printf("[gopress:sandbox] InvokeShortcode(%s, %s) FAILED: %s", inst.Manifest.Slug, tag, out.Error)
		return "", fmt.Errorf("shortcode[%s] %s: %s", inst.Manifest.Slug, tag, out.Error)
	}
	return out.HTML, nil
}

func (m *SandboxManager) InvokeREST(ctx context.Context, callbackID string, req *rest.Request) (*rest.Response, error) {
	m.mu.RLock()
	primary := m.restOwner[callbackID]
	m.mu.RUnlock()
	if primary == nil {
		return &rest.Response{Status: 404, Data: map[string]any{"error": "sandbox rest handler not active"}}, nil
	}
	inst := m.resolveReplica(ctx, primary)
	payload := m.basePayloadFor(inst, "invoke_rest")
	cleanup := m.attachRequestContext(ctx, payload)
	defer cleanup()
	if req != nil && req.User != nil {
		payload["user"] = req.User
	}
	payload["callback_id"] = callbackID
	payload["request"] = req

	var out struct {
		OK     bool              `json:"ok"`
		Status int               `json:"status"`
		Data   any               `json:"data"`
		Error  string            `json:"error"`
		sandboxResponseMeta
	}
	if err := inst.call(ctx, payload, &out); err != nil {
		return nil, err
	}
	markOptionsSynced(inst, payload)
	m.recordFragL0Meta(out.sandboxResponseMeta)
	applySandboxResponseMeta(ctx, out.sandboxResponseMeta, "")
	if !out.OK {
		return &rest.Response{Status: 500, Data: map[string]any{"error": out.Error}}, nil
	}
	st := out.Status
	if st == 0 {
		st = 200
	}
	respHdrs := make(map[string]string)
	var cookies []string
	for k, v := range out.Headers {
		respHdrs[k] = v
	}
	for _, h := range out.ResponseHeaders {
		if strings.EqualFold(h.Name, "Set-Cookie") {
			cookies = append(cookies, h.Value)
		} else {
			respHdrs[h.Name] = h.Value
		}
	}
	return &rest.Response{Status: st, Headers: respHdrs, Cookies: cookies, Data: out.Data}, nil
}

// InvokeAdminNotices fans out admin_notices across all warm plugin sandboxes in parallel.
func (m *SandboxManager) InvokeAdminNotices(ctx context.Context) (string, error) {
	m.mu.RLock()
	var plugins []*SliceInstance
	for _, inst := range m.instances {
		if inst.Manifest.Kind == "plugin" {
			plugins = append(plugins, inst)
		}
	}
	m.mu.RUnlock()
	sort.Slice(plugins, func(i, j int) bool { return plugins[i].Manifest.Slug < plugins[j].Manifest.Slug })

	results := make([]string, len(plugins))
	var wg sync.WaitGroup
	for i, inst := range plugins {
		idx := i
		target := inst
		wg.Add(1)
		go func() {
			defer wg.Done()
			payload := m.basePayloadFor(target, "invoke_admin_notices")
			payload["is_admin"] = true
			var out struct {
				OK   bool   `json:"ok"`
				HTML string `json:"html"`
			}
			if err := target.call(ctx, payload, &out); err == nil {
				markOptionsSynced(target, payload)
			}
			if out.OK {
				results[idx] = out.HTML
			}
		}()
	}
	wg.Wait()
	return strings.Join(results, "\n"), nil
}

// DiscoverAdminMenus dynamically discovers all WordPress admin menus & submenus registered
// across all warm plugin sandboxes via add_menu_page / add_submenu_page / add_*_page.
// Results are cached per routingVer so repeat /wp-admin/ visits incur zero sandbox RPCs,
// and are automatically refreshed whenever plugins are activated, deactivated, or uploaded.
func (m *SandboxManager) DiscoverAdminMenus(ctx context.Context, user *auth.User) ([]lifecycle.AdminMenuItem, error) {
	curVer := m.routingVer.Load()
	m.mu.RLock()
	if curVer > 0 && m.adminMenuCacheVer == curVer && m.adminMenuCache != nil {
		out := make([]lifecycle.AdminMenuItem, len(m.adminMenuCache))
		copy(out, m.adminMenuCache)
		m.mu.RUnlock()
		return out, nil
	}
	var plugins []*SliceInstance
	for _, inst := range m.instances {
		if inst.Manifest.Kind == "plugin" {
			plugins = append(plugins, inst)
		}
	}
	m.mu.RUnlock()
	sort.Slice(plugins, func(i, j int) bool { return plugins[i].Manifest.Slug < plugins[j].Manifest.Slug })

	type pluginResult struct {
		inst  *SliceInstance
		items []lifecycle.AdminMenuItem
	}
	results := make([]pluginResult, len(plugins))
	var wg sync.WaitGroup
	for i, inst := range plugins {
		idx := i
		target := inst
		wg.Add(1)
		go func() {
			defer wg.Done()
			payload := m.basePayloadFor(target, "discover_admin_menus")
			payload["is_admin"] = true
			if user != nil {
				payload["user"] = user
			}
			var out struct {
				OK         bool                      `json:"ok"`
				AdminMenus []lifecycle.AdminMenuItem `json:"admin_menus"`
			}
			if err := target.call(ctx, payload, &out); err == nil {
				markOptionsSynced(target, payload)
			}
			if out.OK && len(out.AdminMenus) > 0 {
				for j := range out.AdminMenus {
					out.AdminMenus[j].ModuleSlug = target.Manifest.Slug
					out.AdminMenus[j].ModuleName = target.Manifest.Name
				}
				results[idx] = pluginResult{inst: target, items: out.AdminMenus}
			}
		}()
	}
	wg.Wait()

	ownerMap := make(map[string]*SliceInstance)
	seen := make(map[string]int)
	var flat []lifecycle.AdminMenuItem
	for _, res := range results {
		for _, item := range res.items {
			if item.Slug == "" {
				continue
			}
			if item.HasCallback || ownerMap[item.Slug] == nil {
				ownerMap[item.Slug] = res.inst
			}
			dedupKey := item.ParentSlug + "\x00" + item.Slug
			if prevIdx, exists := seen[dedupKey]; exists {
				if item.HasCallback && !flat[prevIdx].HasCallback {
					flat[prevIdx] = item
				}
				continue
			}
			seen[dedupKey] = len(flat)
			flat = append(flat, item)
		}
	}

	sort.SliceStable(flat, func(i, j int) bool {
		if flat[i].ParentSlug == "" && flat[j].ParentSlug != "" {
			return true
		}
		if flat[i].ParentSlug != "" && flat[j].ParentSlug == "" {
			return false
		}
		if flat[i].Position != flat[j].Position {
			return flat[i].Position < flat[j].Position
		}
		return strings.ToLower(flat[i].MenuTitle) < strings.ToLower(flat[j].MenuTitle)
	})

	m.mu.Lock()
	m.adminMenuOwner = ownerMap
	m.adminMenuCache = make([]lifecycle.AdminMenuItem, len(flat))
	copy(m.adminMenuCache, flat)
	m.adminMenuCacheVer = curVer
	m.mu.Unlock()

	return flat, nil
}

// RenderAdminPage executes a plugin's registered admin page callback with full WordPress
// admin lifecycle (init -> admin_menu -> admin_init -> load-{hook} -> admin_enqueue_scripts ->
// admin_head -> admin_notices -> callback -> admin_footer -> shutdown) and full HTTP request context.
func (m *SandboxManager) RenderAdminPage(ctx context.Context, req lifecycle.AdminPageRequest) (*lifecycle.AdminPageResult, error) {
	if req.PageSlug == "" {
		return &lifecycle.AdminPageResult{Found: false}, nil
	}
	if req.PageNow == "" {
		req.PageNow = "admin.php"
	}
	if req.Method == "" {
		req.Method = http.MethodGet
	}

	// Plan 04 Layer 1C: purity-tracked memoization for plugin admin screens & builder shells
	// (stamps fresh user-bound nonces on every HIT and refreshes advisory _edit_lock in Go).
	memoKey := ""
	var sfFinish func([]byte, bool)
	if m.engine != nil {
		if cached, key, ok := m.engine.LookupCachedAdminPage(ctx, req); ok {
			cached.MemoStatus = "HIT"
			return cached, nil
		} else if key != "" {
			memoKey = key
			leader, wait, finish := m.engine.MemoCache.SingleFlight(memoKey)
			if !leader {
				if raw, ok := wait(); ok {
					if hydrated, okH := m.engine.HydrateCachedAdminPage(ctx, raw, req); okH {
						hydrated.MemoStatus = "HIT"
						return hydrated, nil
					}
				}
				memoKey = ""
			} else {
				sfFinish = finish
			}
		}
	}
	var publishedBytes []byte
	publishedOK := false
	if sfFinish != nil {
		defer func() { sfFinish(publishedBytes, publishedOK) }()
	}

	// Ensure a RequestContext + PurityScope are bound on ctx so every Host RPC (update_option,
	// update_post_meta, wp_create_nonce, etc.) invoked by the plugin admin screen is tracked!
	rc := lifecycle.RequestContextFrom(ctx)
	if rc == nil {
		rc = lifecycle.NewRequestContext(req.Method, req.URL)
		rc.User = req.User
		rc.Headers = req.Headers
		rc.Cookies = req.Cookies
		rc.GetParams = req.GetParams
		rc.PostParams = req.PostParams
		rc.RawBody = req.RawBody
		ctx = lifecycle.WithRequestContext(ctx, rc)
	}
	ps := rc.PushPurityScope()
	popped := false
	defer func() {
		if !popped {
			rc.PopPurityScope()
		}
	}()

	// Ensure menu owner map is populated (fast cached lookup after first visit)
	m.mu.RLock()
	owner := m.adminMenuOwner[req.PageSlug]
	hasCache := m.adminMenuCacheVer == m.routingVer.Load() && m.adminMenuCacheVer > 0
	m.mu.RUnlock()
	if owner == nil && !hasCache {
		_, _ = m.DiscoverAdminMenus(ctx, req.User)
		m.mu.RLock()
		owner = m.adminMenuOwner[req.PageSlug]
		m.mu.RUnlock()
	}

	callOne := func(primary *SliceInstance) (*lifecycle.AdminPageResult, error) {
		inst := m.resolveReplica(ctx, primary)
		payload := m.basePayloadFor(inst, "invoke_admin_page")
		cleanup := m.attachRequestContext(ctx, payload)
		defer cleanup()
		payload["is_admin"] = true
		payload["page_slug"] = req.PageSlug
		payload["pagenow"] = req.PageNow
		payload["method"] = req.Method
		payload["url"] = req.URL
		if req.User != nil {
			payload["user"] = req.User
		}
		if req.GetParams != nil {
			payload["get"] = req.GetParams
		}
		if req.PostParams != nil {
			payload["post"] = req.PostParams
		}
		if req.Cookies != nil {
			payload["cookies"] = req.Cookies
		}
		if req.Headers != nil {
			payload["headers"] = req.Headers
		}
		if req.RawBody != "" {
			payload["raw_body"] = req.RawBody
		}
		var out struct {
			OK             bool           `json:"ok"`
			Error          string         `json:"error"`
			Purity         map[string]any `json:"purity,omitempty"`
			FragL0Hits     int64          `json:"frag_l0_hits,omitempty"`
			FragL0Misses   int64          `json:"frag_l0_misses,omitempty"`
			FragDirtySkips int64          `json:"frag_dirty_skips,omitempty"`
			lifecycle.AdminPageResult
		}
		if err := inst.call(ctx, payload, &out); err != nil {
			return nil, err
		}
		markOptionsSynced(inst, payload)
		if len(out.Purity) > 0 && ps != nil {
			ps.MergeWorkerFlags(out.Purity)
		}
		m.recordFragL0Meta(sandboxResponseMeta{
			FragL0Hits:     out.FragL0Hits,
			FragL0Misses:   out.FragL0Misses,
			FragDirtySkips: out.FragDirtySkips,
		})
		if !out.OK {
			return nil, fmt.Errorf("admin_page[%s] %s: %s", inst.Manifest.Slug, req.PageSlug, out.Error)
		}
		res := out.AdminPageResult
		res.ModuleSlug = inst.Manifest.Slug
		return &res, nil
	}

	finalizeAdminMemo := func(res *lifecycle.AdminPageResult) *lifecycle.AdminPageResult {
		if !popped {
			ps = rc.PopPurityScope()
			popped = true
		}
		if m.engine != nil && memoKey != "" && res != nil {
			if blob, stored := m.engine.StoreCachedAdminPage(memoKey, res, ps); stored {
				publishedBytes = blob
				publishedOK = true
				res.MemoStatus = "MISS"
			} else if ps != nil && !ps.IsPureExceptNonces() {
				res.MemoStatus = "IMPURE:" + ps.Reason().String()
			} else {
				res.MemoStatus = "BYPASS"
			}
		} else if res != nil {
			res.MemoStatus = "BYPASS"
		}
		return res
	}

	if owner != nil {
		res, err := callOne(owner)
		if err != nil {
			return nil, err
		}
		if res.Found || res.Redirect != nil || strings.TrimSpace(res.HTML) != "" {
			return finalizeAdminMemo(res), nil
		}
	}

	// Fallback scan for dynamically registered hidden pages (e.g. parent=null or sub-pages)
	m.mu.RLock()
	var plugins []*SliceInstance
	for _, inst := range m.instances {
		if inst.Manifest.Kind == "plugin" && inst != owner {
			plugins = append(plugins, inst)
		}
	}
	m.mu.RUnlock()
	sort.Slice(plugins, func(i, j int) bool { return plugins[i].Manifest.Slug < plugins[j].Manifest.Slug })

	for _, inst := range plugins {
		res, err := callOne(inst)
		if err != nil {
			log.Printf("[gopress] RenderAdminPage(%s -> %s) err: %v", req.PageSlug, inst.Manifest.Slug, err)
			continue
		}
		if res.Found || res.Redirect != nil || strings.TrimSpace(res.HTML) != "" {
			m.mu.Lock()
			m.adminMenuOwner[req.PageSlug] = inst
			m.mu.Unlock()
			return finalizeAdminMemo(res), nil
		}
	}
	return &lifecycle.AdminPageResult{Found: false}, nil
}

func (m *SandboxManager) InvokeAdminPage(ctx context.Context, pageSlug string) (string, error) {
	res, err := m.RenderAdminPage(ctx, lifecycle.AdminPageRequest{
		PageSlug: pageSlug,
		PageNow:  "admin.php",
		Method:   http.MethodGet,
		URL:      "/wp-admin/admin.php?page=" + pageSlug,
		GetParams: map[string]string{
			"page": pageSlug,
		},
	})
	if err != nil || res == nil {
		return "", err
	}
	return res.HTML, nil
}

// InvokeCronHook runs a due WP-Cron hook inside all warm plugin sandboxes with DOING_CRON=true.
func (m *SandboxManager) InvokeCronHook(ctx context.Context, hookName string, args ...any) error {
	// Never preempt an active user HTTP request's warm isolate state with a background WP-Cron tick;
	// defer cleanly to the next idle tick when no dynamic HTTP requests are in flight.
	if m.engine != nil && m.engine.InFlightRequests() > 0 {
		return nil
	}
	m.mu.RLock()
	var targets []*SliceInstance
	seen := map[string]bool{}
	for _, hr := range m.hooksByTag[hookName] {
		if inst := m.bySlug[hr.moduleSlug]; inst != nil && inst.Manifest.Kind == "plugin" && !seen[inst.Manifest.Slug] {
			seen[inst.Manifest.Slug] = true
			targets = append(targets, inst)
		}
	}
	if len(targets) == 0 {
		for _, inst := range m.instances {
			if inst.Manifest.Kind == "plugin" {
				targets = append(targets, inst)
			}
		}
	}
	m.mu.RUnlock()

	var firstErr error
	for _, inst := range targets {
		rc := lifecycle.NewRequestContext("CRON", "/wp-cron.php")
		cronCtx := lifecycle.WithRequestContext(ctx, rc)
		payload := m.basePayloadFor(inst, "invoke_cron")
		cleanup := m.attachRequestContext(cronCtx, payload)
		payload["is_cron"] = true
		payload["hook"] = hookName
		payload["args"] = args
		var out struct {
			OK    bool   `json:"ok"`
			Error string `json:"error"`
		}
		err := inst.call(cronCtx, payload, &out)
		cleanup()
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		markOptionsSynced(inst, payload)
		if !out.OK && firstErr == nil {
			firstErr = fmt.Errorf("cron[%s] %s: %s", inst.Manifest.Slug, hookName, out.Error)
		}
	}
	return firstErr
}

// ApplyAdminFilter applies a WordPress admin-context filter (e.g. `heartbeat_received`,
// `wp_refresh_nonces`) sequentially across active plugin sandboxes inside their isolated
// WP_ADMIN VM contexts without disturbing frontend render state.
func (m *SandboxManager) ApplyAdminFilter(ctx context.Context, tag string, val any, args []any) (any, error) {
	curVer := m.routingVer.Load()
	m.mu.RLock()
	var plugins []*SliceInstance
	for _, inst := range m.instances {
		if inst.Manifest.Kind != "plugin" {
			continue
		}
		if curVer > 0 && m.adminFilterSkipVer == curVer && m.adminFilterSkip[inst.Manifest.Slug+"\x00"+tag] {
			continue
		}
		plugins = append(plugins, inst)
	}
	m.mu.RUnlock()
	sort.Slice(plugins, func(i, j int) bool { return plugins[i].Manifest.Slug < plugins[j].Manifest.Slug })

	cur := val
	for _, primary := range plugins {
		inst := m.resolveReplica(ctx, primary)
		payload := m.basePayloadFor(inst, "apply_admin_filter")
		cleanup := m.attachRequestContext(ctx, payload)
		payload["is_admin"] = true
		payload["is_ajax"] = true
		payload["hook"] = tag
		payload["value"] = cur
		payload["args"] = args
		var out struct {
			OK      bool `json:"ok"`
			Skipped bool `json:"skipped"`
			Value   any  `json:"value"`
			sandboxResponseMeta
		}
		err := inst.call(ctx, payload, &out)
		cleanup()
		if err != nil {
			continue
		}
		markOptionsSynced(inst, payload)
		applySandboxResponseMeta(ctx, out.sandboxResponseMeta, "")
		if out.OK && out.Skipped && curVer > 0 {
			m.mu.Lock()
			if m.adminFilterSkipVer != curVer {
				m.adminFilterSkip = make(map[string]bool)
				m.adminFilterSkipVer = curVer
			}
			m.adminFilterSkip[primary.Manifest.Slug+"\x00"+tag] = true
			m.mu.Unlock()
			continue
		}
		if out.OK && out.Value != nil {
			cur = out.Value
		}
	}
	return cur, nil
}
