/**
 * @gopress/wp-sdk — WP_Query, The Loop, Posts, Meta, Terms, Search & Conditional Tags
 */

import { PhpArray, PhpContext, deref, phpBool, phpInt, phpStr } from "../php-rt/context.ts";
import { HostBridge } from "./bridge.ts";
import { formatPostPermalinkJS, formatTermLinkJS } from "./rewrite.ts";
import { RequestState, WP_Post, WP_Post_Type, WP_Taxonomy, WP_Term, escHtml, escUrl, normalizeQueryArgsForHost, wrapPost, wrapTerm } from "./types.ts";

export function installPostsAPI(ctx: PhpContext, bridge: HostBridge, state: RequestState): void {
  // Canonical WordPress Core batch cache priming helpers (eliminates N+1 postmeta & term SQL queries!)
  const extractIntIds = (raw: any): number[] => {
    const v = deref(raw);
    if (!v) return [];
    const items = v instanceof PhpArray ? v.values() : Array.isArray(v) ? v : typeof v === "string" ? v.split(",") : [v];
    const seen = new Set<number>();
    const out: number[] = [];
    for (const item of items) {
      const id = typeof item === "object" && item !== null ? phpInt(item.ID ?? item.term_id ?? item.object_id ?? 0) : phpInt(item);
      if (id > 0 && !seen.has(id)) {
        seen.add(id);
        out.push(id);
      }
    }
    return out;
  };
  const seedMetaBatch = (metaType: "post" | "term", batch: any): void => {
    if (!batch || typeof batch !== "object") return;
    const prefix = metaType === "term" ? "tmeta_all:" : "pmeta_all:";
    for (const [idStr, metaMap] of Object.entries(batch)) {
      if (metaMap && typeof metaMap === "object") {
        bridge.reqReadCache.set(`${prefix}${idStr}`, metaMap);
      }
    }
  };
  const seedTermsBatch = (batch: any): void => {
    if (!batch || typeof batch !== "object") return;
    for (const [idStr, taxMap] of Object.entries(batch)) {
      if (taxMap && typeof taxMap === "object") {
        bridge.reqReadCache.set(`obj_terms_all:${idStr}`, taxMap);
      }
    }
  };
  const seedPostsBatch = (posts: any): void => {
    if (!posts || typeof posts !== "object") return;
    const list = Array.isArray(posts) ? posts : Object.values(posts);
    for (const row of list) {
      if (row && typeof row === "object" && row.ID) {
        bridge.reqReadCache.set(`post:${Number(row.ID)}`, row);
      }
    }
  };

  // General WP_Query class backed by GoPress Core's wp_query RPC
  class WP_Query_RT {
    static __php_meta = { n: "WP_Query", p: "", i: [], f: 0, file: "", m: {}, pr: {} };
    posts: PhpArray = new PhpArray();
    post_count = 0;
    found_posts = 0;
    max_num_pages = 0;
    current_post = -1;
    in_the_loop = false;
    post: WP_Post | null = null;
    query_vars: PhpArray = new PhpArray();
    queried_object: any = null;
    queried_object_id = 0;
    is_single = false;
    is_preview = false;
    is_page = false;
    is_archive = false;
    is_date = false;
    is_year = false;
    is_month = false;
    is_day = false;
    is_time = false;
    is_author = false;
    is_category = false;
    is_tag = false;
    is_tax = false;
    is_search = false;
    is_feed = false;
    is_comment_feed = false;
    is_trackback = false;
    is_home = false;
    is_privacy_policy = false;
    is_404 = false;
    is_embed = false;
    is_paged = false;
    is_admin = false;
    is_attachment = false;
    is_singular = false;
    is_robots = false;
    is_favicon = false;
    is_posts_page = false;
    is_post_type_archive = false;
    is_front_page = false;
    [key: string]: any;

    constructor(args?: any) {
      if (args !== undefined && args !== null) this.query(args);
    }
    query(args: any): PhpArray {
      const plain = args instanceof PhpArray ? args.toPlain() : (args || {});
      this.query_vars = PhpArray.from(plain);
      const normArgs = normalizeQueryArgsForHost(plain);
      if ("update_post_meta_cache" in plain) normArgs.update_post_meta_cache = phpBool(plain.update_post_meta_cache);
      if ("update_post_term_cache" in plain) normArgs.update_post_term_cache = phpBool(plain.update_post_term_cache);
      if (plain.fields) normArgs.fields = phpStr(plain.fields);
      const res = bridge.callHost("wp_query", normArgs);
      let arr: any[] = [];
      let foundPosts = 0;
      let maxNumPages = 1;
      if (res && typeof res === "object" && !Array.isArray(res) && Array.isArray(res.posts)) {
        arr = res.posts;
        foundPosts = phpInt(res.found_posts ?? arr.length);
        maxNumPages = phpInt(res.max_num_pages ?? 1);
        seedPostsBatch(arr);
        if (res.meta_cache) seedMetaBatch("post", res.meta_cache);
        if (res.term_cache) seedTermsBatch(res.term_cache);
      } else {
        const fallback = bridge.callHost("get_posts", normArgs) ?? [];
        arr = Array.isArray(fallback) ? fallback : [];
        foundPosts = arr.length;
        maxNumPages = arr.length > 0 ? 1 : 0;
      }
      const fields = phpStr(plain.fields || "");
      if (fields === "ids") {
        const ids = PhpArray.from(arr.map((r: any) => phpInt(r.ID ?? r)));
        this.posts = ids;
        this.post_count = ids.length;
        this.found_posts = foundPosts;
        this.max_num_pages = maxNumPages;
        this.current_post = -1;
        this.in_the_loop = false;
        this.post = null;
        return ids;
      }
      if (fields === "id=>parent") {
        const out = new PhpArray();
        for (const r of arr) out.set(phpInt(r.ID), phpInt(r.post_parent));
        this.posts = out;
        this.post_count = out.length;
        this.found_posts = foundPosts;
        this.max_num_pages = maxNumPages;
        this.current_post = -1;
        this.in_the_loop = false;
        this.post = null;
        return out;
      }
      const wrapped = PhpArray.from(arr.map((r: any) => new WP_Post(r)));
      this.posts = wrapped;
      this.post_count = wrapped.length;
      this.found_posts = foundPosts;
      this.max_num_pages = maxNumPages;
      this.current_post = -1;
      this.in_the_loop = false;
      this.post = (wrapped.get(0) as WP_Post) ?? null;
      return wrapped;
    }
    get_posts(): PhpArray {
      return this.posts;
    }
    have_posts(): boolean {
      if (this.current_post + 1 < this.post_count) {
        return true;
      }
      if (this.current_post + 1 === this.post_count && this.post_count > 0) {
        ctx.callFn("do_action", ["loop_end", this]);
        this.rewind_posts();
      }
      this.in_the_loop = false;
      return false;
    }
    the_post(): WP_Post | null {
      this.in_the_loop = true;
      if (this.current_post === -1) {
        ctx.callFn("do_action", ["loop_start", this]);
      }
      if (this.current_post + 1 < this.post_count) {
        this.current_post++;
        this.post = this.posts.get(this.current_post) ?? null;
        if (this.post) {
          state.currentPost = this.post;
          ctx.setGlobal("post", this.post);
          ctx.callFn("do_action", ["the_post", this.post, this]);
        }
        return this.post;
      }
      return null;
    }
    rewind_posts(): void {
      this.current_post = -1;
      this.in_the_loop = false;
      this.post = this.posts.get(0) ?? null;
    }
    get(k: string, def: any = ""): any {
      return this.query_vars.has(k) ? this.query_vars.get(k) : def;
    }
    set(k: string, v: any): void {
      this.query_vars.set(k, v);
    }
    is_main_query(): boolean { return false; }
    __m_is_main_query(): boolean { return this.is_main_query(); }
    __m_is_singular(): boolean { return Boolean(this.is_singular); }
    __m_is_single(): boolean { return Boolean(this.is_single); }
    __m_is_page(): boolean { return Boolean(this.is_page); }
    __m_is_archive(): boolean { return Boolean(this.is_archive); }
    __m_is_post_type_archive(): boolean { return Boolean(this.is_post_type_archive); }
    __m_is_category(): boolean { return Boolean(this.is_category); }
    __m_is_tag(): boolean { return Boolean(this.is_tag); }
    __m_is_tax(): boolean { return Boolean(this.is_tax); }
    __m_is_author(): boolean { return Boolean(this.is_author); }
    __m_is_date(): boolean { return Boolean(this.is_date); }
    __m_is_home(): boolean { return Boolean(this.is_home); }
    __m_is_front_page(): boolean { return Boolean(this.is_front_page); }
    __m_is_feed(): boolean { return Boolean(this.is_feed); }
    __m_is_search(): boolean { return Boolean(this.is_search || this.get("s")); }
    __m_is_404(): boolean { return Boolean(this.is_404); }
    get_queried_object(): any { return this.queried_object; }
    get_queried_object_id(): number { return this.queried_object_id; }
  }
  ctx.defineClass("WP_Query", WP_Query_RT);
  ctx.defineClass("WP_Post", WP_Post);
  ctx.defineClass("WP_Term", WP_Term);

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
  // Per-request L1 read-through helpers (cleared on new request and invalidated on writes)
  const getPostRawCached = (id: number): any => {
    if (id <= 0) return null;
    const ck = `post:${id}`;
    if (bridge.reqReadCache.has(ck)) return bridge.reqReadCache.get(ck);
    const row = bridge.callHost("get_post", { id });
    bridge.reqReadCache.set(ck, row ?? null);
    return row ?? null;
  };
  const getObjectTermsRawCached = (objectId: number, taxonomy: string): any[] => {
    if (objectId <= 0) return [];
    const allKey = `obj_terms_all:${objectId}`;
    let taxMap = bridge.reqReadCache.get(allKey);
    if (taxMap === undefined) {
      // Prime ALL taxonomies for this object in 1 single query so subsequent taxonomy checks are RAM hits!
      const batch = bridge.callHost("prime_object_term_cache", { ids: [objectId] });
      if (batch && typeof batch === "object") {
        seedTermsBatch(batch);
        taxMap = bridge.reqReadCache.get(allKey);
      }
    }
    if (taxMap && typeof taxMap === "object") {
      const list = taxMap[taxonomy];
      return Array.isArray(list) ? list : [];
    }
    const ck = `obj_terms:${objectId}:${taxonomy}`;
    if (bridge.reqReadCache.has(ck)) return bridge.reqReadCache.get(ck);
    const rows = bridge.callHost("wp_get_object_terms", { object_id: objectId, taxonomy }) ?? [];
    const arr = Array.isArray(rows) ? rows : [];
    bridge.reqReadCache.set(ck, arr);
    return arr;
  };
  const getPostMetaRawCached = (postId: number, key: string, single: boolean): any => {
    if (postId <= 0) return single ? "" : [];
    const allKey = `pmeta_all:${postId}`;
    let allMeta = bridge.reqReadCache.get(allKey);
    if (allMeta === undefined) {
      // Canonical WordPress get_metadata_raw(): prime ALL meta keys for postId in 1 query!
      const batch = bridge.callHost("prime_meta_cache", { meta_type: "post", ids: [postId] });
      if (batch && typeof batch === "object") {
        seedMetaBatch("post", batch);
        allMeta = bridge.reqReadCache.get(allKey);
      }
    }
    if (allMeta && typeof allMeta === "object") {
      if (key === "") return allMeta;
      const list = allMeta[key];
      if (!Array.isArray(list) || list.length === 0) return single ? "" : [];
      return single ? list[0] : list;
    }
    const ck = `pmeta:${postId}:${key}:${single ? 1 : 0}`;
    if (bridge.reqReadCache.has(ck)) return bridge.reqReadCache.get(ck);
    const res = bridge.callHost("get_post_meta", { post_id: postId, key, single });
    bridge.reqReadCache.set(ck, res);
    return res;
  };
  const getTermMetaRawCached = (termId: number, key: string, single: boolean): any => {
    if (termId <= 0) return single ? "" : [];
    const allKey = `tmeta_all:${termId}`;
    let allMeta = bridge.reqReadCache.get(allKey);
    if (allMeta === undefined) {
      const batch = bridge.callHost("prime_meta_cache", { meta_type: "term", ids: [termId] });
      if (batch && typeof batch === "object") {
        seedMetaBatch("term", batch);
        allMeta = bridge.reqReadCache.get(allKey);
      }
    }
    if (allMeta && typeof allMeta === "object") {
      if (key === "") return allMeta;
      const list = allMeta[key];
      if (!Array.isArray(list) || list.length === 0) return single ? "" : [];
      return single ? list[0] : list;
    }
    const ck = `tmeta:${termId}:${key}:${single ? 1 : 0}`;
    if (bridge.reqReadCache.has(ck)) return bridge.reqReadCache.get(ck);
    const res = bridge.callHost("get_term_meta", { term_id: termId, key, single });
    bridge.reqReadCache.set(ck, res);
    return res;
  };

  // Canonical WordPress Core batch cache priming & invalidation functions
  ctx.defineFn("_prime_post_caches", (ids: any, updateTermCache = true, updateMetaCache = true) => {
    const allIds = extractIntIds(ids);
    const missing = allIds.filter((id) =>
      !bridge.reqReadCache.has(`post:${id}`) ||
      (phpBool(updateMetaCache) && !bridge.reqReadCache.has(`pmeta_all:${id}`)) ||
      (phpBool(updateTermCache) && !bridge.reqReadCache.has(`obj_terms_all:${id}`))
    );
    if (missing.length === 0) return;
    const res = bridge.callHost("prime_post_cache", {
      ids: missing,
      update_meta: phpBool(updateMetaCache),
      update_terms: phpBool(updateTermCache),
    });
    if (res && typeof res === "object") {
      if (res.posts) seedPostsBatch(res.posts);
      if (res.meta) seedMetaBatch("post", res.meta);
      if (res.terms) seedTermsBatch(res.terms);
    }
  });
  ctx.defineFn("update_post_caches", (posts: any, _postType = "post", updateTermCache = true, updateMetaCache = true) => {
    const ids = extractIntIds(posts);
    if (ids.length === 0) return;
    if (phpBool(updateMetaCache)) ctx.callFn("update_meta_cache", ["post", ids]);
    if (phpBool(updateTermCache)) ctx.callFn("update_object_term_cache", [ids, _postType]);
  });
  ctx.defineFn("update_meta_cache", (metaType: string, objectIds: any) => {
    const mt = phpStr(metaType) === "term" ? "term" : phpStr(metaType) === "post" ? "post" : "";
    if (!mt) return false;
    const prefix = mt === "term" ? "tmeta_all:" : "pmeta_all:";
    const missing = extractIntIds(objectIds).filter((id) => !bridge.reqReadCache.has(`${prefix}${id}`));
    if (missing.length === 0) return true;
    const batch = bridge.callHost("prime_meta_cache", { meta_type: mt, ids: missing });
    if (batch && typeof batch === "object") {
      seedMetaBatch(mt, batch);
      return true;
    }
    return false;
  });
  ctx.defineFn("update_postmeta_cache", (postIds: any) => ctx.callFn("update_meta_cache", ["post", postIds]));
  ctx.defineFn("update_termmeta_cache", (termIds: any) => ctx.callFn("update_meta_cache", ["term", termIds]));
  ctx.defineFn("update_object_term_cache", (objectIds: any, _objectType?: any) => {
    const missing = extractIntIds(objectIds).filter((id) => !bridge.reqReadCache.has(`obj_terms_all:${id}`));
    if (missing.length === 0) return true;
    const batch = bridge.callHost("prime_object_term_cache", { ids: missing });
    if (batch && typeof batch === "object") {
      seedTermsBatch(batch);
      return true;
    }
    return false;
  });
  ctx.defineFn("clean_post_cache", (post: any) => {
    const id = typeof post === "object" && post?.ID ? phpInt(post.ID) : phpInt(post);
    if (id > 0) {
      bridge.reqReadCache.delete(`post:${id}`);
      bridge.reqReadCache.delete(`pmeta_all:${id}`);
      bridge.invalidateReadCache(`pmeta:${id}:`);
      bridge.reqReadCache.delete(`obj_terms_all:${id}`);
      bridge.invalidateReadCache(`obj_terms:${id}:`);
      ctx.callFn("wp_cache_delete", [id, "posts"]);
      ctx.callFn("wp_cache_delete", [id, "post_meta"]);
    }
  });
  ctx.defineFn("clean_term_cache", (ids?: any) => {
    for (const id of extractIntIds(ids)) {
      bridge.reqReadCache.delete(`tmeta_all:${id}`);
      bridge.invalidateReadCache(`tmeta:${id}:`);
    }
    bridge.invalidateReadCache("term");
    bridge.invalidateReadCache("obj_terms");
  });
  ctx.defineFn("clean_object_term_cache", (ids?: any) => {
    for (const id of extractIntIds(ids)) {
      bridge.reqReadCache.delete(`obj_terms_all:${id}`);
      bridge.invalidateReadCache(`obj_terms:${id}:`);
    }
  });
  ctx.defineFn("clean_user_cache", () => {});
  ctx.defineFn("clean_comment_cache", () => {});

  ctx.defineFn("get_post_type", (p?: any) => {
    p = deref(p);
    if (typeof p === "number" || (typeof p === "string" && /^\d+$/.test(p))) {
      const id = phpInt(p);
      if (id <= 0) return state.currentPost?.post_type ?? false;
      if (state.currentPost && Number(state.currentPost.ID) === id) return state.currentPost.post_type ?? "post";
      const row = getPostRawCached(id);
      return row ? (row.post_type ?? "post") : false;
    }
    if (p && typeof p === "object") return p.post_type ?? false;
    return state.currentPost?.post_type ?? false;
  });
  ctx.defineFn("get_the_title", (p?: any) => {
    const post = typeof p === "number" ? getPostRawCached(p) : (p || state.currentPost);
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
    // Canonical WordPress Core default-filters.php order:
    // Priority 9: page builders (Elementor) & do_blocks; Priority 10: wpautop; Priority 11: do_shortcode.
    const beforeFilter = raw;
    raw = phpStr(ctx.callFn("apply_filters", ["the_content", raw]));
    if (raw === beforeFilter) {
      raw = phpStr(ctx.callFn("wpautop", [raw]));
    }
    if (raw.includes("[")) {
      raw = phpStr(ctx.callFn("do_shortcode", [raw]));
    }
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
  ctx.defineFn("get_page_uri", (p: any = 0) => {
    const rawP = deref(p);
    const resolveOne = (v: any): any => {
      if (typeof v === "number" || (typeof v === "string" && /^\d+$/.test(v.trim()))) {
        const id = phpInt(v);
        return id > 0 ? getPostRawCached(id) : state.currentPost;
      }
      return v && typeof v === "object" ? v : state.currentPost;
    };
    const post = rawP ? resolveOne(rawP) : state.currentPost;
    if (!post) return false;
    const parts: string[] = [];
    let cur: any = post;
    let guard = 0;
    while (cur && guard++ < 12) {
      const slug = phpStr(cur.post_name || "");
      if (slug) parts.unshift(slug);
      const pid = phpInt(cur.post_parent || 0);
      cur = pid > 0 ? getPostRawCached(pid) : null;
    }
    return parts.join("/");
  });
  ctx.defineFn("get_permalink", (p?: any) => {
    const rawP = deref(p);
    let post: any;
    if (typeof rawP === "number" || (typeof rawP === "string" && /^\d+$/.test(rawP.trim()))) {
      const id = phpInt(rawP);
      post = id > 0 ? getPostRawCached(id) : state.currentPost;
    } else if (rawP && typeof rawP === "object") {
      post = rawP;
    } else {
      post = state.currentPost;
    }
    if (!post || typeof post !== "object") return bridge.cfg.homeUrl + "/";
    const permStruct = phpStr(ctx.callFn("get_option", ["permalink_structure", "/%year%/%monthnum%/%postname%/"]));
    let primaryCat = "";
    if (post.post_type === "post" && permStruct.includes("%category%") && post.ID) {
      const cats = getObjectTermsRawCached(phpInt(post.ID), "category");
      if (cats.length > 0 && cats[0]?.slug) {
        primaryCat = phpStr(cats[0].slug);
      }
    }
    let cptSlug = "";
    if (post.post_type && post.post_type !== "post" && post.post_type !== "page") {
      const ptObj = getPostTypesMap().get(phpStr(post.post_type));
      const rw = ptObj?.rewrite;
      if (rw instanceof PhpArray && rw.has("slug")) {
        cptSlug = phpStr(rw.get("slug"));
      } else if (rw && typeof rw === "object" && typeof rw.slug === "string") {
        cptSlug = rw.slug;
      }
    }
    let link = formatPostPermalinkJS(bridge.cfg.homeUrl, permStruct, post, primaryCat, "", cptSlug);
    const filterName = post.post_type === "page" ? "page_link" : post.post_type === "post" ? "post_link" : "post_type_link";
    link = phpStr(ctx.callFn("apply_filters", [filterName, link, post, false]));
    return link;
  });
  ctx.defineFn("wp_count_posts", (type = "post", _perm = "") => {
    const pt = phpStr(type || "post");
    const counts: Record<string, number> = {
      publish: 0, future: 0, draft: 0, pending: 0, private: 0, trash: 0,
      "auto-draft": 0, inherit: 0, closed: 0, spam: 0, orphan: 0, hidden: 0,
    };
    const wpdb = ctx.getGlobal("wpdb");
    if (wpdb && typeof wpdb.get_results === "function") {
      const sql = wpdb.prepare(`SELECT post_status, COUNT(*) AS num_posts FROM ${wpdb.posts} WHERE post_type = %s GROUP BY post_status`, pt);
      const rows = wpdb.get_results(sql, "ARRAY_A");
      if (rows instanceof PhpArray) {
        for (const row of rows.values()) {
          const r = PhpArray.from(row);
          const st = phpStr(r.get("post_status") || "");
          if (st) counts[st] = phpInt(r.get("num_posts") ?? 0);
        }
      }
    }
    return ctx.callFn("apply_filters", ["wp_count_posts", counts, pt, phpStr(_perm)]);
  });
  ctx.defineFn("count_users", () => {
    let total = 0;
    const wpdb = ctx.getGlobal("wpdb");
    if (wpdb && typeof wpdb.get_var === "function") {
      total = phpInt(wpdb.get_var(`SELECT COUNT(*) FROM ${wpdb.users}`) ?? 0);
    }
    return PhpArray.from({ total_users: total, avail_roles: PhpArray.from({ administrator: total }) });
  });
  ctx.defineFn("the_permalink", () => ctx.echo(escUrl(ctx.callFn("get_permalink"))));
  ctx.defineFn("get_the_permalink", (p?: any) => ctx.callFn("get_permalink", [p]));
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
  ctx.defineFn("wp_reset_postdata", () => {
    state.currentPost = state.posts[0] ?? null;
    ctx.setGlobal("post", state.currentPost);
  });
  ctx.defineFn("wp_reset_query", () => ctx.callFn("wp_reset_postdata"));
  ctx.defineFn("setup_postdata", (p: any) => {
    const post = wrapPost(p);
    state.currentPost = post;
    ctx.setGlobal("post", post);
    if (post) {
      ctx.setGlobal("id", post.ID);
      ctx.callFn("do_action", ["the_post", post, state.query]);
    }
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
    return wrapPost(getPostRawCached(phpInt(id)));
  });
  ctx.defineFn("get_posts", (args: any = new PhpArray()) => {
    const plain = args instanceof PhpArray ? args.toPlain() : (args || {});
    const rows = bridge.callHost("get_posts", normalizeQueryArgsForHost(plain)) ?? [];
    const arr = Array.isArray(rows) ? rows : [];
    const fields = phpStr(plain.fields || "");
    if (fields === "ids") return PhpArray.from(arr.map((r: any) => phpInt(r.ID ?? r)));
    if (fields === "id=>parent") {
      const out = new PhpArray();
      for (const r of arr) out.set(phpInt(r.ID), phpInt(r.post_parent));
      return out;
    }
    return PhpArray.from(arr.map((r: any) => new WP_Post(r)));
  });
  ctx.defineFn("wp_insert_post", (postArr: any) => {
    const plain = deref(postArr) instanceof PhpArray ? deref(postArr).toPlain() : (deref(postArr) || {});
    const newId = phpInt(bridge.callHost("wp_insert_post", plain));
    bridge.invalidateReadCache("post:");
    return newId;
  });
  ctx.defineFn("wp_update_post", (postArr: any) => {
    const plain = deref(postArr) instanceof PhpArray ? deref(postArr).toPlain() : (deref(postArr) || {});
    const updId = phpInt(bridge.callHost("wp_update_post", plain));
    bridge.invalidateReadCache("post:");
    return updId;
  });
  ctx.defineFn("wp_trash_post", (postId: any = 0) => {
    const id = phpInt(postId);
    const out = wrapPost(bridge.callHost("wp_trash_post", { post_id: id })) ?? false;
    bridge.reqReadCache.delete(`post:${id}`);
    return out;
  });
  ctx.defineFn("wp_delete_post", (postId: any = 0, force = false) => {
    const id = phpInt(postId);
    const out = wrapPost(bridge.callHost("wp_delete_post", { post_id: id, force: phpBool(force) })) ?? false;
    bridge.reqReadCache.delete(`post:${id}`);
    bridge.reqReadCache.delete(`pmeta_all:${id}`);
    bridge.invalidateReadCache(`pmeta:${id}:`);
    bridge.reqReadCache.delete(`obj_terms_all:${id}`);
    bridge.invalidateReadCache(`obj_terms:${id}:`);
    return out;
  });
  ctx.defineFn("wp_check_post_lock", (postId: any = 0) => {
    const id = phpInt(postId);
    if (id <= 0) return false;
    const lock = phpStr(ctx.callFn("get_post_meta", [id, "_edit_lock", true]));
    if (!lock || !lock.includes(":")) return false;
    const [tsStr, uidStr] = lock.split(":");
    const ts = Number(tsStr) || 0;
    const uid = Number(uidStr) || 0;
    const windowSec = phpInt(ctx.callFn("apply_filters", ["wp_check_post_lock_window", 150])) || 150;
    const now = Math.floor(Date.now() / 1000);
    const curUid = phpInt(ctx.callFn("get_current_user_id"));
    if (ts && ts > now - windowSec && uid && uid !== curUid) {
      return uid;
    }
    return false;
  });
  ctx.defineFn("wp_set_post_lock", (postId: any = 0) => {
    const id = phpInt(postId);
    const uid = phpInt(ctx.callFn("get_current_user_id"));
    if (id <= 0 || uid <= 0) return false;
    const now = Math.floor(Date.now() / 1000);
    const lock = `${now}:${uid}`;
    ctx.callFn("update_post_meta", [id, "_edit_lock", lock]);
    return PhpArray.from([now, uid]);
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
    const res = getPostMetaRawCached(phpInt(postId), phpStr(key), phpBool(single));
    if (Array.isArray(res) || (res && typeof res === "object")) return deepPhpWrap(res);
    return res ?? (phpBool(single) ? "" : new PhpArray());
  });
  ctx.defineFn("metadata_exists", (metaType: string, objectId: any, metaKey: string) => {
    const mt = phpStr(metaType);
    const id = phpInt(objectId);
    const mk = phpStr(metaKey);
    if (mt === "post" || (mt !== "user" && mt !== "term")) {
      const vals = getPostMetaRawCached(id, mk, false);
      return Array.isArray(vals) && vals.length > 0;
    }
    if (mt === "term") {
      const vals = getTermMetaRawCached(id, mk, false);
      return Array.isArray(vals) && vals.length > 0;
    }
    const vals = bridge.callHost("get_user_meta", { user_id: id, key: mk, single: false });
    return Array.isArray(vals) && vals.length > 0;
  });
  const unslashMetaVal = (v: any): any => {
    const d = deref(v);
    if (d instanceof PhpArray || typeof d === "string") {
      const u = ctx.callFn("wp_unslash", [d]);
      return u instanceof PhpArray ? u.toPlain() : u;
    }
    return d;
  };
  ctx.defineFn("update_post_meta", (postId: any, key: string, val: any) => {
    const id = phpInt(postId);
    const k = phpStr(ctx.callFn("wp_unslash", [phpStr(key)]));
    const ok = Boolean(bridge.callHost("update_post_meta", { post_id: id, key: k, value: unslashMetaVal(val) }));
    bridge.reqReadCache.delete(`pmeta_all:${id}`);
    bridge.invalidateReadCache(`pmeta:${id}:`);
    return ok;
  });
  ctx.defineFn("add_post_meta", (postId: any, key: string, val: any, unique = false) => {
    const id = phpInt(postId);
    const k = phpStr(ctx.callFn("wp_unslash", [phpStr(key)]));
    const res = bridge.callHost("add_post_meta", { post_id: id, key: k, value: unslashMetaVal(val), unique: phpBool(unique) }) ?? false;
    bridge.reqReadCache.delete(`pmeta_all:${id}`);
    bridge.invalidateReadCache(`pmeta:${id}:`);
    return res;
  });
  ctx.defineFn("delete_post_meta", (postId: any, key: string, val: any = "") => {
    const id = phpInt(postId);
    const k = phpStr(ctx.callFn("wp_unslash", [phpStr(key)]));
    const ok = Boolean(bridge.callHost("delete_post_meta", { post_id: id, key: k, value: unslashMetaVal(val) }));
    bridge.reqReadCache.delete(`pmeta_all:${id}`);
    bridge.invalidateReadCache(`pmeta:${id}:`);
    return ok;
  });
  // Canonical WordPress Core wp-includes/meta.php generic metadata CRUD APIs
  ctx.defineFn("get_metadata", (metaType: string, objectId: any, metaKey = "", single = false) => {
    const mt = phpStr(metaType);
    if (mt === "user") return ctx.callFn("get_user_meta", [objectId, metaKey, single]);
    if (mt === "term") return ctx.callFn("get_term_meta", [objectId, metaKey, single]);
    return ctx.callFn("get_post_meta", [objectId, metaKey, single]);
  });
  ctx.defineFn("update_metadata", (metaType: string, objectId: any, metaKey: string, metaValue: any, _prevValue: any = "") => {
    const mt = phpStr(metaType);
    if (mt === "user") return ctx.callFn("update_user_meta", [objectId, metaKey, metaValue]);
    if (mt === "term") return ctx.callFn("update_term_meta", [objectId, metaKey, metaValue]);
    return ctx.callFn("update_post_meta", [objectId, metaKey, metaValue]);
  });
  ctx.defineFn("add_metadata", (metaType: string, objectId: any, metaKey: string, metaValue: any, unique = false) => {
    const mt = phpStr(metaType);
    if (mt === "user") return ctx.callFn("add_user_meta", [objectId, metaKey, metaValue, unique]);
    if (mt === "term") return ctx.callFn("add_term_meta", [objectId, metaKey, metaValue, unique]);
    return ctx.callFn("add_post_meta", [objectId, metaKey, metaValue, unique]);
  });
  ctx.defineFn("delete_metadata", (metaType: string, objectId: any, metaKey: string, metaValue: any = "", _deleteAll = false) => {
    const mt = phpStr(metaType);
    if (mt === "user") return ctx.callFn("delete_user_meta", [objectId, metaKey, metaValue]);
    if (mt === "term") return ctx.callFn("delete_term_meta", [objectId, metaKey, metaValue]);
    return ctx.callFn("delete_post_meta", [objectId, metaKey, metaValue]);
  });
  ctx.defineFn("get_terms", (args: any) => {
    const tax = typeof args === "string" ? args : (args instanceof PhpArray ? phpStr(args.get("taxonomy")) : phpStr(args?.taxonomy));
    const ck = `terms:${tax}`;
    let rows = bridge.reqReadCache.get(ck);
    if (rows === undefined) {
      rows = bridge.callHost("get_terms", { taxonomy: tax }) ?? [];
      if (!Array.isArray(rows)) rows = [];
      bridge.reqReadCache.set(ck, rows);
    }
    return PhpArray.from(rows.map((t: any) => new WP_Term(t)));
  });
  ctx.defineFn("get_term", (term: any, tax = "") => {
    if (term instanceof WP_Term) return term;
    const tid = phpInt(term);
    const tx = phpStr(tax);
    const ck = `term:${tid}:${tx}`;
    let row = bridge.reqReadCache.get(ck);
    if (row === undefined) {
      row = bridge.callHost("get_term", { term_id: tid, taxonomy: tx }) ?? null;
      bridge.reqReadCache.set(ck, row);
    }
    return wrapTerm(row) ?? null;
  });
  ctx.defineFn("get_term_by", (field: string, value: any, tax = "") => {
    const f = phpStr(field);
    const v = phpStr(value);
    const tx = phpStr(tax);
    const ck = `term_by:${f}:${v}:${tx}`;
    let row = bridge.reqReadCache.get(ck);
    if (row === undefined) {
      row = bridge.callHost("get_term_by", { field: f, value: v, taxonomy: tx }) ?? null;
      bridge.reqReadCache.set(ck, row);
    }
    return wrapTerm(row) ?? false;
  });
  ctx.defineFn("wp_insert_term", (name: string, tax: string, args: any = new PhpArray()) => {
    const a = PhpArray.from(deref(args));
    const res = bridge.callHost("wp_insert_term", {
      name: phpStr(name),
      taxonomy: phpStr(tax),
      slug: phpStr(a.get("slug") ?? ""),
      description: phpStr(a.get("description") ?? ""),
      parent: phpInt(a.get("parent") ?? 0),
    });
    bridge.invalidateReadCache("term");
    bridge.invalidateReadCache("obj_terms");
    if (!res) return false;
    return new PhpArray([["term_id", res.term_id], ["term_taxonomy_id", res.term_taxonomy_id]]);
  });
  ctx.defineFn("wp_delete_term", (termId: any, tax: string) => {
    const tid = phpInt(termId);
    const ok = Boolean(bridge.callHost("wp_delete_term", { term_id: tid, taxonomy: phpStr(tax) }));
    bridge.reqReadCache.delete(`tmeta_all:${tid}`);
    bridge.invalidateReadCache("term");
    bridge.invalidateReadCache("obj_terms");
    return ok;
  });
  ctx.defineFn("wp_set_object_terms", (objectId: any, terms: any, tax: string, append = false) => {
    const list = terms instanceof PhpArray ? terms.values().map(phpStr) : Array.isArray(terms) ? terms.map(phpStr) : [phpStr(terms)];
    const id = phpInt(objectId);
    const ids = bridge.callHost("wp_set_object_terms", { object_id: id, terms: list, taxonomy: phpStr(tax), append: phpBool(append) }) ?? [];
    bridge.reqReadCache.delete(`obj_terms_all:${id}`);
    bridge.invalidateReadCache(`obj_terms:${id}:`);
    return PhpArray.from(ids);
  });
  ctx.defineFn("wp_set_post_terms", (postId: any, terms: any, tax = "post_tag", append = false) =>
    ctx.callFn("wp_set_object_terms", [postId, terms, tax, append])
  );
  ctx.defineFn("get_term_meta", (termId: any, key = "", single = false) => {
    const res = getTermMetaRawCached(phpInt(termId), phpStr(key), phpBool(single));
    if (Array.isArray(res) || (res && typeof res === "object" && !single)) return deepPhpWrap(res);
    return res ?? (phpBool(single) ? "" : new PhpArray());
  });
  ctx.defineFn("update_term_meta", (termId: any, key: string, val: any) => {
    const id = phpInt(termId);
    const ok = Boolean(bridge.callHost("update_term_meta", { term_id: id, key: phpStr(key), value: val instanceof PhpArray ? val.toPlain() : val }));
    bridge.reqReadCache.delete(`tmeta_all:${id}`);
    bridge.invalidateReadCache(`tmeta:${id}:`);
    return ok;
  });
  ctx.defineFn("delete_term_meta", (termId: any, key: string, val: any = "") => {
    const id = phpInt(termId);
    const ok = Boolean(bridge.callHost("delete_term_meta", { term_id: id, key: phpStr(key), value: val instanceof PhpArray ? val.toPlain() : val }));
    bridge.reqReadCache.delete(`tmeta_all:${id}`);
    bridge.invalidateReadCache(`tmeta:${id}:`);
    return ok;
  });
  ctx.defineFn("wp_get_object_terms", (id: any, tax: string) => {
    const rows = getObjectTermsRawCached(phpInt(id), phpStr(tax));
    return PhpArray.from(rows.map((t: any) => new WP_Term(t)));
  });
  ctx.defineFn("get_the_category", (postId?: any) => {
    const id = postId ? phpInt(postId) : phpInt(state.currentPost?.ID ?? 0);
    if (id <= 0) return new PhpArray();
    return ctx.callFn("wp_get_object_terms", [id, "category"]);
  });
  ctx.defineFn("get_the_tags", (postId?: any) => {
    const id = postId ? phpInt(postId) : phpInt(state.currentPost?.ID ?? 0);
    if (id <= 0) return false;
    const rows = getObjectTermsRawCached(id, "post_tag");
    return rows.length > 0 ? PhpArray.from(rows.map((t: any) => new WP_Term(t))) : false;
  });
  ctx.defineFn("get_the_category_list", (sep = ", ") => {
    const id = state.currentPost?.ID ?? 0;
    if (!id) return "";
    const catBase = phpStr(ctx.callFn("get_option", ["category_base", ""]));
    const terms = getObjectTermsRawCached(phpInt(id), "category");
    return terms.map((t: any) => `<a href="${escUrl(formatTermLinkJS(bridge.cfg.homeUrl, "category", phpStr(t.slug), catBase, ""))}">${escHtml(t.name)}</a>`).join(phpStr(sep));
  });
  ctx.defineFn("get_the_tag_list", (before = "", sep = ", ", after = "") => {
    const id = state.currentPost?.ID ?? 0;
    if (!id) return "";
    const tagBase = phpStr(ctx.callFn("get_option", ["tag_base", ""]));
    const terms = getObjectTermsRawCached(phpInt(id), "post_tag");
    if (!terms.length) return "";
    return phpStr(before) + terms.map((t: any) => `<a href="${escUrl(formatTermLinkJS(bridge.cfg.homeUrl, "post_tag", phpStr(t.slug), "", tagBase))}">${escHtml(t.name)}</a>`).join(phpStr(sep)) + phpStr(after);
  });
  ctx.defineFn("get_the_terms", (id: any, tax: string) => {
    const rows = getObjectTermsRawCached(phpInt(id), phpStr(tax));
    return rows.length > 0 ? PhpArray.from(rows) : false;
  });
  ctx.defineFn("get_term_link", (term: any, tax = "category") => {
    const slug = typeof term === "object" ? (term?.slug ?? "") : phpStr(term);
    const catBase = phpStr(ctx.callFn("get_option", ["category_base", ""]));
    const tagBase = phpStr(ctx.callFn("get_option", ["tag_base", ""]));
    return formatTermLinkJS(bridge.cfg.homeUrl, phpStr(tax), phpStr(slug), catBase, tagBase);
  });
  ctx.defineFn("get_category_link", (term: any) => ctx.callFn("get_term_link", [term, "category"]));
  ctx.defineFn("get_tag_link", (term: any) => ctx.callFn("get_term_link", [term, "post_tag"]));

  // Post Types, Taxonomies & Queried Object Inspection (backed by live $wp_post_types & $wp_taxonomies globals)
  const getPostTypesMap = (): PhpArray => {
    let m = ctx.getGlobal("wp_post_types");
    if (!(m instanceof PhpArray)) {
      m = new PhpArray([
        ["post", new WP_Post_Type({ name: "post", label: "Posts", labels: { name: "Posts", singular_name: "Post" }, public: true, publicly_queryable: true, hierarchical: false, has_archive: false, show_in_rest: true, _builtin: true })],
        ["page", new WP_Post_Type({ name: "page", label: "Pages", labels: { name: "Pages", singular_name: "Page" }, public: true, publicly_queryable: false, hierarchical: true, has_archive: false, show_in_rest: true, _builtin: true })],
        ["attachment", new WP_Post_Type({ name: "attachment", label: "Media", labels: { name: "Media", singular_name: "Attachment" }, public: true, publicly_queryable: true, hierarchical: false, has_archive: false, show_in_rest: true, _builtin: true })],
      ]);
      ctx.setGlobal("wp_post_types", m);
    }
    return m;
  };
  const getTaxosMap = (): PhpArray => {
    let m = ctx.getGlobal("wp_taxonomies");
    if (!(m instanceof PhpArray)) {
      m = new PhpArray([
        ["category", new WP_Taxonomy({ name: "category", label: "Categories", labels: { name: "Categories", singular_name: "Category" }, public: true, publicly_queryable: true, hierarchical: true, object_type: PhpArray.from(["post"]), _builtin: true })],
        ["post_tag", new WP_Taxonomy({ name: "post_tag", label: "Tags", labels: { name: "Tags", singular_name: "Tag" }, public: true, publicly_queryable: true, hierarchical: false, object_type: PhpArray.from(["post"]), _builtin: true })],
      ]);
      ctx.setGlobal("wp_taxonomies", m);
    }
    return m;
  };
  ctx.defineFn("get_page_by_path", (pagePath: string, output = "OBJECT", postType: any = "page") => {
    const clean = phpStr(pagePath).replace(/^\/+|\/+$/g, "");
    if (!clean) return null;
    const leaf = clean.split("/").pop() || clean;
    const wpdb = ctx.getGlobal("wpdb");
    if (!wpdb || typeof wpdb.get_row !== "function") return null;
    const types = postType instanceof PhpArray ? postType.values().map(phpStr) : [phpStr(postType || "page")];
    const placeholders = types.map(() => "%s").join(", ");
    const sql = wpdb.prepare(
      `SELECT * FROM ${wpdb.posts} WHERE post_name = %s AND post_type IN (${placeholders}) AND post_status != 'trash' ORDER BY ID ASC LIMIT 1`,
      leaf,
      ...types
    );
    const row = wpdb.get_row(sql, "ARRAY_A");
    if (!row) return null;
    const plain = row instanceof PhpArray ? row.toPlain() : row;
    if (phpStr(output) === "ARRAY_A") return PhpArray.from(plain);
    if (phpStr(output) === "ARRAY_N") return PhpArray.from(Object.values(plain));
    return new WP_Post(plain);
  });
  getPostTypesMap();
  getTaxosMap();
  const builtinPostTypeSupports: Record<string, Set<string>> = {
    post: new Set(["title", "editor", "author", "thumbnail", "excerpt", "trackbacks", "custom-fields", "comments", "revisions", "post-formats"]),
    page: new Set(["title", "editor", "author", "thumbnail", "page-attributes", "custom-fields", "comments", "revisions"]),
    attachment: new Set(["title", "author", "comments"]),
  };
  ctx.defineFn("add_post_type_support", (pt: string, feature: any) => {
    const k = phpStr(pt);
    if (!builtinPostTypeSupports[k]) builtinPostTypeSupports[k] = new Set();
    const feats = feature instanceof PhpArray ? feature.values().map(phpStr) : [phpStr(feature)];
    for (const f of feats) builtinPostTypeSupports[k].add(f);
  });
  ctx.defineFn("post_type_supports", (pt: string, feature: string) =>
    Boolean(builtinPostTypeSupports[phpStr(pt)]?.has(phpStr(feature)))
  );
  ctx.defineFn("post_type_exists", (pt: string) => getPostTypesMap().has(phpStr(pt)));
  ctx.defineFn("get_post_type_object", (pt: string) => getPostTypesMap().get(phpStr(pt)) ?? null);
  ctx.defineFn("get_post_types", (args?: any, output = "names") => {
    const out = new PhpArray();
    const filter = args instanceof PhpArray ? args.toPlain() : (args || {});
    for (const [k, obj] of getPostTypesMap().entries()) {
      if (filter.public !== undefined && Boolean(obj?.public) !== Boolean(filter.public)) continue;
      if (filter.publicly_queryable !== undefined && Boolean(obj?.publicly_queryable) !== Boolean(filter.publicly_queryable)) continue;
      out.set(k, phpStr(output) === "objects" ? obj : k);
    }
    return out;
  });
  ctx.defineFn("is_post_type_hierarchical", (pt: string) => Boolean(getPostTypesMap().get(phpStr(pt))?.hierarchical));
  ctx.defineFn("is_post_type_viewable", (pt: any) => {
    const name = typeof pt === "object" ? phpStr(pt?.name) : phpStr(pt);
    const obj = getPostTypesMap().get(name);
    return Boolean(obj && (obj.publicly_queryable || (obj._builtin !== false && obj.public)));
  });
  ctx.defineFn("is_post_status_viewable", (postStatus: any) => {
    const st = typeof postStatus === "object" ? phpStr(postStatus?.name) : phpStr(postStatus);
    if (!st) return false;
    return st === "publish" || st === "inherit" || st === "closed";
  });
  ctx.defineFn("is_post_publicly_viewable", (postArg: any = null) => {
    const p = ctx.callFn("get_post", [postArg]);
    if (!p || typeof p !== "object") return false;
    const pt = phpStr(p.post_type ?? "");
    const st = phpStr(p.post_status ?? "");
    if (!pt || !st) return false;
    return Boolean(ctx.callFn("is_post_type_viewable", [pt]) && ctx.callFn("is_post_status_viewable", [st]));
  });
  ctx.defineFn("taxonomy_exists", (tx: string) => getTaxosMap().has(phpStr(tx)));
  ctx.defineFn("get_taxonomy", (tx: string) => getTaxosMap().get(phpStr(tx)) ?? false);
  ctx.defineFn("get_taxonomies", (_args?: any, output = "names") => {
    const out = new PhpArray();
    for (const [k, obj] of getTaxosMap().entries()) out.set(k, phpStr(output) === "objects" ? obj : k);
    return out;
  });
  ctx.defineFn("get_object_taxonomies", (pt: any, output = "names") => {
    const name = typeof pt === "object" ? phpStr(pt?.post_type) : phpStr(pt);
    const out = new PhpArray();
    for (const [k, obj] of getTaxosMap().entries()) {
      const types = obj?.object_type instanceof PhpArray ? obj.object_type.values().map(phpStr) : Array.isArray(obj?.object_type) ? obj.object_type.map(phpStr) : [];
      if (types.includes(name)) out.set(k, phpStr(output) === "objects" ? obj : k);
    }
    return out;
  });
  ctx.defineFn("is_taxonomy_viewable", (tx: any) => {
    const name = typeof tx === "object" ? phpStr(tx?.name) : phpStr(tx);
    return Boolean(getTaxosMap().get(name)?.publicly_queryable);
  });
  ctx.defineFn("get_queried_object", () => {
    if (state.query?.IsSingle || state.query?.IsPage || state.query?.IsSingular) return wrapPost(state.currentPost);
    if (state.query?.IsPostTypeArchive) {
      const pt = phpStr(state.query.ArchivePostType || (Array.isArray(state.query?.Args?.PostType) ? state.query.Args.PostType[0] : "") || "");
      if (pt) return getPostTypesMap().get(pt) ?? null;
    }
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
  ctx.defineFn("wp_is_post_revision", (p: any) => {
    const post = ctx.callFn("get_post", [p]);
    return post && post.post_type === "revision" ? phpInt(post.post_parent) : false;
  });
  ctx.defineFn("wp_is_post_autosave", (p: any) => {
    const post = ctx.callFn("get_post", [p]);
    return post && post.post_type === "revision" && phpStr(post.post_name).includes("autosave") ? phpInt(post.post_parent) : false;
  });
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
  ctx.defineFn("is_customize_preview", () => false);
  ctx.defineFn("has_custom_logo", () => false);
  ctx.defineFn("the_custom_logo", () => {});
  ctx.defineFn("is_home", () => Boolean(state.query?.IsHome));
  ctx.defineFn("is_front_page", () => Boolean(state.query?.IsFrontPage || state.query?.IsHome));
  const matchPostSpec = (post: any, spec: any): boolean => {
    spec = deref(spec);
    if (spec === undefined || spec === null || spec === "") return true;
    if (spec instanceof PhpArray && spec.length === 0) return true;
    if (!post) return false;
    const list = spec instanceof PhpArray ? spec.values() : Array.isArray(spec) ? spec : [spec];
    if (list.length === 0) return true;
    for (const raw of list) {
      const item = deref(raw);
      if (item === "" || item === null || item === undefined) continue;
      if (typeof item === "number" || (typeof item === "string" && /^-?\d+$/.test(item))) {
        const id = phpInt(item);
        if (id > 0 && Number(post.ID) === id) return true;
      } else {
        const s = phpStr(item);
        if (s && (post.post_name === s || post.post_title === s)) return true;
      }
    }
    return false;
  };
  ctx.defineFn("is_single", (post: any = "") => Boolean(state.query?.IsSingle) && matchPostSpec(state.currentPost, post));
  ctx.defineFn("is_page", (page: any = "") => Boolean(state.query?.IsPage) && matchPostSpec(state.currentPost, page));
  ctx.defineFn("is_singular", (postTypes: any = "") => {
    if (!Boolean(state.query?.IsSingular || state.query?.IsSingle || state.query?.IsPage)) return false;
    postTypes = deref(postTypes);
    if (postTypes === undefined || postTypes === null || postTypes === "") return true;
    const list = postTypes instanceof PhpArray ? postTypes.values().map(phpStr) : [phpStr(postTypes)];
    if (list.length === 0) return true;
    return list.includes(phpStr(state.currentPost?.post_type ?? ""));
  });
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
  ctx.defineFn("is_post_type_archive", (postTypes: any = "") => {
    if (!Boolean(state.query?.IsPostTypeArchive)) return false;
    postTypes = deref(postTypes);
    if (postTypes === undefined || postTypes === null || postTypes === "") return true;
    const active: string[] = [];
    if (state.query?.ArchivePostType) active.push(phpStr(state.query.ArchivePostType));
    if (Array.isArray(state.query?.Args?.PostType)) {
      for (const p of state.query.Args.PostType) active.push(phpStr(p));
    }
    const want = postTypes instanceof PhpArray ? postTypes.values().map(phpStr) : [phpStr(postTypes)];
    return want.some((w) => active.includes(w));
  });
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
