/**
 * @gopress/wp-sdk — Shared WordPress Core Types, Escapers & Query Helpers
 */

import { PhpArray, phpStr } from "../php-rt/context.ts";
import { wpEscUrl } from "./kses.ts";

export class WP_Post_Type {
  static __php_meta = { n: "WP_Post_Type", p: "", i: [], f: 0, file: "", m: {}, pr: {} };
  name = "";
  label = "";
  labels: Record<string, any> = {};
  public = false;
  publicly_queryable = false;
  show_ui = false;
  show_in_menu: boolean | string = false;
  show_in_rest = false;
  hierarchical = false;
  has_archive: boolean | string = false;
  rewrite: any = false;
  menu_icon = "";
  menu_position = 0;
  _builtin = false;
  capability_type = "post";
  cap: Record<string, string> = {};
  [key: string]: any;
  constructor(init?: Record<string, any>) {
    if (init && typeof init === "object") Object.assign(this, init);
    const capType = typeof this.capability_type === "string" && this.capability_type ? this.capability_type : (this.name === "page" ? "page" : "post");
    const plural = capType === "page" ? "pages" : `${capType}s`;
    if (!this.cap || Object.keys(this.cap).length === 0) {
      this.cap = {
        edit_post: `edit_${capType}`,
        read_post: `read_${capType}`,
        delete_post: `delete_${capType}`,
        edit_posts: `edit_${plural}`,
        edit_others_posts: `edit_others_${plural}`,
        delete_posts: `delete_${plural}`,
        publish_posts: `publish_${plural}`,
        read_private_posts: `read_private_${plural}`,
        read: "read",
        delete_private_posts: `delete_private_${plural}`,
        delete_published_posts: `delete_published_${plural}`,
        delete_others_posts: `delete_others_${plural}`,
        edit_private_posts: `edit_private_${plural}`,
        edit_published_posts: `edit_published_${plural}`,
        create_posts: `edit_${plural}`,
      };
    }
  }
}

export class WP_Taxonomy {
  static __php_meta = { n: "WP_Taxonomy", p: "", i: [], f: 0, file: "", m: {}, pr: {} };
  name = "";
  label = "";
  labels: Record<string, any> = {};
  object_type: PhpArray = new PhpArray();
  public = true;
  publicly_queryable = true;
  hierarchical = false;
  show_in_rest = false;
  rewrite: any = false;
  _builtin = false;
  [key: string]: any;
  constructor(init?: Record<string, any>) {
    if (init && typeof init === "object") Object.assign(this, init);
  }
}

export class WP_Error {
  errors: Record<string, string[]> = {};
  error_data: Record<string, any> = {};
  constructor(code = "", message = "", data?: any) {
    if (code) {
      this.errors[code] = [message];
      if (data !== undefined) this.error_data[code] = data;
    }
  }
  get_error_code(): string {
    return Object.keys(this.errors)[0] ?? "";
  }
  get_error_message(code?: string): string {
    const k = code || this.get_error_code();
    return this.errors[k]?.[0] ?? "";
  }
}

export class WP_Post {
  ID = 0;
  post_author = 0;
  post_date = "";
  post_date_gmt = "";
  post_content = "";
  post_title = "";
  post_excerpt = "";
  post_status = "publish";
  comment_status = "open";
  ping_status = "open";
  post_password = "";
  post_name = "";
  post_modified = "";
  post_parent = 0;
  guid = "";
  menu_order = 0;
  post_type = "post";
  post_mime_type = "";
  comment_count = 0;
  [key: string]: any;

  constructor(data?: Record<string, any>) {
    if (data && typeof data === "object") {
      Object.assign(this, data);
    }
  }
  to_array(): PhpArray {
    return PhpArray.from(this);
  }
}

export function wrapPost(raw: any): WP_Post | null {
  if (!raw || typeof raw !== "object") return null;
  if (raw instanceof WP_Post) return raw;
  return new WP_Post(raw);
}

export class WP_Term {
  term_id = 0;
  name = "";
  slug = "";
  term_group = 0;
  term_taxonomy_id = 0;
  taxonomy = "";
  description = "";
  parent = 0;
  count = 0;
  [key: string]: any;

  constructor(data?: Record<string, any>) {
    if (data && typeof data === "object") Object.assign(this, data);
  }
  to_array(): PhpArray {
    return PhpArray.from(this);
  }
}

export function wrapTerm(raw: any): WP_Term | null {
  if (!raw || typeof raw !== "object") return null;
  if (raw instanceof WP_Term) return raw;
  return new WP_Term(raw);
}

export class WP_User {
  ID = 0;
  id = 0;
  user_login = "";
  user_nicename = "";
  user_email = "";
  user_url = "";
  display_name = "";
  roles: PhpArray = new PhpArray();
  caps: PhpArray = new PhpArray();
  allcaps: PhpArray = new PhpArray();
  data: any = {};
  [key: string]: any;

  constructor(raw?: Record<string, any>) {
    if (raw && typeof raw === "object") {
      this.ID = Number(raw.ID ?? raw.id ?? 0) || 0;
      this.id = this.ID;
      this.user_login = phpStr(raw.user_login ?? raw.login ?? "");
      this.user_nicename = phpStr(raw.user_nicename ?? raw.nicename ?? this.user_login);
      this.user_email = phpStr(raw.user_email ?? raw.email ?? "");
      this.user_url = phpStr(raw.user_url ?? raw.url ?? "");
      this.display_name = phpStr(raw.display_name ?? this.user_login);
      this.roles = PhpArray.from(raw.roles ?? []);
      this.caps = PhpArray.from(raw.capabilities ?? raw.caps ?? {});
      this.allcaps = PhpArray.from(raw.capabilities ?? raw.allcaps ?? {});
      this.data = {
        ID: this.ID,
        user_login: this.user_login,
        user_nicename: this.user_nicename,
        user_email: this.user_email,
        user_url: this.user_url,
        display_name: this.display_name,
      };
    }
  }
  exists(): boolean {
    return this.ID > 0;
  }
  has_cap(cap: string): boolean {
    if (this.ID <= 0) return false;
    const c = phpStr(cap);
    if (this.allcaps.has(c)) return Boolean(this.allcaps.get(c));
    return this.roles.values().includes("administrator");
  }
  get(key: string): any {
    const k = phpStr(key);
    return k in this ? (this as any)[k] : this.data?.[k] ?? "";
  }
}

export interface RequestState {
  query: any;
  posts: any[];
  postIdx: number;
  currentPost: any;
  user: any;
  themeSlug: string;
  parentThemeSlug: string;
  isAdmin: boolean;
  isBlockTheme?: boolean;
  extraBodyClasses?: string[];
}

// WordPress Core _wp_specialchars(..., ENT_QUOTES, 'UTF-8', false):
// Escapes HTML special chars without double-encoding already-valid HTML entities (&amp;, &#8217;, &#36;, &pound;, &eacute;, etc.).
const BARE_AMP_RE = /&(?!#(?:[0-9]+|x[0-9a-fA-F]+);|[a-zA-Z][a-zA-Z0-9]+;)/g;

const ESC_NEED_RE = /[&<>"']/;

export function escHtml(s: any): string {
  const str = typeof s === "string" ? s : phpStr(s);
  if (!str || !ESC_NEED_RE.test(str)) return str;
  return str
    .replace(BARE_AMP_RE, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;")
    .replace(/'/g, "&#039;");
}

// Double-encoding variant used by esc_textarea() (matches WP Core htmlspecialchars(..., ENT_QUOTES, 'UTF-8', true)).
export function escHtmlDouble(s: any): string {
  const str = typeof s === "string" ? s : phpStr(s);
  if (!str || !ESC_NEED_RE.test(str)) return str;
  return str
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;")
    .replace(/'/g, "&#039;");
}

export function escUrl(raw: any): string {
  return wpEscUrl(raw, undefined, "display");
}

export function normalizeQueryArgsForHost(plain: Record<string, any>): Record<string, any> {
  const out: Record<string, any> = { ...plain };
  if (typeof out.post_type === "string") out.post_type = [out.post_type];
  if (typeof out.post_status === "string") out.post_status = [out.post_status];
  if (out.numberposts !== undefined && out.posts_per_page === undefined) out.posts_per_page = Number(out.numberposts);
  if (out.posts_per_page !== undefined) out.posts_per_page = Number(out.posts_per_page);
  if (out.p !== undefined) out.p = Number(out.p);
  if (out.page_id !== undefined) out.page_id = Number(out.page_id);
  if (out.post_parent !== undefined) out.post_parent = Number(out.post_parent);
  if (out.offset !== undefined) out.offset = Number(out.offset);
  if (out.paged !== undefined) out.paged = Number(out.paged);
  if (out.no_found_rows !== undefined) out.no_found_rows = Boolean(out.no_found_rows);
  if (Array.isArray(out.post__in)) out.post__in = out.post__in.map((x: any) => Number(x)).filter((n: number) => !Number.isNaN(n));
  if (Array.isArray(out.post__not_in)) out.post__not_in = out.post__not_in.map((x: any) => Number(x)).filter((n: number) => !Number.isNaN(n));
  if (Array.isArray(out.post_name__in)) out.post_name__in = out.post_name__in.map((x: any) => String(x));
  if (out.meta_value !== undefined) out.meta_value = String(out.meta_value);
  if (out.orderby && typeof out.orderby === "object") {
    const obEntries = Object.entries(out.orderby);
    out.orderby = obEntries.map(([k]) => String(k)).join(" ");
    if (!out.order && obEntries.length > 0) out.order = String(obEntries[0][1] || "DESC");
  }

  // Normalize WordPress meta_query (supports nested arrays + 'relation')
  if (out.meta_query && typeof out.meta_query === "object") {
    const clauses: any[] = [];
    const walkMQ = (node: any) => {
      if (!node || typeof node !== "object") return;
      const entries = Array.isArray(node) ? node.map((v, i) => [String(i), v] as const) : Object.entries(node);
      for (const [k, v] of entries) {
        if (k.toLowerCase() === "relation" && typeof v === "string") {
          if (!out.meta_relation) out.meta_relation = v.toUpperCase();
          continue;
        }
        if (v && typeof v === "object") {
          if ("key" in v) {
            const c: any = {
              key: String(v.key ?? ""),
              compare: String(v.compare ?? ""),
              type: String(v.type ?? ""),
            };
            if (Array.isArray(v.value)) {
              c.values = v.value.filter((x: any) => x !== null && x !== undefined).map((x: any) => String(x));
            } else if (v.value !== undefined && v.value !== null) {
              c.value = String(v.value);
            }
            clauses.push(c);
          } else {
            walkMQ(v);
          }
        }
      }
    };
    walkMQ(out.meta_query);
    out.meta_query = clauses;
  }

  // Normalize WordPress tax_query (supports nested arrays + 'relation' + null filtering)
  if (out.tax_query && typeof out.tax_query === "object") {
    const clauses: any[] = [];
    const walkTQ = (node: any) => {
      if (!node || typeof node !== "object") return;
      const entries = Array.isArray(node) ? node.map((v, i) => [String(i), v] as const) : Object.entries(node);
      for (const [k, v] of entries) {
        if (k.toLowerCase() === "relation" && typeof v === "string") {
          if (!out.tax_relation) out.tax_relation = v.toUpperCase();
          continue;
        }
        if (v && typeof v === "object") {
          if ("taxonomy" in v) {
            const rawTerms = Array.isArray(v.terms) ? v.terms : (v.terms !== undefined && v.terms !== null ? [v.terms] : []);
            const terms = rawTerms.filter((x: any) => x !== null && x !== undefined && x !== "").map((x: any) => String(x));
            clauses.push({
              taxonomy: String(v.taxonomy ?? ""),
              field: String(v.field ?? "slug"),
              terms,
              operator: String(v.operator ?? "IN"),
            });
          } else {
            walkTQ(v);
          }
        }
      }
    };
    walkTQ(out.tax_query);
    out.tax_query = clauses;
  }
  return out;
}

export function escapeSqlString(s: string): string {
  // Standard ANSI SQL single-quote escaping works identically in both SQLite and MariaDB/MySQL
  // without corrupting JSON/PHP-serialized double quotes (") inside LIKE queries.
  return s.replace(/\0/g, "").replace(/'/g, "''");
}

/**
 * Formats a WordPress $wpdb->prepare() template into a properly escaped SQL string,
 * supporting %s, %d, %f, %i (WP 6.2+ identifier), %%, numbered %1$s, and quoted '%s' / "%s".
 */
export function formatWpdbPrepare(fmt: string, args: any[]): string {
  let autoIdx = 0;
  return fmt.replace(/(['"]?)%(?:(\d+)\$)?([sdfi%])\1/g, (_match, quote, posStr, spec) => {
    if (spec === "%") return quote ? quote + "%" + quote : "%";
    const val = posStr ? args[Number(posStr) - 1] : args[autoIdx++];
    switch (spec) {
      case "d": {
        const n = Math.trunc(Number(val));
        return Number.isFinite(n) ? String(n) : "0";
      }
      case "f": {
        const f = Number(val);
        return Number.isFinite(f) ? String(f) : "0";
      }
      case "i": {
        const ident = phpStr(val).replace(/`/g, "``");
        return "`" + ident + "`";
      }
      case "s":
      default:
        return "'" + escapeSqlString(phpStr(val)) + "'";
    }
  });
}

export function unwrapPrepared(q: any): { sql: string; args: any[] } {
  if (q && typeof q === "object" && q.__prepared) {
    return { sql: formatWpdbPrepare(String(q.sql), q.args ?? []), args: [] };
  }
  return { sql: phpStr(q), args: [] };
}
