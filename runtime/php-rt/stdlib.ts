/**
 * @gopress/php-rt — PHP Operators, Weak Type Coercion & General PHP Standard Library
 * Implements general PHP 7.4-8.4 built-ins for any transpiled WordPress theme or plugin.
 */

import { PhpArray, PhpKey, normalizePhpKey, isRef, deref } from "./array.ts";

// --- PHP Coercion & Operators ---

export function phpBool(v: any): boolean {
  v = deref(v);
  if (!v) return false;
  if (v === "0") return false;
  if (v instanceof PhpArray) return v.length > 0;
  if (Array.isArray(v)) return v.length > 0;
  return true;
}

export function phpStr(v: any): string {
  v = deref(v);
  if (v === null || v === undefined || v === false) return "";
  if (v === true) return "1";
  if (v instanceof PhpArray) return "Array";
  if (typeof v === "object" && typeof v.__toString === "function") return String(v.__toString());
  return String(v);
}

export function phpInt(v: any): number {
  v = deref(v);
  if (typeof v === "number") return Math.trunc(v);
  if (typeof v === "boolean") return v ? 1 : 0;
  if (typeof v === "string") {
    const n = parseInt(v.trim(), 10);
    return Number.isNaN(n) ? 0 : n;
  }
  if (v instanceof PhpArray) return v.length > 0 ? 1 : 0;
  return 0;
}

export function phpFloat(v: any): number {
  v = deref(v);
  if (typeof v === "number") return v;
  if (typeof v === "boolean") return v ? 1 : 0;
  if (typeof v === "string") {
    const n = parseFloat(v.trim());
    return Number.isNaN(n) ? 0 : n;
  }
  return 0;
}

export function phpNum(v: any): number {
  v = deref(v);
  if (typeof v === "number") return v;
  if (typeof v === "boolean") return v ? 1 : 0;
  if (typeof v === "string") {
    const n = Number(v.trim());
    return Number.isNaN(n) ? phpFloat(v) : n;
  }
  return 0;
}

export function phpEq(a: any, b: any): boolean {
  a = deref(a);
  b = deref(b);
  if (a === b) return true;
  if (a === null || a === undefined) return b === null || b === undefined || b === false || b === "" || b === 0;
  if (b === null || b === undefined) return a === false || a === "" || a === 0;
  if (typeof a === "boolean" || typeof b === "boolean") return phpBool(a) === phpBool(b);
  if (typeof a === "number" || typeof b === "number") return phpNum(a) === phpNum(b);
  return String(a) === String(b);
}

export function phpAdd(a: any, b: any): any {
  a = deref(a);
  b = deref(b);
  if (a instanceof PhpArray && b instanceof PhpArray) {
    const out = a.clone();
    for (const [k, v] of b.entries()) {
      if (!out.has(k)) out.set(k, v);
    }
    return out;
  }
  return phpNum(a) + phpNum(b);
}

export function phpConcat(a: any, b: any): string {
  return phpStr(a) + phpStr(b);
}

export function phpEmpty(v: any): boolean {
  return !phpBool(v);
}

export function phpIsset(...vals: any[]): boolean {
  for (const v of vals) {
    const d = deref(v);
    if (d === null || d === undefined) return false;
  }
  return true;
}

export function phpGet(target: any, key: any): any {
  target = deref(target);
  if (target === null || target === undefined) return null;
  if (target instanceof PhpArray) return target.get(key) ?? null;
  if (typeof target === "string") {
    const idx = phpInt(key);
    return target[idx] ?? "";
  }
  return target[key] ?? null;
}

export function phpSet(target: any, key: any, value: any): any {
  if (isRef(target)) {
    if (!(target.value instanceof PhpArray) && (target.value === null || target.value === undefined)) {
      target.value = new PhpArray();
    }
    target = target.value;
  }
  if (target instanceof PhpArray) {
    return target.set(key, value);
  }
  if (target && typeof target === "object") {
    target[key] = value;
  }
  return value;
}

// --- PCRE Pattern Parser (PHP "/pattern/flags" -> JS RegExp) ---

export function compilePcre(pattern: string, forceGlobal = false): { re: RegExp; flags: string } {
  if (!pattern || pattern.length < 2) {
    return { re: new RegExp(pattern || "", forceGlobal ? "g" : ""), flags: forceGlobal ? "g" : "" };
  }
  const delim = pattern[0];
  const closeMap: Record<string, string> = { "(": ")", "[": "]", "{": "}", "<": ">" };
  const closeDelim = closeMap[delim] || delim;

  // Scan backwards for unescaped closing delimiter
  let endIdx = -1;
  for (let i = pattern.length - 1; i > 0; i--) {
    if (pattern[i] === closeDelim) {
      let bs = 0;
      for (let j = i - 1; j > 0 && pattern[j] === "\\"; j--) bs++;
      if (bs % 2 === 0) {
        endIdx = i;
        break;
      }
    }
  }
  if (endIdx < 0) {
    return { re: new RegExp(pattern, forceGlobal ? "g" : ""), flags: forceGlobal ? "g" : "" };
  }

  let body = pattern.slice(1, endIdx);
  const rawFlags = pattern.slice(endIdx + 1);

  // Unescape PCRE non-metacharacter delimiters (e.g. \% in %...%, \# in #...#, \~ in ~...~)
  // because JS RegExp with /u flag rejects unnecessary identity escapes like \% or \#!
  if (delim !== "/" && !/[\\^$.*+?()[\]{}|]/.test(delim)) {
    body = body.split("\\" + delim).join(delim);
  }
  // Convert PCRE named groups (?P<name>...) -> (?<name>...)
  body = body.replace(/\(\?P<([A-Za-z_][A-Za-z0-9_]*)>/g, "(?<$1>");
  // Convert PCRE hex Unicode escapes \x{HHHH} -> \uHHHH (BMP, works with & without /u) or \u{HHHHH}
  body = body.replace(/\\x\{([0-9a-fA-F]+)\}/g, (_m, hex) =>
    hex.length <= 4 ? "\\u" + hex.padStart(4, "0") : "\\u{" + hex + "}"
  );
  // Strip PCRE free-spacing whitespace/comments if 'x' flag set
  if (rawFlags.includes("x")) {
    body = body.replace(/(^|[^\\])#[^\n]*/g, "$1").replace(/\s+/g, "");
  }
  // Convert PCRE \A and \z / \Z anchors
  body = body.replace(/\\A/g, "^").replace(/\\[zZ]/g, "$");

  let jsFlags = "";
  if (forceGlobal) jsFlags += "g";
  if (rawFlags.includes("i")) jsFlags += "i";
  if (rawFlags.includes("m")) jsFlags += "m";
  if (rawFlags.includes("s")) jsFlags += "s";
  if (rawFlags.includes("u")) jsFlags += "u";

  try {
    return { re: new RegExp(body, jsFlags), flags: jsFlags };
  } catch {
    // Graceful fallback stripping 'u' if PHP pattern has non-strict escapes
    return { re: new RegExp(body, jsFlags.replace("u", "")), flags: jsFlags.replace("u", "") };
  }
}

// --- General PHP Standard Library ---

export function buildPhpStdlib(callCallable: (cb: any, args: any[]) => any): Record<string, (...args: any[]) => any> {
  const std: Record<string, (...args: any[]) => any> = {
    // String functions
    strlen: (s) => phpStr(s).length,
    mb_strlen: (s) => Array.from(phpStr(s)).length,
    substr: (s, start, len?) => {
      const str = phpStr(s);
      let st = phpInt(start);
      if (st < 0) st = Math.max(0, str.length + st);
      if (len === undefined || len === null) return str.slice(st);
      const ln = phpInt(len);
      return ln < 0 ? str.slice(st, Math.max(st, str.length + ln)) : str.slice(st, st + ln);
    },
    strpos: (hay, needle, offset = 0) => {
      const idx = phpStr(hay).indexOf(phpStr(needle), phpInt(offset));
      return idx === -1 ? false : idx;
    },
    stripos: (hay, needle, offset = 0) => {
      const idx = phpStr(hay).toLowerCase().indexOf(phpStr(needle).toLowerCase(), phpInt(offset));
      return idx === -1 ? false : idx;
    },
    strrpos: (hay, needle) => {
      const idx = phpStr(hay).lastIndexOf(phpStr(needle));
      return idx === -1 ? false : idx;
    },
    strstr: (hay, needle, beforeNeedle = false) => {
      const s = phpStr(hay);
      const n = phpStr(needle);
      const idx = s.indexOf(n);
      if (idx === -1) return false;
      return beforeNeedle ? s.slice(0, idx) : s.slice(idx);
    },
    stristr: (hay, needle, beforeNeedle = false) => {
      const s = phpStr(hay);
      const n = phpStr(needle);
      const idx = s.toLowerCase().indexOf(n.toLowerCase());
      if (idx === -1) return false;
      return beforeNeedle ? s.slice(0, idx) : s.slice(idx);
    },
    str_contains: (hay, needle) => phpStr(hay).includes(phpStr(needle)),
    str_starts_with: (hay, needle) => phpStr(hay).startsWith(phpStr(needle)),
    str_ends_with: (hay, needle) => phpStr(hay).endsWith(phpStr(needle)),
    strtolower: (s) => phpStr(s).toLowerCase(),
    strtoupper: (s) => phpStr(s).toUpperCase(),
    ucfirst: (s) => {
      const str = phpStr(s);
      return str ? str[0].toUpperCase() + str.slice(1) : "";
    },
    ucwords: (s) => phpStr(s).replace(/\b\w/g, (c) => c.toUpperCase()),
    trim: (s, chars?) => {
      const str = phpStr(s);
      if (!chars) return str.trim();
      const esc = phpStr(chars).replace(/[-[\]{}()*+?.,\\^$|#\s]/g, "\\$&");
      return str.replace(new RegExp(`^[${esc}]+|[${esc}]+$`, "g"), "");
    },
    ltrim: (s, chars?) => {
      const str = phpStr(s);
      if (!chars) return str.trimStart();
      const esc = phpStr(chars).replace(/[-[\]{}()*+?.,\\^$|#\s]/g, "\\$&");
      return str.replace(new RegExp(`^[${esc}]+`, "g"), "");
    },
    rtrim: (s, chars?) => {
      const str = phpStr(s);
      if (!chars) return str.trimEnd();
      const esc = phpStr(chars).replace(/[-[\]{}()*+?.,\\^$|#\s]/g, "\\$&");
      return str.replace(new RegExp(`[${esc}]+$`, "g"), "");
    },
    str_replace: (search, replace, subject) => {
      const doOne = (str: string): string => {
        const sArr = search instanceof PhpArray ? search.values() : [search];
        const rArr = replace instanceof PhpArray ? replace.values() : [replace];
        let out = str;
        for (let i = 0; i < sArr.length; i++) {
          const find = phpStr(sArr[i]);
          const rep = phpStr(rArr.length > 1 ? (rArr[i] ?? "") : (rArr[0] ?? ""));
          if (find !== "") out = out.split(find).join(rep);
        }
        return out;
      };
      if (subject instanceof PhpArray) {
        const out = new PhpArray();
        for (const [k, v] of subject.entries()) out.set(k, doOne(phpStr(v)));
        return out;
      }
      return doOne(phpStr(subject));
    },
    str_ireplace: (search, replace, subject) => {
      const find = phpStr(search).replace(/[-[\]{}()*+?.,\\^$|#\s]/g, "\\$&");
      if (!find) return phpStr(subject);
      return phpStr(subject).replace(new RegExp(find, "gi"), phpStr(replace));
    },
    explode: (sep, s, limit?) => {
      const parts = phpStr(s).split(phpStr(sep));
      if (limit !== undefined && phpInt(limit) > 0 && parts.length > phpInt(limit)) {
        const lim = phpInt(limit);
        const head = parts.slice(0, lim - 1);
        head.push(parts.slice(lim - 1).join(phpStr(sep)));
        return PhpArray.from(head);
      }
      return PhpArray.from(parts);
    },
    implode: (glue, pieces?) => {
      if (pieces === undefined) {
        return PhpArray.from(glue).values().map(phpStr).join("");
      }
      return PhpArray.from(pieces).values().map(phpStr).join(phpStr(glue));
    },
    join: (glue, pieces?) => std.implode(glue, pieces),
    sprintf: (fmt, ...args) => formatSprintf(phpStr(fmt), args),
    vsprintf: (fmt, arr) => formatSprintf(phpStr(fmt), PhpArray.from(arr).values()),
    str_repeat: (s, n) => phpStr(s).repeat(Math.max(0, phpInt(n))),
    str_pad: (s, len, pad = " ") => phpStr(s).padEnd(phpInt(len), phpStr(pad)),
    strtr: (s, from, to?) => {
      let str = phpStr(s);
      if (to !== undefined) {
        const f = phpStr(from);
        const t = phpStr(to);
        const n = Math.min(f.length, t.length);
        let out = "";
        for (let i = 0; i < str.length; i++) {
          const idx = f.indexOf(str[i]);
          out += idx >= 0 && idx < n ? t[idx] : str[i];
        }
        return out;
      }
      const pairs = PhpArray.from(deref(from)).entries().sort((a, b) => String(b[0]).length - String(a[0]).length);
      for (const [k, v] of pairs) {
        const ks = phpStr(k);
        if (ks !== "") str = str.split(ks).join(phpStr(v));
      }
      return str;
    },
    nl2br: (s) => phpStr(s).replace(/\r?\n/g, "<br />\n"),
    htmlspecialchars: (s) =>
      phpStr(s)
        .replace(/&/g, "&amp;")
        .replace(/</g, "&lt;")
        .replace(/>/g, "&gt;")
        .replace(/"/g, "&quot;")
        .replace(/'/g, "&#039;"),
    htmlentities: (s) => std.htmlspecialchars(s),
    html_entity_decode: (s) =>
      phpStr(s)
        .replace(/&quot;/g, '"')
        .replace(/&#039;/g, "'")
        .replace(/&lt;/g, "<")
        .replace(/&gt;/g, ">")
        .replace(/&amp;/g, "&"),
    strip_tags: (s) => phpStr(s).replace(/<[^>]*>/g, ""),
    urlencode: (s) => encodeURIComponent(phpStr(s)).replace(/%20/g, "+"),
    rawurlencode: (s) => encodeURIComponent(phpStr(s)),
    urldecode: (s) => decodeURIComponent(phpStr(s).replace(/\+/g, " ")),
    rawurldecode: (s) => decodeURIComponent(phpStr(s)),
    base64_encode: (s) => btoa(phpStr(s)),
    base64_decode: (s) => atob(phpStr(s)),
    addslashes: (s) => phpStr(s).replace(/(['"\\])/g, "\\$1"),
    stripslashes: (s) => phpStr(s).replace(/\\(['"\\])/g, "$1"),
    http_build_query: (data) => {
      const pairs: string[] = [];
      for (const [k, v] of PhpArray.from(data).entries()) {
        pairs.push(`${encodeURIComponent(String(k))}=${encodeURIComponent(phpStr(v))}`);
      }
      return pairs.join("&");
    },
    parse_url: (raw, comp?) => {
      try {
        const u = new URL(phpStr(raw), "http://localhost");
        const m = new PhpArray([
          ["scheme", u.protocol.replace(":", "")],
          ["host", u.hostname],
          ["path", u.pathname],
        ]);
        if (u.port) m.set("port", Number(u.port));
        if (u.search) m.set("query", u.search.slice(1));
        if (u.hash) m.set("fragment", u.hash.slice(1));
        if (comp !== undefined) {
          const map: Record<number, string> = { 0: "scheme", 1: "host", 2: "port", 5: "path", 6: "query", 7: "fragment" };
          return m.get(map[phpInt(comp)]) ?? null;
        }
        return m;
      } catch {
        return false;
      }
    },

    // Array functions
    is_array: (v) => deref(v) instanceof PhpArray || Array.isArray(deref(v)),
    count: (v) => {
      v = deref(v);
      if (v instanceof PhpArray) return v.length;
      if (Array.isArray(v)) return v.length;
      return v ? 1 : 0;
    },
    sizeof: (v) => std.count(v),
    in_array: (needle, hay, strict = false) => {
      const arr = PhpArray.from(deref(hay));
      for (const v of arr.values()) {
        if (strict ? v === needle : phpEq(v, needle)) return true;
      }
      return false;
    },
    array_search: (needle, hay, strict = false) => {
      const arr = PhpArray.from(deref(hay));
      for (const [k, v] of arr.entries()) {
        if (strict ? v === needle : phpEq(v, needle)) return k;
      }
      return false;
    },
    array_key_exists: (k, arr) => PhpArray.from(deref(arr)).has(k),
    array_keys: (arr) => PhpArray.from(PhpArray.from(deref(arr)).keys()),
    array_values: (arr) => PhpArray.from(PhpArray.from(deref(arr)).values()),
    array_merge: (...arrs) => {
      const out = new PhpArray();
      for (const raw of arrs) {
        const a = PhpArray.from(deref(raw));
        for (const [k, v] of a.entries()) {
          if (typeof k === "number") out.push(v);
          else out.set(k, v);
        }
      }
      return out;
    },
    array_push: (arrRef, ...vals) => {
      const arr = deref(arrRef);
      if (arr instanceof PhpArray) return arr.push(...vals);
      return 0;
    },
    array_pop: (arrRef) => {
      const arr = deref(arrRef);
      if (!(arr instanceof PhpArray) || arr.length === 0) return null;
      const entries = arr.entries();
      const [lastK, lastV] = entries[entries.length - 1];
      arr.unset(lastK);
      return lastV;
    },
    array_shift: (arrRef) => {
      const arr = deref(arrRef);
      if (!(arr instanceof PhpArray) || arr.length === 0) return null;
      const entries = arr.entries();
      const [firstK, firstV] = entries[0];
      arr.unset(firstK);
      return firstV;
    },
    array_unshift: (arrRef, ...vals) => {
      const arr = deref(arrRef);
      if (!(arr instanceof PhpArray)) return 0;
      const existing = arr.entries();
      for (const k of arr.keys()) arr.unset(k);
      for (const v of vals) arr.push(v);
      for (const [k, v] of existing) {
        if (typeof k === "number") arr.push(v);
        else arr.set(k, v);
      }
      return arr.length;
    },
    array_slice: (arr, offset, len?) => {
      const entries = PhpArray.from(deref(arr)).entries();
      let st = phpInt(offset);
      if (st < 0) st = Math.max(0, entries.length + st);
      const sliced = len === undefined || len === null ? entries.slice(st) : entries.slice(st, st + phpInt(len));
      const out = new PhpArray();
      for (const [k, v] of sliced) {
        if (typeof k === "number") out.push(v);
        else out.set(k, v);
      }
      return out;
    },
    array_map: (cb, arr) => {
      const out = new PhpArray();
      for (const [k, v] of PhpArray.from(deref(arr)).entries()) {
        out.set(k, cb ? callCallable(cb, [v]) : v);
      }
      return out;
    },
    array_filter: (arr, cb?, mode = 0) => {
      const out = new PhpArray();
      const m = phpInt(mode);
      for (const [k, v] of PhpArray.from(deref(arr)).entries()) {
        let keep: boolean;
        if (!cb) {
          keep = phpBool(v);
        } else if (m === 2) {
          keep = phpBool(callCallable(cb, [k]));
        } else if (m === 1) {
          keep = phpBool(callCallable(cb, [v, k]));
        } else {
          keep = phpBool(callCallable(cb, [v]));
        }
        if (keep) out.set(k, v);
      }
      return out;
    },
    array_unique: (arr) => {
      const seen = new Set<string>();
      const out = new PhpArray();
      for (const [k, v] of PhpArray.from(deref(arr)).entries()) {
        const s = phpStr(v);
        if (!seen.has(s)) {
          seen.add(s);
          out.set(k, v);
        }
      }
      return out;
    },
    array_reverse: (arr) => {
      const entries = PhpArray.from(deref(arr)).entries().reverse();
      const out = new PhpArray();
      for (const [k, v] of entries) {
        if (typeof k === "number") out.push(v);
        else out.set(k, v);
      }
      return out;
    },
    array_diff: (arr, ...others) => {
      const exclude = new Set<string>();
      for (const o of others) {
        for (const v of PhpArray.from(deref(o)).values()) exclude.add(phpStr(v));
      }
      const out = new PhpArray();
      for (const [k, v] of PhpArray.from(deref(arr)).entries()) {
        if (!exclude.has(phpStr(v))) out.set(k, v);
      }
      return out;
    },
    array_intersect_key: (arr, ...others) => {
      const out = new PhpArray();
      const otherArrs = others.map((o) => PhpArray.from(deref(o)));
      for (const [k, v] of PhpArray.from(deref(arr)).entries()) {
        if (otherArrs.every((o) => o.has(k))) out.set(k, v);
      }
      return out;
    },
    array_intersect: (arr, ...others) => {
      const otherSets = others.map((o) => new Set(PhpArray.from(deref(o)).values().map(phpStr)));
      const out = new PhpArray();
      for (const [k, v] of PhpArray.from(deref(arr)).entries()) {
        const s = phpStr(v);
        if (otherSets.every((st) => st.has(s))) out.set(k, v);
      }
      return out;
    },
    array_diff_key: (arr, ...others) => {
      const otherArrs = others.map((o) => PhpArray.from(deref(o)));
      const out = new PhpArray();
      for (const [k, v] of PhpArray.from(deref(arr)).entries()) {
        if (!otherArrs.some((o) => o.has(k))) out.set(k, v);
      }
      return out;
    },
    array_combine: (keys, values) => {
      const ks = PhpArray.from(deref(keys)).values();
      const vs = PhpArray.from(deref(values)).values();
      const out = new PhpArray();
      for (let i = 0; i < Math.min(ks.length, vs.length); i++) out.set(normalizePhpKey(ks[i]), vs[i]);
      return out;
    },
    array_column: (arr, colKey, indexKey?) => {
      const out = new PhpArray();
      for (const row of PhpArray.from(deref(arr)).values()) {
        const r = PhpArray.from(deref(row));
        const val = colKey === null ? row : r.get(colKey);
        if (indexKey !== undefined && indexKey !== null) out.set(normalizePhpKey(r.get(indexKey)), val);
        else out.push(val);
      }
      return out;
    },
    array_flip: (arr) => {
      const out = new PhpArray();
      for (const [k, v] of PhpArray.from(deref(arr)).entries()) out.set(normalizePhpKey(v), k);
      return out;
    },
    reset: (arrRef) => {
      const entries = PhpArray.from(deref(arrRef)).entries();
      return entries.length > 0 ? entries[0][1] : false;
    },
    end: (arrRef) => {
      const entries = PhpArray.from(deref(arrRef)).entries();
      return entries.length > 0 ? entries[entries.length - 1][1] : false;
    },
    sort: (arrRef) => {
      const arr = deref(arrRef);
      if (!(arr instanceof PhpArray)) return false;
      const vals = arr.values().sort((a, b) => (phpStr(a) < phpStr(b) ? -1 : phpStr(a) > phpStr(b) ? 1 : 0));
      for (const k of arr.keys()) arr.unset(k);
      for (const v of vals) arr.push(v);
      return true;
    },
    ksort: (arrRef) => {
      const arr = deref(arrRef);
      if (!(arr instanceof PhpArray)) return false;
      const entries = arr.entries().sort((a, b) => (String(a[0]) < String(b[0]) ? -1 : 1));
      for (const k of arr.keys()) arr.unset(k);
      for (const [k, v] of entries) arr.set(k, v);
      return true;
    },

    // PCRE Regex functions (supports PREG_OFFSET_CAPTURE=256 and start offset)
    preg_match: (pat, subject, matchesRef?, flags = 0, offset = 0) => {
      const str = phpStr(subject);
      const off = Math.max(0, phpInt(offset));
      if (off > str.length) {
        if (isRef(matchesRef)) matchesRef.value = new PhpArray();
        return 0;
      }
      const { re } = compilePcre(phpStr(pat), false);
      const sliced = off > 0 ? str.slice(off) : str;
      const m = re.exec(sliced);
      if (!m) {
        if (isRef(matchesRef)) matchesRef.value = new PhpArray();
        return 0;
      }
      if (isRef(matchesRef)) {
        const offsetCap = (phpInt(flags) & 256) !== 0;
        const out = new PhpArray();
        for (let i = 0; i < m.length; i++) {
          const val = m[i] ?? "";
          if (offsetCap) {
            const idx = i === 0 ? off + m.index : (m[i] !== undefined ? off + sliced.indexOf(m[i], m.index) : -1);
            out.set(i, new PhpArray([[0, val], [1, idx]]));
          } else {
            out.set(i, val);
          }
        }
        if (m.groups) {
          for (const [gk, gv] of Object.entries(m.groups)) {
            if (offsetCap) {
              const idx = gv !== undefined ? off + sliced.indexOf(gv, m.index) : -1;
              out.set(gk, new PhpArray([[0, gv ?? ""], [1, idx]]));
            } else {
              out.set(gk, gv ?? "");
            }
          }
        }
        matchesRef.value = out;
      }
      return 1;
    },
    preg_match_all: (pat, subject, matchesRef?) => {
      const { re } = compilePcre(phpStr(pat), true);
      const str = phpStr(subject);
      const all = Array.from(str.matchAll(re));
      if (isRef(matchesRef)) {
        const out = new PhpArray();
        const groupCount = all.length > 0 ? all[0].length : 1;
        for (let g = 0; g < groupCount; g++) {
          const col = new PhpArray();
          for (const m of all) col.push(m[g] ?? "");
          out.set(g, col);
        }
        matchesRef.value = out;
      }
      return all.length;
    },
    preg_replace: (pat, rep, subject) => {
      const { re } = compilePcre(phpStr(pat), true);
      const jsRep = phpStr(rep).replace(/\\(\d+)/g, "$$$1");
      return phpStr(subject).replace(re, jsRep);
    },
    preg_replace_callback: (pat, cb, subject) => {
      const { re } = compilePcre(phpStr(pat), true);
      return phpStr(subject).replace(re, (...args) => {
        const matchArr = new PhpArray();
        // Last 2 or 3 args in JS replace callback are offset, string, (groups)
        const hasGroups = typeof args[args.length - 1] === "object" && args[args.length - 1] !== null;
        const captureEnd = hasGroups ? args.length - 3 : args.length - 2;
        for (let i = 0; i < captureEnd; i++) matchArr.set(i, args[i] ?? "");
        if (hasGroups) {
          for (const [gk, gv] of Object.entries(args[args.length - 1])) matchArr.set(gk, gv ?? "");
        }
        return phpStr(callCallable(cb, [matchArr]));
      });
    },
    preg_split: (pat, subject, limit = -1, flags = 0) => {
      const { re } = compilePcre(phpStr(pat), false);
      let parts = phpStr(subject).split(re);
      if ((phpInt(flags) & 1) !== 0) {
        parts = parts.filter((s) => s !== "");
      }
      const lim = phpInt(limit);
      if (lim > 0 && parts.length > lim) return PhpArray.from(parts.slice(0, lim));
      return PhpArray.from(parts);
    },
    preg_quote: (s, delim?) => {
      let esc = phpStr(s).replace(/[.\\+*?[^\]$(){}=!<>|:-]/g, "\\$&");
      if (delim) esc = esc.replace(new RegExp(phpStr(delim).replace(/[-[\]{}()*+?.,\\^$|#\s]/g, "\\$&"), "g"), "\\" + phpStr(delim));
      return esc;
    },
    preg_grep: (pat, arr, flags = 0) => {
      const { re } = compilePcre(phpStr(pat), false);
      const invert = (phpInt(flags) & 1) !== 0;
      const out = new PhpArray();
      for (const [k, v] of PhpArray.from(deref(arr)).entries()) {
        const matched = re.test(phpStr(v));
        if (invert ? !matched : matched) out.set(k, v);
      }
      return out;
    },

    // Types & JSON & Math & Date
    is_string: (v) => typeof deref(v) === "string",
    is_int: (v) => typeof deref(v) === "number" && Number.isInteger(deref(v)),
    is_integer: (v) => std.is_int(v),
    is_float: (v) => typeof deref(v) === "number",
    is_bool: (v) => typeof deref(v) === "boolean",
    is_null: (v) => deref(v) === null || deref(v) === undefined,
    is_object: (v) => {
      const d = deref(v);
      return d !== null && typeof d === "object" && !(d instanceof PhpArray);
    },
    is_numeric: (v) => {
      const d = deref(v);
      if (typeof d === "number") return !Number.isNaN(d);
      if (typeof d === "string" && d.trim() !== "") return !Number.isNaN(Number(d));
      return false;
    },
    is_scalar: (v) => {
      const t = typeof deref(v);
      return t === "string" || t === "number" || t === "boolean";
    },
    is_callable: (v) => typeof deref(v) === "function" || typeof deref(v) === "string" || deref(v) instanceof PhpArray,
    intval: (v) => phpInt(v),
    floatval: (v) => phpFloat(v),
    strval: (v) => phpStr(v),
    boolval: (v) => phpBool(v),
    gettype: (v) => {
      const d = deref(v);
      if (d === null || d === undefined) return "NULL";
      if (d instanceof PhpArray) return "array";
      if (typeof d === "number") return Number.isInteger(d) ? "integer" : "double";
      return typeof d;
    },
    json_encode: (v) => JSON.stringify(v instanceof PhpArray ? v.toPlain() : deref(v)),
    json_decode: (s, assoc = false) => {
      try {
        const parsed = JSON.parse(phpStr(s));
        return assoc ? PhpArray.from(parsed) : parsed;
      } catch {
        return null;
      }
    },
    time: () => Math.floor(Date.now() / 1000),
    microtime: (asFloat = false) => {
      const now = Date.now() / 1000;
      if (asFloat) return now;
      const sec = Math.floor(now);
      return `${(now - sec).toFixed(8)} ${sec}`;
    },
    date: (fmt, ts?) => formatPhpDate(phpStr(fmt), ts !== undefined ? new Date(phpInt(ts) * 1000) : new Date()),
    gmdate: (fmt, ts?) => formatPhpDate(phpStr(fmt), ts !== undefined ? new Date(phpInt(ts) * 1000) : new Date(), true),
    strtotime: (s) => {
      const ms = Date.parse(phpStr(s));
      return Number.isNaN(ms) ? false : Math.floor(ms / 1000);
    },
    abs: (n) => Math.abs(phpNum(n)),
    ceil: (n) => Math.ceil(phpNum(n)),
    floor: (n) => Math.floor(phpNum(n)),
    round: (n, prec = 0) => {
      const f = Math.pow(10, phpInt(prec));
      return Math.round(phpNum(n) * f) / f;
    },
    hexdec: (s) => parseInt(phpStr(s).replace(/[^0-9a-fA-F]/g, ""), 16) || 0,
    dechex: (n) => (phpInt(n) >>> 0).toString(16),
    bindec: (s) => parseInt(phpStr(s).replace(/[^01]/g, ""), 2) || 0,
    decbin: (n) => (phpInt(n) >>> 0).toString(2),
    octdec: (s) => parseInt(phpStr(s).replace(/[^0-7]/g, ""), 8) || 0,
    decoct: (n) => (phpInt(n) >>> 0).toString(8),
    base_convert: (s, fromBase, toBase) => (parseInt(phpStr(s), phpInt(fromBase)) || 0).toString(phpInt(toBase)),
    min: (...args) => Math.min(...args.flatMap((a) => (a instanceof PhpArray ? a.values() : [a])).map(phpNum)),
    max: (...args) => Math.max(...args.flatMap((a) => (a instanceof PhpArray ? a.values() : [a])).map(phpNum)),
    mt_rand: (minV = 0, maxV = 2147483647) => {
      const lo = phpInt(minV);
      const hi = phpInt(maxV);
      return lo + Math.floor(Math.random() * (hi - lo + 1));
    },
    rand: (minV = 0, maxV = 2147483647) => std.mt_rand(minV, maxV),
    dirname: (p) => {
      const norm = phpStr(p).replace(/\\/g, "/").replace(/\/+$/, "");
      const idx = norm.lastIndexOf("/");
      return idx <= 0 ? "." : norm.slice(0, idx);
    },
    basename: (p, suffix = "") => {
      const norm = phpStr(p).replace(/\\/g, "/").replace(/\/+$/, "");
      const idx = norm.lastIndexOf("/");
      let base = idx >= 0 ? norm.slice(idx + 1) : norm;
      const suf = phpStr(suffix);
      if (suf && base.endsWith(suf)) base = base.slice(0, -suf.length);
      return base;
    },
    call_user_func: (cb, ...args) => callCallable(cb, args),
    call_user_func_array: (cb, arr) => callCallable(cb, PhpArray.from(deref(arr)).values()),
    version_compare: (v1, v2, op?) => {
      const a = phpStr(v1).split(".").map((x) => parseInt(x, 10) || 0);
      const b = phpStr(v2).split(".").map((x) => parseInt(x, 10) || 0);
      const n = Math.max(a.length, b.length);
      let cmp = 0;
      for (let i = 0; i < n; i++) {
        if ((a[i] || 0) !== (b[i] || 0)) {
          cmp = (a[i] || 0) < (b[i] || 0) ? -1 : 1;
          break;
        }
      }
      if (!op) return cmp;
      switch (phpStr(op)) {
        case "<": case "lt": return cmp < 0;
        case "<=": case "le": return cmp <= 0;
        case ">": case "gt": return cmp > 0;
        case ">=": case "ge": return cmp >= 0;
        case "==": case "=": case "eq": return cmp === 0;
        case "!=": case "<>": case "ne": return cmp !== 0;
        default: return false;
      }
    },
    md5: (s) => simpleHashHex(phpStr(s), 32),
    sha1: (s) => simpleHashHex(phpStr(s), 40),
    hash: (_algo, s) => simpleHashHex(phpStr(s), 64),
  };
  return std;
}

function formatSprintf(fmt: string, args: any[]): string {
  let idx = 0;
  return fmt.replace(/%(?:(\d+)\$)?([+-]?\d*(?:\.\d+)?)([%sdufxX])/g, (_m, pos, _pad, spec) => {
    if (spec === "%") return "%";
    const i = pos ? Number(pos) - 1 : idx++;
    const v = args[i];
    switch (spec) {
      case "s": return phpStr(v);
      case "d": case "u": return String(phpInt(v));
      case "f": return String(phpFloat(v));
      case "x": return phpInt(v).toString(16);
      case "X": return phpInt(v).toString(16).toUpperCase();
      default: return phpStr(v);
    }
  });
}

function formatPhpDate(fmt: string, d: Date, utc = false): string {
  const pad = (n: number) => String(n).padStart(2, "0");
  const Y = utc ? d.getUTCFullYear() : d.getFullYear();
  const M = (utc ? d.getUTCMonth() : d.getMonth()) + 1;
  const D = utc ? d.getUTCDate() : d.getDate();
  const H = utc ? d.getUTCHours() : d.getHours();
  const I = utc ? d.getUTCMinutes() : d.getMinutes();
  const S = utc ? d.getUTCSeconds() : d.getSeconds();
  const months = ["January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"];
  let out = "";
  for (let i = 0; i < fmt.length; i++) {
    const ch = fmt[i];
    if (ch === "\\" && i + 1 < fmt.length) {
      out += fmt[++i];
      continue;
    }
    switch (ch) {
      case "Y": out += String(Y); break;
      case "m": out += pad(M); break;
      case "n": out += String(M); break;
      case "F": out += months[M - 1]; break;
      case "M": out += months[M - 1].slice(0, 3); break;
      case "d": out += pad(D); break;
      case "j": out += String(D); break;
      case "H": out += pad(H); break;
      case "i": out += pad(I); break;
      case "s": out += pad(S); break;
      default: out += ch;
    }
  }
  return out;
}

// Deterministic fast non-crypto hex fallback when running inside minimal isolates
function simpleHashHex(s: string, hexLen: number): string {
  let h1 = 0xdeadbeef ^ s.length;
  let h2 = 0x41c6ce57 ^ s.length;
  for (let i = 0; i < s.length; i++) {
    const ch = s.charCodeAt(i);
    h1 = Math.imul(h1 ^ ch, 2654435761);
    h2 = Math.imul(h2 ^ ch, 1597334677);
  }
  const part = ((h1 >>> 0).toString(16).padStart(8, "0") + (h2 >>> 0).toString(16).padStart(8, "0"));
  return part.repeat(Math.ceil(hexLen / part.length)).slice(0, hexLen);
}
