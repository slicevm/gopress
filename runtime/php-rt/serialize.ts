/**
 * @gopress/php-rt — Real PHP serialize() / unserialize() & WordPress is_serialized()
 *
 * Handles UTF-8 byte lengths accurately (matching PHP's byte-counted s:<len>:"..."),
 * PhpArray int/string keys, stdClass/class objects, allowed_classes option,
 * special floats (INF, -INF, NAN), and backreferences (r:/R:).
 */

import { PhpArray, deref } from "./array.ts";
import { utf8ToBytes } from "./crypto.ts";

function utf8ByteLength(s: string): number {
  return utf8ToBytes(s).length;
}

/** Decode UTF-8 bytes back into a JS string. */
function bytesToUtf8(bytes: Uint8Array, start: number, end: number): string {
  let out = "";
  let i = start;
  while (i < end) {
    const b0 = bytes[i++];
    if (b0 < 0x80) {
      out += String.fromCharCode(b0);
    } else if ((b0 & 0xe0) === 0xc0 && i < end) {
      const b1 = bytes[i++];
      out += String.fromCharCode(((b0 & 0x1f) << 6) | (b1 & 0x3f));
    } else if ((b0 & 0xf0) === 0xe0 && i + 1 < end) {
      const b1 = bytes[i++];
      const b2 = bytes[i++];
      out += String.fromCharCode(((b0 & 0x0f) << 12) | ((b1 & 0x3f) << 6) | (b2 & 0x3f));
    } else if ((b0 & 0xf8) === 0xf0 && i + 2 < end) {
      const b1 = bytes[i++];
      const b2 = bytes[i++];
      const b3 = bytes[i++];
      const cp = (((b0 & 0x07) << 18) | ((b1 & 0x3f) << 12) | ((b2 & 0x3f) << 6) | (b3 & 0x3f)) - 0x10000;
      out += String.fromCharCode(0xd800 + (cp >> 10), 0xdc00 + (cp & 0x3ff));
    } else {
      out += String.fromCharCode(b0);
    }
  }
  return out;
}

/** Serialize any PHP value (null, bool, int, float, string, PhpArray, object) into PHP serialization wire format. */
export function phpSerialize(val: any): string {
  const seen = new Map<any, number>();
  let refCounter = 0;

  const ser = (raw: any, depth: number): string => {
    const v = deref(raw);
    if (depth > 32) return "N;";
    refCounter++;
    if (v === null || v === undefined) return "N;";
    if (typeof v === "boolean") return v ? "b:1;" : "b:0;";
    if (typeof v === "number") {
      if (Number.isNaN(v)) return "d:NAN;";
      if (!Number.isFinite(v)) return v > 0 ? "d:INF;" : "d:-INF;";
      if (Number.isInteger(v) && v >= -9007199254740991 && v <= 9007199254740991) {
        return `i:${v};`;
      }
      return `d:${v};`;
    }
    if (typeof v === "string") {
      return `s:${utf8ByteLength(v)}:"${v}";`;
    }
    if (v instanceof PhpArray) {
      const entries = v.entries();
      let body = "";
      for (const [k, item] of entries) {
        const keySer = typeof k === "number" || /^-?(0|[1-9]\d*)$/.test(String(k))
          ? `i:${Number(k)};`
          : `s:${utf8ByteLength(String(k))}:"${String(k)}";`;
        body += keySer + ser(item, depth + 1);
      }
      return `a:${entries.length}:{${body}}`;
    }
    if (Array.isArray(v)) {
      let body = "";
      for (let i = 0; i < v.length; i++) {
        body += `i:${i};${ser(v[i], depth + 1)}`;
      }
      return `a:${v.length}:{${body}}`;
    }
    if (typeof v === "object") {
      const prevId = seen.get(v);
      if (prevId !== undefined) return `r:${prevId};`;
      seen.set(v, refCounter);
      const ctorName = (v.constructor?.__php_meta?.n)
        || (v.constructor && v.constructor.name && v.constructor.name !== "Object" ? v.constructor.name : "stdClass");
      let keys: string[];
      if (typeof v.__m___sleep === "function") {
        const sleepRes = v.__m___sleep();
        keys = sleepRes instanceof PhpArray ? sleepRes.values().map(String) : Object.keys(v).filter((k) => !k.startsWith("__php_"));
      } else {
        keys = Object.keys(v).filter((k) => !k.startsWith("__php_"));
      }
      let body = "";
      for (const k of keys) {
        body += `s:${utf8ByteLength(k)}:"${k}";${ser(v[k], depth + 1)}`;
      }
      return `O:${utf8ByteLength(ctorName)}:"${ctorName}":${keys.length}:{${body}}`;
    }
    return "N;";
  };

  return ser(val, 0);
}

export interface UnserializeOptions {
  allowedClasses?: boolean | string[];
  classResolver?: (name: string) => any;
}

/** Parse PHP serialized wire format back into native GoPress PHP values (PhpArray, primitives, objects). */
export function phpUnserialize(raw: string, opts?: UnserializeOptions): { ok: boolean; value: any } {
  if (typeof raw !== "string" || raw.length === 0) return { ok: false, value: false };
  const bytes = utf8ToBytes(raw);
  let pos = 0;
  const refs: any[] = [];

  const peek = () => (pos < bytes.length ? bytes[pos] : -1);
  const expectByte = (ch: number): boolean => {
    if (pos < bytes.length && bytes[pos] === ch) {
      pos++;
      return true;
    }
    return false;
  };
  const readUntil = (delim: number): string | null => {
    const start = pos;
    while (pos < bytes.length && bytes[pos] !== delim) pos++;
    if (pos >= bytes.length) return null;
    const str = bytesToUtf8(bytes, start, pos);
    pos++; // consume delim
    return str;
  };
  const readLength = (): number => {
    const numStr = readUntil(58); // ':'
    if (numStr === null || !/^\d+$/.test(numStr)) return -1;
    return parseInt(numStr, 10);
  };

  const parseValue = (): { ok: boolean; val: any } => {
    if (pos >= bytes.length) return { ok: false, val: false };
    const tag = String.fromCharCode(bytes[pos++]);
    const refIdx = refs.length;
    refs.push(null);

    switch (tag) {
      case "N": {
        if (!expectByte(59)) return { ok: false, val: false }; // ';'
        refs[refIdx] = null;
        return { ok: true, val: null };
      }
      case "b": {
        if (!expectByte(58)) return { ok: false, val: false };
        const s = readUntil(59);
        if (s !== "0" && s !== "1") return { ok: false, val: false };
        const v = s === "1";
        refs[refIdx] = v;
        return { ok: true, val: v };
      }
      case "i": {
        if (!expectByte(58)) return { ok: false, val: false };
        const s = readUntil(59);
        if (s === null || !/^-?\d+$/.test(s)) return { ok: false, val: false };
        const v = parseInt(s, 10);
        refs[refIdx] = v;
        return { ok: true, val: v };
      }
      case "d": {
        if (!expectByte(58)) return { ok: false, val: false };
        const s = readUntil(59);
        if (s === null) return { ok: false, val: false };
        let v: number;
        if (s === "INF") v = Infinity;
        else if (s === "-INF") v = -Infinity;
        else if (s === "NAN") v = NaN;
        else {
          v = Number(s);
          if (Number.isNaN(v)) return { ok: false, val: false };
        }
        refs[refIdx] = v;
        return { ok: true, val: v };
      }
      case "s": {
        if (!expectByte(58)) return { ok: false, val: false };
        const len = readLength();
        if (len < 0 || !expectByte(34)) return { ok: false, val: false }; // '"'
        if (pos + len > bytes.length) return { ok: false, val: false };
        const s = bytesToUtf8(bytes, pos, pos + len);
        pos += len;
        if (!expectByte(34) || !expectByte(59)) return { ok: false, val: false }; // '";'
        refs[refIdx] = s;
        return { ok: true, val: s };
      }
      case "a": {
        if (!expectByte(58)) return { ok: false, val: false };
        const count = readLength();
        if (count < 0 || !expectByte(123)) return { ok: false, val: false }; // '{'
        const arr = new PhpArray();
        refs[refIdx] = arr;
        for (let i = 0; i < count; i++) {
          const kRes = parseValue();
          if (!kRes.ok) return { ok: false, val: false };
          const vRes = parseValue();
          if (!vRes.ok) return { ok: false, val: false };
          arr.set(kRes.val, vRes.val);
        }
        if (!expectByte(125)) return { ok: false, val: false }; // '}'
        return { ok: true, val: arr };
      }
      case "O": {
        if (!expectByte(58)) return { ok: false, val: false };
        const clsLen = readLength();
        if (clsLen < 0 || !expectByte(34) || pos + clsLen > bytes.length) return { ok: false, val: false };
        const clsName = bytesToUtf8(bytes, pos, pos + clsLen);
        pos += clsLen;
        if (!expectByte(34) || !expectByte(58)) return { ok: false, val: false }; // '":'
        const propCount = readLength();
        if (propCount < 0 || !expectByte(123)) return { ok: false, val: false }; // '{'

        const allowed = opts?.allowedClasses;
        const canInstantiate =
          allowed === undefined ||
          allowed === true ||
          (Array.isArray(allowed) && allowed.some((c) => c.toLowerCase() === clsName.toLowerCase()));

        let obj: any = {};
        if (clsName !== "stdClass" && canInstantiate && opts?.classResolver) {
          const Cls = opts.classResolver(clsName);
          if (Cls && typeof Cls === "function") {
            obj = Object.create(Cls.prototype);
          }
        } else if (!canInstantiate && clsName !== "stdClass") {
          obj = { __PHP_Incomplete_Class_Name: clsName };
        }
        refs[refIdx] = obj;

        for (let i = 0; i < propCount; i++) {
          const kRes = parseValue();
          if (!kRes.ok) return { ok: false, val: false };
          const vRes = parseValue();
          if (!vRes.ok) return { ok: false, val: false };
          let propKey = String(kRes.val);
          // Strip PHP private/protected NUL-mangled prefix: "\0ClassName\0prop" or "\0*\0prop"
          if (propKey.startsWith("\0")) {
            const secondNul = propKey.indexOf("\0", 1);
            if (secondNul >= 0) propKey = propKey.slice(secondNul + 1);
          }
          obj[propKey] = vRes.val;
        }
        if (!expectByte(125)) return { ok: false, val: false }; // '}'
        return { ok: true, val: obj };
      }
      case "r":
      case "R": {
        if (!expectByte(58)) return { ok: false, val: false };
        const idxStr = readUntil(59);
        if (idxStr === null || !/^\d+$/.test(idxStr)) return { ok: false, val: false };
        const idx = parseInt(idxStr, 10) - 1;
        const target = idx >= 0 && idx < refs.length ? refs[idx] : null;
        refs[refIdx] = target;
        return { ok: true, val: target };
      }
      default:
        return { ok: false, val: false };
    }
  };

  const res = parseValue();
  if (!res.ok) return { ok: false, value: false };
  // Allow optional trailing whitespace
  while (pos < bytes.length && (peek() === 32 || peek() === 9 || peek() === 10 || peek() === 13)) pos++;
  return { ok: true, value: res.val };
}

/** Matches WordPress's is_serialized($data, $strict = true). */
export function isSerialized(data: any, strict = true): boolean {
  if (typeof data !== "string") return false;
  const s = data.trim();
  if (s === "N;") return true;
  if (s.length < 4) return false;
  if (s[1] !== ":") return false;
  if (strict) {
    const last = s[s.length - 1];
    if (last !== ";" && last !== "}") return false;
  } else {
    const semi = s.indexOf(";");
    const brace = s.indexOf("}");
    if (semi === -1 && brace === -1) return false;
    if (semi !== -1 && semi < 3) return false;
    if (brace !== -1 && brace < 4) return false;
  }
  const token = s[0];
  switch (token) {
    case "s":
      if (strict) {
        if (s[s.length - 2] !== '"') return false;
      } else if (!s.includes('"')) {
        return false;
      }
      return /^s:[0-9]+:/.test(s);
    case "a":
    case "O":
    case "E":
      return /^[aOE]:[0-9]+:/.test(s);
    case "b":
    case "i":
    case "d": {
      const end = strict ? "$" : "";
      return new RegExp(`^${token}:[0-9.E+-]+;${end}`).test(s);
    }
    default:
      return false;
  }
}

/** Matches WordPress's is_serialized_string($data). */
export function isSerializedString(data: any): boolean {
  if (typeof data !== "string") return false;
  const s = data.trim();
  if (s.length < 4) return false;
  if (s[1] !== ":") return false;
  if (s[s.length - 1] !== ";") return false;
  if (s[0] !== "s") return false;
  if (s[s.length - 2] !== '"') return false;
  return /^s:[0-9]+:"[\s\S]*";$/.test(s);
}
