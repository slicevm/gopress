/**
 * @gopress/php-rt — Per-Request PHP Execution Context
 * Encapsulates output buffering, globals, constants, dynamic function/class registries,
 * and virtual-filesystem require_once/include_once over packed .cas modules.
 */

import { PhpArray, PhpGenerator, Ref, SlotRef, VarRef, deref, dirtyTrackerBox, isRef, phpArrKV, phpClone, phpIterKV, phpIterVals, phpList, phpMarkByRef, phpObj } from "./array.ts";
import { arrGetStr, arrIssetStr, arrSetStr, arrSetStrFresh, phpAdd, phpArrayIsset, phpArrayUnset, phpBool, phpCastObject, phpConcat, phpCount, phpEmpty, phpEq, phpFloat, phpGet, phpInt, phpIsArray, phpIsBool, phpIsInt, phpIsNull, phpIsObject, phpIsString, phpIsset, phpKeyExists, phpNum, phpPropEnsureArr, phpPropGet, phpPropIsset, phpPropSet, phpPropUnset, phpSet, phpSet2, phpSet3, phpSetPath, phpSetPropOwn, phpSetPropScalar, phpStr, phpStrictEq, phpVal } from "./coercion.ts";
import { buildPhpStdlib, formatPhpDate, phpUnserialize } from "./stdlib.ts";
import { installReflectionClasses } from "./reflection.ts";
import { installIntlExtension } from "./intl.ts";
import { jsProfOn, profCount } from "./prof.ts";

// SliceVM's SES Lockdown verifies after every request that no JS built-in intrinsic constructor
// or prototype was mutated (even with non-enumerable properties, even though Object.isExtensible()
// reports true inside the isolate). Never attach GoPress caches (__gp_io_cache, __gp_me_cache,
// __gp_init_statics, __gp_tracked) to any JS intrinsic.
const JS_INTRINSICS = new Set<any>([
  Object, Object.prototype,
  Array, Array.prototype,
  Function, Function.prototype,
  String, String.prototype,
  Number, Number.prototype,
  Boolean, Boolean.prototype,
  Symbol, Symbol.prototype,
  Date, Date.prototype,
  RegExp, RegExp.prototype,
  Error, Error.prototype,
  TypeError, TypeError.prototype,
  RangeError, RangeError.prototype,
  SyntaxError, SyntaxError.prototype,
  ReferenceError, ReferenceError.prototype,
  URIError, URIError.prototype,
  EvalError, EvalError.prototype,
  Map, Map.prototype,
  Set, Set.prototype,
  WeakMap, WeakMap.prototype,
  WeakSet, WeakSet.prototype,
  Promise, Promise.prototype,
  ArrayBuffer, ArrayBuffer.prototype,
  DataView, DataView.prototype,
  Int8Array, Uint8Array, Uint8ClampedArray,
  Int16Array, Uint16Array, Int32Array, Uint32Array,
  Float32Array, Float64Array,
  JSON, Math, Reflect, Proxy, globalThis,
]);

export function isJsIntrinsic(v: any): boolean {
  return JS_INTRINSICS.has(v);
}

export class PhpExitSignal {
  readonly code: number;
  constructor(code = 0) {
    this.code = code;
  }
}

export function phpClassOf(ctx: PhpContext, v: any): any {
  v = deref(v);
  if (typeof v === "string") return ctx.getClass(v);
  if (typeof v === "function") return v;
  if (v && typeof v === "object") return v.constructor;
  return null;
}

function findMethodOnTarget(target: any, mKey: string, name: string): { owner: any; fn: Function } | null {
  if (!target) return null;
  if (typeof target[mKey] === "function") return { owner: target, fn: target[mKey] };
  if (typeof target[name] === "function") return { owner: target, fn: target[name] };
  const targetM = mKey.toLowerCase();
  const targetRaw = name.toLowerCase();
  let proto = target;
  while (proto && proto !== Object.prototype && proto !== Function.prototype) {
    for (const k of Object.getOwnPropertyNames(proto)) {
      const low = k.toLowerCase();
      if ((low === targetM || low === targetRaw) && typeof target[k] === "function") {
        return { owner: target, fn: target[k] };
      }
    }
    proto = Object.getPrototypeOf(proto);
  }
  return null;
}

export function phpMethod(obj: any, name: string, args: any[], boundThis?: any): any {
  if (jsProfOn) profCount("php.phpMethod");
  obj = deref(obj);
  if (obj === null || obj === undefined) return null;
  const mKey = "__m_" + name;
  if (typeof obj[mKey] === "function") return obj[mKey](...args);
  if (typeof obj[name] === "function") return obj[name](...args);
  // PHP method names are case-insensitive; scan instance prototype chain first
  const instHit = findMethodOnTarget(obj, mKey, name);
  if (instHit) return instHit.fn.apply(instHit.owner, args);
  // In PHP, calling a static method on an instance ($this->staticFn() / $obj->staticFn()) is valid!
  if (typeof obj === "object" && typeof obj.constructor === "function" && obj.constructor !== Object) {
    const staticHit = findMethodOnTarget(obj.constructor, mKey, name);
    if (staticHit) return staticHit.fn.apply(staticHit.owner, args);
  }
  // In PHP, calling a non-static method via `self::fn()` / `static::fn()` / `Class::fn()` from inside
  // an instance method invokes the prototype method with the current `$this` receiver preserved!
  if (typeof obj === "function" && obj.prototype) {
    const recv = deref(boundThis);
    if (recv && typeof recv === "object") {
      const protoHit = findMethodOnTarget(obj.prototype, mKey, name);
      if (protoHit) return protoHit.fn.apply(recv, args);
    }
  }
  // PHP Magic Methods: __callStatic (when target is a class constructor) or __call (instance)
  if (typeof obj === "function") {
    const lowName = name.toLowerCase();
    if (lowName === "bindto") {
      const newThis = deref(args[0]);
      if (newThis && typeof newThis === "object") {
        return (...callArgs: any[]) => obj.apply(newThis, callArgs);
      }
      return obj;
    }
    if (lowName === "call") {
      const newThis = deref(args[0]);
      return obj.apply(newThis, args.slice(1));
    }
    if (typeof obj.__m___callStatic === "function") return obj.__m___callStatic(name, PhpArray.from(args));
    if (typeof obj.__callStatic === "function") return obj.__callStatic(name, PhpArray.from(args));
  } else {
    if (typeof obj.__m___call === "function") return obj.__m___call(name, PhpArray.from(args));
    if (typeof obj.__call === "function") return obj.__call(name, PhpArray.from(args));
  }
  return null;
}

// Closure-free fallback helper for direct method dispatch:
// `(obj.__m_foo ?? phpMethodFn(obj, "foo")).call(obj, ...args)` — only invoked on the ~0.1% slow path!
export function phpMethodFn(obj: any, name: string, boundThis?: any): (...args: any[]) => any {
  return (...args: any[]) => phpMethod(obj, name, args, boundThis);
}

/**
 * Resolves PHP `parent::method(...)` inside a trait method where JS `super` is statically bound
 * to Object.prototype instead of the adopting class's parent prototype.
 */
export function phpParentCall(self: any, name: string, args: any[]): any {
  self = deref(self);
  if (self === null || self === undefined) return null;
  const mKey = "__m_" + name;
  const targetM = mKey.toLowerCase();
  const targetRaw = name.toLowerCase();
  let cur = typeof self === "function" ? self : Object.getPrototypeOf(self);
  // Advance past the subclass prototype that defines/adopted this method to reach its parent prototype.
  while (cur && cur !== Object.prototype && cur !== Function.prototype) {
    const hasOwn = Object.getOwnPropertyNames(cur).some((k) => {
      const low = k.toLowerCase();
      return (low === targetM || low === targetRaw) && typeof cur[k] === "function";
    });
    cur = Object.getPrototypeOf(cur);
    if (hasOwn) break;
  }
  const hit = findMethodOnTarget(cur, mKey, name);
  if (hit) return hit.fn.apply(self, args);
  return null;
}

export function phpMethodHasByRef(obj: any, name: string, idx: number): boolean {
  obj = deref(obj);
  if (obj === null || obj === undefined) return false;
  const mKey = "__m_" + name;
  const fn = obj[mKey] ?? obj[name] ?? (typeof obj === "object" && obj.constructor ? (obj.constructor[mKey] ?? obj.constructor[name]) : null);
  if (typeof fn === "function" && fn.__php_byref instanceof Set) {
    return fn.__php_byref.has(idx);
  }
  return false;
}

export type PhpModuleFn = (ctx: PhpContext, currentFile: string, currentDir: string, __inc?: Record<string, any>) => any;

export class PhpContext {
  readonly globals: Map<string, Ref<any>> = new Map();
  readonly constants: Map<string, any> = new Map();
  readonly functions: Map<string, (...args: any[]) => any> = new Map();
  readonly _f: Record<string, (...args: any[]) => any> = Object.create(null);
  readonly classes: Map<string, any> = new Map();
  readonly modules: Map<string, PhpModuleFn> = new Map();
  readonly vfsPaths: Set<string> = new Set();
  readonly vfsDirs: Set<string> = new Set();
  lazyLoader: ((vfsPath: string) => PhpModuleFn | null) | null = null;
  readonly included: Set<string> = new Set();
  readonly vfsFiles: Map<string, string> = new Map();
  readonly autoloaders: any[] = [];
  private readonly autoloading: Set<string> = new Set();
  private readonly objectIds: WeakMap<object, number> = new WeakMap();
  private nextObjectId = 1;
  readonly responseHeaders: Array<{ name: string; value: string }> = [];
  responseStatusCode = 200;
  rawInputBody = "";

  private obStack: string[] = [""];

  constructor() {
    const std = buildPhpStdlib(
      (cb, args) => this.callCallable(cb, args),
      (kind, sample) => {
        if (kind === "random") this._purityUsedRandom = true;
        else if (kind === "date") {
          if (sample && sample.length >= 2) {
            if (this._purityDateVals.length < 16 && !this._purityDateVals.includes(sample)) {
              this._purityDateVals.push(sample);
            }
          } else {
            this._purityUsedDate = true;
          }
        }
      },
      (cb) => this.resolveCallable(cb),
    );
    for (const [name, fn] of Object.entries(std)) {
      const low = name.toLowerCase();
      this.functions.set(low, fn);
      this._f[low] = fn;
    }

    // Context-aware PHP built-ins
    this.defineFn("define", (name: string, val: any) => {
      const k = phpStr(name);
      if (this.constants.has(k)) return false;
      this.constants.set(k, val);
      return true;
    });
    this.defineFn("defined", (name: string) => this.constants.has(phpStr(name)));
    this.defineFn("constant", (name: string) => this.constants.get(phpStr(name)) ?? null);
    this.defineFn("unserialize", (s: any, opts?: any) => {
      let allowedClasses: boolean | string[] | undefined;
      if (opts instanceof PhpArray && opts.has("allowed_classes")) {
        const ac = opts.get("allowed_classes");
        allowedClasses = ac instanceof PhpArray ? ac.values().map(phpStr) : phpBool(ac);
      }
      const res = phpUnserialize(phpStr(s), {
        allowedClasses,
        classResolver: (clsName) => this.getClass(clsName, true),
      });
      return res.ok ? res.value : false;
    });
    this.defineFn("function_exists", (name: string) => this.functions.has(phpStr(name).replace(/^\\+/, "").toLowerCase()));
    this.defineFn("class_exists", (name: string, autoload = true) => Boolean(this.getClass(phpStr(name), Boolean(autoload))));
    this.defineFn("interface_exists", (name: string, autoload = true) => Boolean(this.getClass(phpStr(name), Boolean(autoload))));
    this.defineFn("trait_exists", (name: string, autoload = true) => Boolean(this.getClass(phpStr(name), Boolean(autoload))));
    this.defineFn("spl_autoload_register", (cb?: any, _throw = true, prepend = false) => {
      if (!cb) return true;
      if (prepend) this.autoloaders.unshift(cb);
      else this.autoloaders.push(cb);
      return true;
    });
    this.defineFn("spl_autoload_unregister", (cb?: any) => {
      const idx = this.autoloaders.indexOf(cb);
      if (idx >= 0) {
        this.autoloaders.splice(idx, 1);
        return true;
      }
      return false;
    });
    this.defineFn("spl_autoload_functions", () => PhpArray.from(this.autoloaders));
    this.defineFn("spl_object_id", (obj: any) => {
      obj = deref(obj);
      if (!obj || (typeof obj !== "object" && typeof obj !== "function")) return 0;
      let id = this.objectIds.get(obj);
      if (!id) {
        id = this.nextObjectId++;
        this.objectIds.set(obj, id);
      }
      return id;
    });
    this.defineFn("spl_object_hash", (obj: any) => {
      const id = this.callFn("spl_object_id", [obj]);
      return String(id).padStart(32, "0");
    });
    this.defineFn("get_class_methods", (objOrCls: any) => {
      objOrCls = deref(objOrCls);
      const cls = typeof objOrCls === "string" ? this.getClass(objOrCls, true) : typeof objOrCls === "function" ? objOrCls : objOrCls?.constructor;
      if (!cls) return null;
      const seen = new Set<string>();
      const out: string[] = [];
      const addName = (raw: string) => {
        if (!raw || raw === "constructor" || raw === "__php_init_props") return;
        const clean = raw.startsWith("__m_") ? raw.slice(4) : raw;
        if (!clean || clean.startsWith("__php_") || clean.startsWith("__gp_")) return;
        const low = clean.toLowerCase();
        if (!seen.has(low)) {
          seen.add(low);
          out.push(clean);
        }
      };
      let cur: any = cls;
      while (cur && cur !== Function.prototype && cur !== Object.prototype) {
        if (cur.__php_meta?.m && typeof cur.__php_meta.m === "object") {
          for (const [mName, info] of Object.entries<any>(cur.__php_meta.m)) {
            // Public methods (exclude private 4 / protected 2 when inspected externally, include public 1 or unspecified)
            const flags = Number(info?.[0] ?? 1);
            if ((flags & 4) === 0 && (flags & 2) === 0) addName(mName);
          }
        }
        if (cur.prototype) {
          for (const k of Object.getOwnPropertyNames(cur.prototype)) {
            if (typeof cur.prototype[k] === "function") addName(k);
          }
        }
        for (const k of Object.getOwnPropertyNames(cur)) {
          if (k.startsWith("__m_") && typeof cur[k] === "function") addName(k);
        }
        cur = Object.getPrototypeOf(cur);
      }
      return PhpArray.from(out);
    });
    this.defineFn("class_implements", (objOrCls: any, autoload = true) => {
      objOrCls = deref(objOrCls);
      const ctor = typeof objOrCls === "string" ? this.getClass(objOrCls, Boolean(autoload)) : objOrCls?.constructor;
      if (!ctor) return false;
      const out = new PhpArray();
      const seen = new Set<string>();
      const collect = (c: any) => {
        let cur = c;
        while (cur && cur !== Function.prototype && cur !== Object.prototype) {
          const ifaces: string[] = Array.isArray(cur.__php_meta?.i) ? cur.__php_meta.i : [];
          for (const iface of ifaces) {
            const clean = iface.replace(/^\\+/, "");
            const low = clean.toLowerCase();
            if (!seen.has(low)) {
              seen.add(low);
              out.set(clean, clean);
              const ic = this.classes.get(low);
              if (ic) collect(ic);
            }
          }
          cur = Object.getPrototypeOf(cur);
        }
      };
      collect(ctor);
      return out;
    });
    this.defineFn("class_parents", (objOrCls: any, autoload = true) => {
      objOrCls = deref(objOrCls);
      const ctor = typeof objOrCls === "string" ? this.getClass(objOrCls, Boolean(autoload)) : objOrCls?.constructor;
      if (!ctor) return false;
      const out = new PhpArray();
      let cur = Object.getPrototypeOf(ctor);
      while (cur && cur !== Function.prototype && cur !== Object.prototype) {
        const name = cur.__php_meta?.n || cur.name;
        if (name) out.set(name, name);
        cur = Object.getPrototypeOf(cur);
      }
      return out;
    });
    this.defineFn("class_uses", () => new PhpArray());
    this.defineFn("class_alias", (orig: string, alias: string) => {
      const cls = this.getClass(phpStr(orig), true);
      if (!cls) return false;
      this.defineClass(phpStr(alias), cls);
      return true;
    });
    this.defineFn("get_class", (obj?: any) => {
      obj = deref(obj);
      if (!obj || typeof obj !== "object" || obj instanceof PhpArray || Array.isArray(obj)) return false;
      if (obj.constructor?.__php_meta?.n) return obj.constructor.__php_meta.n;
      if (!obj.constructor || obj.constructor === Object || obj.constructor === this.classes.get("stdclass")) return "stdClass";
      for (const [k, c] of this.classes.entries()) {
        if (obj.constructor === c) return k;
      }
      return obj.constructor?.name ?? "stdClass";
    });
    this.defineFn("get_parent_class", (objOrCls?: any) => {
      objOrCls = deref(objOrCls);
      const ctor = typeof objOrCls === "string" ? this.getClass(objOrCls, true) : objOrCls?.constructor;
      if (!ctor) return false;
      const parent = Object.getPrototypeOf(ctor);
      if (!parent || parent === Function.prototype || parent === Object.prototype) return false;
      for (const [k, c] of this.classes.entries()) {
        if (c === parent) return k;
      }
      return false;
    });
    this.defineFn("is_a", (objOrCls: any, className: string, allowString = false) => {
      objOrCls = deref(objOrCls);
      const targetName = phpStr(className).replace(/^\\+/, "");
      if (typeof objOrCls === "string") {
        if (!allowString) return false;
        const src = this.getClass(objOrCls, true);
        if (!src) return false;
        return this.classMatchesOrImplements(src, targetName, true);
      }
      return this.isInstanceOf(objOrCls, targetName);
    });
    this.defineFn("is_subclass_of", (objOrCls: any, className: string, allowString = true) => {
      objOrCls = deref(objOrCls);
      const targetName = phpStr(className).replace(/^\\+/, "");
      const targetLow = targetName.toLowerCase();
      if (typeof objOrCls === "string") {
        if (!allowString) return false;
        const src = this.getClass(objOrCls, true);
        if (!src) return false;
        const srcName = (src.__php_meta?.n || src.name || "").replace(/^\\+/, "").toLowerCase();
        if (srcName === targetLow) return false;
        return this.classMatchesOrImplements(src, targetName, true);
      }
      if (!objOrCls || typeof objOrCls !== "object") return false;
      const ctor = objOrCls.constructor;
      const srcName = (ctor?.__php_meta?.n || ctor?.name || "").replace(/^\\+/, "").toLowerCase();
      if (srcName === targetLow) return false;
      return this.isInstanceOf(objOrCls, targetName);
    });
    this.defineFn("get_object_vars", (obj: any) => {
      obj = deref(obj);
      if (!obj || typeof obj !== "object") return new PhpArray();
      if (obj instanceof PhpArray) return obj.clone();
      const out = new PhpArray();
      for (const [k, v] of Object.entries(obj)) {
        if (k.startsWith("__php_") || k.startsWith("__gp_") || k.startsWith("__m_")) continue;
        if (typeof v === "function") continue;
        out.set(k, v);
      }
      return out;
    });
    this.defineFn("phpversion", () => "8.4.11");
    this.defineFn("php_sapi_name", () => phpStr(this.constants.get("PHP_SAPI") ?? "fpm-fcgi"));
    this.defineFn("headers_sent", () => false);
    this.defineFn("header", (hdr: string, replace = true, responseCode = 0) => {
      const s = phpStr(hdr).trim();
      const rc = Number(responseCode) || 0;
      if (rc > 0) this.responseStatusCode = rc;
      const statusMatch = /^HTTP\/[0-9.]+\s+(\d{3})/i.exec(s);
      if (statusMatch) {
        this.responseStatusCode = Number(statusMatch[1]) || 200;
        return;
      }
      const idx = s.indexOf(":");
      if (idx > 0) {
        const name = s.slice(0, idx).trim();
        const value = s.slice(idx + 1).trim();
        const low = name.toLowerCase();
        if (phpBool(replace) && low !== "set-cookie") {
          for (let i = this.responseHeaders.length - 1; i >= 0; i--) {
            if (this.responseHeaders[i].name.toLowerCase() === low) {
              this.responseHeaders.splice(i, 1);
            }
          }
        }
        this.responseHeaders.push({ name, value });
      }
    });
    this.defineFn("header_remove", (name?: string) => {
      if (name === undefined || name === null) {
        this.responseHeaders.length = 0;
        return;
      }
      const low = phpStr(name).toLowerCase();
      for (let i = this.responseHeaders.length - 1; i >= 0; i--) {
        if (this.responseHeaders[i].name.toLowerCase() === low) {
          this.responseHeaders.splice(i, 1);
        }
      }
    });
    this.defineFn("headers_list", () => PhpArray.from(this.responseHeaders.map((h) => `${h.name}: ${h.value}`)));
    this.defineFn("http_response_code", (code?: any) => {
      const prev = this.responseStatusCode;
      if (code !== undefined && code !== null) this.responseStatusCode = Number(code) || 200;
      return prev;
    });
    const emitSetCookie = (raw: boolean, name: string, value = "", expiresOrOpts: any = 0, path = "", domain = "", secure = false, httponly = false) => {
      const n = phpStr(name).trim();
      if (!n) return false;
      let val = phpStr(value);
      let expires = 0;
      let cPath = phpStr(path);
      let cDomain = phpStr(domain);
      let cSecure = phpBool(secure);
      let cHttpOnly = phpBool(httponly);
      let cSameSite = "";
      const opts = deref(expiresOrOpts);
      if (opts instanceof PhpArray) {
        expires = Number(opts.get("expires") ?? 0) || 0;
        cPath = phpStr(opts.get("path") ?? "");
        cDomain = phpStr(opts.get("domain") ?? "");
        cSecure = phpBool(opts.get("secure") ?? false);
        cHttpOnly = phpBool(opts.get("httponly") ?? false);
        cSameSite = phpStr(opts.get("samesite") ?? "");
      } else {
        expires = Number(opts) || 0;
      }
      const encodedVal = raw ? val : encodeURIComponent(val);
      const parts = [`${n}=${encodedVal}`];
      if (val === "") {
        parts.push("Expires=Thu, 01 Jan 1970 00:00:01 GMT");
        parts.push("Max-Age=0");
      } else if (expires > 0) {
        const dt = new Date(expires * 1000);
        if (!Number.isNaN(dt.getTime())) {
          parts.push(`Expires=${dt.toUTCString()}`);
          const maxAge = Math.max(0, Math.floor(expires - Date.now() / 1000));
          parts.push(`Max-Age=${maxAge}`);
        }
      }
      if (cPath) parts.push(`Path=${cPath}`);
      if (cDomain) parts.push(`Domain=${cDomain}`);
      if (cSecure) parts.push("Secure");
      if (cHttpOnly) parts.push("HttpOnly");
      if (cSameSite) parts.push(`SameSite=${cSameSite}`);
      this.responseHeaders.push({ name: "Set-Cookie", value: parts.join("; ") });
      return true;
    };
    this.defineFn("setcookie", (name: string, value = "", expOrOpts: any = 0, path = "", domain = "", secure = false, httponly = false) =>
      emitSetCookie(false, name, value, expOrOpts, path, domain, secure, httponly)
    );
    this.defineFn("setrawcookie", (name: string, value = "", expOrOpts: any = 0, path = "", domain = "", secure = false, httponly = false) =>
      emitSetCookie(true, name, value, expOrOpts, path, domain, secure, httponly)
    );
    const phpIniValues = new Map<string, string>([
      ["memory_limit", "256M"],
      ["post_max_size", "64M"],
      ["upload_max_filesize", "64M"],
      ["max_input_vars", "3000"],
      ["max_execution_time", "300"],
      ["max_input_time", "300"],
      ["default_charset", "UTF-8"],
      ["date.timezone", "UTC"],
      ["display_errors", "0"],
      ["file_uploads", "1"],
    ]);
    this.defineFn("ini_get", (option: any) => phpIniValues.get(phpStr(option).toLowerCase()) ?? "");
    this.defineFn("ini_set", (option: any, value: any) => {
      const k = phpStr(option).toLowerCase();
      const prev = phpIniValues.get(k) ?? "";
      phpIniValues.set(k, phpStr(value));
      return prev;
    });
    this.defineFn("extension_loaded", (ext: string) => ["json", "pcre", "mbstring", "ctype", "filter", "hash", "spl", "date", "gd", "zip", "intl"].includes(phpStr(ext).toLowerCase()));
    this.defineFn("get_loaded_extensions", () => PhpArray.from(["Core", "standard", "json", "pcre", "mbstring", "ctype", "filter", "hash", "SPL", "date", "gd", "zip", "intl"]));
    this.defineFn("error_log", (msg: any) => {
      if (typeof console !== "undefined" && typeof console.error === "function") {
        console.error("[php]", phpStr(msg));
      }
      return true;
    });
    this.defineFn("trigger_error", () => true);

    // Core Built-in PHP Classes
    class PhpStdClass {
      static __php_meta = { n: "stdClass" };
      [key: string]: any;
    }
    class PhpException extends Error {
      code: number;
      previous: any = null;
      constructor(message = "", code = 0, previous: any = null) {
        super(phpStr(message));
        this.code = Number(code) || 0;
        this.previous = previous;
      }
      __m___construct(message = "", code = 0, previous: any = null) {
        this.message = phpStr(message);
        this.code = Number(code) || 0;
        this.previous = previous;
      }
      getMessage() { return this.message; }
      getCode() { return this.code; }
      getPrevious() { return this.previous; }
      getFile() { return ""; }
      getLine() { return 0; }
      getTrace() { return new PhpArray(); }
      getTraceAsString() { return this.stack ?? ""; }
    }
    const parsePhpDateArg = (time: any): Date => {
      const s = phpStr(time).trim();
      if (!s || s === "now") return new Date();
      if (s.startsWith("@")) {
        const ts = Number(s.slice(1));
        if (!Number.isNaN(ts)) return new Date(ts * 1000);
      }
      const d = new Date(s.replace(" ", "T") + (s.includes("T") || s.endsWith("Z") || /[+-]\d{2}:?\d{2}$/.test(s) ? "" : "Z"));
      return Number.isNaN(d.getTime()) ? new Date() : d;
    };
    class PhpDateTimeZone {
      name: string;
      constructor(tz = "UTC") { this.name = phpStr(tz) || "UTC"; }
      __m___construct(tz = "UTC") { this.name = phpStr(tz) || "UTC"; }
      getName() { return this.name; }
      getOffset() { return 0; }
    }
    class PhpDateInterval {
      y = 0; m = 0; d = 0; h = 0; i = 0; s = 0; f = 0; invert = 0; days: number | false = false;
      constructor(spec = "P0D") { this.parseSpec(phpStr(spec)); }
      __m___construct(spec = "P0D") { this.parseSpec(phpStr(spec)); }
      private parseSpec(spec: string) {
        const m = /^P(?:(\d+)Y)?(?:(\d+)M)?(?:(\d+)W)?(?:(\d+)D)?(?:T(?:(\d+)H)?(?:(\d+)M)?(?:(\d+)S)?)?$/i.exec(spec.trim());
        if (m) {
          this.y = Number(m[1] || 0);
          this.m = Number(m[2] || 0);
          this.d = Number(m[3] || 0) * 7 + Number(m[4] || 0);
          this.h = Number(m[5] || 0);
          this.i = Number(m[6] || 0);
          this.s = Number(m[7] || 0);
        }
      }
      format(fmt: string): string {
        return phpStr(fmt)
          .replace(/%Y/g, String(this.y).padStart(2, "0")).replace(/%y/g, String(this.y))
          .replace(/%M/g, String(this.m).padStart(2, "0")).replace(/%m/g, String(this.m))
          .replace(/%D/g, String(this.d).padStart(2, "0")).replace(/%d/g, String(this.d))
          .replace(/%H/g, String(this.h).padStart(2, "0")).replace(/%h/g, String(this.h))
          .replace(/%I/g, String(this.i).padStart(2, "0")).replace(/%i/g, String(this.i))
          .replace(/%S/g, String(this.s).padStart(2, "0")).replace(/%s/g, String(this.s))
          .replace(/%a/g, String(this.days === false ? this.d : this.days))
          .replace(/%R/g, this.invert ? "-" : "+").replace(/%r/g, this.invert ? "-" : "")
          .replace(/%%/g, "%");
      }
      static createFromDateString(str: string) {
        const iv = new PhpDateInterval("P0D");
        const m = /([+-]?\d+)\s*(year|month|week|day|hour|minute|second)s?/i.exec(phpStr(str));
        if (m) {
          let n = Number(m[1]) || 0;
          if (n < 0) { iv.invert = 1; n = -n; }
          const u = m[2].toLowerCase();
          if (u === "year") iv.y = n;
          else if (u === "month") iv.m = n;
          else if (u === "week") iv.d = n * 7;
          else if (u === "day") iv.d = n;
          else if (u === "hour") iv.h = n;
          else if (u === "minute") iv.i = n;
          else if (u === "second") iv.s = n;
        }
        return iv;
      }
    }
    const applyDateInterval = (base: Date, iv: any, sign: 1 | -1): Date => {
      const d = new Date(base.getTime());
      if (!iv || typeof iv !== "object") return d;
      const eff = iv.invert ? -sign : sign;
      const y = Number(iv.y || 0) * eff;
      const m = Number(iv.m || 0) * eff;
      const day = Number(iv.d || 0) * eff;
      const h = Number(iv.h || 0) * eff;
      const min = Number(iv.i || 0) * eff;
      const sec = Number(iv.s || 0) * eff;
      if (y) d.setUTCFullYear(d.getUTCFullYear() + y);
      if (m) d.setUTCMonth(d.getUTCMonth() + m);
      if (day) d.setUTCDate(d.getUTCDate() + day);
      if (h) d.setUTCHours(d.getUTCHours() + h);
      if (min) d.setUTCMinutes(d.getUTCMinutes() + min);
      if (sec) d.setUTCSeconds(d.getUTCSeconds() + sec);
      return d;
    };
    const applyPhpModify = (base: Date, spec: string): Date => {
      const d = new Date(base.getTime());
      const raw = spec.trim().toLowerCase();
      if (!raw) return d;
      const rel = /^([+-]?\d+)\s*(second|minute|hour|day|week|month|year)s?/i.exec(raw);
      if (rel) {
        const n = Number(rel[1]) || 0;
        const unit = rel[2].toLowerCase();
        if (unit === "second") d.setUTCSeconds(d.getUTCSeconds() + n);
        else if (unit === "minute") d.setUTCMinutes(d.getUTCMinutes() + n);
        else if (unit === "hour") d.setUTCHours(d.getUTCHours() + n);
        else if (unit === "day") d.setUTCDate(d.getUTCDate() + n);
        else if (unit === "week") d.setUTCDate(d.getUTCDate() + n * 7);
        else if (unit === "month") d.setUTCMonth(d.getUTCMonth() + n);
        else if (unit === "year") d.setUTCFullYear(d.getUTCFullYear() + n);
        return d;
      }
      if (raw === "first day of this month") { d.setUTCDate(1); return d; }
      if (raw === "last day of this month") { d.setUTCMonth(d.getUTCMonth() + 1, 0); return d; }
      if (raw === "first day of previous month" || raw === "first day of last month") { d.setUTCMonth(d.getUTCMonth() - 1, 1); return d; }
      if (raw === "last day of previous month" || raw === "last day of last month") { d.setUTCDate(0); return d; }
      if (raw === "first day of next month") { d.setUTCMonth(d.getUTCMonth() + 1, 1); return d; }
      if (raw === "last day of next month") { d.setUTCMonth(d.getUTCMonth() + 2, 0); return d; }
      if (raw === "midnight") { d.setUTCHours(0, 0, 0, 0); return d; }
      if (raw === "tomorrow") { d.setUTCDate(d.getUTCDate() + 1); d.setUTCHours(0, 0, 0, 0); return d; }
      if (raw === "yesterday") { d.setUTCDate(d.getUTCDate() - 1); d.setUTCHours(0, 0, 0, 0); return d; }
      const dayNames = ["sunday", "monday", "tuesday", "wednesday", "thursday", "friday", "saturday"];
      const wk = /^(this|next|last|previous)\s+(?:week\s+)?(sunday|monday|tuesday|wednesday|thursday|friday|saturday)$/.exec(raw);
      if (wk) {
        const targetDow = dayNames.indexOf(wk[2]);
        const curDow = d.getUTCDay();
        let delta = targetDow - curDow;
        if (wk[1] === "last" || wk[1] === "previous") { if (delta >= 0) delta -= 7; }
        else if (wk[1] === "next") { if (delta <= 0) delta += 7; }
        else if (wk[1] === "this" && targetDow === 0 && curDow !== 0) { delta += 7; }
        d.setUTCDate(d.getUTCDate() + delta);
        return d;
      }
      return d;
    };
    class PhpDateTime {
      static ATOM = "Y-m-d\\TH:i:sP";
      static ISO8601 = "Y-m-d\\TH:i:sO";
      static RFC3339 = "Y-m-d\\TH:i:sP";
      static RFC2822 = "D, d M Y H:i:s O";
      date: Date;
      tz: PhpDateTimeZone;
      constructor(time = "now", tz?: any) {
        this.date = time instanceof Date ? new Date(time.getTime()) : parsePhpDateArg(time);
        this.tz = tz instanceof PhpDateTimeZone ? tz : new PhpDateTimeZone("UTC");
      }
      __m___construct(time = "now", tz?: any) {
        this.date = time instanceof Date ? new Date(time.getTime()) : parsePhpDateArg(time);
        this.tz = tz instanceof PhpDateTimeZone ? tz : new PhpDateTimeZone("UTC");
      }
      __m___clone() { this.date = new Date(this.date.getTime()); }
      valueOf() { return this.date.getTime(); }
      getTimestamp() { return Math.floor(this.date.getTime() / 1000); }
      setTimestamp(ts: any) { this.date = new Date((Number(ts) || 0) * 1000); return this; }
      format(fmt: string) { return formatPhpDate(phpStr(fmt), this.date, true); }
      getOffset() { return 0; }
      getTimezone() { return this.tz; }
      setTimezone(tz: any) { if (tz instanceof PhpDateTimeZone) this.tz = tz; return this; }
      add(interval: any) { this.date = applyDateInterval(this.date, interval, 1); return this; }
      sub(interval: any) { this.date = applyDateInterval(this.date, interval, -1); return this; }
      modify(spec: string) { this.date = applyPhpModify(this.date, phpStr(spec)); return this; }
      diff(other: any, absolute = false) {
        const iv = new PhpDateInterval("P0D");
        const otherMs = other && other.date instanceof Date ? other.date.getTime() : this.date.getTime();
        let diffSec = Math.floor((otherMs - this.date.getTime()) / 1000);
        if (diffSec < 0) { iv.invert = absolute ? 0 : 1; diffSec = -diffSec; }
        iv.days = Math.floor(diffSec / 86400);
        iv.d = iv.days;
        const rem = diffSec % 86400;
        iv.h = Math.floor(rem / 3600);
        iv.i = Math.floor((rem % 3600) / 60);
        iv.s = rem % 60;
        return iv;
      }
      setDate(y: any, m: any, d: any) { this.date.setUTCFullYear(Number(y), Number(m) - 1, Number(d)); return this; }
      setTime(h: any, i: any, s: any = 0) { this.date.setUTCHours(Number(h), Number(i), Number(s), 0); return this; }
      static createFromFormat(fmt: string, time: any, tz?: any) {
        const f = phpStr(fmt).trim();
        const t = phpStr(time).trim();
        if (f === "U" || f === "!U") {
          const ts = Number(t);
          return new PhpDateTime(new Date((Number.isFinite(ts) ? ts : 0) * 1000), tz);
        }
        return new PhpDateTime(t, tz);
      }
      static createFromImmutable(imm: any) {
        return new PhpDateTime(imm?.date instanceof Date ? imm.date : "now", imm?.tz);
      }
    }
    class PhpDateTimeImmutable extends PhpDateTime {
      private _cloneWith(d: Date, tz?: PhpDateTimeZone) { return new PhpDateTimeImmutable(d, tz ?? this.tz); }
      setTimestamp(ts: any) { return this._cloneWith(new Date((Number(ts) || 0) * 1000)); }
      setTimezone(tz: any) { return this._cloneWith(new Date(this.date.getTime()), tz instanceof PhpDateTimeZone ? tz : this.tz); }
      add(interval: any) { return this._cloneWith(applyDateInterval(this.date, interval, 1)); }
      sub(interval: any) { return this._cloneWith(applyDateInterval(this.date, interval, -1)); }
      modify(spec: string) { return this._cloneWith(applyPhpModify(this.date, phpStr(spec))); }
      setDate(y: any, m: any, d: any) { const nd = new Date(this.date.getTime()); nd.setUTCFullYear(Number(y), Number(m) - 1, Number(d)); return this._cloneWith(nd); }
      setTime(h: any, i: any, s: any = 0) { const nd = new Date(this.date.getTime()); nd.setUTCHours(Number(h), Number(i), Number(s), 0); return this._cloneWith(nd); }
      static createFromFormat(fmt: string, time: any, tz?: any) {
        const dt = PhpDateTime.createFromFormat(fmt, time, tz);
        return new PhpDateTimeImmutable(dt.date, dt.tz);
      }
      static createFromMutable(mut: any) {
        return new PhpDateTimeImmutable(mut?.date instanceof Date ? mut.date : "now", mut?.tz);
      }
    }
    this.defineClass("stdClass", PhpStdClass);
    this.defineClass("Exception", PhpException);
    this.defineClass("RuntimeException", PhpException);
    this.defineClass("InvalidArgumentException", PhpException);
    this.defineClass("LogicException", PhpException);
    this.defineClass("BadFunctionCallException", PhpException);
    this.defineClass("BadMethodCallException", PhpException);
    this.defineClass("DomainException", PhpException);
    this.defineClass("LengthException", PhpException);
    this.defineClass("OutOfRangeException", PhpException);
    this.defineClass("OutOfBoundsException", PhpException);
    this.defineClass("OverflowException", PhpException);
    this.defineClass("RangeException", PhpException);
    this.defineClass("UnderflowException", PhpException);
    this.defineClass("UnexpectedValueException", PhpException);
    this.defineClass("Error", PhpException);
    this.defineClass("TypeError", PhpException);
    this.defineClass("ValueError", PhpException);
    this.defineClass("ArgumentCountError", PhpException);
    this.defineClass("ArithmeticError", PhpException);
    this.defineClass("DivisionByZeroError", PhpException);
    this.defineClass("AssertionError", PhpException);
    this.defineClass("ParseError", PhpException);
    this.defineClass("CompileError", PhpException);
    this.defineClass("Throwable", PhpException);
    this.defineClass("DateInterval", PhpDateInterval);
    this.defineClass("DateTimeZone", PhpDateTimeZone);
    this.defineClass("DateTime", PhpDateTime);
    this.defineClass("DateTimeImmutable", PhpDateTimeImmutable);

    // Core PHP Standard Interfaces (registered so interface_exists / instanceof / ReflectionClass work)
    const defineStdInterface = (name: string, parents: string[] = []) => {
      class StdIface {}
      (StdIface as any).__php_meta = { n: name, p: "", i: parents, f: 0, isIface: 1, file: "", m: {}, pr: {} };
      this.defineClass(name, StdIface);
    };
    defineStdInterface("Traversable");
    defineStdInterface("Iterator", ["Traversable"]);
    defineStdInterface("IteratorAggregate", ["Traversable"]);
    defineStdInterface("OuterIterator", ["Iterator"]);
    defineStdInterface("SeekableIterator", ["Iterator"]);
    defineStdInterface("ArrayAccess");
    defineStdInterface("Countable");
    defineStdInterface("JsonSerializable");
    defineStdInterface("Stringable");
    defineStdInterface("Serializable");
    defineStdInterface("Reflector");
    defineStdInterface("UnitEnum");
    defineStdInterface("BackedEnum", ["UnitEnum"]);

    // Core SPL Data Structures: ArrayIterator, ArrayObject, SplObjectStorage
    class PhpArrayIterator {
      static __php_meta = { n: "ArrayIterator", p: "", i: ["SeekableIterator", "ArrayAccess", "Countable"], f: 0, file: "", m: {}, pr: {} };
      private data: PhpArray;
      private keys: Array<string | number> = [];
      private pos = 0;
      constructor(arr: any = new PhpArray()) {
        this.data = arr instanceof PhpArray ? arr : PhpArray.from(deref(arr));
        this.rewind();
      }
      rewind() { this.keys = this.data.keys(); this.pos = 0; }
      valid() { return this.pos < this.keys.length; }
      current() { return this.data.get(this.keys[this.pos]); }
      key() { return this.keys[this.pos] ?? null; }
      next() { this.pos++; }
      seek(p: number) { this.pos = Number(p) || 0; }
      count() { return this.data.length; }
      offsetExists(k: any) { return this.data.has(k); }
      offsetGet(k: any) { return this.data.get(k); }
      offsetSet(k: any, v: any) { this.data.set(k, v); }
      offsetUnset(k: any) { this.data.unset(k); }
      getArrayCopy() { return this.data.clone(); }
    }
    class PhpArrayObject {
      static __php_meta = { n: "ArrayObject", p: "", i: ["IteratorAggregate", "ArrayAccess", "Countable"], f: 0, file: "", m: {}, pr: {} };
      private data: PhpArray;
      constructor(arr: any = new PhpArray()) {
        this.data = arr instanceof PhpArray ? arr : PhpArray.from(deref(arr));
      }
      getIterator() { return new PhpArrayIterator(this.data); }
      count() { return this.data.length; }
      offsetExists(k: any) { return this.data.has(k); }
      offsetGet(k: any) { return this.data.get(k); }
      offsetSet(k: any, v: any) { this.data.set(k, v); }
      offsetUnset(k: any) { this.data.unset(k); }
      append(v: any) { this.data.push(v); }
      getArrayCopy() { return this.data.clone(); }
      exchangeArray(arr: any) {
        const old = this.data;
        this.data = arr instanceof PhpArray ? arr : PhpArray.from(deref(arr));
        return old;
      }
    }
    class PhpSplObjectStorage {
      static __php_meta = { n: "SplObjectStorage", p: "", i: ["Countable", "Iterator", "ArrayAccess"], f: 0, file: "", m: {}, pr: {} };
      private store = new Map<any, any>();
      private items: any[] = [];
      private pos = 0;
      attach(obj: any, info: any = null) { this.store.set(deref(obj), info); }
      detach(obj: any) { this.store.delete(deref(obj)); }
      contains(obj: any) { return this.store.has(deref(obj)); }
      count() { return this.store.size; }
      rewind() { this.items = Array.from(this.store.keys()); this.pos = 0; }
      valid() { return this.pos < this.items.length; }
      current() { return this.items[this.pos]; }
      key() { return this.pos; }
      next() { this.pos++; }
      getInfo() { return this.store.get(this.items[this.pos]) ?? null; }
      setInfo(info: any) { if (this.pos < this.items.length) this.store.set(this.items[this.pos], info); }
      offsetExists(obj: any) { return this.contains(obj); }
      offsetGet(obj: any) { return this.store.get(deref(obj)); }
      offsetSet(obj: any, info: any = null) { this.attach(obj, info); }
      offsetUnset(obj: any) { this.detach(obj); }
    }
    this.defineClass("ArrayIterator", PhpArrayIterator);
    this.defineClass("ArrayObject", PhpArrayObject);
    this.defineClass("SplObjectStorage", PhpSplObjectStorage);

    // Install PHP Reflection API (ReflectionClass, ReflectionMethod, ReflectionParameter, etc.)
    installReflectionClasses(this);
    // Install zero-IPC PHP intl extension (NumberFormatter, IntlDateFormatter, Collator, Normalizer, Locale, IDNA)
    installIntlExtension(this);
    this.defineFn("method_exists", (obj: any, method: string) => {
      obj = deref(obj);
      if (obj === null || obj === undefined) return false;
      const m = typeof method === "string" ? method : phpStr(method);
      const mKey = "__m_" + m;
      const t = typeof obj;
      if (t === "object") {
        // Ultra-fast monomorphic own/prototype exact-case check (95%+ hit rate, 0 prototype walks!)
        if (typeof obj[mKey] === "function" || typeof obj[m] === "function") return true;
        const ctor = obj.constructor;
        if (ctor && !JS_INTRINSICS.has(ctor)) {
          let meCache: Map<string, boolean> | undefined = Object.prototype.hasOwnProperty.call(ctor, "__gp_me_cache")
            ? ctor.__gp_me_cache
            : undefined;
          if (meCache) {
            const hit = meCache.get(m);
            if (hit !== undefined) return hit;
          }
          const found = Boolean(findMethodOnTarget(obj, mKey, m) || findMethodOnTarget(ctor, mKey, m));
          if (!meCache) {
            meCache = new Map<string, boolean>();
            try {
              Object.defineProperty(ctor, "__gp_me_cache", { value: meCache, enumerable: false, configurable: true });
            } catch {}
          }
          meCache.set(m, found);
          return found;
        }
        return Boolean(findMethodOnTarget(obj, mKey, m));
      }
      if (t === "string") {
        const cls = this.getClass(obj, true);
        if (!cls) return false;
        if (typeof cls[mKey] === "function" || typeof cls[m] === "function") return true;
        if (cls.prototype && (typeof cls.prototype[mKey] === "function" || typeof cls.prototype[m] === "function")) return true;
        return Boolean(findMethodOnTarget(cls, mKey, m) || findMethodOnTarget(cls.prototype, mKey, m));
      }
      if (t === "function") {
        if (typeof obj[mKey] === "function" || typeof obj[m] === "function") return true;
        return Boolean(findMethodOnTarget(obj, mKey, m));
      }
      return false;
    });
    this.defineFn("is_callable", (v: any, syntaxOnly = false) => {
      const d = deref(v);
      const syn = phpBool(syntaxOnly);
      if (typeof d === "function") return true;
      if (typeof d === "string") {
        const s = d.trim();
        if (!s) return false;
        if (syn) return true;
        if (s.includes("::")) {
          const [clsName, method] = s.split("::");
          const cls = this.getClass(clsName, true);
          if (!cls) return false;
          const mKey = "__m_" + method;
          return Boolean(
            findMethodOnTarget(cls, mKey, method) ||
            findMethodOnTarget(cls.prototype, mKey, method) ||
            typeof cls.__m___callStatic === "function" ||
            typeof cls.__callStatic === "function"
          );
        }
        return this.functions.has(s.replace(/^\\+/, "").toLowerCase());
      }
      if (d instanceof PhpArray) {
        if (!d.has(0) || !d.has(1)) return false;
        const target = deref(d.get(0));
        const method = deref(d.get(1));
        if (typeof method !== "string" || !method) return false;
        if (syn) return typeof target === "string" || (target !== null && typeof target === "object");
        const mKey = "__m_" + method;
        if (typeof target === "string") {
          const cls = this.getClass(target, true);
          if (!cls) return false;
          return Boolean(
            findMethodOnTarget(cls, mKey, method) ||
            findMethodOnTarget(cls.prototype, mKey, method) ||
            typeof cls.__m___callStatic === "function" ||
            typeof cls.__callStatic === "function"
          );
        }
        if (target && typeof target === "object") {
          if (findMethodOnTarget(target, mKey, method)) return true;
          if (typeof target.constructor === "function" && target.constructor !== Object && findMethodOnTarget(target.constructor, mKey, method)) {
            return true;
          }
          return typeof target.__m___call === "function" || typeof target.__call === "function";
        }
        return false;
      }
      if (d && typeof d === "object") {
        return typeof d.__m___invoke === "function" || typeof d.__invoke === "function";
      }
      return false;
    });
    this.defineFn("property_exists", (obj: any, prop: string) => {
      obj = deref(obj);
      const p = phpStr(prop);
      if (typeof obj === "string") {
        let cls = this.classes.get(obj.toLowerCase());
        while (cls) {
          if (Array.isArray(cls.__php_props) && cls.__php_props.includes(p)) return true;
          if (p in cls) return true;
          cls = Object.getPrototypeOf(cls);
          if (!cls || cls === Function.prototype || cls === Object.prototype) break;
        }
        return false;
      }
      if (obj && typeof obj === "object") {
        if (p in obj) return true;
        let cls = obj.constructor;
        while (cls) {
          if (Array.isArray(cls.__php_props) && cls.__php_props.includes(p)) return true;
          cls = Object.getPrototypeOf(cls);
          if (!cls || cls === Function.prototype || cls === Object.prototype) break;
        }
      }
      return false;
    });
    this.defineFn("ob_start", () => {
      this.obStack.push("");
      return true;
    });
    this.defineFn("ob_get_contents", () => this.obStack[this.obStack.length - 1] ?? false);
    this.defineFn("ob_get_clean", () => {
      if (this.obStack.length <= 1) return false;
      return this.obStack.pop()!;
    });
    this.defineFn("ob_end_clean", () => {
      if (this.obStack.length <= 1) return false;
      this.obStack.pop();
      return true;
    });
    this.defineFn("ob_end_flush", () => {
      if (this.obStack.length <= 1) return false;
      const top = this.obStack.pop()!;
      this.echo(top);
      return true;
    });
    this.defineFn("ob_get_level", () => this.obStack.length - 1);
    this.defineFn("file_exists", (p: string) => {
      const norm = this.normalizeVfsPath(p);
      return this.modules.has(norm) || this.vfsPaths.has(norm) || this.vfsFiles.has(norm);
    });
    this.defineFn("is_file", (p: string) => this.callFn("file_exists", [p]));
    this.defineFn("is_readable", (p: string) => this.callFn("file_exists", [p]) || this.callFn("is_dir", [p]));
    this.defineFn("is_dir", (p: string) => {
      const norm = this.normalizeVfsPath(p).replace(/\/+$/, "");
      if (!norm) return true;
      if (this.vfsDirs.has(norm)) return true;
      const prefix = norm + "/";
      for (const k of this.modules.keys()) {
        if (k.startsWith(prefix)) return true;
      }
      for (const k of this.vfsPaths.values()) {
        if (k.startsWith(prefix)) return true;
      }
      for (const k of this.vfsFiles.keys()) {
        if (k.startsWith(prefix)) return true;
      }
      return false;
    });
    this.defineFn("file_get_contents", (p: string) => {
      const raw = phpStr(p);
      if (raw === "php://input") return this.rawInputBody;
      return this.vfsFiles.get(this.normalizeVfsPath(raw)) ?? false;
    });
    this.defineFn("file_put_contents", (p: string, data: any) => {
      const s = phpStr(data);
      this.vfsFiles.set(this.normalizeVfsPath(p), s);
      return s.length;
    });
    this.defineFn("filesize", (p: string) => {
      const norm = this.normalizeVfsPath(p);
      const data = this.vfsFiles.get(norm);
      if (data !== undefined) return data.length;
      if (this.modules.has(norm) || this.vfsPaths.has(norm)) return 1024;
      return false;
    });
    this.defineFn("filemtime", (p: string) => {
      return this.callFn("file_exists", [p]) || this.callFn("is_dir", [p]) ? Math.floor(Date.now() / 1000) : false;
    });
    this.defineFn("is_writable", (p: string) => this.callFn("file_exists", [p]) || this.callFn("is_dir", [p]));
    this.defineFn("is_writeable", (p: string) => this.callFn("is_writable", [p]));
    this.defineFn("realpath", (p: string) => {
      const norm = this.normalizeVfsPath(p).replace(/\/+$/, "");
      if (this.modules.has(norm) || this.vfsPaths.has(norm) || this.vfsFiles.has(norm) || this.callFn("is_dir", [norm])) {
        return "/var/www/html/wp-content/" + norm;
      }
      return false;
    });
    this.defineFn("scandir", (dir: string, sortOrder = 0) => {
      const norm = this.normalizeVfsPath(dir).replace(/\/+$/, "");
      const prefix = norm ? norm + "/" : "";
      const children = new Set<string>();
      const collect = (k: string) => {
        if (!k.startsWith(prefix)) return;
        const rest = k.slice(prefix.length);
        if (!rest) return;
        const slash = rest.indexOf("/");
        children.add(slash >= 0 ? rest.slice(0, slash) : rest);
      };
      for (const k of this.modules.keys()) collect(k);
      for (const k of this.vfsPaths.values()) collect(k);
      for (const k of this.vfsFiles.keys()) collect(k);
      if (children.size === 0 && norm !== "") return false;
      const sorted = Array.from(children).sort();
      if (Number(sortOrder) === 1) sorted.reverse();
      return PhpArray.from([".", "..", ...sorted]);
    });
    this.defineFn("glob", (pattern: string, flags = 0) => {
      const normPat = this.normalizeVfsPath(pattern);
      const reStr =
        "^" +
        normPat
          .replace(/[.+^${}()|[\]\\]/g, "\\$&")
          .replace(/\*/g, "[^/]*")
          .replace(/\?/g, "[^/]") +
        "$";
      let re: RegExp;
      try {
        re = new RegExp(reStr);
      } catch {
        return new PhpArray();
      }
      const onlyDir = (Number(flags) & 4096) !== 0; // GLOB_ONLYDIR
      const matches = new Set<string>();
      const dirs = new Set<string>();
      const addPath = (k: string) => {
        if (!onlyDir && re.test(k)) matches.add("/var/www/html/wp-content/" + k);
        const parts = k.split("/");
        let cur = "";
        for (let i = 0; i < parts.length - 1; i++) {
          cur = cur ? cur + "/" + parts[i] : parts[i];
          dirs.add(cur);
        }
      };
      for (const k of this.modules.keys()) addPath(k);
      for (const k of this.vfsPaths.values()) addPath(k);
      for (const k of this.vfsFiles.keys()) addPath(k);
      for (const d of dirs) {
        if (re.test(d)) matches.add("/var/www/html/wp-content/" + d);
      }
      return PhpArray.from(Array.from(matches).sort());
    });
    this.defineFn("printf", (fmt: string, ...args: any[]) => {
      const s = this.callFn("sprintf", [fmt, ...args]);
      this.echo(s);
      return s.length;
    });
    this.defineFn("vprintf", (fmt: string, arr: any) => {
      const s = this.callFn("vsprintf", [fmt, arr]);
      this.echo(s);
      return s.length;
    });

    // Core PHP superglobals initialized per request
    for (const sg of ["_GET", "_POST", "_COOKIE", "_SERVER", "_REQUEST", "_FILES"]) {
      this.setGlobal(sg, new PhpArray());
    }
    // $GLOBALS is a live bidirectional proxy over this.globals (so $GLOBALS['x'] = v <-> global $x stay in sync!)
    const selfCtx = this;
    class PhpGlobalsArray extends PhpArray {
      get(key: any): any {
        const k = phpStr(key);
        if (k === "GLOBALS") return this;
        const r = selfCtx.globals.get(k);
        return r ? r.value : null;
      }
      has(key: any): boolean {
        const k = phpStr(key);
        if (k === "GLOBALS") return true;
        const r = selfCtx.globals.get(k);
        return Boolean(r && r.value !== undefined);
      }
      set(key: any, value: any): any {
        const k = phpStr(key);
        if (k !== "GLOBALS") {
          selfCtx.globalRef(k).value = value;
        }
        return value;
      }
      unset(key: any): void {
        const k = phpStr(key);
        if (k !== "GLOBALS") {
          const r = selfCtx.globals.get(k);
          if (r) r.value = null;
          selfCtx.globals.delete(k);
        }
      }
      keys(): any[] {
        return Array.from(selfCtx.globals.keys()).filter((k) => k !== "GLOBALS");
      }
      values(): any[] {
        return this.keys().map((k) => selfCtx.globals.get(k)?.value ?? null);
      }
      entries(): Array<[any, any]> {
        return this.keys().map((k) => [k, selfCtx.globals.get(k)?.value ?? null]);
      }
      get length(): number {
        return this.keys().length;
      }
    }
    this.globals.set("GLOBALS", new Ref<any>(new PhpGlobalsArray()));
    this.constants.set("PHP_EOL", "\n");
    this.constants.set("DIRECTORY_SEPARATOR", "/");
    this.constants.set("PHP_VERSION", "8.4.11");
    this.constants.set("PHP_VERSION_ID", 80411);
    this.constants.set("PHP_OS", "Linux");
    this.constants.set("PHP_OS_FAMILY", "Linux");
    this.constants.set("PHP_SAPI", "fpm-fcgi");
    this.constants.set("PHP_INT_MAX", Number.MAX_SAFE_INTEGER);
    this.constants.set("PHP_INT_MIN", Number.MIN_SAFE_INTEGER);
    this.constants.set("ARRAY_A", "ARRAY_A");
    this.constants.set("ARRAY_N", "ARRAY_N");
    this.constants.set("OBJECT", "OBJECT");
    this.constants.set("OBJECT_K", "OBJECT_K");
    this.constants.set("ARRAY_FILTER_USE_BOTH", 1);
    this.constants.set("ARRAY_FILTER_USE_KEY", 2);
    this.constants.set("PREG_PATTERN_ORDER", 1);
    this.constants.set("PREG_SET_ORDER", 2);
    this.constants.set("PREG_OFFSET_CAPTURE", 256);
    this.constants.set("PREG_SPLIT_NO_EMPTY", 1);
    this.constants.set("ENT_COMPAT", 2);
    this.constants.set("ENT_QUOTES", 3);
    this.constants.set("ENT_NOQUOTES", 0);
    this.constants.set("ENT_SUBSTITUTE", 8);
    this.constants.set("ENT_HTML401", 0);
    this.constants.set("ENT_HTML5", 48);
    this.constants.set("JSON_UNESCAPED_SLASHES", 64);
    this.constants.set("JSON_UNESCAPED_UNICODE", 256);
    this.constants.set("JSON_PRETTY_PRINT", 128);
    this.constants.set("JSON_HEX_TAG", 1);
    this.constants.set("EXTR_OVERWRITE", 0);
    this.constants.set("EXTR_SKIP", 1);
    this.constants.set("EXTR_PREFIX_SAME", 2);
    this.constants.set("EXTR_PREFIX_ALL", 3);
    this.constants.set("EXTR_PREFIX_INVALID", 4);
    this.constants.set("EXTR_PREFIX_IF_EXISTS", 5);
    this.constants.set("EXTR_IF_EXISTS", 6);
    this.constants.set("EXTR_REFS", 256);
    this.constants.set("JSON_HEX_AMP", 2);
    this.constants.set("JSON_HEX_APOS", 4);
    this.constants.set("JSON_HEX_QUOT", 8);
    this.constants.set("PHP_URL_SCHEME", 0);
    this.constants.set("PHP_URL_HOST", 1);
    this.constants.set("PHP_URL_PORT", 2);
    this.constants.set("PHP_URL_USER", 3);
    this.constants.set("PHP_URL_PASS", 4);
    this.constants.set("PHP_URL_PATH", 5);
    this.constants.set("PHP_URL_QUERY", 6);
    this.constants.set("PHP_URL_FRAGMENT", 7);
    this.constants.set("CASE_LOWER", 0);
    this.constants.set("CASE_UPPER", 1);
    this.constants.set("SORT_REGULAR", 0);
    this.constants.set("SORT_NUMERIC", 1);
    this.constants.set("SORT_STRING", 2);
    this.constants.set("STR_PAD_LEFT", 0);
    this.constants.set("STR_PAD_RIGHT", 1);
    this.constants.set("STR_PAD_BOTH", 2);
    this.constants.set("FILTER_VALIDATE_URL", 273);
    this.constants.set("FILTER_VALIDATE_EMAIL", 274);
    this.constants.set("FILTER_VALIDATE_IP", 275);
    this.constants.set("PATHINFO_DIRNAME", 1);
    this.constants.set("PATHINFO_BASENAME", 2);
    this.constants.set("PATHINFO_EXTENSION", 4);
    this.constants.set("PATHINFO_FILENAME", 8);
    this.constants.set("GLOB_MARK", 2);
    this.constants.set("GLOB_NOSORT", 4);
    this.constants.set("GLOB_NOCHECK", 16);
    this.constants.set("GLOB_NOESCAPE", 64);
    this.constants.set("GLOB_BRACE", 1024);
    this.constants.set("GLOB_ONLYDIR", 4096);
    this.constants.set("GLOB_ERR", 1);

    // Canonical PHP Closure class (required by Composer 2.x static autoloaders via Closure::bind)
    class PhpClosure {
      static __php_meta = { n: "Closure", p: "", i: [], f: 4, file: "", m: { bind: [9, []], fromCallable: [9, []], bindTo: [1, []], call: [1, []] }, pr: {} };
      static __m_bind(closure: any, newThis: any = null, _newScope: any = "static") {
        const fn = deref(closure);
        const boundThis = deref(newThis);
        if (typeof fn !== "function") return null;
        if (boundThis !== null && boundThis !== undefined && typeof boundThis === "object") {
          return function (this: any, ...args: any[]) {
            return fn.apply(boundThis, args);
          };
        }
        return fn;
      }
      static bind = PhpClosure.__m_bind;
      static __m_fromCallable(cb: any) {
        const target = deref(cb);
        return (...args: any[]) => selfCtx.callCallable(target, args);
      }
      static fromCallable = PhpClosure.__m_fromCallable;
    }
    this.defineClass("Closure", PhpClosure);
  }

  echo(...parts: any[]): void {
    const idx = this.obStack.length - 1;
    for (const p of parts) {
      this.obStack[idx] += phpStr(p);
    }
  }

  flushRootOutput(): string {
    const out = this.obStack.join("");
    this.obStack = [""];
    return out;
  }

  obStart(): void {
    this.obStack.push("");
  }

  obGetClean(): string {
    if (this.obStack.length <= 1) {
      const out = this.obStack[0] ?? "";
      this.obStack[0] = "";
      return out;
    }
    return this.obStack.pop() ?? "";
  }

  _purityReadCookie = false;
  _purityUsedRandom = false;
  _purityUsedDate = false;
  _purityDateVals: string[] = [];

  purityFlagsMask(): number {
    return (
      (this._purityReadCookie ? 1 : 0) |
      (this._purityUsedRandom ? 2 : 0) |
      (this._purityUsedDate || this._purityDateVals.length > 0 ? 4 : 0)
    );
  }

  resetPurityFlags(): void {
    this._purityReadCookie = false;
    this._purityUsedRandom = false;
    this._purityUsedDate = false;
    this._purityDateVals.length = 0;
  }

  drainPurityFlags(): Record<string, any> | null {
    if (!this._purityReadCookie && !this._purityUsedRandom && !this._purityUsedDate && this._purityDateVals.length === 0) {
      return null;
    }
    const out: Record<string, any> = {};
    if (this._purityReadCookie) out.read_cookie = true;
    if (this._purityUsedRandom) out.used_random = true;
    if (this._purityUsedDate) out.used_date = true;
    if (this._purityDateVals.length > 0) {
      out.date_vals = this._purityDateVals.slice();
      this._purityDateVals.length = 0;
    }
    this._purityReadCookie = false;
    this._purityUsedRandom = false;
    this._purityUsedDate = false;
    return out;
  }

  resetOutput(): void {
    this.obStack = [""];
  }

  globalRef(name: string): Ref<any> {
    let r = this.globals.get(name);
    if (!r) {
      r = new Ref<any>(null);
      this.globals.set(name, r);
    }
    return r;
  }

  getGlobal(name: string): any {
    const v = this.globalRef(name).value;
    if ((name === "_COOKIE" || name === "_SESSION") && v instanceof PhpArray && v.length > 0) {
      this._purityReadCookie = true;
    }
    return v;
  }

  setGlobal(name: string, val: any): void {
    dirtyTrackerBox.current.mutGen++;
    this.globalRef(name).value = val;
  }

  defineFn(name: string, fn: (...args: any[]) => any): void {
    const low = name.charCodeAt(0) === 92 ? name.replace(/^\\+/, "").toLowerCase() : name.toLowerCase();
    this.functions.set(low, fn);
    this._f[low] = fn;
  }

  defineClass(name: string, cls: any): void {
    // Use own-property check so subclasses do not inherit parent's __gp_init_statics snapshot!
    if (typeof cls === "function" && !Object.prototype.hasOwnProperty.call(cls, "__gp_init_statics")) {
      const skip = new Set(["length", "name", "prototype", "arguments", "caller", "__php_props", "__php_meta", "__php_byref", "__gp_tracked", "__gp_init_statics", "__gp_io_cache"]);
      const initList: Array<[string, any, string]> = [];
      for (const k of Object.getOwnPropertyNames(cls)) {
        if (skip.has(k)) continue;
        const desc = Object.getOwnPropertyDescriptor(cls, k);
        if (!desc || !desc.writable || desc.get || desc.set || typeof desc.value === "function") continue;
        if (desc.value instanceof PhpArray) {
          const raw = desc.value.snapshotRaw();
          initList.push([k, raw, "phparray"]);
        } else if (Array.isArray(desc.value)) {
          initList.push([k, desc.value.slice(), "array"]);
        } else {
          initList.push([k, desc.value, "val"]);
        }
      }
      if (!JS_INTRINSICS.has(cls)) {
        try {
          Object.defineProperty(cls, "__gp_init_statics", { value: initList, enumerable: false, configurable: true });
        } catch {}
        // Ensure built-in PHP / WordPress SDK classes expose `__m_<method>` aliases on their prototype so
        // transpiled PHP subclasses invoking `parent::method()` (`super["__m_method"]?.(...)`) always resolve.
        const proto = cls.prototype;
        if (proto && typeof proto === "object" && !Object.prototype.hasOwnProperty.call(proto, "__gp_m_aliased")) {
          try {
            for (const m of Object.getOwnPropertyNames(proto)) {
              if (m === "constructor" || m.startsWith("__") || m.startsWith("_call")) continue;
              const mKey = "__m_" + m;
              if (Object.prototype.hasOwnProperty.call(proto, mKey)) continue;
              const mDesc = Object.getOwnPropertyDescriptor(proto, m);
              if (mDesc && typeof mDesc.value === "function") {
                Object.defineProperty(proto, mKey, { value: mDesc.value, writable: true, configurable: true, enumerable: false });
              }
            }
            Object.defineProperty(proto, "__gp_m_aliased", { value: true, enumerable: false, configurable: true });
          } catch {}
        }
      }
    }
    this.classes.set(name.replace(/^\\+/, "").toLowerCase(), cls);
  }

  getClass(name: string, autoload = true): any {
    if (typeof name === "string") {
      const fast = this.classes.get(name);
      if (fast) return fast;
    }
    const raw = phpStr(name);
    const clean = raw.charCodeAt(0) === 92 ? raw.replace(/^\\+/, "") : raw;
    const key = clean.toLowerCase();
    const existing = this.classes.get(key);
    if (existing) return existing;
    if (!autoload || !clean || this.autoloaders.length === 0 || this.autoloading.has(key)) {
      return undefined;
    }
    this.autoloading.add(key);
    try {
      for (const loader of this.autoloaders.slice()) {
        try {
          this.callCallable(loader, [clean]);
        } catch {
          // Autoloader failure is non-fatal
        }
        const loaded = this.classes.get(key);
        if (loaded) return loaded;
      }
    } finally {
      this.autoloading.delete(key);
    }
    return this.classes.get(key);
  }

  getConst(name: string): any {
    if (this.constants.has(name)) return this.constants.get(name);
    const clean = name.charCodeAt(0) === 92 ? name.replace(/^\\+/, "") : name;
    if (clean !== name && this.constants.has(clean)) return this.constants.get(clean);
    return clean; // PHP fallback for undefined bare constants in older WP code
  }

  callFn(name: string, args: any[] = []): any {
    if (jsProfOn) profCount("php.callFn:" + name);
    let fn = this.functions.get(name);
    if (!fn) {
      const key = name.charCodeAt(0) === 92 ? name.replace(/^\\+/, "").toLowerCase() : name.toLowerCase();
      fn = this.functions.get(key);
      if (!fn) return null;
    }
    return fn(...args);
  }

  hasByRef(name: string, idx: number): boolean {
    let fn = this.functions.get(name);
    if (!fn) {
      fn = this.functions.get(name.charCodeAt(0) === 92 ? name.replace(/^\\+/, "").toLowerCase() : name.toLowerCase());
    }
    return Boolean(fn && (fn as any).__php_byref instanceof Set && (fn as any).__php_byref.has(idx));
  }

  private classMatchesOrImplements(ctor: any, targetName: string, checkSelf: boolean): boolean {
    const clean = targetName.replace(/^\\+/, "");
    const low = clean.toLowerCase();
    const targetCls = this.classes.get(low);
    const seenIfaces = new Set<string>();
    const checkIfaces = (c: any): boolean => {
      const ifaces: string[] = Array.isArray(c?.__php_meta?.i) ? c.__php_meta.i : [];
      for (const iface of ifaces) {
        const iLow = iface.replace(/^\\+/, "").toLowerCase();
        if (iLow === low) return true;
        if (!seenIfaces.has(iLow)) {
          seenIfaces.add(iLow);
          const ic = this.classes.get(iLow);
          if (ic && checkIfaces(ic)) return true;
        }
      }
      return false;
    };
    let cur = ctor;
    while (cur && cur !== Function.prototype && cur !== Object.prototype) {
      if (checkSelf) {
        if (targetCls && cur === targetCls) return true;
        const metaN = typeof cur.__php_meta?.n === "string" ? cur.__php_meta.n.replace(/^\\+/, "").toLowerCase() : "";
        if (metaN === low) return true;
        if (typeof cur.name === "string") {
          const cn = cur.name.toLowerCase();
          if (cn === low || cn === ("phpcls_" + low.replace(/[^a-z0-9]/g, "_"))) return true;
        }
      }
      if (checkIfaces(cur)) return true;
      checkSelf = true;
      cur = Object.getPrototypeOf(cur);
    }
    return false;
  }

  isInstanceOf(val: any, clsOrName: any): boolean {
    if (val && typeof val === "object" && val.__isPhpRef) val = val.value;
    if (val === null || val === undefined) return false;
    const t = typeof val;
    if (t === "function") {
      if (clsOrName === this.classes.get("closure")) return true;
      const cn = typeof clsOrName === "string" ? clsOrName.replace(/^\\+/, "").toLowerCase() : "";
      return cn === "closure";
    }
    if (t !== "object") return false;
    // Ultra-fast per-constructor memoized path for string class/interface checks (30,000+ calls/req in Elementor/WC)
    const ctor = val.constructor;
    if (typeof clsOrName === "string" && ctor && !JS_INTRINSICS.has(ctor)) {
      let ioCache: Map<string, boolean> | undefined = Object.prototype.hasOwnProperty.call(ctor, "__gp_io_cache")
        ? ctor.__gp_io_cache
        : undefined;
      if (ioCache) {
        const hit = ioCache.get(clsOrName);
        if (hit !== undefined) return hit;
      }
      const res = this.computeIsInstanceOf(val, ctor, clsOrName);
      if (!ioCache) {
        ioCache = new Map<string, boolean>();
        try {
          Object.defineProperty(ctor, "__gp_io_cache", { value: ioCache, enumerable: false, configurable: true });
        } catch {}
      }
      ioCache.set(clsOrName, res);
      return res;
    }
    if (typeof clsOrName === "function") {
      if (val instanceof clsOrName) return true;
      const metaN = typeof clsOrName.__php_meta?.n === "string" ? clsOrName.__php_meta.n : clsOrName.name;
      if (!metaN) return false;
      return this.computeIsInstanceOf(val, ctor, metaN);
    }
    return this.computeIsInstanceOf(val, ctor, phpStr(clsOrName));
  }

  private computeIsInstanceOf(val: any, ctor: any, rawName: string): boolean {
    const clean = rawName.charCodeAt(0) === 92 ? rawName.replace(/^\\+/, "") : rawName;
    const low = clean.toLowerCase();
    if (!low) return false;
    if (low === "stdclass") {
      if ((!ctor || ctor === Object) && !(val instanceof PhpArray) && !Array.isArray(val)) return true;
    }
    if (low === "throwable" || low === "exception" || low === "error") {
      if (val instanceof Error) return true;
    }
    if (low === "stringable") {
      if (typeof val.__m___toString === "function" || typeof val.__toString === "function") return true;
    }
    if (low === "traversable" && val instanceof PhpGenerator) return true;
    const cls = this.getClass(clean, false);
    if (cls && typeof cls === "function" && val instanceof cls) return true;
    if (ctor && this.classMatchesOrImplements(ctor, clean, true)) return true;
    return false;
  }

  _fb(name: string): (...args: any[]) => any {
    return (...args: any[]) => this.callFn(name, args);
  }

  /** Pre-resolves a PHP callable (closure, fn string, "Cls::m", [obj, m], invokable) into a direct JS function once. */
  resolveCallable(cb: any): ((...args: any[]) => any) | null {
    cb = deref(cb);
    if (typeof cb === "function") return cb;
    if (typeof cb === "string") {
      if (cb.includes("::")) {
        const sep = cb.indexOf("::");
        const clsName = cb.slice(0, sep);
        const method = cb.slice(sep + 2);
        const cls = this.getClass(clsName);
        if (cls) {
          const mKey = "__m_" + method;
          const direct = typeof cls[mKey] === "function" ? cls[mKey] : (typeof cls[method] === "function" ? cls[method] : null);
          if (direct) return direct.bind(cls);
          return (...args: any[]) => phpMethod(cls, method, args);
        }
        return null;
      }
      let fn = this.functions.get(cb);
      if (!fn) {
        const key = cb.charCodeAt(0) === 92 ? cb.replace(/^\\+/, "").toLowerCase() : cb.toLowerCase();
        fn = this.functions.get(key);
      }
      return fn ?? null;
    }
    if (cb instanceof PhpArray) {
      const target = cb.get(0);
      const method = phpStr(cb.get(1));
      if (typeof target === "string") {
        const cls = this.getClass(target);
        if (!cls) return null;
        const mKey = "__m_" + method;
        const direct = typeof cls[mKey] === "function" ? cls[mKey] : (typeof cls[method] === "function" ? cls[method] : null);
        if (direct) return direct.bind(cls);
        return (...args: any[]) => phpMethod(cls, method, args);
      }
      if (target) {
        const mKey = "__m_" + method;
        const direct = typeof target[mKey] === "function" ? target[mKey] : (typeof target[method] === "function" ? target[method] : null);
        if (direct) return direct.bind(target);
        return (...args: any[]) => phpMethod(target, method, args);
      }
      return null;
    }
    if (cb && typeof cb === "object") {
      if (typeof cb.__m___invoke === "function") return cb.__m___invoke.bind(cb);
      if (typeof cb.__invoke === "function") return cb.__invoke.bind(cb);
    }
    return null;
  }

  callCallable(cb: any, args: any[] = []): any {
    cb = deref(cb);
    if (typeof cb === "function") return cb(...args);
    if (typeof cb === "string") {
      if (cb.includes("::")) {
        const [clsName, method] = cb.split("::");
        const cls = this.getClass(clsName);
        if (cls) return phpMethod(cls, method, args);
      }
      return this.callFn(cb, args);
    }
    if (cb instanceof PhpArray) {
      const target = cb.get(0);
      const method = phpStr(cb.get(1));
      if (typeof target === "string") {
        const cls = this.getClass(target);
        if (cls) return phpMethod(cls, method, args);
      } else if (target) {
        return phpMethod(target, method, args);
      }
    }
    if (cb && typeof cb === "object") {
      if (typeof cb.__m___invoke === "function") return cb.__m___invoke(...args);
      if (typeof cb.__invoke === "function") return cb.__invoke(...args);
    }
    return null;
  }

  readVirtualFile(rawPath: string): string | null {
    const v = this.vfsFiles.get(this.normalizeVfsPath(rawPath));
    return v === undefined ? null : v;
  }

  writeVirtualFile(rawPath: string, data: string): void {
    const norm = this.normalizeVfsPath(rawPath);
    this.vfsFiles.set(norm, data);
    this.indexVfsDir(norm);
  }

  private indexVfsDir(normPath: string): void {
    let idx = normPath.indexOf("/");
    while (idx >= 0) {
      this.vfsDirs.add(normPath.slice(0, idx));
      idx = normPath.indexOf("/", idx + 1);
    }
  }

  registerModule(relPath: string, fn: PhpModuleFn): void {
    const norm = this.normalizeVfsPath(relPath);
    this.modules.set(norm, fn);
    this.vfsPaths.add(norm);
    this.indexVfsDir(norm);
  }

  registerVfsPaths(paths: string[]): void {
    for (let i = 0; i < paths.length; i++) {
      const norm = this.normalizeVfsPath(paths[i]);
      this.vfsPaths.add(norm);
      this.indexVfsDir(norm);
    }
  }

  normalizeVfsPath(p: string): string {
    let norm = phpStr(p).replace(/\\/g, "/");
    // Strip virtual ABSPATH / wp-content prefix if present
    norm = norm.replace(/^\/var\/www\/html\//, "").replace(/^\/?wp-content\//, "").replace(/^\/+/, "");
    // Resolve ./ and ../ safely inside VFS
    const parts = norm.split("/");
    const stack: string[] = [];
    for (const part of parts) {
      if (!part || part === ".") continue;
      if (part === "..") {
        stack.pop();
      } else {
        stack.push(part);
      }
    }
    return stack.join("/");
  }

  extractInto(target: Record<string, any>, arr: any, flags = 0, prefix = ""): number {
    const src = deref(arr);
    if (!src) return 0;
    const pa = src instanceof PhpArray ? src : PhpArray.from(src);
    const f = Number(flags) & ~256;
    const pfx = phpStr(prefix);
    let count = 0;
    for (const [rawKey, val] of pa.entries()) {
      let k = String(rawKey);
      const valid = /^[a-zA-Z_\x80-\xff][a-zA-Z0-9_\x80-\xff]*$/.test(k);
      const exists = Object.prototype.hasOwnProperty.call(target, k);
      if (f === 1 && exists) continue;
      if (f === 2 && exists) k = pfx ? `${pfx}_${k}` : k;
      else if (f === 3) k = pfx ? `${pfx}_${k}` : k;
      else if (f === 4 && !valid) k = pfx ? `${pfx}_${k}` : k;
      else if (f === 6 && !exists) continue;
      else if (f === 5) {
        if (!exists) continue;
        k = pfx ? `${pfx}_${k}` : k;
      }
      if (!/^[a-zA-Z_\x80-\xff][a-zA-Z0-9_\x80-\xff]*$/.test(k)) continue;
      target[k] = val;
      count++;
    }
    return count;
  }

  requireFile(rawPath: string, once: boolean, optional = false, scopeVars?: Record<string, any>): any {
    const norm = this.normalizeVfsPath(rawPath);
    if (once && this.included.has(norm)) return true;

    // Exact match or suffix match inside packed VFS module table (eager or on-demand lazy)
    let modKey = norm;
    let mod = this.modules.get(norm);
    if (!mod && this.lazyLoader && this.vfsPaths.has(norm)) {
      const loaded = this.lazyLoader(norm);
      if (loaded) {
        this.modules.set(norm, loaded);
        mod = loaded;
      }
    }
    if (!mod) {
      for (const [k, fn] of this.modules.entries()) {
        if (k.endsWith("/" + norm) || norm.endsWith("/" + k)) {
          modKey = k;
          mod = fn;
          break;
        }
      }
    }
    if (!mod && this.lazyLoader && this.vfsPaths.size > 0) {
      for (const k of this.vfsPaths.values()) {
        if (k.endsWith("/" + norm) || norm.endsWith("/" + k)) {
          const loaded = this.lazyLoader(k);
          if (loaded) {
            this.modules.set(k, loaded);
            modKey = k;
            mod = loaded;
          }
          break;
        }
      }
    }
    if (!mod) {
      if (optional) return false;
      return false;
    }
    if (once && this.included.has(modKey)) return true;
    this.included.add(modKey);
    const slash = modKey.lastIndexOf("/");
    const relDir = slash >= 0 ? modKey.slice(0, slash) : ".";
    const isWpContent = modKey.startsWith("plugins/") || modKey.startsWith("themes/") || modKey.startsWith("mu-plugins/");
    const fileVal = isWpContent ? "/var/www/html/wp-content/" + modKey : modKey;
    const dirVal = isWpContent
      ? (slash >= 0 ? "/var/www/html/wp-content/" + modKey.slice(0, slash) : "/var/www/html/wp-content")
      : relDir;
    try {
      const ret = mod(this, fileVal, dirVal, scopeVars);
      return ret === undefined ? 1 : ret;
    } catch (e: any) {
      if (e && typeof e === "object" && !(e instanceof PhpExitSignal)) {
        if (!Array.isArray(e.__gpFiles)) e.__gpFiles = [];
        e.__gpFiles.push(modKey);
      }
      throw e;
    }
  }
}

const LAZY_RT_NAMES = [
  "PhpArray", "PhpContext", "PhpExitSignal", "PhpGenerator", "Ref", "SlotRef", "VarRef",
  "arrGetStr", "arrIssetStr", "arrSetStr", "arrSetStrFresh",
  "deref", "isRef", "phpAdd", "phpArrKV", "phpArrayIsset", "phpArrayUnset", "phpBool", "phpCastObject", "phpClassOf",
  "phpClone", "phpConcat", "phpCount", "phpEmpty", "phpEq", "phpFloat", "phpGet", "phpInt",
  "phpIsArray", "phpIsBool", "phpIsInt", "phpIsNull", "phpIsObject", "phpIsString", "phpIsset", "phpIterKV", "phpIterVals", "phpKeyExists",
  "phpList", "phpMarkByRef", "phpMethod", "phpMethodFn", "phpMethodHasByRef", "phpNum", "phpObj", "phpParentCall",
  "phpPropEnsureArr", "phpPropGet", "phpPropIsset", "phpPropSet", "phpPropUnset",
  "phpSet", "phpSet2", "phpSet3", "phpSetPath", "phpSetPropOwn", "phpSetPropScalar", "phpStr", "phpStrictEq", "phpVal",
];

const LAZY_RT_VALS = [
  PhpArray, PhpContext, PhpExitSignal, PhpGenerator, Ref, SlotRef, VarRef,
  arrGetStr, arrIssetStr, arrSetStr, arrSetStrFresh,
  deref, isRef, phpAdd, phpArrKV, phpArrayIsset, phpArrayUnset, phpBool, phpCastObject, phpClassOf,
  phpClone, phpConcat, phpCount, phpEmpty, phpEq, phpFloat, phpGet, phpInt,
  phpIsArray, phpIsBool, phpIsInt, phpIsNull, phpIsObject, phpIsString, phpIsset, phpIterKV, phpIterVals, phpKeyExists,
  phpList, phpMarkByRef, phpMethod, phpMethodFn, phpMethodHasByRef, phpNum, phpObj, phpParentCall,
  phpPropEnsureArr, phpPropGet, phpPropIsset, phpPropSet, phpPropUnset,
  phpSet, phpSet2, phpSet3, phpSetPath, phpSetPropOwn, phpSetPropScalar, phpStr, phpStrictEq, phpVal,
];

/** Compiles a pre-transpiled pure-JS PHP module body into a cached PhpModuleFn once on demand. */
export function compileLazyModule(jsBody: string): PhpModuleFn {
  const factory = new Function(...LAZY_RT_NAMES, `return ($ctx, __FILE__, __DIR__, __inc) => {\n${jsBody}\n};`);
  return factory(...LAZY_RT_VALS) as PhpModuleFn;
}

export * from "./array.ts";
export { arrGetStr, arrIssetStr, arrSetStr, arrSetStrFresh, dirtyPropObjs, newPropObjs, phpCastObject, phpCount, phpIsArray, phpIsBool, phpIsInt, phpIsNull, phpIsObject, phpIsString, phpKeyExists, phpSet2, phpSet3, phpSetPropOwn, phpSetPropScalar, phpStrictEq } from "./coercion.ts";
export * from "./stdlib.ts";
