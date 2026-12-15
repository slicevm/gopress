/**
 * @gopress/wp-sdk — WP_Rewrite, Permalink Formatting & Rewrite Rules API
 *
 * Implements WordPress Core wp-includes/class-wp-rewrite.php & wp-includes/rewrite.php:
 * - Global $wp_rewrite (WP_Rewrite class)
 * - add_rewrite_rule(), add_rewrite_tag(), add_rewrite_endpoint(), flush_rewrite_rules()
 * - EP_* endpoint bitmask constants
 * - Dynamic permalink formatting honoring permalink_structure, category_base, and tag_base
 */

import { PhpArray, PhpContext, deref, phpBool, phpInt, phpStr } from "../php-rt/context.ts";
import { HostBridge } from "./bridge.ts";
import { RequestState } from "./types.ts";

export function formatPostPermalinkJS(
  homeUrl: string,
  permalinkStructure: string,
  post: any,
  primaryCategory = "",
  authorNicename = "",
  cptRewriteSlug = ""
): string {
  const base = homeUrl.replace(/\/+$/, "");
  const structStr = permalinkStructure.trim();
  const id = phpInt(post?.ID ?? 0);
  const postType = phpStr(post?.post_type || "post");
  const postName = phpStr(post?.post_name || "");

  // Plain permalinks (?p=ID / ?page_id=ID)
  if (!structStr) {
    if (postType === "page") return `${base}/?page_id=${id}`;
    if (postType !== "post") return `${base}/?post_type=${encodeURIComponent(postType)}&p=${id}`;
    return `${base}/?p=${id}`;
  }

  const trailingSlash = structStr.endsWith("/") ? "/" : "";

  if (postType === "page") {
    return `${base}/${postName}${trailingSlash}`;
  }
  if (postType !== "post") {
    const slugPrefix = (cptRewriteSlug || postType).replace(/^\/+|\/+$/g, "");
    return `${base}/${slugPrefix}/${postName}${trailingSlash}`;
  }

  const rawDate = phpStr(post?.post_date || "");
  const year = rawDate.length >= 4 ? rawDate.slice(0, 4) : "1970";
  const month = rawDate.length >= 7 ? rawDate.slice(5, 7) : "01";
  const day = rawDate.length >= 10 ? rawDate.slice(8, 10) : "01";
  const hour = rawDate.length >= 13 ? rawDate.slice(11, 13) : "00";
  const minute = rawDate.length >= 16 ? rawDate.slice(14, 16) : "00";
  const second = rawDate.length >= 19 ? rawDate.slice(17, 19) : "00";

  const replacements: Record<string, string> = {
    "%year%": year,
    "%monthnum%": month,
    "%day%": day,
    "%hour%": hour,
    "%minute%": minute,
    "%second%": second,
    "%postname%": postName,
    "%post_id%": String(id),
    "%category%": primaryCategory || "uncategorized",
    "%author%": authorNicename || "admin",
  };
  let path = structStr.replace(/%[a-z_]+%/g, (tok) => (tok in replacements ? replacements[tok] : tok));
  if (!path.startsWith("/")) path = "/" + path;
  return base + path;
}

export function formatTermLinkJS(
  homeUrl: string,
  taxonomy: string,
  slug: string,
  categoryBase: string,
  tagBase: string
): string {
  const base = homeUrl.replace(/\/+$/, "");
  let prefix = taxonomy;
  if (taxonomy === "category") {
    prefix = categoryBase.replace(/^\/+|\/+$/g, "") || "category";
  } else if (taxonomy === "post_tag") {
    prefix = tagBase.replace(/^\/+|\/+$/g, "") || "tag";
  }
  return `${base}/${prefix}/${slug}/`;
}

function normalizeRuleQuery(query: any): string {
  const q = deref(query);
  if (q instanceof PhpArray) {
    const pairs: string[] = [];
    for (const [k, v] of q.entries()) {
      pairs.push(`${encodeURIComponent(String(k))}=${phpStr(v)}`);
    }
    return "index.php?" + pairs.join("&");
  }
  return phpStr(q);
}

export function installRewriteAPI(ctx: PhpContext, bridge: HostBridge, state: RequestState): void {
  // WordPress EP_* Endpoint Bitmask Constants
  const epConsts: Record<string, number> = {
    EP_NONE: 0,
    EP_PERMALINK: 1,
    EP_ATTACHMENT: 2,
    EP_DATE: 4,
    EP_YEAR: 8,
    EP_MONTH: 16,
    EP_DAY: 32,
    EP_ROOT: 64,
    EP_COMMENTS: 128,
    EP_SEARCH: 256,
    EP_CATEGORIES: 512,
    EP_TAGS: 1024,
    EP_AUTHORS: 2048,
    EP_PAGES: 4096,
    EP_ALL_ARCHIVES: 4 | 8 | 16 | 32 | 512 | 1024 | 2048,
    EP_ALL: 1 | 2 | 4 | 8 | 16 | 32 | 64 | 128 | 256 | 512 | 1024 | 2048 | 4096,
  };
  for (const [k, v] of Object.entries(epConsts)) {
    if (!ctx.constants.has(k)) ctx.constants.set(k, v);
  }

  class WP_Rewrite_RT {
    author_base = "author";
    search_base = "search";
    comments_base = "comments";
    pagination_base = "page";
    comments_pagination_base = "comment-page";
    feed_base = "feed";
    index = "index.php";
    root = "";
    extra_rules_top: PhpArray = new PhpArray();
    extra_rules: PhpArray = new PhpArray();
    endpoints: PhpArray = new PhpArray();
    [key: string]: any;

    get permalink_structure(): string {
      return phpStr(ctx.callFn("get_option", ["permalink_structure", ""]));
    }
    set permalink_structure(val: string) {
      ctx.callFn("update_option", ["permalink_structure", phpStr(val)]);
    }
    get category_base(): string {
      return phpStr(ctx.callFn("get_option", ["category_base", ""]));
    }
    set category_base(val: string) {
      ctx.callFn("update_option", ["category_base", phpStr(val)]);
    }
    get tag_base(): string {
      return phpStr(ctx.callFn("get_option", ["tag_base", ""]));
    }
    set tag_base(val: string) {
      ctx.callFn("update_option", ["tag_base", phpStr(val)]);
    }
    get use_trailing_slashes(): boolean {
      const ps = this.permalink_structure;
      return ps.endsWith("/");
    }
    get front(): string {
      const ps = this.permalink_structure;
      if (!ps) return "/";
      const idx = ps.indexOf("%");
      return idx > 0 ? ps.slice(0, idx) : "/";
    }
    get rules(): PhpArray {
      return this.wp_rewrite_rules();
    }

    using_permalinks(): boolean {
      return this.permalink_structure !== "";
    }
    using_index_permalinks(): boolean {
      const ps = this.permalink_structure;
      return ps !== "" && ps.includes(this.index);
    }
    using_mod_rewrite_permalinks(): boolean {
      return this.using_permalinks() && !this.using_index_permalinks();
    }
    wp_rewrite_rules(): PhpArray {
      const res = bridge.callHost("get_rewrite_rules", {});
      return res && typeof res === "object" ? PhpArray.from(res) : new PhpArray();
    }
    add_rule(regex: string, query: any, after = "bottom"): void {
      const rx = phpStr(regex);
      const q = normalizeRuleQuery(query);
      const pos = phpStr(after || "bottom").toLowerCase() === "top" ? "top" : "bottom";
      if (pos === "top") this.extra_rules_top.set(rx, q);
      else this.extra_rules.set(rx, q);
      bridge.callHostOnce(`rw:${pos}:${rx}:${q}`, "add_rewrite_rule", { regex: rx, query: q, after: pos });
    }
    add_rewrite_tag(tag: string, regex: string, query = ""): void {
      const t = phpStr(tag);
      const rx = phpStr(regex);
      const q = phpStr(query);
      bridge.callHostOnce(`rwtag:${t}:${rx}:${q}`, "add_rewrite_tag", {
        tag: t,
        regex: rx,
        query: q,
      });
    }
    add_endpoint(name: string, places: any, queryVar: any = true): void {
      const nm = phpStr(name);
      const qv = queryVar === true ? nm : queryVar === false ? "" : phpStr(queryVar);
      this.endpoints.push(PhpArray.from([phpInt(places), nm, qv]));
      bridge.callHostOnce(`rwep:${nm}:${phpInt(places)}:${qv}`, "add_rewrite_endpoint", { name: nm, places: phpInt(places), query_var: qv });
    }
    flush_rules(_hard = true): void {
      bridge.callHost("flush_rewrite_rules", { hard: phpBool(_hard) });
    }
    set_permalink_structure(ps: string): void {
      ctx.callFn("update_option", ["permalink_structure", phpStr(ps)]);
    }
    set_category_base(base: string): void {
      ctx.callFn("update_option", ["category_base", phpStr(base)]);
    }
    set_tag_base(base: string): void {
      ctx.callFn("update_option", ["tag_base", phpStr(base)]);
    }
    get_category_permastruct(): string {
      const b = this.category_base || "category";
      return `${this.front}${b}/%category%`;
    }
    get_tag_permastruct(): string {
      const b = this.tag_base || "tag";
      return `${this.front}${b}/%post_tag%`;
    }
    get_author_permastruct(): string {
      return `${this.front}${this.author_base}/%author%`;
    }
    get_date_permastruct(): string {
      return `${this.front}%year%/%monthnum%/%day%`;
    }
    get_search_permastruct(): string {
      return `${this.front}${this.search_base}/%search%`;
    }
  }

  ctx.defineClass("WP_Rewrite", WP_Rewrite_RT);
  const wpRewrite = new WP_Rewrite_RT();
  ctx.setGlobal("wp_rewrite", wpRewrite);

  ctx.defineFn("add_rewrite_rule", (regex: string, query: any, after = "bottom") => {
    wpRewrite.add_rule(regex, query, after);
  });
  ctx.defineFn("add_rewrite_tag", (tag: string, regex: string, query = "") => {
    wpRewrite.add_rewrite_tag(tag, regex, query);
  });
  ctx.defineFn("add_rewrite_endpoint", (name: string, places: any, queryVar: any = true) => {
    wpRewrite.add_endpoint(name, places, queryVar);
  });
  ctx.defineFn("flush_rewrite_rules", (hard = true) => {
    wpRewrite.flush_rules(hard);
  });
  ctx.defineFn("set_query_var", (k: string, val: any) => {
    const key = phpStr(k);
    if (!state.query) state.query = {};
    if (!state.query.QueryVars) state.query.QueryVars = {};
    state.query.QueryVars[key] = val;
    const wpq = ctx.getGlobal("wp_query");
    if (wpq && wpq.query_vars instanceof PhpArray) {
      wpq.query_vars.set(key, val);
    }
  });
}
