/**
 * @gopress/wp-sdk — WP_Query, The Loop, Posts, Meta, Terms, Search & Conditional Tags
 */

import { PhpArray, PhpContext, phpBool, phpInt, phpStr } from "../php-rt/context.ts";
import { HostBridge } from "./bridge.ts";
import { formatPostPermalinkJS, formatTermLinkJS } from "./rewrite.ts";
import { RequestState, WP_Post, escHtml, escUrl, normalizeQueryArgsForHost, wrapPost } from "./types.ts";

export function installPostsAPI(ctx: PhpContext, bridge: HostBridge, state: RequestState): void {
  // General WP_Query class backed by GoPress Core's get_posts RPC
  class WP_Query_RT {
    posts: WP_Post[] = [];
    post_count = 0;
    found_posts = 0;
    current_post = -1;
    post: WP_Post | null = null;
    query_vars: PhpArray = new PhpArray();
    [key: string]: any;

    constructor(args?: any) {
      if (args !== undefined && args !== null) this.query(args);
    }
    query(args: any): PhpArray {
      const plain = args instanceof PhpArray ? args.toPlain() : (args || {});
      this.query_vars = PhpArray.from(plain);
      const rows = bridge.callHost("get_posts", normalizeQueryArgsForHost(plain)) ?? [];
      this.posts = (Array.isArray(rows) ? rows : []).map((r: any) => new WP_Post(r));
      this.post_count = this.posts.length;
      this.found_posts = this.posts.length;
      this.current_post = -1;
      this.post = this.posts[0] ?? null;
      return PhpArray.from(this.posts);
    }
    get_posts(): PhpArray {
      return PhpArray.from(this.posts);
    }
    have_posts(): boolean {
      return this.current_post + 1 < this.posts.length;
    }
    the_post(): WP_Post | null {
      if (this.current_post + 1 < this.posts.length) {
        this.current_post++;
        this.post = this.posts[this.current_post];
        return this.post;
      }
      return null;
    }
    get(k: string, def: any = ""): any {
      return this.query_vars.has(k) ? this.query_vars.get(k) : def;
    }
  }
  ctx.defineClass("WP_Query", WP_Query_RT);

  // The Loop & Template Tags
  ctx.defineFn("have_posts", () => state.postIdx + 1 < state.posts.length);
  ctx.defineFn("in_the_loop", () => state.postIdx >= 0 && state.postIdx < state.posts.length);
  ctx.defineFn("the_post", () => {
    if (state.postIdx + 1 < state.posts.length) {
      state.postIdx++;
      state.currentPost = state.posts[state.postIdx];
      ctx.setGlobal("post", state.currentPost);
      ctx.callFn("do_action", ["the_post", state.currentPost]);
    }
  });
  ctx.defineFn("rewind_posts", () => { state.postIdx = -1; });
  ctx.defineFn("get_the_ID", () => state.currentPost?.ID ?? 0);
  ctx.defineFn("the_ID", () => ctx.echo(state.currentPost?.ID ?? 0));
  ctx.defineFn("get_post_type", (p?: any) => (p?.post_type ?? state.currentPost?.post_type ?? "post"));
  ctx.defineFn("get_the_title", (p?: any) => {
    const post = typeof p === "number" ? bridge.callHost("get_post", { id: p }) : (p || state.currentPost);
    const raw = post?.post_title ?? "";
    return phpStr(ctx.callFn("apply_filters", ["the_title", raw, post?.ID ?? 0]));
  });
  ctx.defineFn("the_title", (before = "", after = "", display = true) => {
    const t = phpStr(ctx.callFn("get_the_title"));
    if (!t) return "";
    const out = phpStr(before) + t + phpStr(after);
    if (phpBool(display)) ctx.echo(out);
    return out;
  });
  ctx.defineFn("get_the_content", () => state.currentPost?.post_content ?? "");
  ctx.defineFn("the_content", () => {
    let raw = phpStr(state.currentPost?.post_content ?? "");
    raw = phpStr(ctx.callFn("wpautop", [raw]));
    raw = phpStr(ctx.callFn("do_shortcode", [raw]));
    raw = phpStr(ctx.callFn("apply_filters", ["the_content", raw]));
    ctx.echo(raw);
  });
  ctx.defineFn("get_the_excerpt", () => {
    const p = state.currentPost;
    if (!p) return "";
    if (p.post_excerpt) return p.post_excerpt;
    const plain = phpStr(ctx.callFn("wp_strip_all_tags", [p.post_content ?? ""]));
    return plain.length > 180 ? plain.slice(0, 180) + " [...]" : plain;
  });
  ctx.defineFn("the_excerpt", () => ctx.echo(`<p>${escHtml(ctx.callFn("get_the_excerpt"))}</p>`));
  ctx.defineFn("get_permalink", (p?: any) => {
    const post = typeof p === "number" ? bridge.callHost("get_post", { id: p }) : (p || state.currentPost);
    if (!post) return bridge.cfg.homeUrl + "/";
    const permStruct = phpStr(ctx.callFn("get_option", ["permalink_structure", "/%year%/%monthnum%/%postname%/"]));
    let primaryCat = "";
    if (post.post_type === "post" && permStruct.includes("%category%") && post.ID) {
      const cats = bridge.callHost("wp_get_object_terms", { object_id: phpInt(post.ID), taxonomy: "category" }) ?? [];
      if (Array.isArray(cats) && cats.length > 0 && cats[0]?.slug) {
        primaryCat = phpStr(cats[0].slug);
      }
    }
    let link = formatPostPermalinkJS(bridge.cfg.homeUrl, permStruct, post, primaryCat, "");
    const filterName = post.post_type === "page" ? "page_link" : post.post_type === "post" ? "post_link" : "post_type_link";
    link = phpStr(ctx.callFn("apply_filters", [filterName, link, post, false]));
    return link;
  });
  ctx.defineFn("the_permalink", () => ctx.echo(escUrl(ctx.callFn("get_permalink"))));
  ctx.defineFn("get_the_date", (fmt = "", p?: any) => {
    const post = p ? ctx.callFn("get_post", [p]) : state.currentPost;
    const raw = post?.post_date ?? "";
    if (!raw) return "";
    if (fmt) return phpStr(ctx.callFn("mysql2date", [fmt, raw]));
    return raw.slice(0, 10);
  });
  ctx.defineFn("the_date", () => ctx.echo(ctx.callFn("get_the_date")));
  ctx.defineFn("get_the_modified_date", (fmt = "", p?: any) => {
    const post = p ? ctx.callFn("get_post", [p]) : state.currentPost;
    const raw = post?.post_modified || post?.post_date || "";
    if (!raw) return "";
    if (fmt) return phpStr(ctx.callFn("mysql2date", [fmt, raw]));
    return raw.slice(0, 10);
  });
  ctx.defineFn("get_post_time", (fmt = "U", gmt = false, p?: any) => {
    const post = p ? ctx.callFn("get_post", [p]) : state.currentPost;
    const raw = (gmt ? post?.post_date_gmt : post?.post_date) || post?.post_date || "";
    return raw ? ctx.callFn("mysql2date", [fmt, raw]) : false;
  });
  ctx.defineFn("get_post_modified_time", (fmt = "U", gmt = false, p?: any) => {
    const post = p ? ctx.callFn("get_post", [p]) : state.currentPost;
    const raw = post?.post_modified || post?.post_date || "";
    return raw ? ctx.callFn("mysql2date", [fmt, raw]) : false;
  });
  ctx.defineFn("get_post_status", (p?: any) => {
    const post = p ? ctx.callFn("get_post", [p]) : state.currentPost;
    return post?.post_status ?? false;
  });
  ctx.defineFn("get_post_field", (field: string, p?: any) => {
    const post = p ? ctx.callFn("get_post", [p]) : state.currentPost;
    return post ? (post[phpStr(field)] ?? "") : "";
  });
  ctx.defineFn("get_post_permalink", (p?: any) => ctx.callFn("get_permalink", [p]));
  ctx.defineFn("get_page_link", (p?: any) => ctx.callFn("get_permalink", [p]));
  ctx.defineFn("wp_get_canonical_url", (p?: any) => {
    const post = p ? ctx.callFn("get_post", [p]) : state.currentPost;
    return post ? ctx.callFn("get_permalink", [post]) : false;
  });
  ctx.defineFn("wp_get_document_title", () => {
    const pre = ctx.callFn("apply_filters", ["pre_get_document_title", ""]);
    if (pre) return phpStr(pre);
    const siteName = phpStr(ctx.callFn("get_bloginfo", ["name"]));
    const parts = new PhpArray();
    if (state.currentPost && (state.query?.IsSingle || state.query?.IsPage)) {
      parts.set("title", state.currentPost.post_title);
      parts.set("site", siteName);
    } else {
      parts.set("title", siteName);
      const desc = phpStr(ctx.callFn("get_bloginfo", ["description"]));
      if (desc) parts.set("tagline", desc);
    }
    const filtered: PhpArray = PhpArray.from(ctx.callFn("apply_filters", ["document_title_parts", parts]));
    const sep = phpStr(ctx.callFn("apply_filters", ["document_title_separator", "-"]));
    return filtered.values().map(phpStr).filter(Boolean).join(` ${sep} `);
  });
  ctx.defineFn("get_the_author", () => "admin");
  ctx.defineFn("the_author", () => ctx.echo("admin"));
  ctx.defineFn("get_the_author_meta", (field = "", _uid?: any) => {
    switch (phpStr(field)) {
      case "ID": return state.currentPost?.post_author ?? 1;
      case "display_name": case "user_nicename": case "user_login": return "admin";
      default: return "";
    }
  });
  ctx.defineFn("wp_get_current_user", () => state.user ?? { ID: 0, id: 0, user_login: "", roles: new PhpArray() });
  ctx.defineFn("get_current_user_id", () => state.user?.id ?? 0);
  ctx.defineFn("get_userdata", (uid: any) => (phpInt(uid) > 0 ? { ID: phpInt(uid), display_name: "admin", user_nicename: "admin", user_login: "admin" } : false));
  ctx.defineFn("get_user_by", (_field: string, _val: any) => ({ ID: 1, display_name: "admin", user_nicename: "admin", user_login: "admin" }));
  ctx.defineFn("get_post_thumbnail_id", () => 0);
  ctx.defineFn("wp_get_attachment_image_src", () => false);
  ctx.defineFn("wp_get_attachment_url", () => false);
  ctx.defineFn("get_site_icon_url", () => "");
  ctx.defineFn("wp_reset_postdata", () => {
    state.currentPost = state.posts[0] ?? null;
    ctx.setGlobal("post", state.currentPost);
  });
  ctx.defineFn("wp_reset_query", () => ctx.callFn("wp_reset_postdata"));
  ctx.defineFn("setup_postdata", (p: any) => {
    state.currentPost = wrapPost(p);
    ctx.setGlobal("post", state.currentPost);
    return true;
  });
  ctx.defineFn("has_shortcode", (content: string, tag: string) => phpStr(content).includes(`[${phpStr(tag)}`));
  ctx.defineFn("shortcode_exists", (tag: string) => bridge.shortcodes.has(phpStr(tag)) || bridge.remoteShortcodes.has(phpStr(tag)));
  ctx.defineFn("remove_shortcode", (tag: string) => { bridge.shortcodes.delete(phpStr(tag)); });

  // Posts, Meta & Taxonomies
  ctx.defineFn("get_post", (id?: any) => {
    if (!id) return wrapPost(state.currentPost);
    if (id instanceof WP_Post) return id;
    if (typeof id === "object" && id.ID) return wrapPost(id);
    return wrapPost(bridge.callHost("get_post", { id: phpInt(id) }));
  });
  ctx.defineFn("get_posts", (args: any = new PhpArray()) => {
    const plain = args instanceof PhpArray ? args.toPlain() : (args || {});
    const rows = bridge.callHost("get_posts", normalizeQueryArgsForHost(plain)) ?? [];
    return PhpArray.from((Array.isArray(rows) ? rows : []).map((r: any) => new WP_Post(r)));
  });
  const deepPhpWrap = (val: any): any => {
    if (val === null || val === undefined || typeof val !== "object") return val;
    if (val instanceof PhpArray) return val;
    if (Array.isArray(val)) {
      const out = new PhpArray();
      for (const item of val) out.push(deepPhpWrap(item));
      return out;
    }
    const out = new PhpArray();
    for (const [k, item] of Object.entries(val)) out.set(k, deepPhpWrap(item));
    return out;
  };
  ctx.defineFn("get_post_meta", (postId: any, key = "", single = false) => {
    const res = bridge.callHost("get_post_meta", { post_id: phpInt(postId), key: phpStr(key), single: phpBool(single) });
    if (Array.isArray(res) || (res && typeof res === "object" && !single)) return deepPhpWrap(res);
    return res ?? (phpBool(single) ? "" : new PhpArray());
  });
  ctx.defineFn("metadata_exists", (metaType: string, objectId: any, metaKey: string) => {
    if (phpStr(metaType) !== "post") return false;
    const vals = bridge.callHost("get_post_meta", { post_id: phpInt(objectId), key: phpStr(metaKey), single: false });
    return Array.isArray(vals) && vals.length > 0;
  });
  ctx.defineFn("update_post_meta", (postId: any, key: string, val: any) =>
    Boolean(bridge.callHost("update_post_meta", { post_id: phpInt(postId), key: phpStr(key), value: val instanceof PhpArray ? val.toPlain() : val }))
  );
  ctx.defineFn("get_terms", (args: any) => {
    const tax = typeof args === "string" ? args : (args instanceof PhpArray ? phpStr(args.get("taxonomy")) : phpStr(args?.taxonomy));
    return PhpArray.from(bridge.callHost("get_terms", { taxonomy: tax }) ?? []);
  });
  ctx.defineFn("wp_get_object_terms", (id: any, tax: string) =>
    PhpArray.from(bridge.callHost("wp_get_object_terms", { object_id: phpInt(id), taxonomy: phpStr(tax) }) ?? [])
  );
  ctx.defineFn("get_the_category_list", (sep = ", ") => {
    const id = state.currentPost?.ID ?? 0;
    if (!id) return "";
    const catBase = phpStr(ctx.callFn("get_option", ["category_base", ""]));
    const terms = bridge.callHost("wp_get_object_terms", { object_id: id, taxonomy: "category" }) ?? [];
    return terms.map((t: any) => `<a href="${escUrl(formatTermLinkJS(bridge.cfg.homeUrl, "category", phpStr(t.slug), catBase, ""))}">${escHtml(t.name)}</a>`).join(phpStr(sep));
  });
  ctx.defineFn("get_the_tag_list", (before = "", sep = ", ", after = "") => {
    const id = state.currentPost?.ID ?? 0;
    if (!id) return "";
    const tagBase = phpStr(ctx.callFn("get_option", ["tag_base", ""]));
    const terms = bridge.callHost("wp_get_object_terms", { object_id: id, taxonomy: "post_tag" }) ?? [];
    if (!terms.length) return "";
    return phpStr(before) + terms.map((t: any) => `<a href="${escUrl(formatTermLinkJS(bridge.cfg.homeUrl, "post_tag", phpStr(t.slug), "", tagBase))}">${escHtml(t.name)}</a>`).join(phpStr(sep)) + phpStr(after);
  });
  ctx.defineFn("get_the_terms", (id: any, tax: string) => {
    const rows = bridge.callHost("wp_get_object_terms", { object_id: phpInt(id), taxonomy: phpStr(tax) }) ?? [];
    return Array.isArray(rows) && rows.length > 0 ? PhpArray.from(rows) : false;
  });
  ctx.defineFn("get_term_link", (term: any, tax = "category") => {
    const slug = typeof term === "object" ? (term?.slug ?? "") : phpStr(term);
    const catBase = phpStr(ctx.callFn("get_option", ["category_base", ""]));
    const tagBase = phpStr(ctx.callFn("get_option", ["tag_base", ""]));
    return formatTermLinkJS(bridge.cfg.homeUrl, phpStr(tax), phpStr(slug), catBase, tagBase);
  });
  ctx.defineFn("get_category_link", (term: any) => ctx.callFn("get_term_link", [term, "category"]));
  ctx.defineFn("get_tag_link", (term: any) => ctx.callFn("get_term_link", [term, "post_tag"]));

  // Post Types, Taxonomies & Queried Object Inspection
  const builtinPostTypes: Record<string, any> = {
    post: { name: "post", label: "Posts", public: true, publicly_queryable: true, hierarchical: false, has_archive: false, show_in_rest: true },
    page: { name: "page", label: "Pages", public: true, publicly_queryable: false, hierarchical: true, has_archive: false, show_in_rest: true },
    attachment: { name: "attachment", label: "Media", public: true, publicly_queryable: true, hierarchical: false, has_archive: false, show_in_rest: true },
  };
  const builtinTaxos: Record<string, any> = {
    category: { name: "category", label: "Categories", public: true, publicly_queryable: true, hierarchical: true, object_type: PhpArray.from(["post"]) },
    post_tag: { name: "post_tag", label: "Tags", public: true, publicly_queryable: true, hierarchical: false, object_type: PhpArray.from(["post"]) },
  };
  const builtinPostTypeSupports: Record<string, Set<string>> = {
    post: new Set(["title", "editor", "author", "thumbnail", "excerpt", "trackbacks", "custom-fields", "comments", "revisions", "post-formats"]),
    page: new Set(["title", "editor", "author", "thumbnail", "page-attributes", "custom-fields", "comments", "revisions"]),
    attachment: new Set(["title", "author", "comments"]),
  };
  ctx.defineFn("post_type_supports", (pt: string, feature: string) =>
    Boolean(builtinPostTypeSupports[phpStr(pt)]?.has(phpStr(feature)))
  );
  ctx.defineFn("post_type_exists", (pt: string) => Boolean(builtinPostTypes[phpStr(pt)]));
  ctx.defineFn("get_post_type_object", (pt: string) => builtinPostTypes[phpStr(pt)] ?? null);
  ctx.defineFn("get_post_types", (args?: any, output = "names") => {
    const out = new PhpArray();
    const filter = args instanceof PhpArray ? args.toPlain() : (args || {});
    for (const [k, obj] of Object.entries(builtinPostTypes)) {
      if (filter.public !== undefined && Boolean(obj.public) !== Boolean(filter.public)) continue;
      if (filter.publicly_queryable !== undefined && Boolean(obj.publicly_queryable) !== Boolean(filter.publicly_queryable)) continue;
      out.set(k, phpStr(output) === "objects" ? obj : k);
    }
    return out;
  });
  ctx.defineFn("is_post_type_hierarchical", (pt: string) => Boolean(builtinPostTypes[phpStr(pt)]?.hierarchical));
  ctx.defineFn("is_post_type_viewable", (pt: any) => {
    const name = typeof pt === "object" ? phpStr(pt?.name) : phpStr(pt);
    const obj = builtinPostTypes[name];
    return Boolean(obj && (obj.publicly_queryable || (obj._builtin !== false && obj.public)));
  });
  ctx.defineFn("taxonomy_exists", (tx: string) => Boolean(builtinTaxos[phpStr(tx)]));
  ctx.defineFn("get_taxonomy", (tx: string) => builtinTaxos[phpStr(tx)] ?? false);
  ctx.defineFn("get_taxonomies", (_args?: any, output = "names") => {
    const out = new PhpArray();
    for (const [k, obj] of Object.entries(builtinTaxos)) out.set(k, phpStr(output) === "objects" ? obj : k);
    return out;
  });
  ctx.defineFn("get_object_taxonomies", (pt: any, output = "names") => {
    const name = typeof pt === "object" ? phpStr(pt?.post_type) : phpStr(pt);
    const out = new PhpArray();
    if (name === "post") {
      for (const [k, obj] of Object.entries(builtinTaxos)) out.set(k, phpStr(output) === "objects" ? obj : k);
    }
    return out;
  });
  ctx.defineFn("is_taxonomy_viewable", (tx: any) => {
    const name = typeof tx === "object" ? phpStr(tx?.name) : phpStr(tx);
    return Boolean(builtinTaxos[name]?.publicly_queryable);
  });
  ctx.defineFn("get_queried_object", () => {
    if (state.query?.IsSingle || state.query?.IsPage || state.query?.IsSingular) return wrapPost(state.currentPost);
    return null;
  });
  ctx.defineFn("get_queried_object_id", () => {
    if (state.query?.IsSingle || state.query?.IsPage || state.query?.IsSingular) return state.currentPost?.ID ?? 0;
    return 0;
  });
  ctx.defineFn("get_query_var", (k: string, def: any = "") => {
    const key = phpStr(k);
    if (state.query?.QueryVars && key in state.query.QueryVars) {
      return state.query.QueryVars[key];
    }
    if (state.query?.Args?.CustomVars && key in state.query.Args.CustomVars) {
      return state.query.Args.CustomVars[key];
    }
    if (key === "paged" || key === "page") return state.query?.Args?.Paged ?? def;
    if (key === "s") return state.query?.Args?.Search ?? def;
    if (key === "category_name") return state.query?.Args?.CategoryName ?? def;
    if (key === "tag") return state.query?.Args?.Tag ?? def;
    if (key === "author_name") return state.query?.Args?.AuthorName ?? def;
    if (key === "year") return state.query?.Args?.Year || def;
    if (key === "monthnum") return state.query?.Args?.MonthNum || def;
    if (key === "day") return state.query?.Args?.Day || def;
    if (key === "name") return state.query?.Args?.Name ?? def;
    if (key === "pagename") return state.query?.Args?.PageName ?? def;
    return def;
  });

  // Search, Archive & Comments Helpers
  ctx.defineFn("post_password_required", () => false);
  ctx.defineFn("comments_open", () => state.currentPost?.comment_status === "open");
  ctx.defineFn("get_comments_number", () => state.currentPost?.comment_count ?? 0);
  ctx.defineFn("get_search_query", () => phpStr(state.query?.Args?.Search ?? ""));
  ctx.defineFn("get_search_form", (args?: any) => {
    const html = `<form role="search" method="get" class="search-form" action="${escUrl(bridge.cfg.homeUrl + "/")}"><label><input type="search" class="search-field" placeholder="Search..." value="${escHtml(state.query?.Args?.Search ?? "")}" name="s" /></label><input type="submit" class="search-submit" value="Search" /></form>`;
    const echoFlag = args instanceof PhpArray ? (args.has("echo") ? phpBool(args.get("echo")) : true) : true;
    if (echoFlag) ctx.echo(html);
    return html;
  });
  ctx.defineFn("wp_link_pages", () => "");
  ctx.defineFn("the_posts_navigation", () => {});
  ctx.defineFn("the_post_navigation", () => {});
  ctx.defineFn("get_the_archive_title", () => {
    if (state.query?.IsCategory) return `Category: ${escHtml(state.query?.Args?.CategoryName ?? "")}`;
    if (state.query?.IsTag) return `Tag: ${escHtml(state.query?.Args?.Tag ?? "")}`;
    return "Archives";
  });
  ctx.defineFn("the_archive_title", (before = "", after = "") => ctx.echo(phpStr(before) + phpStr(ctx.callFn("get_the_archive_title")) + phpStr(after)));
  ctx.defineFn("the_archive_description", () => {});

  // Conditional & Environment Tags
  ctx.defineFn("is_multisite", () => false);
  ctx.defineFn("is_ssl", () => bridge.cfg.siteUrl.startsWith("https://"));
  ctx.defineFn("wp_doing_cron", () => false);
  ctx.defineFn("wp_doing_ajax", () => false);
  ctx.defineFn("is_customize_preview", () => false);
  ctx.defineFn("has_custom_logo", () => false);
  ctx.defineFn("the_custom_logo", () => {});
  ctx.defineFn("has_post_thumbnail", () => false);
  ctx.defineFn("the_post_thumbnail", () => {});
  ctx.defineFn("is_home", () => Boolean(state.query?.IsHome));
  ctx.defineFn("is_front_page", () => Boolean(state.query?.IsFrontPage || state.query?.IsHome));
  ctx.defineFn("is_single", () => Boolean(state.query?.IsSingle));
  ctx.defineFn("is_page", () => Boolean(state.query?.IsPage));
  ctx.defineFn("is_singular", () => Boolean(state.query?.IsSingular || state.query?.IsSingle || state.query?.IsPage));
  ctx.defineFn("is_archive", () => Boolean(state.query?.IsArchive));
  ctx.defineFn("is_category", () => Boolean(state.query?.IsCategory));
  ctx.defineFn("is_tag", () => Boolean(state.query?.IsTag));
  ctx.defineFn("is_tax", () => false);
  ctx.defineFn("is_author", () => Boolean(state.query?.IsAuthor));
  ctx.defineFn("is_date", () => Boolean(state.query?.IsDate));
  ctx.defineFn("is_year", () => Boolean(state.query?.IsDate && state.query?.Args?.Year && !state.query?.Args?.MonthNum));
  ctx.defineFn("is_month", () => Boolean(state.query?.IsDate && state.query?.Args?.Year && state.query?.Args?.MonthNum && !state.query?.Args?.Day));
  ctx.defineFn("is_day", () => Boolean(state.query?.IsDate && state.query?.Args?.Year && state.query?.Args?.MonthNum && state.query?.Args?.Day));
  ctx.defineFn("is_paged", () => (state.query?.Args?.Paged ?? 1) > 1);
  ctx.defineFn("is_attachment", () => state.currentPost?.post_type === "attachment");
  ctx.defineFn("is_post_type_archive", () => false);
  ctx.defineFn("is_feed", () => Boolean(state.query?.IsFeed));
  ctx.defineFn("is_preview", () => false);
  ctx.defineFn("is_robots", () => false);
  ctx.defineFn("is_favicon", () => false);
  ctx.defineFn("is_embed", () => false);
  ctx.defineFn("is_trackback", () => false);
  ctx.defineFn("is_main_query", () => true);
  ctx.defineFn("is_search", () => Boolean(state.query?.IsSearch));
  ctx.defineFn("is_404", () => Boolean(state.query?.Is404));
  ctx.defineFn("is_admin", () => state.isAdmin);
  ctx.defineFn("is_user_logged_in", () => Boolean(state.user && state.user.id > 0));
  ctx.defineFn("current_user_can", (cap: string) => Boolean(state.user?.capabilities?.[phpStr(cap)] || state.user?.roles?.includes("administrator")));
}
