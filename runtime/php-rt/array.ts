/**
 * @gopress/php-rt — PHP Ordered HashMap (PhpArray) & Reference Box (Ref<T>)
 * Faithfully models PHP's hybrid list/map semantics, integer-string key coercion,
 * auto-increment indexing, and copy-on-write cloning.
 */

export type PhpKey = string | number;

export interface DirtyTracker {
  arrs: PhpArray[];
  propObjs: Set<any>;
  newPropObjs: Set<any>;
}

export function createDirtyTracker(): DirtyTracker {
  return { arrs: [], propObjs: new Set<any>(), newPropObjs: new Set<any>() };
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

export class PhpArray {
  static get _dirtyList(): PhpArray[] { return dirtyTrackerBox.current.arrs; }
  readonly __isPhpArray = true;
  _dirty = false;
  _tracked = false;
  _cursor = 0;
  private _shared = false;
  private map: Map<PhpKey, any> = new Map();
  private nextInt = 0;

  // Zend-Engine Copy-on-Write detach: performs a 1-level shallow copy of the backing Map
  // and O(1) COW-clones child PhpArrays so mutations never alias shared snapshots or copies.
  detach(): void {
    if (!this._shared) return;
    const next = new Map<PhpKey, any>();
    for (const [k, v] of this.map.entries()) {
      next.set(k, v instanceof PhpArray ? v.clone() : v);
    }
    this.map = next;
    this._shared = false;
  }

  private markDirty(): void {
    if (this._shared) this.detach();
    if (!this._dirty) {
      this._dirty = true;
      if (this._tracked) {
        dirtyTrackerBox.current.arrs.push(this);
      }
    }
  }

  constructor(entries?: Array<[PhpKey | null, any]>) {
    if (entries) {
      for (const [k, v] of entries) {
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
      for (const item of val) arr.push(item);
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
    return this.map.size;
  }

  get(key: any): any {
    const k = normalizePhpKey(key);
    return this.map.get(k);
  }

  has(key: any): boolean {
    return this.map.has(normalizePhpKey(key));
  }

  set(key: any, value: any): any {
    if (key === null || key === undefined) {
      return this.push(value);
    }
    this.markDirty();
    const k = normalizePhpKey(key);
    if (typeof k === "number" && k >= this.nextInt) {
      this.nextInt = k + 1;
    }
    this.map.set(k, value);
    return value;
  }

  push(...values: any[]): number {
    this.markDirty();
    for (const v of values) {
      this.map.set(this.nextInt, v);
      this.nextInt++;
    }
    return this.map.size;
  }

  unset(key: any): void {
    this.markDirty();
    this.map.delete(normalizePhpKey(key));
  }

  clear(): void {
    this.markDirty();
    this.map.clear();
    this.nextInt = 0;
  }

  snapshotRaw(): { entries: Array<[PhpKey, any]>; nextInt: number } {
    this._tracked = true;
    this._dirty = false;
    this._shared = true;
    const entries: Array<[PhpKey, any]> = [];
    for (const [k, v] of this.map.entries()) {
      entries.push([k, v instanceof PhpArray ? v.clone() : v]);
    }
    return { entries, nextInt: this.nextInt };
  }

  restoreRaw(entries: Array<[PhpKey, any]>, nextInt: number): void {
    if (this._shared) {
      this.map = new Map();
      this._shared = false;
    } else {
      this.map.clear();
    }
    for (let i = 0; i < entries.length; i++) {
      const v = entries[i][1];
      this.map.set(entries[i][0], v instanceof PhpArray ? v.clone() : v);
    }
    this.nextInt = nextInt;
    this._dirty = false;
  }

  keys(): PhpKey[] {
    return Array.from(this.map.keys());
  }

  values(): any[] {
    return Array.from(this.map.values());
  }

  entries(): Array<[PhpKey, any]> {
    return Array.from(this.map.entries());
  }

  // Zero-allocation direct Map iterators for internal hot loops (array_merge, phpEq, foreach)
  rawKeys(): IterableIterator<PhpKey> {
    return this.map.keys();
  }

  rawValues(): IterableIterator<any> {
    return this.map.values();
  }

  rawEntries(): IterableIterator<[PhpKey, any]> {
    return this.map.entries();
  }

  // Fast unchecked insertion for brand-new untracked PhpArrays with already-normalized keys
  setFresh(k: PhpKey, v: any): void {
    if (typeof k === "number" && k >= this.nextInt) {
      this.nextInt = k + 1;
    }
    this.map.set(k, v);
  }

  pushFresh(v: any): void {
    this.map.set(this.nextInt++, v);
  }

  getRaw(k: PhpKey): any {
    return this.map.get(k);
  }

  hasRaw(k: PhpKey): boolean {
    return this.map.has(k);
  }

  clone(): PhpArray {
    this._shared = true;
    const copy = new PhpArray();
    copy.map = this.map;
    copy.nextInt = this.nextInt;
    copy._shared = true;
    return copy;
  }

  isList(): boolean {
    let i = 0;
    for (const k of this.map.keys()) {
      if (k !== i) return false;
      i++;
    }
    return true;
  }

  toPlain(): any {
    if (this.isList()) {
      const out: any[] = [];
      for (const v of this.map.values()) {
        out.push(v instanceof PhpArray ? v.toPlain() : v);
      }
      return out;
    }
    const obj: Record<string, any> = {};
    for (const [k, v] of this.map.entries()) {
      obj[String(k)] = v instanceof PhpArray ? v.toPlain() : v;
    }
    return obj;
  }

  [Symbol.iterator](): Iterator<any> {
    return this.map.values();
  }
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

// Zero-tuple-allocation literal indexed list builder: phpList(v0, v1, v2, ...)
export function phpList(...items: any[]): PhpArray {
  const a = new PhpArray();
  const len = items.length;
  for (let i = 0; i < len; i++) {
    a.pushFresh(items[i]);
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
