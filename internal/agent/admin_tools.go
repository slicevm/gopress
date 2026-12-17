package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/gopress/gopress/internal/auth"
	gpruntime "github.com/gopress/gopress/internal/runtime"
	"github.com/gopress/gopress/internal/security"
)

func (o *Orchestrator) executeAdminTool(ctx context.Context, user *auth.User, mode Mode, name string, args map[string]any) (ToolTrace, *PendingApproval, any) {
	switch name {
	case "admin_xray_traces":
		limit := int(int64Field(args, "limit"))
		if limit <= 0 || limit > 50 {
			limit = 20
		}
		traces := o.engine.RecentTraces()
		if len(traces) > limit {
			traces = traces[len(traces)-limit:]
		}
		data := map[string]any{
			"count":        len(traces),
			"traces":       traces,
			"page_cache":   o.engine.PageCache.Stats(),
			"memo_cache":   o.engine.MemoCache.Stats(),
			"object_cache": o.engine.Cache.Stats(),
		}
		o.logAudit(user, mode, name, "ok", fmt.Sprintf("Inspected %d recent X-Ray traces & cache metrics", len(traces)))
		return ToolTrace{Tool: name, Status: "ok", Summary: fmt.Sprintf("Loaded %d X-Ray trace(s) + L1/Valkey/MemoCache stats", len(traces)), Data: data}, nil, data

	case "admin_list_plugins":
		var sandboxes []gpruntime.SandboxTelemetry
		if o.sandboxMgr != nil {
			sandboxes = o.sandboxMgr.ListSandboxes()
		}
		data := map[string]any{
			"active_plugins": o.engine.ActivePlugins(),
			"sandboxes":      sandboxes,
			"shortcodes":     o.engine.Shortcodes.Tags(),
			"rest_routes":    o.engine.REST.Namespaces(),
		}
		return ToolTrace{Tool: name, Status: "ok", Summary: fmt.Sprintf("%d active plugin(s), %d sandbox(es)", len(o.engine.ActivePlugins()), len(sandboxes)), Data: data}, nil, data

	case "admin_update_ocap_policy":
		slug := strings.TrimSpace(strField(args, "slug"))
		if slug == "" {
			return ToolTrace{Tool: name, Status: "error", Summary: "slug is required"}, nil, map[string]any{"error": "slug is required"}
		}
		bundleDir := o.engine.Cfg.BundleDir
		if bundleDir == "" {
			bundleDir = "bundles"
		}
		modDir, err := security.SafeJoin(filepath.Join(bundleDir, "plugins"), slug)
		if err != nil {
			return ToolTrace{Tool: name, Status: "blocked", Summary: "invalid plugin slug"}, nil, map[string]any{"error": "invalid plugin slug"}
		}
		man, err := gpruntime.LoadModuleManifest(modDir)
		if err != nil {
			return ToolTrace{Tool: name, Status: "error", Summary: "module manifest not found for " + slug}, nil, map[string]any{"error": "module manifest not found: " + err.Error()}
		}
		ap := o.queueApproval(
			user, mode, name,
			fmt.Sprintf("Update SliceVM OCap Policy (%s)", slug),
			"Updates plugin zero-trust capability limits (allow_net, fuel_limit, memory_mb, allow_db_write, allow_mail) and hot-restarts the sandbox.",
			man.OCap,
			args,
			args,
		)
		return ToolTrace{Tool: name, Status: "pending_approval", Summary: "Queued OCap policy update for " + slug}, ap, map[string]any{"pending_approval_id": ap.ID}

	case "admin_purge_caches":
		o.engine.PurgePageCache()
		data := map[string]any{
			"purged":       true,
			"page_cache":   o.engine.PageCache.Stats(),
			"memo_cache":   o.engine.MemoCache.Stats(),
			"object_cache": o.engine.Cache.Stats(),
		}
		o.logAudit(user, mode, name, "ok", "Purged PageCache, MemoCache, and ObjectCache")
		return ToolTrace{Tool: name, Status: "ok", Summary: "Purged PageCache, MemoCache & ObjectCache", Data: data}, nil, data

	case "admin_list_users":
		rows, err := o.engine.WPDB.GetResults(ctx, "SELECT ID, user_login, display_name, user_email, user_registered FROM `"+o.engine.WPDB.MustTable("users")+"` ORDER BY ID ASC LIMIT 100")
		if err != nil {
			return ToolTrace{Tool: name, Status: "error", Summary: err.Error()}, nil, map[string]any{"error": err.Error()}
		}
		users := make([]map[string]any, 0, len(rows))
		for _, r := range rows {
			uid, _ := strconv.ParseInt(fmt.Sprint(r["ID"]), 10, 64)
			var roles []string
			if uid > 0 {
				if u, uErr := o.engine.Auth.GetUserByID(ctx, uid); uErr == nil && u != nil {
					roles = u.Roles
				}
			}
			users = append(users, map[string]any{
				"id":           uid,
				"login":        r["user_login"],
				"display_name": r["display_name"],
				"email":        r["user_email"],
				"roles":        roles,
				"registered":   r["user_registered"],
			})
		}
		return ToolTrace{Tool: name, Status: "ok", Summary: fmt.Sprintf("Listed %d user(s)", len(users)), Data: users}, nil, map[string]any{"count": len(users), "users": users}
	}
	return ToolTrace{Tool: name, Status: "error", Summary: "Unknown admin tool"}, nil, map[string]any{"error": "unknown admin tool"}
}

func (o *Orchestrator) executeApprovedAdminMutation(ctx context.Context, ap *PendingApproval) (any, error) {
	if ap.Tool != "admin_update_ocap_policy" {
		return nil, fmt.Errorf("unsupported admin mutation: %s", ap.Tool)
	}
	slug := strings.TrimSpace(strField(ap.Args, "slug"))
	bundleDir := o.engine.Cfg.BundleDir
	if bundleDir == "" {
		bundleDir = "bundles"
	}
	modDir, err := security.SafeJoin(filepath.Join(bundleDir, "plugins"), slug)
	if err != nil {
		return nil, err
	}
	man, err := gpruntime.LoadModuleManifest(modDir)
	if err != nil {
		return nil, err
	}
	next := man.OCap
	if v, ok := ap.Args["allow_db_write"].(bool); ok {
		next.AllowDBWrite = v
	}
	if v, ok := ap.Args["allow_mail"].(bool); ok {
		next.AllowMail = v
	}
	if v := int64Field(ap.Args, "fuel_limit"); v >= 1_000_000 && v <= 5_000_000_000 {
		next.FuelLimit = uint64(v)
	}
	if v := int64Field(ap.Args, "memory_mb"); v >= 64 && v <= 2048 {
		next.MemoryMB = uint64(v)
	}
	if rawNet, ok := ap.Args["allow_net"].([]any); ok {
		cleanNet := make([]string, 0, len(rawNet))
		for _, item := range rawNet {
			host := strings.TrimSpace(fmt.Sprint(item))
			if host != "" && !strings.ContainsAny(host, " \t\r\n/\\") {
				cleanNet = append(cleanNet, host)
			}
		}
		next.AllowNet = cleanNet
	}
	man.OCap = next
	rawMan, err := json.MarshalIndent(man, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(modDir, "manifest.json"), rawMan, 0o644); err != nil {
		return nil, err
	}
	security.DefaultAudit().Record(security.AuditEvent{
		EventType:  "policy_update",
		PluginSlug: slug,
		Capability: "ocap_policy",
		Target:     fmt.Sprintf("db_write=%v mail=%v net=%v fuel=%d mem=%dMB", next.AllowDBWrite, next.AllowMail, next.AllowNet, next.FuelLimit, next.MemoryMB),
		Action:     "updated",
		Detail:     "AI Admin Agent updated OCap sandbox policy (HITL approved)",
	})
	var tel *gpruntime.SandboxTelemetry
	if o.sandboxMgr != nil {
		if t, sErr := o.sandboxMgr.HotSwapModule(ctx, modDir); sErr == nil {
			tel = t
		}
	}
	return map[string]any{"ok": true, "slug": slug, "ocap": next, "sandbox": tel}, nil
}
