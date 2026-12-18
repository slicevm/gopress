/**
 * @gopress/php-rt — PHP Operators & Weak Type Coercion
 */

import { PhpArray, dirtyTrackerBox, isRef, deref } from "./array.ts";

export function phpBool(v: any): boolean {
  if (!v) return false;
  const t = typeof v;
  if (t === "string") return v !== "0";
  if (t !== "object") return true;
  if (v.__isPhpRef) return phpBool(v.value);
  if (v instanceof PhpArray) return v.length > 0;
  if (Array.isArray(v)) return v.length > 0;
  return true;
}

export function phpStr(v: any): string {
  if (typeof v === "string") return v;
  if (v === null || v === undefined || v === false) return "";
  if (v === true) return "1";
  if (typeof v === "number") return String(v);
  if (typeof v === "object") {
    if (v.__isPhpRef) return phpStr(v.value);
    if (v instanceof PhpArray) return "Array";
    if (typeof v.__m___toString === "function") return String(v.__m___toString());
    if (typeof v.__toString === "function") return String(v.__toString());
  }
  return String(v);
}

export function phpIsArray(v: any): boolean {
  if (v && typeof v === "object" && v.__isPhpRef) v = v.value;
  return v instanceof PhpArray || Array.isArray(v);
}

export function phpIsString(v: any): boolean {
  if (v && typeof v === "object" && v.__isPhpRef) v = v.value;
  return typeof v === "string";
}

export function phpIsNull(v: any): boolean {
  if (v && typeof v === "object" && v.__isPhpRef) v = v.value;
  return v === null || v === undefined;
}

export function phpIsBool(v: any): boolean {
  if (v && typeof v === "object" && v.__isPhpRef) v = v.value;
  return typeof v === "boolean";
}

export function phpIsInt(v: any): boolean {
  if (v && typeof v === "object" && v.__isPhpRef) v = v.value;
  return typeof v === "number" && Number.isInteger(v);
}

export function phpIsObject(v: any): boolean {
  if (v && typeof v === "object" && v.__isPhpRef) v = v.value;
  return v !== null && typeof v === "object" && !(v instanceof PhpArray) && !Array.isArray(v);
}

export function phpCount(v: any): number {
  if (v && typeof v === "object" && v.__isPhpRef) v = v.value;
  if (v instanceof PhpArray) return v.length;
  if (Array.isArray(v)) return v.length;
  if (v && typeof v === "object") {
    if (typeof v.__m_count === "function") return Number(v.__m_count()) || 0;
    if (typeof v.count === "function") return Number(v.count()) || 0;
  }
  return v === null || v === undefined ? 0 : 1;
}

export function phpKeyExists(k: any, arr: any): boolean {
  if (arr && typeof arr === "object" && arr.__isPhpRef) arr = arr.value;
  if (arr instanceof PhpArray) return arr.has(k);
  if (arr && typeof arr === "object") return Object.prototype.hasOwnProperty.call(arr, String(k));
  return false;
}

export function phpInt(v: any): number {
  if (typeof v === "number") return Math.trunc(v);
  if (v && typeof v === "object" && v.__isPhpRef) v = v.value;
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
  if (typeof v === "number") return v;
  if (v && typeof v === "object" && v.__isPhpRef) v = v.value;
  if (typeof v === "number") return v;
  if (typeof v === "boolean") return v ? 1 : 0;
  if (typeof v === "string") {
    const n = parseFloat(v.trim());
    return Number.isNaN(n) ? 0 : n;
  }
  return 0;
}

export function phpNum(v: any): number {
  if (typeof v === "number") return v;
  if (v && typeof v === "object" && v.__isPhpRef) v = v.value;
  if (typeof v === "number") return v;
  if (typeof v === "boolean") return v ? 1 : 0;
  if (typeof v === "string") {
    const n = Number(v.trim());
    return Number.isNaN(n) ? phpFloat(v) : n;
  }
  if (v && typeof v === "object" && typeof v.valueOf === "function") {
    const pv = v.valueOf();
    if (typeof pv === "number") return pv;
  }
  return 0;
}

export function phpEq(a: any, b: any): boolean {
  if (a && typeof a === "object" && a.__isPhpRef) a = a.value;
  if (b && typeof b === "object" && b.__isPhpRef) b = b.value;
  if (a === b) return true;
  if (typeof a === "string" && typeof b === "string") return false;
  if (a && b && typeof a === "object" && typeof b === "object" && a instanceof PhpArray && b instanceof PhpArray) {
    if (a.length !== b.length) return false;
    for (const [k, v] of a.rawEntries()) {
      if (!b.hasRaw(k) || !phpEq(v, b.getRaw(k))) return false;
    }
    return true;
  }
  if (a === null || a === undefined) return b === null || b === undefined || b === false || b === "" || b === 0 || (b instanceof PhpArray && b.length === 0);
  if (b === null || b === undefined) return a === false || a === "" || a === 0 || (a instanceof PhpArray && a.length === 0);
  if (typeof a === "boolean" || typeof b === "boolean") return phpBool(a) === phpBool(b);
  if (typeof a === "number" || typeof b === "number") return phpNum(a) === phpNum(b);
  return String(a) === String(b);
}

// Canonical PHP === / !==: scalars/objects compare strictly by identity, while PHP arrays
// compare by value (same keys in the exact same order with strictly identical values).
export function phpStrictEq(a: any, b: any): boolean {
  if (a && typeof a === "object" && a.__isPhpRef) a = a.value;
  if (b && typeof b === "object" && b.__isPhpRef) b = b.value;
  if (a === b) return true;
  if (typeof a !== "object" || typeof b !== "object" || a === null || b === null) return false;
  if (a instanceof PhpArray && b instanceof PhpArray) {
    if (a.length !== b.length) return false;
    if (a.length === 0) return true;
    if (a._obj !== null && b._obj !== null) {
      const ka = Object.keys(a._obj);
      const kb = Object.keys(b._obj);
      if (ka.length !== kb.length) return false;
      for (let i = 0; i < ka.length; i++) {
        if (ka[i] !== kb[i] || !phpStrictEq(a._obj[ka[i]], b._obj[kb[i]])) return false;
      }
      return true;
    }
    const itA = a.rawEntries()[Symbol.iterator]();
    const itB = b.rawEntries()[Symbol.iterator]();
    while (true) {
      const ra = itA.next();
      const rb = itB.next();
      if (ra.done) return true;
      if (ra.value[0] !== rb.value[0] || !phpStrictEq(ra.value[1], rb.value[1])) return false;
    }
  }
  return false;
}

export function phpAdd(a: any, b: any): any {
  if (a && typeof a === "object" && a.__isPhpRef) a = a.value;
  if (b && typeof b === "object" && b.__isPhpRef) b = b.value;
  if (a instanceof PhpArray && b instanceof PhpArray) {
    const out = a.clone();
    b.forEach((v, k) => {
      if (!out.hasRaw(k)) out.set(k, v);
    });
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
  if (target && typeof target === "object" && target.__isPhpRef) target = target.value;
  if (target === null || target === undefined) return null;
  if (target instanceof PhpArray) {
    if (target._obj !== null && typeof key === "string") {
      const v = target._obj[key];
      return v === undefined ? null : v;
    }
    const v = target.get(key);
    return v === undefined ? null : v;
  }
  if (typeof target === "string") {
    const idx = phpInt(key);
    return target[idx] ?? "";
  }
  if (typeof target === "object") {
    if (typeof target.__m_offsetGet === "function") return target.__m_offsetGet(key);
    if (typeof target.offsetGet === "function") return target.offsetGet(key);
  }
  return target[key] ?? null;
}

export function phpSet(target: any, key: any, value: any): any {
  if (target && typeof target === "object" && target.__isPhpRef) {
    if (!(target.value instanceof PhpArray) && (target.value === null || target.value === undefined)) {
      target.value = new PhpArray();
    }
    target = target.value;
  }
  const val = value && typeof value === "object" && value.__isPhpRef ? value.value : value;
  // PHP arrays have value (copy-on-write) semantics when assigned into another array slot,
  // while PHP objects keep handle/reference semantics.
  const stored = val && typeof val === "object" && val instanceof PhpArray ? val.clone() : val;
  if (target instanceof PhpArray) {
    return target.set(key, stored);
  }
  if (target && typeof target === "object") {
    if (typeof target.__m_offsetSet === "function") {
      target.__m_offsetSet(key, stored);
      return stored;
    }
    if (typeof target.offsetSet === "function") {
      target.offsetSet(key, stored);
      return stored;
    }
    if (target.__gp_tracked) {
      if (!Object.prototype.hasOwnProperty.call(target, key)) dirtyTrackerBox.current.newPropObjs.add(target);
      dirtyTrackerBox.current.propObjs.add(target);
    }
    target[key] = stored;
  }
  return stored;
}

export function phpArrayIsset(target: any, key: any): boolean {
  if (target && typeof target === "object" && target.__isPhpRef) target = target.value;
  if (target === null || target === undefined) return false;
  if (target instanceof PhpArray) {
    if (target._obj !== null && typeof key === "string") {
      const v = target._obj[key];
      return v !== null && v !== undefined;
    }
    const v = target.get(key);
    return v !== null && v !== undefined;
  }
  if (typeof target === "object") {
    if (typeof target.__m_offsetExists === "function") return phpBool(target.__m_offsetExists(key));
    if (typeof target.offsetExists === "function") return phpBool(target.offsetExists(key));
  }
  const v = target[key];
  return v !== null && v !== undefined;
}

export function phpArrayUnset(target: any, key: any): void {
  target = deref(target);
  if (!target || typeof target !== "object") return;
  if (target instanceof PhpArray) {
    target.unset(key);
    return;
  }
  if (typeof target.__m_offsetUnset === "function") {
    target.__m_offsetUnset(key);
    return;
  }
  if (typeof target.offsetUnset === "function") {
    target.offsetUnset(key);
    return;
  }
  if (target.__gp_tracked) dirtyTrackerBox.current.propObjs.add(target);
  delete target[key];
}

// Zend Engine per-(object, property) reentrancy guards for __get/__set/__isset/__unset.
// In PHP, accessing $this->$name inside __set($name, $val) bypasses __set and sets the property directly.
const magicGetGuard = new WeakMap<object, Set<string>>();
const magicSetGuard = new WeakMap<object, Set<string>>();
const magicIssetGuard = new WeakMap<object, Set<string>>();
const magicUnsetGuard = new WeakMap<object, Set<string>>();

function enterMagicGuard(map: WeakMap<object, Set<string>>, obj: object, name: string): boolean {
  let s = map.get(obj);
  if (s && s.has(name)) return false;
  if (!s) {
    s = new Set<string>();
    map.set(obj, s);
  }
  s.add(name);
  return true;
}

function exitMagicGuard(map: WeakMap<object, Set<string>>, obj: object, name: string): void {
  map.get(obj)?.delete(name);
}

export function phpPropGet(obj: any, name: string): any {
  if (obj && typeof obj === "object") {
    if (obj.__isPhpRef) {
      obj = obj.value;
      if (!obj || typeof obj !== "object") return null;
    }
    if (!obj.__isPhpArray) {
      if (name in obj) return obj[name];
      const fn = typeof obj.__m___get === "function" ? obj.__m___get : typeof obj.__get === "function" ? obj.__get : null;
      if (fn && enterMagicGuard(magicGetGuard, obj, name)) {
        try {
          return fn.call(obj, name);
        } finally {
          exitMagicGuard(magicGetGuard, obj, name);
        }
      }
    }
    return obj[name];
  }
  return null;
}

export function phpVal(v: any): any {
  if (!v || typeof v !== "object") return v;
  if (v.__isPhpRef) v = v.value;
  return v instanceof PhpArray ? v.clone() : v;
}

/** Canonical PHP `(object)` cast: arrays become stdClass `{...}`, null becomes `{}`, scalars become `{ scalar: v }`. */
export function phpCastObject(v: any): Record<string, any> {
  if (v && typeof v === "object" && v.__isPhpRef) v = v.value;
  if (v === null || v === undefined) return {};
  if (v instanceof PhpArray) return v.toObject();
  if (Array.isArray(v)) {
    const obj: Record<string, any> = {};
    for (let i = 0; i < v.length; i++) obj[String(i)] = v[i];
    return obj;
  }
  if (typeof v === "object") return v;
  return { scalar: v };
}

export function phpPropEnsureArr(obj: any, name: string): any {
  const cur = phpPropGet(obj, name);
  if (cur === null || cur === undefined || cur === false || cur === "") {
    const arr = new PhpArray();
    phpPropSet(obj, name, arr);
    return phpPropGet(obj, name);
  }
  return cur;
}

function ensureChildArr(cur: any, k: any): any {
  if (cur instanceof PhpArray) {
    cur.detach();
    if (cur._obj !== null && typeof k === "string") {
      let next = cur._obj[k];
      if (next === null || next === undefined || next === false || next === "") {
        next = new PhpArray();
        cur.set(k, next);
      }
      return next;
    }
    let next = k === null || k === undefined ? null : cur.get(k);
    if (next === null || next === undefined || next === false || next === "") {
      next = new PhpArray();
      if (k === null || k === undefined) cur.push(next);
      else cur.set(k, next);
    }
    return next;
  }
  if (typeof cur.__m_offsetGet === "function" && typeof cur.__m_offsetSet === "function") {
    let next = cur.__m_offsetGet(k);
    if (next === null || next === undefined || next === false || next === "") {
      next = new PhpArray();
      cur.__m_offsetSet(k, next);
    }
    return next;
  }
  let next = cur[k];
  if (next === null || next === undefined || next === false || next === "") {
    next = new PhpArray();
    if (cur.__gp_tracked) {
      if (!Object.prototype.hasOwnProperty.call(cur, k)) dirtyTrackerBox.current.newPropObjs.add(cur);
      dirtyTrackerBox.current.propObjs.add(cur);
    }
    cur[k] = next;
  }
  return next;
}

export function phpSet2(target: any, k1: any, k2: any, val: any): any {
  let cur = target && typeof target === "object" && target.__isPhpRef ? target.value : target;
  if (!cur || typeof cur !== "object") return val && typeof val === "object" && val.__isPhpRef ? val.value : val;
  if (k1 && typeof k1 === "object" && k1.__isPhpRef) k1 = k1.value;
  cur = ensureChildArr(cur, k1);
  if (!cur || typeof cur !== "object") return val && typeof val === "object" && val.__isPhpRef ? val.value : val;
  return phpSet(cur, k2, val);
}

export function phpSet3(target: any, k1: any, k2: any, k3: any, val: any): any {
  let cur = target && typeof target === "object" && target.__isPhpRef ? target.value : target;
  if (!cur || typeof cur !== "object") return val && typeof val === "object" && val.__isPhpRef ? val.value : val;
  if (k1 && typeof k1 === "object" && k1.__isPhpRef) k1 = k1.value;
  cur = ensureChildArr(cur, k1);
  if (!cur || typeof cur !== "object") return val && typeof val === "object" && val.__isPhpRef ? val.value : val;
  if (k2 && typeof k2 === "object" && k2.__isPhpRef) k2 = k2.value;
  cur = ensureChildArr(cur, k2);
  if (!cur || typeof cur !== "object") return val && typeof val === "object" && val.__isPhpRef ? val.value : val;
  return phpSet(cur, k3, val);
}

export function phpSetPath(target: any, dims: any[], val: any): any {
  let cur = target && typeof target === "object" && target.__isPhpRef ? target.value : target;
  if (!cur || typeof cur !== "object") return val && typeof val === "object" && val.__isPhpRef ? val.value : val;
  for (let i = 0; i < dims.length - 1; i++) {
    const rawK = dims[i];
    const k = rawK && typeof rawK === "object" && rawK.__isPhpRef ? rawK.value : rawK;
    cur = ensureChildArr(cur, k);
    if (!cur || typeof cur !== "object") return val && typeof val === "object" && val.__isPhpRef ? val.value : val;
  }
  return phpSet(cur, dims[dims.length - 1], val);
}

// O(mutated) dirty-object tracking for boot-snapshotted PHP instances (per-context via dirtyTrackerBox)
export const dirtyPropObjs = dirtyTrackerBox.current.propObjs;
export const newPropObjs = dirtyTrackerBox.current.newPropObjs;

export function phpPropSet(obj: any, name: string, val: any): any {
  if (obj && typeof obj === "object" && obj.__isPhpRef) obj = obj.value;
  if (val && typeof val === "object" && val.__isPhpRef) val = val.value;
  if (val instanceof PhpArray) val = val.clone();
  if (obj === null || obj === undefined) return val;
  if (typeof obj === "object" && !(obj instanceof PhpArray)) {
    if (!(name in obj)) {
      const fn = typeof obj.__m___set === "function" ? obj.__m___set : typeof obj.__set === "function" ? obj.__set : null;
      if (fn && enterMagicGuard(magicSetGuard, obj, name)) {
        try {
          fn.call(obj, name, val);
          return val;
        } finally {
          exitMagicGuard(magicSetGuard, obj, name);
        }
      }
    }
  }
  if (obj.__gp_tracked) {
    if (!Object.prototype.hasOwnProperty.call(obj, name)) {
      dirtyTrackerBox.current.newPropObjs.add(obj);
    }
    dirtyTrackerBox.current.propObjs.add(obj);
    dirtyTrackerBox.current.mutGen++;
  }
  obj[name] = val;
  return val;
}

export function phpPropIsset(obj: any, name: string): boolean {
  obj = deref(obj);
  if (obj === null || obj === undefined) return false;
  if (typeof obj === "object" && !(obj instanceof PhpArray)) {
    if (name in obj) return obj[name] !== null && obj[name] !== undefined;
    const fn = typeof obj.__m___isset === "function" ? obj.__m___isset : typeof obj.__isset === "function" ? obj.__isset : null;
    if (fn && enterMagicGuard(magicIssetGuard, obj, name)) {
      try {
        return phpBool(fn.call(obj, name));
      } finally {
        exitMagicGuard(magicIssetGuard, obj, name);
      }
    }
  }
  return obj[name] !== null && obj[name] !== undefined;
}

export function phpPropUnset(obj: any, name: string): void {
  obj = deref(obj);
  if (!obj || typeof obj !== "object") return;
  if (!(obj instanceof PhpArray) && !(name in obj)) {
    const fn = typeof obj.__m___unset === "function" ? obj.__m___unset : typeof obj.__unset === "function" ? obj.__unset : null;
    if (fn && enterMagicGuard(magicUnsetGuard, obj, name)) {
      try {
        fn.call(obj, name);
        return;
      } finally {
        exitMagicGuard(magicUnsetGuard, obj, name);
      }
    }
  }
  if (obj.__gp_tracked) {
    dirtyTrackerBox.current.propObjs.add(obj);
    dirtyTrackerBox.current.mutGen++;
  }
  delete obj[name];
}

// --- Plan 02: Specialized Type-Aware Fast Helpers (zero closures, zero magic/type overhead) ---

/** Direct write to a statically declared, non-magic own property (preserves CoW clone & __gp_tracked). */
export function phpSetPropOwn(obj: any, name: string, val: any): any {
  if (val && typeof val === "object") {
    if (val.__isPhpRef) val = val.value;
    if (val instanceof PhpArray) val = val.clone();
  }
  if (obj.__gp_tracked) {
    dirtyTrackerBox.current.propObjs.add(obj);
    dirtyTrackerBox.current.mutGen++;
  }
  obj[name] = val;
  return val;
}

/** Direct write to a statically declared, non-magic own property when RHS is provably non-PhpArray & non-Ref. */
export function phpSetPropScalar(obj: any, name: string, val: any): any {
  if (obj.__gp_tracked) {
    dirtyTrackerBox.current.propObjs.add(obj);
    dirtyTrackerBox.current.mutGen++;
  }
  obj[name] = val;
  return val;
}

/** Direct string-key lookup on a statically guaranteed PhpArray instance. */
export function arrGetStr(arr: PhpArray, key: string): any {
  if (arr._obj !== null) {
    const v = arr._obj[key];
    return v === undefined ? null : v;
  }
  const v = arr.get(key);
  return v === undefined ? null : v;
}

/** Direct string-key isset() check on a statically guaranteed PhpArray instance. */
export function arrIssetStr(arr: PhpArray, key: string): boolean {
  const v = arr._obj !== null ? arr._obj[key] : arr.get(key);
  return v !== null && v !== undefined;
}

/** Direct string-key write on a statically guaranteed PhpArray instance (with CoW clone for PhpArray RHS). */
export function arrSetStr(arr: PhpArray, key: string, val: any): any {
  if (val && typeof val === "object") {
    if (val.__isPhpRef) val = val.value;
    if (val instanceof PhpArray) val = val.clone();
  }
  arr.set(key, val);
  return val;
}

/** Direct string-key write on a statically guaranteed PhpArray instance when RHS is provably fresh/scalar. */
export function arrSetStrFresh(arr: PhpArray, key: string, val: any): any {
  arr.set(key, val);
  return val;
}
