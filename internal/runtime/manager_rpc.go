package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gopress/gopress/internal/lifecycle"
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
		"op":          op,
		"rpc_url":     m.hostRPCURL,
		"site_url":    m.engine.Cfg.SiteURL,
		"home_url":    m.engine.Cfg.HomeURL,
		"options_ver": optsVer,
		"routing_ver": m.routingVer.Load(),
	}
	if inst == nil || inst.lastOptionsVer.Load() != optsVer {
		p["options"] = m.engine.Options.Snapshot()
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

// attachRequestContext enriches a sandbox RPC payload with the live HTTP RequestContext
// (URL, headers, cookies, GET/POST params, user, WPQuery, and cross-sandbox correlation req_id).
func (m *SandboxManager) attachRequestContext(ctx context.Context, payload map[string]any) func() {
	rc := lifecycle.RequestContextFrom(ctx)
	if rc == nil {
		return func() {}
	}
	_, alreadyStored := m.activeReqs.LoadOrStore(rc.ID, rc)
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
	if alreadyStored {
		return func() {}
	}
	return func() { m.activeReqs.Delete(rc.ID) }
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
			log.Printf("[rpc-prof] mod=%s req=%s op=%s dur=%.2fms", caller.Manifest.Slug, req.ReqID, req.Op, float64(time.Since(profStart).Microseconds())/1000.0)
		}()
	}

	// Re-attach the originating HTTP RequestContext so remote cross-sandbox hooks (e.g. wp_head)
	// see the exact live WP_Query, current post, URL, and user!
	reqCtx := r.Context()
	if req.ReqID != "" {
		if v, ok := m.activeReqs.Load(req.ReqID); ok {
			if rc, ok2 := v.(*lifecycle.RequestContext); ok2 {
				reqCtx = lifecycle.WithRequestContext(reqCtx, rc)
			}
		}
	}

	// Enforce per-module OCap Host RPC capability guards
	if req.Op == "wp_mail" && !caller.Manifest.OCap.AllowMail {
		writeJSON(w, lifecycle.HostCallResponse{OK: false, Error: "ocap denied: module lacks allow_mail capability"})
		return
	}
	isDBWrite := req.Op == "update_option" || req.Op == "add_option" || req.Op == "delete_option" ||
		req.Op == "update_post_meta" || req.Op == "add_post_meta" || req.Op == "delete_post_meta" ||
		req.Op == "wpdb_insert" || req.Op == "wpdb_replace" || req.Op == "wpdb_update" || req.Op == "wpdb_delete" ||
		req.Op == "db_delta"
	if !isDBWrite && req.Op == "wpdb_query" && fmt.Sprint(req.Params["mode"]) == "exec" {
		up := strings.ToUpper(strings.TrimSpace(fmt.Sprint(req.Params["sql"])))
		if !strings.HasPrefix(up, "SELECT ") && !strings.HasPrefix(up, "SHOW ") && !strings.HasPrefix(up, "DESCRIBE ") && !strings.HasPrefix(up, "DESC ") && !strings.HasPrefix(up, "EXPLAIN ") {
			isDBWrite = true
		}
	}
	if isDBWrite && !caller.Manifest.OCap.AllowDBWrite {
		writeJSON(w, lifecycle.HostCallResponse{OK: false, Error: "ocap denied: module lacks allow_db_write capability"})
		return
	}

	switch req.Op {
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
		writeJSON(w, lifecycle.HostCallResponse{OK: true, Data: map[string]any{"code": code}})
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
	payload := m.basePayloadFor(target, "invoke_fn")
	payload["fn"] = fnName
	payload["args"] = args
	if postID > 0 {
		if p, err := m.engine.Repo.GetPost(ctx, postID); err == nil && p != nil {
			payload["query"] = map[string]any{"Posts": []any{p}}
		}
	}
	var out struct {
		OK     bool   `json:"ok"`
		Value  any    `json:"value"`
		Output string `json:"output"`
		Error  string `json:"error"`
	}
	if err := target.call(ctx, payload, &out); err != nil {
		return nil, "", err
	}
	markOptionsSynced(target, payload)
	if !out.OK {
		return nil, "", fmt.Errorf("remote fn %s: %s", fnName, out.Error)
	}
	return out.Value, out.Output, nil
}

func (m *SandboxManager) applyRemoteFilters(ctx context.Context, tag string, val any, args []any, excludeSlug string) any {
	m.mu.RLock()
	routes := m.hooksByTag[tag]
	m.mu.RUnlock()
	cur := val
	for _, hr := range routes {
		if hr.moduleSlug == excludeSlug {
			continue
		}
		res, err := m.InvokeHook(ctx, tag, hr.callbackID, cur, args)
		if err == nil && res != nil {
			cur = res
		}
	}
	return cur
}

type sandboxResponseMeta struct {
	Redirect        *lifecycle.RedirectInfo   `json:"redirect,omitempty"`
	Headers         map[string]string         `json:"headers,omitempty"`
	ResponseHeaders []lifecycle.ResponseHeader `json:"response_headers,omitempty"`
	StatusCode      int                       `json:"status_code,omitempty"`
	Exited          bool                      `json:"exited,omitempty"`
}

func applySandboxResponseMeta(ctx context.Context, meta sandboxResponseMeta, output string) {
	rc := lifecycle.RequestContextFrom(ctx)
	if rc == nil {
		return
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
	if meta.Exited {
		rc.RecordEarlyExit(output)
	} else if rc.CaptureOutput && output != "" {
		rc.AppendOutput(output)
	}
}

func (m *SandboxManager) doRemoteAction(ctx context.Context, tag string, args []any, excludeSlug string) string {
	m.mu.RLock()
	routes := m.hooksByTag[tag]
	m.mu.RUnlock()
	var buf strings.Builder
	for _, hr := range routes {
		if hr.moduleSlug == excludeSlug {
			continue
		}
		m.mu.RLock()
		inst := m.hookByCB[hr.callbackID]
		m.mu.RUnlock()
		if inst == nil {
			continue
		}
		payload := m.basePayloadFor(inst, "invoke_hook")
		cleanup := m.attachRequestContext(ctx, payload)
		payload["hook"] = tag
		payload["callback_id"] = hr.callbackID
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
	}
	return buf.String()
}

// --- lifecycle.RuntimeBridge Implementation ---

func (m *SandboxManager) InvokeHook(ctx context.Context, hookName, callbackID string, value any, args []any) (any, error) {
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
	} else {
		payload["callback_id"] = callbackID
	}
	payload["is_action"] = value == nil
	payload["value"] = value
	payload["args"] = args
	var out struct {
		OK     bool     `json:"ok"`
		Value  any      `json:"value"`
		Output string   `json:"output"`
		Error  string   `json:"error"`
		Prof   []string `json:"prof,omitempty"`
		sandboxResponseMeta
	}
	if err := inst.call(ctx, payload, &out); err != nil {
		log.Printf("[gopress:sandbox] InvokeHook(%s, %s) FAILED: %v", hookName, callbackID, err)
		return value, err
	}
	if len(out.Prof) > 0 && profileRPC {
		log.Printf("[hook-prof] %s %s: %s", inst.Manifest.Slug, callbackID, strings.Join(out.Prof, " | "))
	}
	markOptionsSynced(inst, payload)
	applySandboxResponseMeta(ctx, out.sandboxResponseMeta, out.Output)
	if !out.OK {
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
	inst := m.instances["theme:"+slug]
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

	curRoutingVer := m.routingVer.Load()
	payload := m.basePayloadFor(inst, "render_template")
	cleanup := m.attachRequestContext(ctx, payload)
	defer cleanup()
	payload["template_rel"] = req.TemplateRel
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
	applySandboxResponseMeta(ctx, out.sandboxResponseMeta, "")
	if !out.OK {
		return "", fmt.Errorf("theme sandbox %s (%s): %s\n%s", slug, req.TemplateRel, out.Error, out.Stack)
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
	applySandboxResponseMeta(ctx, out.sandboxResponseMeta, "")
	if !out.OK {
		return "", fmt.Errorf("shortcode[%s] %s: %s", inst.Manifest.Slug, tag, out.Error)
	}
	return out.HTML, nil
}

func (m *SandboxManager) InvokeREST(ctx context.Context, callbackID string, req *rest.Request) (*rest.Response, error) {
	m.mu.RLock()
	inst := m.restOwner[callbackID]
	m.mu.RUnlock()
	if inst == nil {
		return &rest.Response{Status: 404, Data: map[string]any{"error": "sandbox rest handler not active"}}, nil
	}
	payload := m.basePayloadFor(inst, "invoke_rest")
	cleanup := m.attachRequestContext(ctx, payload)
	defer cleanup()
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

func (m *SandboxManager) InvokeAdminPage(ctx context.Context, pageSlug string) (string, error) {
	m.mu.RLock()
	var plugins []*SliceInstance
	for _, inst := range m.instances {
		if inst.Manifest.Kind == "plugin" {
			plugins = append(plugins, inst)
		}
	}
	m.mu.RUnlock()

	for _, inst := range plugins {
		payload := m.basePayloadFor(inst, "invoke_admin_page")
		payload["is_admin"] = true
		payload["page_slug"] = pageSlug
		var out struct {
			OK   bool   `json:"ok"`
			HTML string `json:"html"`
		}
		if err := inst.call(ctx, payload, &out); err == nil {
			markOptionsSynced(inst, payload)
		}
		if out.OK && strings.TrimSpace(out.HTML) != "" {
			return out.HTML, nil
		}
	}
	return "", nil
}

// InvokeCronHook runs a due WP-Cron hook inside all warm plugin sandboxes with DOING_CRON=true.
func (m *SandboxManager) InvokeCronHook(ctx context.Context, hookName string, args ...any) error {
	m.mu.RLock()
	var plugins []*SliceInstance
	for _, inst := range m.instances {
		if inst.Manifest.Kind == "plugin" {
			plugins = append(plugins, inst)
		}
	}
	m.mu.RUnlock()

	var firstErr error
	for _, inst := range plugins {
		payload := m.basePayloadFor(inst, "invoke_cron")
		payload["is_cron"] = true
		payload["hook"] = hookName
		payload["args"] = args
		var out struct {
			OK    bool   `json:"ok"`
			Error string `json:"error"`
		}
		if err := inst.call(ctx, payload, &out); err != nil {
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
