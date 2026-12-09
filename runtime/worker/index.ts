/**
 * GoPress SliceVM MicroVM Worker Entrypoint
 * Packed together with @gopress/php-rt, @gopress/wp-sdk, and transpiled WordPress
 * themes & plugins into a single Zero-Stat BLAKE3 .cas archive via `slice pack`.
 */

import { PhpArray, PhpContext, PhpExitSignal, phpStr } from "../php-rt/context.ts";
import { HostBridge } from "../wp-sdk/bridge.ts";
import { RequestState, WP_Post, installWordPressAPI } from "../wp-sdk/wp_api.ts";

declare const Slice: {
  checkpoint(): number;
  restore(id: number): void;
  releaseCheckpoint(id: number): void;
};
declare const process: { env?: Record<string, string | undefined> } | undefined;

export interface BundleDescriptor {
  moduleSlug?: string;
  moduleKind?: "plugin" | "theme" | "site";
  themeSlug: string;
  parentThemeSlug?: string;
  themeFunctions?: string;
  parentThemeFunctions?: string;
  pluginEntries: Array<{ slug: string; entry: string }>;
  registerAll(ctx: PhpContext): void;
}

export function createGoPressWorker(bundle: BundleDescriptor, explicitToken?: string) {
  const expectedToken = explicitToken ?? (typeof process !== "undefined" ? (process?.env?.GOPRESS_BRIDGE_ID ?? "") : "");
  const ctx = new PhpContext();
  const bridge = new HostBridge({
    rpcUrl: "",
    token: expectedToken,
    siteUrl: "http://localhost:8080",
    homeUrl: "http://localhost:8080",
    themeSlug: bundle.themeSlug,
    parentThemeSlug: bundle.parentThemeSlug || bundle.themeSlug,
  });
  const state: RequestState = {
    query: null,
    posts: [],
    postIdx: -1,
    currentPost: null,
    user: null,
    themeSlug: bundle.themeSlug,
    parentThemeSlug: bundle.parentThemeSlug || bundle.themeSlug,
    isAdmin: false,
  };

  installWordPressAPI(ctx, bridge, state);
  bridge.moduleSlug = bundle.moduleSlug || bundle.themeSlug || (bundle.pluginEntries[0]?.slug ?? "site");
  const builtinFnNames = new Set<string>(ctx.functions.keys());
  const builtinClassNames = new Set<string>(ctx.classes.keys());
  const localDefinedFns = new Set<string>();
  const localDefinedClasses = new Set<string>();
  const installedRemoteFns = new Set<string>();
  const installedRemoteClasses = new Set<string>();
  bundle.registerAll(ctx);

  let booted = false;
  let bootCheckpoint: number | null = null;
  let lastOptionsVer = -1;
  let lastRoutingVer = -1;

  // Shared-nothing PHP request heap snapshot: Slice.restore() resets KV/sandbox state but keeps
  // JS heap objects live across requests, so we snapshot all mutable PHP globals/statics, class
  // static properties, and reachable boot-time singleton instances once after boot and restore
  // them in <0.1ms at the start of every request.
  interface HeapSnapshot {
    globalValues: Array<[string, any]>;
    globalKeys: Set<string>;
    objectProps: Array<[any, string, any]>;
    objectKeys: Map<any, Set<string>>;
    hookCounts: Map<string, number>;
  }
  let bootHeap: HeapSnapshot | null = null;

  function cloneValueForSnap(v: any, seenObj: Set<any>): any {
    if (v === null || v === undefined || typeof v !== "object") return v;
    if (v instanceof PhpArray) {
      const c = new PhpArray();
      for (const [k, item] of v.entries()) c.set(k, cloneValueForSnap(item, seenObj));
      return c;
    }
    if (Array.isArray(v)) return v.map((item) => cloneValueForSnap(item, seenObj));
    // Preserve live PHP class instances / functions by reference (their own props are snapshotted separately)
    seenObj.add(v);
    return v;
  }

  function snapshotBootHeap(): HeapSnapshot {
    const snap: HeapSnapshot = {
      globalValues: [],
      globalKeys: new Set(ctx.globals.keys()),
      objectProps: [],
      objectKeys: new Map(),
      hookCounts: new Map(),
    };
    const seen = new Set<any>();
    const queue: any[] = [];
    const enqueue = (obj: any) => {
      if (!obj || (typeof obj !== "object" && typeof obj !== "function")) return;
      if (obj instanceof PhpArray || obj instanceof Map || obj instanceof Set || obj instanceof Date || obj instanceof RegExp) return;
      if (seen.has(obj)) return;
      seen.add(obj);
      queue.push(obj);
    };

    for (const [gName, ref] of ctx.globals.entries()) {
      if (gName === "GLOBALS" || gName === "wpdb") continue;
      const foundObjs = new Set<any>();
      snap.globalValues.push([gName, cloneValueForSnap(ref.value, foundObjs)]);
      for (const o of foundObjs) enqueue(o);
    }
    for (const cls of ctx.classes.values()) enqueue(cls);
    for (const list of bridge.hooks.values()) {
      for (const rec of list) {
        if (rec.cb instanceof PhpArray) enqueue(rec.cb.get(0));
      }
    }
    for (const [tag, list] of bridge.hooks.entries()) snap.hookCounts.set(tag, list.length);

    const skipFuncProps = new Set(["length", "name", "prototype", "arguments", "caller", "__php_props", "__php_meta", "__php_byref"]);
    while (queue.length > 0) {
      const obj = queue.shift();
      const keySet = new Set<string>();
      for (const k of Object.getOwnPropertyNames(obj)) {
        keySet.add(k);
        if (typeof obj === "function" && skipFuncProps.has(k)) continue;
        const desc = Object.getOwnPropertyDescriptor(obj, k);
        if (!desc || !desc.writable || desc.get || desc.set) continue;
        const foundObjs = new Set<any>();
        snap.objectProps.push([obj, k, cloneValueForSnap(desc.value, foundObjs)]);
        for (const o of foundObjs) enqueue(o);
      }
      snap.objectKeys.set(obj, keySet);
    }
    return snap;
  }

  function restoreBootHeap(snap: HeapSnapshot): void {
    const dummy = new Set<any>();
    for (const k of Array.from(ctx.globals.keys())) {
      if (!snap.globalKeys.has(k)) ctx.globals.delete(k);
    }
    for (const [gName, val] of snap.globalValues) {
      const ref = ctx.globals.get(gName);
      if (ref) ref.value = cloneValueForSnap(val, dummy);
    }
    for (const [obj, origKeys] of snap.objectKeys.entries()) {
      for (const k of Object.getOwnPropertyNames(obj)) {
        if (!origKeys.has(k)) {
          const desc = Object.getOwnPropertyDescriptor(obj, k);
          if (desc && desc.configurable) {
            try { delete obj[k]; } catch {}
          }
        }
      }
    }
    for (const [obj, k, val] of snap.objectProps) {
      obj[k] = cloneValueForSnap(val, dummy);
    }
    for (const [tag, list] of bridge.hooks.entries()) {
      const origLen = snap.hookCounts.get(tag);
      if (origLen === undefined) bridge.hooks.delete(tag);
      else if (list.length > origLen) list.length = origLen;
    }
  }

  function syncRemoteBridges(payload: any) {
    if (Array.isArray(payload.remote_hooks)) {
      bridge.remoteHookTags.clear();
      for (const tag of payload.remote_hooks) {
        if (typeof tag === "string" && tag) bridge.remoteHookTags.add(tag);
      }
    }
    if (Array.isArray(payload.remote_shortcodes)) {
      bridge.remoteShortcodes.clear();
      for (const tag of payload.remote_shortcodes) {
        if (typeof tag === "string" && tag && !bridge.shortcodes.has(tag)) {
          bridge.remoteShortcodes.add(tag);
        }
      }
    }
    if (Array.isArray(payload.remote_classes)) {
      for (const rawCls of payload.remote_classes) {
        const clsKey = String(rawCls).toLowerCase();
        if (!clsKey || localDefinedClasses.has(clsKey) || builtinClassNames.has(clsKey)) {
          continue;
        }
        if (!ctx.classes.has(clsKey)) {
          installedRemoteClasses.add(clsKey);
          ctx.classes.set(clsKey, class RemoteSandboxClass {});
        }
      }
    }
    if (Array.isArray(payload.remote_fns)) {
      const sameVer = typeof payload.routing_ver === "number" && payload.routing_ver > 0 && payload.routing_ver === lastRoutingVer;
      if (sameVer && installedRemoteFns.size > 0 && ctx.functions.has(String(payload.remote_fns[0] || "").toLowerCase())) {
        return;
      }
      for (const rawName of payload.remote_fns) {
        const fnName = String(rawName).toLowerCase();
        if (!fnName || localDefinedFns.has(fnName) || builtinFnNames.has(fnName) || ctx.functions.has(fnName)) {
          continue;
        }
        installedRemoteFns.add(fnName);
        ctx.defineFn(fnName, (...args: any[]) => {
          const plainArgs = args.map((a) => (a instanceof PhpArray ? a.toPlain() : a));
          const res = bridge.callHost("invoke_remote_fn", {
            fn: fnName,
            args: plainArgs,
            caller: bridge.moduleSlug,
            post_id: state.currentPost?.ID ?? 0,
          });
          if (res && typeof res === "object") {
            if (typeof res.output === "string" && res.output) ctx.echo(res.output);
            if ("value" in res) return res.value;
          }
          return null;
        });
      }
      if (typeof payload.routing_ver === "number" && payload.routing_ver > 0) {
        lastRoutingVer = payload.routing_ver;
      }
    }
  }

  function exportFullManifest() {
    const base = bridge.exportManifest();
    return {
      ...base,
      module_slug: bridge.moduleSlug,
      module_kind: bundle.moduleKind || "site",
      exported_functions: Array.from(localDefinedFns),
      exported_classes: Array.from(localDefinedClasses),
    };
  }

  function ensureBooted(payload: any) {
    if (booted) {
      return;
    }
    bridge.cfg.rpcUrl = payload.rpc_url ?? bridge.cfg.rpcUrl;
    bridge.cfg.siteUrl = payload.site_url ?? bridge.cfg.siteUrl;
    bridge.cfg.homeUrl = payload.home_url ?? bridge.cfg.homeUrl;
    bridge.seedOptions(payload.options ?? {});

    // 1. Load active plugins in WordPress canonical order
    for (const p of bundle.pluginEntries) {
      bridge.currentSource = `slicevm:plugin:${p.slug}`;
      try {
        ctx.requireFile(p.entry, true, true);
      } catch (e) {
        if (!(e instanceof PhpExitSignal)) {
          // Non-fatal plugin boot isolation
        }
      }
    }
    try { ctx.callFn("do_action", ["plugins_loaded"]); } catch {}

    // 2. Load active child theme functions.php, then parent theme functions.php (exact WP order)
    if (bundle.themeFunctions) {
      bridge.currentSource = `slicevm:theme:${bundle.themeSlug}`;
      try {
        ctx.requireFile(bundle.themeFunctions, true, true);
      } catch {
        // Non-fatal boot warning
      }
    }
    if (bundle.parentThemeFunctions && bundle.parentThemeFunctions !== bundle.themeFunctions) {
      bridge.currentSource = `slicevm:theme:${bundle.parentThemeSlug || bundle.themeSlug}`;
      try {
        ctx.requireFile(bundle.parentThemeFunctions, true, true);
      } catch {
        // Non-fatal boot warning
      }
    }
    try { ctx.callFn("do_action", ["setup_theme"]); } catch {}
    try { ctx.callFn("do_action", ["after_setup_theme"]); } catch {}
    try { ctx.callFn("do_action", ["init"]); } catch {}
    try { ctx.callFn("do_action", ["rest_api_init"]); } catch {}
    bridge.pendingRedirect = null;
    bridge.pendingHeaders = {};
    ctx.responseHeaders.length = 0;
    ctx.responseStatusCode = 200;
    ctx.resetOutput();

    // Record all PHP functions & classes defined by THIS module so SandboxManager can wire cross-sandbox stubs
    for (const name of ctx.functions.keys()) {
      if (!builtinFnNames.has(name)) {
        localDefinedFns.add(name);
      }
    }
    for (const cls of ctx.classes.keys()) {
      if (!builtinClassNames.has(cls)) {
        localDefinedClasses.add(cls);
      }
    }
    syncRemoteBridges(payload);

    // 3. Snapshot clean post-boot state (Slice checkpoint + shared-nothing JS heap snapshot)
    if (typeof Slice !== "undefined" && typeof Slice.checkpoint === "function") {
      bootCheckpoint = Slice.checkpoint();
    }
    bootHeap = snapshotBootHeap();
    booted = true;
  }

  let lastReqId = "";

  function resetPerRequest(payload: any) {
    ensureBooted(payload);
    const incomingReqId = typeof payload.req_id === "string" ? payload.req_id : "";
    const isSameRequest = incomingReqId !== "" && incomingReqId === lastReqId;
    if (!isSameRequest) {
      if (bootCheckpoint !== null && typeof Slice !== "undefined" && typeof Slice.restore === "function") {
        Slice.restore(bootCheckpoint);
      }
      if (bootHeap !== null) {
        restoreBootHeap(bootHeap);
      }
      lastReqId = incomingReqId;
    }
    syncRemoteBridges(payload);
    ctx.resetOutput();
    bridge.reqId = incomingReqId;
    bridge.pendingRedirect = null;
    bridge.pendingHeaders = {};
    if (!isSameRequest) {
      ctx.responseHeaders.length = 0;
      ctx.responseStatusCode = 200;
      bridge.enqueuedStyles = [];
      bridge.enqueuedScripts = [];
      bridge.localizedScripts = [];
      bridge.inlineStyles.clear();
    }
    if (payload.rpc_url) bridge.cfg.rpcUrl = payload.rpc_url;
    if (payload.site_url) bridge.cfg.siteUrl = payload.site_url;
    if (payload.home_url) bridge.cfg.homeUrl = payload.home_url;
    if (payload.options) {
      const incomingVer = typeof payload.options_ver === "number" ? payload.options_ver : -1;
      if (incomingVer <= 0 || incomingVer !== lastOptionsVer) {
        bridge.seedOptions(payload.options);
        if (incomingVer > 0) lastOptionsVer = incomingVer;
      }
    }

    state.query = payload.query ?? null;
    state.posts = Array.isArray(payload.query?.Posts) ? payload.query.Posts.map((r: any) => new WP_Post(r)) : [];
    state.postIdx = -1;
    state.currentPost = state.posts[0] ?? null;
    state.user = payload.user ?? null;
    state.isAdmin = Boolean(payload.is_admin);
    if (payload.is_ajax) {
      ctx.constants.set("DOING_AJAX", true);
    } else {
      ctx.constants.delete("DOING_AJAX");
    }
    ctx.setGlobal("post", state.currentPost);
    const qObj = state.query
      ? {
          ...state.query,
          posts: PhpArray.from(state.posts),
          post: state.currentPost,
          post_count: state.posts.length,
          found_posts: state.query.FoundPosts ?? state.posts.length,
          max_num_pages: state.query.MaxNumPages ?? 1,
          is_home: Boolean(state.query.IsHome),
          is_front_page: Boolean(state.query.IsFrontPage || state.query.IsHome),
          is_single: Boolean(state.query.IsSingle),
          is_page: Boolean(state.query.IsPage),
          is_singular: Boolean(state.query.IsSingular || state.query.IsSingle || state.query.IsPage),
          is_archive: Boolean(state.query.IsArchive),
          is_category: Boolean(state.query.IsCategory),
          is_tag: Boolean(state.query.IsTag),
          is_author: Boolean(state.query.IsAuthor),
          is_date: Boolean(state.query.IsDate),
          is_search: Boolean(state.query.IsSearch),
          is_404: Boolean(state.query.Is404),
          is_feed: Boolean(state.query.IsFeed),
          query_vars: PhpArray.from(state.query.QueryVars ?? {}),
          queried_object: (state.query.IsSingle || state.query.IsPage || state.query.IsSingular) ? state.currentPost : null,
          queried_object_id: (state.query.IsSingle || state.query.IsPage || state.query.IsSingular) ? (state.currentPost?.ID ?? 0) : 0,
          get_queried_object: () => ctx.callFn("get_queried_object"),
          get_queried_object_id: () => ctx.callFn("get_queried_object_id"),
          is_main_query: () => true,
          get: (k: string, def: any = "") => ctx.callFn("get_query_var", [k, def]),
          set: (k: string, v: any) => ctx.callFn("set_query_var", [k, v]),
        }
      : null;
    ctx.setGlobal("wp_query", qObj);
    ctx.setGlobal("wp_the_query", qObj);
    const getArr = PhpArray.from(payload.get ?? {});
    const postArr = PhpArray.from(payload.post ?? {});
    const cookieArr = PhpArray.from(payload.cookies ?? {});
    ctx.setGlobal("_GET", getArr);
    ctx.setGlobal("_POST", postArr);
    ctx.setGlobal("_COOKIE", cookieArr);
    ctx.setGlobal("_REQUEST", PhpArray.from({ ...(payload.get ?? {}), ...(payload.post ?? {}) }));
    const reqUri = typeof payload.url === "string" && payload.url ? payload.url : "/";
    const hostHeader = (payload.headers?.host || bridge.cfg.homeUrl.replace(/^https?:\/\//, "").replace(/\/.*$/, ""));
    const serverMap: Record<string, string> = {
      REQUEST_URI: reqUri,
      REQUEST_METHOD: payload.method || "GET",
      HTTP_HOST: hostHeader,
      SERVER_NAME: hostHeader.split(":")[0],
      SERVER_PORT: hostHeader.includes(":") ? hostHeader.split(":")[1] : "80",
      HTTPS: bridge.cfg.homeUrl.startsWith("https://") ? "on" : "",
      QUERY_STRING: reqUri.includes("?") ? reqUri.split("?")[1] : "",
      SCRIPT_NAME: "/index.php",
      PHP_SELF: "/index.php",
      REMOTE_ADDR: "127.0.0.1",
    };
    if (payload.headers && typeof payload.headers === "object") {
      for (const [hk, hv] of Object.entries(payload.headers)) {
        serverMap["HTTP_" + hk.toUpperCase().replace(/-/g, "_")] = phpStr(hv);
      }
    }
    ctx.setGlobal("_SERVER", PhpArray.from(serverMap));
  }

  function drainResponseMeta() {
    const drainedHeaders = ctx.responseHeaders.splice(0, ctx.responseHeaders.length);
    const status = ctx.responseStatusCode;
    return {
      redirect: bridge.pendingRedirect,
      headers: bridge.pendingHeaders,
      response_headers: drainedHeaders,
      status_code: status,
    };
  }

  return {
    async fetch(req: any): Promise<Response> {
      const token = req.headers?.get?.("x-gopress-token") ?? "";
      if (expectedToken && token !== expectedToken) {
        return new Response(JSON.stringify({ ok: false, error: "unauthorized" }), {
          status: 401,
          headers: { "content-type": "application/json" },
        });
      }

      const rawBody = typeof req._body === "string" ? req._body : await req.text();
      let payload: any = {};
      if (rawBody) {
        try {
          payload = JSON.parse(rawBody);
        } catch {
          return new Response(JSON.stringify({ ok: false, error: "invalid json" }), {
            status: 400,
            headers: { "content-type": "application/json" },
          });
        }
      }

      try {
        switch (payload.op) {
          case "boot":
          case "warm": {
            ensureBooted(payload);
            if (payload.op === "warm" && (Array.isArray(payload.remote_fns) || Array.isArray(payload.remote_hooks) || Array.isArray(payload.remote_classes) || Array.isArray(payload.remote_shortcodes))) {
              syncRemoteBridges(payload);
              if (typeof Slice !== "undefined" && typeof Slice.checkpoint === "function") {
                if (bootCheckpoint !== null && typeof Slice.releaseCheckpoint === "function") {
                  try { Slice.releaseCheckpoint(bootCheckpoint); } catch {}
                }
                bootCheckpoint = Slice.checkpoint();
              }
            }
            return jsonResponse({ ok: true, warm: true, manifest: exportFullManifest() });
          }

          case "invoke_fn": {
            resetPerRequest(payload);
            const fnName = phpStr(payload.fn ?? "");
            const args = Array.isArray(payload.args) ? payload.args : [];
            const res = ctx.callFn(fnName, args);
            const plain = res instanceof PhpArray ? res.toPlain() : res;
            return jsonResponse({ ok: true, value: plain, output: ctx.flushRootOutput() });
          }

          case "invoke_hook": {
            resetPerRequest(payload);
            const rec = bridge.callbacksById.get(payload.callback_id);
            if (!rec) return jsonResponse({ ok: true, value: payload.value, output: "", ...drainResponseMeta() });
            const args = payload.is_action
              ? (Array.isArray(payload.args) ? payload.args : [])
              : [payload.value, ...(Array.isArray(payload.args) ? payload.args : [])];
            let res: any = payload.value;
            let didExit = false;
            try {
              res = ctx.callCallable(rec.cb, args.slice(0, Math.max(payload.is_action ? 0 : 1, rec.acceptedArgs)));
            } catch (e) {
              if (e instanceof PhpExitSignal) {
                didExit = true;
              } else {
                throw e;
              }
            }
            const plain = res !== undefined ? (res instanceof PhpArray ? res.toPlain() : res) : payload.value;
            return jsonResponse({
              ok: true,
              value: plain,
              output: ctx.flushRootOutput(),
              exited: didExit,
              ...drainResponseMeta(),
            });
          }

          case "render_template": {
            resetPerRequest(payload);
            try {
              ctx.callFn("do_action", ["wp_enqueue_scripts"]);
              // Child theme first, then parent theme fallback
              const slug = payload.theme_slug || bundle.themeSlug;
              const childRel = `themes/${slug}/${payload.template_rel}`;
              const parentRel = `themes/${bundle.parentThemeSlug || slug}/${payload.template_rel}`;
              if (ctx.requireFile(childRel, false, true) === false) {
                ctx.requireFile(parentRel, false, false);
              }
            } catch (e) {
              if (!(e instanceof PhpExitSignal)) throw e;
            }
            return jsonResponse({
              ok: true,
              html: ctx.flushRootOutput(),
              ...drainResponseMeta(),
            });
          }

          case "invoke_shortcode": {
            resetPerRequest(payload);
            const cb = bridge.shortcodes.get(payload.tag);
            if (!cb) return jsonResponse({ ok: true, html: "", ...drainResponseMeta() });
            const res = ctx.callCallable(cb, [PhpArray.from(payload.atts ?? {}), payload.inner ?? "", payload.tag]);
            const echoed = ctx.flushRootOutput();
            return jsonResponse({ ok: true, html: echoed + phpStr(res), ...drainResponseMeta() });
          }

          case "invoke_rest": {
            resetPerRequest(payload);
            const route = bridge.restRoutes.get(payload.callback_id);
            if (!route) return jsonResponse({ ok: false, error: "rest callback not found" }, 404);
            const ReqCls = ctx.getClass("WP_REST_Request", false);
            const wpReq = ReqCls ? new ReqCls(payload.request?.method ?? "GET", payload.request?.route ?? "") : {};
            if (typeof wpReq.set_url_params === "function") wpReq.set_url_params(payload.request?.params ?? {});
            if (typeof wpReq.set_query_params === "function") wpReq.set_query_params(payload.request?.query ?? {});
            if (typeof wpReq.set_body_params === "function") wpReq.set_body_params(payload.request?.body ?? {});
            if (typeof wpReq.set_body === "function" && payload.request?.raw_body) wpReq.set_body(payload.request.raw_body);
            if (typeof wpReq.set_headers === "function") wpReq.set_headers(payload.request?.headers ?? {});
            const rawRes = ctx.callCallable(route.cb, [wpReq]);
            let status = 200;
            let data: any = rawRes;
            const RespCls = ctx.getClass("WP_REST_Response", false);
            const ErrCls = ctx.getClass("WP_Error", false);
            if (RespCls && rawRes instanceof RespCls) {
              status = Number(rawRes.get_status?.() ?? 200) || 200;
              data = rawRes.get_data?.();
              const hdrs = rawRes.get_headers?.();
              if (hdrs instanceof PhpArray) {
                for (const [hk, hv] of hdrs.entries()) {
                  bridge.pendingHeaders[phpStr(hk)] = phpStr(hv);
                }
              }
            } else if (ErrCls && rawRes instanceof ErrCls) {
              const code = rawRes.get_error_code?.() || "rest_error";
              const msg = rawRes.get_error_message?.() || "REST error";
              const errData = rawRes.error_data?.[code];
              status = Number(errData?.status ?? 400) || 400;
              data = { code, message: msg, data: errData ?? { status } };
            }
            const plain = data instanceof PhpArray ? data.toPlain() : data;
            return jsonResponse({ ok: true, status, data: plain, ...drainResponseMeta() });
          }

          case "invoke_admin_notices": {
            resetPerRequest({ ...payload, is_admin: true });
            ctx.callFn("do_action", ["admin_head"]);
            ctx.callFn("do_action", ["admin_notices"]);
            return jsonResponse({
              ok: true,
              html: ctx.flushRootOutput(),
              admin_menus: bridge.adminMenus,
            });
          }

          case "invoke_admin_page": {
            resetPerRequest({ ...payload, is_admin: true });
            ctx.callFn("do_action", ["admin_menu"]);
            const slug = phpStr(payload.page_slug ?? "");
            const menu = bridge.adminMenus.find((m: any) => phpStr(m.slug) === slug);
            if (menu && menu.cb) {
              ctx.callCallable(menu.cb, []);
            }
            return jsonResponse({ ok: true, html: ctx.flushRootOutput() });
          }

          default:
            return jsonResponse({ ok: false, error: `unknown op: ${payload.op}` }, 400);
        }
      } catch (err: any) {
        if (err instanceof PhpExitSignal) {
          return jsonResponse({
            ok: true,
            output: ctx.flushRootOutput(),
            html: "",
            redirect: bridge.pendingRedirect,
            headers: bridge.pendingHeaders,
          });
        }
        return jsonResponse({ ok: false, error: String(err?.message ?? err), stack: String(err?.stack ?? "") }, 500);
      }
    },
  };
}

function jsonResponse(data: any, status = 200): Response {
  return new Response(JSON.stringify(data), {
    status,
    headers: { "content-type": "application/json" },
  });
}
