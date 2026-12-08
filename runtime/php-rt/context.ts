/**
 * @gopress/php-rt — Per-Request PHP Execution Context
 * Encapsulates output buffering, globals, constants, dynamic function/class registries,
 * and virtual-filesystem require_once/include_once over packed .cas modules.
 */

import { PhpArray, Ref, deref } from "./array.ts";
import { buildPhpStdlib, phpStr } from "./stdlib.ts";

export function phpMethod(obj: any, name: string, args: any[]): any {
  obj = deref(obj);
  if (obj === null || obj === undefined) return null;
  const mKey = "__m_" + name;
  if (typeof obj[mKey] === "function") return obj[mKey](...args);
  if (typeof obj[name] === "function") return obj[name](...args);
  return null;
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
    this.defineFn("function_exists", (name: string) => this.functions.has(phpStr(name).toLowerCase()));
    this.defineFn("class_exists", (name: string) => this.classes.has(phpStr(name).toLowerCase()));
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

    // Core PHP superglobals initialized per request
    for (const sg of ["_GET", "_POST", "_COOKIE", "_SERVER", "_REQUEST", "_FILES", "GLOBALS"]) {
      this.setGlobal(sg, new PhpArray());
    }
    this.constants.set("PHP_EOL", "\n");
    this.constants.set("DIRECTORY_SEPARATOR", "/");
    this.constants.set("PHP_VERSION", "8.4.11");
    this.constants.set("PHP_VERSION_ID", 80411);
    this.constants.set("ARRAY_A", "ARRAY_A");
    this.constants.set("ARRAY_N", "ARRAY_N");
    this.constants.set("OBJECT", "OBJECT");
    this.constants.set("ARRAY_FILTER_USE_BOTH", 1);
    this.constants.set("ARRAY_FILTER_USE_KEY", 2);
    this.constants.set("PREG_PATTERN_ORDER", 1);
    this.constants.set("PREG_SET_ORDER", 2);
    this.constants.set("PREG_OFFSET_CAPTURE", 256);
    this.constants.set("PREG_SPLIT_NO_EMPTY", 1);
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
    this.functions.set(name.toLowerCase(), fn);
  }

  defineClass(name: string, cls: any): void {
    this.classes.set(name.toLowerCase(), cls);
  }

  getClass(name: string): any {
    return this.classes.get(name.toLowerCase());
  }

  getConst(name: string): any {
    if (this.constants.has(name)) return this.constants.get(name);
    return name; // PHP fallback for undefined bare constants in older WP code
  }

  callFn(name: string, args: any[] = []): any {
    const fn = this.functions.get(name.toLowerCase());
    if (!fn) {
      return null;
    }
    return fn(...args);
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
