/**
 * @gopress/php-rt — General PHP Array Built-ins
 */

import { PhpArray, normalizePhpKey, deref } from "./array.ts";
import { phpBool, phpEq, phpInt, phpStr } from "./coercion.ts";

export function buildArrayStdlib(callCallable: (cb: any, args: any[]) => any): Record<string, (...args: any[]) => any> {
  const count = (v: any) => {
    v = deref(v);
    if (v instanceof PhpArray) return v.length;
    if (Array.isArray(v)) return v.length;
    return v ? 1 : 0;
  };

  return {
    is_array: (v) => deref(v) instanceof PhpArray || Array.isArray(deref(v)),
    count,
    sizeof: count,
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
        if (!cb) keep = phpBool(v);
        else if (m === 2) keep = phpBool(callCallable(cb, [k]));
        else if (m === 1) keep = phpBool(callCallable(cb, [v, k]));
        else keep = phpBool(callCallable(cb, [v]));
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
  };
}
