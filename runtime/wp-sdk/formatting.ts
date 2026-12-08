/**
 * @gopress/wp-sdk — Escaping, Sanitization, Formatting, Paths, URLs & i18n (Zero-IPC Fast Path)
 */

import { PhpArray, PhpContext, deref, phpInt, phpStr } from "../php-rt/context.ts";
import { HostBridge } from "./bridge.ts";
import { RequestState, WP_Error, escHtml, escUrl } from "./types.ts";

export function installFormattingAPI(ctx: PhpContext, bridge: HostBridge, state: RequestState): void {
  // Escaping & Sanitization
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
    const params: Record<string, string> = {};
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
  ctx.defineFn("maybe_unserialize", (v: any) => v);
  ctx.defineFn("maybe_serialize", (v: any) => (typeof v === "string" ? v : JSON.stringify(v instanceof PhpArray ? v.toPlain() : v)));
  ctx.defineFn("is_serialized", (v: any) => typeof v === "string" && /^[aObisd]:\d+:/.test(v));
  ctx.defineFn("wp_strip_all_tags", (s: any, removeBreaks = false) => {
    let out = phpStr(s).replace(/<(script|style)[^>]*>[\s\S]*?<\/\1>/gi, "").replace(/<[^>]*>/g, "");
    if (removeBreaks) out = out.replace(/[\r\n\t ]+/g, " ");
    return out.trim();
  });
  ctx.defineFn("wp_specialchars_decode", (s: any) =>
    phpStr(s).replace(/&quot;/g, '"').replace(/&#039;|&#x27;|&apos;/g, "'").replace(/&lt;/g, "<").replace(/&gt;/g, ">").replace(/&amp;/g, "&")
  );
  ctx.defineFn("wp_parse_str", (s: any, outRef?: any) => ctx.callFn("parse_str", [s, outRef]));
  ctx.defineFn("wp_http_validate_url", (u: any) => {
    try {
      const parsed = new URL(phpStr(u).trim());
      return parsed.protocol === "http:" || parsed.protocol === "https:" ? parsed.toString() : false;
    } catch { return false; }
  });
  ctx.defineFn("remove_accents", (s: any) => phpStr(s).normalize("NFD").replace(/[\u0300-\u036f]/g, ""));
  ctx.defineFn("ent2ncr", (s: any) => phpStr(s));
  ctx.defineFn("convert_chars", (s: any) => phpStr(s));
  ctx.defineFn("capital_P_dangit", (s: any) => phpStr(s));
  ctx.defineFn("sanitize_option", (_opt: any, val: any) => val);
  ctx.defineFn("wp_list_filter", (list: any, args: any = new PhpArray(), operator = "AND") => {
    const out = new PhpArray();
    const conds = PhpArray.from(deref(args)).entries();
    const op = phpStr(operator).toUpperCase();
    for (const [k, item] of PhpArray.from(deref(list)).entries()) {
      let matched = 0;
      for (const [ck, cv] of conds) {
        const iv = item instanceof PhpArray ? item.get(ck) : item?.[ck];
        if (iv == cv) matched++;
      }
      const keep = op === "OR" ? matched > 0 : op === "NOT" ? matched === 0 : matched === conds.length;
      if (keep) out.set(k, item);
    }
    return out;
  });
  ctx.defineFn("wp_filter_object_list", (list: any, args: any = new PhpArray(), operator = "AND", field?: string) => {
    const filtered = ctx.callFn("wp_list_filter", [list, args, operator]);
    return field ? ctx.callFn("wp_list_pluck", [filtered, field]) : filtered;
  });
  ctx.defineFn("mysql2date", (fmt: string, dateStr: string) => {
    const raw = phpStr(dateStr);
    if (!raw || raw.startsWith("0000-00-00")) return false;
    const d = new Date(raw.replace(" ", "T") + (raw.includes("T") || raw.endsWith("Z") ? "" : "Z"));
    if (Number.isNaN(d.getTime())) return false;
    const f = phpStr(fmt);
    if (f === "U" || f === "G") return Math.floor(d.getTime() / 1000);
    if (f === "c") return d.toISOString().replace(/\.\d{3}Z$/, "+00:00");
    return ctx.callFn("gmdate", [f, Math.floor(d.getTime() / 1000)]);
  });
  ctx.defineFn("wp_date", (fmt: string, ts?: any) => ctx.callFn("gmdate", ts !== undefined ? [fmt, ts] : [fmt]));
  ctx.defineFn("current_time", (type: string, gmt = 0) => {
    const t = phpStr(type);
    if (t === "timestamp" || t === "U") return Math.floor(Date.now() / 1000);
    if (t === "mysql") return ctx.callFn(gmt ? "gmdate" : "date", ["Y-m-d H:i:s"]);
    return ctx.callFn(gmt ? "gmdate" : "date", [t]);
  });
  ctx.defineFn("wp_timezone_string", () => phpStr(ctx.callFn("get_option", ["timezone_string", "UTC"])) || "UTC");
  ctx.defineFn("wp_timezone", () => {
    const TzCls = ctx.getClass("DateTimeZone");
    return TzCls ? new TzCls(ctx.callFn("wp_timezone_string")) : { getName: () => "UTC" };
  });
  ctx.defineFn("wp_get_environment_type", () => "production");
  ctx.defineFn("wp_is_mobile", () => false);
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
  ctx.defineFn("wp_json_encode", (v: any, flags = 0) => {
    let s = phpStr(ctx.callFn("json_encode", [v]));
    const f = phpInt(flags);
    if (f & 1) s = s.replace(/</g, "\\u003C").replace(/>/g, "\\u003E");
    if (f & 2) s = s.replace(/&/g, "\\u0026");
    return s;
  });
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

  // i18n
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
  ctx.defineFn("get_locale", () => "en_US");
  ctx.defineFn("determine_locale", () => "en_US");

  // Site URLs, Paths & Bloginfo
  ctx.defineFn("home_url", (path = "") => {
    const p = phpStr(path).replace(/^\/+/, "");
    return p ? `${bridge.cfg.homeUrl}/${p}` : bridge.cfg.homeUrl;
  });
  ctx.defineFn("get_home_url", (_blogId?: any, path = "") => ctx.callFn("home_url", [path]));
  ctx.defineFn("network_home_url", (path = "") => ctx.callFn("home_url", [path]));
  ctx.defineFn("site_url", (path = "") => {
    const p = phpStr(path).replace(/^\/+/, "");
    return p ? `${bridge.cfg.siteUrl}/${p}` : bridge.cfg.siteUrl;
  });
  ctx.defineFn("get_site_url", (_blogId?: any, path = "") => ctx.callFn("site_url", [path]));
  ctx.defineFn("network_site_url", (path = "") => ctx.callFn("site_url", [path]));
  ctx.defineFn("admin_url", (path = "") => `${bridge.cfg.siteUrl}/wp-admin/${phpStr(path).replace(/^\/+/, "")}`);
  ctx.defineFn("get_admin_url", (_blogId?: any, path = "") => ctx.callFn("admin_url", [path]));
  ctx.defineFn("rest_url", (path = "") => `${bridge.cfg.siteUrl}/wp-json/${phpStr(path).replace(/^\/+/, "")}`);
  ctx.defineFn("get_rest_url", (_blogId?: any, path = "") => ctx.callFn("rest_url", [path]));
  ctx.defineFn("user_trailingslashit", (s: any) => {
    const str = phpStr(s);
    const struct = phpStr(ctx.callFn("get_option", ["permalink_structure", "/%year%/%monthnum%/%postname%/"]));
    return struct.endsWith("/") ? str.replace(/\/+$/, "") + "/" : str.replace(/\/+$/, "");
  });
  ctx.defineFn("wp_make_link_relative", (link: any) => phpStr(link).replace(/^https?:\/\/[^/]+/i, ""));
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
      case "html_type": return "text/html";
      case "url": case "wpurl": return bridge.cfg.homeUrl;
      case "rss2_url": case "rdf_url": case "rss_url": case "atom_url": return `${bridge.cfg.homeUrl}/feed/`;
      case "pingback_url": return `${bridge.cfg.siteUrl}/xmlrpc.php`;
      case "version": return "7.1.5";
      default: return phpStr(ctx.callFn("get_option", ["blogname", "GoPress"]));
    }
  });
  ctx.defineFn("bloginfo", (show = "name") => ctx.echo(ctx.callFn("get_bloginfo", [show])));
  ctx.defineFn("language_attributes", () => ctx.echo('lang="en-US"'));
}
