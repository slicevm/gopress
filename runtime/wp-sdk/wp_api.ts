/**
 * @gopress/wp-sdk — General WordPress Core API Bindings for SliceVM Isolates
 * Installs standard WordPress functions, template tags, conditional tags, WP_Error,
 * and $wpdb proxy into any PhpContext. Zero plugin- or theme-specific logic.
 */

import { PhpArray, PhpContext, deref, phpBool, phpInt, phpStr } from "../php-rt/context.ts";
import { HostBridge } from "./bridge.ts";

export class WP_Error {
  errors: Record<string, string[]> = {};
  error_data: Record<string, any> = {};
  constructor(code = "", message = "", data: any = null) {
    if (code) {
      this.errors[phpStr(code)] = [phpStr(message)];
      if (data !== null) this.error_data[phpStr(code)] = data;
    }
  }
  get_error_code(): string {
    return Object.keys(this.errors)[0] ?? "";
  }
  get_error_message(code?: string): string {
    const c = code || this.get_error_code();
    return this.errors[c]?.[0] ?? "";
  }
  has_errors(): boolean {
    return Object.keys(this.errors).length > 0;
  }
}

export class WP_Post {
  ID = 0;
  post_author = 1;
  post_date = "";
  post_date_gmt = "";
  post_content = "";
  post_title = "";
  post_excerpt = "";
  post_status = "publish";
  comment_status = "open";
  ping_status = "open";
  post_password = "";
  post_name = "";
  post_modified = "";
  post_parent = 0;
  guid = "";
  menu_order = 0;
  post_type = "post";
  post_mime_type = "";
  comment_count = 0;
  [key: string]: any;

  constructor(data?: any) {
    if (data && typeof data === "object") {
      Object.assign(this, data);
    }
  }
  to_array(): PhpArray {
    return PhpArray.from(this);
  }
}

export function wrapPost(raw: any): WP_Post | null {
  if (!raw || typeof raw !== "object") return null;
  if (raw instanceof WP_Post) return raw;
  return new WP_Post(raw);
}

export interface RequestState {
  query: any;
  posts: any[];
  postIdx: number;
  currentPost: any;
  user: any;
  themeSlug: string;
  parentThemeSlug: string;
  isAdmin: boolean;
}

export function installWordPressAPI(ctx: PhpContext, bridge: HostBridge, state: RequestState): void {
  // Standard WordPress Core Constants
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

  // General WP_Query class backed by GoPress Core's get_posts RPC
  class WP_Query_RT {
    posts: WP_Post[] = [];
    post_count = 0;
    found_posts = 0;
    current_post = -1;
    post: WP_Post | null = null;
    query_vars: PhpArray = new PhpArray();
    [key: string]: any;

    constructor(args?: any) {
      if (args !== undefined && args !== null) {
        this.query(args);
      }
    }
    query(args: any): PhpArray {
      const plain = args instanceof PhpArray ? args.toPlain() : (args || {});
      this.query_vars = PhpArray.from(plain);
      const rows = bridge.callHost("get_posts", normalizeQueryArgsForHost(plain)) ?? [];
      this.posts = (Array.isArray(rows) ? rows : []).map((r: any) => new WP_Post(r));
      this.post_count = this.posts.length;
      this.found_posts = this.posts.length;
      this.current_post = -1;
      this.post = this.posts[0] ?? null;
      return PhpArray.from(this.posts);
    }
    get_posts(): PhpArray {
      return PhpArray.from(this.posts);
    }
    have_posts(): boolean {
      return this.current_post + 1 < this.posts.length;
    }
    the_post(): WP_Post | null {
      if (this.current_post + 1 < this.posts.length) {
        this.current_post++;
        this.post = this.posts[this.current_post];
        return this.post;
      }
      return null;
    }
    get(k: string, def: any = ""): any {
      return this.query_vars.has(k) ? this.query_vars.get(k) : def;
    }
    set(k: string, v: any): void {
      this.query_vars.set(k, v);
    }
  }
  ctx.defineClass("WP_Query", WP_Query_RT);

  // Global $wpdb proxy backed by GoPress parameterized SQL host op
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

  // --- Hooks API ---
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
    // O(1) cross-sandbox filter bridge: only calls GoPress Core if ANOTHER warm sandbox hooked this tag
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

  // --- Escaping, Sanitization & Formatting (Zero-IPC Fast Path) ---
  const escHtml = (s: any) =>
    phpStr(s)
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;")
      .replace(/'/g, "&#039;");

  const escUrl = (raw: any) => {
    const s = phpStr(raw).trim();
    if (!s) return "";
    if (s.startsWith("/") || s.startsWith("#") || s.startsWith("?")) return escHtml(s);
    if (/^(https?|mailto|tel|ftp):/i.test(s)) return escHtml(s);
    return "";
  };

  ctx.defineFn("esc_html", escHtml);
  ctx.defineFn("esc_attr", escHtml);
  ctx.defineFn("esc_textarea", escHtml);
  ctx.defineFn("esc_url", escUrl);
  ctx.defineFn("esc_url_raw", (s: any) => phpStr(s).trim());
  ctx.defineFn("sanitize_url", (s: any) => phpStr(s).trim());
  ctx.defineFn("esc_js", (s: any) => phpStr(s).replace(/\\/g, "\\\\").replace(/'/g, "\\'").replace(/"/g, '\\"').replace(/\n/g, "\\n"));
  ctx.defineFn("wp_kses_post", (s: any) => phpStr(s).replace(/<script[\s\S]*?<\/script>/gi, ""));
  ctx.defineFn("wp_kses", (s: any) => phpStr(s).replace(/<script[\s\S]*?<\/script>/gi, ""));
  ctx.defineFn("wp_kses_data", (s: any) => phpStr(s).replace(/<script[\s\S]*?<\/script>/gi, ""));
  ctx.defineFn("wp_scrub_utf8", (s: any) => phpStr(s));
  ctx.defineFn("wp_check_invalid_utf8", (s: any) => phpStr(s));
  ctx.defineFn("wp_html_split", (s: any) => PhpArray.from(phpStr(s).split(/(<!--[\s\S]*?-->|<[^>]*>)/)));
  ctx.defineFn("wp_unslash", (v: any) => {
    const d = deref(v);
    if (d instanceof PhpArray) {
      const out = new PhpArray();
      for (const [k, item] of d.entries()) out.set(k, ctx.callFn("wp_unslash", [item]));
      return out;
    }
    return typeof d === "string" ? d.replace(/\\(['"\\])/g, "$1") : d;
  });
  ctx.defineFn("wp_slash", (v: any) => ctx.callFn("addslashes", [v]));
  ctx.defineFn("wp_normalize_path", (p: any) => phpStr(p).replace(/\\/g, "/").replace(/\/+/g, "/"));
  ctx.defineFn("path_is_absolute", (p: any) => {
    const s = phpStr(p);
    return s.startsWith("/") || /^[A-Za-z]:[\\/]/.test(s);
  });
  ctx.defineFn("path_join", (base: any, path: any) => {
    const p = phpStr(path);
    if (ctx.callFn("path_is_absolute", [p])) return p;
    const b = phpStr(base).replace(/\/+$/, "");
    return `${b}/${p.replace(/^\/+/, "")}`;
  });
  ctx.defineFn("add_query_arg", (...args: any[]) => {
    let params: Record<string, string> = {};
    const defaultUri = phpStr(ctx.getGlobal("_SERVER")?.get?.("REQUEST_URI") || "/");
    let baseUrl = "";
    if (args[0] instanceof PhpArray || (args[0] && typeof args[0] === "object")) {
      const arr = PhpArray.from(args[0]);
      for (const [k, v] of arr.entries()) params[String(k)] = phpStr(v);
      baseUrl = args[1] !== undefined ? phpStr(args[1]) : defaultUri;
    } else {
      params[phpStr(args[0])] = phpStr(args[1]);
      baseUrl = args[2] !== undefined ? phpStr(args[2]) : defaultUri;
    }
    try {
      const u = new URL(baseUrl, bridge.cfg.homeUrl);
      for (const [k, v] of Object.entries(params)) {
        if (v === "" || v === "false") u.searchParams.delete(k);
        else u.searchParams.set(k, v);
      }
      return baseUrl.startsWith("http") ? u.toString() : u.pathname + u.search + u.hash;
    } catch {
      return baseUrl;
    }
  });
  ctx.defineFn("remove_query_arg", (key: any, url?: string) => {
    const keys = key instanceof PhpArray ? key.values().map(phpStr) : [phpStr(key)];
    const baseUrl = url !== undefined ? phpStr(url) : bridge.cfg.homeUrl + "/";
    try {
      const u = new URL(baseUrl, bridge.cfg.homeUrl);
      for (const k of keys) u.searchParams.delete(k);
      return baseUrl.startsWith("http") ? u.toString() : u.pathname + u.search + u.hash;
    } catch {
      return baseUrl;
    }
  });
  ctx.defineFn("wp_list_pluck", (list: any, field: string, indexKey?: string) => {
    const out = new PhpArray();
    const f = phpStr(field);
    for (const [k, item] of PhpArray.from(deref(list)).entries()) {
      const val = item instanceof PhpArray ? item.get(f) : item?.[f];
      if (indexKey) {
        const ik = item instanceof PhpArray ? item.get(indexKey) : item?.[indexKey];
        out.set(ik ?? k, val);
      } else {
        out.set(k, val);
      }
    }
    return out;
  });
  ctx.defineFn("wp_parse_url", (u: any, comp?: any) => ctx.callFn("parse_url", comp !== undefined ? [u, comp] : [u]));
  ctx.defineFn("get_locale", () => "en_US");
  ctx.defineFn("determine_locale", () => "en_US");
  ctx.defineFn("is_multisite", () => false);
  ctx.defineFn("is_ssl", () => bridge.cfg.siteUrl.startsWith("https://"));
  ctx.defineFn("wp_doing_cron", () => false);
  ctx.defineFn("is_customize_preview", () => false);
  ctx.defineFn("has_custom_logo", () => false);
  ctx.defineFn("the_custom_logo", () => {});
  ctx.defineFn("has_post_thumbnail", () => false);
  ctx.defineFn("the_post_thumbnail", () => {});
  ctx.defineFn("post_password_required", () => false);
  ctx.defineFn("comments_open", () => state.currentPost?.comment_status === "open");
  ctx.defineFn("get_comments_number", () => state.currentPost?.comment_count ?? 0);
  ctx.defineFn("get_search_query", () => phpStr(state.query?.Args?.Search ?? ""));
  ctx.defineFn("get_search_form", (args?: any) => {
    const html = `<form role="search" method="get" class="search-form" action="${escUrl(bridge.cfg.homeUrl + "/")}"><label><input type="search" class="search-field" placeholder="Search..." value="${escHtml(state.query?.Args?.Search ?? "")}" name="s" /></label><input type="submit" class="search-submit" value="Search" /></form>`;
    const echoFlag = args instanceof PhpArray ? (args.has("echo") ? phpBool(args.get("echo")) : true) : true;
    if (echoFlag) ctx.echo(html);
    return html;
  });
  ctx.defineFn("wp_link_pages", () => "");
  ctx.defineFn("the_posts_navigation", () => {});
  ctx.defineFn("the_post_navigation", () => {});
  ctx.defineFn("get_the_archive_title", () => {
    if (state.query?.IsCategory) return `Category: ${escHtml(state.query?.Args?.CategoryName ?? "")}`;
    if (state.query?.IsTag) return `Tag: ${escHtml(state.query?.Args?.Tag ?? "")}`;
    return "Archives";
  });
  ctx.defineFn("the_archive_title", (before = "", after = "") => ctx.echo(phpStr(before) + phpStr(ctx.callFn("get_the_archive_title")) + phpStr(after)));
  ctx.defineFn("the_archive_description", () => {});
  ctx.defineFn("wp_get_theme", () => ({
    get: (k: string) => (k === "Version" ? "2.4" : state.themeSlug),
    get_stylesheet: () => state.themeSlug,
    get_template: () => state.themeSlug,
  }));
  ctx.defineFn("get_the_category_list", (sep = ", ") => {
    const id = state.currentPost?.ID ?? 0;
    if (!id) return "";
    const terms = bridge.callHost("wp_get_object_terms", { object_id: id, taxonomy: "category" }) ?? [];
    return terms.map((t: any) => `<a href="${escUrl(bridge.cfg.homeUrl + "/category/" + t.slug + "/")}">${escHtml(t.name)}</a>`).join(phpStr(sep));
  });
  ctx.defineFn("get_the_tag_list", (before = "", sep = ", ", after = "") => {
    const id = state.currentPost?.ID ?? 0;
    if (!id) return "";
    const terms = bridge.callHost("wp_get_object_terms", { object_id: id, taxonomy: "post_tag" }) ?? [];
    if (!terms.length) return "";
    return phpStr(before) + terms.map((t: any) => `<a href="${escUrl(bridge.cfg.homeUrl + "/tag/" + t.slug + "/")}">${escHtml(t.name)}</a>`).join(phpStr(sep)) + phpStr(after);
  });
  ctx.defineFn("maybe_unserialize", (v: any) => v);
  ctx.defineFn("maybe_serialize", (v: any) => (typeof v === "string" ? v : JSON.stringify(v instanceof PhpArray ? v.toPlain() : v)));
  ctx.defineFn("is_serialized", (v: any) => typeof v === "string" && /^[aObisd]:\d+:/.test(v));
  ctx.defineFn("wp_strip_all_tags", (s: any) => phpStr(s).replace(/<[^>]*>/g, "").trim());
  ctx.defineFn("sanitize_text_field", (s: any) => phpStr(s).replace(/<[^>]*>/g, "").replace(/\s+/g, " ").trim());
  ctx.defineFn("sanitize_title", (s: any) =>
    phpStr(s).toLowerCase().trim().replace(/[\s_]+/g, "-").replace(/[^a-z0-9-]/g, "").replace(/-+/g, "-").replace(/^-|-$/g, "")
  );
  ctx.defineFn("sanitize_key", (s: any) => phpStr(s).toLowerCase().replace(/[^a-z0-9_-]/g, ""));
  ctx.defineFn("sanitize_html_class", (s: any) => phpStr(s).replace(/[^A-Za-z0-9_-]/g, ""));
  ctx.defineFn("sanitize_email", (s: any) => phpStr(s).trim().replace(/[^a-zA-Z0-9.!#$%&'*+/=?^_`{|}~@-]/g, ""));
  ctx.defineFn("absint", (v: any) => Math.abs(phpInt(v)));
  ctx.defineFn("is_wp_error", (v: any) => deref(v) instanceof WP_Error);
  ctx.defineFn("trailingslashit", (s: any) => phpStr(s).replace(/\/+$/, "") + "/");
  ctx.defineFn("untrailingslashit", (s: any) => phpStr(s).replace(/\/+$/, ""));
  ctx.defineFn("wp_json_encode", (v: any) => ctx.callFn("json_encode", [v]));
  ctx.defineFn("wptexturize", (s: any) => phpStr(s).replace(/---/g, "&#8212;").replace(/--/g, "&#8211;").replace(/\.\.\./g, "&#8230;"));
  ctx.defineFn("wpautop", (s: any) => {
    const txt = phpStr(s).trim();
    if (!txt) return "";
    return txt
      .split(/\n\s*\n/)
      .map((blk) => {
        blk = blk.trim();
        if (!blk) return "";
        if (/^<(?:p|div|h[1-6]|ul|ol|li|blockquote|pre|table|form|section|article|header|footer|nav|figure|hr)/i.test(blk)) {
          return blk;
        }
        return `<p>${blk.replace(/\n/g, "<br />\n")}</p>`;
      })
      .join("\n");
  });

  ctx.defineFn("wp_parse_args", (args: any, defaults: any = new PhpArray()) => {
    const out = PhpArray.from(deref(defaults)).clone();
    const incoming = PhpArray.from(deref(args));
    for (const [k, v] of incoming.entries()) out.set(k, v);
    return out;
  });

  // --- i18n ---
  ctx.defineFn("__", (text: any) => phpStr(text));
  ctx.defineFn("_x", (text: any) => phpStr(text));
  ctx.defineFn("_n", (single: any, plural: any, num: any) => (phpInt(num) === 1 ? phpStr(single) : phpStr(plural)));
  ctx.defineFn("_e", (text: any) => ctx.echo(phpStr(text)));
  ctx.defineFn("esc_html__", (text: any) => escHtml(text));
  ctx.defineFn("esc_html_x", (text: any) => escHtml(text));
  ctx.defineFn("esc_html_e", (text: any) => ctx.echo(escHtml(text)));
  ctx.defineFn("esc_attr__", (text: any) => escHtml(text));
  ctx.defineFn("esc_attr_e", (text: any) => ctx.echo(escHtml(text)));
  ctx.defineFn("load_plugin_textdomain", () => true);
  ctx.defineFn("load_theme_textdomain", () => true);
  ctx.defineFn("is_rtl", () => false);

  // --- Options & Transients ---
  ctx.defineFn("get_option", (name: string, def: any = false) => {
    const k = phpStr(name);
    if (bridge.optionCache.has(k)) {
      return bridge.optionCache.get(k);
    }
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

  // --- Native Go Object Cache (wp_cache_*) ---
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

  // --- Native Go WP-Cron ---
  ctx.defineFn("wp_schedule_event", (ts: any, rec: string, hook: string, args: any = []) =>
    Boolean(bridge.callHost("wp_schedule_event", { timestamp: phpInt(ts), recurrence: phpStr(rec), hook: phpStr(hook), args: args instanceof PhpArray ? args.values() : (Array.isArray(args) ? args : []) }))
  );
  ctx.defineFn("wp_schedule_single_event", (ts: any, hook: string, args: any = []) =>
    Boolean(bridge.callHost("wp_schedule_single_event", { timestamp: phpInt(ts), hook: phpStr(hook), args: args instanceof PhpArray ? args.values() : (Array.isArray(args) ? args : []) }))
  );
  ctx.defineFn("wp_next_scheduled", (hook: string, args: any = []) =>
    bridge.callHost("wp_next_scheduled", { hook: phpStr(hook), args: args instanceof PhpArray ? args.values() : (Array.isArray(args) ? args : []) }) ?? false
  );
  ctx.defineFn("wp_unschedule_event", (_ts: any, hook: string, args: any = []) =>
    Boolean(bridge.callHost("wp_unschedule_event", { hook: phpStr(hook), args: args instanceof PhpArray ? args.values() : (Array.isArray(args) ? args : []) }))
  );

  // --- URLs & Paths (Parent = template, Child/Active = stylesheet) ---
  ctx.defineFn("home_url", (path = "") => `${bridge.cfg.homeUrl}/${phpStr(path).replace(/^\/+/, "")}`);
  ctx.defineFn("site_url", (path = "") => `${bridge.cfg.siteUrl}/${phpStr(path).replace(/^\/+/, "")}`);
  ctx.defineFn("admin_url", (path = "") => `${bridge.cfg.siteUrl}/wp-admin/${phpStr(path).replace(/^\/+/, "")}`);
  ctx.defineFn("rest_url", (path = "") => `${bridge.cfg.siteUrl}/wp-json/${phpStr(path).replace(/^\/+/, "")}`);
  ctx.defineFn("get_template_directory", () => `themes/${state.parentThemeSlug || state.themeSlug}`);
  ctx.defineFn("get_stylesheet_directory", () => `themes/${state.themeSlug}`);
  ctx.defineFn("get_template_directory_uri", () => `${bridge.cfg.siteUrl}/wp-content/themes/${state.parentThemeSlug || state.themeSlug}`);
  ctx.defineFn("get_stylesheet_directory_uri", () => `${bridge.cfg.siteUrl}/wp-content/themes/${state.themeSlug}`);
  ctx.defineFn("get_stylesheet_uri", () => `${bridge.cfg.siteUrl}/wp-content/themes/${state.themeSlug}/style.css`);
  ctx.defineFn("get_theme_file_path", (f = "") => {
    const clean = phpStr(f).replace(/^\/+/, "");
    const child = `themes/${state.themeSlug}/${clean}`;
    if (ctx.modules.has(child) || ctx.vfsFiles.has(child)) return child;
    return `themes/${state.parentThemeSlug || state.themeSlug}/${clean}`;
  });
  ctx.defineFn("get_theme_file_uri", (f = "") => `${bridge.cfg.siteUrl}/wp-content/themes/${state.themeSlug}/${phpStr(f).replace(/^\/+/, "")}`);
  ctx.defineFn("plugin_dir_path", (f: string) => {
    const d = phpStr(ctx.callFn("dirname", [f]));
    return d.endsWith("/") ? d : d + "/";
  });
  ctx.defineFn("plugin_dir_url", (f: string) => {
    const norm = ctx.normalizeVfsPath(phpStr(ctx.callFn("dirname", [f])));
    return `${bridge.cfg.siteUrl}/wp-content/${norm}/`;
  });
  ctx.defineFn("plugins_url", (path = "", plugin = "") => {
    const base = plugin ? ctx.normalizeVfsPath(phpStr(ctx.callFn("dirname", [plugin]))) : "plugins";
    const rel = phpStr(path).replace(/^\/+/, "");
    return `${bridge.cfg.siteUrl}/wp-content/${base}${rel ? "/" + rel : ""}`;
  });
  ctx.defineFn("plugin_basename", (f: string) => ctx.normalizeVfsPath(f).replace(/^plugins\//, ""));
  ctx.defineFn("get_bloginfo", (show = "name") => {
    switch (phpStr(show)) {
      case "description": return phpStr(ctx.callFn("get_option", ["blogdescription", ""]));
      case "charset": return "UTF-8";
      case "language": return "en-US";
      case "url": case "wpurl": return bridge.cfg.homeUrl;
      case "version": return "7.1.5";
      default: return phpStr(ctx.callFn("get_option", ["blogname", "GoPress"]));
    }
  });
  ctx.defineFn("bloginfo", (show = "name") => ctx.echo(ctx.callFn("get_bloginfo", [show])));
  ctx.defineFn("language_attributes", () => ctx.echo('lang="en-US"'));

  // --- The Loop, Posts, Meta, Terms & Template Tags ---
  ctx.defineFn("have_posts", () => state.postIdx + 1 < state.posts.length);
  ctx.defineFn("in_the_loop", () => state.postIdx >= 0 && state.postIdx < state.posts.length);
  ctx.defineFn("the_post", () => {
    if (state.postIdx + 1 < state.posts.length) {
      state.postIdx++;
      state.currentPost = state.posts[state.postIdx];
      ctx.setGlobal("post", state.currentPost);
      ctx.callFn("do_action", ["the_post", state.currentPost]);
    }
  });
  ctx.defineFn("rewind_posts", () => { state.postIdx = -1; });
  ctx.defineFn("get_the_ID", () => state.currentPost?.ID ?? 0);
  ctx.defineFn("the_ID", () => ctx.echo(state.currentPost?.ID ?? 0));
  ctx.defineFn("get_post_type", (p?: any) => (p?.post_type ?? state.currentPost?.post_type ?? "post"));
  ctx.defineFn("get_the_title", (p?: any) => {
    const post = typeof p === "number" ? bridge.callHost("get_post", { id: p }) : (p || state.currentPost);
    const raw = post?.post_title ?? "";
    return phpStr(ctx.callFn("apply_filters", ["the_title", raw, post?.ID ?? 0]));
  });
  ctx.defineFn("the_title", (before = "", after = "", display = true) => {
    const t = phpStr(ctx.callFn("get_the_title"));
    if (!t) return "";
    const out = phpStr(before) + t + phpStr(after);
    if (phpBool(display)) ctx.echo(out);
    return out;
  });
  ctx.defineFn("get_the_content", () => state.currentPost?.post_content ?? "");
  ctx.defineFn("the_content", () => {
    let raw = phpStr(state.currentPost?.post_content ?? "");
    raw = phpStr(ctx.callFn("wpautop", [raw]));
    raw = phpStr(ctx.callFn("do_shortcode", [raw]));
    raw = phpStr(ctx.callFn("apply_filters", ["the_content", raw]));
    ctx.echo(raw);
  });
  ctx.defineFn("get_the_excerpt", () => {
    const p = state.currentPost;
    if (!p) return "";
    if (p.post_excerpt) return p.post_excerpt;
    const plain = phpStr(ctx.callFn("wp_strip_all_tags", [p.post_content ?? ""]));
    return plain.length > 180 ? plain.slice(0, 180) + " [...]" : plain;
  });
  ctx.defineFn("the_excerpt", () => ctx.echo(`<p>${escHtml(ctx.callFn("get_the_excerpt"))}</p>`));
  ctx.defineFn("get_permalink", (p?: any) => {
    const post = typeof p === "number" ? bridge.callHost("get_post", { id: p }) : (p || state.currentPost);
    if (!post) return bridge.cfg.homeUrl + "/";
    if (post.post_type === "post" && post.post_date && post.post_date.length >= 7) {
      return `${bridge.cfg.homeUrl}/${post.post_date.slice(0, 4)}/${post.post_date.slice(5, 7)}/${post.post_name}/`;
    }
    return `${bridge.cfg.homeUrl}/${post.post_name}/`;
  });
  ctx.defineFn("the_permalink", () => ctx.echo(escUrl(ctx.callFn("get_permalink"))));
  ctx.defineFn("get_the_date", () => state.currentPost?.post_date?.slice(0, 10) ?? "");
  ctx.defineFn("the_date", () => ctx.echo(ctx.callFn("get_the_date")));
  ctx.defineFn("get_the_author", () => "admin");
  ctx.defineFn("the_author", () => ctx.echo("admin"));

  ctx.defineFn("get_post", (id?: any) => {
    if (!id) return wrapPost(state.currentPost);
    if (id instanceof WP_Post) return id;
    if (typeof id === "object" && id.ID) return wrapPost(id);
    return wrapPost(bridge.callHost("get_post", { id: phpInt(id) }));
  });
  ctx.defineFn("get_posts", (args: any = new PhpArray()) => {
    const plain = args instanceof PhpArray ? args.toPlain() : (args || {});
    const rows = bridge.callHost("get_posts", normalizeQueryArgsForHost(plain)) ?? [];
    return PhpArray.from((Array.isArray(rows) ? rows : []).map((r: any) => new WP_Post(r)));
  });
  ctx.defineFn("get_post_meta", (postId: any, key = "", single = false) => {
    const res = bridge.callHost("get_post_meta", { post_id: phpInt(postId), key: phpStr(key), single: phpBool(single) });
    if (Array.isArray(res) || (res && typeof res === "object" && !single)) return PhpArray.from(res);
    return res ?? (phpBool(single) ? "" : new PhpArray());
  });
  ctx.defineFn("metadata_exists", (metaType: string, objectId: any, metaKey: string) => {
    if (phpStr(metaType) !== "post") return false;
    const vals = bridge.callHost("get_post_meta", { post_id: phpInt(objectId), key: phpStr(metaKey), single: false });
    return Array.isArray(vals) && vals.length > 0;
  });
  ctx.defineFn("update_post_meta", (postId: any, key: string, val: any) =>
    Boolean(bridge.callHost("update_post_meta", { post_id: phpInt(postId), key: phpStr(key), value: val instanceof PhpArray ? val.toPlain() : val }))
  );
  ctx.defineFn("get_terms", (args: any) => {
    const tax = typeof args === "string" ? args : (args instanceof PhpArray ? phpStr(args.get("taxonomy")) : phpStr(args?.taxonomy));
    return PhpArray.from(bridge.callHost("get_terms", { taxonomy: tax }) ?? []);
  });
  ctx.defineFn("wp_get_object_terms", (id: any, tax: string) =>
    PhpArray.from(bridge.callHost("wp_get_object_terms", { object_id: phpInt(id), taxonomy: phpStr(tax) }) ?? [])
  );

  // --- Theme Template Loading (Child theme first, then Parent theme fallback) ---
  const requireThemeFile = (rel: string) => {
    const child = `themes/${state.themeSlug}/${rel}`;
    if (ctx.requireFile(child, false, true) !== false) return true;
    const parent = state.parentThemeSlug || state.themeSlug;
    if (parent !== state.themeSlug) {
      return ctx.requireFile(`themes/${parent}/${rel}`, false, true) !== false;
    }
    return false;
  };
  ctx.defineFn("get_header", (name = "") => {
    ctx.callFn("do_action", ["get_header", name]);
    if (name && requireThemeFile(`header-${phpStr(name)}.php`)) return;
    requireThemeFile("header.php");
  });
  ctx.defineFn("get_footer", (name = "") => {
    ctx.callFn("do_action", ["get_footer", name]);
    if (name && requireThemeFile(`footer-${phpStr(name)}.php`)) return;
    requireThemeFile("footer.php");
  });
  ctx.defineFn("get_sidebar", (name = "") => {
    ctx.callFn("do_action", ["get_sidebar", name]);
    if (name && requireThemeFile(`sidebar-${phpStr(name)}.php`)) return;
    requireThemeFile("sidebar.php");
  });
  ctx.defineFn("get_template_part", (slug: string, name = "", args?: any) => {
    if (name && requireThemeFile(`${phpStr(slug)}-${phpStr(name)}.php`)) return;
    requireThemeFile(`${phpStr(slug)}.php`);
  });
  ctx.defineFn("comments_template", () => {
    requireThemeFile("comments.php");
  });
  ctx.defineFn("wp_head", () => {
    const siteName = escHtml(ctx.callFn("get_bloginfo", ["name"]));
    const title = state.currentPost && (state.query?.IsSingle || state.query?.IsPage)
      ? `${escHtml(state.currentPost.post_title)} &#8211; ${siteName}`
      : siteName;
    ctx.echo(`<title>${title}</title>\n`);
    ctx.callFn("do_action", ["wp_head"]);
    for (const s of bridge.enqueuedStyles) {
      if (s.src) {
        const href = s.ver ? `${s.src}${s.src.includes("?") ? "&" : "?"}ver=${encodeURIComponent(s.ver)}` : s.src;
        ctx.echo(`<link rel='stylesheet' id='${escHtml(s.handle)}-css' href='${escUrl(href)}' media='${escHtml(s.media)}' />\n`);
      }
      const inline = bridge.inlineStyles.get(s.handle);
      if (inline && inline.length > 0) {
        ctx.echo(`<style id='${escHtml(s.handle)}-inline-css'>\n${inline.join("\n")}\n</style>\n`);
      }
    }
    for (const s of bridge.enqueuedScripts) {
      if (!s.inFooter && s.src) {
        ctx.echo(`<script src='${escUrl(s.src)}' id='${escHtml(s.handle)}-js'></script>\n`);
      }
    }
  });
  ctx.defineFn("wp_footer", () => {
    ctx.callFn("do_action", ["wp_footer"]);
    for (const loc of bridge.localizedScripts) {
      ctx.echo(`<script id='${escHtml(loc.handle)}-js-extra'>var ${loc.objectName} = ${JSON.stringify(loc.data)};</script>\n`);
    }
    for (const s of bridge.enqueuedScripts) {
      if (s.inFooter && s.src) ctx.echo(`<script src='${escUrl(s.src)}' id='${escHtml(s.handle)}-js'></script>\n`);
    }
  });
  ctx.defineFn("wp_body_open", () => ctx.callFn("do_action", ["wp_body_open"]));
  ctx.defineFn("get_body_class", (extra: any = "") => {
    const classes: string[] = ["wp-embed-responsive", `wp-theme-${state.themeSlug}`];
    if (state.query?.IsHome) classes.push("home", "blog", "hfeed");
    if (state.query?.IsSingle) classes.push("single", "single-post");
    if (state.query?.IsPage) classes.push("page");
    if (state.query?.IsArchive) classes.push("archive");
    if (state.query?.Is404) classes.push("error404");
    if (extra) {
      if (extra instanceof PhpArray) classes.push(...extra.values().map(phpStr));
      else classes.push(...phpStr(extra).split(/\s+/).filter(Boolean));
    }
    const filtered = ctx.callFn("apply_filters", ["body_class", PhpArray.from(classes), extra]);
    return PhpArray.from(filtered);
  });
  ctx.defineFn("body_class", (extra: any = "") => {
    const arr: PhpArray = ctx.callFn("get_body_class", [extra]);
    ctx.echo(`class="${escHtml(arr.values().map(phpStr).filter(Boolean).join(" "))}"`);
  });
  ctx.defineFn("get_post_class", (extra: any = "") => {
    const p = state.currentPost;
    const classes = ["post", p ? `post-${p.ID}` : "", p ? `type-${p.post_type}` : "", p ? `status-${p.post_status}` : "", "hentry"].filter(Boolean);
    if (extra) classes.push(phpStr(extra));
    const filtered = ctx.callFn("apply_filters", ["post_class", PhpArray.from(classes), extra, p?.ID ?? 0]);
    return PhpArray.from(filtered);
  });
  ctx.defineFn("post_class", (extra: any = "") => {
    const arr: PhpArray = ctx.callFn("get_post_class", [extra]);
    ctx.echo(`class="${escHtml(arr.values().map(phpStr).filter(Boolean).join(" "))}"`);
  });
  ctx.defineFn("add_theme_support", (feat: string, ...args: any[]) => { bridge.themeSupports.set(phpStr(feat), args.length ? args : true); });
  ctx.defineFn("current_theme_supports", (feat: string) => bridge.themeSupports.has(phpStr(feat)));
  ctx.defineFn("get_theme_support", (feat: string) => {
    const v = bridge.themeSupports.get(phpStr(feat));
    if (v === undefined) return false;
    return Array.isArray(v) ? PhpArray.from(v) : v;
  });
  ctx.defineFn("get_theme_mod", (_name: string, def: any = false) => def);
  ctx.defineFn("get_background_color", () => {
    const sup = bridge.themeSupports.get("custom-background");
    let defColor = "";
    if (Array.isArray(sup) && sup[0] instanceof PhpArray) {
      defColor = phpStr(sup[0].get("default-color") ?? "");
    }
    const mod = ctx.callFn("get_theme_mod", ["background_color", defColor]);
    return phpStr(mod || defColor).replace(/^#/, "");
  });
  ctx.defineFn("register_nav_menus", (locs: any) => {
    for (const [k, v] of PhpArray.from(locs).entries()) bridge.navMenus.set(String(k), phpStr(v));
  });
  ctx.defineFn("has_nav_menu", (loc: string) => bridge.navMenus.has(phpStr(loc)));
  ctx.defineFn("wp_nav_menu", (args: any = new PhpArray()) => {
    const a = PhpArray.from(deref(args));
    const menuClass = escHtml(phpStr(a.get("menu_class") || "menu-wrapper"));
    const containerVal = a.has("container") ? a.get("container") : "div";
    const containerClass = escHtml(phpStr(a.get("container_class") || "primary-menu-container"));
    const itemsWrap = a.has("items_wrap") ? phpStr(a.get("items_wrap")) : `<ul id="primary-menu-list" class="${menuClass}">%3$s</ul>`;
    const pages = bridge.callHost("get_posts", { post_type: ["page"], post_status: ["publish"], posts_per_page: 10, orderby: "menu_order", order: "ASC" }) ?? [];
    const items: string[] = [
      `<li class="menu-item"><a href="${escUrl(bridge.cfg.homeUrl + "/")}">Home</a></li>`,
    ];
    for (const pg of (Array.isArray(pages) ? pages : [])) {
      items.push(`<li class="menu-item"><a href="${escUrl(bridge.cfg.homeUrl + "/" + pg.post_name + "/")}">${escHtml(pg.post_title)}</a></li>`);
    }
    items.push(`<li class="menu-item"><a href="${escUrl(bridge.cfg.siteUrl + "/wp-admin/")}">WP Admin</a></li>`);
    const wrapped = itemsWrap.replace("%3$s", items.join("")).replace("%1$s", "primary-menu-list").replace("%2$s", menuClass);
    const html = containerVal === false || containerVal === "" ? wrapped : `<div class="${containerClass}">${wrapped}</div>`;
    const echoFlag = a.has("echo") ? phpBool(a.get("echo")) : true;
    if (echoFlag) ctx.echo(html);
    return html;
  });
  ctx.defineFn("register_sidebar", (args: any) => { bridge.sidebars.push(args); return `sidebar-${bridge.sidebars.length}`; });
  ctx.defineFn("is_active_sidebar", () => false);
  ctx.defineFn("dynamic_sidebar", () => false);

  // --- Conditional Tags ---
  ctx.defineFn("is_home", () => Boolean(state.query?.IsHome));
  ctx.defineFn("is_front_page", () => Boolean(state.query?.IsFrontPage));
  ctx.defineFn("is_single", () => Boolean(state.query?.IsSingle));
  ctx.defineFn("is_page", () => Boolean(state.query?.IsPage));
  ctx.defineFn("is_singular", () => Boolean(state.query?.IsSingular));
  ctx.defineFn("is_archive", () => Boolean(state.query?.IsArchive));
  ctx.defineFn("is_category", () => Boolean(state.query?.IsCategory));
  ctx.defineFn("is_tag", () => Boolean(state.query?.IsTag));
  ctx.defineFn("is_search", () => Boolean(state.query?.IsSearch));
  ctx.defineFn("is_404", () => Boolean(state.query?.Is404));
  ctx.defineFn("is_admin", () => state.isAdmin);
  ctx.defineFn("is_user_logged_in", () => Boolean(state.user && state.user.id > 0));
  ctx.defineFn("current_user_can", (cap: string) => Boolean(state.user?.capabilities?.[phpStr(cap)] || state.user?.roles?.includes("administrator")));
  ctx.defineFn("wp_doing_ajax", () => false);

  // --- Shortcodes, Post Types, Taxonomies, REST Routes, Assets ---
  ctx.defineFn("add_shortcode", (tag: string, cb: any) => {
    bridge.registerShortcode(phpStr(tag), cb);
    bridge.callHost("register_shortcode", { tag: phpStr(tag) });
  });
  ctx.defineFn("shortcode_atts", (pairs: any, atts: any) => {
    const out = new PhpArray();
    const def = PhpArray.from(deref(pairs));
    const prov = PhpArray.from(deref(atts));
    for (const [k, v] of def.entries()) {
      out.set(k, prov.has(k) ? prov.get(k) : v);
    }
    return out;
  });
  ctx.defineFn("do_shortcode", (src: string) => {
    let s = phpStr(src);
    if (!s.includes("[")) return s;
    // Expand both local shortcodes (zero IPC) and remote sandbox-owned shortcodes (1 warm loopback RPC)
    const allTagSet = new Set<string>([...bridge.shortcodes.keys(), ...bridge.remoteShortcodes]);
    if (allTagSet.size > 0) {
      const tags = Array.from(allTagSet)
        .map((t) => t.replace(/[.*+?^${}()|[\]\\]/g, "\\$&"))
        .join("|");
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
          const remoteHTML = bridge.callHost("invoke_remote_shortcode", {
            tag,
            atts: atts.toPlain(),
            inner,
          });
          if (typeof remoteHTML === "string") rendered = remoteHTML;
        }
        if (pre === "[") out += "[";
        out += rendered;
        if (post === "]") out += "]";
        pos = nextPos;
      }
      s = out;
    }
    return s;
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
    const cb = a.get("callback");
    const cbId = bridge.registerRestRoute(phpStr(ns), phpStr(route), methods, cb);
    bridge.callHost("register_rest_route", {
      namespace: phpStr(ns),
      route: phpStr(route),
      methods,
      callback_id: cbId,
    });
    return true;
  });

  ctx.defineFn("wp_register_style", (handle: string, src = "", deps: any = [], ver = "", media = "all") => {
    const h = phpStr(handle);
    bridge.registeredStyles.set(h, {
      handle: h,
      src: phpStr(src),
      deps: deps instanceof PhpArray ? deps.values().map(phpStr) : [],
      ver: phpStr(ver),
      media: phpStr(media) || "all",
    });
    return true;
  });
  ctx.defineFn("wp_enqueue_style", (handle: string, src = "", deps: any = [], ver = "", media = "all") => {
    const h = phpStr(handle);
    let rec = bridge.registeredStyles.get(h);
    if (phpStr(src) || !rec) {
      rec = {
        handle: h,
        src: phpStr(src),
        deps: deps instanceof PhpArray ? deps.values().map(phpStr) : [],
        ver: phpStr(ver),
        media: phpStr(media) || "all",
      };
      bridge.registeredStyles.set(h, rec);
    }
    if (!bridge.enqueuedStyles.some((e) => e.handle === h)) {
      bridge.enqueuedStyles.push(rec);
    }
  });
  ctx.defineFn("wp_style_add_data", () => true);
  ctx.defineFn("wp_add_inline_style", (handle: string, css: string) => {
    const h = phpStr(handle);
    const list = bridge.inlineStyles.get(h) ?? [];
    list.push(phpStr(css));
    bridge.inlineStyles.set(h, list);
    return true;
  });
  ctx.defineFn("wp_register_script", (handle: string, src = "", deps: any = [], ver = "", inFooter = false) => {
    const h = phpStr(handle);
    bridge.registeredScripts.set(h, {
      handle: h,
      src: phpStr(src),
      deps: deps instanceof PhpArray ? deps.values().map(phpStr) : [],
      ver: phpStr(ver),
      inFooter: phpBool(inFooter),
    });
    return true;
  });
  ctx.defineFn("wp_enqueue_script", (handle: string, src = "", deps: any = [], ver = "", inFooter = false) => {
    const h = phpStr(handle);
    let rec = bridge.registeredScripts.get(h);
    if (phpStr(src) || !rec) {
      rec = {
        handle: h,
        src: phpStr(src),
        deps: deps instanceof PhpArray ? deps.values().map(phpStr) : [],
        ver: phpStr(ver),
        inFooter: phpBool(inFooter),
      };
      bridge.registeredScripts.set(h, rec);
    }
    if (!bridge.enqueuedScripts.some((e) => e.handle === h)) {
      bridge.enqueuedScripts.push(rec);
    }
  });
  ctx.defineFn("wp_add_inline_script", () => true);
  ctx.defineFn("wp_style_is", (handle: string) => bridge.enqueuedStyles.some((e) => e.handle === phpStr(handle)));
  ctx.defineFn("wp_script_is", (handle: string) => bridge.enqueuedScripts.some((e) => e.handle === phpStr(handle)));
  ctx.defineFn("wp_localize_script", (handle: string, objName: string, data: any) => {
    bridge.localizedScripts.push({
      handle: phpStr(handle),
      objectName: phpStr(objName),
      data: data instanceof PhpArray ? data.toPlain() : data,
    });
    return true;
  });

  // --- Guarded Outbound HTTP, Mail, Nonces & Admin ---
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

  // Admin menus / settings / cron registrations (general structured records for /wp-admin/)
  ctx.defineFn("add_menu_page", (pageTitle: any, menuTitle: any, cap: any, slug: any, cb?: any) => {
    const s = phpStr(slug);
    if (!bridge.adminMenus.some((m) => m.slug === s)) {
      bridge.adminMenus.push({ title: phpStr(pageTitle), menuTitle: phpStr(menuTitle), capability: phpStr(cap), slug: s, cb });
    }
    return s;
  });
  ctx.defineFn("add_submenu_page", (_parent: any, pageTitle: any, menuTitle: any, cap: any, slug: any, cb?: any) => {
    const s = phpStr(slug);
    if (!bridge.adminMenus.some((m) => m.slug === s)) {
      bridge.adminMenus.push({ title: phpStr(pageTitle), menuTitle: phpStr(menuTitle), capability: phpStr(cap), slug: s, cb });
    }
    return s;
  });
  ctx.defineFn("add_options_page", (pageTitle: any, menuTitle: any, cap: any, slug: any, cb?: any) => {
    const s = phpStr(slug);
    if (!bridge.adminMenus.some((m) => m.slug === s)) {
      bridge.adminMenus.push({ title: phpStr(pageTitle), menuTitle: phpStr(menuTitle), capability: phpStr(cap), slug: s, cb });
    }
    return s;
  });
  ctx.defineFn("register_setting", () => true);
  ctx.defineFn("add_meta_box", () => true);
  ctx.defineFn("wp_schedule_event", () => true);
  ctx.defineFn("wp_next_scheduled", () => false);
  ctx.defineFn("register_activation_hook", () => true);
  ctx.defineFn("register_deactivation_hook", () => true);
  ctx.defineFn("register_block_type", () => true);
}

function normalizeQueryArgsForHost(plain: Record<string, any>): Record<string, any> {
  const out: Record<string, any> = { ...plain };
  if (typeof out.post_type === "string") out.post_type = [out.post_type];
  if (typeof out.post_status === "string") out.post_status = [out.post_status];
  if (out.numberposts !== undefined && out.posts_per_page === undefined) out.posts_per_page = Number(out.numberposts);
  if (out.posts_per_page !== undefined) out.posts_per_page = Number(out.posts_per_page);
  if (out.p !== undefined) out.p = Number(out.p);
  if (out.page_id !== undefined) out.page_id = Number(out.page_id);
  if (out.post_parent !== undefined) out.post_parent = Number(out.post_parent);
  return out;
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

function unwrapPrepared(q: any): { sql: string; args: any[] } {
  if (q && typeof q === "object" && q.__prepared) {
    let idx = 0;
    const bound: any[] = [];
    const sql = String(q.sql).replace(/%([sdf%])/g, (_m, spec) => {
      if (spec === "%") return "%";
      bound.push(q.args[idx++]);
      return "?";
    });
    return { sql, args: bound };
  }
  return { sql: phpStr(q), args: [] };
}
