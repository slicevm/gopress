/**
 * @gopress/wp-sdk — Escaping, Sanitization, Formatting, Paths, URLs & i18n (Zero-IPC Fast Path)
 */

import {
  PhpArray,
  PhpContext,
  deref,
  isSerialized,
  isSerializedString,
  phpBool,
  phpInt,
  phpMarkByRef,
  phpSerialize,
  phpStr,
  phpUnserialize,
} from "../php-rt/context.ts";
import { HostBridge } from "./bridge.ts";
import {
  ALLOWED_DATA_TAGS,
  ALLOWED_POST_TAGS,
  DEFAULT_ALLOWED_PROTOCOLS,
  allowedHtmlToPhpArray,
  safeCssFilterAttr,
  wpEscUrl,
  wpKses,
  wpKsesBadProtocol,
  wpKsesBadProtocolOnce,
  wpKsesHair,
  wpKsesNoNull,
  wpSanitizeFileName,
  wpSanitizeTextField,
  wpStripAllTags,
} from "./kses.ts";
import { RequestState, WP_Error, escHtml, escHtmlDouble } from "./types.ts";

export function installFormattingAPI(ctx: PhpContext, bridge: HostBridge, state: RequestState): void {
  // Escaping & Sanitization
  ctx.defineFn("esc_html", escHtml);
  ctx.defineFn("esc_attr", escHtml);
  ctx.defineFn("esc_textarea", escHtmlDouble);
  const resolveProtocols = (protos?: any): readonly string[] => {
    if (protos instanceof PhpArray) return protos.values().map(phpStr);
    if (Array.isArray(protos)) return protos.map(phpStr);
    return DEFAULT_ALLOWED_PROTOCOLS;
  };
  ctx.defineFn("wp_allowed_protocols", () => PhpArray.from([...DEFAULT_ALLOWED_PROTOCOLS]));
  ctx.defineFn("esc_url", (s: any, protos?: any, context = "display") =>
    wpEscUrl(s, protos ? resolveProtocols(protos) : undefined, phpStr(context) === "db" ? "db" : "display")
  );
  ctx.defineFn("esc_url_raw", (s: any, protos?: any) => wpEscUrl(s, protos ? resolveProtocols(protos) : undefined, "db"));
  ctx.defineFn("sanitize_url", (s: any, protos?: any) => wpEscUrl(s, protos ? resolveProtocols(protos) : undefined, "db"));
  ctx.defineFn("esc_js", (s: any) => phpStr(s).replace(/\\/g, "\\\\").replace(/'/g, "\\'").replace(/"/g, '\\"').replace(/\n/g, "\\n"));
  ctx.defineFn("wp_kses", (s: any, allowedHtml: any = new PhpArray(), protos?: any) =>
    wpKses(phpStr(s), allowedHtml, resolveProtocols(protos))
  );
  ctx.defineFn("wp_kses_post", (s: any) => wpKses(phpStr(s), ALLOWED_POST_TAGS, DEFAULT_ALLOWED_PROTOCOLS));
  ctx.defineFn("wp_kses_data", (s: any) => wpKses(phpStr(s), ALLOWED_DATA_TAGS, DEFAULT_ALLOWED_PROTOCOLS));
  const mapDeepValue = (val: any, cb: any, depth = 0): any => {
    const v = deref(val);
    if (depth > 32 || v === null || v === undefined) return v;
    if (v instanceof PhpArray) {
      const out = new PhpArray();
      for (const [k, item] of v.entries()) {
        out.set(k, mapDeepValue(item, cb, depth + 1));
      }
      return out;
    }
    if (Array.isArray(v)) {
      return v.map((item) => mapDeepValue(item, cb, depth + 1));
    }
    if (typeof v === "object") {
      for (const k of Object.keys(v)) {
        if (k.startsWith("__php_") || k.startsWith("__gp_") || k.startsWith("__m_")) continue;
        v[k] = mapDeepValue(v[k], cb, depth + 1);
      }
      return v;
    }
    return ctx.callCallable(cb, [v]);
  };
  ctx.defineFn("map_deep", (value: any, callback: any) => mapDeepValue(value, callback));
  ctx.defineFn("wp_kses_post_deep", (data: any) => mapDeepValue(data, "wp_kses_post"));
  ctx.defineFn("wp_kses_data_deep", (data: any) => mapDeepValue(data, "wp_kses_data"));
  ctx.defineFn("wp_kses_allowed_html", (context: any = "") => allowedHtmlToPhpArray(phpStr(context)));
  ctx.defineFn("wp_kses_bad_protocol", (s: any, protos?: any) => wpKsesBadProtocol(phpStr(s), resolveProtocols(protos)));
  ctx.defineFn("wp_kses_bad_protocol_once", (s: any, protos?: any) => wpKsesBadProtocolOnce(phpStr(s), resolveProtocols(protos)));
  ctx.defineFn("wp_kses_no_null", (s: any, opts?: any) => wpKsesNoNull(phpStr(s), opts !== false));
  ctx.defineFn("wp_kses_hair", (attr: any, protos?: any) => {
    const parsed = wpKsesHair(phpStr(attr), resolveProtocols(protos));
    const out = new PhpArray();
    for (const [k, v] of Object.entries(parsed)) out.set(k, PhpArray.from(v));
    return out;
  });
  ctx.defineFn("safecss_filter_attr", (css: any) => safeCssFilterAttr(phpStr(css)));
  ctx.defineFn("wp_scrub_utf8", (s: any) => phpStr(s));
  ctx.defineFn("number_format_i18n", (num: any, decimals: any = 0) => {
    const n = Number(num) || 0;
    const d = Math.max(0, phpInt(decimals));
    const formatted = phpStr(ctx.callFn("number_format", [n, d, ".", ","]));
    return phpStr(ctx.callFn("apply_filters", ["number_format_i18n", formatted, n, d]));
  });
  ctx.defineFn("wp_check_invalid_utf8", (s: any) => phpStr(s));
  ctx.defineFn("wp_html_split", (s: any) => PhpArray.from(phpStr(s).split(/(<!--[\s\S]*?-->|<[^>]*>)/)));
  ctx.defineFn("force_balance_tags", (text: any) => {
    const s = phpStr(text);
    if (!s.includes("<")) return s;
    const voidTags = new Set([
      "area", "base", "basefont", "br", "col", "command", "embed", "frame",
      "hr", "img", "input", "isindex", "link", "meta", "param", "source", "track", "wbr",
    ]);
    const stack: string[] = [];
    let out = "";
    const parts = s.split(/(<!--[\s\S]*?-->|<!\[CDATA\[[\s\S]*?\]\]>|<[^>]+>)/);
    for (const part of parts) {
      if (!part) continue;
      if (part.startsWith("<!--") || part.startsWith("<![CDATA[") || !part.startsWith("<") || !part.endsWith(">")) {
        out += part;
        continue;
      }
      const closeMatch = /^<\/\s*([a-zA-Z][a-zA-Z0-9:-]*)\s*>$/.exec(part);
      if (closeMatch) {
        const tag = closeMatch[1].toLowerCase();
        const idx = stack.lastIndexOf(tag);
        if (idx === -1) continue; // drop unmatched closing tag
        while (stack.length - 1 > idx) {
          out += `</${stack.pop()}>`;
        }
        stack.pop();
        out += `</${tag}>`;
        continue;
      }
      const openMatch = /^<\s*([a-zA-Z][a-zA-Z0-9:-]*)(\s[^>]*)?(\/?)>$/.exec(part);
      if (openMatch) {
        const tag = openMatch[1].toLowerCase();
        const selfClosing = openMatch[3] === "/" || voidTags.has(tag);
        out += part;
        if (!selfClosing) stack.push(tag);
        continue;
      }
      out += part;
    }
    while (stack.length > 0) {
      out += `</${stack.pop()}>`;
    }
    return out;
  });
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
    const params: Array<[string, any]> = [];
    const defaultUri = phpStr(ctx.getGlobal("_SERVER")?.get?.("REQUEST_URI") || "/");
    let baseUrl = "";
    if (args[0] instanceof PhpArray || (args[0] && typeof args[0] === "object")) {
      const arr = PhpArray.from(args[0]);
      for (const [k, v] of arr.entries()) params.push([String(k), deref(v)]);
      baseUrl = args[1] !== undefined ? phpStr(args[1]) : defaultUri;
    } else {
      params.push([phpStr(args[0]), deref(args[1])]);
      baseUrl = args[2] !== undefined ? phpStr(args[2]) : defaultUri;
    }
    try {
      const u = new URL(baseUrl, bridge.cfg.homeUrl);
      for (const [k, rawVal] of params) {
        if (rawVal === false || rawVal === null || rawVal === undefined) {
          u.searchParams.delete(k);
        } else {
          u.searchParams.set(k, phpStr(rawVal));
        }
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
  ctx.defineFn("maybe_unserialize", (v: any) => {
    const d = deref(v);
    if (typeof d === "string" && isSerialized(d)) {
      const res = phpUnserialize(d.trim(), { classResolver: (cls) => ctx.getClass(cls, true) });
      if (res.ok) return res.value;
    }
    return d;
  });
  ctx.defineFn("maybe_serialize", (v: any) => {
    const d = deref(v);
    if (d instanceof PhpArray || (d !== null && typeof d === "object")) {
      return phpSerialize(d);
    }
    if (typeof d === "string" && isSerialized(d, false)) {
      return phpSerialize(d);
    }
    return d;
  });
  ctx.defineFn("is_serialized", (v: any, strict = true) => isSerialized(deref(v), phpBool(strict)));
  ctx.defineFn("is_serialized_string", (v: any) => isSerializedString(deref(v)));
  ctx.defineFn("wp_strip_all_tags", (s: any, removeBreaks = false) => wpStripAllTags(s, phpBool(removeBreaks)));
  ctx.defineFn("wp_specialchars_decode", (s: any) =>
    phpStr(s).replace(/&quot;/g, '"').replace(/&#039;|&#x27;|&apos;/g, "'").replace(/&lt;/g, "<").replace(/&gt;/g, ">").replace(/&amp;/g, "&")
  );
  ctx.defineFn("wp_parse_str", phpMarkByRef((s: any, outRef?: any) => ctx.callFn("parse_str", [s, outRef]), [1]));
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
  ctx.defineFn("convert_smilies", (s: any) => phpStr(s));
  ctx.defineFn("wp_filter_content_tags", (s: any) => phpStr(s));
  ctx.defineFn("wp_img_tag_add_loading_attr", (img: any) => phpStr(img));
  // Canonical WordPress Core shortcode_unautop(): strips wrapping <p>...</p> around standalone shortcodes
  ctx.defineFn("shortcode_unautop", (pee: any) => {
    let s = phpStr(pee);
    if (!s || !s.includes("[")) return s;
    s = s.replace(/<p>\s*(\[[^\]]+\])\s*<\/p>/gi, "$1");
    s = s.replace(/<p>\s*(\[[^\]]+\][\s\S]*?\[\/[^\]]+\])\s*<\/p>/gi, "$1");
    return s;
  });
  ctx.defineFn("sanitize_option", (_opt: any, val: any) => val);
  // Canonical WordPress Core HTML form attribute helpers (wp-includes/general-template.php)
  const checkedSelectedHelper = (helper: any, current: any, display: any, type: string): string => {
    const res = phpStr(deref(helper)) === phpStr(deref(current)) ? ` ${type}='${type}'` : "";
    if (phpBool(display)) ctx.echo(res);
    return res;
  };
  ctx.defineFn("__checked_selected_helper", (helper: any, current: any, display = true, type = "checked") =>
    checkedSelectedHelper(helper, current, display, phpStr(type))
  );
  ctx.defineFn("checked", (checked: any, current: any = true, display = true) =>
    checkedSelectedHelper(checked, current, display, "checked")
  );
  ctx.defineFn("selected", (selected: any, current: any = true, display = true) =>
    checkedSelectedHelper(selected, current, display, "selected")
  );
  ctx.defineFn("disabled", (disabled: any, current: any = true, display = true) =>
    checkedSelectedHelper(disabled, current, display, "disabled")
  );
  ctx.defineFn("wp_readonly", (readonly: any, current: any = true, display = true) =>
    checkedSelectedHelper(readonly, current, display, "readonly")
  );
  ctx.defineFn("readonly", (readonly: any, current: any = true, display = true) =>
    checkedSelectedHelper(readonly, current, display, "readonly")
  );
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
  ctx.defineFn("date_i18n", (fmt: string, ts: any = false, _gmt: any = false) => {
    const f = phpStr(fmt) || "F j, Y";
    if (ts === false || ts === null || ts === undefined || ts === "") {
      return phpStr(ctx.callFn("gmdate", [f]));
    }
    const n = Number(ts);
    return phpStr(ctx.callFn("gmdate", Number.isFinite(n) ? [f, Math.trunc(n)] : [f]));
  });
  ctx.defineFn("get_post_datetime", (post?: any, field = "date", source = "local") => {
    const p = ctx.callFn("get_post", [post ?? state.currentPost]);
    if (!p) return false;
    const f = phpStr(field) === "modified" ? "post_modified" : "post_date";
    const key = phpStr(source) === "gmt" ? `${f}_gmt` : f;
    const raw = phpStr((p as any)[key] || (p as any)[f] || "");
    if (!raw || raw.startsWith("0000-00-00")) return false;
    const DtCls = ctx.getClass("DateTimeImmutable", false) || ctx.getClass("DateTime", false);
    if (DtCls) {
      try {
        return new DtCls(raw);
      } catch {
        return false;
      }
    }
    return false;
  });
  ctx.defineFn("wp_max_upload_size", () => {
    const limit = 64 * 1024 * 1024; // 64 MB default
    return Number(ctx.callFn("apply_filters", ["upload_size_limit", limit, limit, limit])) || limit;
  });
  ctx.defineFn("size_format", (bytes: any, decimals = 0) => {
    const b = Number(bytes);
    if (!Number.isFinite(b) || b < 0) return false;
    const units = ["B", "KB", "MB", "GB", "TB", "PB"];
    const dec = Math.max(0, Math.floor(Number(decimals) || 0));
    let val = b;
    let idx = 0;
    while (val >= 1024 && idx < units.length - 1) {
      val /= 1024;
      idx++;
    }
    const formatted = idx === 0 ? String(Math.round(val)) : val.toFixed(dec);
    return `${formatted} ${units[idx]}`;
  });
  ctx.defineFn("wp_convert_hr_to_bytes", (value: any) => {
    const s = phpStr(value).trim().toLowerCase();
    let bytes = parseInt(s, 10);
    if (!Number.isFinite(bytes)) bytes = 0;
    if (s.includes("g")) bytes *= 1073741824;
    else if (s.includes("m")) bytes *= 1048576;
    else if (s.includes("k")) bytes *= 1024;
    return Math.min(bytes, Number.MAX_SAFE_INTEGER);
  });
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
  ctx.defineFn("sanitize_text_field", (s: any) => wpSanitizeTextField(s, false));
  ctx.defineFn("sanitize_textarea_field", (s: any) => wpSanitizeTextField(s, true));
  ctx.defineFn("sanitize_file_name", (s: any) => wpSanitizeFileName(s));
  ctx.defineFn("sanitize_title", (s: any) =>
    phpStr(s).toLowerCase().trim().replace(/[\s_]+/g, "-").replace(/[^a-z0-9-]/g, "").replace(/-+/g, "-").replace(/^-|-$/g, "")
  );
  ctx.defineFn("sanitize_key", (s: any) => phpStr(s).toLowerCase().replace(/[^a-z0-9_-]/g, ""));
  ctx.defineFn("sanitize_html_class", (s: any) => phpStr(s).replace(/[^A-Za-z0-9_-]/g, ""));
  ctx.defineFn("sanitize_email", (s: any) => phpStr(s).trim().replace(/[^a-zA-Z0-9.!#$%&'*+/=?^_`{|}~@-]/g, ""));
  ctx.defineFn("is_email", (email: any) => {
    const e = phpStr(email).trim();
    if (e.length < 6 || !e.includes("@")) return false;
    const parts = e.split("@");
    if (parts.length !== 2) return false;
    const [local, domain] = parts;
    if (!local || !domain || !domain.includes(".") || domain.startsWith(".") || domain.endsWith(".")) return false;
    if (!/^[a-zA-Z0-9.!#$%&'*+/=?^_`{|}~-]+$/.test(local)) return false;
    if (!/^[a-zA-Z0-9.-]+$/.test(domain)) return false;
    return ctx.callFn("apply_filters", ["is_email", e, email, null]);
  });
  ctx.defineFn("wp_parse_list", (list: any) => {
    const d = deref(list);
    if (d instanceof PhpArray) return d.clone();
    if (Array.isArray(d)) return PhpArray.from(d);
    const s = phpStr(d).trim();
    if (!s) return new PhpArray();
    return PhpArray.from(s.split(/[\s,]+/).filter(Boolean));
  });
  ctx.defineFn("wp_parse_id_list", (list: any) => {
    const items: PhpArray = ctx.callFn("wp_parse_list", [list]);
    const seen = new Set<number>();
    const out = new PhpArray();
    for (const item of items.values()) {
      const raw = item && typeof item === "object" && "ID" in item ? item.ID : item;
      const n = Math.abs(phpInt(raw));
      if (!seen.has(n)) {
        seen.add(n);
        out.push(n);
      }
    }
    return out;
  });
  ctx.defineFn("wp_parse_slug_list", (list: any) => {
    const items: PhpArray = ctx.callFn("wp_parse_list", [list]);
    const seen = new Set<string>();
    const out = new PhpArray();
    for (const item of items.values()) {
      const slug = phpStr(ctx.callFn("sanitize_title", [item]));
      if (slug && !seen.has(slug)) {
        seen.add(slug);
        out.push(slug);
      }
    }
    return out;
  });
  ctx.defineFn("wp_kses_normalize_entities", (s: any) =>
    phpStr(s).replace(/&(?!(?:#\d+|#x[0-9a-fA-F]+|[a-zA-Z][a-zA-Z0-9]+);)/g, "&amp;")
  );
  ctx.defineFn("wp_normalize_path", (p: any) => {
    let s = phpStr(p).replace(/\\/g, "/");
    s = s.replace(/\/+/g, "/");
    if (s.length >= 2 && s[1] === ":") s = s[0].toUpperCase() + s.slice(1);
    return s;
  });
  ctx.defineFn("sanitize_mime_type", (s: any) => phpStr(s).replace(/[^-+*.a-zA-Z0-9/]/g, ""));
  ctx.defineFn("sanitize_hex_color", (c: any) => {
    const s = phpStr(c).trim();
    return /^#([A-Fa-f0-9]{3}|[A-Fa-f0-9]{6})$/.test(s) ? s : "";
  });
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
    const raw = deref(args);
    if (raw === null || raw === undefined || raw === "" || raw === false) {
      return out;
    }
    if (typeof raw === "string") {
      // WordPress Core parses query-string arguments via wp_parse_str()
      const parsed = new PhpArray();
      const qs = raw.startsWith("?") ? raw.slice(1) : raw;
      for (const part of qs.split("&")) {
        if (!part) continue;
        const eq = part.indexOf("=");
        const k = decodeURIComponent((eq >= 0 ? part.slice(0, eq) : part).replace(/\+/g, " "));
        const v = eq >= 0 ? decodeURIComponent(part.slice(eq + 1).replace(/\+/g, " ")) : "";
        if (k) parsed.set(k, v);
      }
      for (const [k, v] of parsed.entries()) out.set(k, v);
      return out;
    }
    const incoming = PhpArray.from(raw);
    for (const [k, v] of incoming.entries()) out.set(k, v);
    return out;
  });

  // i18n (backed by GNU gettext .mo / WP 6.5+ .l10n.php catalogs via Go Core, O(1) zero-IPC lookup!)
  const textDomains = new Map<string, Record<string, string>>();
  const translate = (text: any, domain = "default"): string => {
    const s = phpStr(text);
    const cat = textDomains.get(phpStr(domain) || "default");
    if (!cat) return s;
    const hit = cat[s];
    if (!hit) return s;
    const nul = hit.indexOf("\0");
    return nul >= 0 ? hit.slice(0, nul) : hit;
  };
  const translateWithCtx = (text: any, context: any, domain = "default"): string => {
    const s = phpStr(text);
    const cat = textDomains.get(phpStr(domain) || "default");
    if (!cat) return s;
    const hit = cat[`${phpStr(context)}\x04${s}`];
    return hit || s;
  };
  const translatePlural = (single: any, plural: any, num: any, domain = "default", context = ""): string => {
    const n = phpInt(num);
    const s = phpStr(single);
    const p = phpStr(plural);
    const cat = textDomains.get(phpStr(domain) || "default");
    if (cat) {
      const key = context ? `${phpStr(context)}\x04${s}` : s;
      const hit = cat[key];
      if (hit) {
        const forms = hit.split("\0");
        const idx = n === 1 ? 0 : 1;
        return forms[idx] || forms[0];
      }
    }
    return n === 1 ? s : p;
  };
  const loadDomainFromHost = (domain: string, dir = ""): boolean => {
    const d = phpStr(domain);
    const dirStr = phpStr(dir);
    const locale = phpStr(ctx.callFn("determine_locale"));
    const dedupKey = `mo:${d}:${dirStr}:${locale}`;
    if (bridge.registeredHostItems.has(dedupKey)) return textDomains.has(d);
    bridge.registeredHostItems.add(dedupKey);
    const res = bridge.callHost("load_textdomain", { domain: d, dir: dirStr, locale });
    if (res && typeof res === "object" && res.entries && typeof res.entries === "object") {
      textDomains.set(d, { ...(textDomains.get(d) ?? {}), ...res.entries });
    }
    return Boolean(res?.loaded);
  };

  ctx.defineFn("__", (text: any, domain = "default") => translate(text, domain));
  ctx.defineFn("_x", (text: any, context: any, domain = "default") => translateWithCtx(text, context, domain));
  ctx.defineFn("_n", (single: any, plural: any, num: any, domain = "default") => translatePlural(single, plural, num, domain));
  ctx.defineFn("_nx", (single: any, plural: any, num: any, context: any, domain = "default") => translatePlural(single, plural, num, domain, context));
  ctx.defineFn("_n_noop", (singular: any, plural: any, domain: any = null) => {
    const s = phpStr(singular);
    const p = phpStr(plural);
    const d = domain == null ? null : phpStr(domain);
    const out = new PhpArray();
    out.set(0, s);
    out.set(1, p);
    out.set("singular", s);
    out.set("plural", p);
    out.set("context", null);
    out.set("domain", d);
    return out;
  });
  ctx.defineFn("_nx_noop", (singular: any, plural: any, context: any, domain: any = null) => {
    const s = phpStr(singular);
    const p = phpStr(plural);
    const c = context == null ? null : phpStr(context);
    const d = domain == null ? null : phpStr(domain);
    const out = new PhpArray();
    out.set(0, s);
    out.set(1, p);
    out.set("singular", s);
    out.set("plural", p);
    out.set("context", c);
    out.set("domain", d);
    return out;
  });
  ctx.defineFn("translate_nooped_plural", (noopedPlural: any, count: any, domain = "default") => {
    if (!noopedPlural || typeof noopedPlural !== "object") return "";
    const getField = (k: string | number) =>
      noopedPlural instanceof PhpArray ? noopedPlural.get(k) : (noopedPlural as any)[k];
    const singular = getField("singular") ?? getField(0) ?? "";
    const plural = getField("plural") ?? getField(1) ?? singular;
    const context = getField("context");
    const dom = getField("domain") || domain || "default";
    return translatePlural(singular, plural, count, dom, context != null && context !== "" ? phpStr(context) : undefined);
  });
  ctx.defineFn("_e", (text: any, domain = "default") => ctx.echo(translate(text, domain)));
  ctx.defineFn("_ex", (text: any, context: any, domain = "default") => ctx.echo(translateWithCtx(text, context, domain)));
  ctx.defineFn("esc_html__", (text: any, domain = "default") => escHtml(translate(text, domain)));
  ctx.defineFn("esc_html_x", (text: any, context: any, domain = "default") => escHtml(translateWithCtx(text, context, domain)));
  ctx.defineFn("esc_html_e", (text: any, domain = "default") => ctx.echo(escHtml(translate(text, domain))));
  ctx.defineFn("esc_attr__", (text: any, domain = "default") => escHtml(translate(text, domain)));
  ctx.defineFn("esc_attr_x", (text: any, context: any, domain = "default") => escHtml(translateWithCtx(text, context, domain)));
  ctx.defineFn("esc_attr_e", (text: any, domain = "default") => ctx.echo(escHtml(translate(text, domain))));
  ctx.defineFn("load_textdomain", (domain: string, moFile: string) => loadDomainFromHost(domain, phpStr(ctx.callFn("dirname", [moFile]))));
  ctx.defineFn("load_plugin_textdomain", (domain: string, _deprecated = false, relPath = "") => loadDomainFromHost(domain, relPath));
  ctx.defineFn("load_theme_textdomain", (domain: string, path = "") => loadDomainFromHost(domain, path));
  ctx.defineFn("get_locale", () => phpStr(ctx.callFn("get_option", ["WPLANG", "en_US"])) || "en_US");
  ctx.defineFn("determine_locale", () => phpStr(ctx.callFn("get_locale")) || "en_US");
  ctx.defineFn("is_rtl", () => {
    const loc = phpStr(ctx.callFn("get_locale")).toLowerCase();
    return /^(he|ar|fa|ur|yi|ps|ckb|dv)([_-]|$)/.test(loc);
  });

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
  ctx.defineFn("set_url_scheme", (url: any, scheme?: any) => {
    const u = phpStr(url);
    if (!u) return u;
    const sc = phpStr(scheme ?? "").toLowerCase();
    if (sc === "relative") return u.replace(/^https?:\/\/[^/]+/i, "");
    if (sc === "http" || sc === "https") return u.replace(/^https?:/i, `${sc}:`);
    return u;
  });
  ctx.defineFn("get_template_directory", () => `themes/${state.parentThemeSlug || state.themeSlug}`);
  ctx.defineFn("get_stylesheet_directory", () => `themes/${state.themeSlug}`);
  ctx.defineFn("get_template_directory_uri", () => `${bridge.cfg.siteUrl}/wp-content/themes/${state.parentThemeSlug || state.themeSlug}`);
  ctx.defineFn("get_stylesheet_directory_uri", () => `${bridge.cfg.siteUrl}/wp-content/themes/${state.themeSlug}`);
  ctx.defineFn("get_stylesheet_uri", () => `${bridge.cfg.siteUrl}/wp-content/themes/${state.themeSlug}/style.css`);
  ctx.defineFn("get_theme_file_path", (f = "") => {
    const clean = phpStr(f).replace(/^\/+/, "");
    const child = `themes/${state.themeSlug}/${clean}`;
    if (ctx.modules.has(child) || ctx.vfsPaths.has(child) || ctx.vfsFiles.has(child)) return child;
    return `themes/${state.parentThemeSlug || state.themeSlug}/${clean}`;
  });
  ctx.defineFn("get_theme_file_uri", (f = "") => `${bridge.cfg.siteUrl}/wp-content/themes/${state.themeSlug}/${phpStr(f).replace(/^\/+/, "")}`);
  ctx.defineFn("plugin_dir_path", (f: string) => {
    const d = phpStr(ctx.callFn("dirname", [f]));
    return d.endsWith("/") ? d : d + "/";
  });
  ctx.defineFn("plugin_dir_url", (f: string) => {
    let norm = ctx.normalizeVfsPath(phpStr(ctx.callFn("dirname", [f]))).replace(/^\/+/, "");
    if (norm && !norm.startsWith("plugins/") && !norm.startsWith("themes/") && !norm.startsWith("mu-plugins/")) {
      norm = "plugins/" + norm;
    }
    return `${bridge.cfg.siteUrl}/wp-content/${norm}/`;
  });
  ctx.defineFn("plugins_url", (path = "", plugin = "") => {
    let base = plugin ? ctx.normalizeVfsPath(phpStr(ctx.callFn("dirname", [plugin]))).replace(/^\/+/, "") : "plugins";
    if (!base || base === ".") {
      base = "plugins";
    } else if (!base.startsWith("plugins/") && base !== "plugins" && !base.startsWith("mu-plugins/")) {
      base = "plugins/" + base;
    }
    const rawPath = phpStr(path);
    const rel = rawPath.replace(/^\/+/, "");
    const suffix = rel ? "/" + rel : (rawPath.startsWith("/") ? "/" : "");
    return `${bridge.cfg.siteUrl}/wp-content/${base}${suffix}`;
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
