/**
 * GoPress SliceVM MicroVM Worker Entrypoint
 * Packed together with @gopress/php-rt, @gopress/wp-sdk, and transpiled WordPress
 * themes & plugins into a single Zero-Stat BLAKE3 .cas archive via `slice pack`.
 */

import { PhpArray, PhpContext, phpStr } from "../php-rt/context.ts";
import { HostBridge } from "../wp-sdk/bridge.ts";
import { RequestState, installWordPressAPI } from "../wp-sdk/wp_api.ts";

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
      } catch {
        // Non-fatal plugin boot isolation
      }
    }
    ctx.callFn("do_action", ["plugins_loaded"]);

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
    ctx.callFn("do_action", ["setup_theme"]);
    ctx.callFn("do_action", ["after_setup_theme"]);
    ctx.callFn("do_action", ["init"]);
    ctx.callFn("do_action", ["rest_api_init"]);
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

    // 3. Snapshot clean post-boot state via SliceVM's sub-5us checkpoint API
    if (typeof Slice !== "undefined" && typeof Slice.checkpoint === "function") {
      bootCheckpoint = Slice.checkpoint();
    }
    booted = true;
  }

  function resetPerRequest(payload: any) {
    ensureBooted(payload);
    if (bootCheckpoint !== null && typeof Slice !== "undefined" && typeof Slice.restore === "function") {
      Slice.restore(bootCheckpoint);
    }
    syncRemoteBridges(payload);
    ctx.resetOutput();
    bridge.enqueuedStyles = [];
    bridge.enqueuedScripts = [];
    bridge.localizedScripts = [];
    bridge.inlineStyles.clear();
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
    state.posts = Array.isArray(payload.query?.Posts) ? payload.query.Posts : [];
    state.postIdx = -1;
    state.currentPost = state.posts[0] ?? null;
    state.user = payload.user ?? null;
    state.isAdmin = Boolean(payload.is_admin);
    ctx.setGlobal("post", state.currentPost);
    ctx.setGlobal("wp_query", state.query);
    ctx.setGlobal("_GET", PhpArray.from(payload.get ?? {}));
    ctx.setGlobal("_POST", PhpArray.from(payload.post ?? {}));
    const reqUri = typeof payload.url === "string" && payload.url ? payload.url : "/";
    const hostHeader = bridge.cfg.homeUrl.replace(/^https?:\/\//, "").replace(/\/.*$/, "");
    ctx.setGlobal("_SERVER", PhpArray.from({
      REQUEST_URI: reqUri,
      REQUEST_METHOD: payload.method || "GET",
      HTTP_HOST: hostHeader,
      SERVER_NAME: hostHeader.split(":")[0],
      SERVER_PORT: hostHeader.includes(":") ? hostHeader.split(":")[1] : "80",
      HTTPS: bridge.cfg.homeUrl.startsWith("https://") ? "on" : "",
      QUERY_STRING: reqUri.includes("?") ? reqUri.split("?")[1] : "",
      SCRIPT_NAME: "/index.php",
      PHP_SELF: "/index.php",
    }));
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
            if (!rec) return jsonResponse({ ok: true, value: payload.value, output: "" });
            const args = [payload.value, ...(Array.isArray(payload.args) ? payload.args : [])];
            const res = ctx.callCallable(rec.cb, args.slice(0, Math.max(1, rec.acceptedArgs)));
            const plain = res !== undefined ? (res instanceof PhpArray ? res.toPlain() : res) : payload.value;
            return jsonResponse({ ok: true, value: plain, output: ctx.flushRootOutput() });
          }

          case "render_template": {
            resetPerRequest(payload);
            ctx.callFn("do_action", ["wp_enqueue_scripts"]);
            // Child theme first, then parent theme fallback
            const slug = payload.theme_slug || bundle.themeSlug;
            const childRel = `themes/${slug}/${payload.template_rel}`;
            const parentRel = `themes/${bundle.parentThemeSlug || slug}/${payload.template_rel}`;
            if (ctx.requireFile(childRel, false, true) === false) {
              ctx.requireFile(parentRel, false, false);
            }
            return jsonResponse({ ok: true, html: ctx.flushRootOutput() });
          }

          case "invoke_shortcode": {
            resetPerRequest(payload);
            const cb = bridge.shortcodes.get(payload.tag);
            if (!cb) return jsonResponse({ ok: true, html: "" });
            const res = ctx.callCallable(cb, [PhpArray.from(payload.atts ?? {}), payload.inner ?? "", payload.tag]);
            const echoed = ctx.flushRootOutput();
            return jsonResponse({ ok: true, html: echoed + phpStr(res) });
          }

          case "invoke_rest": {
            resetPerRequest(payload);
            const route = bridge.restRoutes.get(payload.callback_id);
            if (!route) return jsonResponse({ ok: false, error: "rest callback not found" }, 404);
            const wpReq = {
              get_param: (k: string) => payload.request?.params?.[k] ?? payload.request?.body?.[k] ?? payload.request?.query?.[k] ?? null,
              get_params: () => PhpArray.from({ ...(payload.request?.query ?? {}), ...(payload.request?.body ?? {}), ...(payload.request?.params ?? {}) }),
              get_json_params: () => PhpArray.from(payload.request?.body ?? {}),
              get_header: (k: string) => payload.request?.headers?.[k.toLowerCase()] ?? "",
              get_method: () => payload.request?.method ?? "GET",
            };
            const data = ctx.callCallable(route.cb, [wpReq]);
            const plain = data instanceof PhpArray ? data.toPlain() : data;
            return jsonResponse({ ok: true, status: 200, data: plain });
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
