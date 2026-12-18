/**
 * @gopress/php-rt — General PHP String, Formatting & URL Built-ins
 */

import { PhpArray, deref, phpMarkByRef } from "./array.ts";
import { phpBool, phpFloat, phpInt, phpStr } from "./coercion.ts";

export function formatSprintf(fmt: string, args: any[]): string {
  let idx = 0;
  return fmt.replace(/%(?:(\d+)\$)?([+-]?'?0? ?\d*(?:\.\d+)?)([%sdufFeEgGxXboc])/g, (_m, pos, flags, spec) => {
    if (spec === "%") return "%";
    const i = pos ? Number(pos) - 1 : idx++;
    const v = args[i];
    const precMatch = /\.(\d+)$/.exec(flags || "");
    const prec = precMatch ? Number(precMatch[1]) : null;
    const widthMatch = /([+-]?)('?.|0)?(\d+)(?:\.\d+)?$/.exec(flags || "");
    const sign = widthMatch?.[1] || "";
    const padChar = widthMatch?.[2] === "0" ? "0" : (widthMatch?.[2]?.startsWith("'") ? widthMatch[2][1] : " ");
    const width = widthMatch?.[3] ? Number(widthMatch[3]) : 0;
    let out: string;
    switch (spec) {
      case "s": {
        out = phpStr(v);
        if (prec !== null) out = out.slice(0, prec);
        break;
      }
      case "d":
      case "u": {
        const n = spec === "u" ? (phpInt(v) >>> 0) : phpInt(v);
        out = String(n);
        break;
      }
      case "f":
      case "F": {
        const f = phpFloat(v);
        out = f.toFixed(prec !== null ? prec : 6);
        break;
      }
      case "e":
      case "E": {
        const f = phpFloat(v);
        out = f.toExponential(prec !== null ? prec : 6);
        if (spec === "E") out = out.toUpperCase();
        break;
      }
      case "g":
      case "G": {
        const f = phpFloat(v);
        out = prec !== null ? f.toPrecision(Math.max(1, prec)) : String(f);
        if (spec === "G") out = out.toUpperCase();
        break;
      }
      case "x": out = (phpInt(v) >>> 0).toString(16); break;
      case "X": out = (phpInt(v) >>> 0).toString(16).toUpperCase(); break;
      case "b": out = (phpInt(v) >>> 0).toString(2); break;
      case "o": out = (phpInt(v) >>> 0).toString(8); break;
      case "c": out = String.fromCharCode(phpInt(v) & 0xff); break;
      default: out = phpStr(v); break;
    }
    if (width > out.length) {
      const pad = padChar.repeat(width - out.length);
      out = sign === "-" ? out + pad : pad + out;
    }
    return out;
  });
}

export function buildStringStdlib(): Record<string, (...args: any[]) => any> {
  const htmlspecialchars = (s: any) =>
    phpStr(s)
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;")
      .replace(/'/g, "&#039;");

  const implode = (glue: any, pieces?: any) => {
    if (pieces === undefined) {
      return PhpArray.from(glue).values().map(phpStr).join("");
    }
    return PhpArray.from(pieces).values().map(phpStr).join(phpStr(glue));
  };

  return {
    strlen: (s) => phpStr(s).length,
    mb_strlen: (s) => Array.from(phpStr(s)).length,
    mb_strtolower: (s) => phpStr(s).toLowerCase(),
    mb_strtoupper: (s) => phpStr(s).toUpperCase(),
    mb_substr: (s, start, len?) => {
      const chars = Array.from(phpStr(s));
      let st = phpInt(start);
      if (st < 0) st = Math.max(0, chars.length + st);
      if (len === undefined || len === null) return chars.slice(st).join("");
      const ln = phpInt(len);
      return (ln < 0 ? chars.slice(st, Math.max(st, chars.length + ln)) : chars.slice(st, st + ln)).join("");
    },
    mb_strpos: (hay, needle, offset = 0) => {
      const idx = phpStr(hay).indexOf(phpStr(needle), phpInt(offset));
      return idx === -1 ? false : idx;
    },
    mb_stripos: (hay, needle, offset = 0) => {
      const idx = phpStr(hay).toLowerCase().indexOf(phpStr(needle).toLowerCase(), phpInt(offset));
      return idx === -1 ? false : idx;
    },
    mb_strrpos: (hay, needle) => {
      const idx = phpStr(hay).lastIndexOf(phpStr(needle));
      return idx === -1 ? false : idx;
    },
    strncmp: (a, b, len) => {
      const n = Math.max(0, phpInt(len));
      const sa = phpStr(a).slice(0, n);
      const sb = phpStr(b).slice(0, n);
      return sa === sb ? 0 : sa < sb ? -1 : 1;
    },
    strncasecmp: (a, b, len) => {
      const n = Math.max(0, phpInt(len));
      const sa = phpStr(a).slice(0, n).toLowerCase();
      const sb = phpStr(b).slice(0, n).toLowerCase();
      return sa === sb ? 0 : sa < sb ? -1 : 1;
    },
    strcmp: (a, b) => {
      const sa = phpStr(a);
      const sb = phpStr(b);
      return sa === sb ? 0 : sa < sb ? -1 : 1;
    },
    strcasecmp: (a, b) => {
      const sa = phpStr(a).toLowerCase();
      const sb = phpStr(b).toLowerCase();
      return sa === sb ? 0 : sa < sb ? -1 : 1;
    },
    substr_count: (hay, needle) => {
      const n = phpStr(needle);
      if (!n) return 0;
      return phpStr(hay).split(n).length - 1;
    },
    substr_replace: (str, rep, start, len?) => {
      const s = phpStr(str);
      let st = phpInt(start);
      if (st < 0) st = Math.max(0, s.length + st);
      let end = s.length;
      if (len !== undefined && len !== null) {
        const ln = phpInt(len);
        end = ln < 0 ? Math.max(st, s.length + ln) : st + ln;
      }
      return s.slice(0, st) + phpStr(rep) + s.slice(end);
    },
    str_split: (s, len = 1) => {
      const str = phpStr(s);
      const n = Math.max(1, phpInt(len));
      const out: string[] = [];
      for (let i = 0; i < str.length; i += n) out.push(str.slice(i, i + n));
      return PhpArray.from(out.length ? out : [""]);
    },
    chr: (code) => String.fromCharCode(phpInt(code) & 0xff),
    ord: (s) => {
      const str = phpStr(s);
      return str.length > 0 ? str.charCodeAt(0) : 0;
    },
    number_format: (num, dec = 0, decPt = ".", thouSep = ",") => {
      const n = Number(deref(num)) || 0;
      const d = Math.max(0, phpInt(dec));
      const parts = n.toFixed(d).split(".");
      parts[0] = parts[0].replace(/\B(?=(\d{3})+(?!\d))/g, phpStr(thouSep));
      return parts.length > 1 ? parts[0] + phpStr(decPt) + parts[1] : parts[0];
    },
    parse_str: phpMarkByRef((str, outRef?) => {
      const res = new PhpArray();
      const raw = phpStr(str).replace(/^\?/, "");
      if (raw) {
        for (const pair of raw.split("&")) {
          if (!pair) continue;
          const eq = pair.indexOf("=");
          const k = decodeURIComponent((eq >= 0 ? pair.slice(0, eq) : pair).replace(/\+/g, " "));
          const v = eq >= 0 ? decodeURIComponent(pair.slice(eq + 1).replace(/\+/g, " ")) : "";
          res.set(k, v);
        }
      }
      if (outRef && typeof outRef === "object" && "value" in outRef) outRef.value = res;
      return res;
    }, [1]),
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
    ucwords: (s, separators = " \t\r\n\f\v") => {
      const str = phpStr(s);
      const sep = phpStr(separators);
      if (!str) return "";
      let out = "";
      let capNext = true;
      for (let i = 0; i < str.length; i++) {
        const ch = str[i];
        if (sep.includes(ch)) {
          out += ch;
          capNext = true;
        } else if (capNext) {
          out += ch.toUpperCase();
          capNext = false;
        } else {
          out += ch;
        }
      }
      return out;
    },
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
    implode,
    join: implode,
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
    wordwrap: (s, width = 75, brk = "\n", cut = false) => {
      const str = phpStr(s);
      const w = Math.max(1, phpInt(width));
      const b = phpStr(brk);
      const doCut = phpBool(cut);
      return str.split("\n").map((line) => {
        if (line.length <= w) return line;
        const words = line.split(" ");
        const out: string[] = [];
        let cur = "";
        for (let word of words) {
          if (doCut && word.length > w) {
            if (cur) { out.push(cur); cur = ""; }
            while (word.length > w) { out.push(word.slice(0, w)); word = word.slice(w); }
          }
          if (!cur) cur = word;
          else if (cur.length + 1 + word.length <= w) cur += " " + word;
          else { out.push(cur); cur = word; }
        }
        if (cur) out.push(cur);
        return out.join(b);
      }).join("\n");
    },
    htmlspecialchars,
    htmlentities: htmlspecialchars,
    html_entity_decode: (s) =>
      phpStr(s)
        .replace(/&quot;/g, '"')
        .replace(/&#039;/g, "'")
        .replace(/&lt;/g, "<")
        .replace(/&gt;/g, ">")
        .replace(/&amp;/g, "&"),
    strip_tags: (s) => phpStr(s).replace(/<[^>]*>/g, ""),
    urlencode: (s) =>
      encodeURIComponent(phpStr(s))
        .replace(/[!'()*]/g, (c) => "%" + c.charCodeAt(0).toString(16).toUpperCase())
        .replace(/%20/g, "+"),
    rawurlencode: (s) =>
      encodeURIComponent(phpStr(s)).replace(/[!'()*]/g, (c) => "%" + c.charCodeAt(0).toString(16).toUpperCase()),
    urldecode: (s) => decodeURIComponent(phpStr(s).replace(/\+/g, " ")),
    rawurldecode: (s) => decodeURIComponent(phpStr(s)),
    base64_encode: (s) => {
      const str = phpStr(s);
      const Buf = (globalThis as any).Buffer;
      if (Buf && typeof Buf.from === "function") {
        let isLatin1 = true;
        for (let i = 0; i < str.length; i++) {
          if (str.charCodeAt(i) > 0xff) { isLatin1 = false; break; }
        }
        return Buf.from(str, isLatin1 ? "latin1" : "utf8").toString("base64");
      }
      for (let i = 0; i < str.length; i++) {
        if (str.charCodeAt(i) > 0xff) {
          const utf8 = unescape(encodeURIComponent(str));
          return btoa(utf8);
        }
      }
      return btoa(str);
    },
    base64_decode: (s) => {
      try {
        const cleaned = phpStr(s).replace(/\s+/g, "");
        const Buf = (globalThis as any).Buffer;
        if (Buf && typeof Buf.from === "function") {
          return Buf.from(cleaned, "base64").toString("latin1");
        }
        return atob(cleaned);
      } catch {
        return false;
      }
    },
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
  };
}
