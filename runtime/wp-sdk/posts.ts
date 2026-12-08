/**
 * @gopress/wp-sdk — WP_Query, The Loop, Posts, Meta, Terms, Search & Conditional Tags
 */

import { PhpArray, PhpContext, phpBool, phpInt, phpStr } from "../php-rt/context.ts";
import { HostBridge } from "./bridge.ts";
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
    if (post.post_type === "post" && post.post_date && post.post_date.length >= 7) {
      return `${bridge.cfg.homeUrl}/${post.post_date.slice(0, 4)}/${post.post_date.slice(5, 7)}/${post.post_name}/`;
    }
    return `${bridge.cfg.homeUrl}/${post.post_name}/`;
  });
  ctx.defineFn("the_permalink", () => ctx.echo(escUrl(ctx.callFn("get_permalink"))));
  ctx.defineFn("get_the_date", () => state.currentPost?.post_date?.slice(0, 10) ?? "");
  ctx.defineFn("the_date", () => ctx.echo(ctx.callFn("get_the_date")));
  ctx.defineFn("get_the_author", () => "admin");
  ctx.defineFn("the_author", () => ctx.echo("admin"));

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
  ctx.defineFn("get_post_meta", (postId: any, key = "", single = false) => {
    const res = bridge.callHost("get_post_meta", { post_id: phpInt(postId), key: phpStr(key), single: phpBool(single) });
    if (Array.isArray(res) || (res && typeof res === "object" && !single)) return PhpArray.from(res);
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
    const terms = bridge.callHost("wp_get_object_terms", { object_id: id, taxonomy: "category" }) ?? [];
    return terms.map((t: any) => `<a href="${escUrl(bridge.cfg.homeUrl + "/category/" + t.slug + "/")}">${escHtml(t.name)}</a>`).join(phpStr(sep));
  });
  ctx.defineFn("get_the_tag_list", (before = "", sep = ", ", after = "") => {
    const id = state.currentPost?.ID ?? 0;
    if (!id) return "";
    const terms = bridge.callHost("wp_get_object_terms", { object_id: id, taxonomy: "post_tag" }) ?? [];
    if (!terms.length) return "";
    return phpStr(before) + terms.map((t: any) => `<a href="${escUrl(bridge.cfg.homeUrl + "/tag/" + t.slug + "/")}">${escHtml(t.name)}</a>`).join(phpStr(sep)) + phpStr(after);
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
  ctx.defineFn("is_front_page", () => Boolean(state.query?.IsFrontPage));
  ctx.defineFn("is_single", () => Boolean(state.query?.IsSingle));
  ctx.defineFn("is_page", () => Boolean(state.query?.IsPage));
  ctx.defineFn("is_singular", () => Boolean(state.query?.IsSingular));
  ctx.defineFn("is_archive", () => Boolean(state.query?.IsArchive));
  ctx.defineFn("is_category", () => Boolean(state.query?.IsCategory));
  ctx.defineFn("is_tag", () => Boolean(state.query?.IsTag));
  ctx.defineFn("is_search", () => Boolean(state.query?.IsSearch));
  ctx.defineFn("is_404", () => Boolean(state.query?.Is404));
  ctx.defineFn("is_admin", () => state.isAdmin);
  ctx.defineFn("is_user_logged_in", () => Boolean(state.user && state.user.id > 0));
  ctx.defineFn("current_user_can", (cap: string) => Boolean(state.user?.capabilities?.[phpStr(cap)] || state.user?.roles?.includes("administrator")));
}
