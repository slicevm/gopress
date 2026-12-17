/**
 * @gopress/php-rt — General PHP Array Built-ins
 */

import { PhpArray, normalizePhpKey, deref, phpListDirect, phpObj } from "./array.ts";
import { phpBool, phpEq, phpInt, phpStr } from "./coercion.ts";
import { jsProfOn, profCount } from "./prof.ts";

export function buildArrayStdlib(
  callCallable: (cb: any, args: any[]) => any,
  resolveCallable?: (cb: any) => ((...args: any[]) => any) | null,
): Record<string, (...args: any[]) => any> {
  const toFn = (cb: any): ((...args: any[]) => any) | null => {
    if (!cb) return null;
    if (typeof cb === "function") return cb;
    if (resolveCallable) {
      const r = resolveCallable(cb);
      if (r) return r;
    }
    return (...args: any[]) => callCallable(cb, args);
  };
  const count = (v: any) => {
    v = deref(v);
    if (v instanceof PhpArray) return v.length;
    if (Array.isArray(v)) return v.length;
    if (v && typeof v === "object") {
      if (typeof v.__m_count === "function") return Number(v.__m_count()) || 0;
      if (typeof v.count === "function") return Number(v.count()) || 0;
    }
    return v === null || v === undefined ? 0 : 1;
  };

  return {
    is_array: (v) => deref(v) instanceof PhpArray || Array.isArray(deref(v)),
    is_countable: (v) => {
      const d = deref(v);
      return (
        d instanceof PhpArray ||
        Array.isArray(d) ||
        Boolean(d && typeof d === "object" && (typeof d.__m_count === "function" || typeof d.count === "function"))
      );
    },
    is_iterable: (v) => {
      const d = deref(v);
      return (
        d instanceof PhpArray ||
        Array.isArray(d) ||
        Boolean(
          d &&
            typeof d === "object" &&
            (d.__isPhpGenerator ||
              typeof d[Symbol.iterator] === "function" ||
              typeof d.__m_rewind === "function" ||
              typeof d.__m_getiterator === "function"),
        )
      );
    },
    count,
    sizeof: count,
    in_array: (needle, hay, strict = false) => {
      const d = deref(hay);
      const arr = d instanceof PhpArray ? d : PhpArray.from(d);
      const nd = deref(needle);
      for (const v of arr.rawValues()) {
        if (strict ? v === nd : phpEq(v, nd)) return true;
      }
      return false;
    },
    array_search: (needle, hay, strict = false) => {
      const d = deref(hay);
      const arr = d instanceof PhpArray ? d : PhpArray.from(d);
      const nd = deref(needle);
      for (const [k, v] of arr.rawEntries()) {
        if (strict ? v === nd : phpEq(v, nd)) return k;
      }
      return false;
    },
    array_key_exists: (k, arr) => {
      const d = deref(arr);
      if (d instanceof PhpArray) return d.has(k);
      return PhpArray.from(d).has(k);
    },
    array_keys: (arr, ...rest) => {
      const d = deref(arr);
      const a = d instanceof PhpArray ? d : PhpArray.from(d);
      if (rest.length === 0) {
        return phpListDirect(a.keys(), false);
      }
      const needle = deref(rest[0]);
      const isStrict = rest.length >= 2 ? phpBool(rest[1]) : false;
      const out: any[] = [];
      if (a._list !== null) {
        const l = a._list;
        for (let i = 0; i < l.length; i++) {
          const dv = deref(l[i]);
          if (isStrict ? dv === needle : phpEq(dv, needle)) out.push(i);
        }
      } else if (a._obj !== null) {
        const o = a._obj;
        for (const k in o) {
          const dv = deref(o[k]);
          if (isStrict ? dv === needle : phpEq(dv, needle)) out.push(k);
        }
      } else {
        a.forEach((v, k) => {
          const dv = deref(v);
          if (isStrict ? dv === needle : phpEq(dv, needle)) out.push(k);
        });
      }
      return phpListDirect(out, false);
    },
    array_values: (arr) => {
      const d = deref(arr);
      const a = d instanceof PhpArray ? d : PhpArray.from(d);
      return phpListDirect(a.values(), a._hasChildArr);
    },
    array_merge: (...arrs) => {
      if (jsProfOn) profCount("arr.array_merge");
      const n = arrs.length;
      if (n === 0) return new PhpArray();
      // Ultra-fast 2-arg paths (packed _list concat & null-proto _obj spread, preserving _hasChildArr!):
      if (n === 2) {
        const a = deref(arrs[0]);
        const b = deref(arrs[1]);
        if (a instanceof PhpArray && b instanceof PhpArray) {
          if (a.length === 0) {
            if (b._list !== null) return phpListDirect(b._list.slice(), b._hasChildArr);
            if (b._obj !== null) return phpObj({ __proto__: null, ...b._obj }, b._len, b._hasChildArr);
            return b.clone();
          }
          if (b.length === 0) {
            if (a._list !== null) return phpListDirect(a._list.slice(), a._hasChildArr);
            if (a._obj !== null) return phpObj({ __proto__: null, ...a._obj }, a._len, a._hasChildArr);
            return a.clone();
          }
          if (a._obj !== null && b._obj !== null) {
            return phpObj({ __proto__: null, ...a._obj, ...b._obj }, undefined, a._hasChildArr || b._hasChildArr);
          }
          if (a._list !== null && b._list !== null) {
            return phpListDirect(a._list.concat(b._list), a._hasChildArr || b._hasChildArr);
          }
        }
      }
      let allObj = true;
      let allList = true;
      let anyChild = false;
      const resolved: PhpArray[] = [];
      for (let i = 0; i < n; i++) {
        const d = deref(arrs[i]);
        const a = d instanceof PhpArray ? d : PhpArray.from(d);
        if (a.length === 0) continue;
        if (a._obj === null) allObj = false;
        if (a._list === null) allList = false;
        if (a._hasChildArr) anyChild = true;
        resolved.push(a);
      }
      if (resolved.length === 0) return new PhpArray();
      if (allObj) {
        const merged: Record<string, any> = Object.create(null);
        for (let i = 0; i < resolved.length; i++) {
          Object.assign(merged, resolved[i]._obj);
        }
        return phpObj(merged, undefined, anyChild);
      }
      if (allList) {
        const outList: any[] = [];
        for (let i = 0; i < resolved.length; i++) {
          const l = resolved[i]._list!;
          for (let j = 0; j < l.length; j++) outList.push(l[j]);
        }
        return phpListDirect(outList, anyChild);
      }
      const out = new PhpArray();
      for (let i = 0; i < resolved.length; i++) {
        const r = resolved[i];
        if (r._list !== null) {
          const l = r._list;
          for (let j = 0; j < l.length; j++) out.pushFresh(l[j]);
        } else if (r._obj !== null) {
          const o = r._obj;
          for (const k in o) out.setFresh(k, o[k]);
        } else {
          r.forEach((v, k) => {
            if (typeof k === "number") out.pushFresh(v);
            else out.setFresh(k, v);
          });
        }
      }
      return out;
    },
    array_merge_obj: (first, plainObj) => {
      const a = deref(first);
      if (a instanceof PhpArray) {
        if (a.length === 0) return phpObj(plainObj);
        if (a._obj !== null) {
          return phpObj({ __proto__: null, ...a._obj, ...plainObj });
        }
        const out = a.clone();
        const ks = Object.keys(plainObj);
        for (let i = 0; i < ks.length; i++) {
          const k = ks[i];
          out.setFresh(k, plainObj[k]);
        }
        return out;
      }
      const arrA = PhpArray.from(a);
      if (arrA._obj !== null) {
        return phpObj({ __proto__: null, ...arrA._obj, ...plainObj });
      }
      const ks = Object.keys(plainObj);
      for (let i = 0; i < ks.length; i++) {
        const k = ks[i];
        arrA.setFresh(k, plainObj[k]);
      }
      return arrA;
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
      const d = deref(arr);
      const a = d instanceof PhpArray ? d : PhpArray.from(d);
      const fn = toFn(cb);
      if (a._list !== null) {
        const l = a._list;
        const n = l.length;
        const out = new Array(n);
        for (let i = 0; i < n; i++) out[i] = fn ? fn(l[i]) : l[i];
        return phpListDirect(out);
      }
      if (a._obj !== null) {
        const src = a._obj;
        const dst: Record<string, any> = Object.create(null);
        let hasChild = false;
        for (const k in src) {
          const r = fn ? fn(src[k]) : src[k];
          if (r instanceof PhpArray) hasChild = true;
          dst[k] = r;
        }
        return phpObj(dst, a._len, hasChild);
      }
      const out = new PhpArray();
      for (const [k, v] of a.entries()) {
        out.setFresh(k, fn ? fn(v) : v);
      }
      return out;
    },
    array_filter: (arr, cb?, mode = 0) => {
      const d = deref(arr);
      const a = d instanceof PhpArray ? d : PhpArray.from(d);
      const fn = toFn(cb);
      const m = phpInt(mode);
      if (a._obj !== null) {
        const src = a._obj;
        const dst: Record<string, any> = Object.create(null);
        let len = 0;
        let hasChild = false;
        for (const k in src) {
          const v = src[k];
          let keep: boolean;
          if (!fn) keep = phpBool(v);
          else if (m === 2) keep = phpBool(fn(k));
          else if (m === 1) keep = phpBool(fn(v, k));
          else keep = phpBool(fn(v));
          if (keep) {
            dst[k] = v;
            len++;
            if (v instanceof PhpArray) hasChild = true;
          }
        }
        return phpObj(dst, len, hasChild);
      }
      const out = new PhpArray();
      if (a._list !== null) {
        const l = a._list;
        for (let i = 0; i < l.length; i++) {
          const v = l[i];
          let keep: boolean;
          if (!fn) keep = phpBool(v);
          else if (m === 2) keep = phpBool(fn(i));
          else if (m === 1) keep = phpBool(fn(v, i));
          else keep = phpBool(fn(v));
          if (keep) out.setFresh(i, v);
        }
        return out;
      }
      for (const [k, v] of a.entries()) {
        let keep: boolean;
        if (!fn) keep = phpBool(v);
        else if (m === 2) keep = phpBool(fn(k));
        else if (m === 1) keep = phpBool(fn(v, k));
        else keep = phpBool(fn(v));
        if (keep) out.setFresh(k, v);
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
      const arr = deref(arrRef);
      if (!(arr instanceof PhpArray)) return false;
      arr._cursor = 0;
      const entries = arr.entries();
      return entries.length > 0 ? entries[0][1] : false;
    },
    end: (arrRef) => {
      const arr = deref(arrRef);
      if (!(arr instanceof PhpArray)) return false;
      const entries = arr.entries();
      if (entries.length === 0) {
        arr._cursor = 0;
        return false;
      }
      arr._cursor = entries.length - 1;
      return entries[arr._cursor][1];
    },
    current: (arrRef) => {
      const arr = deref(arrRef);
      if (!(arr instanceof PhpArray)) return false;
      const entries = arr.entries();
      if (arr._cursor < 0 || arr._cursor >= entries.length) return false;
      return entries[arr._cursor][1];
    },
    pos: (arrRef) => {
      const arr = deref(arrRef);
      if (!(arr instanceof PhpArray)) return false;
      const entries = arr.entries();
      if (arr._cursor < 0 || arr._cursor >= entries.length) return false;
      return entries[arr._cursor][1];
    },
    key: (arrRef) => {
      const arr = deref(arrRef);
      if (!(arr instanceof PhpArray)) return null;
      const entries = arr.entries();
      if (arr._cursor < 0 || arr._cursor >= entries.length) return null;
      return entries[arr._cursor][0];
    },
    next: (arrRef) => {
      const arr = deref(arrRef);
      if (!(arr instanceof PhpArray)) return false;
      const entries = arr.entries();
      arr._cursor++;
      if (arr._cursor < 0 || arr._cursor >= entries.length) {
        arr._cursor = entries.length;
        return false;
      }
      return entries[arr._cursor][1];
    },
    prev: (arrRef) => {
      const arr = deref(arrRef);
      if (!(arr instanceof PhpArray)) return false;
      const entries = arr.entries();
      arr._cursor--;
      if (arr._cursor < 0 || arr._cursor >= entries.length) {
        arr._cursor = -1;
        return false;
      }
      return entries[arr._cursor][1];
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
    krsort: (arrRef) => {
      const arr = deref(arrRef);
      if (!(arr instanceof PhpArray)) return false;
      const entries = arr.entries().sort((a, b) => (String(a[0]) > String(b[0]) ? -1 : 1));
      for (const k of arr.keys()) arr.unset(k);
      for (const [k, v] of entries) arr.set(k, v);
      return true;
    },
    asort: (arrRef) => {
      const arr = deref(arrRef);
      if (!(arr instanceof PhpArray)) return false;
      const entries = arr.entries().sort((a, b) => (phpStr(a[1]) < phpStr(b[1]) ? -1 : phpStr(a[1]) > phpStr(b[1]) ? 1 : 0));
      for (const k of arr.keys()) arr.unset(k);
      for (const [k, v] of entries) arr.set(k, v);
      return true;
    },
    arsort: (arrRef) => {
      const arr = deref(arrRef);
      if (!(arr instanceof PhpArray)) return false;
      const entries = arr.entries().sort((a, b) => (phpStr(a[1]) > phpStr(b[1]) ? -1 : phpStr(a[1]) < phpStr(b[1]) ? 1 : 0));
      for (const k of arr.keys()) arr.unset(k);
      for (const [k, v] of entries) arr.set(k, v);
      return true;
    },
    rsort: (arrRef) => {
      const arr = deref(arrRef);
      if (!(arr instanceof PhpArray)) return false;
      const vals = arr.values().sort((a, b) => (phpStr(a) > phpStr(b) ? -1 : phpStr(a) < phpStr(b) ? 1 : 0));
      for (const k of arr.keys()) arr.unset(k);
      for (const v of vals) arr.push(v);
      return true;
    },
    usort: (arrRef, cb) => {
      const arr = deref(arrRef);
      if (!(arr instanceof PhpArray)) return false;
      const vals = arr.values();
      if (vals.length > 1) {
        const fn = toFn(cb);
        if (fn) vals.sort((a, b) => phpInt(fn(a, b)));
      }
      arr.replaceWithList(vals);
      return true;
    },
    uasort: (arrRef, cb) => {
      const arr = deref(arrRef);
      if (!(arr instanceof PhpArray)) return false;
      const entries = arr.entries();
      if (entries.length > 1) {
        const fn = toFn(cb);
        if (fn) entries.sort((a, b) => phpInt(fn(a[1], b[1])));
      }
      arr.clear();
      for (let i = 0; i < entries.length; i++) arr.set(entries[i][0], entries[i][1]);
      return true;
    },
    uksort: (arrRef, cb) => {
      const arr = deref(arrRef);
      if (!(arr instanceof PhpArray)) return false;
      const entries = arr.entries();
      if (entries.length > 1) {
        const fn = toFn(cb);
        if (fn) entries.sort((a, b) => phpInt(fn(a[0], b[0])));
      }
      arr.clear();
      for (let i = 0; i < entries.length; i++) arr.set(entries[i][0], entries[i][1]);
      return true;
    },
    array_replace: (...arrs) => {
      const n = arrs.length;
      if (n === 2) {
        const a = deref(arrs[0]);
        const b = deref(arrs[1]);
        if (a instanceof PhpArray && b instanceof PhpArray && a._obj !== null && b._obj !== null) {
          return phpObj({ __proto__: null, ...a._obj, ...b._obj }, undefined, a._hasChildArr || b._hasChildArr);
        }
      }
      const out = new PhpArray();
      for (let i = 0; i < n; i++) {
        const d = deref(arrs[i]);
        const a = d instanceof PhpArray ? d : PhpArray.from(d);
        if (a._list !== null) {
          const l = a._list;
          for (let j = 0; j < l.length; j++) out.setFresh(j, l[j]);
        } else if (a._obj !== null) {
          const o = a._obj;
          for (const k in o) out.setFresh(k, o[k]);
        } else {
          a.forEach((v, k) => out.setFresh(k, v));
        }
      }
      return out;
    },
    array_replace_recursive: (...arrs) => {
      if (arrs.length === 0) return new PhpArray();
      const mergeRec = (base: PhpArray, next: PhpArray): PhpArray => {
        const out = new PhpArray();
        base.forEach((v, k) => out.setFresh(k, v instanceof PhpArray ? v.clone() : v));
        next.forEach((v, k) => {
          const cur = out.getRaw(k);
          if (cur instanceof PhpArray && v instanceof PhpArray) out.setFresh(k, mergeRec(cur, v));
          else out.setFresh(k, v instanceof PhpArray ? v.clone() : v);
        });
        return out;
      };
      const first = deref(arrs[0]);
      let acc = first instanceof PhpArray ? first.clone() : PhpArray.from(first);
      for (let i = 1; i < arrs.length; i++) {
        const d = deref(arrs[i]);
        acc = mergeRec(acc, d instanceof PhpArray ? d : PhpArray.from(d));
      }
      return acc;
    },
    array_merge_recursive: (...arrs) => {
      if (arrs.length === 0) return new PhpArray();
      const mergeRec = (a: PhpArray, b: PhpArray): PhpArray => {
        const out = new PhpArray();
        a.forEach((v, k) => out.setFresh(k, v instanceof PhpArray ? v.clone() : v));
        b.forEach((v, k) => {
          if (typeof k === "number") {
            out.pushFresh(v instanceof PhpArray ? v.clone() : v);
          } else if (out.hasRaw(k)) {
            const cur = out.getRaw(k);
            const curArr = cur instanceof PhpArray ? cur : PhpArray.from([cur]);
            const vArr = v instanceof PhpArray ? v : PhpArray.from([v]);
            out.setFresh(k, mergeRec(curArr, vArr));
          } else {
            out.setFresh(k, v instanceof PhpArray ? v.clone() : v);
          }
        });
        return out;
      };
      const first = deref(arrs[0]);
      let acc = first instanceof PhpArray ? first.clone() : PhpArray.from(first);
      for (let i = 1; i < arrs.length; i++) {
        const d = deref(arrs[i]);
        acc = mergeRec(acc, d instanceof PhpArray ? d : PhpArray.from(d));
      }
      return acc;
    },
    array_reduce: (arr, cb, init = null) => {
      const d = deref(arr);
      const a = d instanceof PhpArray ? d : PhpArray.from(d);
      const fn = toFn(cb);
      let acc = init;
      if (!fn) return acc;
      if (a._list !== null) {
        const l = a._list;
        for (let i = 0; i < l.length; i++) acc = fn(acc, l[i]);
        return acc;
      }
      if (a._obj !== null) {
        const o = a._obj;
        for (const k in o) acc = fn(acc, o[k]);
        return acc;
      }
      for (const v of a.rawValues()) acc = fn(acc, v);
      return acc;
    },
    array_walk: (arrRef, cb, userData?) => {
      const arr = deref(arrRef);
      if (!(arr instanceof PhpArray)) return false;
      const fn = toFn(cb);
      if (!fn) return true;
      const hasExtra = userData !== undefined;
      if (arr._list !== null) {
        const l = arr._list;
        for (let i = 0; i < l.length; i++) {
          if (hasExtra) fn(l[i], i, userData);
          else fn(l[i], i);
        }
        return true;
      }
      if (arr._obj !== null) {
        const o = arr._obj;
        for (const k in o) {
          if (hasExtra) fn(o[k], k, userData);
          else fn(o[k], k);
        }
        return true;
      }
      for (const [k, v] of arr.entries()) {
        if (hasExtra) fn(v, k, userData);
        else fn(v, k);
      }
      return true;
    },
    array_key_first: (arr) => {
      const d = deref(arr);
      const a = d instanceof PhpArray ? d : PhpArray.from(d);
      if (a._list !== null) return a._list.length > 0 ? 0 : null;
      if (a._obj !== null) {
        for (const k in a._obj) return k;
        return null;
      }
      const ks = a.keys();
      return ks.length > 0 ? ks[0] : null;
    },
    array_key_last: (arr) => {
      const d = deref(arr);
      const a = d instanceof PhpArray ? d : PhpArray.from(d);
      if (a._list !== null) return a._list.length > 0 ? a._list.length - 1 : null;
      const ks = a.keys();
      return ks.length > 0 ? ks[ks.length - 1] : null;
    },
    array_is_list: (arr) => {
      const d = deref(arr);
      const a = d instanceof PhpArray ? d : PhpArray.from(d);
      return a.isList();
    },
    array_change_key_case: (arr, cs = 0) => {
      const out = new PhpArray();
      const upper = phpInt(cs) === 1;
      for (const [k, v] of PhpArray.from(deref(arr)).entries()) {
        out.set(typeof k === "string" ? (upper ? k.toUpperCase() : k.toLowerCase()) : k, v);
      }
      return out;
    },
    array_fill: (start, num, val) => {
      const out = new PhpArray();
      const st = phpInt(start);
      const n = Math.max(0, phpInt(num));
      for (let i = 0; i < n; i++) out.set(st + i, val);
      return out;
    },
    array_fill_keys: (keys, val) => {
      const out = new PhpArray();
      for (const k of PhpArray.from(deref(keys)).values()) out.set(normalizePhpKey(k), val);
      return out;
    },
    array_pad: (arr, size, val) => {
      const entries = PhpArray.from(deref(arr)).entries();
      const target = Math.abs(phpInt(size));
      if (entries.length >= target) return PhpArray.from(deref(arr)).clone();
      const padCount = target - entries.length;
      const out = new PhpArray();
      if (phpInt(size) < 0) {
        for (let i = 0; i < padCount; i++) out.push(val);
        for (const [k, v] of entries) typeof k === "number" ? out.push(v) : out.set(k, v);
      } else {
        for (const [k, v] of entries) typeof k === "number" ? out.push(v) : out.set(k, v);
        for (let i = 0; i < padCount; i++) out.push(val);
      }
      return out;
    },
    array_chunk: (arr, len, preserve = false) => {
      const entries = PhpArray.from(deref(arr)).entries();
      const n = Math.max(1, phpInt(len));
      const out = new PhpArray();
      for (let i = 0; i < entries.length; i += n) {
        const chunk = new PhpArray();
        for (const [k, v] of entries.slice(i, i + n)) {
          if (preserve) chunk.set(k, v);
          else chunk.push(v);
        }
        out.push(chunk);
      }
      return out;
    },
    array_sum: (arr) => PhpArray.from(deref(arr)).values().reduce((acc, v) => acc + (Number(v) || 0), 0),
    range: (start, end, step = 1) => {
      const out = new PhpArray();
      const s = phpInt(start);
      const e = phpInt(end);
      const st = Math.max(1, Math.abs(phpInt(step)));
      if (s <= e) for (let i = s; i <= e; i += st) out.push(i);
      else for (let i = s; i >= e; i -= st) out.push(i);
      return out;
    },
    array_splice: (arrRef, offset, length?, replacement?) => {
      const target = deref(arrRef);
      const arr = target instanceof PhpArray ? target : PhpArray.from(target);
      const entries = arr.entries();
      const total = entries.length;
      let start = phpInt(offset);
      if (start < 0) start = Math.max(0, total + start);
      if (start > total) start = total;
      let len: number;
      if (length === undefined || length === null) {
        len = total - start;
      } else {
        len = phpInt(length);
        if (len < 0) len = Math.max(0, total - start + len);
      }
      const repArr = replacement === undefined ? [] : PhpArray.from(deref(replacement)).entries();
      const removed = entries.slice(start, start + len);
      const kept = [...entries.slice(0, start), ...repArr, ...entries.slice(start + len)];
      arr.clear();
      for (const [k, v] of kept) {
        if (typeof k === "number") arr.push(v);
        else arr.set(k, v);
      }
      const out = new PhpArray();
      for (const [k, v] of removed) {
        if (typeof k === "number") out.push(v);
        else out.set(k, v);
      }
      return out;
    },
    array_walk_recursive: (arrRef, cb, userdata?) => {
      const walk = (a: PhpArray) => {
        for (const [k, v] of a.entries()) {
          if (v instanceof PhpArray) {
            walk(v);
          } else {
            const args = userdata !== undefined ? [v, k, userdata] : [v, k];
            callCallable(cb, args);
          }
        }
      };
      const target = deref(arrRef);
      if (target instanceof PhpArray) walk(target);
      return true;
    },
  };
}
