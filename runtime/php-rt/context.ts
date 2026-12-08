/**
 * @gopress/php-rt — Per-Request PHP Execution Context
 * Encapsulates output buffering, globals, constants, dynamic function/class registries,
 * and virtual-filesystem require_once/include_once over packed .cas modules.
 */

import { PhpArray, Ref, deref } from "./array.ts";
import { buildPhpStdlib, phpBool, phpStr, phpUnserialize } from "./stdlib.ts";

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

export function phpMethod(obj: any, name: string, args: any[]): any {
  obj = deref(obj);
  if (obj === null || obj === undefined) return null;
  const mKey = "__m_" + name;
  if (typeof obj[mKey] === "function") return obj[mKey](...args);
  if (typeof obj[name] === "function") return obj[name](...args);
  // PHP method names are case-insensitive; fallback scan prototype chain if exact case misses
  const targetM = mKey.toLowerCase();
  const targetRaw = name.toLowerCase();
  let proto = obj;
  while (proto && proto !== Object.prototype && proto !== Function.prototype) {
    for (const k of Object.getOwnPropertyNames(proto)) {
      const low = k.toLowerCase();
      if ((low === targetM || low === targetRaw) && typeof obj[k] === "function") {
        return obj[k](...args);
      }
    }
    proto = Object.getPrototypeOf(proto);
  }
  // PHP Magic Methods: __callStatic (when target is a class constructor) or __call (instance)
  if (typeof obj === "function") {
    if (typeof obj.__m___callStatic === "function") return obj.__m___callStatic(name, PhpArray.from(args));
    if (typeof obj.__callStatic === "function") return obj.__callStatic(name, PhpArray.from(args));
  } else {
    if (typeof obj.__m___call === "function") return obj.__m___call(name, PhpArray.from(args));
    if (typeof obj.__call === "function") return obj.__call(name, PhpArray.from(args));
  }
  return null;
}

export function phpMethodHasByRef(obj: any, name: string, idx: number): boolean {
  obj = deref(obj);
  if (obj === null || obj === undefined) return false;
  const fn = obj["__m_" + name] ?? obj[name];
  if (typeof fn === "function" && fn.__php_byref instanceof Set) {
    return fn.__php_byref.has(idx);
  }
  return false;
}

export type PhpModuleFn = (ctx: PhpContext, currentFile: string, currentDir: string) => any;

export class PhpContext {
  readonly globals: Map<string, Ref<any>> = new Map();
  readonly constants: Map<string, any> = new Map();
  readonly functions: Map<string, (...args: any[]) => any> = new Map();
  readonly classes: Map<string, any> = new Map();
  readonly modules: Map<string, PhpModuleFn> = new Map();
  readonly included: Set<string> = new Set();
  readonly vfsFiles: Map<string, string> = new Map();
  readonly autoloaders: any[] = [];
  private readonly autoloading: Set<string> = new Set();
  readonly responseHeaders: Array<{ name: string; value: string }> = [];
  responseStatusCode = 200;

  private obStack: string[] = [""];

  constructor() {
    const std = buildPhpStdlib((cb, args) => this.callCallable(cb, args));
    for (const [name, fn] of Object.entries(std)) {
      this.functions.set(name.toLowerCase(), fn);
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
    this.defineFn("class_alias", (orig: string, alias: string) => {
      const cls = this.getClass(phpStr(orig), true);
      if (!cls) return false;
      this.defineClass(phpStr(alias), cls);
      return true;
    });
    this.defineFn("get_class", (obj?: any) => {
      obj = deref(obj);
      if (!obj || typeof obj !== "object") return false;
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
      const target = this.getClass(phpStr(className), true);
      if (!target) return false;
      if (typeof objOrCls === "string") {
        if (!allowString) return false;
        const src = this.getClass(objOrCls, true);
        return Boolean(src && (src === target || src.prototype instanceof target));
      }
      return Boolean(objOrCls && typeof objOrCls === "object" && objOrCls instanceof target);
    });
    this.defineFn("is_subclass_of", (objOrCls: any, className: string, allowString = true) => {
      objOrCls = deref(objOrCls);
      const target = this.getClass(phpStr(className), true);
      if (!target) return false;
      if (typeof objOrCls === "string") {
        if (!allowString) return false;
        const src = this.getClass(objOrCls, true);
        return Boolean(src && src !== target && src.prototype instanceof target);
      }
      return Boolean(objOrCls && typeof objOrCls === "object" && objOrCls instanceof target && objOrCls.constructor !== target);
    });
    this.defineFn("get_object_vars", (obj: any) => {
      obj = deref(obj);
      return obj && typeof obj === "object" ? PhpArray.from(obj) : new PhpArray();
    });
    this.defineFn("phpversion", () => "8.4.11");
    this.defineFn("php_sapi_name", () => phpStr(this.constants.get("PHP_SAPI") ?? "fpm-fcgi"));
    this.defineFn("headers_sent", () => false);
    this.defineFn("header", (hdr: string) => {
      const s = phpStr(hdr);
      const idx = s.indexOf(":");
      if (idx > 0) {
        this.responseHeaders.push({ name: s.slice(0, idx).trim(), value: s.slice(idx + 1).trim() });
      }
    });
    this.defineFn("http_response_code", (code?: any) => {
      const prev = this.responseStatusCode;
      if (code !== undefined && code !== null) this.responseStatusCode = Number(code) || 200;
      return prev;
    });
    this.defineFn("setcookie", () => true);
    this.defineFn("ini_get", () => "");
    this.defineFn("extension_loaded", (ext: string) => ["json", "pcre", "mbstring", "ctype", "filter", "hash", "spl", "date"].includes(phpStr(ext).toLowerCase()));
    this.defineFn("error_log", () => true);
    this.defineFn("trigger_error", () => true);

    // Core Built-in PHP Classes
    class PhpStdClass { [key: string]: any; }
    class PhpException extends Error {
      code: number;
      constructor(message = "", code = 0) {
        super(phpStr(message));
        this.code = Number(code) || 0;
      }
      getMessage() { return this.message; }
      getCode() { return this.code; }
    }
    class PhpDateTimeZone {
      name: string;
      constructor(tz = "UTC") { this.name = phpStr(tz) || "UTC"; }
      getName() { return this.name; }
      getOffset() { return 0; }
    }
    class PhpDateTime {
      date: Date;
      tz: PhpDateTimeZone;
      constructor(time = "now", tz?: any) {
        const s = phpStr(time);
        this.date = !s || s === "now" ? new Date() : new Date(s.replace(" ", "T") + (s.includes("T") || s.endsWith("Z") ? "" : "Z"));
        if (Number.isNaN(this.date.getTime())) this.date = new Date();
        this.tz = tz instanceof PhpDateTimeZone ? tz : new PhpDateTimeZone("UTC");
      }
      getTimestamp() { return Math.floor(this.date.getTime() / 1000); }
      format(fmt: string) { return phpStr(this.date.toISOString()); }
      getOffset() { return 0; }
      getTimezone() { return this.tz; }
    }
    this.defineClass("stdClass", PhpStdClass);
    this.defineClass("Exception", PhpException);
    this.defineClass("RuntimeException", PhpException);
    this.defineClass("InvalidArgumentException", PhpException);
    this.defineClass("Error", PhpException);
    this.defineClass("Throwable", PhpException);
    this.defineClass("DateTimeZone", PhpDateTimeZone);
    this.defineClass("DateTime", PhpDateTime);
    this.defineClass("DateTimeImmutable", PhpDateTime);
    this.defineFn("method_exists", (obj: any, method: string) => {
      obj = deref(obj);
      const mKey = "__m_" + method;
      if (typeof obj === "string") {
        const cls = this.classes.get(obj.toLowerCase());
        return Boolean(cls && (typeof cls[mKey] === "function" || typeof cls[method] === "function" || typeof cls.prototype?.[mKey] === "function" || typeof cls.prototype?.[method] === "function"));
      }
      return Boolean(obj && (typeof obj[mKey] === "function" || typeof obj[method] === "function"));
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
      return this.modules.has(norm) || this.vfsFiles.has(norm);
    });
    this.defineFn("is_file", (p: string) => this.callFn("file_exists", [p]));
    this.defineFn("is_readable", (p: string) => this.callFn("file_exists", [p]) || this.callFn("is_dir", [p]));
    this.defineFn("is_dir", (p: string) => {
      const norm = this.normalizeVfsPath(p).replace(/\/+$/, "");
      if (!norm) return true;
      const prefix = norm + "/";
      for (const k of this.modules.keys()) {
        if (k.startsWith(prefix)) return true;
      }
      for (const k of this.vfsFiles.keys()) {
        if (k.startsWith(prefix)) return true;
      }
      return false;
    });
    this.defineFn("file_get_contents", (p: string) => this.vfsFiles.get(this.normalizeVfsPath(p)) ?? false);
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
    for (const sg of ["_GET", "_POST", "_COOKIE", "_SERVER", "_REQUEST", "_FILES", "GLOBALS"]) {
      this.setGlobal(sg, new PhpArray());
    }
    this.constants.set("PHP_EOL", "\n");
    this.constants.set("DIRECTORY_SEPARATOR", "/");
    this.constants.set("PHP_VERSION", "8.4.11");
    this.constants.set("PHP_VERSION_ID", 80411);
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
    return this.globalRef(name).value;
  }

  setGlobal(name: string, val: any): void {
    this.globalRef(name).value = val;
    if (name !== "GLOBALS") {
      const gArr = this.globals.get("GLOBALS")?.value;
      if (gArr instanceof PhpArray) {
        gArr.set(name, val);
      }
    }
  }

  defineFn(name: string, fn: (...args: any[]) => any): void {
    this.functions.set(name.replace(/^\\+/, "").toLowerCase(), fn);
  }

  defineClass(name: string, cls: any): void {
    this.classes.set(name.replace(/^\\+/, "").toLowerCase(), cls);
  }

  getClass(name: string, autoload = true): any {
    const clean = phpStr(name).replace(/^\\+/, "");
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
    const clean = name.replace(/^\\+/, "");
    if (this.constants.has(clean)) return this.constants.get(clean);
    return clean; // PHP fallback for undefined bare constants in older WP code
  }

  callFn(name: string, args: any[] = []): any {
    const fn = this.functions.get(name.replace(/^\\+/, "").toLowerCase());
    if (!fn) {
      return null;
    }
    return fn(...args);
  }

  hasByRef(name: string, idx: number): boolean {
    const fn = this.functions.get(name.replace(/^\\+/, "").toLowerCase());
    return Boolean(fn && (fn as any).__php_byref instanceof Set && (fn as any).__php_byref.has(idx));
  }

  isInstanceOf(val: any, clsName: string): boolean {
    val = deref(val);
    if (val === null || val === undefined) return false;
    const clean = clsName.replace(/^\\+/, "");
    const low = clean.toLowerCase();
    if (low === "throwable" || low === "exception" || low === "error") {
      if (val instanceof Error) return true;
    }
    const cls = this.getClass(clean, false);
    if (cls && typeof cls === "function" && val instanceof cls) return true;
    // Also check class name match on prototype chain for cross-sandbox / plain objects
    let proto = Object.getPrototypeOf(val);
    while (proto && proto !== Object.prototype) {
      const ctor = proto.constructor;
      if (ctor && typeof ctor.name === "string") {
        const cn = ctor.name.toLowerCase();
        if (cn === low || cn === ("phpcls_" + low.replace(/[^a-z0-9]/g, "_"))) return true;
      }
      proto = Object.getPrototypeOf(proto);
    }
    return false;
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

  registerModule(relPath: string, fn: PhpModuleFn): void {
    this.modules.set(this.normalizeVfsPath(relPath), fn);
  }

  normalizeVfsPath(p: string): string {
    let norm = phpStr(p).replace(/\\/g, "/");
    // Strip virtual ABSPATH prefix if present
    norm = norm.replace(/^\/var\/www\/html\//, "").replace(/^\/wp-content\//, "").replace(/^\/+/, "");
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

  requireFile(rawPath: string, once: boolean, optional = false): any {
    const norm = this.normalizeVfsPath(rawPath);
    if (once && this.included.has(norm)) return true;

    // Exact match or suffix match inside packed VFS module table
    let modKey = norm;
    let mod = this.modules.get(norm);
    if (!mod) {
      for (const [k, fn] of this.modules.entries()) {
        if (k.endsWith("/" + norm) || norm.endsWith("/" + k)) {
          modKey = k;
          mod = fn;
          break;
        }
      }
    }
    if (!mod) {
      if (optional) return false;
      return false;
    }
    this.included.add(modKey);
    const slash = modKey.lastIndexOf("/");
    const dir = slash >= 0 ? modKey.slice(0, slash) : ".";
    return mod(this, modKey, dir);
  }
}

export * from "./array.ts";
export * from "./stdlib.ts";
