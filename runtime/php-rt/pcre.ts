/**
 * @gopress/php-rt — PCRE Pattern Compiler (with bounded cache) & preg_* Built-ins
 */

import { PhpArray, isRef, deref } from "./array.ts";
import { phpInt, phpStr } from "./coercion.ts";

const pcreCache = new Map<string, { re: RegExp; flags: string }>();
const MAX_PCRE_CACHE = 512;

export function compilePcre(pattern: string, forceGlobal = false): { re: RegExp; flags: string } {
  const cacheKey = (forceGlobal ? "1:" : "0:") + pattern;
  const cached = pcreCache.get(cacheKey);
  if (cached) {
    cached.re.lastIndex = 0;
    return cached;
  }

  const compiled = compilePcreUncached(pattern, forceGlobal);
  if (pcreCache.size >= MAX_PCRE_CACHE) {
    const firstKey = pcreCache.keys().next().value;
    if (firstKey !== undefined) pcreCache.delete(firstKey);
  }
  pcreCache.set(cacheKey, compiled);
  return compiled;
}

function compilePcreUncached(pattern: string, forceGlobal: boolean): { re: RegExp; flags: string } {
  const emptyRe = forceGlobal ? /(?!)/g : /(?!)/;
  const emptyFlags = forceGlobal ? "g" : "";
  if (!pattern || pattern.length < 2) {
    return { re: emptyRe, flags: emptyFlags };
  }
  const delim = pattern[0];
  const closeMap: Record<string, string> = { "(": ")", "[": "]", "{": "}", "<": ">" };
  const closeDelim = closeMap[delim] || delim;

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

  if (delim !== "/" && !/[\\^$.*+?()[\]{}|]/.test(delim)) {
    body = body.split("\\" + delim).join(delim);
  }
  body = body.replace(/\(\?P<([A-Za-z_][A-Za-z0-9_]*)>/g, "(?<$1>");
  body = body.replace(/\\x\{([0-9a-fA-F]+)\}/g, (_m, hex) =>
    hex.length <= 4 ? "\\u" + hex.padStart(4, "0") : "\\u{" + hex + "}"
  );
  // Translate PCRE single-letter Unicode property escapes (\pC, \PC, \pL, \PL) to JS braced syntax (\p{C}, \P{C})
  body = body.replace(/\\([pP])([A-Za-z])(?![{A-Za-z])/g, "\\$1{$2}");
  if (rawFlags.includes("x")) {
    body = body.replace(/(^|[^\\])#[^\n]*/g, "$1").replace(/\s+/g, "");
  }
  body = body.replace(/\\A/g, "^").replace(/\\[zZ]/g, "$");

  let jsFlags = "";
  if (forceGlobal) jsFlags += "g";
  if (rawFlags.includes("i")) jsFlags += "i";
  if (rawFlags.includes("m")) jsFlags += "m";
  if (rawFlags.includes("s")) jsFlags += "s";
  if (rawFlags.includes("u") || /\\[pP]\{/.test(body)) jsFlags += "u";

  try {
    return { re: new RegExp(body, jsFlags), flags: jsFlags };
  } catch {
    try {
      return { re: new RegExp(body, jsFlags.replace("u", "")), flags: jsFlags.replace("u", "") };
    } catch {
      return { re: emptyRe, flags: emptyFlags };
    }
  }
}

export function buildPcreStdlib(callCallable: (cb: any, args: any[]) => any): Record<string, (...args: any[]) => any> {
  return {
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
      const safeRe = re.global ? re : new RegExp(re.source, re.flags + "g");
      const str = phpStr(subject);
      const all = Array.from(str.matchAll(safeRe));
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
      const pats = pat instanceof PhpArray ? pat.values() : [pat];
      const reps = rep instanceof PhpArray ? rep.values() : [rep];
      const runOne = (str: string): string => {
        let out = str;
        for (let i = 0; i < pats.length; i++) {
          const { re } = compilePcre(phpStr(pats[i]), true);
          const rStr = reps.length > 1 ? phpStr(reps[i] ?? "") : phpStr(reps[0] ?? "");
          const jsRep = rStr.replace(/\\(\d+)/g, "$$$1");
          out = out.replace(re, jsRep);
        }
        return out;
      };
      if (subject instanceof PhpArray) {
        const out = new PhpArray();
        for (const [k, v] of subject.entries()) out.set(k, runOne(phpStr(v)));
        return out;
      }
      return runOne(phpStr(subject));
    },
    preg_replace_callback: (pat, cb, subject) => {
      const { re } = compilePcre(phpStr(pat), true);
      return phpStr(subject).replace(re, (...args) => {
        const matchArr = new PhpArray();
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
  };
}
