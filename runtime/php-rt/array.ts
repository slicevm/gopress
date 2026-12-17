/**
 * @gopress/php-rt — PHP Ordered HashMap (PhpArray) & Reference Box (Ref<T>)
 * Faithfully models PHP's hybrid list/map semantics, integer-string key coercion,
 * auto-increment indexing, and copy-on-write cloning.
 */

import { jsProfOn, profAdd, profCount, profNow } from "./prof.ts";

export type PhpKey = string | number;

export interface DirtyTracker {
  arrs: PhpArray[];
  propObjs: Set<any>;
  newPropObjs: Set<any>;
  mutGen: number;
}

export function createDirtyTracker(): DirtyTracker {
  return { arrs: [], propObjs: new Set<any>(), newPropObjs: new Set<any>(), mutGen: 0 };
}

export const dirtyTrackerBox: { current: DirtyTracker } = {
  current: createDirtyTracker(),
};

export function setActiveDirtyTracker(tracker: DirtyTracker): void {
  dirtyTrackerBox.current = tracker;
}

export function normalizePhpKey(k: any): PhpKey {
  const t = typeof k;
  if (t === "string") {
    const len = k.length;
    if (len === 0) return k;
    const c0 = k.charCodeAt(0);
    // 99.9% fast-path: non-digit, non-minus string keys (e.g. "type", "label", "name") skip regex/parsing completely!
    if (c0 !== 45 && (c0 < 48 || c0 > 57)) return k;
    if (c0 === 48) return len === 1 ? 0 : k;
    let i = c0 === 45 ? 1 : 0;
    if (i === len || k.charCodeAt(i) === 48) return k; // "-" or "-0..."
    for (; i < len; i++) {
      const c = k.charCodeAt(i);
      if (c < 48 || c > 57) return k;
    }
    const n = Number(k);
    return Number.isSafeInteger(n) ? n : k;
  }
  if (t === "number") return Math.trunc(k);
  if (t === "boolean") return k ? 1 : 0;
  if (k === null || k === undefined) return "";
  return normalizePhpKey(String(k));
}

export class Ref<T = any> {
  readonly __isPhpRef = true;
  constructor(public value: T) {}
}

export class SlotRef<T = any> {
  readonly __isPhpRef = true;
  constructor(private readonly obj: any, private readonly key: string) {}
  get value(): T {
    return this.obj ? this.obj[this.key] : (undefined as any);
  }
  set value(v: T) {
    if (this.obj) this.obj[this.key] = v;
  }
}

export class VarRef<T = any> {
  readonly __isPhpRef = true;
  constructor(private readonly getter: () => T, private readonly setter: (v: T) => void) {}
  get value(): T {
    return this.getter();
  }
  set value(v: T) {
    this.setter(v);
  }
}

export function phpMarkByRef<T extends (...args: any[]) => any>(fn: T, indices: number[]): T {
  (fn as any).__php_byref = new Set(indices);
  return fn;
}

export function isRef(v: any): v is Ref {
  return v !== null && typeof v === "object" && v.__isPhpRef === true;
}

export function deref<T = any>(v: T | Ref<T>): T {
  return isRef(v) ? v.value : v;
}

export class PhpGenerator {
  readonly __isPhpGenerator = true;
  private iter: Generator<[any, any], any, any>;
  private started = false;
  private done = false;
  private curKey: any = null;
  private curVal: any = null;
  private nextIntKey = 0;

  constructor(genFn: () => Generator<[any, any], any, any>) {
    this.iter = genFn();
  }
  private ensureStarted(): void {
    if (!this.started) {
      this.started = true;
      this.step(undefined);
    }
  }
  private step(sendVal: any): void {
    if (this.done) return;
    const r = this.iter.next(sendVal);
    if (r.done) {
      this.done = true;
      this.curKey = null;
      this.curVal = null;
    } else {
      const [k, v] = r.value;
      if (k === null || k === undefined) {
        this.curKey = this.nextIntKey++;
      } else {
        this.curKey = k;
        if (typeof k === "number" && Number.isInteger(k) && k >= this.nextIntKey) {
          this.nextIntKey = k + 1;
        }
      }
      this.curVal = v;
    }
  }
  valid(): boolean { this.ensureStarted(); return !this.done; }
  current(): any { this.ensureStarted(); return this.curVal; }
  key(): any { this.ensureStarted(); return this.curKey; }
  next(): void { this.ensureStarted(); this.step(undefined); }
  rewind(): void { this.ensureStarted(); }
  send(val: any): any {
    this.ensureStarted();
    this.step(val);
    return this.curVal;
  }
  entries(): Array<[any, any]> {
    this.ensureStarted();
    const out: Array<[any, any]> = [];
    while (!this.done) {
      out.push([this.curKey, this.curVal]);
      this.step(undefined);
    }
    return out;
  }
}

export function isPlainObjKey(k: string): boolean {
  const len = k.length;
  if (len === 0) return true;
  if (k === "__proto__") return false;
  const c0 = k.charCodeAt(0);
  if (c0 !== 45 && (c0 < 48 || c0 > 57)) return true;
  if (c0 === 48) return len !== 1;
  let i = c0 === 45 ? 1 : 0;
  if (i === len || k.charCodeAt(i) === 48) return true;
  for (; i < len; i++) {
    const c = k.charCodeAt(i);
    if (c < 48 || c > 57) return true;
  }
  const n = Number(k);
  return !Number.isSafeInteger(n);
}

export class PhpArray {
  static get _dirtyList(): PhpArray[] { return dirtyTrackerBox.current.arrs; }
  readonly __isPhpArray = true;
  _dirty = false;
  _tracked = false;
  _cursor = 0;
  _hasChildArr = false;
  private _shared = false;
  // 3-mode hybrid backing store (at most ONE of _list, _obj, map is non-null):
  //  1. Dense packed JS Array (`_list !== null`) for sequential 0..N-1 lists: unlocks Boa
  //     DenseI32/DenseF64/DenseElement fast paths, O(1) phpList(), and direct Json::try_fast_stringify.
  //  2. Null-proto JS object (`_obj !== null`) for pure string-keyed associative arrays: unlocks
  //     Boa FastForInState zero-GC iteration and fast object-spread merge.
  //  3. Standard JS Map (`map !== null`) lazily promoted on sparse/mixed int+string keys or unset,
  //     preserving 100% exact PHP mixed-key insertion order and nextInt auto-increment semantics.
  _list: any[] | null = null;
  _obj: Record<string, any> | null = null;
  _len = 0;
  private map: Map<PhpKey, any> | null = null;
  private nextInt = 0;

  private ensureMap(): Map<PhpKey, any> {
    if (this.map !== null) return this.map;
    const m = new Map<PhpKey, any>();
    if (this._list !== null) {
      const l = this._list;
      for (let i = 0; i < l.length; i++) {
        m.set(i, l[i]);
      }
      this.nextInt = l.length;
      this._list = null;
    } else if (this._obj !== null) {
      const o = this._obj;
      for (const k in o) {
        m.set(k, o[k]);
      }
      this._obj = null;
      this._len = 0;
    }
    this.map = m;
    return m;
  }

  // Zend-Engine Copy-on-Write detach: performs a 1-level shallow copy of the backing store
  // and O(1) COW-clones child PhpArrays (only when _hasChildArr is true!) so mutations
  // never alias shared snapshots or copies.
  detach(): void {
    if (!this._shared) return;
    const t0 = jsProfOn ? profNow() : 0;
    if (this._list !== null) {
      const next = this._list.slice();
      if (this._hasChildArr) {
        let hasChild = false;
        for (let i = 0; i < next.length; i++) {
          const v = next[i];
          if (v instanceof PhpArray) {
            next[i] = v.clone();
            hasChild = true;
          }
        }
        this._hasChildArr = hasChild;
      }
      this._list = next;
      this._shared = false;
      if (jsProfOn) profAdd("arr.detach_list", profNow() - t0);
      return;
    }
    if (this._obj !== null) {
      const next: Record<string, any> = { __proto__: null, ...this._obj };
      if (this._hasChildArr) {
        let hasChild = false;
        for (const k in next) {
          const v = next[k];
          if (v instanceof PhpArray) {
            next[k] = v.clone();
            hasChild = true;
          }
        }
        this._hasChildArr = hasChild;
      }
      this._obj = next;
      this._shared = false;
      if (jsProfOn) profAdd("arr.detach_obj", profNow() - t0);
      return;
    }
    if (this.map !== null) {
      if (!this._hasChildArr) {
        this.map = new Map(this.map);
      } else {
        const next = new Map<PhpKey, any>();
        let hasChild = false;
        this.map.forEach((v, k) => {
          if (v instanceof PhpArray) {
            next.set(k, v.clone());
            hasChild = true;
          } else {
            next.set(k, v);
          }
        });
        this._hasChildArr = hasChild;
        this.map = next;
      }
    }
    this._shared = false;
    if (jsProfOn) profAdd("arr.detach_map", profNow() - t0);
  }

  private markDirty(): void {
    if (this._shared) this.detach();
    if (this._tracked) {
      dirtyTrackerBox.current.mutGen++;
      if (!this._dirty) {
        this._dirty = true;
        dirtyTrackerBox.current.arrs.push(this);
      }
    } else if (!this._dirty) {
      this._dirty = true;
    }
  }

  constructor(entries?: Array<[PhpKey | null, any]>) {
    if (entries) {
      for (let i = 0; i < entries.length; i++) {
        const [k, v] = entries[i];
        if (k === null || k === undefined) {
          this.push(v);
        } else {
          this.set(k, v);
        }
      }
    }
  }

  static from(val: any): PhpArray {
    if (val instanceof PhpArray) return val;
    const arr = new PhpArray();
    if (val === null || val === undefined) {
      return arr;
    }
    if (val instanceof PhpGenerator) {
      for (const [k, v] of val.entries()) arr.set(k, v);
      return arr;
    }
    if (Array.isArray(val)) {
      const len = val.length;
      if (len > 0) {
        const copy = val.slice();
        arr._list = copy;
        for (let i = 0; i < len; i++) {
          if (copy[i] instanceof PhpArray) {
            arr._hasChildArr = true;
            break;
          }
        }
      }
      return arr;
    }
    if (typeof val === "object") {
      // PHP IteratorAggregate support (foreach ($obj as $k => $v))
      if (typeof val.__m_getIterator === "function" || typeof val.getIterator === "function") {
        const it = typeof val.__m_getIterator === "function" ? val.__m_getIterator() : val.getIterator();
        if (it && it !== val) return PhpArray.from(it);
      }
      // PHP Iterator support (rewind/valid/current/key/next)
      const hasM =
        typeof val.__m_rewind === "function" &&
        typeof val.__m_valid === "function" &&
        typeof val.__m_current === "function" &&
        typeof val.__m_next === "function";
      const hasPlain =
        !hasM &&
        typeof val.rewind === "function" &&
        typeof val.valid === "function" &&
        typeof val.current === "function" &&
        typeof val.next === "function";
      if (hasM || hasPlain) {
        if (hasM) val.__m_rewind();
        else val.rewind();
        let guard = 0;
        while (guard++ < 100000 && Boolean(hasM ? val.__m_valid() : val.valid())) {
          const k = hasM
            ? typeof val.__m_key === "function" ? val.__m_key() : null
            : typeof val.key === "function" ? val.key() : null;
          const v = hasM ? val.__m_current() : val.current();
          if (k === null || k === undefined) arr.push(v);
          else arr.set(k, v);
          if (hasM) val.__m_next();
          else val.next();
        }
        return arr;
      }
      for (const [k, v] of Object.entries(val)) {
        if (k.startsWith("__php_")) continue;
        arr.set(k, v);
      }
      return arr;
    }
    // Exact PHP (array) cast semantics for scalars: (array)"foo" === [0 => "foo"]
    arr.push(val);
    return arr;
  }

  get length(): number {
    if (this._list !== null) return this._list.length;
    if (this._obj !== null) return this._len;
    return this.map !== null ? this.map.size : 0;
  }

  get(key: any): any {
    if (this._list !== null) {
      if (typeof key === "number") {
        const i = Math.trunc(key);
        return i >= 0 && i < this._list.length ? this._list[i] : undefined;
      }
      const nk = normalizePhpKey(key);
      return typeof nk === "number" && nk >= 0 && nk < this._list.length ? this._list[nk] : undefined;
    }
    if (this._obj !== null) {
      if (typeof key === "string") return this._obj[key];
      if (key === null || key === undefined) return this._obj[""];
      return undefined;
    }
    if (this.map === null) return undefined;
    return this.map.get(normalizePhpKey(key));
  }

  has(key: any): boolean {
    if (this._list !== null) {
      const nk = typeof key === "number" ? Math.trunc(key) : normalizePhpKey(key);
      return typeof nk === "number" && nk >= 0 && nk < this._list.length;
    }
    if (this._obj !== null) {
      if (typeof key === "string") return key in this._obj;
      if (key === null || key === undefined) return "" in this._obj;
      return false;
    }
    if (this.map === null) return false;
    return this.map.has(normalizePhpKey(key));
  }

  set(key: any, value: any): any {
    if (key === null || key === undefined) {
      return this.push(value);
    }
    this.markDirty();
    if (value instanceof PhpArray) this._hasChildArr = true;
    if (this._list !== null) {
      const nk = typeof key === "number" ? Math.trunc(key) : normalizePhpKey(key);
      if (typeof nk === "number" && nk >= 0 && nk <= this._list.length) {
        this._list[nk] = value;
        return value;
      }
      const m = this.ensureMap();
      if (typeof nk === "number" && nk >= this.nextInt) this.nextInt = nk + 1;
      m.set(nk, value);
      return value;
    }
    if (this._obj !== null) {
      if (typeof key === "string" && isPlainObjKey(key)) {
        if (!(key in this._obj)) this._len++;
        this._obj[key] = value;
        return value;
      }
      // Mixed or numeric key: promote seamlessly to Map
      const m = this.ensureMap();
      const k = normalizePhpKey(key);
      if (typeof k === "number" && k >= this.nextInt) this.nextInt = k + 1;
      m.set(k, value);
      return value;
    }
    if (this.map === null) {
      if (typeof key === "string" && isPlainObjKey(key)) {
        const o: Record<string, any> = Object.create(null);
        o[key] = value;
        this._obj = o;
        this._len = 1;
        return value;
      }
      if (key === 0 || key === "0") {
        this._list = [value];
        return value;
      }
    }
    const m = this.ensureMap();
    const k = normalizePhpKey(key);
    if (typeof k === "number" && k >= this.nextInt) {
      this.nextInt = k + 1;
    }
    m.set(k, value);
    return value;
  }

  push(...values: any[]): number {
    this.markDirty();
    const n = values.length;
    if (!this._hasChildArr) {
      for (let i = 0; i < n; i++) {
        if (values[i] instanceof PhpArray) {
          this._hasChildArr = true;
          break;
        }
      }
    }
    if (this._list !== null) {
      for (let i = 0; i < n; i++) this._list.push(values[i]);
      return this._list.length;
    }
    if (this._obj === null && this.map === null) {
      this._list = n === 1 ? [values[0]] : values.slice();
      return this._list.length;
    }
    const m = this.ensureMap();
    for (let i = 0; i < n; i++) {
      m.set(this.nextInt, values[i]);
      this.nextInt++;
    }
    return m.size;
  }

  unset(key: any): void {
    this.markDirty();
    if (this._list !== null) {
      // Promote to Map preserving nextInt === _list.length so subsequent `$a[] = x`
      // strictly follows PHP's auto-increment semantics after unset!
      const m = this.ensureMap();
      m.delete(normalizePhpKey(key));
      return;
    }
    if (this._obj !== null) {
      const sk = typeof key === "string" ? key : (key === null || key === undefined ? "" : null);
      if (sk !== null && sk in this._obj) {
        delete this._obj[sk];
        this._len--;
      }
      return;
    }
    if (this.map !== null) {
      this.map.delete(normalizePhpKey(key));
    }
  }

  clear(): void {
    this.markDirty();
    this._list = null;
    if (this._obj !== null) {
      this._obj = Object.create(null);
      this._len = 0;
    }
    if (this.map !== null) {
      this.map.clear();
    }
    this.nextInt = 0;
    this._hasChildArr = false;
  }

  replaceWithList(vals: any[]): void {
    this.markDirty();
    this._list = vals;
    this._obj = null;
    this._len = 0;
    this.map = null;
    this.nextInt = vals.length;
    let hc = false;
    for (let i = 0; i < vals.length; i++) {
      if (vals[i] instanceof PhpArray) {
        hc = true;
        break;
      }
    }
    this._hasChildArr = hc;
  }

  forEach(cb: (val: any, key: PhpKey) => void): void {
    if (this._list !== null) {
      const l = this._list;
      for (let i = 0; i < l.length; i++) {
        cb(l[i], i);
      }
      return;
    }
    if (this._obj !== null) {
      const o = this._obj;
      for (const k in o) {
        cb(o[k], k);
      }
      return;
    }
    if (this.map !== null) {
      this.map.forEach(cb);
    }
  }

  snapshotRaw(): { entries: Array<[PhpKey, any]>; nextInt: number } {
    this._tracked = true;
    this._dirty = false;
    this._shared = true;
    const entries: Array<[PhpKey, any]> = [];
    const ni = this._list !== null ? this._list.length : this.nextInt;
    this.forEach((v, k) => {
      entries.push([k, v instanceof PhpArray ? v.clone() : v]);
    });
    return { entries, nextInt: ni };
  }

  restoreRaw(entries: Array<[PhpKey, any]>, nextInt: number): void {
    this._list = null;
    this._obj = null;
    this._len = 0;
    if (this._shared || this.map === null) {
      this.map = new Map();
      this._shared = false;
    } else {
      this.map.clear();
    }
    let hc = false;
    for (let i = 0; i < entries.length; i++) {
      const v = entries[i][1];
      if (v instanceof PhpArray) {
        this.map.set(entries[i][0], v.clone());
        hc = true;
      } else {
        this.map.set(entries[i][0], v);
      }
    }
    this._hasChildArr = hc;
    this.nextInt = nextInt;
    this._dirty = false;
  }

  keys(): PhpKey[] {
    if (this._list !== null) {
      const n = this._list.length;
      const out = new Array<number>(n);
      for (let i = 0; i < n; i++) out[i] = i;
      return out;
    }
    if (this._obj !== null) return Object.keys(this._obj);
    return this.map !== null ? Array.from(this.map.keys()) : [];
  }

  values(): any[] {
    if (this._list !== null) return this._list.slice();
    if (this._obj !== null) return Object.values(this._obj);
    return this.map !== null ? Array.from(this.map.values()) : [];
  }

  entries(): Array<[PhpKey, any]> {
    if (this._list !== null) {
      const l = this._list;
      const n = l.length;
      const out = new Array<[PhpKey, any]>(n);
      for (let i = 0; i < n; i++) out[i] = [i, l[i]];
      return out;
    }
    if (this._obj !== null) return Object.entries(this._obj);
    return this.map !== null ? Array.from(this.map.entries()) : [];
  }

  // Zero-allocation iterables for internal hot loops & foreach
  rawKeys(): Iterable<PhpKey> {
    if (this._list !== null) return this.keys();
    if (this._obj !== null) return Object.keys(this._obj);
    return this.map !== null ? this.map.keys() : EMPTY_ARR;
  }

  rawValues(): Iterable<any> {
    if (this._list !== null) return this._list;
    if (this._obj !== null) return Object.values(this._obj);
    return this.map !== null ? this.map.values() : EMPTY_ARR;
  }

  rawEntries(): Iterable<[PhpKey, any]> {
    if (this._list !== null) return this.entries();
    if (this._obj !== null) return Object.entries(this._obj);
    return this.map !== null ? this.map.entries() : EMPTY_ARR;
  }

  // Fast unchecked insertion for brand-new untracked PhpArrays with already-normalized keys
  setFresh(k: PhpKey, v: any): void {
    if (v instanceof PhpArray) this._hasChildArr = true;
    if (this._list !== null) {
      if (typeof k === "number" && k >= 0 && k <= this._list.length) {
        this._list[k] = v;
        return;
      }
      this.ensureMap();
    }
    if (this._obj !== null) {
      if (typeof k === "string" && isPlainObjKey(k)) {
        if (!(k in this._obj)) this._len++;
        this._obj[k] = v;
        return;
      }
      this.ensureMap();
    }
    if (this.map === null) {
      if (typeof k === "string" && isPlainObjKey(k)) {
        const o: Record<string, any> = Object.create(null);
        o[k] = v;
        this._obj = o;
        this._len = 1;
        return;
      }
      if (k === 0) {
        this._list = [v];
        return;
      }
    }
    const m = this.ensureMap();
    if (typeof k === "number" && k >= this.nextInt) {
      this.nextInt = k + 1;
    }
    m.set(k, v);
  }

  pushFresh(v: any): void {
    if (v instanceof PhpArray) this._hasChildArr = true;
    if (this._list !== null) {
      this._list.push(v);
      return;
    }
    if (this._obj === null && this.map === null) {
      this._list = [v];
      return;
    }
    const m = this.ensureMap();
    m.set(this.nextInt++, v);
  }

  getRaw(k: PhpKey): any {
    if (this._list !== null) {
      return typeof k === "number" && k >= 0 && k < this._list.length ? this._list[k] : undefined;
    }
    if (this._obj !== null) return typeof k === "string" ? this._obj[k] : undefined;
    return this.map !== null ? this.map.get(k) : undefined;
  }

  hasRaw(k: PhpKey): boolean {
    if (this._list !== null) {
      return typeof k === "number" && k >= 0 && k < this._list.length;
    }
    if (this._obj !== null) return typeof k === "string" && k in this._obj;
    return this.map !== null ? this.map.has(k) : false;
  }

  clone(): PhpArray {
    this._shared = true;
    const copy = new PhpArray();
    copy._list = this._list;
    copy._obj = this._obj;
    copy._len = this._len;
    copy.map = this.map;
    copy.nextInt = this.nextInt;
    copy._hasChildArr = this._hasChildArr;
    copy._shared = true;
    return copy;
  }

  isList(): boolean {
    if (this._list !== null) return true;
    if (this._obj !== null) return this._len === 0;
    if (this.map === null || this.map.size === 0) return true;
    let i = 0;
    for (const k of this.map.keys()) {
      if (k !== i) return false;
      i++;
    }
    return true;
  }

  /** Converts this PhpArray into a plain stdClass-compatible JS object (PHP `(object) $arr`). */
  toObject(): Record<string, any> {
    const obj: Record<string, any> = {};
    if (this._list !== null) {
      const l = this._list;
      for (let i = 0; i < l.length; i++) obj[String(i)] = l[i];
      return obj;
    }
    if (this._obj !== null) {
      const src = this._obj;
      for (const k in src) obj[k] = src[k];
      return obj;
    }
    if (this.map !== null) {
      this.map.forEach((v, k) => {
        obj[String(k)] = v;
      });
    }
    return obj;
  }

  toPlain(): any {
    const t0 = jsProfOn ? profNow() : 0;
    let outRes: any;
    if (this._list !== null) {
      const l = this._list;
      if (!this._hasChildArr) {
        outRes = l.slice();
      } else {
        const n = l.length;
        const out = new Array(n);
        for (let i = 0; i < n; i++) {
          const v = l[i];
          out[i] = v instanceof PhpArray ? v.toPlain() : v;
        }
        outRes = out;
      }
    } else if (this._obj !== null) {
      if (this._len === 0) outRes = [];
      else if (!this._hasChildArr) {
        outRes = { ...this._obj };
      } else {
        const src = this._obj;
        const obj: Record<string, any> = {};
        for (const k in src) {
          const v = src[k];
          obj[k] = v instanceof PhpArray ? v.toPlain() : v;
        }
        outRes = obj;
      }
    } else if (this.map === null || this.map.size === 0) {
      outRes = [];
    } else if (this.isList()) {
      const out: any[] = [];
      this.map.forEach((v) => {
        out.push(v instanceof PhpArray ? v.toPlain() : v);
      });
      outRes = out;
    } else {
      const obj: Record<string, any> = {};
      this.map.forEach((v, k) => {
        obj[String(k)] = v instanceof PhpArray ? v.toPlain() : v;
      });
      outRes = obj;
    }
    if (jsProfOn) profAdd("arr.toPlain", profNow() - t0);
    return outRes;
  }

  [Symbol.iterator](): Iterator<any> {
    if (this._list !== null) return this._list[Symbol.iterator]();
    if (this._obj !== null) return Object.values(this._obj)[Symbol.iterator]();
    return this.map !== null ? this.map.values() : EMPTY_ARR[Symbol.iterator]();
  }
}

const EMPTY_ARR: any[] = [];

// Zero-closure, zero-COW-poisoning snapshot helpers for PHP foreach loops:
// - phpIterVals: returns flat value array snapshot (10x faster than for-of in Boa!)
// - phpIterKV: returns flat interleaved [k0, v0, k1, v1, ...] snapshot (2x faster, zero [k,v] tuples!)
export function phpIterVals(raw: any): any[] {
  if (raw === null || raw === undefined) return EMPTY_ARR;
  if (raw instanceof PhpArray) {
    if (raw._list !== null) return raw._list.length === 0 ? EMPTY_ARR : raw._list.slice();
    if (raw._obj !== null) return raw._len === 0 ? EMPTY_ARR : Object.values(raw._obj);
    const m = (raw as any).map as Map<PhpKey, any> | null;
    if (m === null || m.size === 0) return EMPTY_ARR;
    const out: any[] = [];
    m.forEach((v) => { out.push(v); });
    return out;
  }
  return PhpArray.from(raw).values();
}

export function phpIterKV(raw: any): any[] {
  if (raw === null || raw === undefined) return EMPTY_ARR;
  const arr = raw instanceof PhpArray ? raw : PhpArray.from(raw);
  if (arr._list !== null) {
    const l = arr._list;
    const n = l.length;
    if (n === 0) return EMPTY_ARR;
    const out = new Array(n * 2);
    for (let i = 0; i < n; i++) {
      out[i * 2] = i;
      out[i * 2 + 1] = l[i];
    }
    return out;
  }
  if (arr._obj !== null) {
    if (arr._len === 0) return EMPTY_ARR;
    const o = arr._obj;
    const out: any[] = [];
    for (const k in o) {
      out.push(k, o[k]);
    }
    return out;
  }
  const m = (arr as any).map as Map<PhpKey, any> | null;
  if (m === null || m.size === 0) return EMPTY_ARR;
  const out: any[] = [];
  m.forEach((v, k) => { out.push(k, v); });
  return out;
}

// Zero-Map-allocation builder for pure string-keyed associative PHP array literals:
// phpObj({ __proto__: null, label: "Title", type: "text" }, 2, false)
export function phpObj(obj: Record<string, any>, len?: number, hasChildArr = true): PhpArray {
  const a = new PhpArray();
  a._obj = obj;
  a._len = len !== undefined ? len : Object.keys(obj).length;
  a._hasChildArr = hasChildArr;
  return a;
}

export function phpArr(...entries: Array<[PhpKey | null, any]>): PhpArray {
  return new PhpArray(entries);
}

// Zero-tuple-allocation literal associative array builder: phpArrKV(k1, v1, k2, v2, ...)
export function phpArrKV(...kv: any[]): PhpArray {
  const a = new PhpArray();
  const len = kv.length;
  for (let i = 0; i < len; i += 2) {
    const k = kv[i];
    const v = kv[i + 1];
    if (k === null || k === undefined) {
      a.pushFresh(v);
    } else {
      a.setFresh(normalizePhpKey(k), v);
    }
  }
  return a;
}

// Zero-Map, O(1) dense packed JS Array builder for indexed list literals: phpList(v0, v1, v2, ...)
export function phpList(...items: any[]): PhpArray {
  if (jsProfOn) profCount("arr.phpList");
  const a = new PhpArray();
  const len = items.length;
  if (len > 0) {
    a._list = items;
    for (let i = 0; i < len; i++) {
      if (items[i] instanceof PhpArray) {
        a._hasChildArr = true;
        break;
      }
    }
  }
  return a;
}

// Direct packed-list constructor for internal array ops (caller hands ownership of `list`).
export function phpListDirect(list: any[], hasChildArr?: boolean): PhpArray {
  const a = new PhpArray();
  if (list.length > 0) {
    a._list = list;
    if (hasChildArr !== undefined) {
      a._hasChildArr = hasChildArr;
    } else {
      for (let i = 0; i < list.length; i++) {
        if (list[i] instanceof PhpArray) {
          a._hasChildArr = true;
          break;
        }
      }
    }
  }
  return a;
}

export function phpClone(v: any): any {
  v = deref(v);
  if (v instanceof PhpArray) return v.clone();
  if (v && typeof v === "object") {
    const copy = Object.assign(Object.create(Object.getPrototypeOf(v)), v);
    if (typeof copy.__m___clone === "function") copy.__m___clone();
    else if (typeof copy.__clone === "function") copy.__clone();
    return copy;
  }
  return v;
}
