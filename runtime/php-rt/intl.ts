// Zero-IPC PHP `intl` Extension Shim backed by SliceVM/Boa's native Rust ICU (`Intl.*`) + RFC 3492 Punycode.
import { PhpArray, deref } from "./array.ts";
import { phpNum, phpStr } from "./coercion.ts";
import type { PhpContext } from "./context.ts";

function toBcp47(locale: string): string {
  const clean = phpStr(locale).trim().split("@")[0].split(".")[0].replace(/_/g, "-");
  return clean || "en-US";
}

// RFC 3492 Punycode encode/decode for idn_to_ascii / idn_to_utf8
const PUNY_BASE = 36;
const PUNY_TMIN = 1;
const PUNY_TMAX = 26;
const PUNY_SKEW = 38;
const PUNY_DAMP = 700;
const PUNY_INITIAL_BIAS = 72;
const PUNY_INITIAL_N = 128;

function punyAdapt(delta: number, numPoints: number, firstTime: boolean): number {
  delta = firstTime ? Math.floor(delta / PUNY_DAMP) : delta >> 1;
  delta += Math.floor(delta / numPoints);
  let k = 0;
  while (delta > ((PUNY_BASE - PUNY_TMIN) * PUNY_TMAX) >> 1) {
    delta = Math.floor(delta / (PUNY_BASE - PUNY_TMIN));
    k += PUNY_BASE;
  }
  return k + Math.floor(((PUNY_BASE - PUNY_TMIN + 1) * delta) / (delta + PUNY_SKEW));
}

function digitToBasic(digit: number): number {
  return digit + 22 + 75 * (digit < 26 ? 1 : 0);
}

function basicToDigit(cp: number): number {
  if (cp - 48 < 10) return cp - 22;
  if (cp - 65 < 26) return cp - 65;
  if (cp - 97 < 26) return cp - 97;
  return PUNY_BASE;
}

function punycodeEncode(input: string): string {
  const cps = Array.from(input, (ch) => ch.codePointAt(0)!);
  const out: number[] = [];
  for (const cp of cps) {
    if (cp < 0x80) out.push(cp);
  }
  const basicLen = out.length;
  let handled = basicLen;
  if (basicLen > 0) out.push(45); // '-'
  let n = PUNY_INITIAL_N;
  let delta = 0;
  let bias = PUNY_INITIAL_BIAS;
  while (handled < cps.length) {
    let m = 0x10ffff;
    for (const cp of cps) {
      if (cp >= n && cp < m) m = cp;
    }
    delta += (m - n) * (handled + 1);
    n = m;
    for (const cp of cps) {
      if (cp < n) delta++;
      if (cp === n) {
        let q = delta;
        for (let k = PUNY_BASE; ; k += PUNY_BASE) {
          const t = k <= bias ? PUNY_TMIN : k >= bias + PUNY_TMAX ? PUNY_TMAX : k - bias;
          if (q < t) break;
          out.push(digitToBasic(t + ((q - t) % (PUNY_BASE - t))));
          q = Math.floor((q - t) / (PUNY_BASE - t));
        }
        out.push(digitToBasic(q));
        bias = punyAdapt(delta, handled + 1, handled === basicLen);
        delta = 0;
        handled++;
      }
    }
    delta++;
    n++;
  }
  return String.fromCharCode(...out);
}

function punycodeDecode(input: string): string {
  const out: number[] = [];
  let basic = input.lastIndexOf("-");
  if (basic < 0) basic = 0;
  for (let j = 0; j < basic; j++) {
    out.push(input.charCodeAt(j));
  }
  let n = PUNY_INITIAL_N;
  let i = 0;
  let bias = PUNY_INITIAL_BIAS;
  for (let idx = basic > 0 ? basic + 1 : 0; idx < input.length; ) {
    const oldi = i;
    let w = 1;
    for (let k = PUNY_BASE; ; k += PUNY_BASE) {
      if (idx >= input.length) return input;
      const digit = basicToDigit(input.charCodeAt(idx++));
      if (digit >= PUNY_BASE) return input;
      i += digit * w;
      const t = k <= bias ? PUNY_TMIN : k >= bias + PUNY_TMAX ? PUNY_TMAX : k - bias;
      if (digit < t) break;
      w *= PUNY_BASE - t;
    }
    const len = out.length + 1;
    bias = punyAdapt(i - oldi, len, oldi === 0);
    n += Math.floor(i / len);
    i %= len;
    out.splice(i++, 0, n);
  }
  return String.fromCodePoint(...out);
}

export function installIntlExtension(ctx: PhpContext): void {
  // Constants
  ctx.constants.set("INTL_IDNA_VARIANT_2003", 0);
  ctx.constants.set("INTL_IDNA_VARIANT_UTS46", 1);
  ctx.constants.set("IDNA_DEFAULT", 0);
  ctx.constants.set("IDNA_NONTRANSITIONAL_TO_ASCII", 16);
  ctx.constants.set("IDNA_NONTRANSITIONAL_TO_UNICODE", 32);
  ctx.constants.set("U_ZERO_ERROR", 0);
  ctx.constants.set("INTL_MAX_LOCALE_LEN", 156);

  let lastIntlErrorCode = 0;
  let lastIntlErrorMsg = "U_ZERO_ERROR";

  // NumberFormatter
  class PhpNumberFormatter {
    static PATTERN_DECIMAL = 0;
    static DECIMAL = 1;
    static CURRENCY = 2;
    static PERCENT = 3;
    static SCIENTIFIC = 4;
    static SPELLOUT = 5;
    static ORDINAL = 6;
    static DURATION = 7;
    static PATTERN_RULEBASED = 9;
    static IGNORE = 0;
    static DEFAULT_STYLE = 1;
    static CURRENCY_ACCOUNTING = 12;

    static PARSE_INT_ONLY = 0;
    static GROUPING_USED = 1;
    static DECIMAL_ALWAYS_SHOWN = 2;
    static MAX_INTEGER_DIGITS = 3;
    static MIN_INTEGER_DIGITS = 4;
    static INTEGER_DIGITS = 5;
    static MAX_FRACTION_DIGITS = 6;
    static MIN_FRACTION_DIGITS = 7;
    static FRACTION_DIGITS = 8;
    static MULTIPLIER = 9;
    static GROUPING_SIZE = 10;
    static ROUNDING_MODE = 11;
    static ROUNDING_INCREMENT = 12;
    static FORMAT_WIDTH = 13;
    static PADDING_POSITION = 14;
    static SECONDARY_GROUPING_SIZE = 15;
    static SIGNIFICANT_DIGITS_USED = 16;
    static MIN_SIGNIFICANT_DIGITS = 17;
    static MAX_SIGNIFICANT_DIGITS = 18;
    static LENIENT_PARSE = 19;
    static CURRENCY_CODE = 5;

    static DECIMAL_SEPARATOR_SYMBOL = 0;
    static GROUPING_SEPARATOR_SYMBOL = 1;
    static CURRENCY_SYMBOL = 8;
    static INTL_CURRENCY_SYMBOL = 9;
    static MONETARY_SEPARATOR_SYMBOL = 10;

    static ROUND_CEILING = 0;
    static ROUND_FLOOR = 1;
    static ROUND_DOWN = 2;
    static ROUND_UP = 3;
    static ROUND_HALFEVEN = 4;
    static ROUND_HALFDOWN = 5;
    static ROUND_HALFUP = 6;

    static TYPE_DEFAULT = 0;
    static TYPE_INT32 = 1;
    static TYPE_INT64 = 2;
    static TYPE_DOUBLE = 3;
    static TYPE_CURRENCY = 4;

    private locale: string;
    private style: number;
    private attrs = new Map<number, number>();
    private textAttrs = new Map<number, string>();
    private symbols = new Map<number, string>();

    constructor(locale: any = "en_US", style: any = 1, _pattern?: any) {
      this.locale = phpStr(locale) || "en_US";
      this.style = Number(style) || 1;
    }
    static create(locale: any, style: any, pattern?: any) {
      return new PhpNumberFormatter(locale, style, pattern);
    }
    static __m_create(locale: any, style: any, pattern?: any) {
      return new PhpNumberFormatter(locale, style, pattern);
    }
    setAttribute(attr: any, value: any): boolean {
      this.attrs.set(Number(attr), Number(value));
      return true;
    }
    getAttribute(attr: any): number | false {
      const v = this.attrs.get(Number(attr));
      return v === undefined ? false : v;
    }
    setTextAttribute(attr: any, value: any): boolean {
      this.textAttrs.set(Number(attr), phpStr(value));
      return true;
    }
    getTextAttribute(attr: any): string | false {
      const v = this.textAttrs.get(Number(attr));
      return v === undefined ? false : v;
    }
    setSymbol(attr: any, value: any): boolean {
      this.symbols.set(Number(attr), phpStr(value));
      return true;
    }
    getSymbol(attr: any): string {
      const k = Number(attr);
      if (this.symbols.has(k)) return this.symbols.get(k)!;
      try {
        const parts = new Intl.NumberFormat(toBcp47(this.locale)).formatToParts(1234.5);
        if (k === PhpNumberFormatter.DECIMAL_SEPARATOR_SYMBOL) {
          return parts.find((p) => p.type === "decimal")?.value ?? ".";
        }
        if (k === PhpNumberFormatter.GROUPING_SEPARATOR_SYMBOL) {
          return parts.find((p) => p.type === "group")?.value ?? ",";
        }
      } catch {}
      return "";
    }
    getLocale(): string {
      return this.locale;
    }
    getErrorCode(): number {
      return 0;
    }
    getErrorMessage(): string {
      return "U_ZERO_ERROR";
    }
    private buildOptions(currency?: string): Intl.NumberFormatOptions {
      const opts: Intl.NumberFormatOptions = {};
      if (currency || this.style === PhpNumberFormatter.CURRENCY || this.style === PhpNumberFormatter.CURRENCY_ACCOUNTING) {
        opts.style = "currency";
        opts.currency = currency || this.textAttrs.get(PhpNumberFormatter.CURRENCY_CODE) || "USD";
        if (this.style === PhpNumberFormatter.CURRENCY_ACCOUNTING) {
          (opts as any).currencySign = "accounting";
        }
      } else if (this.style === PhpNumberFormatter.PERCENT) {
        opts.style = "percent";
      } else if (this.style === PhpNumberFormatter.SCIENTIFIC) {
        opts.notation = "scientific";
      } else {
        opts.style = "decimal";
      }
      if (this.attrs.has(PhpNumberFormatter.GROUPING_USED)) {
        opts.useGrouping = Boolean(this.attrs.get(PhpNumberFormatter.GROUPING_USED));
      }
      if (this.attrs.has(PhpNumberFormatter.FRACTION_DIGITS)) {
        const fd = this.attrs.get(PhpNumberFormatter.FRACTION_DIGITS)!;
        opts.minimumFractionDigits = fd;
        opts.maximumFractionDigits = fd;
      }
      if (this.attrs.has(PhpNumberFormatter.MIN_FRACTION_DIGITS)) {
        opts.minimumFractionDigits = this.attrs.get(PhpNumberFormatter.MIN_FRACTION_DIGITS)!;
      }
      if (this.attrs.has(PhpNumberFormatter.MAX_FRACTION_DIGITS)) {
        opts.maximumFractionDigits = this.attrs.get(PhpNumberFormatter.MAX_FRACTION_DIGITS)!;
      }
      return opts;
    }
    format(num: any, _type?: any): string | false {
      const n = phpNum(num);
      if (!Number.isFinite(n)) return false;
      try {
        return new Intl.NumberFormat(toBcp47(this.locale), this.buildOptions()).format(n);
      } catch {
        return String(n);
      }
    }
    formatCurrency(amount: any, currency: any): string | false {
      const n = phpNum(amount);
      if (!Number.isFinite(n)) return false;
      const cur = phpStr(currency).toUpperCase() || "USD";
      try {
        return new Intl.NumberFormat(toBcp47(this.locale), this.buildOptions(cur)).format(n);
      } catch {
        return `${cur} ${n.toFixed(2)}`;
      }
    }
    parse(str: any, type: any = 3): number | false {
      const cleaned = phpStr(str).replace(/[^\d.,\-+]/g, "").replace(/,/g, "");
      const v = Number(cleaned);
      if (!Number.isFinite(v)) return false;
      return Number(type) === PhpNumberFormatter.TYPE_INT32 || Number(type) === PhpNumberFormatter.TYPE_INT64
        ? Math.trunc(v)
        : v;
    }
  }
  ctx.defineClass("NumberFormatter", PhpNumberFormatter);

  // IntlDateFormatter
  class PhpIntlDateFormatter {
    static FULL = 0;
    static LONG = 1;
    static MEDIUM = 2;
    static SHORT = 3;
    static NONE = -1;
    static GREGORIAN = 1;
    static TRADITIONAL = 0;

    private locale: string;
    private dateType: number;
    private timeType: number;
    private tz: string;
    private pattern = "";

    constructor(locale: any = "en_US", dateType: any = 0, timeType: any = 0, timezone: any = "UTC", _calendar: any = 1, pattern: any = "") {
      this.locale = phpStr(locale) || "en_US";
      this.dateType = dateType === null || dateType === undefined ? 0 : Number(dateType);
      this.timeType = timeType === null || timeType === undefined ? 0 : Number(timeType);
      this.tz = typeof timezone === "object" && timezone?.getName ? phpStr(timezone.getName()) : phpStr(timezone || "UTC") || "UTC";
      this.pattern = phpStr(pattern || "");
    }
    static create(locale: any, dateType: any, timeType: any, timezone?: any, calendar?: any, pattern?: any) {
      return new PhpIntlDateFormatter(locale, dateType, timeType, timezone, calendar, pattern);
    }
    static __m_create(locale: any, dateType: any, timeType: any, timezone?: any, calendar?: any, pattern?: any) {
      return new PhpIntlDateFormatter(locale, dateType, timeType, timezone, calendar, pattern);
    }
    getLocale(): string { return this.locale; }
    getTimeZoneId(): string { return this.tz; }
    setTimeZone(tz: any): boolean { this.tz = phpStr(tz) || "UTC"; return true; }
    getPattern(): string { return this.pattern; }
    setPattern(p: any): boolean { this.pattern = phpStr(p); return true; }
    getErrorCode(): number { return 0; }
    getErrorMessage(): string { return "U_ZERO_ERROR"; }
    format(value: any): string | false {
      const v = deref(value);
      let d: Date;
      if (v && typeof v === "object" && typeof v.getTimestamp === "function") {
        d = new Date(Number(v.getTimestamp()) * 1000);
      } else if (typeof v === "number") {
        d = new Date(v * 1000);
      } else {
        d = new Date(phpStr(v));
      }
      if (Number.isNaN(d.getTime())) return false;
      const mapStyle = (t: number): "full" | "long" | "medium" | "short" | undefined =>
        t === 0 ? "full" : t === 1 ? "long" : t === 2 ? "medium" : t === 3 ? "short" : undefined;
      const opts: Intl.DateTimeFormatOptions = { timeZone: this.tz || "UTC" };
      const ds = mapStyle(this.dateType);
      const ts = mapStyle(this.timeType);
      if (ds) opts.dateStyle = ds;
      if (ts) opts.timeStyle = ts;
      try {
        return new Intl.DateTimeFormat(toBcp47(this.locale), opts).format(d);
      } catch {
        return d.toISOString();
      }
    }
    parse(str: any): number | false {
      const ms = Date.parse(phpStr(str));
      return Number.isNaN(ms) ? false : Math.floor(ms / 1000);
    }
  }
  ctx.defineClass("IntlDateFormatter", PhpIntlDateFormatter);

  // Collator
  class PhpCollator {
    static SORT_REGULAR = 0;
    static SORT_STRING = 1;
    static SORT_NUMERIC = 2;
    static STRENGTH = 5;
    static PRIMARY = 0;
    static SECONDARY = 1;
    static TERTIARY = 2;
    static DEFAULT_STRENGTH = 2;
    static NUMERIC_COLLATION = 7;
    static ON = 17;
    static OFF = 16;

    private locale: string;
    private numeric = false;
    constructor(locale: any = "en_US") {
      this.locale = phpStr(locale) || "en_US";
    }
    static create(locale: any) { return new PhpCollator(locale); }
    static __m_create(locale: any) { return new PhpCollator(locale); }
    getLocale(): string { return this.locale; }
    setAttribute(attr: any, val: any): boolean {
      if (Number(attr) === PhpCollator.NUMERIC_COLLATION) this.numeric = Number(val) === PhpCollator.ON;
      return true;
    }
    compare(a: any, b: any): number {
      try {
        const cmp = new Intl.Collator(toBcp47(this.locale), { numeric: this.numeric }).compare(phpStr(a), phpStr(b));
        return cmp < 0 ? -1 : cmp > 0 ? 1 : 0;
      } catch {
        const sa = phpStr(a), sb = phpStr(b);
        return sa < sb ? -1 : sa > sb ? 1 : 0;
      }
    }
    sort(arr: any): boolean {
      const a = deref(arr);
      if (!(a instanceof PhpArray)) return false;
      const vals = Array.from(a.values()).sort((x, y) => this.compare(x, y));
      a.restoreRaw([], 0);
      for (let i = 0; i < vals.length; i++) a.set(i, vals[i]);
      return true;
    }
    asort(arr: any): boolean {
      const a = deref(arr);
      if (!(a instanceof PhpArray)) return false;
      const entries = Array.from(a.entries()).sort((x, y) => this.compare(x[1], y[1]));
      a.restoreRaw([], 0);
      for (const [k, v] of entries) a.set(k, v);
      return true;
    }
  }
  ctx.defineClass("Collator", PhpCollator);

  // Normalizer
  const normFormName = (form: any): "NFC" | "NFD" | "NFKC" | "NFKD" => {
    const f = Number(form);
    if (f === 4 || f === 2) return "NFD";
    if (f === 8 || f === 3) return "NFKD";
    if (f === 32 || f === 5) return "NFKC";
    return "NFC";
  };
  class PhpNormalizer {
    static FORM_D = 4;
    static NFD = 4;
    static FORM_KD = 8;
    static NFKD = 8;
    static FORM_C = 16;
    static NFC = 16;
    static FORM_KC = 32;
    static NFKC = 32;
    static normalize(str: any, form: any = 16): string {
      return phpStr(str).normalize(normFormName(form));
    }
    static __m_normalize(str: any, form: any = 16): string {
      return phpStr(str).normalize(normFormName(form));
    }
    static isNormalized(str: any, form: any = 16): boolean {
      const s = phpStr(str);
      return s === s.normalize(normFormName(form));
    }
    static __m_isNormalized(str: any, form: any = 16): boolean {
      const s = phpStr(str);
      return s === s.normalize(normFormName(form));
    }
  }
  ctx.defineClass("Normalizer", PhpNormalizer);
  ctx.defineFn("normalizer_normalize", (str: any, form: any = 16) => PhpNormalizer.normalize(str, form));
  ctx.defineFn("normalizer_is_normalized", (str: any, form: any = 16) => PhpNormalizer.isNormalized(str, form));

  // Locale
  let defaultLocale = "en_US";
  const parseLoc = (raw: any): Record<string, string> => {
    const s = phpStr(raw).trim().replace(/-/g, "_");
    const parts = s.split("_").filter(Boolean);
    const out: Record<string, string> = {};
    if (parts[0]) out.language = parts[0].toLowerCase();
    for (let i = 1; i < parts.length; i++) {
      const p = parts[i];
      if (p.length === 4 && !out.script) out.script = p[0].toUpperCase() + p.slice(1).toLowerCase();
      else if ((p.length === 2 || /^\d{3}$/.test(p)) && !out.region) out.region = p.toUpperCase();
      else if (!out.variant0) out.variant0 = p;
    }
    return out;
  };
  class PhpLocale {
    static DEFAULT_LOCALE = null;
    static getDefault(): string { return defaultLocale; }
    static __m_getDefault(): string { return defaultLocale; }
    static setDefault(loc: any): boolean { defaultLocale = phpStr(loc) || "en_US"; return true; }
    static __m_setDefault(loc: any): boolean { defaultLocale = phpStr(loc) || "en_US"; return true; }
    static getPrimaryLanguage(loc: any): string { return parseLoc(loc).language || ""; }
    static __m_getPrimaryLanguage(loc: any): string { return parseLoc(loc).language || ""; }
    static getRegion(loc: any): string { return parseLoc(loc).region || ""; }
    static __m_getRegion(loc: any): string { return parseLoc(loc).region || ""; }
    static getScript(loc: any): string { return parseLoc(loc).script || ""; }
    static __m_getScript(loc: any): string { return parseLoc(loc).script || ""; }
    static parseLocale(loc: any): PhpArray { return PhpArray.from(parseLoc(loc)); }
    static __m_parseLocale(loc: any): PhpArray { return PhpArray.from(parseLoc(loc)); }
    static canonicalize(loc: any): string {
      const p = parseLoc(loc);
      return [p.language, p.script, p.region].filter(Boolean).join("_");
    }
    static __m_canonicalize(loc: any): string { return PhpLocale.canonicalize(loc); }
    static acceptFromHttp(header: any): string {
      const first = phpStr(header).split(",")[0]?.split(";")[0]?.trim() || "en_US";
      return PhpLocale.canonicalize(first) || "en_US";
    }
    static __m_acceptFromHttp(header: any): string { return PhpLocale.acceptFromHttp(header); }
  }
  ctx.defineClass("Locale", PhpLocale);
  ctx.defineFn("locale_get_default", () => PhpLocale.getDefault());
  ctx.defineFn("locale_set_default", (l: any) => PhpLocale.setDefault(l));
  ctx.defineFn("locale_get_primary_language", (l: any) => PhpLocale.getPrimaryLanguage(l));
  ctx.defineFn("locale_get_region", (l: any) => PhpLocale.getRegion(l));
  ctx.defineFn("locale_canonicalize", (l: any) => PhpLocale.canonicalize(l));
  ctx.defineFn("locale_accept_from_http", (h: any) => PhpLocale.acceptFromHttp(h));

  // IDNA (idn_to_ascii / idn_to_utf8)
  ctx.defineFn("idn_to_ascii", (domain: any) => {
    const d = phpStr(domain).trim();
    if (!d) return false;
    return d
      .split(".")
      .map((label) => (/^[\x00-\x7f]*$/.test(label) ? label.toLowerCase() : "xn--" + punycodeEncode(label.toLowerCase().normalize("NFC"))))
      .join(".");
  });
  ctx.defineFn("idn_to_utf8", (domain: any) => {
    const d = phpStr(domain).trim();
    if (!d) return false;
    return d
      .split(".")
      .map((label) => (label.toLowerCase().startsWith("xn--") ? punycodeDecode(label.slice(4)) : label))
      .join(".");
  });

  // Grapheme & error helpers
  ctx.defineFn("grapheme_strlen", (s: any) => Array.from(phpStr(s)).length);
  ctx.defineFn("grapheme_substr", (s: any, offset: any, length?: any) => {
    const chars = Array.from(phpStr(s));
    const start = Number(offset) < 0 ? Math.max(0, chars.length + Number(offset)) : Number(offset) || 0;
    if (length === undefined || length === null) return chars.slice(start).join("");
    const len = Number(length);
    const end = len < 0 ? Math.max(start, chars.length + len) : start + len;
    return chars.slice(start, end).join("");
  });
  ctx.defineFn("grapheme_strpos", (haystack: any, needle: any, offset: any = 0) => {
    const h = Array.from(phpStr(haystack));
    const n = Array.from(phpStr(needle));
    if (n.length === 0) return false;
    const start = Math.max(0, Number(offset) || 0);
    for (let i = start; i <= h.length - n.length; i++) {
      let ok = true;
      for (let j = 0; j < n.length; j++) {
        if (h[i + j] !== n[j]) { ok = false; break; }
      }
      if (ok) return i;
    }
    return false;
  });
  ctx.defineFn("intl_get_error_code", () => lastIntlErrorCode);
  ctx.defineFn("intl_get_error_message", () => lastIntlErrorMsg);
  ctx.defineFn("intl_is_failure", (code: any) => Number(code) > 0);
}
