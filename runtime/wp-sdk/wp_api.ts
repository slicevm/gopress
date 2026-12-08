/**
 * @gopress/wp-sdk — General WordPress Core API Surface inside SliceVM
 * Zero cherry-picking: composes modular formatting, posts, template/asset, hook,
 * cache, cron, shortcode, REST, and capability-guarded HTTP/Mail APIs.
 */

import { PhpArray, PhpContext, deref, phpBool, phpInt, phpStr } from "../php-rt/context.ts";
import { HostBridge } from "./bridge.ts";
import { installFormattingAPI } from "./formatting.ts";
import { installPostsAPI } from "./posts.ts";
import { installTemplatesAndAssetsAPI } from "./templates_assets.ts";
import { RequestState, WP_Error, WP_Post, unwrapPrepared } from "./types.ts";

export { WP_Error, WP_Post, wrapPost, type RequestState } from "./types.ts";

export function installWordPressAPI(ctx: PhpContext, bridge: HostBridge, state: RequestState): void {
  // Core WordPress Constants
  ctx.constants.set("ABSPATH", "/var/www/html/");
  ctx.constants.set("WPINC", "wp-includes");
  ctx.constants.set("WP_CONTENT_DIR", "/var/www/html/wp-content");
  ctx.constants.set("WP_PLUGIN_DIR", "/var/www/html/wp-content/plugins");
  ctx.constants.set("WP_CONTENT_URL", `${bridge.cfg.siteUrl}/wp-content`);
  ctx.constants.set("WP_PLUGIN_URL", `${bridge.cfg.siteUrl}/wp-content/plugins`);
  ctx.constants.set("WP_DEBUG", true);
  ctx.constants.set("HOUR_IN_SECONDS", 3600);
  ctx.constants.set("DAY_IN_SECONDS", 86400);
  ctx.constants.set("WEEK_IN_SECONDS", 604800);
  ctx.constants.set("MONTH_IN_SECONDS", 2592000);
  ctx.constants.set("YEAR_IN_SECONDS", 31536000);

  ctx.setGlobal("wp_version", "7.1.5");
  ctx.defineClass("WP_Error", WP_Error);
  ctx.defineClass("WP_Post", WP_Post);

  // Global $wpdb proxy (strict parameterized SQL via GoPress Core)
  const wpdb = {
    prefix: "wp_",
    posts: "wp_posts",
    postmeta: "wp_postmeta",
    options: "wp_options",
    users: "wp_users",
    usermeta: "wp_usermeta",
    terms: "wp_terms",
    term_taxonomy: "wp_term_taxonomy",
    term_relationships: "wp_term_relationships",
    comments: "wp_comments",
    commentmeta: "wp_commentmeta",
    prepare(fmt: string, ...args: any[]) {
      const flat = args.length === 1 && args[0] instanceof PhpArray ? args[0].values() : args;
      return { __prepared: true, sql: phpStr(fmt), args: flat };
    },
    get_results(q: any, output = "OBJECT") {
      const { sql, args } = unwrapPrepared(q);
      const rows = bridge.callHost("wpdb_query", { sql, args, mode: "results" }) ?? [];
      if (output === "ARRAY_A") return PhpArray.from(rows.map((r: any) => PhpArray.from(r)));
      return PhpArray.from(rows);
    },
    get_row(q: any, output = "OBJECT") {
      const { sql, args } = unwrapPrepared(q);
      const row = bridge.callHost("wpdb_query", { sql, args, mode: "row" });
      if (!row) return null;
      return output === "ARRAY_A" ? PhpArray.from(row) : row;
    },
    get_var(q: any) {
      const { sql, args } = unwrapPrepared(q);
      return bridge.callHost("wpdb_query", { sql, args, mode: "var" });
    },
    query(q: any) {
      const { sql, args } = unwrapPrepared(q);
      return bridge.callHost("wpdb_query", { sql, args, mode: "exec" }) ?? 0;
    },
    esc_like(s: string) {
      return phpStr(s).replace(/([%_\\])/g, "\\$1");
    },
  };
  ctx.setGlobal("wpdb", wpdb);

  // Hooks API (Local + O(1) Cross-Sandbox Bridge)
  const addHook = (tag: string, cb: any, priority = 10, acceptedArgs = 1) => {
    bridge.registerHook(phpStr(tag), cb, phpInt(priority) || 10, phpInt(acceptedArgs) || 1);
    return true;
  };
  ctx.defineFn("add_filter", addHook);
  ctx.defineFn("add_action", addHook);
  ctx.defineFn("has_filter", (tag: string) => (bridge.hooks.get(phpStr(tag))?.length ?? 0) > 0);
  ctx.defineFn("has_action", (tag: string) => (bridge.hooks.get(phpStr(tag))?.length ?? 0) > 0);
  ctx.defineFn("did_action", (tag: string) => bridge.didActionCounts.get(phpStr(tag)) ?? 0);
  ctx.defineFn("current_filter", () => bridge.filterStack[bridge.filterStack.length - 1] ?? "");
  ctx.defineFn("doing_filter", (tag?: string) => (tag ? bridge.filterStack.includes(phpStr(tag)) : bridge.filterStack.length > 0));
  ctx.defineFn("doing_action", (tag?: string) => ctx.callFn("doing_filter", tag ? [tag] : []));
  ctx.defineFn("remove_filter", (tag: string, cb: any, priority = 10) => {
    const list = bridge.hooks.get(phpStr(tag));
    if (!list) return false;
    const prio = phpInt(priority) || 10;
    const idx = list.findIndex((r) => r.priority === prio && (r.cb === cb || String(r.cb) === String(cb)));
    if (idx < 0) return false;
    list.splice(idx, 1);
    return true;
  });
  ctx.defineFn("remove_action", (tag: string, cb: any, priority = 10) => ctx.callFn("remove_filter", [tag, cb, priority]));

  ctx.defineFn("apply_filters", (tag: string, value: any, ...args: any[]) => {
    const t = phpStr(tag);
    const list = bridge.hooks.get(t);
    let cur = value;
    if (list && list.length > 0) {
      bridge.filterStack.push(t);
      try {
        for (const rec of list.slice()) {
          const callArgs = [cur, ...args].slice(0, Math.max(1, rec.acceptedArgs));
          const res = ctx.callCallable(rec.cb, callArgs);
          if (res !== undefined) cur = res;
        }
      } finally {
        bridge.filterStack.pop();
      }
    }
    if (bridge.remoteHookTags.has(t)) {
      const plainCur = cur instanceof PhpArray ? cur.toPlain() : cur;
      const plainArgs = args.map((a) => (a instanceof PhpArray ? a.toPlain() : a));
      const remoteRes = bridge.callHost("apply_remote_filters", {
        tag: t,
        value: plainCur,
        args: plainArgs,
        caller: bridge.moduleSlug,
      });
      if (remoteRes && typeof remoteRes === "object" && "value" in remoteRes) {
        cur = cur instanceof PhpArray ? PhpArray.from(remoteRes.value) : remoteRes.value;
      }
    }
    return cur;
  });

  ctx.defineFn("do_action", (tag: string, ...args: any[]) => {
    const t = phpStr(tag);
    bridge.didActionCounts.set(t, (bridge.didActionCounts.get(t) ?? 0) + 1);
    const list = bridge.hooks.get(t);
    if (list && list.length > 0) {
      bridge.filterStack.push(t);
      try {
        for (const rec of list.slice()) {
          const callArgs = args.slice(0, Math.max(0, rec.acceptedArgs));
          ctx.callCallable(rec.cb, callArgs);
        }
      } finally {
        bridge.filterStack.pop();
      }
    }
    if (bridge.remoteHookTags.has(t)) {
      const plainArgs = args.map((a) => (a instanceof PhpArray ? a.toPlain() : a));
      const remoteRes = bridge.callHost("do_remote_action", {
        tag: t,
        args: plainArgs,
        caller: bridge.moduleSlug,
      });
      if (remoteRes && typeof remoteRes === "object" && typeof remoteRes.output === "string" && remoteRes.output) {
        ctx.echo(remoteRes.output);
      }
    }
  });

  // Options, Transients, Object Cache & Native Go WP-Cron
  ctx.defineFn("get_option", (name: string, def: any = false) => {
    const k = phpStr(name);
    if (bridge.optionCache.has(k)) return bridge.optionCache.get(k);
    const res = bridge.callHost("get_option", { name: k, default: def });
    return res === null || res === undefined ? def : res;
  });
  ctx.defineFn("update_option", (name: string, val: any) => {
    const k = phpStr(name);
    bridge.optionCache.set(k, phpStr(val));
    return Boolean(bridge.callHost("update_option", { name: k, value: val instanceof PhpArray ? val.toPlain() : val }));
  });
  ctx.defineFn("add_option", (name: string, val: any) => ctx.callFn("update_option", [name, val]));
  ctx.defineFn("delete_option", (name: string) => {
    const k = phpStr(name);
    bridge.optionCache.delete(k);
    return Boolean(bridge.callHost("delete_option", { name: k }));
  });
  ctx.defineFn("get_transient", (k: string) => bridge.callHost("get_transient", { key: phpStr(k) }) ?? false);
  ctx.defineFn("set_transient", (k: string, v: any, exp = 0) => Boolean(bridge.callHost("set_transient", { key: phpStr(k), value: v instanceof PhpArray ? v.toPlain() : v, expiration: phpInt(exp) })));
  ctx.defineFn("delete_transient", (k: string) => Boolean(bridge.callHost("delete_transient", { key: phpStr(k) })));

  ctx.defineFn("wp_cache_get", (key: string, group = "default", _force = false, foundRef?: any) => {
    const res = bridge.callHost("wp_cache_get", { key: phpStr(key), group: phpStr(group) });
    if (res && typeof res === "object" && res.found) {
      if (foundRef && typeof foundRef === "object" && "v" in foundRef) foundRef.v = true;
      return res.value;
    }
    if (foundRef && typeof foundRef === "object" && "v" in foundRef) foundRef.v = false;
    return false;
  });
  ctx.defineFn("wp_cache_set", (key: string, data: any, group = "default", expire = 0) =>
    Boolean(bridge.callHost("wp_cache_set", { key: phpStr(key), value: data instanceof PhpArray ? data.toPlain() : data, group: phpStr(group), expire: phpInt(expire) }))
  );
  ctx.defineFn("wp_cache_add", (key: string, data: any, group = "default", expire = 0) =>
    Boolean(bridge.callHost("wp_cache_add", { key: phpStr(key), value: data instanceof PhpArray ? data.toPlain() : data, group: phpStr(group), expire: phpInt(expire) }))
  );
  ctx.defineFn("wp_cache_replace", (key: string, data: any, group = "default", expire = 0) =>
    Boolean(bridge.callHost("wp_cache_replace", { key: phpStr(key), value: data instanceof PhpArray ? data.toPlain() : data, group: phpStr(group), expire: phpInt(expire) }))
  );
  ctx.defineFn("wp_cache_delete", (key: string, group = "default") =>
    Boolean(bridge.callHost("wp_cache_delete", { key: phpStr(key), group: phpStr(group) }))
  );
  ctx.defineFn("wp_cache_flush", () => Boolean(bridge.callHost("wp_cache_flush", {})));

  const toArgs = (a: any) => (a instanceof PhpArray ? a.values() : Array.isArray(a) ? a : []);
  ctx.defineFn("wp_schedule_event", (ts: any, rec: string, hook: string, args: any = []) =>
    Boolean(bridge.callHost("wp_schedule_event", { timestamp: phpInt(ts), recurrence: phpStr(rec), hook: phpStr(hook), args: toArgs(args) }))
  );
  ctx.defineFn("wp_schedule_single_event", (ts: any, hook: string, args: any = []) =>
    Boolean(bridge.callHost("wp_schedule_single_event", { timestamp: phpInt(ts), hook: phpStr(hook), args: toArgs(args) }))
  );
  ctx.defineFn("wp_next_scheduled", (hook: string, args: any = []) =>
    bridge.callHost("wp_next_scheduled", { hook: phpStr(hook), args: toArgs(args) }) ?? false
  );
  ctx.defineFn("wp_unschedule_event", (_ts: any, hook: string, args: any = []) =>
    Boolean(bridge.callHost("wp_unschedule_event", { hook: phpStr(hook), args: toArgs(args) }))
  );

  // Shortcodes, Post Types, Taxonomies & REST Routes
  ctx.defineFn("add_shortcode", (tag: string, cb: any) => {
    bridge.registerShortcode(phpStr(tag), cb);
    bridge.callHost("register_shortcode", { tag: phpStr(tag) });
  });
  ctx.defineFn("shortcode_atts", (pairs: any, atts: any) => {
    const out = new PhpArray();
    const def = PhpArray.from(deref(pairs));
    const prov = PhpArray.from(deref(atts));
    for (const [k, v] of def.entries()) out.set(k, prov.has(k) ? prov.get(k) : v);
    return out;
  });
  ctx.defineFn("do_shortcode", (src: string) => {
    let s = phpStr(src);
    if (!s.includes("[")) return s;
    const allTagSet = new Set<string>([...bridge.shortcodes.keys(), ...bridge.remoteShortcodes]);
    if (allTagSet.size === 0) return s;
    const tags = Array.from(allTagSet).map((t) => t.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")).join("|");
    const openRe = new RegExp(`(\\[?)\\[(${tags})((?:\\s[^\\]]*?)?)(/?)\\](\\]?)`, "g");
    let out = "";
    let pos = 0;
    while (pos < s.length) {
      openRe.lastIndex = pos;
      const m = openRe.exec(s);
      if (!m) {
        out += s.slice(pos);
        break;
      }
      out += s.slice(pos, m.index);
      const [full, pre, tag, rawAtts, selfClose, post] = m;
      if (pre === "[" && post === "]") {
        out += full.slice(1, -1);
        pos = m.index + full.length;
        continue;
      }
      let inner = "";
      let nextPos = m.index + full.length;
      if (!selfClose) {
        const closeTag = `[/${tag}]`;
        const closeIdx = s.indexOf(closeTag, nextPos);
        if (closeIdx >= 0) {
          inner = s.slice(nextPos, closeIdx);
          nextPos = closeIdx + closeTag.length;
        }
      }
      const atts = parseShortcodeAtts(rawAtts || "");
      const cb = bridge.shortcodes.get(tag);
      let rendered = full;
      if (cb) {
        rendered = phpStr(ctx.callCallable(cb, [atts, inner, tag]));
      } else if (bridge.remoteShortcodes.has(tag)) {
        const remoteHTML = bridge.callHost("invoke_remote_shortcode", { tag, atts: atts.toPlain(), inner });
        if (typeof remoteHTML === "string") rendered = remoteHTML;
      }
      if (pre === "[") out += "[";
      out += rendered;
      if (post === "]") out += "]";
      pos = nextPos;
    }
    return out;
  });

  ctx.defineFn("register_post_type", (name: string, args: any = new PhpArray()) => {
    const a = PhpArray.from(deref(args));
    bridge.callHost("register_post_type", {
      name: phpStr(name),
      label: phpStr(a.get("label") || name),
      public: phpBool(a.get("public")),
      show_in_rest: phpBool(a.get("show_in_rest")),
      hierarchical: phpBool(a.get("hierarchical")),
    });
    return true;
  });
  ctx.defineFn("register_taxonomy", (name: string, objTypes: any, args: any = new PhpArray()) => {
    const a = PhpArray.from(deref(args));
    const types = objTypes instanceof PhpArray ? objTypes.values().map(phpStr) : [phpStr(objTypes)];
    bridge.callHost("register_taxonomy", {
      name: phpStr(name),
      label: phpStr(a.get("label") || name),
      object_types: types,
      public: phpBool(a.get("public")),
      show_in_rest: phpBool(a.get("show_in_rest")),
    });
    return true;
  });
  ctx.defineFn("register_rest_route", (ns: string, route: string, args: any) => {
    const a = PhpArray.from(deref(args));
    const rawMethods = a.get("methods") ?? "GET";
    const methods = rawMethods instanceof PhpArray ? rawMethods.values().map(phpStr) : phpStr(rawMethods).split(",").map((m) => m.trim());
    const cbId = bridge.registerRestRoute(phpStr(ns), phpStr(route), methods, a.get("callback"));
    bridge.callHost("register_rest_route", { namespace: phpStr(ns), route: phpStr(route), methods, callback_id: cbId });
    return true;
  });

  // Guarded Outbound HTTP, Mail & Nonces
  ctx.defineFn("wp_remote_request", (url: string, args: any = new PhpArray()) => {
    const a = PhpArray.from(deref(args));
    const res = bridge.callHost("wp_remote_request", {
      method: phpStr(a.get("method") || "GET"),
      url: phpStr(url),
      body: phpStr(a.get("body") || ""),
      headers: a.get("headers") instanceof PhpArray ? a.get("headers").toPlain() : {},
    });
    if (!res) return new WP_Error("http_request_failed", "Blocked by capability policy or network error");
    return new PhpArray([
      ["response", new PhpArray([["code", res.status_code ?? 200]])],
      ["body", res.body ?? ""],
      ["headers", PhpArray.from(res.headers ?? {})],
    ]);
  });
  ctx.defineFn("wp_remote_get", (url: string, args: any = new PhpArray()) => ctx.callFn("wp_remote_request", [url, args]));
  ctx.defineFn("wp_remote_post", (url: string, args: any = new PhpArray()) => {
    const a = PhpArray.from(deref(args)).clone();
    a.set("method", "POST");
    return ctx.callFn("wp_remote_request", [url, a]);
  });
  ctx.defineFn("wp_remote_retrieve_body", (res: any) => (res instanceof PhpArray ? phpStr(res.get("body")) : ""));
  ctx.defineFn("wp_remote_retrieve_response_code", (res: any) => (res instanceof PhpArray ? phpInt(res.get("response")?.get?.("code")) : 0));

  ctx.defineFn("wp_mail", (to: any, subject: string, message: string, headers: any = "") => {
    const toList = to instanceof PhpArray ? to.values().map(phpStr) : [phpStr(to)];
    const hdrMap: Record<string, string> = {};
    const rawH = headers instanceof PhpArray ? headers.values().map(phpStr) : phpStr(headers).split(/\r?\n/);
    for (const line of rawH) {
      const idx = line.indexOf(":");
      if (idx > 0) hdrMap[line.slice(0, idx).trim()] = line.slice(idx + 1).trim();
    }
    return Boolean(bridge.callHost("wp_mail", { to: toList, subject: phpStr(subject), message: phpStr(message), headers: hdrMap }));
  });
  ctx.defineFn("wp_create_nonce", (action = "-1") =>
    phpStr(bridge.callHost("wp_create_nonce", { action: phpStr(action), uid: state.user?.id ?? 0, token: "" }))
  );
  ctx.defineFn("wp_verify_nonce", (nonce: string, action = "-1") =>
    phpInt(bridge.callHost("wp_verify_nonce", { nonce: phpStr(nonce), action: phpStr(action), uid: state.user?.id ?? 0, token: "" }))
  );

  // Install focused modular WordPress SDK subsystems
  installFormattingAPI(ctx, bridge, state);
  installPostsAPI(ctx, bridge, state);
  installTemplatesAndAssetsAPI(ctx, bridge, state);
}

function parseShortcodeAtts(text: string): PhpArray {
  const out = new PhpArray();
  const re = /([\w-]+)\s*=\s*"([^"]*)"|([\w-]+)\s*=\s*'([^']*)'|([\w-]+)\s*=\s*([^\s'"]+)|"([^"]*)"|'([^']*)'|(\S+)/g;
  let m: RegExpExecArray | null;
  let idx = 0;
  while ((m = re.exec(text)) !== null) {
    if (m[1]) out.set(m[1].toLowerCase(), m[2]);
    else if (m[3]) out.set(m[3].toLowerCase(), m[4]);
    else if (m[5]) out.set(m[5].toLowerCase(), m[6]);
    else if (m[7]) out.set(idx++, m[7]);
    else if (m[8]) out.set(idx++, m[8]);
    else if (m[9]) out.set(idx++, m[9]);
  }
  return out;
}
