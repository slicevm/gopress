/**
 * @gopress/wp-sdk — General WordPress Core API Surface inside SliceVM
 * Zero cherry-picking: composes modular formatting, posts, template/asset, hook,
 * cache, cron, shortcode, REST, and capability-guarded HTTP/Mail APIs.
 */

import { PhpArray, PhpContext, PhpExitSignal, deref, isSerialized, phpBool, phpInt, phpMarkByRef, phpSerialize, phpStr, phpUnserialize } from "../php-rt/context.ts";
import { jsProfOn, profAdd, profCount, profNow } from "../php-rt/prof.ts";
import { HostBridge } from "./bridge.ts";
import { installBlocksAPI } from "./blocks.ts";
import { installFormattingAPI } from "./formatting.ts";
import { installPostsAPI } from "./posts.ts";
import { installRewriteAPI } from "./rewrite.ts";
import { installSettingsAndMetaAPI } from "./settings_meta.ts";
import { installTemplatesAndAssetsAPI } from "./templates_assets.ts";
import { installUsersAndMediaAPI } from "./users_media.ts";
import { installZipAndGDExtensions } from "../php-rt/ext_zip_gd.ts";
import { RequestState, WP_Error, WP_Post, WP_Post_Type, WP_Taxonomy, escapeSqlString, formatWpdbPrepare, unwrapPrepared } from "./types.ts";

export { WP_Error, WP_Post, wrapPost, type RequestState } from "./types.ts";

export function installWordPressAPI(ctx: PhpContext, bridge: HostBridge, state: RequestState): void {
  // Core WordPress Constants
  ctx.constants.set("ABSPATH", "/var/www/html/");
  ctx.constants.set("WPINC", "wp-includes");
  ctx.constants.set("WP_CONTENT_DIR", "/var/www/html/wp-content");
  ctx.constants.set("WP_PLUGIN_DIR", "/var/www/html/wp-content/plugins");
  ctx.constants.set("WPMU_PLUGIN_DIR", "/var/www/html/wp-content/mu-plugins");
  ctx.constants.set("WPINC", "wp-includes");
  ctx.constants.set("WP_CONTENT_URL", `${bridge.cfg.siteUrl}/wp-content`);
  ctx.constants.set("WP_PLUGIN_URL", `${bridge.cfg.siteUrl}/wp-content/plugins`);
  ctx.constants.set("WP_DEBUG", true);
  ctx.constants.set("WP_MEMORY_LIMIT", "256M");
  ctx.constants.set("WP_MAX_MEMORY_LIMIT", "512M");
  ctx.constants.set("MINUTE_IN_SECONDS", 60);
  ctx.constants.set("HOUR_IN_SECONDS", 3600);
  ctx.constants.set("DAY_IN_SECONDS", 86400);
  ctx.constants.set("WEEK_IN_SECONDS", 604800);
  ctx.constants.set("MONTH_IN_SECONDS", 2592000);
  ctx.constants.set("YEAR_IN_SECONDS", 31536000);
  ctx.constants.set("KB_IN_BYTES", 1024);
  ctx.constants.set("MB_IN_BYTES", 1048576);
  ctx.constants.set("GB_IN_BYTES", 1073741824);
  ctx.constants.set("TB_IN_BYTES", 1099511627776);
  const cookieHash = phpStr(ctx.callFn("md5", [bridge.cfg.siteUrl]));
  ctx.constants.set("COOKIEHASH", cookieHash);
  ctx.constants.set("COOKIEPATH", "/");
  ctx.constants.set("SITECOOKIEPATH", "/");
  ctx.constants.set("ADMIN_COOKIE_PATH", "/wp-admin");
  ctx.constants.set("PLUGINS_COOKIE_PATH", "/wp-content/plugins");
  ctx.constants.set("COOKIE_DOMAIN", "");
  ctx.constants.set("USER_COOKIE", `wordpressuser_${cookieHash}`);
  ctx.constants.set("PASS_COOKIE", `wordpresspass_${cookieHash}`);
  ctx.constants.set("AUTH_COOKIE", `wordpress_${cookieHash}`);
  ctx.constants.set("SECURE_AUTH_COOKIE", `wordpress_sec_${cookieHash}`);
  ctx.constants.set("LOGGED_IN_COOKIE", `wordpress_logged_in_${cookieHash}`);

  ctx.setGlobal("wp_version", "7.1.5");
  ctx.setGlobal("blog_id", 1);
  ctx.defineClass("WP_Error", WP_Error);
  ctx.defineClass("WP_Post", WP_Post);
  ctx.defineClass("WP_Post_Type", WP_Post_Type);
  ctx.defineClass("WP_Taxonomy", WP_Taxonomy);

  // Global $wpdb proxy (strict parameterized SQL via GoPress Core, canonical `class wpdb` instance)
  class WpdbProxy {
    static __php_meta = { n: "wpdb", p: "", i: [], f: 0, file: "", m: {}, pr: {} };
    [key: string]: any;
    constructor(props: Record<string, any>) {
      Object.assign(this, props);
    }
  }
  ctx.defineClass("wpdb", WpdbProxy);
  const wpdb: Record<string, any> = new WpdbProxy({
    prefix: "wp_",
    base_prefix: "wp_",
    blog_prefix: "wp_",
    blogid: 1,
    siteid: 1,
    dbname: "wordpress",
    is_mysql: true,
    ready: true,
    use_mysqli: true,
    dbh: {},
    insert_id: 0,
    num_rows: 0,
    rows_affected: 0,
    last_error: "",
    last_query: "",
    last_result: new PhpArray(),
    charset: "utf8mb4",
    collate: "utf8mb4_unicode_520_ci",
    posts: "wp_posts",
    postmeta: "wp_postmeta",
    options: "wp_options",
    users: "wp_users",
    usermeta: "wp_usermeta",
    terms: "wp_terms",
    term_taxonomy: "wp_term_taxonomy",
    term_relationships: "wp_term_relationships",
    termmeta: "wp_termmeta",
    comments: "wp_comments",
    commentmeta: "wp_commentmeta",
    links: "wp_links",
    prepare(fmt: string, ...args: any[]) {
      const flat = args.length === 1 && args[0] instanceof PhpArray ? args[0].values() : args;
      return formatWpdbPrepare(phpStr(fmt), flat);
    },
    get_results(q: any, output = "OBJECT") {
      const { sql, args } = unwrapPrepared(q);
      wpdb.last_query = sql;
      wpdb.last_error = "";
      const rows = bridge.callHost("wpdb_query", { sql, args, mode: "results" }) ?? [];
      const arrRows = Array.isArray(rows) ? rows : [];
      wpdb.num_rows = arrRows.length;
      wpdb.last_result = PhpArray.from(arrRows);
      if (output === "ARRAY_A") return PhpArray.from(arrRows.map((r: any) => PhpArray.from(r)));
      if (output === "ARRAY_N") return PhpArray.from(arrRows.map((r: any) => PhpArray.from(Object.values(r ?? {}))));
      if (output === "OBJECT_K") {
        const out = new PhpArray();
        for (const r of arrRows) {
          const vals = Object.values(r ?? {});
          if (vals.length > 0) out.set(vals[0] as any, r);
        }
        return out;
      }
      return PhpArray.from(arrRows);
    },
    get_row(q: any, output = "OBJECT", y = 0) {
      const { sql, args } = unwrapPrepared(q);
      wpdb.last_query = sql;
      wpdb.last_error = "";
      const rowIdx = phpInt(y);
      let row: any;
      if (rowIdx === 0) {
        row = bridge.callHost("wpdb_query", { sql, args, mode: "row" });
      } else {
        const rows = bridge.callHost("wpdb_query", { sql, args, mode: "results" }) ?? [];
        row = Array.isArray(rows) ? rows[rowIdx] ?? null : null;
      }
      wpdb.num_rows = row ? 1 : 0;
      wpdb.last_result = row ? PhpArray.from([row]) : new PhpArray();
      if (!row) return null;
      if (output === "ARRAY_A") return PhpArray.from(row);
      if (output === "ARRAY_N") return PhpArray.from(Object.values(row));
      return row;
    },
    get_col(q: any, x = 0) {
      const { sql, args } = unwrapPrepared(q);
      wpdb.last_query = sql;
      wpdb.last_error = "";
      const rows = bridge.callHost("wpdb_query", { sql, args, mode: "results" }) ?? [];
      const arrRows = Array.isArray(rows) ? rows : [];
      wpdb.num_rows = arrRows.length;
      wpdb.last_result = PhpArray.from(arrRows);
      const idx = phpInt(x);
      return PhpArray.from(arrRows.map((r: any) => Object.values(r ?? {})[idx] ?? null));
    },
    get_var(q: any, x = 0, y = 0) {
      const { sql, args } = unwrapPrepared(q);
      wpdb.last_query = sql;
      wpdb.last_error = "";
      const colIdx = phpInt(x);
      const rowIdx = phpInt(y);
      if (colIdx === 0 && rowIdx === 0) {
        return bridge.callHost("wpdb_query", { sql, args, mode: "var" });
      }
      const rows = bridge.callHost("wpdb_query", { sql, args, mode: "results" }) ?? [];
      if (!Array.isArray(rows) || !rows[rowIdx]) return null;
      return Object.values(rows[rowIdx])[colIdx] ?? null;
    },
    query(q: any) {
      const { sql, args } = unwrapPrepared(q);
      wpdb.last_query = sql;
      wpdb.last_error = "";
      const res = bridge.callHost("wpdb_query", { sql, args, mode: "exec" });
      if (!/^\s*(SELECT|SHOW|DESCRIBE|DESC|EXPLAIN)\b/i.test(sql)) {
        bridge.reqReadCache.clear();
      }
      if (res === null || res === undefined) {
        wpdb.last_error = bridge.lastError || "";
        return false;
      }
      if (typeof res === "object") {
        wpdb.rows_affected = Number(res.rows_affected) || 0;
        wpdb.num_rows = Array.isArray(res.rows) ? res.rows.length : 0;
        if (Array.isArray(res.rows)) wpdb.last_result = PhpArray.from(res.rows);
        if (res.insert_id) wpdb.insert_id = Number(res.insert_id) || 0;
        return wpdb.rows_affected;
      }
      wpdb.rows_affected = Number(res) || 0;
      return wpdb.rows_affected;
    },
    insert(table: string, data: any) {
      const plain = data instanceof PhpArray ? data.toPlain() : (data || {});
      const id = bridge.callHost("wpdb_insert", { table: phpStr(table), data: plain });
      bridge.reqReadCache.clear();
      if (id === null || id === undefined) {
        wpdb.last_error = bridge.lastError || "";
        return false;
      }
      wpdb.insert_id = Number(id) || 0;
      wpdb.rows_affected = 1;
      return 1;
    },
    replace(table: string, data: any) {
      const plain = data instanceof PhpArray ? data.toPlain() : (data || {});
      const res = bridge.callHost("wpdb_replace", { table: phpStr(table), data: plain });
      bridge.reqReadCache.clear();
      if (res === null || res === undefined) {
        wpdb.last_error = bridge.lastError || "";
        return false;
      }
      wpdb.rows_affected = Number(res.rows_affected ?? 1) || 1;
      if (res.insert_id) wpdb.insert_id = Number(res.insert_id) || 0;
      return wpdb.rows_affected;
    },
    update(table: string, data: any, where: any) {
      const plainData = data instanceof PhpArray ? data.toPlain() : (data || {});
      const plainWhere = where instanceof PhpArray ? where.toPlain() : (where || {});
      const aff = bridge.callHost("wpdb_update", { table: phpStr(table), data: plainData, where: plainWhere });
      bridge.reqReadCache.clear();
      if (aff === null || aff === undefined) {
        wpdb.last_error = bridge.lastError || "";
        return false;
      }
      wpdb.rows_affected = Number(aff) || 0;
      return wpdb.rows_affected;
    },
    delete(table: string, where: any) {
      const plainWhere = where instanceof PhpArray ? where.toPlain() : (where || {});
      const aff = bridge.callHost("wpdb_delete", { table: phpStr(table), where: plainWhere });
      bridge.reqReadCache.clear();
      if (aff === null || aff === undefined) {
        wpdb.last_error = bridge.lastError || "";
        return false;
      }
      wpdb.rows_affected = Number(aff) || 0;
      return wpdb.rows_affected;
    },
    esc_like(s: string) {
      return phpStr(s).replace(/([%_\\])/g, "\\$1");
    },
    _real_escape(s: any) {
      return escapeSqlString(phpStr(s));
    },
    escape(s: any) {
      return escapeSqlString(phpStr(s));
    },
    get_charset_collate() {
      return "DEFAULT CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_520_ci";
    },
    _cachedDbVersion: "",
    db_version() {
      if (!wpdb._cachedDbVersion) {
        wpdb._cachedDbVersion = phpStr(bridge.callHost("wpdb_db_version", {}) || "11.4.0");
      }
      return wpdb._cachedDbVersion;
    },
    db_server_info() {
      return wpdb.db_version();
    },
    has_cap(cap: string) {
      const c = phpStr(cap).toLowerCase();
      return ["collation", "group_concat", "subqueries", "set_charset", "utf8mb4", "utf8mb4_520", "identifier_placeholders"].includes(c);
    },
    // In WordPress Core, $wpdb->tables is BOTH a property array of table names AND a method $wpdb->tables($scope)
    tables: PhpArray.from(["posts", "comments", "links", "options", "postmeta", "terms", "term_taxonomy", "term_relationships", "termmeta", "commentmeta"]),
    __m_tables(scope = "all", prefix = true) {
      const pre = phpBool(prefix) ? wpdb.prefix : "";
      const out = new PhpArray();
      const base = wpdb.tables instanceof PhpArray ? wpdb.tables.values().map(phpStr) : ["posts", "comments", "links", "options", "postmeta", "terms", "term_taxonomy", "term_relationships", "termmeta", "commentmeta"];
      const globalT = ["users", "usermeta"];
      const list = scope === "global" ? globalT : scope === "blog" ? base : [...globalT, ...base];
      for (const t of list) out.set(t, pre + t);
      return out;
    },
    get_blog_prefix(_blogId?: any) {
      return wpdb.prefix;
    },
    set_prefix(prefix: string) {
      const old = wpdb.prefix;
      wpdb.prefix = phpStr(prefix);
      wpdb.blog_prefix = wpdb.prefix;
      return old;
    },
    flush() {
      wpdb.last_result = new PhpArray();
      wpdb.last_query = "";
      wpdb.last_error = "";
      wpdb.num_rows = 0;
    },
    check_connection() { return true; },
    suppress_errors(_s = true) { return false; },
    show_errors() { return false; },
    hide_errors() { return false; },
    placeholder_escape() { return "{gopress_pct}"; },
    remove_placeholder_escape(q: string) { return phpStr(q).replace(/\{gopress_pct\}/g, "%"); },
  });
  ctx.setGlobal("wpdb", wpdb);

  // WordPress dbDelta() schema installer + virtual wp-admin/includes/*.php core stubs
  ctx.defineFn("dbDelta", (queries: any = "", execute = true) => {
    const qList = queries instanceof PhpArray ? queries.values().map(phpStr) : [phpStr(queries)];
    const res = bridge.callHost("db_delta", { queries: qList, execute: phpBool(execute) });
    return res && typeof res === "object" ? PhpArray.from(res) : new PhpArray();
  });
  for (const coreInc of [
    "wp-admin/includes/upgrade.php",
    "wp-admin/includes/plugin.php",
    "wp-admin/includes/file.php",
    "wp-admin/includes/media.php",
    "wp-admin/includes/image.php",
    "wp-admin/includes/taxonomy.php",
    "wp-admin/includes/misc.php",
    "wp-admin/includes/template.php",
    "wp-admin/includes/screen.php",
    "wp-admin/includes/class-wp-list-table.php",
    "wp-includes/pluggable.php",
  ]) {
    if (!ctx.modules.has(coreInc)) {
      ctx.registerModule(coreInc, () => 1);
    }
  }

  // WordPress standard shorthand return callbacks
  ctx.defineFn("__return_true", () => true);
  ctx.defineFn("__return_false", () => false);
  ctx.defineFn("__return_zero", () => 0);
  ctx.defineFn("__return_empty_array", () => new PhpArray());
  ctx.defineFn("__return_empty_string", () => "");
  ctx.defineFn("__return_null", () => null);

  // Hooks API (Local + O(1) Cross-Sandbox Bridge + Canonical $GLOBALS['wp_filter'] / WP_Hook sync)
  class WP_Hook {
    callbacks: PhpArray = new PhpArray();
    has_filters(): boolean { return this.callbacks.length > 0; }
    __m_has_filters(): boolean { return this.callbacks.length > 0; }
  }
  if (!ctx.classes.has("wp_hook")) {
    ctx.defineClass("WP_Hook", WP_Hook);
  }
  const wpFilterGlobal = new PhpArray();
  ctx.setGlobal("wp_filter", wpFilterGlobal);
  ctx.setGlobal("merged_filters", new PhpArray());
  ctx.setGlobal("wp_current_filter", new PhpArray());

  const syncWpFilter = (tag: string) => {
    const list = bridge.hooks.get(tag);
    if (!list || list.length === 0) {
      wpFilterGlobal.unset(tag);
      return;
    }
    let hookObj = wpFilterGlobal.get(tag);
    if (!hookObj || !(hookObj instanceof WP_Hook)) {
      hookObj = new WP_Hook();
      wpFilterGlobal.set(tag, hookObj);
    }
    const cbs = new PhpArray();
    for (const r of list) {
      let bucket = cbs.get(r.priority);
      if (!(bucket instanceof PhpArray)) {
        bucket = new PhpArray();
        cbs.set(r.priority, bucket);
      }
      bucket.set(r.id, PhpArray.from({ function: r.cb, accepted_args: r.acceptedArgs }));
    }
    hookObj.callbacks = cbs;
  };

  const addHook = (tag: string, cb: any, priority = 10, acceptedArgs = 1) => {
    const t = phpStr(tag);
    const prio = priority === undefined || priority === null ? 10 : phpInt(priority);
    const nargs = acceptedArgs === undefined || acceptedArgs === null ? 1 : phpInt(acceptedArgs);
    const resolvedFn = typeof cb === "function" ? cb : (cb instanceof PhpArray ? ctx.resolveCallable(cb) : undefined);
    bridge.registerHook(t, cb, prio, nargs, resolvedFn);
    syncWpFilter(t);
    return true;
  };
  ctx.defineFn("add_filter", addHook);
  ctx.defineFn("add_action", addHook);
  const matchCb = (a: any, b: any): boolean => {
    if (a === b) return true;
    if (a instanceof PhpArray && b instanceof PhpArray) {
      return a.get(0) === b.get(0) && phpStr(a.get(1)) === phpStr(b.get(1));
    }
    if (typeof a === "string" && typeof b === "string") return a.toLowerCase() === b.toLowerCase();
    return false;
  };
  const hasHook = (tag: string, cb: any = false) => {
    const list = bridge.hooks.get(phpStr(tag));
    if (!list || list.length === 0) return false;
    if (cb === false || cb === undefined || cb === null) return true;
    const found = list.find((r) => matchCb(r.cb, cb));
    return found ? found.priority : false;
  };
  ctx.defineFn("has_filter", hasHook);
  ctx.defineFn("has_action", hasHook);
  ctx.defineFn("did_action", (tag: string) => bridge.didActionCounts.get(phpStr(tag)) ?? 0);
  ctx.defineFn("current_filter", () => bridge.filterStack[bridge.filterStack.length - 1] ?? "");
  ctx.defineFn("doing_filter", (tag?: string) => (tag ? bridge.filterStack.includes(phpStr(tag)) : bridge.filterStack.length > 0));
  ctx.defineFn("doing_action", (tag?: string) => ctx.callFn("doing_filter", tag ? [tag] : []));
  ctx.defineFn("remove_filter", (tag: string, cb: any, priority = 10) => {
    const t = phpStr(tag);
    const list = bridge.hooks.get(t);
    if (!list) return false;
    const prio = priority === undefined || priority === null ? 10 : phpInt(priority);
    const idx = list.findIndex((r) => r.priority === prio && (matchCb(r.cb, cb) || String(r.cb) === String(cb)));
    if (idx < 0) return false;
    // Copy-on-write replace so in-flight apply_filters/do_action loops never mutate or need .slice()!
    const next = list.slice();
    next.splice(idx, 1);
    bridge.hooks.set(t, next);
    syncWpFilter(t);
    return true;
  });
  ctx.defineFn("remove_action", (tag: string, cb: any, priority = 10) => ctx.callFn("remove_filter", [tag, cb, priority]));
  ctx.defineFn("remove_all_filters", (tag: string, priority?: any) => {
    const t = phpStr(tag);
    if (priority === undefined || priority === false) {
      bridge.hooks.delete(t);
    } else {
      const list = bridge.hooks.get(t);
      if (list) bridge.hooks.set(t, list.filter((r) => r.priority !== phpInt(priority)));
    }
    syncWpFilter(t);
    return true;
  });
  ctx.defineFn("remove_all_actions", (tag: string, priority?: any) => ctx.callFn("remove_all_filters", [tag, priority]));
  ctx.defineFn("did_filter", (tag: string) => bridge.didActionCounts.get(phpStr(tag)) ?? 0);
  ctx.defineFn("apply_filters_ref_array", (tag: string, args: any) => {
    const list = PhpArray.from(deref(args)).values();
    return ctx.callFn("apply_filters", [tag, ...list]);
  });
  ctx.defineFn("do_action_ref_array", (tag: string, args: any) => {
    const list = PhpArray.from(deref(args)).values();
    return ctx.callFn("do_action", [tag, ...list]);
  });
  ctx.defineFn("apply_filters_deprecated", (tag: string, args: any, _version = "", _replacement = "", _message = "") => {
    const list = PhpArray.from(deref(args)).values();
    if (!ctx.callFn("has_filter", [tag])) return list.length > 0 ? list[0] : null;
    return ctx.callFn("apply_filters", [tag, ...list]);
  });
  ctx.defineFn("do_action_deprecated", (tag: string, args: any, _version = "", _replacement = "", _message = "") => {
    if (!ctx.callFn("has_action", [tag])) return;
    const list = PhpArray.from(deref(args)).values();
    ctx.callFn("do_action", [tag, ...list]);
  });

  // Only values that survive JSON IPC without losing PHP class prototypes/methods
  // (primitives, PhpArray, Array, plain objects) may cross sandbox boundaries via
  // apply_remote_filters / do_remote_action. Live PHP objects like WP_REST_Response,
  // WP_Query, WP_Error, or WC_Product must stay intact inside their owning sandbox.
  const isCrossSandboxSerializable = (v: any): boolean => {
    const d = deref(v);
    if (d === null || d === undefined) return true;
    const t = typeof d;
    if (t === "boolean" || t === "number" || t === "string") return true;
    if (t !== "object") return false;
    if (d instanceof PhpArray || Array.isArray(d)) return true;
    const proto = Object.getPrototypeOf(d);
    return proto === Object.prototype || proto === null;
  };
  const toCrossSandboxArg = (v: any): any => {
    const d = deref(v);
    if (d instanceof PhpArray) return d.toPlain();
    return isCrossSandboxSerializable(d) ? d : null;
  };

  ctx.defineFn("apply_filters", (tag: string, value: any, ...args: any[]) => {
    const t = typeof tag === "string" ? tag : phpStr(tag);
    const list = bridge.hooks.get(t);
    const hasLocal = list !== undefined && list.length > 0;
    const hasRemote = bridge.remoteHookTags.has(t);
    if (!hasLocal && !hasRemote) {
      if (jsProfOn) profCount("wp.apply_filters_empty");
      return value;
    }
    const t0 = jsProfOn ? profNow() : 0;
    let cur = value;
    if (hasLocal) {
      bridge.filterStack.push(t);
      try {
        // `list` is copy-on-write on add/remove, so iterating `list` directly is 100% re-entrancy safe!
        const nArgs = args.length;
        for (let i = 0; i < list.length; i++) {
          const rec = list[i];
          const maxA = rec.acceptedArgs > 1 ? rec.acceptedArgs : 1;
          let fn = rec.fn;
          if (fn === undefined) {
            fn = ctx.resolveCallable(rec.cb);
            if (fn) rec.fn = fn;
          }
          let res: any;
          if (fn) {
            if (maxA === 1 || nArgs === 0) res = fn(cur);
            else if (maxA === 2 || nArgs === 1) res = fn(cur, args[0]);
            else if (maxA === 3 || nArgs === 2) res = fn(cur, args[0], args[1]);
            else if (maxA === 4 || nArgs === 3) res = fn(cur, args[0], args[1], args[2]);
            else res = fn(cur, ...args.slice(0, maxA - 1));
          } else {
            const callArgs = maxA === 1 || nArgs === 0 ? [cur] : [cur, ...args].slice(0, maxA);
            res = ctx.callCallable(rec.cb, callArgs);
          }
          if (res !== undefined) cur = res;
        }
      } catch (e: any) {
        if (e && typeof e === "object" && !(e instanceof PhpExitSignal) && !e.__gpHook) {
          e.__gpHook = t;
        }
        throw e;
      } finally {
        bridge.filterStack.pop();
      }
    }
    if (hasRemote && isCrossSandboxSerializable(cur)) {
      const plainCur = cur instanceof PhpArray ? cur.toPlain() : cur;
      const plainArgs = args.map(toCrossSandboxArg);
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
    if (jsProfOn) profAdd("wp.apply_filters_hit", profNow() - t0);
    return cur;
  });

  ctx.defineFn("do_action", (tag: string, ...args: any[]) => {
    const t = typeof tag === "string" ? tag : phpStr(tag);
    bridge.didActionCounts.set(t, (bridge.didActionCounts.get(t) ?? 0) + 1);
    const list = bridge.hooks.get(t);
    const hasLocal = list !== undefined && list.length > 0;
    const hasRemote = bridge.remoteHookTags.has(t);
    if (!hasLocal && !hasRemote) {
      return;
    }
    if (hasLocal) {
      bridge.filterStack.push(t);
      try {
        const nArgs = args.length;
        for (let i = 0; i < list.length; i++) {
          const rec = list[i];
          const maxA = rec.acceptedArgs > 0 ? rec.acceptedArgs : 0;
          let fn = rec.fn;
          if (fn === undefined) {
            fn = ctx.resolveCallable(rec.cb);
            if (fn) rec.fn = fn;
          }
          if (fn) {
            if (maxA === 0 || nArgs === 0) fn();
            else if (maxA === 1 || nArgs === 1) fn(args[0]);
            else if (maxA === 2 || nArgs === 2) fn(args[0], args[1]);
            else if (maxA === 3 || nArgs === 3) fn(args[0], args[1], args[2]);
            else fn(...(nArgs <= maxA ? args : args.slice(0, maxA)));
          } else {
            const callArgs = maxA === 0 || nArgs === 0 ? [] : (nArgs <= maxA ? args : args.slice(0, maxA));
            ctx.callCallable(rec.cb, callArgs);
          }
        }
      } catch (e: any) {
        if (e && typeof e === "object" && !(e instanceof PhpExitSignal) && !e.__gpHook) {
          e.__gpHook = t;
        }
        throw e;
      } finally {
        bridge.filterStack.pop();
      }
    }
    if (hasRemote) {
      const plainArgs = args.map(toCrossSandboxArg);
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
  const toPhpRecursive = (v: any): any => {
    if (v === null || v === undefined || typeof v !== "object") return v;
    if (v instanceof PhpArray) return v;
    if (Array.isArray(v)) {
      const out = new PhpArray();
      for (const item of v) out.push(toPhpRecursive(item));
      return out;
    }
    const out = new PhpArray();
    for (const [k, val] of Object.entries(v)) out.set(k, toPhpRecursive(val));
    return out;
  };
  ctx.defineFn("get_option", (name: string, def: any = false) => {
    const k = phpStr(name);
    if (bridge.decodedOptionCache.has(k)) {
      const cached = bridge.decodedOptionCache.get(k);
      return cached instanceof PhpArray ? cached.clone() : cached;
    }
    if (bridge.optionCache.has(k)) {
      const raw = bridge.optionCache.get(k)!;
      if (!isSerialized(raw)) return raw;
      try {
        const u = phpUnserialize(raw);
        if (u.ok) {
          bridge.decodedOptionCache.set(k, u.value);
          return u.value instanceof PhpArray ? u.value.clone() : u.value;
        }
      } catch {
        // Fall through to host RPC if complex serialized payload
      }
    }
    if (bridge.missingOptionCache.has(k)) return def;
    const res = bridge.callHost("get_option", { name: k, default: null });
    if (res === null || res === undefined) {
      bridge.missingOptionCache.add(k);
      return def;
    }
    const wrapped = typeof res === "object" ? toPhpRecursive(res) : res;
    bridge.decodedOptionCache.set(k, wrapped);
    return wrapped instanceof PhpArray ? wrapped.clone() : wrapped;
  });
  ctx.defineFn("update_option", (name: string, val: any) => {
    const k = phpStr(name);
    bridge.optionCache.delete(k);
    bridge.missingOptionCache.delete(k);
    bridge.decodedOptionCache.set(k, val instanceof PhpArray ? val.clone() : val);
    return Boolean(bridge.callHost("update_option", { name: k, value: val instanceof PhpArray ? val.toPlain() : val }));
  });
  ctx.defineFn("add_option", (name: string, val: any = "", _deprecated = "", autoload = "yes") => {
    const k = phpStr(name);
    const added = Boolean(
      bridge.callHost("add_option", {
        name: k,
        value: val instanceof PhpArray ? val.toPlain() : val,
        autoload: phpStr(autoload),
      })
    );
    if (added) {
      bridge.optionCache.delete(k);
      bridge.missingOptionCache.delete(k);
      bridge.decodedOptionCache.set(k, val instanceof PhpArray ? val.clone() : val);
    }
    return added;
  });
  ctx.defineFn("delete_option", (name: string) => {
    const k = phpStr(name);
    bridge.optionCache.delete(k);
    bridge.decodedOptionCache.delete(k);
    bridge.missingOptionCache.add(k);
    return Boolean(bridge.callHost("delete_option", { name: k }));
  });
  ctx.defineFn("get_site_option", (name: string, def: any = false) => ctx.callFn("get_option", [name, def]));
  ctx.defineFn("get_network_option", (_netId: any, name: string, def: any = false) => ctx.callFn("get_option", [name, def]));
  const encodeCacheVal = (v: any): any => {
    const d = deref(v);
    if (d === null || d === undefined || typeof d !== "object") return d;
    if (d instanceof PhpArray) return { __gp_phpser: phpSerialize(d) };
    // Live PHP class instance (e.g. WC_Order, WP_Post, stdClass): serialize with PHP class metadata
    return { __gp_phpser: phpSerialize(d) };
  };
  const toPhpValue = (v: any): any => {
    if (v === null || v === undefined || typeof v !== "object") return v;
    if (v instanceof PhpArray) return v;
    if (Array.isArray(v)) {
      const a = new PhpArray();
      for (let i = 0; i < v.length; i++) a.set(i, toPhpValue(v[i]));
      return a;
    }
    const a = new PhpArray();
    for (const [k, val] of Object.entries(v)) a.set(k, toPhpValue(val));
    return a;
  };
  const decodeCacheVal = (v: any): any => {
    if (v && typeof v === "object" && typeof v.__gp_phpser === "string") {
      return ctx.callFn("unserialize", [v.__gp_phpser]);
    }
    if (typeof v === "string") {
      return ctx.callFn("maybe_unserialize", [v]);
    }
    if (v && typeof v === "object") {
      return toPhpValue(v);
    }
    return v;
  };
  ctx.defineFn("wp_using_ext_object_cache", () => true);
  ctx.defineFn("get_transient", (k: string) => {
    const key = phpStr(k);
    const ck = `trans:${key}`;
    if (bridge.reqReadCache.has(ck)) return bridge.reqReadCache.get(ck);
    const raw = bridge.callHost("get_transient", { key });
    const val = raw === null || raw === undefined || raw === false ? false : decodeCacheVal(raw);
    bridge.reqReadCache.set(ck, val);
    return val;
  });
  ctx.defineFn("set_transient", (k: string, v: any, exp = 0) => {
    const key = phpStr(k);
    bridge.reqReadCache.delete(`trans:${key}`);
    return Boolean(bridge.callHost("set_transient", { key, value: encodeCacheVal(v), expiration: phpInt(exp) }));
  });
  ctx.defineFn("delete_transient", (k: string) => {
    const key = phpStr(k);
    bridge.reqReadCache.delete(`trans:${key}`);
    return Boolean(bridge.callHost("delete_transient", { key }));
  });
  ctx.defineFn("get_site_transient", (k: string) => ctx.callFn("get_transient", [`site_${phpStr(k)}`]));
  ctx.defineFn("set_site_transient", (k: string, v: any, exp = 0) => ctx.callFn("set_transient", [`site_${phpStr(k)}`, v, exp]));
  ctx.defineFn("delete_site_transient", (k: string) => ctx.callFn("delete_transient", [`site_${phpStr(k)}`]));
  const cacheL1Key = (group: string, key: string) => `${group || "default"}:${key}`;

  ctx.defineFn("wp_cache_get", phpMarkByRef((key: string, group = "default", force = false, foundRef?: any) => {
    const k = phpStr(key);
    const g = phpStr(group) || "default";
    const l1Key = cacheL1Key(g, k);
    const isForce = phpBool(force);
    if (!isForce && bridge.runtimeCache.has(l1Key)) {
      if (foundRef && typeof foundRef === "object" && "value" in foundRef) foundRef.value = true;
      const val = bridge.runtimeCache.get(l1Key);
      return val instanceof PhpArray ? val.clone() : val;
    }
    if (!isForce && bridge.cacheMissKeys.has(l1Key)) {
      if (foundRef && typeof foundRef === "object" && "value" in foundRef) foundRef.value = false;
      return false;
    }
    if (!bridge.nonPersistentGroups.has(g)) {
      const res = bridge.callHost("wp_cache_get", { key: k, group: g });
      if (res && typeof res === "object" && res.found) {
        const decoded = decodeCacheVal(res.value);
        bridge.runtimeCache.set(l1Key, decoded);
        bridge.cacheMissKeys.delete(l1Key);
        if (foundRef && typeof foundRef === "object" && "value" in foundRef) foundRef.value = true;
        return decoded instanceof PhpArray ? decoded.clone() : decoded;
      }
    }
    bridge.cacheMissKeys.add(l1Key);
    if (foundRef && typeof foundRef === "object" && "value" in foundRef) foundRef.value = false;
    return false;
  }, [3]));
  ctx.defineFn("wp_cache_set", (key: string, data: any, group = "default", expire = 0) => {
    const k = phpStr(key);
    const g = phpStr(group) || "default";
    const d = deref(data);
    const l1Key = cacheL1Key(g, k);
    bridge.cacheMissKeys.delete(l1Key);
    bridge.runtimeCache.set(l1Key, d instanceof PhpArray ? d.clone() : d);
    if (bridge.nonPersistentGroups.has(g)) return true;
    return Boolean(bridge.callHost("wp_cache_set", { key: k, value: encodeCacheVal(d), group: g, expire: phpInt(expire) }));
  });
  ctx.defineFn("wp_cache_add", (key: string, data: any, group = "default", expire = 0) => {
    const k = phpStr(key);
    const g = phpStr(group) || "default";
    const l1Key = cacheL1Key(g, k);
    if (bridge.runtimeCache.has(l1Key)) return false;
    const d = deref(data);
    if (bridge.nonPersistentGroups.has(g)) {
      bridge.cacheMissKeys.delete(l1Key);
      bridge.runtimeCache.set(l1Key, d instanceof PhpArray ? d.clone() : d);
      return true;
    }
    const ok = Boolean(bridge.callHost("wp_cache_add", { key: k, value: encodeCacheVal(d), group: g, expire: phpInt(expire) }));
    if (ok) {
      bridge.cacheMissKeys.delete(l1Key);
      bridge.runtimeCache.set(l1Key, d instanceof PhpArray ? d.clone() : d);
    }
    return ok;
  });
  ctx.defineFn("wp_cache_replace", (key: string, data: any, group = "default", expire = 0) => {
    const k = phpStr(key);
    const g = phpStr(group) || "default";
    const l1Key = cacheL1Key(g, k);
    const d = deref(data);
    if (bridge.nonPersistentGroups.has(g)) {
      if (!bridge.runtimeCache.has(l1Key)) return false;
      bridge.cacheMissKeys.delete(l1Key);
      bridge.runtimeCache.set(l1Key, d instanceof PhpArray ? d.clone() : d);
      return true;
    }
    const ok = Boolean(bridge.callHost("wp_cache_replace", { key: k, value: encodeCacheVal(d), group: g, expire: phpInt(expire) }));
    if (ok) {
      bridge.cacheMissKeys.delete(l1Key);
      bridge.runtimeCache.set(l1Key, d instanceof PhpArray ? d.clone() : d);
    }
    return ok;
  });
  ctx.defineFn("wp_cache_delete", (key: string, group = "default") => {
    const k = phpStr(key);
    const g = phpStr(group) || "default";
    const l1Key = cacheL1Key(g, k);
    const existedL1 = bridge.runtimeCache.delete(l1Key);
    bridge.cacheMissKeys.add(l1Key);
    if (bridge.nonPersistentGroups.has(g)) return existedL1;
    return Boolean(bridge.callHost("wp_cache_delete", { key: k, group: g })) || existedL1;
  });
  ctx.defineFn("wp_cache_flush", () => {
    bridge.runtimeCache.clear();
    bridge.cacheMissKeys.clear();
    return Boolean(bridge.callHost("wp_cache_flush", {}));
  });
  ctx.defineFn("wp_cache_flush_runtime", () => {
    bridge.runtimeCache.clear();
    bridge.cacheMissKeys.clear();
    return true;
  });
  ctx.defineFn("wp_cache_flush_group", (group = "default") => {
    const prefix = `${phpStr(group) || "default"}:`;
    for (const k of Array.from(bridge.runtimeCache.keys())) {
      if (k.startsWith(prefix)) bridge.runtimeCache.delete(k);
    }
    for (const k of Array.from(bridge.cacheMissKeys.values())) {
      if (k.startsWith(prefix)) bridge.cacheMissKeys.delete(k);
    }
    return true;
  });
  ctx.defineFn("wp_cache_add_global_groups", () => undefined);
  ctx.defineFn("wp_cache_add_non_persistent_groups", (groups: any) => {
    const list = groups instanceof PhpArray ? groups.values().map(phpStr) : [phpStr(groups)];
    for (const g of list) {
      if (g) bridge.nonPersistentGroups.add(g);
    }
  });
  ctx.defineFn("wp_cache_supports", (feature: string) =>
    ["add_multiple", "set_multiple", "get_multiple", "delete_multiple", "flush_runtime"].includes(phpStr(feature))
  );
  ctx.defineFn("wp_cache_get_multiple", (keys: any, group = "default", force = false) => {
    const out = new PhpArray();
    for (const k of PhpArray.from(deref(keys)).values()) {
      out.set(phpStr(k), ctx.callFn("wp_cache_get", [k, group, force]));
    }
    return out;
  });
  ctx.defineFn("wp_cache_set_multiple", (data: any, group = "default", expire = 0) => {
    const out = new PhpArray();
    for (const [k, v] of PhpArray.from(deref(data)).entries()) {
      out.set(k, ctx.callFn("wp_cache_set", [k, v, group, expire]));
    }
    return out;
  });
  ctx.defineFn("wp_cache_delete_multiple", (keys: any, group = "default") => {
    const out = new PhpArray();
    for (const k of PhpArray.from(deref(keys)).values()) {
      out.set(phpStr(k), ctx.callFn("wp_cache_delete", [k, group]));
    }
    return out;
  });
  ctx.defineFn("wp_cache_incr", (key: string, offset = 1, group = "default") => {
    const cur = ctx.callFn("wp_cache_get", [key, group]);
    if (cur === false) return false;
    const next = Math.max(0, phpInt(cur) + phpInt(offset));
    ctx.callFn("wp_cache_set", [key, next, group]);
    return next;
  });
  ctx.defineFn("wp_cache_decr", (key: string, offset = 1, group = "default") => {
    const cur = ctx.callFn("wp_cache_get", [key, group]);
    if (cur === false) return false;
    const next = Math.max(0, phpInt(cur) - phpInt(offset));
    ctx.callFn("wp_cache_set", [key, next, group]);
    return next;
  });
  class WP_Object_Cache_RT {
    static __php_meta = { n: "WP_Object_Cache", p: "", i: [], f: 0, file: "", m: {}, pr: {} };
    get(k: string, g = "default", force = false, found?: any) { return ctx.callFn("wp_cache_get", [k, g, force, found]); }
    set(k: string, v: any, g = "default", exp = 0) { return ctx.callFn("wp_cache_set", [k, v, g, exp]); }
    add(k: string, v: any, g = "default", exp = 0) { return ctx.callFn("wp_cache_add", [k, v, g, exp]); }
    replace(k: string, v: any, g = "default", exp = 0) { return ctx.callFn("wp_cache_replace", [k, v, g, exp]); }
    delete(k: string, g = "default") { return ctx.callFn("wp_cache_delete", [k, g]); }
    flush() { return ctx.callFn("wp_cache_flush", []); }
    incr(k: string, o = 1, g = "default") { return ctx.callFn("wp_cache_incr", [k, o, g]); }
    decr(k: string, o = 1, g = "default") { return ctx.callFn("wp_cache_decr", [k, o, g]); }
    add_global_groups() {}
    add_non_persistent_groups() {}
  }
  ctx.defineClass("WP_Object_Cache", WP_Object_Cache_RT);
  ctx.setGlobal("wp_object_cache", new WP_Object_Cache_RT());
  ctx.defineFn("is_blog_installed", () => true);
  ctx.defineFn("wp_installing", (_isInstalling?: any) => false);
  const postStati = new PhpArray([
    ["publish", { name: "publish", label: "Published", public: true, _builtin: true }],
    ["future", { name: "future", label: "Scheduled", protected: true, _builtin: true }],
    ["draft", { name: "draft", label: "Draft", protected: true, _builtin: true }],
    ["pending", { name: "pending", label: "Pending", protected: true, _builtin: true }],
    ["private", { name: "private", label: "Private", private: true, _builtin: true }],
    ["trash", { name: "trash", label: "Trash", internal: true, _builtin: true }],
    ["auto-draft", { name: "auto-draft", label: "Auto Draft", internal: true, _builtin: true }],
    ["inherit", { name: "inherit", label: "Inherit", internal: true, _builtin: true }],
  ]);
  ctx.setGlobal("wp_post_statuses", postStati);
  ctx.defineFn("register_post_status", (status: string, args: any = new PhpArray()) => {
    const k = phpStr(status);
    const a = PhpArray.from(deref(args));
    const obj = {
      name: k,
      label: phpStr(a.get("label") || k),
      public: phpBool(a.get("public")),
      internal: phpBool(a.get("internal")),
      protected: phpBool(a.get("protected")),
      private: phpBool(a.get("private")),
      exclude_from_search: phpBool(a.get("exclude_from_search")),
      _builtin: false,
    };
    postStati.set(k, obj);
    return obj;
  });
  ctx.defineFn("get_post_status_object", (status: string) => postStati.get(phpStr(status)) ?? null);
  ctx.defineFn("get_post_stati", (_args?: any, output = "names") => {
    const out = new PhpArray();
    for (const [k, obj] of postStati.entries()) out.set(k, phpStr(output) === "objects" ? obj : k);
    return out;
  });
  ctx.defineFn("wp_doing_ajax", () => Boolean(ctx.constants.get("DOING_AJAX")));
  ctx.defineFn("wp_doing_cron", () => Boolean(ctx.constants.get("DOING_CRON")));
  ctx.defineFn("wp_is_json_request", () => {
    const srv = ctx.getGlobal("_SERVER");
    const accept = phpStr(srv?.get?.("HTTP_ACCEPT") ?? "").toLowerCase();
    const ct = phpStr(srv?.get?.("HTTP_CONTENT_TYPE") ?? "").toLowerCase();
    return accept.includes("application/json") || ct.includes("application/json");
  });

  const toArgs = (a: any) => (a instanceof PhpArray ? a.values() : Array.isArray(a) ? a : []);
  ctx.defineFn("wp_get_schedules", () => {
    const base = new PhpArray([
      ["hourly", new PhpArray([["interval", 3600], ["display", "Once Hourly"]])],
      ["twicedaily", new PhpArray([["interval", 43200], ["display", "Twice Daily"]])],
      ["daily", new PhpArray([["interval", 86400], ["display", "Once Daily"]])],
      ["weekly", new PhpArray([["interval", 604800], ["display", "Once Weekly"]])],
    ]);
    return ctx.callFn("apply_filters", ["cron_schedules", base]);
  });
  ctx.defineFn("wp_doing_cron", () => Boolean(ctx.constants.get("DOING_CRON")));
  ctx.defineFn("wp_schedule_event", (ts: any, rec: string, hook: string, args: any = []) => {
    const recName = phpStr(rec);
    let interval = 0;
    const scheds = ctx.callFn("wp_get_schedules");
    if (scheds instanceof PhpArray && scheds.has(recName)) {
      const entry = scheds.get(recName);
      interval = phpInt(entry instanceof PhpArray ? entry.get("interval") : entry?.interval);
    }
    return Boolean(bridge.callHost("wp_schedule_event", { timestamp: phpInt(ts), recurrence: recName, interval, hook: phpStr(hook), args: toArgs(args) }));
  });
  ctx.defineFn("wp_schedule_single_event", (ts: any, hook: string, args: any = []) =>
    Boolean(bridge.callHost("wp_schedule_single_event", { timestamp: phpInt(ts), hook: phpStr(hook), args: toArgs(args) }))
  );
  ctx.defineFn("wp_next_scheduled", (hook: string, args: any = []) =>
    bridge.callHost("wp_next_scheduled", { hook: phpStr(hook), args: toArgs(args) }) ?? false
  );
  ctx.defineFn("wp_unschedule_event", (_ts: any, hook: string, args: any = []) =>
    Boolean(bridge.callHost("wp_unschedule_event", { hook: phpStr(hook), args: toArgs(args) }))
  );
  ctx.defineFn("wp_clear_scheduled_hook", (hook: string, args: any = []) => {
    const a = toArgs(args);
    if (a.length === 0) return phpInt(bridge.callHost("wp_unschedule_hook", { hook: phpStr(hook) }));
    return Boolean(bridge.callHost("wp_unschedule_event", { hook: phpStr(hook), args: a })) ? 1 : 0;
  });
  ctx.defineFn("wp_unschedule_hook", (hook: string) => phpInt(bridge.callHost("wp_unschedule_hook", { hook: phpStr(hook) })));

  // Shortcodes, Post Types, Taxonomies & REST Routes
  ctx.defineFn("add_shortcode", (tag: string, cb: any) => {
    const t = phpStr(tag);
    bridge.registerShortcode(t, cb);
    bridge.callHostOnce(`sc:${t}`, "register_shortcode", { tag: t });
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
        const uid = Number(state.user?.ID ?? 0) || 0;
        const pid = Number(state.currentPost?.ID ?? 0) || 0;
        rendered = bridge.memoFragmentL0(ctx, uid, "sc", tag, `${pid}|${rawAtts || ""}|${inner}`, () =>
          phpStr(ctx.callCallable(cb, [atts, inner, tag])),
        );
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
    const n = phpStr(name);
    const a = PhpArray.from(deref(args));
    const showUi = a.has("show_ui") ? phpBool(a.get("show_ui")) : phpBool(a.get("public"));
    const showInMenuRaw = a.has("show_in_menu") ? a.get("show_in_menu") : showUi;
    const showInMenu = typeof showInMenuRaw === "string" ? showInMenuRaw : phpBool(showInMenuRaw);
    const rawLabels = deref(a.get("labels"));
    const labelsArr = rawLabels instanceof PhpArray ? rawLabels : null;
    const resolvedLabel =
      phpStr(labelsArr?.get?.("menu_name") || "") ||
      phpStr(labelsArr?.get?.("name") || "") ||
      phpStr(a.get("label") || "") ||
      n;
    const singularName = phpStr(labelsArr?.get?.("singular_name") || "");
    const rawRewrite = deref(a.get("rewrite"));
    const rewriteSlug =
      rawRewrite instanceof PhpArray
        ? phpStr(rawRewrite.get("slug") || "")
        : rawRewrite === true
          ? n
          : "";
    const rawMenuPos = a.get("menu_position");
    const menuPosition = rawMenuPos !== null && rawMenuPos !== undefined && rawMenuPos !== "" ? Number(rawMenuPos) : 0;
    const obj = new WP_Post_Type({
      name: n,
      label: resolvedLabel,
      singular_name: singularName,
      labels: rawLabels instanceof PhpArray ? rawLabels.toPlain() : (rawLabels ?? { name: resolvedLabel, singular_name: singularName || resolvedLabel }),
      public: phpBool(a.get("public")),
      publicly_queryable: a.has("publicly_queryable") ? phpBool(a.get("publicly_queryable")) : phpBool(a.get("public")),
      show_ui: showUi,
      show_in_menu: showInMenu,
      show_in_rest: phpBool(a.get("show_in_rest")),
      hierarchical: phpBool(a.get("hierarchical")),
      has_archive: a.get("has_archive") ?? false,
      rewrite: a.get("rewrite") ?? false,
      menu_icon: phpStr(a.get("menu_icon") || ""),
      menu_position: Number.isFinite(menuPosition) ? menuPosition : 0,
      _builtin: false,
    });
    const ptMap = ctx.getGlobal("wp_post_types");
    if (ptMap instanceof PhpArray) ptMap.set(n, obj);
    const rawHasArchive = deref(a.get("has_archive"));
    const hasArchiveSlug =
      typeof rawHasArchive === "string"
        ? rawHasArchive.replace(/^\/+|\/+$/g, "")
        : rawHasArchive === true
          ? (rewriteSlug || n)
          : "";
    bridge.callHostOnce(`cpt:${n}`, "register_post_type", {
      name: n,
      label: obj.label,
      singular_name: singularName,
      public: obj.public,
      show_ui: obj.show_ui,
      show_in_menu: typeof showInMenu === "string" ? true : Boolean(showInMenu),
      menu_parent: typeof showInMenu === "string" ? showInMenu : "",
      menu_icon: obj.menu_icon,
      menu_position: obj.menu_position,
      rewrite_slug: rewriteSlug,
      has_archive: hasArchiveSlug,
      show_in_rest: obj.show_in_rest,
      hierarchical: obj.hierarchical,
    });
    return obj;
  });
  ctx.defineFn("register_taxonomy", (name: string, objTypes: any, args: any = new PhpArray()) => {
    const n = phpStr(name);
    const a = PhpArray.from(deref(args));
    const types = objTypes instanceof PhpArray ? objTypes.values().map(phpStr) : [phpStr(objTypes)];
    const rawLabels = deref(a.get("labels"));
    const labelsArr = rawLabels instanceof PhpArray ? rawLabels : null;
    const resolvedLabel =
      phpStr(labelsArr?.get?.("menu_name") || "") ||
      phpStr(labelsArr?.get?.("name") || "") ||
      phpStr(a.get("label") || "") ||
      n;
    const obj = new WP_Taxonomy({
      name: n,
      label: resolvedLabel,
      labels: rawLabels instanceof PhpArray ? rawLabels.toPlain() : (rawLabels ?? { name: resolvedLabel }),
      object_type: PhpArray.from(types),
      public: a.has("public") ? phpBool(a.get("public")) : true,
      publicly_queryable: a.has("publicly_queryable") ? phpBool(a.get("publicly_queryable")) : true,
      hierarchical: phpBool(a.get("hierarchical")),
      show_in_rest: phpBool(a.get("show_in_rest")),
      rewrite: a.get("rewrite") ?? false,
      _builtin: false,
    });
    const txMap = ctx.getGlobal("wp_taxonomies");
    if (txMap instanceof PhpArray) txMap.set(n, obj);
    bridge.callHostOnce(`tax:${n}`, "register_taxonomy", {
      name: n,
      label: obj.label,
      object_types: types,
      public: obj.public,
      show_in_rest: obj.show_in_rest,
    });
    return obj;
  });
  const deepWrapRestVal = (val: any): any => {
    if (val === null || val === undefined || typeof val !== "object") return val;
    if (val instanceof PhpArray) return val;
    if (Array.isArray(val)) {
      const out = new PhpArray();
      for (const item of val) out.push(deepWrapRestVal(item));
      return out;
    }
    const out = new PhpArray();
    for (const [k, item] of Object.entries(val)) out.set(k, deepWrapRestVal(item));
    return out;
  };
  class WP_REST_Server_RT {
    static __php_meta = { n: "WP_REST_Server", p: "", i: [], f: 0, file: "", m: {}, pr: {} };
    static READABLE = "GET";
    static CREATABLE = "POST";
    static EDITABLE = "POST, PUT, PATCH";
    static DELETABLE = "DELETE";
    static ALLMETHODS = "GET, POST, PUT, PATCH, DELETE";
    get_routes() {
      const out = new PhpArray();
      for (const r of bridge.restRoutes.values()) {
        out.set(`/${r.namespace.replace(/^\/+|\/+$/g, "")}/${r.route.replace(/^\/+/, "")}`, new PhpArray());
      }
      return out;
    }
    dispatch(rawReq: any) {
      let wpReq: WP_REST_Request_RT;
      if (rawReq instanceof WP_REST_Request_RT) {
        wpReq = rawReq;
      } else {
        const rawStr = phpStr(rawReq);
        const qIdx = rawStr.indexOf("?");
        const routePart = qIdx >= 0 ? rawStr.slice(0, qIdx) : rawStr;
        const qsPart = qIdx >= 0 ? rawStr.slice(qIdx + 1) : "";
        wpReq = new WP_REST_Request_RT("GET", routePart);
        if (qsPart) {
          const qp = new PhpArray();
          for (const pair of qsPart.split("&")) {
            if (!pair) continue;
            const eq = pair.indexOf("=");
            const k = decodeURIComponent((eq >= 0 ? pair.slice(0, eq) : pair).replace(/\+/g, " "));
            const v = eq >= 0 ? decodeURIComponent(pair.slice(eq + 1).replace(/\+/g, " ")) : "";
            qp.set(k, v);
          }
          wpReq.set_query_params(qp);
        }
      }
      const method = phpStr(wpReq.get_method() || "GET").toUpperCase();
      const route = "/" + phpStr(wpReq.get_route()).replace(/^\/+/, "");
      // 1. Check in-sandbox registered REST routes first (zero RPC, avoids re-entrant deadlock)
      if (method === "OPTIONS") {
        let matchedNs = "";
        const matchedMethods: string[] = [];
        let schemaVal: any = null;
        for (const r of bridge.restRoutes.values()) {
          const fullPat = `/${r.namespace.replace(/^\/+|\/+$/g, "")}/${r.route.replace(/^\/+/, "")}`.replace(/\/+$/, "");
          try {
            const re = new RegExp(`^${fullPat.replace(/\(\?P<([A-Za-z_][A-Za-z0-9_]*)>/g, "(?<$1>")}/?$`);
            if (!re.test(route)) continue;
            matchedNs = r.namespace;
            for (const m of r.methods) {
              if (!matchedMethods.includes(m)) matchedMethods.push(m);
            }
            if (!schemaVal && r.schemaCb) {
              schemaVal = ctx.callCallable(r.schemaCb, []);
            }
          } catch {}
        }
        if (matchedNs) {
          const out = new PhpArray();
          out.set("namespace", matchedNs);
          out.set("methods", PhpArray.from(matchedMethods));
          if (schemaVal !== null && schemaVal !== undefined) out.set("schema", schemaVal);
          return new WP_REST_Response_RT(out, 200);
        }
      }
      for (const r of bridge.restRoutes.values()) {
        if (!r.methods.some((m) => m.toUpperCase() === method)) continue;
        const fullPat = `/${r.namespace.replace(/^\/+|\/+$/g, "")}/${r.route.replace(/^\/+/, "")}`.replace(/\/+$/, "");
        try {
          const re = new RegExp(`^${fullPat.replace(/\(\?P<([A-Za-z_][A-Za-z0-9_]*)>/g, "(?<$1>")}/?$`);
          const m = re.exec(route);
          if (!m) continue;
          if (m.groups) {
            const up = new PhpArray();
            for (const [gk, gv] of Object.entries(m.groups)) up.set(gk, gv ?? "");
            wpReq.set_url_params(up);
          }
          if (r.args && typeof wpReq.set_default_params === "function") {
            const defs = new PhpArray();
            for (const [ak, av] of PhpArray.from(r.args).entries()) {
              const spec = av instanceof PhpArray ? av : null;
              if (spec && spec.has("default")) defs.set(ak, spec.get("default"));
            }
            if (defs.length > 0) wpReq.set_default_params(defs);
          }
          if (r.permissionCb) {
            const perm = ctx.callCallable(r.permissionCb, [wpReq]);
            if (perm instanceof WP_Error) {
              return new WP_REST_Response_RT(PhpArray.from({ code: perm.get_error_code(), message: perm.get_error_message() }), 403);
            }
            if (perm === false || perm === null || perm === 0 || perm === "") {
              const st = phpInt(ctx.callFn("rest_authorization_required_code")) || 403;
              return new WP_REST_Response_RT(PhpArray.from({ code: "rest_forbidden", message: "Sorry, you are not allowed to do that." }), st);
            }
          }
          const raw = ctx.callCallable(r.cb, [wpReq]);
          if (raw instanceof WP_REST_Response_RT) return raw;
          if (raw instanceof WP_Error) {
            return new WP_REST_Response_RT(PhpArray.from({ code: raw.get_error_code(), message: raw.get_error_message() }), 400);
          }
          return new WP_REST_Response_RT(raw, 200);
        } catch {}
      }
      // 2. Delegate to GoPress Core REST server (e.g. /wp/v2/users/me, /wp/v2/types, /wp/v2/posts, ...)
      const qPlain = wpReq.get_query_params().toPlain();
      const bPlain = wpReq.get_body_params().toPlain();
      const hostRes = bridge.callHost("rest_do_request", {
        method,
        route,
        query: qPlain && typeof qPlain === "object" ? qPlain : {},
        body: bPlain && typeof bPlain === "object" ? bPlain : {},
      });
      const st = Number(hostRes?.status ?? 404) || 404;
      const wrappedData = deepWrapRestVal(hostRes?.data ?? null);
      if (route === "/wp/v2/users/me" && st === 200 && wrappedData instanceof PhpArray) {
        try {
          const curUser = ctx.callFn("wp_get_current_user");
          if (curUser && curUser.allcaps instanceof PhpArray) {
            const capsArr = wrappedData.get("capabilities") instanceof PhpArray ? wrappedData.get("capabilities") : new PhpArray();
            for (const [ck, cv] of curUser.allcaps.entries()) {
              if (cv) capsArr.set(ck, true);
            }
            wrappedData.set("capabilities", capsArr);
          }
        } catch {}
      }
      const hdrs = deepWrapRestVal(hostRes?.headers ?? {});
      const resp = new WP_REST_Response_RT(wrappedData, st, hdrs);
      try {
        const filtered = ctx.callFn("apply_filters", ["rest_post_dispatch", resp, this, wpReq]);
        if (filtered instanceof WP_REST_Response_RT) return filtered;
      } catch {}
      return resp;
    }
    response_to_data(response: any, _embed: any = false) {
      if (response instanceof WP_REST_Response_RT) return response.get_data();
      if (response && typeof response.get_data === "function") return response.get_data();
      return response;
    }
  }
  class WP_REST_Response_RT {
    static __php_meta = { n: "WP_REST_Response", p: "", i: [], f: 0, file: "", m: {}, pr: {} };
    data: any;
    status: number;
    headers: PhpArray = new PhpArray();
    links: PhpArray = new PhpArray();
    constructor(data: any = null, status = 200, headers: any = new PhpArray()) {
      this.data = data;
      this.status = phpInt(status) || 200;
      this.headers = PhpArray.from(deref(headers));
    }
    get_data() { return this.data; }
    set_data(d: any) { this.data = d; }
    get_status() { return this.status; }
    set_status(s: any) { this.status = phpInt(s) || 200; }
    get_headers() { return this.headers; }
    set_headers(h: any) { this.headers = PhpArray.from(deref(h)); }
    header(k: string, v: string, replace = true) {
      const key = phpStr(k);
      if (phpBool(replace) || !this.headers.has(key)) this.headers.set(key, phpStr(v));
      else this.headers.set(key, `${phpStr(this.headers.get(key))}, ${phpStr(v)}`);
    }
    add_link(rel: string, href: string, atts: any = new PhpArray()) {
      const list = this.links.has(rel) ? this.links.get(rel) : new PhpArray();
      const entry = PhpArray.from(deref(atts)).clone();
      entry.set("href", phpStr(href));
      list.push(entry);
      this.links.set(rel, list);
    }
    get_links() { return this.links; }
    is_error() { return this.status >= 400; }
    as_error() { return this.is_error() ? new WP_Error("rest_error", phpStr(this.data?.message ?? "REST error"), this.data) : null; }
  }
  class WP_REST_Request_RT {
    static __php_meta = { n: "WP_REST_Request", p: "", i: ["ArrayAccess"], f: 0, file: "", m: {}, pr: {} };
    protected_method = "GET";
    route = "";
    urlParams: PhpArray = new PhpArray();
    queryParams: PhpArray = new PhpArray();
    bodyParams: PhpArray = new PhpArray();
    jsonParams: PhpArray = new PhpArray();
    defaultParams: PhpArray = new PhpArray();
    headers: PhpArray = new PhpArray();
    attributes: PhpArray = new PhpArray();
    body = "";
    constructor(method = "GET", route = "", attributes: any = new PhpArray()) {
      this.protected_method = phpStr(method || "GET").toUpperCase();
      this.route = phpStr(route || "");
      this.attributes = PhpArray.from(deref(attributes));
    }
    get_method() { return this.protected_method; }
    set_method(m: string) { this.protected_method = phpStr(m).toUpperCase(); }
    get_route() { return this.route; }
    set_route(r: string) { this.route = phpStr(r); }
    get_url_params() { return this.urlParams; }
    set_url_params(p: any) { this.urlParams = PhpArray.from(deref(p)); }
    get_query_params() { return this.queryParams; }
    set_query_params(p: any) { this.queryParams = PhpArray.from(deref(p)); }
    get_body_params() { return this.bodyParams; }
    set_body_params(p: any) { this.bodyParams = PhpArray.from(deref(p)); }
    get_json_params() { return this.jsonParams; }
    set_default_params(p: any) { this.defaultParams = PhpArray.from(deref(p)); }
    get_default_params() { return this.defaultParams; }
    get_body() { return this.body; }
    set_body(b: any) {
      this.body = phpStr(b);
      try {
        const parsed = JSON.parse(this.body);
        if (parsed && typeof parsed === "object") this.jsonParams = PhpArray.from(parsed);
      } catch {}
    }
    get_header(k: string) {
      const low = phpStr(k).toLowerCase().replace(/-/g, "_");
      return this.headers.get(low) ?? this.headers.get(phpStr(k).toLowerCase()) ?? null;
    }
    get_headers() { return this.headers; }
    set_header(k: string, v: any) {
      const low = phpStr(k).toLowerCase();
      this.headers.set(low, phpStr(v));
      this.headers.set(low.replace(/-/g, "_"), phpStr(v));
    }
    set_headers(h: any) {
      for (const [k, v] of PhpArray.from(deref(h)).entries()) this.set_header(phpStr(k), v);
    }
    get_attributes() { return this.attributes; }
    set_attributes(a: any) { this.attributes = PhpArray.from(deref(a)); }
    get_params() {
      const out = new PhpArray();
      for (const src of [this.defaultParams, this.queryParams, this.bodyParams, this.jsonParams, this.urlParams]) {
        for (const [k, v] of src.entries()) out.set(k, v);
      }
      return out;
    }
    get_param(k: string) {
      const key = phpStr(k);
      for (const src of [this.urlParams, this.jsonParams, this.bodyParams, this.queryParams, this.defaultParams]) {
        if (src.has(key)) return src.get(key);
      }
      return null;
    }
    has_param(k: string) { return this.get_param(k) !== null; }
    set_param(k: string, v: any) { this.bodyParams.set(phpStr(k), v); }
    sanitize_params() { return true; }
    offsetExists(k: any) { return this.has_param(phpStr(k)); }
    offsetGet(k: any) { return this.get_param(phpStr(k)); }
    offsetSet(k: any, v: any) { this.set_param(phpStr(k), v); }
    offsetUnset(k: any) {
      const key = phpStr(k);
      this.urlParams.unset(key);
      this.queryParams.unset(key);
      this.bodyParams.unset(key);
      this.jsonParams.unset(key);
    }
  }
  class WP_REST_Controller_RT {
    static __php_meta = { n: "WP_REST_Controller", p: "", i: [], f: 0, file: "", m: {}, pr: {} };
    namespace = "";
    rest_base = "";
    schema: any = null;
    register_routes() {}
    get_items_permissions_check(_req?: any) { return new WP_Error("invalid-method", "Method not implemented.", { status: 405 }); }
    get_items(_req?: any) { return new WP_Error("invalid-method", "Method not implemented.", { status: 405 }); }
    get_item_permissions_check(_req?: any) { return new WP_Error("invalid-method", "Method not implemented.", { status: 405 }); }
    get_item(_req?: any) { return new WP_Error("invalid-method", "Method not implemented.", { status: 405 }); }
    create_item_permissions_check(_req?: any) { return new WP_Error("invalid-method", "Method not implemented.", { status: 405 }); }
    create_item(_req?: any) { return new WP_Error("invalid-method", "Method not implemented.", { status: 405 }); }
    update_item_permissions_check(_req?: any) { return new WP_Error("invalid-method", "Method not implemented.", { status: 405 }); }
    update_item(_req?: any) { return new WP_Error("invalid-method", "Method not implemented.", { status: 405 }); }
    delete_item_permissions_check(_req?: any) { return new WP_Error("invalid-method", "Method not implemented.", { status: 405 }); }
    delete_item(_req?: any) { return new WP_Error("invalid-method", "Method not implemented.", { status: 405 }); }
    prepare_item_for_database(_req?: any) { return new WP_Error("invalid-method", "Method not implemented.", { status: 405 }); }
    prepare_item_for_response(_item?: any, _req?: any) { return new WP_Error("invalid-method", "Method not implemented.", { status: 405 }); }
    prepare_response_for_collection(resp: any) {
      if (!(resp instanceof WP_REST_Response_RT)) return resp;
      const data = resp.get_data();
      const out = data instanceof PhpArray ? data.clone() : PhpArray.from(data ?? {});
      const links = resp.get_links();
      if (links && links.length > 0) out.set("_links", links);
      return out;
    }
    filter_response_by_context(data: any, _context: any = "view") { return data; }
    get_item_schema() { return this.add_additional_fields_schema(new PhpArray()); }
    get_public_item_schema() {
      const schema = typeof (this as any).__m_get_item_schema === "function" ? (this as any).__m_get_item_schema() : this.get_item_schema();
      return PhpArray.from(deref(schema));
    }
    get_collection_params() {
      return PhpArray.from({
        context: this.get_context_param(),
        page: { description: "Current page of the collection.", type: "integer", default: 1, minimum: 1 },
        per_page: { description: "Maximum number of items to be returned.", type: "integer", default: 10, minimum: 1, maximum: 100 },
        search: { description: "Limit results to those matching a string.", type: "string" },
      });
    }
    get_context_param(args: any = new PhpArray()) {
      const out = PhpArray.from({ description: "Scope under which the request is made.", type: "string", default: "view" });
      for (const [k, v] of PhpArray.from(deref(args)).entries()) out.set(k, v);
      return out;
    }
    add_additional_fields_to_object(prepared: any, _req?: any) { return prepared; }
    update_additional_fields_for_object(_obj?: any, _req?: any) { return true; }
    add_additional_fields_schema(schema: any) { return schema; }
    get_additional_fields(_objType?: any) { return new PhpArray(); }
    get_object_type() { return null; }
    get_fields_for_response(_req?: any) {
      const schema = typeof (this as any).__m_get_item_schema === "function" ? (this as any).__m_get_item_schema() : this.get_item_schema();
      const props = schema instanceof PhpArray ? schema.get("properties") : null;
      return props instanceof PhpArray ? PhpArray.from(props.keys()) : new PhpArray();
    }
    get_endpoint_args_for_item_schema(method = "POST") {
      const schema = typeof (this as any).__m_get_item_schema === "function" ? (this as any).__m_get_item_schema() : this.get_item_schema();
      const props = schema instanceof PhpArray ? schema.get("properties") : null;
      const out = new PhpArray();
      if (props instanceof PhpArray) {
        for (const [k, prop] of props.entries()) {
          const p = PhpArray.from(deref(prop));
          if (phpBool(p.get("readonly"))) continue;
          if (phpStr(method) === "POST" && p.has("default")) p.set("default", p.get("default"));
          out.set(k, p);
        }
      }
      return out;
    }
  }
  class WP_REST_Posts_Controller_RT extends WP_REST_Controller_RT {
    static __php_meta = { n: "WP_REST_Posts_Controller", p: "WP_REST_Controller", i: [], f: 0, file: "", m: {}, pr: {} };
    post_type = "post";
    constructor(postType = "post") {
      super();
      this.post_type = phpStr(postType || "post");
      this.namespace = "wp/v2";
      this.rest_base = this.post_type + "s";
    }
  }
  class WP_REST_Terms_Controller_RT extends WP_REST_Controller_RT {
    static __php_meta = { n: "WP_REST_Terms_Controller", p: "WP_REST_Controller", i: [], f: 0, file: "", m: {}, pr: {} };
    taxonomy = "category";
    constructor(taxonomy = "category") {
      super();
      this.taxonomy = phpStr(taxonomy || "category");
      this.namespace = "wp/v2";
      this.rest_base = this.taxonomy;
    }
  }
  class WP_REST_Users_Controller_RT extends WP_REST_Controller_RT {
    static __php_meta = { n: "WP_REST_Users_Controller", p: "WP_REST_Controller", i: [], f: 0, file: "", m: {}, pr: {} };
    constructor() {
      super();
      this.namespace = "wp/v2";
      this.rest_base = "users";
    }
    prepare_item_for_response(user: any, request: any) {
      const uid = Number(user?.ID ?? user?.id ?? 0) || 0;
      const rolesArr = user?.roles instanceof PhpArray ? user.roles : PhpArray.from(user?.roles ?? []);
      const capsArr = new PhpArray();
      if (user?.allcaps instanceof PhpArray) {
        for (const [ck, cv] of user.allcaps.entries()) {
          if (cv) capsArr.set(ck, true);
        }
      }
      if (user?.caps instanceof PhpArray) {
        for (const [ck, cv] of user.caps.entries()) {
          if (cv) capsArr.set(ck, true);
        }
      }
      const isSuperAdmin = Boolean(
        capsArr.get("manage_options") ||
          rolesArr.values().includes("administrator"),
      );
      const data = new PhpArray();
      data.set("id", uid);
      data.set("username", phpStr(user?.user_login ?? user?.login ?? ""));
      data.set("name", phpStr(user?.display_name ?? user?.user_login ?? ""));
      data.set("first_name", phpStr(ctx.callFn("get_user_meta", [uid, "first_name", true]) || ""));
      data.set("last_name", phpStr(ctx.callFn("get_user_meta", [uid, "last_name", true]) || ""));
      data.set("email", phpStr(user?.user_email ?? user?.email ?? ""));
      data.set("url", phpStr(user?.user_url ?? user?.url ?? ""));
      data.set("slug", phpStr(user?.user_nicename ?? user?.nicename ?? user?.user_login ?? ""));
      data.set("roles", rolesArr);
      data.set("capabilities", capsArr);
      data.set("extra_capabilities", user?.caps instanceof PhpArray ? user.caps : capsArr);
      data.set("is_super_admin", isSuperAdmin);
      data.set("meta", new PhpArray());
      data.set("avatar_urls", PhpArray.from({ "24": "", "48": "", "96": "" }));
      const resp = new WP_REST_Response_RT(data, 200);
      try {
        const filtered = ctx.callFn("apply_filters", ["rest_prepare_user", resp, user, request]);
        if (filtered instanceof WP_REST_Response_RT) return filtered;
      } catch {}
      return resp;
    }
    get_current_item(request: any) {
      const cur = ctx.callFn("wp_get_current_user");
      if (!cur || !cur.exists || !cur.exists()) {
        return new WP_Error("rest_not_logged_in", "You are not currently logged in.", PhpArray.from({ status: 401 }));
      }
      return this.prepare_item_for_response(cur, request);
    }
    get_item(request: any) {
      const id = phpInt(request?.get_param ? request.get_param("id") : 0);
      const u = id > 0 ? ctx.callFn("get_userdata", [id]) : false;
      if (!u) {
        return new WP_Error("rest_user_invalid_id", "Invalid user ID.", PhpArray.from({ status: 404 }));
      }
      return this.prepare_item_for_response(u, request);
    }
    get_items(request: any) {
      const cur = ctx.callFn("wp_get_current_user");
      const out = new PhpArray();
      if (cur && cur.exists && cur.exists()) {
        out.push(this.prepare_item_for_response(cur, request).get_data());
      }
      return new WP_REST_Response_RT(out, 200);
    }
  }
  ctx.defineClass("WP_REST_Server", WP_REST_Server_RT);
  ctx.defineClass("WP_REST_Response", WP_REST_Response_RT);
  ctx.defineClass("WP_REST_Request", WP_REST_Request_RT);
  ctx.defineClass("WP_REST_Controller", WP_REST_Controller_RT);
  ctx.defineClass("WP_REST_Posts_Controller", WP_REST_Posts_Controller_RT);
  ctx.defineClass("WP_REST_Terms_Controller", WP_REST_Terms_Controller_RT);
  ctx.defineClass("WP_REST_Users_Controller", WP_REST_Users_Controller_RT);

  // WordPress Core global $wp singleton (wp-includes/class-wp.php)
  class WP_Core_RT {
    static __php_meta = { n: "WP", p: "", i: [], f: 0, file: "", m: {}, pr: {} };
    public_query_vars: PhpArray = new PhpArray();
    private_query_vars: PhpArray = new PhpArray();
    extra_query_vars: PhpArray = new PhpArray();
    query_vars: PhpArray = new PhpArray();
    query_string = "";
    request = "";
    matched_rule = "";
    matched_query = "";
    did_permalink = true;
    add_query_var(qv: string) {
      const k = phpStr(qv);
      if (k && !this.public_query_vars.values().includes(k)) this.public_query_vars.push(k);
    }
    remove_query_var(qv: string) {
      const k = phpStr(qv);
      const next = new PhpArray();
      for (const v of this.public_query_vars.values()) {
        if (phpStr(v) !== k) next.push(v);
      }
      this.public_query_vars = next;
    }
    set_query_var(key: string, value: any) { this.query_vars.set(phpStr(key), value); }
  }
  ctx.defineClass("WP", WP_Core_RT);
  ctx.setGlobal("wp", new WP_Core_RT());
  ctx.defineFn("rest_get_server", () => {
    let srv = ctx.getGlobal("wp_rest_server");
    if (!srv || !(srv instanceof WP_REST_Server_RT)) {
      srv = new WP_REST_Server_RT();
      ctx.setGlobal("wp_rest_server", srv);
    }
    if ((bridge.didActionCounts.get("rest_api_init") ?? 0) === 0) {
      const wpGlob = ctx.getGlobal("wp");
      const prevRR = wpGlob && wpGlob.query_vars instanceof PhpArray ? wpGlob.query_vars.get("rest_route") : undefined;
      if (wpGlob && wpGlob.query_vars instanceof PhpArray) wpGlob.query_vars.set("rest_route", "/");
      try {
        ctx.callFn("do_action", ["rest_api_init", srv]);
      } finally {
        if (wpGlob && wpGlob.query_vars instanceof PhpArray) {
          if (prevRR !== undefined) wpGlob.query_vars.set("rest_route", prevRR);
          else wpGlob.query_vars.unset("rest_route");
        }
      }
    }
    return srv;
  });
  ctx.defineFn("rest_do_request", (req: any) => ctx.callFn("rest_get_server").dispatch(req));
  ctx.defineFn("rest_preload_api_request", (memo: any, pathSpec: any) => {
    const out = memo instanceof PhpArray ? memo : PhpArray.from(deref(memo));
    let method = "GET";
    let pathStr = "";
    if (pathSpec instanceof PhpArray) {
      pathStr = phpStr(pathSpec.get(0) ?? "");
      method = phpStr(pathSpec.get(1) ?? "GET").toUpperCase();
    } else {
      pathStr = phpStr(pathSpec);
    }
    if (!pathStr) return out;
    const srv = ctx.callFn("rest_get_server");
    const qIdx = pathStr.indexOf("?");
    const reqObj = new WP_REST_Request_RT(method, qIdx >= 0 ? pathStr.slice(0, qIdx) : pathStr);
    if (qIdx >= 0) {
      const qp = new PhpArray();
      for (const pair of pathStr.slice(qIdx + 1).split("&")) {
        if (!pair) continue;
        const eq = pair.indexOf("=");
        const k = decodeURIComponent((eq >= 0 ? pair.slice(0, eq) : pair).replace(/\+/g, " "));
        const v = eq >= 0 ? decodeURIComponent(pair.slice(eq + 1).replace(/\+/g, " ")) : "";
        qp.set(k, v);
      }
      reqObj.set_query_params(qp);
    }
    const resp = srv.dispatch(reqObj);
    const entry = new PhpArray();
    entry.set("body", srv.response_to_data(resp, false));
    entry.set("headers", resp.get_headers());
    out.set(pathStr, entry);
    return out;
  });
  ctx.defineFn("rest_get_url_prefix", () => phpStr(ctx.callFn("apply_filters", ["rest_url_prefix", "wp-json"])) || "wp-json");
  ctx.defineFn("rest_authorization_required_code", () => (ctx.callFn("is_user_logged_in") ? 403 : 401));
  ctx.defineFn("rest_validate_request_arg", () => true);
  ctx.defineFn("rest_sanitize_request_arg", (v: any) => v);
  ctx.defineFn("rest_parse_date", (dateStr: any, forceUtc = false) => {
    const s = phpStr(dateStr).trim();
    if (!s) return false;
    const d = new Date(s.includes("T") || s.endsWith("Z") ? s : s.replace(" ", "T") + (phpBool(forceUtc) ? "Z" : ""));
    return Number.isNaN(d.getTime()) ? false : Math.floor(d.getTime() / 1000);
  });
  ctx.defineFn("mysql_to_rfc3339", (dateStr: any) => {
    const s = phpStr(dateStr).trim();
    if (!s || s.startsWith("0000-00-00")) return "";
    return s.replace(" ", "T");
  });
  ctx.defineFn("rest_url", (path = "") => {
    const clean = phpStr(path).replace(/^\/+/, "");
    const prefix = phpStr(ctx.callFn("rest_get_url_prefix"));
    return `${bridge.cfg.homeUrl.replace(/\/+$/, "")}/${prefix}/${clean}`;
  });
  ctx.defineFn("rest_ensure_response", (resp: any) =>
    resp instanceof WP_REST_Response_RT || resp instanceof WP_Error ? resp : new WP_REST_Response_RT(resp)
  );
  ctx.defineFn("register_rest_route", (ns: string, route: string, args: any) => {
    const a = PhpArray.from(deref(args));
    const schemaCb = a.has("schema") ? a.get("schema") : null;
    const configs: PhpArray[] = a.has("callback") ? [a] : a.values().map((v) => PhpArray.from(deref(v))).filter((c) => c.has("callback"));
    for (const cfg of configs) {
      const rawMethods = cfg.get("methods") ?? "GET";
      const methods = rawMethods instanceof PhpArray
        ? rawMethods.values().map(phpStr)
        : phpStr(rawMethods).split(",").map((m) => m.trim()).filter(Boolean);
      const permCb = cfg.has("permission_callback") ? cfg.get("permission_callback") : null;
      const routeArgs = cfg.has("args") ? cfg.get("args") : null;
      const effSchema = cfg.has("schema") ? cfg.get("schema") : schemaCb;
      const cbId = bridge.registerRestRoute(phpStr(ns), phpStr(route), methods, cfg.get("callback"), permCb, routeArgs, effSchema);
      bridge.callHostOnce(`rest:${phpStr(ns)}:${phpStr(route)}:${methods.join(",")}`, "register_rest_route", { namespace: phpStr(ns), route: phpStr(route), methods, callback_id: cbId });
    }
    return true;
  });

  // HTTP Redirects, Status Headers & JSON Responses
  const doRedirect = (location: string, status = 302, xRedirectBy: any = "WordPress") => {
    let loc = phpStr(location);
    let st = phpInt(status) || 302;
    loc = phpStr(ctx.callFn("apply_filters", ["wp_redirect", loc, st]));
    st = phpInt(ctx.callFn("apply_filters", ["wp_redirect_status", st, loc])) || st;
    if (!loc) return false;
    const by = ctx.callFn("apply_filters", ["x_redirect_by", xRedirectBy, st, loc]);
    const hdrs: Record<string, string> = { ...bridge.pendingHeaders, Location: loc };
    if (by && typeof by === "string") hdrs["X-Redirect-By"] = by;
    bridge.pendingRedirect = { location: loc, status: st, headers: hdrs };
    return true;
  };
  ctx.defineFn("wp_redirect", doRedirect);
  ctx.defineFn("wp_safe_redirect", doRedirect);
  ctx.defineFn("status_header", (code: any) => { ctx.responseStatusCode = phpInt(code) || 200; });
  ctx.defineFn("nocache_headers", () => {
    bridge.pendingHeaders["Cache-Control"] = "no-cache, must-revalidate, max-age=0";
  });
  ctx.defineFn("wp_die", (msg: any = "", _title = "", args?: any) => {
    if (msg) ctx.echo(phpStr(msg));
    if (args instanceof PhpArray && args.has("response")) {
      const respCode = deref(args.get("response"));
      if (respCode !== null && respCode !== undefined && respCode !== false && respCode !== "") {
        ctx.responseStatusCode = phpInt(respCode) || 500;
      }
    }
    throw new PhpExitSignal(0);
  });
  ctx.defineFn("wp_send_json", (resp: any, statusCode?: any) => {
    if (statusCode) ctx.responseStatusCode = phpInt(statusCode) || 200;
    ctx.callFn("header", ["Content-Type: application/json; charset=UTF-8", true]);
    bridge.pendingHeaders["Content-Type"] = "application/json; charset=UTF-8";
    ctx.echo(ctx.callFn("wp_json_encode", [resp]));
    throw new PhpExitSignal(0);
  });
  ctx.defineFn("wp_send_json_success", (data?: any, statusCode?: any) => {
    const out = new PhpArray([["success", true]]);
    if (data !== undefined) out.set("data", data);
    ctx.callFn("wp_send_json", [out, statusCode]);
  });
  ctx.defineFn("wp_send_json_error", (data?: any, statusCode?: any) => {
    const out = new PhpArray([["success", false]]);
    if (data !== undefined) out.set("data", data);
    ctx.callFn("wp_send_json", [out, statusCode]);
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
    const toList = to instanceof PhpArray ? to.values().map(phpStr) : phpStr(to).split(",").map((s) => s.trim()).filter(Boolean);
    const hdrMap: Record<string, string> = {};
    const rawH = headers instanceof PhpArray ? headers.values().map(phpStr) : phpStr(headers).split(/\r?\n/);
    let hasContentType = false;
    let hasFrom = false;
    for (const line of rawH) {
      const idx = line.indexOf(":");
      if (idx > 0) {
        const k = line.slice(0, idx).trim();
        const v = line.slice(idx + 1).trim();
        hdrMap[k] = v;
        if (k.toLowerCase() === "content-type") hasContentType = true;
        if (k.toLowerCase() === "from") hasFrom = true;
      }
    }
    if (!hasContentType) {
      const ct = phpStr(ctx.callFn("apply_filters", ["wp_mail_content_type", "text/plain"]));
      if (ct) hdrMap["Content-Type"] = ct.includes("charset=") ? ct : `${ct}; charset=UTF-8`;
    }
    if (!hasFrom) {
      const fromEmail = phpStr(ctx.callFn("apply_filters", ["wp_mail_from", ""]));
      const fromName = phpStr(ctx.callFn("apply_filters", ["wp_mail_from_name", ""]));
      if (fromEmail) hdrMap["From"] = fromName ? `${fromName} <${fromEmail}>` : fromEmail;
    }
    return Boolean(bridge.callHost("wp_mail", { to: toList, subject: phpStr(subject), message: phpStr(message), headers: hdrMap }));
  });
  ctx.defineFn("wp_rand", (min = 0, max = 0) => {
    let lo = phpInt(min);
    let hi = phpInt(max);
    if (lo === 0 && hi === 0) hi = 0x7fffffff;
    if (lo > hi) [lo, hi] = [hi, lo];
    return phpInt(ctx.callFn("random_int", [lo, hi]));
  });
  ctx.defineFn("wp_generate_password", (length = 12, specialChars = true, extraSpecialChars = false) => {
    const len = Math.max(0, phpInt(length));
    let chars = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789";
    if (phpBool(specialChars)) chars += "!@#$%^&*()";
    if (phpBool(extraSpecialChars)) chars += "-_ []{}<>~`+=,.;:/?|";
    let password = "";
    for (let i = 0; i < len; i++) {
      const idx = phpInt(ctx.callFn("random_int", [0, chars.length - 1]));
      password += chars[idx];
    }
    return phpStr(ctx.callFn("apply_filters", ["random_password", password, len, phpBool(specialChars), phpBool(extraSpecialChars)]));
  });
  ctx.defineFn("wp_generate_uuid4", () => {
    const raw = phpStr(ctx.callFn("random_bytes", [16]));
    const b = new Uint8Array(16);
    for (let i = 0; i < 16; i++) b[i] = i < raw.length ? raw.charCodeAt(i) & 0xff : 0;
    b[6] = (b[6] & 0x0f) | 0x40;
    b[8] = (b[8] & 0x3f) | 0x80;
    const hex = Array.from(b, (x) => (x < 16 ? "0" : "") + x.toString(16)).join("");
    return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20, 32)}`;
  });
  ctx.defineFn("wp_create_nonce", (action = "-1") =>
    phpStr(bridge.callHost("wp_create_nonce", { action: phpStr(action), uid: state.user?.id ?? 0, token: "" }))
  );
  ctx.defineFn("wp_verify_nonce", (nonce: string, action = "-1") => {
    const code = phpInt(bridge.callHost("wp_verify_nonce", { nonce: phpStr(nonce), action: phpStr(action), uid: state.user?.id ?? 0, token: "" }));
    return code > 0 ? code : false;
  });
  ctx.defineFn("wp_nonce_field", (action = "-1", name = "_wpnonce", referer = true, display = true) => {
    const n = phpStr(ctx.callFn("wp_create_nonce", [action]));
    const nm = phpStr(ctx.callFn("esc_attr", [name]));
    let html = `<input type="hidden" id="${nm}" name="${nm}" value="${n}" />`;
    if (phpBool(referer)) {
      const reqUri = phpStr(ctx.callFn("esc_attr", [ctx.getGlobal("_SERVER")?.get?.("REQUEST_URI") || "/"]));
      html += `<input type="hidden" name="_wp_http_referer" value="${reqUri}" />`;
    }
    if (phpBool(display)) ctx.echo(html);
    return html;
  });
  ctx.defineFn("wp_nonce_url", (actionUrl: string, action = "-1", name = "_wpnonce") => {
    const n = phpStr(ctx.callFn("wp_create_nonce", [action]));
    return ctx.callFn("esc_html", [ctx.callFn("add_query_arg", [phpStr(name), n, phpStr(actionUrl)])]);
  });
  ctx.defineFn("wp_referer_field", (display = true) => {
    const reqUri = phpStr(ctx.callFn("esc_attr", [ctx.getGlobal("_SERVER")?.get?.("REQUEST_URI") || "/"]));
    const html = `<input type="hidden" name="_wp_http_referer" value="${reqUri}" />`;
    if (phpBool(display)) ctx.echo(html);
    return html;
  });
  ctx.defineFn("check_admin_referer", (action = "-1", queryArg = "_wpnonce") => {
    const req = ctx.getGlobal("_REQUEST");
    const argName = phpStr(queryArg) || "_wpnonce";
    const nonce = phpStr(req?.get?.(argName) ?? "");
    const result = ctx.callFn("wp_verify_nonce", [nonce, action]);
    if (!result) {
      ctx.callFn("wp_die", ["The link you followed has expired.", "", new PhpArray([["response", 403]])]);
    }
    return result;
  });
  ctx.defineFn("check_ajax_referer", (action = "-1", queryArg: any = false, stop = true) => {
    const req = ctx.getGlobal("_REQUEST");
    let nonce = "";
    if (queryArg) {
      nonce = phpStr(req?.get?.(phpStr(queryArg)) ?? "");
    } else {
      nonce = phpStr(req?.get?.("_ajax_nonce") ?? req?.get?.("_wpnonce") ?? "");
    }
    const result = ctx.callFn("wp_verify_nonce", [nonce, action]);
    if (!result && phpBool(stop)) {
      ctx.callFn("wp_die", ["-1", "", new PhpArray([["response", 403]])]);
    }
    return result;
  });
  ctx.defineFn("wp_hash", (data: string, scheme = "auth") =>
    phpStr(bridge.callHost("wp_hash", { data: phpStr(data), scheme: phpStr(scheme) }))
  );
  const saltCache = new Map<string, string>();
  ctx.defineFn("wp_salt", (scheme = "auth") => {
    const sc = phpStr(scheme) || "auth";
    let s = saltCache.get(sc);
    if (s === undefined) {
      s = phpStr(bridge.callHost("wp_salt", { scheme: sc }));
      saltCache.set(sc, s);
    }
    return s;
  });
  ctx.defineFn("wp_hash_password", (password: string) =>
    phpStr(bridge.callHost("wp_hash_password", { password: phpStr(password) }))
  );
  ctx.defineFn("wp_check_password", (password: string, hash: string) =>
    Boolean(bridge.callHost("wp_check_password", { password: phpStr(password), hash: phpStr(hash) }))
  );

  // Install focused modular WordPress SDK subsystems
  installFormattingAPI(ctx, bridge, state);
  installPostsAPI(ctx, bridge, state);
  installRewriteAPI(ctx, bridge, state);
  installTemplatesAndAssetsAPI(ctx, bridge, state);
  installUsersAndMediaAPI(ctx, bridge, state);
  installSettingsAndMetaAPI(ctx, bridge, state);
  installBlocksAPI(ctx, bridge, state);
  installZipAndGDExtensions(ctx, bridge);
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
