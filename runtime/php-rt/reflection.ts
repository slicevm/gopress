/**
 * @gopress/php-rt — Real PHP Reflection API
 *
 * Implements ReflectionClass, ReflectionObject, ReflectionMethod, ReflectionParameter,
 * ReflectionNamedType, ReflectionUnionType, ReflectionProperty, ReflectionFunction,
 * and ReflectionException backed by compile-time `__php_meta` emitted by GoPress codegen.
 */

import { PhpArray, deref } from "./array.ts";
import { phpStr } from "./coercion.ts";
import type { PhpContext } from "./context.ts";

const BUILTIN_PHP_TYPES = new Set([
  "int", "float", "string", "bool", "array", "object", "callable", "iterable",
  "mixed", "void", "null", "false", "true", "never", "self", "parent", "static",
]);

// nikic/PHP-Parser Modifiers bitmask (matching PHP Reflection flags)
const MOD_PUBLIC = 1;
const MOD_PROTECTED = 2;
const MOD_PRIVATE = 4;
const MOD_STATIC = 8;
const MOD_ABSTRACT = 16;
const MOD_FINAL = 32;

export class ReflectionException extends Error {
  code = 0;
  constructor(message = "", code = 0) {
    super(phpStr(message));
    this.name = "ReflectionException";
    this.code = Number(code) || 0;
  }
  getMessage(): string { return this.message; }
  getCode(): number { return this.code; }
}

export class ReflectionNamedType {
  private readonly typeName: string;
  private readonly nullable: boolean;

  constructor(name: string, allowsNull = false) {
    this.typeName = name.replace(/^\\+/, "");
    this.nullable = allowsNull;
  }
  getName(): string { return this.typeName; }
  isBuiltin(): boolean { return BUILTIN_PHP_TYPES.has(this.typeName.toLowerCase()); }
  allowsNull(): boolean { return this.nullable || this.typeName.toLowerCase() === "mixed" || this.typeName.toLowerCase() === "null"; }
  __toString(): string { return (this.nullable && !this.typeName.startsWith("?") ? "?" : "") + this.typeName; }
}

export class ReflectionUnionType {
  private readonly types: ReflectionNamedType[];
  constructor(types: ReflectionNamedType[]) {
    this.types = types;
  }
  getTypes(): PhpArray { return PhpArray.from(this.types); }
  allowsNull(): boolean { return this.types.some((t) => t.getName().toLowerCase() === "null"); }
  __toString(): string { return this.types.map((t) => t.getName()).join("|"); }
}

function parseMetaType(raw: string): ReflectionNamedType | ReflectionUnionType | null {
  if (!raw) return null;
  if (raw.includes("|")) {
    const parts = raw.split("|").map((p) => p.trim()).filter(Boolean);
    const hasNull = parts.some((p) => p.toLowerCase() === "null");
    return new ReflectionUnionType(parts.map((p) => new ReflectionNamedType(p, hasNull)));
  }
  if (raw.startsWith("?")) {
    return new ReflectionNamedType(raw.slice(1), true);
  }
  return new ReflectionNamedType(raw, false);
}

// Meta param tuple: [name, typeStr, isOptional(0|1), isByRef(0|1), isVariadic(0|1), defaultVal?]
export class ReflectionParameter {
  private readonly paramName: string;
  private readonly typeObj: ReflectionNamedType | ReflectionUnionType | null;
  private readonly optional: boolean;
  private readonly byRef: boolean;
  private readonly variadic: boolean;
  private readonly hasDefault: boolean;
  private readonly defaultVal: any;
  private readonly pos: number;

  constructor(tuple: any[], pos: number) {
    this.paramName = String(tuple[0] ?? "");
    this.typeObj = parseMetaType(String(tuple[1] ?? ""));
    this.optional = Boolean(tuple[2]);
    this.byRef = Boolean(tuple[3]);
    this.variadic = Boolean(tuple[4]);
    this.hasDefault = tuple.length >= 6;
    this.defaultVal = this.hasDefault ? tuple[5] : null;
    this.pos = pos;
  }
  getName(): string { return this.paramName; }
  getPosition(): number { return this.pos; }
  hasType(): boolean { return this.typeObj !== null; }
  getType(): ReflectionNamedType | ReflectionUnionType | null { return this.typeObj; }
  isOptional(): boolean { return this.optional || this.variadic; }
  isDefaultValueAvailable(): boolean { return this.optional; }
  getDefaultValue(): any { return this.defaultVal; }
  isPassedByReference(): boolean { return this.byRef; }
  isVariadic(): boolean { return this.variadic; }
  allowsNull(): boolean {
    if (!this.typeObj) return true;
    return this.typeObj.allowsNull() || (this.hasDefault && this.defaultVal === null);
  }
}

export class ReflectionMethod {
  static readonly IS_STATIC = 1;
  static readonly IS_PUBLIC = 256;
  static readonly IS_PROTECTED = 512;
  static readonly IS_PRIVATE = 1024;
  static readonly IS_ABSTRACT = 2;
  static readonly IS_FINAL = 4;

  readonly name: string;
  readonly class: string;
  private readonly cls: any;
  private readonly flags: number;
  private readonly params: ReflectionParameter[];
  private readonly ctx: PhpContext;

  constructor(ctx: PhpContext, cls: any, className: string, methodName: string, flags: number, paramTuples: any[][]) {
    this.ctx = ctx;
    this.cls = cls;
    this.class = className;
    this.name = methodName;
    this.flags = flags || MOD_PUBLIC;
    this.params = (paramTuples ?? []).map((t, i) => new ReflectionParameter(t, i));
  }
  getName(): string { return this.name; }
  getDeclaringClass(): ReflectionClass { return new ReflectionClass(this.ctx, this.cls); }
  isPublic(): boolean { return (this.flags & (MOD_PROTECTED | MOD_PRIVATE)) === 0; }
  isProtected(): boolean { return (this.flags & MOD_PROTECTED) !== 0; }
  isPrivate(): boolean { return (this.flags & MOD_PRIVATE) !== 0; }
  isStatic(): boolean { return (this.flags & MOD_STATIC) !== 0; }
  isAbstract(): boolean { return (this.flags & MOD_ABSTRACT) !== 0; }
  isFinal(): boolean { return (this.flags & MOD_FINAL) !== 0; }
  isConstructor(): boolean { return this.name.toLowerCase() === "__construct"; }
  setAccessible(_accessible: boolean): void {}
  getParameters(): PhpArray { return PhpArray.from(this.params); }
  getNumberOfParameters(): number { return this.params.length; }
  getNumberOfRequiredParameters(): number {
    let req = 0;
    for (const p of this.params) if (!p.isOptional()) req++;
    return req;
  }
  invoke(obj: any, ...args: any[]): any {
    return this.invokeArgs(obj, args);
  }
  invokeArgs(obj: any, args: any = []): any {
    const list = args instanceof PhpArray ? args.values() : Array.isArray(args) ? args : [];
    const target = this.isStatic() || obj === null || obj === undefined ? this.cls : deref(obj);
    const mKey = "__m_" + this.name;
    if (typeof target?.[mKey] === "function") return target[mKey](...list);
    if (typeof target?.[this.name] === "function") return target[this.name](...list);
    // Case-insensitive lookup
    const lowM = mKey.toLowerCase();
    const lowN = this.name.toLowerCase();
    let proto = target;
    while (proto && proto !== Object.prototype && proto !== Function.prototype) {
      for (const k of Object.getOwnPropertyNames(proto)) {
        const l = k.toLowerCase();
        if ((l === lowM || l === lowN) && typeof target[k] === "function") return target[k](...list);
      }
      proto = Object.getPrototypeOf(proto);
    }
    throw new ReflectionException(`Method ${this.class}::${this.name}() does not exist`);
  }
}

export class ReflectionProperty {
  static readonly IS_STATIC = 1;
  static readonly IS_PUBLIC = 256;
  static readonly IS_PROTECTED = 512;
  static readonly IS_PRIVATE = 1024;

  readonly name: string;
  readonly class: string;
  private readonly cls: any;
  private readonly flags: number;

  constructor(cls: any, className: string, propName: string, flags: number) {
    this.cls = cls;
    this.class = className;
    this.name = propName;
    this.flags = flags || MOD_PUBLIC;
  }
  getName(): string { return this.name; }
  isPublic(): boolean { return (this.flags & (MOD_PROTECTED | MOD_PRIVATE)) === 0; }
  isProtected(): boolean { return (this.flags & MOD_PROTECTED) !== 0; }
  isPrivate(): boolean { return (this.flags & MOD_PRIVATE) !== 0; }
  isStatic(): boolean { return (this.flags & MOD_STATIC) !== 0; }
  setAccessible(_accessible: boolean): void {}
  getValue(obj?: any): any {
    if (this.isStatic() || obj === null || obj === undefined) return this.cls?.[this.name] ?? null;
    return deref(obj)?.[this.name] ?? null;
  }
  setValue(objOrVal: any, val?: any): void {
    if (this.isStatic() && arguments.length === 1) {
      this.cls[this.name] = objOrVal;
      return;
    }
    const target = deref(objOrVal);
    if (target && typeof target === "object") target[this.name] = val;
  }
}

function collectClassChainMeta(cls: any): {
  methods: Map<string, { name: string; owner: any; ownerName: string; flags: number; params: any[][] }>;
  props: Map<string, { name: string; owner: any; ownerName: string; flags: number }>;
  interfaces: Set<string>;
} {
  const methods = new Map<string, { name: string; owner: any; ownerName: string; flags: number; params: any[][] }>();
  const props = new Map<string, { name: string; owner: any; ownerName: string; flags: number }>();
  const interfaces = new Set<string>();

  let cur = cls;
  while (cur && cur !== Function.prototype && cur !== Object.prototype) {
    const meta = cur.__php_meta;
    const ownerName = meta?.n || cur.name || "";
    if (meta?.i && Array.isArray(meta.i)) {
      for (const iface of meta.i) interfaces.add(String(iface));
    }
    if (meta?.m && typeof meta.m === "object") {
      for (const [mName, info] of Object.entries<any>(meta.m)) {
        const low = mName.toLowerCase();
        if (!methods.has(low)) {
          methods.set(low, {
            name: mName,
            owner: cur,
            ownerName,
            flags: Number(info?.[0] ?? MOD_PUBLIC),
            params: Array.isArray(info?.[1]) ? info[1] : [],
          });
        }
      }
    }
    if (meta?.pr && typeof meta.pr === "object") {
      for (const [pName, pFlags] of Object.entries<any>(meta.pr)) {
        if (!props.has(pName)) {
          props.set(pName, { name: pName, owner: cur, ownerName, flags: Number(pFlags ?? MOD_PUBLIC) });
        }
      }
    }
    // Also discover JS prototype methods for built-in classes lacking __php_meta
    if (cur.prototype) {
      for (const k of Object.getOwnPropertyNames(cur.prototype)) {
        if (k === "constructor") continue;
        const clean = k.startsWith("__m_") ? k.slice(4) : k;
        const low = clean.toLowerCase();
        if (!methods.has(low) && typeof cur.prototype[k] === "function") {
          methods.set(low, { name: clean, owner: cur, ownerName, flags: MOD_PUBLIC, params: [] });
        }
      }
    }
    cur = Object.getPrototypeOf(cur);
  }
  return { methods, props, interfaces };
}

export class ReflectionClass {
  static readonly IS_IMPLICIT_ABSTRACT = 16;
  static readonly IS_EXPLICIT_ABSTRACT = 64;
  static readonly IS_FINAL = 32;

  readonly name: string;
  private readonly cls: any;
  private readonly ctx: PhpContext;

  constructor(ctx: PhpContext, objOrClass: any) {
    this.ctx = ctx;
    const raw = deref(objOrClass);
    if (typeof raw === "string") {
      const resolved = ctx.getClass(raw, true);
      if (!resolved) {
        throw new ReflectionException(`Class "${raw}" does not exist`);
      }
      this.cls = resolved;
      this.name = resolved.__php_meta?.n || raw.replace(/^\\+/, "");
    } else if (typeof raw === "function") {
      this.cls = raw;
      this.name = raw.__php_meta?.n || raw.name || "";
    } else if (raw && typeof raw === "object") {
      this.cls = raw.constructor;
      this.name = this.cls?.__php_meta?.n || this.cls?.name || "stdClass";
    } else {
      throw new ReflectionException(`Class "${phpStr(raw)}" does not exist`);
    }
  }

  getName(): string { return this.name; }
  getShortName(): string {
    const idx = this.name.lastIndexOf("\\");
    return idx >= 0 ? this.name.slice(idx + 1) : this.name;
  }
  getNamespaceName(): string {
    const idx = this.name.lastIndexOf("\\");
    return idx >= 0 ? this.name.slice(0, idx) : "";
  }
  getFileName(): string | false { return this.cls?.__php_meta?.file ?? false; }
  isAbstract(): boolean { return Boolean((this.cls?.__php_meta?.f ?? 0) & MOD_ABSTRACT); }
  isFinal(): boolean { return Boolean((this.cls?.__php_meta?.f ?? 0) & MOD_FINAL); }
  isInterface(): boolean { return Boolean(this.cls?.__php_meta?.isIface); }
  isTrait(): boolean { return Boolean(this.cls?.__php_meta?.isTrait); }
  isInstantiable(): boolean {
    if (this.isAbstract() || this.isInterface() || this.isTrait()) return false;
    const ctor = this.getConstructor();
    return ctor ? ctor.isPublic() : true;
  }
  getParentClass(): ReflectionClass | false {
    const pName = this.cls?.__php_meta?.p;
    if (pName) {
      const pCls = this.ctx.getClass(pName, true);
      if (pCls) return new ReflectionClass(this.ctx, pCls);
    }
    const proto = Object.getPrototypeOf(this.cls);
    if (proto && proto !== Function.prototype && proto !== Object.prototype && proto.name) {
      return new ReflectionClass(this.ctx, proto);
    }
    return false;
  }
  getInterfaceNames(): PhpArray {
    return PhpArray.from(Array.from(collectClassChainMeta(this.cls).interfaces));
  }
  implementsInterface(iface: string): boolean {
    const target = phpStr(iface).replace(/^\\+/, "").toLowerCase();
    for (const i of collectClassChainMeta(this.cls).interfaces) {
      if (i.replace(/^\\+/, "").toLowerCase() === target) return true;
    }
    return false;
  }
  isSubclassOf(clsName: string): boolean {
    const clean = phpStr(clsName).replace(/^\\+/, "");
    if (this.implementsInterface(clean)) return true;
    const target = this.ctx.getClass(clean, true);
    if (!target) return false;
    return this.cls !== target && this.cls.prototype instanceof target;
  }
  getConstructor(): ReflectionMethod | null {
    const info = collectClassChainMeta(this.cls).methods.get("__construct");
    if (!info) return null;
    return new ReflectionMethod(this.ctx, info.owner, info.ownerName, "__construct", info.flags, info.params);
  }
  hasMethod(name: string): boolean {
    return collectClassChainMeta(this.cls).methods.has(phpStr(name).toLowerCase());
  }
  getMethod(name: string): ReflectionMethod {
    const n = phpStr(name);
    const info = collectClassChainMeta(this.cls).methods.get(n.toLowerCase());
    if (!info) throw new ReflectionException(`Method ${this.name}::${n}() does not exist`);
    return new ReflectionMethod(this.ctx, info.owner, info.ownerName, info.name, info.flags, info.params);
  }
  getMethods(filter?: any): PhpArray {
    const f = filter !== undefined && filter !== null ? Number(filter) : 0;
    const out: ReflectionMethod[] = [];
    for (const info of collectClassChainMeta(this.cls).methods.values()) {
      const rm = new ReflectionMethod(this.ctx, info.owner, info.ownerName, info.name, info.flags, info.params);
      if (f) {
        const match =
          ((f & ReflectionMethod.IS_PUBLIC) && rm.isPublic()) ||
          ((f & ReflectionMethod.IS_PROTECTED) && rm.isProtected()) ||
          ((f & ReflectionMethod.IS_PRIVATE) && rm.isPrivate()) ||
          ((f & ReflectionMethod.IS_STATIC) && rm.isStatic()) ||
          ((f & ReflectionMethod.IS_ABSTRACT) && rm.isAbstract()) ||
          ((f & ReflectionMethod.IS_FINAL) && rm.isFinal());
        if (!match) continue;
      }
      out.push(rm);
    }
    return PhpArray.from(out);
  }
  hasProperty(name: string): boolean {
    return collectClassChainMeta(this.cls).props.has(phpStr(name));
  }
  getProperty(name: string): ReflectionProperty {
    const n = phpStr(name);
    const info = collectClassChainMeta(this.cls).props.get(n);
    if (!info) throw new ReflectionException(`Property ${this.name}::$${n} does not exist`);
    return new ReflectionProperty(info.owner, info.ownerName, info.name, info.flags);
  }
  getProperties(): PhpArray {
    const out: ReflectionProperty[] = [];
    for (const info of collectClassChainMeta(this.cls).props.values()) {
      out.push(new ReflectionProperty(info.owner, info.ownerName, info.name, info.flags));
    }
    return PhpArray.from(out);
  }
  hasConstant(name: string): boolean {
    return phpStr(name) in this.cls;
  }
  getConstant(name: string): any {
    const k = phpStr(name);
    return k in this.cls ? this.cls[k] : false;
  }
  getConstants(): PhpArray {
    const out = new PhpArray();
    for (const k of Object.keys(this.cls)) {
      if (k.startsWith("__php_") || k.startsWith("__m_")) continue;
      if (typeof this.cls[k] !== "function") out.set(k, this.cls[k]);
    }
    return out;
  }
  newInstance(...args: any[]): any {
    return new this.cls(...args);
  }
  newInstanceArgs(args: any = []): any {
    const list = args instanceof PhpArray ? args.values() : Array.isArray(args) ? args : [];
    return new this.cls(...list);
  }
  newInstanceWithoutConstructor(): any {
    const inst = Object.create(this.cls.prototype);
    if (typeof inst.__php_init_props === "function") inst.__php_init_props();
    return inst;
  }
}

export class ReflectionFunction {
  readonly name: string;
  private readonly fn: any;
  private readonly ctx: PhpContext;

  constructor(ctx: PhpContext, fnOrName: any) {
    this.ctx = ctx;
    const raw = deref(fnOrName);
    if (typeof raw === "string") {
      const f = ctx.functions.get(raw.replace(/^\\+/, "").toLowerCase());
      if (!f) throw new ReflectionException(`Function ${raw}() does not exist`);
      this.name = raw.replace(/^\\+/, "");
      this.fn = f;
    } else if (typeof raw === "function") {
      this.name = "{closure}";
      this.fn = raw;
    } else {
      throw new ReflectionException("Invalid callable passed to ReflectionFunction");
    }
  }
  getName(): string { return this.name; }
  getParameters(): PhpArray { return new PhpArray(); }
  invoke(...args: any[]): any { return this.fn(...args); }
  invokeArgs(args: any = []): any {
    const list = args instanceof PhpArray ? args.values() : Array.isArray(args) ? args : [];
    return this.fn(...list);
  }
}

export function installReflectionClasses(ctx: PhpContext): void {
  class BoundReflectionClass extends ReflectionClass {
    constructor(objOrClass: any) { super(ctx, objOrClass); }
  }
  class BoundReflectionObject extends ReflectionClass {
    constructor(obj: any) { super(ctx, obj); }
  }
  class BoundReflectionMethod extends ReflectionMethod {
    constructor(objOrClass: any, methodName?: string) {
      const raw = deref(objOrClass);
      let clsTarget: any = raw;
      let mName = methodName ? phpStr(methodName) : "";
      if (typeof raw === "string" && raw.includes("::") && !mName) {
        const parts = raw.split("::");
        clsTarget = parts[0];
        mName = parts[1];
      }
      const rc = new ReflectionClass(ctx, clsTarget);
      const rm = rc.getMethod(mName);
      super(ctx, (rm as any).cls, rm.class, rm.name, (rm as any).flags, (rm as any).params.map((p: any) => [
        p.getName(),
        p.getType()?.__toString?.() ?? "",
        p.isOptional() ? 1 : 0,
        p.isPassedByReference() ? 1 : 0,
        p.isVariadic() ? 1 : 0,
      ]));
    }
  }
  class BoundReflectionFunction extends ReflectionFunction {
    constructor(fnOrName: any) { super(ctx, fnOrName); }
  }
  ctx.defineClass("ReflectionException", ReflectionException);
  ctx.defineClass("ReflectionNamedType", ReflectionNamedType);
  ctx.defineClass("ReflectionUnionType", ReflectionUnionType);
  ctx.defineClass("ReflectionParameter", ReflectionParameter);
  ctx.defineClass("ReflectionProperty", ReflectionProperty);
  ctx.defineClass("ReflectionMethod", BoundReflectionMethod);
  ctx.defineClass("ReflectionClass", BoundReflectionClass);
  ctx.defineClass("ReflectionObject", BoundReflectionObject);
  ctx.defineClass("ReflectionFunction", BoundReflectionFunction);
}
