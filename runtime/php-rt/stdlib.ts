/**
 * @gopress/php-rt — PHP Standard Library Orchestrator
 * Composes coercion, string, array, PCRE, and core type/math/date/path/hash built-ins.
 */

import { PhpArray, deref, normalizePhpKey } from "./array.ts";
import { phpBool, phpFloat, phpInt, phpNum, phpStr } from "./coercion.ts";
import { buildArrayStdlib } from "./arrays.ts";
import { buildCryptoStdlib } from "./crypto.ts";
import { buildPcreStdlib } from "./pcre.ts";
import { phpSerialize, phpUnserialize } from "./serialize.ts";
import { buildStringStdlib } from "./strings.ts";

export {
  phpAdd,
  phpArrayIsset,
  phpArrayUnset,
  phpBool,
  phpConcat,
  phpEmpty,
  phpEq,
  phpFloat,
  phpGet,
  phpInt,
  phpIsset,
  phpNum,
  phpPropGet,
  phpPropIsset,
  phpPropSet,
  phpPropEnsureArr,
  phpPropUnset,
  phpSet,
  phpSetPath,
  phpStr,
  phpVal,
} from "./coercion.ts";
export { compilePcre } from "./pcre.ts";
export { isSerialized, isSerializedString, phpSerialize, phpUnserialize } from "./serialize.ts";
export { constantTimeEquals, md5Bytes, sha1Bytes, sha256Bytes, sha384Bytes, sha512Bytes, hmacBytes } from "./crypto.ts";

export function buildPhpStdlib(
  callCallable: (cb: any, args: any[]) => any,
  onImpure?: (kind: "random" | "date", sample?: string) => void,
  resolveCallable?: (cb: any) => ((...args: any[]) => any) | null,
): Record<string, (...args: any[]) => any> {
  const isInt = (v: any) => typeof deref(v) === "number" && Number.isInteger(deref(v));
  const mtRand = (minV = 0, maxV = 2147483647) => {
    const lo = phpInt(minV);
    const hi = phpInt(maxV);
    const val = lo + Math.floor(Math.random() * (hi - lo + 1));
    if (onImpure) {
      // High-entropy ranges (>= 100k, e.g. internal IDs) use value-taint tracking;
      // small ranges (e.g. random choice pickers) stay strictly fail-closed!
      if (hi - lo >= 100000) onImpure("date", String(val));
      else onImpure("random");
    }
    return val;
  };

  return {
    ...buildStringStdlib(),
    ...buildArrayStdlib(callCallable, resolveCallable),
    ...buildPcreStdlib(callCallable),
    ...buildCryptoStdlib(),
    serialize: (v) => phpSerialize(v),
    unserialize: (s, opts?) => {
      let allowedClasses: boolean | string[] | undefined;
      if (opts instanceof PhpArray && opts.has("allowed_classes")) {
        const ac = opts.get("allowed_classes");
        allowedClasses = ac instanceof PhpArray ? ac.values().map(phpStr) : phpBool(ac);
      }
      const res = phpUnserialize(phpStr(s), { allowedClasses });
      return res.ok ? res.value : false;
    },

    // Types, JSON, Math, Date, Path & Hashing
    is_string: (v) => typeof deref(v) === "string",
    is_int: isInt,
    is_integer: isInt,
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
    is_callable: (v) => {
      const d = deref(v);
      return (
        typeof d === "function" ||
        typeof d === "string" ||
        d instanceof PhpArray ||
        (d !== null && typeof d === "object" && (typeof d.__m___invoke === "function" || typeof d.__invoke === "function"))
      );
    },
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
    json_encode: (v) => {
      const prep = (val: any, depth = 0): any => {
        if (depth > 32) return null;
        const d = deref(val);
        if (d === null || d === undefined || typeof d !== "object") return d;
        if (typeof d.__m_jsonSerialize === "function") return prep(d.__m_jsonSerialize(), depth + 1);
        if (typeof d.jsonSerialize === "function") return prep(d.jsonSerialize(), depth + 1);
        if (d instanceof PhpArray) {
          if (d._obj !== null) {
            if (d._len === 0) return [];
            const src = d._obj;
            const obj: Record<string, any> = {};
            const ks = Object.keys(src);
            for (let i = 0; i < ks.length; i++) {
              const k = ks[i];
              obj[k] = prep(src[k], depth + 1);
            }
            return obj;
          }
          if (d.length === 0) return [];
          if (d.isList()) {
            const arr: any[] = [];
            d.forEach((item) => arr.push(prep(item, depth + 1)));
            return arr;
          }
          const obj: Record<string, any> = {};
          d.forEach((item, k) => { obj[String(k)] = prep(item, depth + 1); });
          return obj;
        }
        if (Array.isArray(d)) {
          const arr: any[] = [];
          for (let i = 0; i < d.length; i++) arr.push(prep(d[i], depth + 1));
          return arr;
        }
        const obj: Record<string, any> = {};
        const keys = Object.keys(d);
        for (let i = 0; i < keys.length; i++) {
          const k = keys[i];
          if (!k.startsWith("__php_")) obj[k] = prep(d[k], depth + 1);
        }
        return obj;
      };
      return JSON.stringify(prep(v));
    },
    json_decode: (s, assoc = false) => {
      try {
        const parsed = JSON.parse(phpStr(s));
        const asAssoc = phpBool(assoc);
        const deepWrap = (val: any): any => {
          if (val === null || val === undefined || typeof val !== "object") return val;
          if (Array.isArray(val)) {
            const out = new PhpArray();
            for (let i = 0; i < val.length; i++) out.pushFresh(deepWrap(val[i]));
            return out;
          }
          if (asAssoc) {
            const out = new PhpArray();
            const keys = Object.keys(val);
            for (let i = 0; i < keys.length; i++) {
              const k = keys[i];
              out.setFresh(normalizePhpKey(k), deepWrap(val[k]));
            }
            return out;
          }
          const obj: Record<string, any> = {};
          const keys = Object.keys(val);
          for (let i = 0; i < keys.length; i++) {
            const k = keys[i];
            obj[k] = deepWrap(val[k]);
          }
          return obj;
        };
        return deepWrap(parsed);
      } catch {
        return null;
      }
    },
    time: () => Math.floor(Date.now() / 1000),
    hrtime: (asNumber = false) => {
      const ms = Date.now();
      if (asNumber) return ms * 1_000_000;
      const sec = Math.floor(ms / 1000);
      const ns = (ms % 1000) * 1_000_000;
      return PhpArray.from([sec, ns]);
    },
    microtime: (asFloat = false) => {
      const now = Date.now() / 1000;
      if (asFloat) return now;
      const sec = Math.floor(now);
      return `${(now - sec).toFixed(8)} ${sec}`;
    },
    date: (fmt, ts?) => {
      const f = phpStr(fmt);
      const out = formatPhpDate(f, ts !== undefined ? new Date(phpInt(ts) * 1000) : new Date());
      if (ts === undefined && onImpure && /[HGhgisuvcrU]/.test(f)) onImpure("date", out);
      return out;
    },
    gmdate: (fmt, ts?) => {
      const f = phpStr(fmt);
      const out = formatPhpDate(f, ts !== undefined ? new Date(phpInt(ts) * 1000) : new Date(), true);
      if (ts === undefined && onImpure && /[HGhgisuvcrU]/.test(f)) onImpure("date", out);
      return out;
    },
    strtotime: (s, baseTs?) => {
      const raw = phpStr(s).trim();
      if (!raw) return false;
      const baseMs = baseTs !== undefined && baseTs !== null ? phpInt(baseTs) * 1000 : Date.now();
      const low = raw.toLowerCase();
      if (low === "now") return Math.floor(baseMs / 1000);
      if (low === "today") {
        const d = new Date(baseMs);
        d.setHours(0, 0, 0, 0);
        return Math.floor(d.getTime() / 1000);
      }
      if (low === "tomorrow") {
        const d = new Date(baseMs);
        d.setHours(0, 0, 0, 0);
        d.setDate(d.getDate() + 1);
        return Math.floor(d.getTime() / 1000);
      }
      if (low === "yesterday") {
        const d = new Date(baseMs);
        d.setHours(0, 0, 0, 0);
        d.setDate(d.getDate() - 1);
        return Math.floor(d.getTime() / 1000);
      }
      const rel = /^([+-]?\d+)\s*(second|seconds|sec|secs|minute|minutes|min|mins|hour|hours|hr|hrs|day|days|week|weeks|month|months|year|years)(?:\s+(ago))?$/i.exec(low);
      if (rel) {
        let n = parseInt(rel[1], 10);
        if (rel[3]) n = -n;
        const u = rel[2];
        const d = new Date(baseMs);
        if (u.startsWith("sec")) return Math.floor(baseMs / 1000) + n;
        if (u.startsWith("min")) return Math.floor(baseMs / 1000) + n * 60;
        if (u.startsWith("h")) return Math.floor(baseMs / 1000) + n * 3600;
        if (u.startsWith("d")) return Math.floor(baseMs / 1000) + n * 86400;
        if (u.startsWith("w")) return Math.floor(baseMs / 1000) + n * 7 * 86400;
        if (u.startsWith("mon")) {
          d.setMonth(d.getMonth() + n);
          return Math.floor(d.getTime() / 1000);
        }
        if (u.startsWith("y")) {
          d.setFullYear(d.getFullYear() + n);
          return Math.floor(d.getTime() / 1000);
        }
      }
      const ms = Date.parse(raw);
      return Number.isNaN(ms) ? false : Math.floor(ms / 1000);
    },
    abs: (n) => Math.abs(phpNum(n)),
    ceil: (n) => Math.ceil(phpNum(n)),
    floor: (n) => Math.floor(phpNum(n)),
    pow: (base, exp) => Math.pow(phpNum(base), phpNum(exp)),
    sqrt: (n) => Math.sqrt(phpNum(n)),
    log: (n, base?) => (base !== undefined ? Math.log(phpNum(n)) / Math.log(phpNum(base)) : Math.log(phpNum(n))),
    log10: (n) => Math.log10(phpNum(n)),
    exp: (n) => Math.exp(phpNum(n)),
    fmod: (x, y) => phpNum(x) % phpNum(y),
    intdiv: (x, y) => Math.trunc(phpInt(x) / (phpInt(y) || 1)),
    sin: (n) => Math.sin(phpNum(n)),
    cos: (n) => Math.cos(phpNum(n)),
    tan: (n) => Math.tan(phpNum(n)),
    pi: () => Math.PI,
    is_nan: (n) => Number.isNaN(Number(deref(n))),
    is_finite: (n) => Number.isFinite(Number(deref(n))),
    is_infinite: (n) => !Number.isFinite(Number(deref(n))) && !Number.isNaN(Number(deref(n))),
    hexdec: (s) => parseInt(phpStr(s).replace(/^0x/i, ""), 16) || 0,
    dechex: (n) => (phpInt(n) >>> 0).toString(16),
    bindec: (s) => parseInt(phpStr(s), 2) || 0,
    decbin: (n) => (phpInt(n) >>> 0).toString(2),
    octdec: (s) => parseInt(phpStr(s), 8) || 0,
    decoct: (n) => (phpInt(n) >>> 0).toString(8),
    base_convert: (num, fromBase, toBase) => {
      const n = parseInt(phpStr(num), phpInt(fromBase));
      return Number.isNaN(n) ? "0" : n.toString(phpInt(toBase));
    },
    round: (n, prec = 0) => {
      const f = Math.pow(10, phpInt(prec));
      return Math.round(phpNum(n) * f) / f;
    },
    min: (...args) => Math.min(...args.flatMap((a) => (a instanceof PhpArray ? a.values() : [a])).map(phpNum)),
    max: (...args) => Math.max(...args.flatMap((a) => (a instanceof PhpArray ? a.values() : [a])).map(phpNum)),
    mt_rand: mtRand,
    rand: mtRand,
    dirname: (p, levels = 1) => {
      let norm = phpStr(p).replace(/\\/g, "/");
      const n = Math.max(1, phpInt(levels));
      for (let i = 0; i < n; i++) {
        norm = norm.replace(/\/+$/, "");
        if (norm === "") return "/";
        const idx = norm.lastIndexOf("/");
        if (idx < 0) return ".";
        if (idx === 0) return "/";
        norm = norm.slice(0, idx);
      }
      return norm;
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
    pathinfo: (p, flags?) => {
      const norm = phpStr(p).replace(/\\/g, "/");
      const slash = norm.lastIndexOf("/");
      const dirname = slash >= 0 ? (slash === 0 ? "/" : norm.slice(0, slash)) : ".";
      const basename = slash >= 0 ? norm.slice(slash + 1) : norm;
      const dot = basename.lastIndexOf(".");
      const extension = dot > 0 ? basename.slice(dot + 1) : "";
      const filename = dot > 0 ? basename.slice(0, dot) : basename;
      if (flags !== undefined) {
        const f = phpInt(flags);
        if (f === 1) return dirname;
        if (f === 2) return basename;
        if (f === 4) return extension;
        if (f === 8) return filename;
      }
      return new PhpArray([["dirname", dirname], ["basename", basename], ["extension", extension], ["filename", filename]]);
    },
    realpath: (p) => phpStr(p).replace(/\\/g, "/"),
    filter_var: (val, filter = 0) => {
      const s = phpStr(val).trim();
      const f = phpInt(filter);
      if (f === 273) {
        try { new URL(s); return s; } catch { return false; }
      }
      if (f === 274) return /^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(s) ? s : false;
      if (f === 275) return /^(\d{1,3}\.){3}\d{1,3}$/.test(s) || s.includes(":") ? s : false;
      return val;
    },
    ctype_digit: (s) => /^\d+$/.test(phpStr(s)),
    ctype_alpha: (s) => /^[A-Za-z]+$/.test(phpStr(s)),
    ctype_alnum: (s) => /^[A-Za-z0-9]+$/.test(phpStr(s)),
    ctype_xdigit: (s) => /^[0-9A-Fa-f]+$/.test(phpStr(s)),
    json_last_error: () => 0,
    json_last_error_msg: () => "No error",
    uniqid: (prefix = "", moreEntropy = false) => {
      const now = Date.now();
      const sec = Math.floor(now / 1000).toString(16).padStart(8, "0");
      const usec = Math.floor(((now % 1000) * 1000 + Math.random() * 999) % 1000000).toString(16).padStart(5, "0");
      const pfx = phpStr(prefix);
      let id = pfx + sec + usec;
      const entropy = phpBool(moreEntropy);
      if (entropy) {
        id += "." + Math.floor(Math.random() * 100000000).toString().padStart(8, "0");
      }
      // Prefixed uniqid($prefix, false) is WordPress's standard DOM element ID helper (e.g. uniqid('quantity_'),
      // uniqid('search-form-')); only flag unprefixed or high-entropy uniqid calls as non-deterministic tokens.
      if (onImpure && (entropy || pfx === "")) onImpure("date", id);
      return id;
    },
  };
}

export function formatPhpDate(fmt: string, d: Date, utc = false): string {
  const pad = (n: number, len = 2) => String(Math.abs(n)).padStart(len, "0");
  const Y = utc ? d.getUTCFullYear() : d.getFullYear();
  const M = (utc ? d.getUTCMonth() : d.getMonth()) + 1;
  const D = utc ? d.getUTCDate() : d.getDate();
  const W = utc ? d.getUTCDay() : d.getDay();
  const H = utc ? d.getUTCHours() : d.getHours();
  const I = utc ? d.getUTCMinutes() : d.getMinutes();
  const S = utc ? d.getUTCSeconds() : d.getSeconds();
  const MS = utc ? d.getUTCMilliseconds() : d.getMilliseconds();
  const tzOffsetMin = utc ? 0 : -d.getTimezoneOffset();
  const tzSign = tzOffsetMin >= 0 ? "+" : "-";
  const tzH = pad(Math.floor(Math.abs(tzOffsetMin) / 60));
  const tzM = pad(Math.abs(tzOffsetMin) % 60);
  const months = ["January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"];
  const days = ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"];
  const h12 = H % 12 || 12;
  const isLeap = (Y % 4 === 0 && Y % 100 !== 0) || Y % 400 === 0;
  const daysInMonth = new Date(Date.UTC(Y, M, 0)).getUTCDate();
  let out = "";
  for (let i = 0; i < fmt.length; i++) {
    const ch = fmt[i];
    if (ch === "\\" && i + 1 < fmt.length) {
      out += fmt[++i];
      continue;
    }
    switch (ch) {
      case "Y": out += String(Y).padStart(4, "0"); break;
      case "y": out += pad(Y % 100); break;
      case "m": out += pad(M); break;
      case "n": out += String(M); break;
      case "F": out += months[M - 1]; break;
      case "M": out += months[M - 1].slice(0, 3); break;
      case "t": out += String(daysInMonth); break;
      case "L": out += isLeap ? "1" : "0"; break;
      case "d": out += pad(D); break;
      case "j": out += String(D); break;
      case "D": out += days[W].slice(0, 3); break;
      case "l": out += days[W]; break;
      case "w": out += String(W); break;
      case "N": out += String(W === 0 ? 7 : W); break;
      case "H": out += pad(H); break;
      case "G": out += String(H); break;
      case "h": out += pad(h12); break;
      case "g": out += String(h12); break;
      case "i": out += pad(I); break;
      case "s": out += pad(S); break;
      case "v": out += pad(MS, 3); break;
      case "u": out += pad(MS * 1000, 6); break;
      case "a": out += H < 12 ? "am" : "pm"; break;
      case "A": out += H < 12 ? "AM" : "PM"; break;
      case "U": out += String(Math.floor(d.getTime() / 1000)); break;
      case "O": out += `${tzSign}${tzH}${tzM}`; break;
      case "P": out += `${tzSign}${tzH}:${tzM}`; break;
      case "p": out += tzOffsetMin === 0 ? "Z" : `${tzSign}${tzH}:${tzM}`; break;
      case "Z": out += String(tzOffsetMin * 60); break;
      case "T": case "e": out += utc ? "UTC" : "UTC"; break;
      case "c": out += `${String(Y).padStart(4, "0")}-${pad(M)}-${pad(D)}T${pad(H)}:${pad(I)}:${pad(S)}${tzSign}${tzH}:${tzM}`; break;
      case "r": out += `${days[W].slice(0, 3)}, ${pad(D)} ${months[M - 1].slice(0, 3)} ${String(Y).padStart(4, "0")} ${pad(H)}:${pad(I)}:${pad(S)} ${tzSign}${tzH}${tzM}`; break;
      default: out += ch;
    }
  }
  return out;
}
