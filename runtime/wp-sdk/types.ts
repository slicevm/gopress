/**
 * @gopress/wp-sdk — Shared WordPress Core Types, Escapers & Query Helpers
 */

import { PhpArray, phpStr } from "../php-rt/context.ts";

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

export interface RequestState {
  query: any;
  posts: any[];
  postIdx: number;
  currentPost: any;
  user: any;
  themeSlug: string;
  parentThemeSlug: string;
  isAdmin: boolean;
}

export function escHtml(s: any): string {
  return phpStr(s)
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;")
    .replace(/'/g, "&#039;");
}

export function escUrl(raw: any): string {
  const s = phpStr(raw).trim();
  if (!s) return "";
  if (s.startsWith("/") || s.startsWith("#") || s.startsWith("?")) return escHtml(s);
  if (/^(https?|mailto|tel|ftp):/i.test(s)) return escHtml(s);
  return "";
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
  return out;
}

export function unwrapPrepared(q: any): { sql: string; args: any[] } {
  if (q && typeof q === "object" && q.__prepared) {
    let idx = 0;
    const bound: any[] = [];
    const sql = String(q.sql).replace(/%([sdf%])/g, (_m, spec) => {
      if (spec === "%") return "%";
      bound.push(q.args[idx++]);
      return "?";
    });
    return { sql, args: bound };
  }
  return { sql: phpStr(q), args: [] };
}
