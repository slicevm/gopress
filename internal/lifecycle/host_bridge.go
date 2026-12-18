package lifecycle

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gopress/gopress/internal/auth"
	"github.com/gopress/gopress/internal/db"
	"github.com/gopress/gopress/internal/hooks"
	"github.com/gopress/gopress/internal/httpapi"
	"github.com/gopress/gopress/internal/query"
	"github.com/gopress/gopress/internal/rest"
	"github.com/gopress/gopress/internal/security"
)

// HostCallRequest represents a generic WordPress Core RPC invoked by a SliceVM plugin/theme isolate.
var reAtomicTmpSuffix = regexp.MustCompile(`(?i)\.tmp(?:-[a-z0-9_]+)?$`)

type HostCallRequest struct {
	Op     string         `json:"op"`
	ReqID  string         `json:"req_id,omitempty"`
	Params map[string]any `json:"params"`
}

// HostCallResponse is returned synchronously to the SliceVM isolate.
type HostCallResponse struct {
	OK    bool   `json:"ok"`
	Data  any    `json:"data,omitempty"`
	Error string `json:"error,omitempty"`
}

// metaValuesIdentical returns true only when an existing stored meta value is type- and
// value-identical to the incoming value (so `"1"` != `1` and `""` != `false`).
func metaValuesIdentical(cur, next any) bool {
	if cur == nil || next == nil {
		return cur == nil && next == nil
	}
	if reflect.TypeOf(cur) == reflect.TypeOf(next) && reflect.DeepEqual(cur, next) {
		return true
	}
	// If existing meta is a string (e.g. SQLite TEXT column), only match if incoming is also an identical string.
	cs, cOK := cur.(string)
	ns, nOK := next.(string)
	if cOK && nOK {
		return cs == ns
	}
	return false
}

// HandleHostCall dispatches generic WordPress Core API calls from SliceVM isolates into GoPress Core.
// Principle: 100% general WordPress API surface — ZERO plugin- or theme-specific branches.
func (e *Engine) HandleHostCall(ctx context.Context, req HostCallRequest) HostCallResponse {
	p := req.Params
	if p == nil {
		p = map[string]any{}
	}
	noopCoalesce := os.Getenv("GOPRESS_MEMO_NOOP_COALESCE") != "0"
	// Conditional no-op writes record impurity ONLY if a row/file/event/cache-key actually changed.
	deferRecord := req.Op == "update_option" ||
		req.Op == "delete_post_meta" || req.Op == "delete_term_meta" || req.Op == "delete_user_meta" ||
		(noopCoalesce && (req.Op == "add_option" || req.Op == "delete_option" || req.Op == "wp_unschedule_event" ||
			req.Op == "wp_cache_delete" || req.Op == "wpdb_query" || req.Op == "wpdb_update" || req.Op == "wpdb_delete" ||
			req.Op == "update_post_meta" || req.Op == "update_term_meta" || req.Op == "update_user_meta" || req.Op == "write_upload_file"))
	if !deferRecord {
		if rc := RequestContextFrom(ctx); rc != nil {
			if ps := rc.CurrentPurityScope(); ps != nil {
				ps.RecordHostOp(req.Op, p)
			}
		}
	}

	switch req.Op {
	case "get_option":
		val, err := e.Options.Get(ctx, strArg(p, "name"), p["default"])
		return wrapResp(val, err)

	case "rest_do_request":
		if e.REST == nil {
			return wrapResp(map[string]any{"status": 404, "data": map[string]any{"code": "rest_no_route"}}, nil)
		}
		method := strings.ToUpper(strings.TrimSpace(strArg(p, "method")))
		if method == "" {
			method = "GET"
		}
		route := strArg(p, "route")
		qMap := map[string]string{}
		if rawQ, ok := p["query"].(map[string]any); ok {
			for k, v := range rawQ {
				qMap[k] = fmt.Sprint(v)
			}
		}
		bodyMap := map[string]any{}
		if rawB, ok := p["body"].(map[string]any); ok {
			bodyMap = rawB
		}
		var u *auth.User
		if rc := RequestContextFrom(ctx); rc != nil && rc.User != nil {
			u = rc.User
		}
		resp, err := e.REST.DispatchInternal(ctx, &rest.Request{
			Method: method,
			Route:  route,
			Query:  qMap,
			Body:   bodyMap,
			User:   u,
		})
		if err != nil {
			return wrapResp(nil, err)
		}
		st := resp.Status
		if st == 0 {
			st = 200
		}
		return wrapResp(map[string]any{
			"status":  st,
			"headers": resp.Headers,
			"data":    resp.Data,
		}, nil)

	case "update_option":
		optName := strArg(p, "name")
		changed, err := e.Options.UpdateChanged(ctx, optName, p["value"])
		if changed || err != nil {
			if rc := RequestContextFrom(ctx); rc != nil {
				if ps := rc.CurrentPurityScope(); ps != nil {
					if debugPurity {
						log.Printf("[purity-debug] host_op=update_option changed=%v name=%s", changed, optName)
					}
					ps.MarkImpure(ImpureOptionWrite)
				}
			}
		} else if e.MemoCache != nil {
			e.MemoCache.RecordNoopWriteCoalesced()
		}
		return wrapResp(changed, err)

	case "add_option":
		added, err := e.Options.Add(ctx, strArg(p, "name"), p["value"], strArg(p, "autoload"))
		if noopCoalesce {
			if added || err != nil {
				if rc := RequestContextFrom(ctx); rc != nil {
					if ps := rc.CurrentPurityScope(); ps != nil {
						ps.MarkImpure(ImpureOptionWrite)
					}
				}
			} else if e.MemoCache != nil {
				e.MemoCache.RecordNoopWriteCoalesced()
			}
		}
		return wrapResp(added, err)

	case "delete_option":
		optName := strArg(p, "name")
		if noopCoalesce {
			sentinel := struct{}{}
			if cur, gErr := e.Options.Get(ctx, optName, sentinel); gErr == nil && cur == sentinel {
				if e.MemoCache != nil {
					e.MemoCache.RecordNoopWriteCoalesced()
				}
				return wrapResp(false, nil)
			}
		}
		err := e.Options.Delete(ctx, optName)
		if noopCoalesce {
			if rc := RequestContextFrom(ctx); rc != nil {
				if ps := rc.CurrentPurityScope(); ps != nil {
					ps.MarkImpure(ImpureOptionWrite)
				}
			}
		}
		return wrapResp(err == nil, err)

	case "get_transient":
		key := strArg(p, "key")
		if e.Cache != nil {
			if v, ok := e.Cache.Get(key, "transient"); ok {
				return wrapResp(v, nil)
			}
		}
		val, found, err := e.Options.GetTransient(ctx, key)
		if !found {
			return wrapResp(false, err)
		}
		if e.Cache != nil {
			e.Cache.Set(key, "transient", val, 300)
		}
		return wrapResp(val, err)

	case "set_transient":
		key := strArg(p, "key")
		exp := int64Arg(p, "expiration")
		if e.Cache != nil {
			// Canonical WordPress behavior (wp-includes/option.php): when wp_using_ext_object_cache()
			// is true, transients live in the external Object Cache without mutating wp_options.
			return wrapResp(e.Cache.Set(key, "transient", p["value"], exp), nil)
		}
		err := e.Options.SetTransient(ctx, key, p["value"], exp)
		return wrapResp(err == nil, err)

	case "delete_transient":
		key := strArg(p, "key")
		if e.Cache != nil {
			e.Cache.Delete(key, "transient")
			return wrapResp(true, nil)
		}
		_ = e.Options.Delete(ctx, "_transient_"+key)
		_ = e.Options.Delete(ctx, "_transient_timeout_"+key)
		return wrapResp(true, nil)

	case "wp_cache_get":
		if e.Cache == nil {
			return wrapResp(map[string]any{"found": false, "value": false}, nil)
		}
		v, ok := e.Cache.Get(strArg(p, "key"), strArg(p, "group"))
		return wrapResp(map[string]any{"found": ok, "value": v}, nil)

	case "wp_cache_set":
		if e.Cache == nil {
			return wrapResp(false, nil)
		}
		return wrapResp(e.Cache.Set(strArg(p, "key"), strArg(p, "group"), p["value"], int64Arg(p, "expire")), nil)

	case "wp_cache_add":
		if e.Cache == nil {
			return wrapResp(false, nil)
		}
		return wrapResp(e.Cache.Add(strArg(p, "key"), strArg(p, "group"), p["value"], int64Arg(p, "expire")), nil)

	case "wp_cache_replace":
		if e.Cache == nil {
			return wrapResp(false, nil)
		}
		return wrapResp(e.Cache.Replace(strArg(p, "key"), strArg(p, "group"), p["value"], int64Arg(p, "expire")), nil)

	case "wp_cache_delete":
		if e.Cache == nil {
			return wrapResp(false, nil)
		}
		deleted := e.Cache.Delete(strArg(p, "key"), strArg(p, "group"))
		if noopCoalesce {
			if deleted {
				if rc := RequestContextFrom(ctx); rc != nil {
					if ps := rc.CurrentPurityScope(); ps != nil {
						ps.MarkImpure(ImpureCacheWrite)
					}
				}
			} else if e.MemoCache != nil {
				e.MemoCache.RecordNoopWriteCoalesced()
			}
		}
		return wrapResp(deleted, nil)

	case "wp_cache_flush":
		if e.Cache == nil {
			return wrapResp(false, nil)
		}
		return wrapResp(e.Cache.Flush(), nil)

	case "wp_schedule_event":
		if e.Cron == nil {
			return wrapResp(false, nil)
		}
		args, _ := p["args"].([]any)
		err := e.Cron.ScheduleEventWithInterval(ctx, int64Arg(p, "timestamp"), strArg(p, "recurrence"), int64Arg(p, "interval"), strArg(p, "hook"), args...)
		return wrapResp(err == nil, err)

	case "wp_schedule_single_event":
		if e.Cron == nil {
			return wrapResp(false, nil)
		}
		args, _ := p["args"].([]any)
		err := e.Cron.ScheduleSingleEvent(ctx, int64Arg(p, "timestamp"), strArg(p, "hook"), args...)
		return wrapResp(err == nil, err)

	case "wp_next_scheduled":
		if e.Cron == nil {
			return wrapResp(false, nil)
		}
		args, _ := p["args"].([]any)
		ts := e.Cron.NextScheduled(strArg(p, "hook"), args...)
		if ts == 0 {
			return wrapResp(false, nil)
		}
		return wrapResp(ts, nil)

	case "wp_unschedule_event":
		if e.Cron == nil {
			return wrapResp(false, nil)
		}
		args, _ := p["args"].([]any)
		removed := e.Cron.UnscheduleEvent(ctx, strArg(p, "hook"), args...)
		if noopCoalesce {
			if removed {
				if rc := RequestContextFrom(ctx); rc != nil {
					if ps := rc.CurrentPurityScope(); ps != nil {
						ps.MarkImpure(ImpureCronWrite)
					}
				}
			} else if e.MemoCache != nil {
				e.MemoCache.RecordNoopWriteCoalesced()
			}
		}
		return wrapResp(removed, nil)

	case "wp_unschedule_hook":
		if e.Cron == nil {
			return wrapResp(0, nil)
		}
		return wrapResp(e.Cron.UnscheduleHook(ctx, strArg(p, "hook")), nil)

	case "get_post":
		post, err := e.Repo.GetPost(ctx, int64Arg(p, "id"))
		return wrapResp(post, err)

	case "get_posts":
		var qa query.QueryArgs
		if raw, err := json.Marshal(p); err == nil {
			_ = json.Unmarshal(raw, &qa)
		}
		if qa.PostsPerPage == 0 {
			qa.PostsPerPage = 5
		}
		// Canonical WordPress get_posts() defaults suppress_filters => true
		suppress := true
		if b, ok := p["suppress_filters"].(bool); ok {
			suppress = b
		}
		var qHooks *hooks.Registry
		if !suppress {
			qHooks = e.BaseHooks
		}
		wpq, err := e.Repo.Execute(ctx, qa, qHooks, false)
		if err != nil {
			return wrapResp(nil, err)
		}
		return wrapResp(wpq.Posts, nil)

	case "wp_query":
		var qa query.QueryArgs
		if raw, err := json.Marshal(p); err == nil {
			_ = json.Unmarshal(raw, &qa)
		}
		if qa.PostsPerPage == 0 {
			qa.PostsPerPage = 10
		}
		suppress := false
		if b, ok := p["suppress_filters"].(bool); ok {
			suppress = b
		}
		var qHooks *hooks.Registry
		if !suppress {
			qHooks = e.BaseHooks
		}
		wpq, err := e.Repo.Execute(ctx, qa, qHooks, false)
		if err != nil {
			return wrapResp(nil, err)
		}
		resp := map[string]any{
			"posts":         wpq.Posts,
			"found_posts":   wpq.FoundPosts,
			"max_num_pages": wpq.MaxNumPages,
			"post_count":    wpq.PostCount,
		}
		// Canonical WordPress WP_Query batch cache priming: collapse N+1 postmeta & term queries into 2 IN(...) queries!
		if len(wpq.Posts) > 0 && strArg(p, "fields") == "" {
			ids := make([]int64, 0, len(wpq.Posts))
			for _, post := range wpq.Posts {
				if post.ID > 0 {
					ids = append(ids, post.ID)
				}
			}
			primeMeta := true
			if b, ok := p["update_post_meta_cache"].(bool); ok {
				primeMeta = b
			}
			primeTerms := true
			if b, ok := p["update_post_term_cache"].(bool); ok {
				primeTerms = b
			}
			if primeMeta && len(ids) > 0 {
				if mc, err2 := e.Repo.GetPostMetaBatch(ctx, ids); err2 == nil {
					resp["meta_cache"] = mc
				}
			}
			if primeTerms && len(ids) > 0 {
				if tc, err2 := e.Repo.GetObjectTermsBatch(ctx, ids, nil); err2 == nil {
					resp["term_cache"] = tc
				}
			}
		}
		return wrapResp(resp, nil)

	case "prime_post_cache":
		ids := int64SliceArg(p, "ids")
		if len(ids) == 0 {
			return wrapResp(map[string]any{"posts": map[int64]query.Post{}, "meta": map[int64]map[string][]any{}, "terms": map[int64]map[string][]query.Term{}}, nil)
		}
		posts, err := e.Repo.GetPostsBatch(ctx, ids)
		if err != nil {
			return wrapResp(nil, err)
		}
		out := map[string]any{"posts": posts}
		primeMeta := true
		if b, ok := p["update_meta"].(bool); ok {
			primeMeta = b
		}
		primeTerms := true
		if b, ok := p["update_terms"].(bool); ok {
			primeTerms = b
		}
		if primeMeta {
			if mc, err2 := e.Repo.GetPostMetaBatch(ctx, ids); err2 == nil {
				out["meta"] = mc
			}
		}
		if primeTerms {
			if tc, err2 := e.Repo.GetObjectTermsBatch(ctx, ids, nil); err2 == nil {
				out["terms"] = tc
			}
		}
		return wrapResp(out, nil)

	case "prime_meta_cache":
		metaType := strArg(p, "meta_type")
		ids := int64SliceArg(p, "ids")
		switch metaType {
		case "term":
			mc, err := e.Repo.GetTermMetaBatch(ctx, ids)
			return wrapResp(mc, err)
		default:
			mc, err := e.Repo.GetPostMetaBatch(ctx, ids)
			return wrapResp(mc, err)
		}

	case "prime_object_term_cache":
		ids := int64SliceArg(p, "ids")
		var taxes []string
		if rawT, ok := p["taxonomies"].([]any); ok {
			for _, t := range rawT {
				if s := strings.TrimSpace(fmt.Sprint(t)); s != "" {
					taxes = append(taxes, s)
				}
			}
		}
		tc, err := e.Repo.GetObjectTermsBatch(ctx, ids, taxes)
		return wrapResp(tc, err)

	case "wp_insert_post":
		var post query.Post
		if raw, err := json.Marshal(p); err == nil {
			_ = json.Unmarshal(raw, &post)
		}
		var id int64
		var err error
		if post.ID > 0 {
			id, err = e.Repo.UpdatePost(ctx, post, e.BaseHooks)
		} else {
			id, err = e.Repo.InsertPostWithHooks(ctx, post, e.BaseHooks)
		}
		if err == nil {
			e.Versions.BumpPosts()
			e.PurgePageCache()
		}
		return wrapResp(id, err)

	case "wp_update_post":
		var post query.Post
		if raw, err := json.Marshal(p); err == nil {
			_ = json.Unmarshal(raw, &post)
		}
		id, err := e.Repo.UpdatePost(ctx, post, e.BaseHooks)
		if err == nil {
			e.Versions.BumpPosts()
			e.PurgePageCache()
		}
		return wrapResp(id, err)

	case "wp_trash_post":
		post, err := e.Repo.TrashPost(ctx, int64Arg(p, "post_id"), e.BaseHooks)
		if err == nil {
			e.Versions.BumpPosts()
			e.PurgePageCache()
		}
		return wrapResp(post, err)

	case "wp_delete_post":
		force, _ := p["force"].(bool)
		post, err := e.Repo.DeletePost(ctx, int64Arg(p, "post_id"), force, e.BaseHooks)
		if err == nil {
			e.Versions.BumpPosts()
			e.PurgePageCache()
		}
		return wrapResp(post, err)

	case "get_post_meta":
		single, _ := p["single"].(bool)
		val, err := e.Repo.GetPostMeta(ctx, int64Arg(p, "post_id"), strArg(p, "key"), single)
		return wrapResp(val, err)

	case "update_post_meta":
		pid := int64Arg(p, "post_id")
		mkey := strArg(p, "key")
		mval := p["value"]
		if noopCoalesce && mkey != "_edit_lock" {
			if cur, gErr := e.Repo.GetPostMeta(ctx, pid, mkey, true); gErr == nil && cur != nil && metaValuesIdentical(cur, mval) {
				if e.MemoCache != nil {
					e.MemoCache.RecordNoopWriteCoalesced()
				}
				return wrapResp(false, nil)
			}
		}
		err := e.Repo.UpdatePostMeta(ctx, pid, mkey, mval)
		if err == nil {
			if mkey == "_edit_lock" {
				// Advisory WordPress post-editor lock timestamp: persist to DB without purging
				// unrelated frontend caches or poisoning purity; memoized editor hits refresh it live in Go.
				if rc := RequestContextFrom(ctx); rc != nil {
					if ps := rc.CurrentPurityScope(); ps != nil {
						ps.RecordEditLock(pid)
					}
				}
			} else {
				if noopCoalesce {
					if rc := RequestContextFrom(ctx); rc != nil {
						if ps := rc.CurrentPurityScope(); ps != nil {
							ps.MarkImpure(ImpureDBWrite)
						}
					}
				}
				e.Versions.BumpPosts()
				e.PurgePageCache()
			}
		} else if noopCoalesce {
			if rc := RequestContextFrom(ctx); rc != nil {
				if ps := rc.CurrentPurityScope(); ps != nil {
					ps.MarkImpure(ImpureDBWrite)
				}
			}
		}
		return wrapResp(err == nil, err)

	case "add_post_meta":
		unique, _ := p["unique"].(bool)
		mid, err := e.Repo.AddPostMeta(ctx, int64Arg(p, "post_id"), strArg(p, "key"), p["value"], unique)
		if err == nil {
			e.Versions.BumpPosts()
			e.PurgePageCache()
		}
		return wrapResp(mid, err)

	case "delete_post_meta":
		ok, err := e.Repo.DeletePostMeta(ctx, int64Arg(p, "post_id"), strArg(p, "key"), p["value"])
		if err == nil && ok {
			if rc := RequestContextFrom(ctx); rc != nil {
				if ps := rc.CurrentPurityScope(); ps != nil {
					ps.MarkImpure(ImpureDBWrite)
				}
			}
			e.Versions.BumpPosts()
			e.PurgePageCache()
		}
		return wrapResp(ok, err)

	case "get_terms":
		terms, err := e.Repo.GetTerms(ctx, strArg(p, "taxonomy"))
		return wrapResp(terms, err)

	case "get_term":
		term, err := e.Repo.GetTerm(ctx, int64Arg(p, "term_id"), strArg(p, "taxonomy"))
		return wrapResp(term, err)

	case "get_term_by":
		term, err := e.Repo.GetTermBy(ctx, strArg(p, "field"), strArg(p, "value"), strArg(p, "taxonomy"))
		return wrapResp(term, err)

	case "wp_insert_term":
		term, err := e.Repo.InsertTerm(ctx, strArg(p, "name"), strArg(p, "taxonomy"), strArg(p, "slug"), strArg(p, "description"), int64Arg(p, "parent"))
		if err == nil {
			e.Versions.BumpTerms()
			e.PurgePageCache()
		}
		return wrapResp(term, err)

	case "wp_delete_term":
		ok, err := e.Repo.DeleteTerm(ctx, int64Arg(p, "term_id"), strArg(p, "taxonomy"))
		if err == nil && ok {
			e.Versions.BumpTerms()
			e.PurgePageCache()
		}
		return wrapResp(ok, err)

	case "wp_set_object_terms":
		var terms []string
		if rawT, ok := p["terms"].([]any); ok {
			for _, t := range rawT {
				terms = append(terms, fmt.Sprint(t))
			}
		} else if s := strArg(p, "terms"); s != "" {
			terms = []string{s}
		}
		appendMode, _ := p["append"].(bool)
		ids, err := e.Repo.SetObjectTerms(ctx, int64Arg(p, "object_id"), terms, strArg(p, "taxonomy"), appendMode)
		if err == nil {
			e.Versions.BumpTerms()
			e.PurgePageCache()
		}
		return wrapResp(ids, err)

	case "get_term_meta":
		single, _ := p["single"].(bool)
		val, err := e.Repo.GetTermMeta(ctx, int64Arg(p, "term_id"), strArg(p, "key"), single)
		return wrapResp(val, err)

	case "update_term_meta":
		tid := int64Arg(p, "term_id")
		mkey := strArg(p, "key")
		mval := p["value"]
		if noopCoalesce {
			if cur, gErr := e.Repo.GetTermMeta(ctx, tid, mkey, true); gErr == nil && cur != nil && metaValuesIdentical(cur, mval) {
				if e.MemoCache != nil {
					e.MemoCache.RecordNoopWriteCoalesced()
				}
				return wrapResp(false, nil)
			}
		}
		err := e.Repo.UpdateTermMeta(ctx, tid, mkey, mval)
		if noopCoalesce {
			if rc := RequestContextFrom(ctx); rc != nil {
				if ps := rc.CurrentPurityScope(); ps != nil {
					ps.MarkImpure(ImpureDBWrite)
				}
			}
		}
		if err == nil {
			e.Versions.BumpTerms()
		}
		return wrapResp(err == nil, err)

	case "delete_term_meta":
		ok, err := e.Repo.DeleteTermMeta(ctx, int64Arg(p, "term_id"), strArg(p, "key"), p["value"])
		if err == nil && ok {
			if rc := RequestContextFrom(ctx); rc != nil {
				if ps := rc.CurrentPurityScope(); ps != nil {
					ps.MarkImpure(ImpureDBWrite)
				}
			}
			e.Versions.BumpTerms()
		}
		return wrapResp(ok, err)

	case "wp_get_object_terms":
		terms, err := e.Repo.GetObjectTerms(ctx, int64Arg(p, "object_id"), strArg(p, "taxonomy"))
		return wrapResp(terms, err)

	case "get_userdata":
		u, err := e.Auth.GetUserByID(ctx, int64Arg(p, "user_id"))
		return wrapResp(u, err)

	case "get_user_by":
		u, err := e.Auth.GetUserBy(ctx, strArg(p, "field"), strArg(p, "value"))
		return wrapResp(u, err)

	case "get_user_meta":
		single, _ := p["single"].(bool)
		val, err := e.Auth.GetUserMeta(ctx, int64Arg(p, "user_id"), strArg(p, "key"), single)
		return wrapResp(val, err)

	case "update_user_meta":
		uid := int64Arg(p, "user_id")
		mkey := strArg(p, "key")
		mval := p["value"]
		if noopCoalesce {
			if cur, gErr := e.Auth.GetUserMeta(ctx, uid, mkey, true); gErr == nil && cur != nil && metaValuesIdentical(cur, mval) {
				if e.MemoCache != nil {
					e.MemoCache.RecordNoopWriteCoalesced()
				}
				return wrapResp(false, nil)
			}
		}
		err := e.Auth.UpdateUserMeta(ctx, uid, mkey, mval)
		if noopCoalesce {
			if rc := RequestContextFrom(ctx); rc != nil {
				if ps := rc.CurrentPurityScope(); ps != nil {
					ps.MarkImpure(ImpureDBWrite)
				}
			}
		}
		if err == nil {
			e.Versions.BumpUsers()
		}
		return wrapResp(err == nil, err)

	case "add_user_meta":
		unique, _ := p["unique"].(bool)
		mid, err := e.Auth.AddUserMeta(ctx, int64Arg(p, "user_id"), strArg(p, "key"), p["value"], unique)
		if err == nil {
			e.Versions.BumpUsers()
		}
		return wrapResp(mid, err)

	case "delete_user_meta":
		ok, err := e.Auth.DeleteUserMeta(ctx, int64Arg(p, "user_id"), strArg(p, "key"), p["value"])
		if err == nil && ok {
			if rc := RequestContextFrom(ctx); rc != nil {
				if ps := rc.CurrentPurityScope(); ps != nil {
					ps.MarkImpure(ImpureDBWrite)
				}
			}
			e.Versions.BumpUsers()
		}
		return wrapResp(ok, err)

	case "get_attachment_info":
		attID := int64Arg(p, "attachment_id")
		att, err := e.Repo.GetPost(ctx, attID)
		if err != nil || att == nil {
			return wrapResp(nil, err)
		}
		attachedFile, _ := e.Repo.GetPostMeta(ctx, attID, "_wp_attached_file", true)
		meta, _ := e.Repo.GetPostMeta(ctx, attID, "_wp_attachment_metadata", true)
		alt, _ := e.Repo.GetPostMeta(ctx, attID, "_wp_attachment_image_alt", true)
		attURL := att.GUID
		if fStr := fmt.Sprint(attachedFile); fStr != "" && fStr != "<nil>" {
			attURL = strings.TrimRight(e.Cfg.SiteURL, "/") + "/wp-content/uploads/" + strings.TrimLeft(fStr, "/")
		}
		return wrapResp(map[string]any{
			"ID":        att.ID,
			"url":       attURL,
			"mime_type": att.PostMimeType,
			"title":     att.PostTitle,
			"alt":       fmt.Sprint(alt),
			"file":      fmt.Sprint(attachedFile),
			"metadata":  meta,
		}, nil)

	case "get_comments":
		comments, err := e.Repo.GetComments(ctx, int64Arg(p, "post_id"), true)
		return wrapResp(comments, err)

	case "register_post_type":
		var def query.PostTypeDef
		if raw, err := json.Marshal(p); err == nil {
			_ = json.Unmarshal(raw, &def)
		}
		e.Repo.RegisterPostType(def)
		return wrapResp(true, nil)

	case "register_taxonomy":
		var def query.TaxonomyDef
		if raw, err := json.Marshal(p); err == nil {
			_ = json.Unmarshal(raw, &def)
		}
		e.Repo.RegisterTaxonomy(def)
		return wrapResp(true, nil)

	case "register_theme_support":
		if feat := strArg(p, "feature"); feat != "" {
			e.AddThemeSupport(feat)
		}
		return wrapResp(true, nil)

	case "render_enqueued_assets":
		rc := RequestContextFrom(ctx)
		if rc == nil || rc.Assets == nil {
			return wrapResp(map[string]any{"styles_html": "", "scripts_html": ""}, nil)
		}
		inFooter, _ := p["in_footer"].(bool)
		skipStyles := map[string]bool{}
		if raw, ok := p["exclude_styles"].([]any); ok {
			for _, item := range raw {
				skipStyles[fmt.Sprint(item)] = true
			}
		}
		skipScripts := map[string]bool{}
		if raw, ok := p["exclude_scripts"].([]any); ok {
			for _, item := range raw {
				skipScripts[fmt.Sprint(item)] = true
			}
		}
		// Render both wp_head and late-enqueued wp_footer styles (Queue tracks printedStyles to avoid duplicates)
		// and header/footer scripts (Queue tracks printedScripts and flushes late-enqueued scripts in footer).
		stylesHTML := rc.Assets.RenderStylesExcluding(skipStyles)
		scriptsHTML := rc.Assets.RenderScriptsExcluding(inFooter, skipScripts)
		return wrapResp(map[string]any{
			"styles_html":  stylesHTML,
			"scripts_html": scriptsHTML,
		}, nil)

	case "register_shortcode":
		tag := strArg(p, "tag")
		e.Shortcodes.Add(tag, func(scCtx context.Context, atts map[string]string, inner string, scTag string) (string, error) {
			e.mu.RLock()
			rt := e.Runtime
			e.mu.RUnlock()
			if rt == nil {
				return "", nil
			}
			return rt.InvokeShortcode(scCtx, scTag, atts, inner)
		})
		return wrapResp(true, nil)

	case "do_shortcode":
		out, err := e.Shortcodes.DoShortcode(ctx, strArg(p, "content"))
		return wrapResp(out, err)

	case "register_rest_route":
		ns := strArg(p, "namespace")
		route := strArg(p, "route")
		cbID := strArg(p, "callback_id")
		var methods []string
		if rawM, ok := p["methods"].([]any); ok {
			for _, m := range rawM {
				methods = append(methods, fmt.Sprint(m))
			}
		}
		err := e.REST.RegisterRoute(ns, route, methods, func(rCtx context.Context, req *rest.Request) (*rest.Response, error) {
			e.mu.RLock()
			rt := e.Runtime
			e.mu.RUnlock()
			if rt == nil {
				return &rest.Response{Status: 503, Data: map[string]any{"error": "runtime unavailable"}}, nil
			}
			return rt.InvokeREST(rCtx, cbID, req)
		})
		return wrapResp(err == nil, err)

	case "add_hook":
		tag := strArg(p, "tag")
		source := strArg(p, "source")
		cbID := strArg(p, "callback_id")
		prio := int(int64Arg(p, "priority"))
		if prio == 0 {
			prio = 10
		}
		accepted := int(int64Arg(p, "accepted_args"))
		if accepted == 0 {
			accepted = 1
		}
		e.BaseHooks.AddExternalFilter(tag, source, cbID, prio, accepted)
		return wrapResp(true, nil)

	case "wpdb_query":
		sqlStr := strArg(p, "sql")
		var args []any
		if rawArgs, ok := p["args"].([]any); ok {
			args = rawArgs
		}
		if req.ReqID != "" {
			ctx = db.WithTxScope(ctx, req.ReqID)
		}
		trimmedUpper := strings.ToUpper(strings.TrimSpace(sqlStr))
		mode := strArg(p, "mode")
		switch mode {
		case "var":
			v, err := e.WPDB.GetVar(ctx, sqlStr, args...)
			return wrapResp(v, err)
		case "row":
			row, err := e.WPDB.GetRow(ctx, sqlStr, args...)
			return wrapResp(row, err)
		case "exec":
			if trimmedUpper == "START TRANSACTION" || trimmedUpper == "BEGIN" || strings.HasPrefix(trimmedUpper, "BEGIN ") {
				if err := e.WPDB.BeginTxScope(ctx, req.ReqID); err != nil {
					return wrapResp(nil, err)
				}
				return wrapResp(map[string]any{"rows_affected": int64(0), "insert_id": int64(0)}, nil)
			}
			if trimmedUpper == "COMMIT" {
				if err := e.WPDB.CommitTxScope(req.ReqID); err != nil {
					return wrapResp(nil, err)
				}
				return wrapResp(map[string]any{"rows_affected": int64(0), "insert_id": int64(0)}, nil)
			}
			if trimmedUpper == "ROLLBACK" {
				if err := e.WPDB.RollbackTxScope(req.ReqID); err != nil {
					return wrapResp(nil, err)
				}
				return wrapResp(map[string]any{"rows_affected": int64(0), "insert_id": int64(0)}, nil)
			}
			if strings.HasPrefix(trimmedUpper, "SELECT ") || strings.HasPrefix(trimmedUpper, "SHOW ") || strings.HasPrefix(trimmedUpper, "DESCRIBE ") || strings.HasPrefix(trimmedUpper, "DESC ") || strings.HasPrefix(trimmedUpper, "EXPLAIN ") {
				rows, err := e.WPDB.GetResults(ctx, sqlStr, args...)
				if err != nil {
					return wrapResp(nil, err)
				}
				return wrapResp(map[string]any{"rows": rows, "rows_affected": int64(len(rows)), "insert_id": int64(0)}, nil)
			}
			if strings.HasPrefix(trimmedUpper, "CREATE TABLE ") && e.WPDB.Driver() == "sqlite" {
				// Route MySQL-dialect plugin CREATE TABLE DDL through DBDelta so SQLite creates
				// the table cleanly once instead of rejecting AUTO_INCREMENT/ENGINE and retrying every request.
				if _, err := e.WPDB.DBDelta(ctx, []string{sqlStr}, true); err != nil {
					return wrapResp(nil, err)
				}
				e.Versions.BumpRawDB()
				if noopCoalesce {
					if rc := RequestContextFrom(ctx); rc != nil {
						if ps := rc.CurrentPurityScope(); ps != nil {
							ps.MarkImpure(ImpureDBWrite)
						}
					}
				}
				return wrapResp(map[string]any{"rows_affected": int64(0), "insert_id": int64(0)}, nil)
			}
			res, err := e.WPDB.Exec(ctx, sqlStr, args...)
			if err != nil {
				return wrapResp(nil, err)
			}
			aff, _ := res.RowsAffected()
			insID, _ := res.LastInsertId()
			isDDL := strings.HasPrefix(trimmedUpper, "CREATE ") || strings.HasPrefix(trimmedUpper, "ALTER ") || strings.HasPrefix(trimmedUpper, "DROP ") || strings.HasPrefix(trimmedUpper, "TRUNCATE ")
			if aff > 0 || isDDL {
				e.Versions.BumpRawDB()
				if noopCoalesce {
					if rc := RequestContextFrom(ctx); rc != nil {
						if ps := rc.CurrentPurityScope(); ps != nil {
							if debugPurity {
								log.Printf("[purity-debug] host_op=wpdb_query aff=%d sql=%q", aff, strings.Join(strings.Fields(sqlStr), " "))
							}
							ps.MarkImpure(ImpureDBWrite)
						}
					}
				}
			} else if noopCoalesce && e.MemoCache != nil {
				e.MemoCache.RecordNoopWriteCoalesced()
			}
			return wrapResp(map[string]any{"rows_affected": aff, "insert_id": insID}, nil)
		default:
			rows, err := e.WPDB.GetResults(ctx, sqlStr, args...)
			return wrapResp(rows, err)
		}

	case "wpdb_insert":
		if req.ReqID != "" {
			ctx = db.WithTxScope(ctx, req.ReqID)
		}
		tbl := strArg(p, "table")
		if !strings.HasPrefix(tbl, e.WPDB.Prefix()) {
			return HostCallResponse{OK: false, Error: "invalid table prefix"}
		}
		data, _ := p["data"].(map[string]any)
		id, err := e.WPDB.Insert(ctx, tbl, data)
		if err == nil {
			e.Versions.BumpRawDB()
		}
		return wrapResp(id, err)

	case "wpdb_replace":
		if req.ReqID != "" {
			ctx = db.WithTxScope(ctx, req.ReqID)
		}
		tbl := strArg(p, "table")
		if !strings.HasPrefix(tbl, e.WPDB.Prefix()) {
			return HostCallResponse{OK: false, Error: "invalid table prefix"}
		}
		data, _ := p["data"].(map[string]any)
		aff, id, err := e.WPDB.Replace(ctx, tbl, data)
		if err != nil {
			return wrapResp(nil, err)
		}
		e.Versions.BumpRawDB()
		return wrapResp(map[string]any{"rows_affected": aff, "insert_id": id}, nil)

	case "wpdb_update":
		if req.ReqID != "" {
			ctx = db.WithTxScope(ctx, req.ReqID)
		}
		tbl := strArg(p, "table")
		if !strings.HasPrefix(tbl, e.WPDB.Prefix()) {
			return HostCallResponse{OK: false, Error: "invalid table prefix"}
		}
		data, _ := p["data"].(map[string]any)
		where, _ := p["where"].(map[string]any)
		aff, err := e.WPDB.Update(ctx, tbl, data, where)
		if err == nil && aff > 0 {
			e.Versions.BumpRawDB()
			if noopCoalesce {
				if rc := RequestContextFrom(ctx); rc != nil {
					if ps := rc.CurrentPurityScope(); ps != nil {
						ps.MarkImpure(ImpureDBWrite)
					}
				}
			}
		} else if err == nil && aff == 0 && noopCoalesce && e.MemoCache != nil {
			e.MemoCache.RecordNoopWriteCoalesced()
		}
		return wrapResp(aff, err)

	case "wpdb_delete":
		if req.ReqID != "" {
			ctx = db.WithTxScope(ctx, req.ReqID)
		}
		tbl := strArg(p, "table")
		if !strings.HasPrefix(tbl, e.WPDB.Prefix()) {
			return HostCallResponse{OK: false, Error: "invalid table prefix"}
		}
		where, _ := p["where"].(map[string]any)
		aff, err := e.WPDB.Delete(ctx, tbl, where)
		if err == nil && aff > 0 {
			e.Versions.BumpRawDB()
			if noopCoalesce {
				if rc := RequestContextFrom(ctx); rc != nil {
					if ps := rc.CurrentPurityScope(); ps != nil {
						ps.MarkImpure(ImpureDBWrite)
					}
				}
			}
		} else if err == nil && aff == 0 && noopCoalesce && e.MemoCache != nil {
			e.MemoCache.RecordNoopWriteCoalesced()
		}
		return wrapResp(aff, err)

	case "db_delta":
		var queries []string
		if rawQ, ok := p["queries"].([]any); ok {
			for _, q := range rawQ {
				queries = append(queries, fmt.Sprint(q))
			}
		} else if s := strArg(p, "queries"); s != "" {
			queries = []string{s}
		}
		execute := true
		if ex, ok := p["execute"].(bool); ok {
			execute = ex
		}
		msgs, err := e.WPDB.DBDelta(ctx, queries, execute)
		if err == nil && execute {
			e.Versions.BumpRawDB()
		}
		return wrapResp(msgs, err)

	case "wpdb_db_version":
		return wrapResp(e.WPDB.ServerVersion(ctx), nil)

	case "wp_remote_request":
		method := strings.ToUpper(strArg(p, "method"))
		if method == "" {
			method = "GET"
		}
		hdrs := map[string]string{}
		if rawH, ok := p["headers"].(map[string]any); ok {
			for k, v := range rawH {
				hdrs[k] = fmt.Sprint(v)
			}
		}
		resp, err := e.HTTPClient.Request(ctx, method, strArg(p, "url"), hdrs, strArg(p, "body"))
		return wrapResp(resp, err)

	case "wp_mail":
		var to []string
		if rawTo, ok := p["to"].([]any); ok {
			for _, t := range rawTo {
				to = append(to, fmt.Sprint(t))
			}
		} else if s := strArg(p, "to"); s != "" {
			to = strings.Split(s, ",")
		}
		hdrs := map[string]string{}
		if rawH, ok := p["headers"].(map[string]any); ok {
			for k, v := range rawH {
				hdrs[k] = fmt.Sprint(v)
			}
		}
		err := e.Mailer.Send(httpapi.MailMessage{
			To:      to,
			Subject: strArg(p, "subject"),
			Message: strArg(p, "message"),
			Headers: hdrs,
		})
		return wrapResp(err == nil, err)

	case "wp_create_nonce":
		action := strArg(p, "action")
		nonce := e.Auth.CreateNonce(action, int64Arg(p, "uid"), strArg(p, "token"), time.Now())
		if rc := RequestContextFrom(ctx); rc != nil {
			if ps := rc.CurrentPurityScope(); ps != nil {
				ps.RecordCreatedNonce(action, nonce)
			}
		}
		return wrapResp(nonce, nil)

	case "wp_verify_nonce":
		action := strArg(p, "action")
		code := e.Auth.VerifyNonce(strArg(p, "nonce"), action, int64Arg(p, "uid"), strArg(p, "token"), time.Now())
		if code > 0 {
			if rc := RequestContextFrom(ctx); rc != nil {
				if ps := rc.CurrentPurityScope(); ps != nil {
					ps.RecordVerifiedNonce(action)
				}
			}
		}
		return wrapResp(code, nil)

	case "wp_hash":
		return wrapResp(e.Auth.WPHash(strArg(p, "data"), strArg(p, "scheme")), nil)

	case "wp_salt":
		return wrapResp(e.Auth.Salt(strArg(p, "scheme")), nil)

	case "wp_hash_password":
		h, err := auth.HashPassword(strArg(p, "password"))
		return wrapResp(h, err)

	case "wp_check_password":
		return wrapResp(auth.CheckPassword(strArg(p, "password"), strArg(p, "hash")), nil)

	case "add_rewrite_rule":
		if e.Rewrite == nil {
			return wrapResp(false, nil)
		}
		err := e.Rewrite.AddRule(strArg(p, "regex"), strArg(p, "query"), strArg(p, "after"))
		return wrapResp(err == nil, err)

	case "add_rewrite_tag":
		if e.Rewrite != nil {
			e.Rewrite.AddTag(strArg(p, "tag"), strArg(p, "regex"), strArg(p, "query"))
		}
		return wrapResp(true, nil)

	case "add_rewrite_endpoint":
		if e.Rewrite != nil {
			e.Rewrite.AddEndpoint(strArg(p, "name"), int(int64Arg(p, "places")), strArg(p, "query_var"))
		}
		return wrapResp(true, nil)

	case "flush_rewrite_rules":
		if e.Rewrite == nil {
			return wrapResp(false, nil)
		}
		e.Rewrite.SetConfig(
			e.Options.GetString(ctx, "permalink_structure", "/%year%/%monthnum%/%postname%/"),
			e.Options.GetString(ctx, "category_base", ""),
			e.Options.GetString(ctx, "tag_base", ""),
		)
		rules := e.Rewrite.Rules()
		if e.BaseHooks != nil {
			if filtered, err := e.BaseHooks.ApplyFilters(ctx, "rewrite_rules_array", rules); err == nil {
				if m, ok := filtered.(map[string]string); ok {
					rules = m
				}
			}
		}
		_ = e.Options.Update(ctx, "rewrite_rules", rules)
		e.PurgePageCache()
		return wrapResp(rules, nil)

	case "get_rewrite_rules":
		if e.Rewrite == nil {
			return wrapResp(map[string]string{}, nil)
		}
		return wrapResp(e.Rewrite.Rules(), nil)

	case "register_setting":
		e.RegisterSetting(strArg(p, "group"), strArg(p, "name"))
		return wrapResp(true, nil)

	case "unregister_setting":
		e.UnregisterSetting(strArg(p, "group"), strArg(p, "name"))
		return wrapResp(true, nil)

	case "do_blocks":
		out, err := e.Blocks.DoBlocks(ctx, strArg(p, "content"))
		return wrapResp(out, err)

	case "register_block_type":
		return wrapResp(true, nil)

	case "batch_register":
		if rawItems, ok := p["items"].([]any); ok {
			for _, it := range rawItems {
				if m, ok := it.(map[string]any); ok {
					subOp, _ := m["op"].(string)
					subParams, _ := m["params"].(map[string]any)
					if subOp != "" && subOp != "batch_register" {
						_ = e.HandleHostCall(ctx, HostCallRequest{Op: subOp, Params: subParams})
					}
				}
			}
		}
		return wrapResp(true, nil)

	case "load_textdomain":
		domain := strArg(p, "domain")
		searchDir := strArg(p, "dir")
		locale := strArg(p, "locale")
		if locale == "" {
			locale = e.Options.GetString(ctx, "WPLANG", "en_US")
			if locale == "" {
				locale = "en_US"
			}
		}
		loaded := false
		if e.I18n != nil {
			if searchDir != "" {
				loaded = e.I18n.LoadTextDomain(domain, searchDir, locale)
			}
			if !loaded && e.Cfg.ContentDir != "" {
				loaded = e.I18n.LoadTextDomain(domain, e.Cfg.ContentDir+"/languages/plugins", locale) ||
					e.I18n.LoadTextDomain(domain, e.Cfg.ContentDir+"/languages/themes", locale)
			}
			return wrapResp(map[string]any{
				"loaded":  loaded,
				"entries": e.I18n.DumpDomain(domain),
			}, nil)
		}
		return wrapResp(map[string]any{"loaded": false, "entries": map[string]string{}}, nil)

	case "write_upload_file":
		// Zero-trust OCap static asset persistence inside wp-content/uploads/ (e.g. Elementor post-N.css)
		rel := strings.TrimPrefix(strings.ReplaceAll(strArg(p, "rel"), `\`, "/"), "/")
		// Allow atomic temp-file writes (e.g. `base-desktop.css.tmp-Ab12Cd34`) ONLY when the
		// underlying target extension before `.tmp` is in the strict static asset allowlist.
		checkRel := reAtomicTmpSuffix.ReplaceAllString(rel, "")
		ext := strings.ToLower(filepath.Ext(checkRel))
		switch ext {
		case ".css", ".js", ".json", ".svg", ".txt", ".xml", ".map", ".webp", ".png", ".jpg", ".jpeg", ".gif", ".woff", ".woff2":
		default:
			return HostCallResponse{OK: false, Error: "ocap denied: disallowed upload asset extension " + ext}
		}
		if e.Cfg.ContentDir == "" {
			return HostCallResponse{OK: false, Error: "content dir not configured"}
		}
		uploadsRoot := filepath.Join(e.Cfg.ContentDir, "uploads")
		dst, err := security.SafeJoin(uploadsRoot, rel)
		if err != nil {
			return HostCallResponse{OK: false, Error: "invalid upload path"}
		}
		data := strArg(p, "content")
		if len(data) > 4<<20 {
			return HostCallResponse{OK: false, Error: "upload asset exceeds 4MB limit"}
		}
		if noopCoalesce {
			if existing, rErr := os.ReadFile(dst); rErr == nil && bytes.Equal(existing, []byte(data)) {
				if e.MemoCache != nil {
					e.MemoCache.RecordNoopWriteCoalesced()
				}
				return wrapResp(len(data), nil)
			}
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return wrapResp(nil, err)
		}
		if err := os.WriteFile(dst, []byte(data), 0o644); err != nil {
			return wrapResp(nil, err)
		}
		e.Versions.BumpRawDB()
		if noopCoalesce {
			if rc := RequestContextFrom(ctx); rc != nil {
				if ps := rc.CurrentPurityScope(); ps != nil {
					ps.MarkImpure(ImpureFSWrite)
				}
			}
		}
		return wrapResp(len(data), nil)

	case "read_upload_file":
		rel := strings.TrimPrefix(strings.ReplaceAll(strArg(p, "rel"), `\`, "/"), "/")
		if e.Cfg.ContentDir == "" || rel == "" {
			return wrapResp(nil, nil)
		}
		uploadsRoot := filepath.Join(e.Cfg.ContentDir, "uploads")
		dst, err := security.SafeJoin(uploadsRoot, rel)
		if err != nil {
			return wrapResp(nil, nil)
		}
		raw, err := os.ReadFile(dst)
		if err != nil {
			return wrapResp(nil, nil)
		}
		return wrapResp(string(raw), nil)

	case "delete_upload_file":
		rel := strings.TrimPrefix(strings.ReplaceAll(strArg(p, "rel"), `\`, "/"), "/")
		if e.Cfg.ContentDir == "" || rel == "" {
			return wrapResp(false, nil)
		}
		uploadsRoot := filepath.Join(e.Cfg.ContentDir, "uploads")
		dst, err := security.SafeJoin(uploadsRoot, rel)
		if err != nil {
			return wrapResp(false, nil)
		}
		_ = os.Remove(dst)
		return wrapResp(true, nil)

	case "zip_inspect":
		return e.handleZipInspect(p)
	case "zip_read_entry":
		return e.handleZipReadEntry(p)
	case "zip_create":
		return e.handleZipCreate(p)
	case "zip_extract":
		return e.handleZipExtract(p)
	case "gd_inspect":
		return e.handleGDInspect(p)
	case "gd_transform":
		return e.handleGDTransform(p)

	case "locate_block_template":
		var candidates []string
		if rawList, ok := p["templates"].([]any); ok {
			for _, item := range rawList {
				if s := strings.TrimSpace(fmt.Sprint(item)); s != "" {
					candidates = append(candidates, s)
				}
			}
		}
		if fallback := strArg(p, "type"); fallback != "" && len(candidates) == 0 {
			candidates = append(candidates, fallback)
		}
		return wrapResp(e.LocateBlockTemplate(candidates), nil)

	case "read_module_file":
		// Zero-trust read-only bridge for static non-PHP data assets bundled inside wp-content/plugins/ or themes/
		// (e.g. Elementor Font Awesome SVG JSON maps, WooCommerce block.json/i18n JSON, theme.json).
		// Security: strictly jailed inside ContentDir/{plugins,themes} and NEVER serves .php/.phtml/dotfiles.
		rel := strings.TrimPrefix(strings.ReplaceAll(strArg(p, "rel"), `\`, "/"), "/")
		if e.Cfg.ContentDir == "" || rel == "" ||
			(!strings.HasPrefix(rel, "plugins/") && !strings.HasPrefix(rel, "themes/")) ||
			strings.Contains(rel, "/.") || strings.HasPrefix(rel, ".") {
			return wrapResp(nil, nil)
		}
		ext := strings.ToLower(filepath.Ext(rel))
		switch ext {
		case ".json", ".svg", ".css", ".js", ".txt", ".xml", ".csv", ".html", ".htm", ".md", ".map", ".mo", ".po", ".yml", ".yaml":
		default:
			return wrapResp(nil, nil)
		}
		dst, err := security.SafeJoin(e.Cfg.ContentDir, rel)
		if err != nil {
			return wrapResp(nil, nil)
		}
		raw, err := os.ReadFile(dst)
		if err != nil {
			return wrapResp(nil, nil)
		}
		return wrapResp(string(raw), nil)

	case "render_theme_part":
		// Cross-sandbox theme header/footer/part delegation when a plugin template (via template_include,
		// e.g. WooCommerce archive-product.php) calls get_header() / get_footer() / get_sidebar().
		e.mu.RLock()
		rt := e.Runtime
		e.mu.RUnlock()
		if tp, ok := rt.(interface {
			RenderThemePart(ctx context.Context, kind, name string) (string, error)
		}); ok {
			html, err := tp.RenderThemePart(ctx, strArg(p, "kind"), strArg(p, "name"))
			return wrapResp(html, err)
		}
		return wrapResp("", nil)

	default:
		return HostCallResponse{OK: false, Error: "unknown host op: " + req.Op}
	}
}

func wrapResp(data any, err error) HostCallResponse {
	if err != nil {
		return HostCallResponse{OK: false, Error: err.Error()}
	}
	return HostCallResponse{OK: true, Data: data}
}

func strArg(m map[string]any, key string) string {
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	return fmt.Sprint(v)
}

func int64Arg(m map[string]any, key string) int64 {
	v, ok := m[key]
	if !ok || v == nil {
		return 0
	}
	switch x := v.(type) {
	case int64:
		return x
	case int:
		return int64(x)
	case float64:
		return int64(x)
	default:
		n, _ := strconv.ParseInt(fmt.Sprint(v), 10, 64)
		return n
	}
}

func int64SliceArg(m map[string]any, key string) []int64 {
	v, ok := m[key]
	if !ok || v == nil {
		return nil
	}
	raw, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]int64, 0, len(raw))
	for _, item := range raw {
		var n int64
		switch x := item.(type) {
		case int64:
			n = x
		case int:
			n = int64(x)
		case float64:
			n = int64(x)
		default:
			n, _ = strconv.ParseInt(fmt.Sprint(item), 10, 64)
		}
		if n > 0 {
			out = append(out, n)
		}
	}
	return out
}
