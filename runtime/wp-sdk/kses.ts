/**
 * @gopress/wp-sdk — Real WordPress KSES HTML Allowlist Sanitizer & URL Escaper
 *
 * Implements WordPress Core wp-includes/kses.php semantics:
 * - wp_kses, wp_kses_post, wp_kses_data, wp_kses_allowed_html
 * - wp_kses_hair (state-machine HTML attribute parser)
 * - wp_kses_bad_protocol / wp_kses_bad_protocol_once / wp_allowed_protocols
 * - safecss_filter_attr (blocks expression(), javascript:, vbscript:, @import, behavior:)
 * - esc_url / esc_url_raw / sanitize_url
 * - sanitize_text_field / sanitize_textarea_field / sanitize_file_name / wp_strip_all_tags
 */

import { PhpArray, deref, phpStr } from "../php-rt/context.ts";

export const DEFAULT_ALLOWED_PROTOCOLS: readonly string[] = [
  "http", "https", "ftp", "ftps", "mailto", "news", "irc", "irc6", "ircs",
  "gopher", "nntp", "feed", "telnet", "mms", "rtsp", "sms", "svn", "tel",
  "fax", "xmpp", "webcal", "urn",
];

const URI_ATTRIBUTES = new Set([
  "action", "archive", "background", "cite", "classid", "codebase", "data",
  "formaction", "href", "icon", "longdesc", "manifest", "poster", "profile",
  "src", "usemap", "xlink:href", "xml:base",
]);

const GLOBAL_ATTRS: Record<string, boolean> = {
  "aria-controls": true,
  "aria-current": true,
  "aria-describedby": true,
  "aria-details": true,
  "aria-expanded": true,
  "aria-hidden": true,
  "aria-label": true,
  "aria-labelledby": true,
  "aria-live": true,
  class: true,
  "data-*": true,
  dir: true,
  hidden: true,
  id: true,
  lang: true,
  role: true,
  style: true,
  title: true,
  "xml:lang": true,
};

function withGlobal(extra: Record<string, boolean> = {}): Record<string, boolean> {
  return { ...GLOBAL_ATTRS, ...extra };
}

export const ALLOWED_POST_TAGS: Record<string, Record<string, boolean>> = {
  a: withGlobal({ href: true, rel: true, rev: true, name: true, target: true, download: true }),
  abbr: withGlobal(),
  acronym: withGlobal(),
  address: withGlobal(),
  article: withGlobal({ align: true }),
  aside: withGlobal({ align: true }),
  audio: withGlobal({ autoplay: true, controls: true, loop: true, muted: true, preload: true, src: true }),
  b: withGlobal(),
  bdo: withGlobal(),
  big: withGlobal(),
  blockquote: withGlobal({ cite: true }),
  br: withGlobal(),
  button: withGlobal({ disabled: true, name: true, type: true, value: true }),
  caption: withGlobal({ align: true }),
  cite: withGlobal(),
  code: withGlobal(),
  col: withGlobal({ align: true, char: true, charoff: true, span: true, valign: true, width: true }),
  colgroup: withGlobal({ align: true, char: true, charoff: true, span: true, valign: true, width: true }),
  dd: withGlobal(),
  del: withGlobal({ datetime: true }),
  details: withGlobal({ align: true, open: true }),
  dfn: withGlobal(),
  div: withGlobal({ align: true }),
  dl: withGlobal(),
  dt: withGlobal(),
  em: withGlobal(),
  fieldset: withGlobal(),
  figcaption: withGlobal({ align: true }),
  figure: withGlobal({ align: true }),
  footer: withGlobal({ align: true }),
  h1: withGlobal({ align: true }),
  h2: withGlobal({ align: true }),
  h3: withGlobal({ align: true }),
  h4: withGlobal({ align: true }),
  h5: withGlobal({ align: true }),
  h6: withGlobal({ align: true }),
  header: withGlobal({ align: true }),
  hgroup: withGlobal({ align: true }),
  hr: withGlobal({ align: true, noshade: true, size: true, width: true }),
  i: withGlobal(),
  img: withGlobal({
    alt: true, align: true, border: true, decoding: true, height: true, hspace: true,
    loading: true, longdesc: true, sizes: true, src: true, srcset: true, usemap: true,
    vspace: true, width: true,
  }),
  ins: withGlobal({ datetime: true, cite: true }),
  kbd: withGlobal(),
  label: withGlobal({ for: true }),
  legend: withGlobal({ align: true }),
  li: withGlobal({ align: true, value: true }),
  main: withGlobal({ align: true }),
  map: withGlobal({ name: true }),
  mark: withGlobal(),
  menu: withGlobal({ type: true }),
  nav: withGlobal({ align: true }),
  ol: withGlobal({ start: true, type: true, reversed: true }),
  p: withGlobal({ align: true }),
  pre: withGlobal({ width: true }),
  q: withGlobal({ cite: true }),
  rb: withGlobal(),
  rp: withGlobal(),
  rt: withGlobal(),
  rtc: withGlobal(),
  ruby: withGlobal(),
  s: withGlobal(),
  samp: withGlobal(),
  section: withGlobal({ align: true }),
  small: withGlobal(),
  span: withGlobal({ align: true }),
  strike: withGlobal(),
  strong: withGlobal(),
  sub: withGlobal(),
  summary: withGlobal({ align: true }),
  sup: withGlobal(),
  table: withGlobal({ align: true, bgcolor: true, border: true, cellpadding: true, cellspacing: true, rules: true, summary: true, width: true }),
  tbody: withGlobal({ align: true, char: true, charoff: true, valign: true }),
  td: withGlobal({ abbr: true, align: true, axis: true, bgcolor: true, char: true, charoff: true, colspan: true, headers: true, height: true, nowrap: true, rowspan: true, scope: true, valign: true, width: true }),
  tfoot: withGlobal({ align: true, char: true, charoff: true, valign: true }),
  th: withGlobal({ abbr: true, align: true, axis: true, bgcolor: true, char: true, charoff: true, colspan: true, headers: true, height: true, nowrap: true, rowspan: true, scope: true, valign: true, width: true }),
  thead: withGlobal({ align: true, char: true, charoff: true, valign: true }),
  time: withGlobal({ datetime: true }),
  tr: withGlobal({ align: true, bgcolor: true, char: true, charoff: true, valign: true }),
  track: withGlobal({ default: true, kind: true, label: true, src: true, srclang: true }),
  tt: withGlobal(),
  u: withGlobal(),
  ul: withGlobal({ type: true }),
  var: withGlobal(),
  video: withGlobal({ autoplay: true, controls: true, height: true, loop: true, muted: true, playsinline: true, poster: true, preload: true, src: true, width: true }),
};

export const ALLOWED_DATA_TAGS: Record<string, Record<string, boolean>> = {
  a: { href: true, title: true, rel: true },
  abbr: { title: true },
  acronym: { title: true },
  b: {},
  blockquote: { cite: true },
  cite: {},
  code: {},
  del: { datetime: true },
  em: {},
  i: {},
  q: { cite: true },
  s: {},
  strike: {},
  strong: {},
};

/** Remove null bytes (and optionally %00). */
export function wpKsesNoNull(str: string, slashZero = true): string {
  let out = str.replace(/[\x00-\x08\x0b\x0c\x0e-\x1f]/g, "");
  if (slashZero) {
    out = out.replace(/(\\+0+)+/g, "");
  }
  return out;
}

/** Decode numeric and key named entities used in protocol-obfuscation attacks. */
function decodeEntitiesForProtocol(s: string): string {
  return s
    .replace(/&#x([0-9a-f]+);?/gi, (_m, hex) => {
      const cp = parseInt(hex, 16);
      return cp > 0 && cp <= 0x10ffff ? String.fromCodePoint(cp) : "";
    })
    .replace(/&#0*([0-9]+);?/g, (_m, dec) => {
      const cp = parseInt(dec, 10);
      return cp > 0 && cp <= 0x10ffff ? String.fromCodePoint(cp) : "";
    })
    .replace(/&colon;/gi, ":")
    .replace(/&tab;/gi, "\t")
    .replace(/&newline;/gi, "\n")
    .replace(/&amp;/gi, "&");
}

/** Strip a single leading disallowed URI scheme (WordPress wp_kses_bad_protocol_once). */
export function wpKsesBadProtocolOnce(str: string, allowedProtocols: readonly string[] = DEFAULT_ALLOWED_PROTOCOLS): string {
  const cleaned = wpKsesNoNull(str, false);
  const decoded = decodeEntitiesForProtocol(cleaned);
  // Find first colon before any '/', '?', '#'
  const colonIdx = decoded.indexOf(":");
  if (colonIdx === -1) return cleaned;
  const beforeColon = decoded.slice(0, colonIdx);
  if (/[/?#]/.test(beforeColon)) return cleaned;

  // Normalize scheme: strip whitespace & control chars
  const scheme = beforeColon.replace(/[\x00-\x20\x7f]+/g, "").toLowerCase();
  if (!scheme) return cleaned;

  const allowedSet = new Set(allowedProtocols.map((p) => p.toLowerCase()));
  if (allowedSet.has(scheme)) return cleaned;

  // Strip up to and including the first ':' (handling entity-encoded colons too)
  const rawColon = cleaned.search(/:|&#0*58;?|&#x0*3a;?|&colon;/i);
  if (rawColon < 0) return "";
  const after = cleaned.slice(rawColon).replace(/^(?::|&#0*58;?|&#x0*3a;?|&colon;)/i, "");
  return after;
}

/** Iteratively strip disallowed URI protocols until fixed point (WordPress wp_kses_bad_protocol). */
export function wpKsesBadProtocol(str: string, allowedProtocols: readonly string[] = DEFAULT_ALLOWED_PROTOCOLS): string {
  let cur = wpKsesNoNull(str, false);
  let prev = "";
  let guard = 0;
  while (cur !== prev && guard++ < 16) {
    prev = cur;
    cur = wpKsesBadProtocolOnce(cur, allowedProtocols);
  }
  return cur;
}

/** Sanitize inline CSS style attribute values (matching WordPress safecss_filter_attr). */
export function safeCssFilterAttr(css: string): string {
  const clean = wpKsesNoNull(css, false);
  if (!clean.trim()) return "";
  const safeParts: string[] = [];
  for (const decl of clean.split(";")) {
    const colon = decl.indexOf(":");
    if (colon <= 0) continue;
    const prop = decl.slice(0, colon).trim().toLowerCase();
    const val = decl.slice(colon + 1).trim();
    if (!prop || !val) continue;
    if (!/^[a-z-]+$/.test(prop)) continue;
    if (/expression\s*\(|javascript\s*:|vbscript\s*:|behavior\s*:|-moz-binding\s*:|@import|url\s*\(/i.test(val)) {
      continue;
    }
    safeParts.push(`${prop}:${val}`);
  }
  return safeParts.join(";");
}

export interface ParsedAttr {
  name: string;
  value: string;
  whole: string;
  vless: "y" | "n";
}

/** State-machine HTML attribute parser (matching WordPress wp_kses_hair). */
export function wpKsesHair(
  attrStr: string,
  allowedProtocols: readonly string[] = DEFAULT_ALLOWED_PROTOCOLS
): Record<string, ParsedAttr> {
  const attrs: Record<string, ParsedAttr> = {};
  let s = attrStr;
  let mode = 0; // 0=name, 1=expect '=' or next attr, 2=value
  let curName = "";
  let guard = 0;

  while (s.length > 0 && guard++ < 1000) {
    if (mode === 0) {
      const m = /^[\s]*([a-zA-Z_:][-a-zA-Z0-9_:.]*)/.exec(s);
      if (m) {
        curName = m[1].toLowerCase();
        s = s.slice(m[0].length);
        mode = 1;
        continue;
      }
      // Skip stray non-name character
      const skip = /^[\s]*[^\s]+/.exec(s);
      if (!skip) break;
      s = s.slice(skip[0].length);
      continue;
    }
    if (mode === 1) {
      const eq = /^[\s]*=/.exec(s);
      if (eq) {
        s = s.slice(eq[0].length);
        mode = 2;
        continue;
      }
      // Boolean / valueless attribute
      attrs[curName] = { name: curName, value: "", whole: curName, vless: "y" };
      mode = 0;
      continue;
    }
    if (mode === 2) {
      s = s.replace(/^[\s]+/, "");
      let val = "";
      if (s.startsWith('"')) {
        const end = s.indexOf('"', 1);
        if (end >= 1) {
          val = s.slice(1, end);
          s = s.slice(end + 1);
        } else {
          val = s.slice(1);
          s = "";
        }
      } else if (s.startsWith("'")) {
        const end = s.indexOf("'", 1);
        if (end >= 1) {
          val = s.slice(1, end);
          s = s.slice(end + 1);
        } else {
          val = s.slice(1);
          s = "";
        }
      } else {
        const m = /^([^\s"'=<>`]+)/.exec(s);
        if (m) {
          val = m[1];
          s = s.slice(m[0].length);
        }
      }
      if (URI_ATTRIBUTES.has(curName)) {
        val = wpKsesBadProtocol(val, allowedProtocols);
      } else if (curName === "style") {
        val = safeCssFilterAttr(val);
      }
      const escapedVal = val.replace(/"/g, "&quot;");
      attrs[curName] = {
        name: curName,
        value: val,
        whole: `${curName}="${escapedVal}"`,
        vless: "n",
      };
      mode = 0;
    }
  }
  if (mode === 1 && curName) {
    attrs[curName] = { name: curName, value: "", whole: curName, vless: "y" };
  }
  return attrs;
}

function normalizeAllowedHtml(allowed: any): Record<string, Record<string, boolean>> {
  const raw = deref(allowed);
  if (typeof raw === "string") {
    switch (raw) {
      case "post": return ALLOWED_POST_TAGS;
      case "data": return ALLOWED_DATA_TAGS;
      case "strip":
      case "entities":
        return {};
      default:
        return ALLOWED_POST_TAGS;
    }
  }
  if (raw instanceof PhpArray) {
    const out: Record<string, Record<string, boolean>> = {};
    for (const [tag, attrs] of raw.entries()) {
      const t = String(tag).toLowerCase();
      const attrMap: Record<string, boolean> = {};
      if (attrs instanceof PhpArray) {
        for (const [ak, av] of attrs.entries()) {
          if (av !== false && av !== null) attrMap[String(ak).toLowerCase()] = true;
        }
      } else if (attrs && typeof attrs === "object") {
        for (const [ak, av] of Object.entries(attrs)) {
          if (av !== false && av !== null) attrMap[ak.toLowerCase()] = true;
        }
      }
      out[t] = attrMap;
    }
    return out;
  }
  if (raw && typeof raw === "object") {
    return raw as Record<string, Record<string, boolean>>;
  }
  return {};
}

function isAttrAllowed(attrName: string, allowedAttrs: Record<string, boolean>): boolean {
  if (allowedAttrs[attrName]) return true;
  if (attrName.startsWith("data-") && allowedAttrs["data-*"]) return true;
  if (attrName.startsWith("aria-") && allowedAttrs["aria-*"]) return true;
  return false;
}

/** Real WordPress wp_kses($string, $allowed_html, $allowed_protocols). */
export function wpKses(
  input: string,
  allowedHtml: any,
  allowedProtocols: readonly string[] = DEFAULT_ALLOWED_PROTOCOLS
): string {
  const allowed = normalizeAllowedHtml(allowedHtml);
  let str = wpKsesNoNull(input, true);

  // Strip HTML comments first
  str = str.replace(/<!--[\s\S]*?-->/g, "");

  // Walk through all `<...>` tags; escape stray/unclosed `<`
  let out = "";
  let pos = 0;
  while (pos < str.length) {
    const lt = str.indexOf("<", pos);
    if (lt === -1) {
      out += str.slice(pos);
      break;
    }
    out += str.slice(pos, lt);
    const gt = str.indexOf(">", lt + 1);
    if (gt === -1) {
      // Unclosed tag: escape '<' so partial `<script` or `<img` can never execute
      out += "&lt;" + str.slice(lt + 1);
      break;
    }
    // Check if another '<' appears before '>' (malformed nested `<` like `<img <script>`)
    const nextLt = str.indexOf("<", lt + 1);
    if (nextLt !== -1 && nextLt < gt) {
      out += "&lt;" + str.slice(lt + 1, nextLt);
      pos = nextLt;
      continue;
    }

    const inner = str.slice(lt + 1, gt);
    pos = gt + 1;

    // Closing tag: </tagName>
    const closeMatch = /^\/\s*([a-zA-Z][a-zA-Z0-9:-]*)\s*$/.exec(inner);
    if (closeMatch) {
      const tag = closeMatch[1].toLowerCase();
      if (tag in allowed) {
        out += `</${tag}>`;
      }
      continue;
    }

    // Opening / self-closing tag: <tagName attrs... /?>
    const openMatch = /^([a-zA-Z][a-zA-Z0-9:-]*)([\s\S]*?)(\/?)$/.exec(inner);
    if (!openMatch) {
      // Disallowed / malformed tag (e.g. <?php, <!DOCTYPE)
      continue;
    }
    const tag = openMatch[1].toLowerCase();
    const rawAttrs = openMatch[2];
    const selfClose = openMatch[3] === "/";
    if (!(tag in allowed)) {
      continue;
    }

    const allowedAttrs = allowed[tag];
    const parsed = wpKsesHair(rawAttrs, allowedProtocols);
    const kept: string[] = [];
    for (const attr of Object.values(parsed)) {
      if (!isAttrAllowed(attr.name, allowedAttrs)) continue;
      if (attr.name === "style" && attr.value === "") continue;
      kept.push(attr.whole);
    }
    const attrPart = kept.length > 0 ? " " + kept.join(" ") : "";
    const closeSlash = selfClose ? " /" : "";
    out += `<${tag}${attrPart}${closeSlash}>`;
  }
  return out;
}

/** WordPress esc_url() / esc_url_raw() with strict protocol allowlisting & entity escaping. */
export function wpEscUrl(
  rawUrl: any,
  protocols?: readonly string[],
  context: "display" | "db" = "display"
): string {
  let url = phpStr(rawUrl).trim();
  if (!url) return "";

  url = url.replace(/ /g, "%20");
  url = wpKsesNoNull(url, false);

  // Strip characters invalid in URLs (keep RFC 3986 + WP safe set)
  url = url.replace(/[^a-z0-9-~+_.?#=!&;,/:%@$|*'()[\]\x80-\xff]/gi, "");
  if (!url) return "";

  // Reject bare javascript:/vbscript:/data: (including entity-obfuscated forms)
  const allowed = protocols && protocols.length > 0 ? protocols : DEFAULT_ALLOWED_PROTOCOLS;
  const decoded = decodeEntitiesForProtocol(url);
  const colonIdx = decoded.indexOf(":");
  if (colonIdx !== -1) {
    const before = decoded.slice(0, colonIdx);
    if (!/[/?#]/.test(before)) {
      const scheme = before.replace(/[\x00-\x20\x7f]+/g, "").toLowerCase();
      const allowedSet = new Set(allowed.map((p) => p.toLowerCase()));
      if (!allowedSet.has(scheme)) {
        return "";
      }
    }
  }

  // Normalize protocol-relative or relative URLs
  if (url.startsWith("//")) {
    // valid protocol-relative URL
  } else if (url.startsWith("/") || url.startsWith("#") || url.startsWith("?")) {
    // valid relative URL
  } else if (!/^[a-z][a-z0-9+.-]*:/i.test(url)) {
    url = "http://" + url;
  }

  url = wpKsesBadProtocol(url, allowed);
  if (!url) return "";

  if (context === "display") {
    url = url
      .replace(/&(?!#038;|amp;)/g, "&#038;")
      .replace(/&amp;/g, "&#038;")
      .replace(/'/g, "&#039;");
  }
  return url;
}

/** WordPress wp_strip_all_tags($text, $remove_breaks = false). */
export function wpStripAllTags(text: any, removeBreaks = false): string {
  let out = phpStr(text)
    .replace(/<(script|style)\b[^>]*>[\s\S]*?<\/\1>/gi, "")
    .replace(/<[^>]*>/g, "");
  if (removeBreaks) {
    out = out.replace(/[\r\n\t ]+/g, " ");
  }
  return out.trim();
}

/** WordPress sanitize_text_field / sanitize_textarea_field. */
export function wpSanitizeTextField(str: any, keepNewlines = false): string {
  let out = wpStripAllTags(str, false);
  // Remove percent-encoded octets
  out = out.replace(/%[a-f0-9]{2}/gi, "");
  if (keepNewlines) {
    out = out
      .split(/\r\n|\r|\n/)
      .map((line) => line.replace(/[\t ]+/g, " ").trim())
      .join("\n")
      .trim();
  } else {
    out = out.replace(/[\r\n\t ]+/g, " ").trim();
  }
  return out;
}

/** WordPress sanitize_file_name($filename). */
export function wpSanitizeFileName(filename: any): string {
  return phpStr(filename)
    .replace(/[?"'\/\\<>:*|]/g, "")
    .replace(/[\x00-\x1f\x7f]/g, "")
    .replace(/[\s]+/g, "-")
    .replace(/-+/g, "-")
    .replace(/^[.-]+|[.-]+$/g, "");
}

/** Convert an allowed-tags JS map into a PHP associative PhpArray for wp_kses_allowed_html(). */
export function allowedHtmlToPhpArray(context: string): PhpArray {
  const table = context === "data" ? ALLOWED_DATA_TAGS : context === "strip" || context === "entities" ? {} : ALLOWED_POST_TAGS;
  const out = new PhpArray();
  for (const [tag, attrs] of Object.entries(table)) {
    const a = new PhpArray();
    for (const [k, v] of Object.entries(attrs)) a.set(k, v);
    out.set(tag, a);
  }
  return out;
}
