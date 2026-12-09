/**
 * @gopress/php-rt — PHP Operators & Weak Type Coercion
 */

import { PhpArray, isRef, deref } from "./array.ts";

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
  if (typeof v === "object") {
    if (typeof v.__m___toString === "function") return String(v.__m___toString());
    if (typeof v.__toString === "function") return String(v.__toString());
  }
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
  if (typeof target === "object") {
    if (typeof target.__m_offsetGet === "function") return target.__m_offsetGet(key);
    if (typeof target.offsetGet === "function") return target.offsetGet(key);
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
    if (typeof target.__m_offsetSet === "function") {
      target.__m_offsetSet(key, value);
      return value;
    }
    if (typeof target.offsetSet === "function") {
      target.offsetSet(key, value);
      return value;
    }
    target[key] = value;
  }
  return value;
}

export function phpArrayIsset(target: any, key: any): boolean {
  target = deref(target);
  if (target === null || target === undefined) return false;
  if (target instanceof PhpArray) {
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
  delete target[key];
}

export function phpPropGet(obj: any, name: string): any {
  obj = deref(obj);
  if (obj === null || obj === undefined) return null;
  if (typeof obj === "object" && !(obj instanceof PhpArray)) {
    if (name in obj) return obj[name];
    if (typeof obj.__m___get === "function") return obj.__m___get(name);
    if (typeof obj.__get === "function") return obj.__get(name);
  }
  return obj[name];
}

export function phpPropSet(obj: any, name: string, val: any): any {
  obj = deref(obj);
  val = deref(val);
  if (obj === null || obj === undefined) return val;
  if (typeof obj === "object" && !(obj instanceof PhpArray)) {
    if (!(name in obj)) {
      if (typeof obj.__m___set === "function") {
        obj.__m___set(name, val);
        return val;
      }
      if (typeof obj.__set === "function") {
        obj.__set(name, val);
        return val;
      }
    }
  }
  obj[name] = val;
  return val;
}

export function phpPropIsset(obj: any, name: string): boolean {
  obj = deref(obj);
  if (obj === null || obj === undefined) return false;
  if (typeof obj === "object" && !(obj instanceof PhpArray)) {
    if (name in obj) return obj[name] !== null && obj[name] !== undefined;
    if (typeof obj.__m___isset === "function") return phpBool(obj.__m___isset(name));
    if (typeof obj.__isset === "function") return phpBool(obj.__isset(name));
  }
  return obj[name] !== null && obj[name] !== undefined;
}

export function phpPropUnset(obj: any, name: string): void {
  obj = deref(obj);
  if (!obj || typeof obj !== "object") return;
  if (!(obj instanceof PhpArray) && !(name in obj)) {
    if (typeof obj.__m___unset === "function") {
      obj.__m___unset(name);
      return;
    }
    if (typeof obj.__unset === "function") {
      obj.__unset(name);
      return;
    }
  }
  delete obj[name];
}
