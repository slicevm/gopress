/**
 * GoPress SliceVM MicroVM Worker Entrypoint
 * Packed together with @gopress/php-rt, @gopress/wp-sdk, and transpiled WordPress
 * themes & plugins into a single Zero-Stat BLAKE3 .cas archive via `slice pack`.
 */

import { PhpArray, PhpContext, PhpExitSignal, compileLazyModule, dirtyPropObjs, newPropObjs, phpStr } from "../php-rt/context.ts";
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
  vfsPaths?: string[];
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
  if (Array.isArray(bundle.vfsPaths) && bundle.vfsPaths.length > 0) {
    ctx.registerVfsPaths(bundle.vfsPaths);
  }
  const compiledLazyCache = new Map<string, any>();
  const makeLazyLoader = (b: HostBridge) => (vfsPath: string) => {
    const cached = compiledLazyCache.get(vfsPath);
    if (cached !== undefined) return cached;
    const res = b.callHost("load_lazy_module", { path: vfsPath });
    if (res && typeof res.code === "string") {
      try {
        const fn = compileLazyModule(res.code);
        compiledLazyCache.set(vfsPath, fn);
        return fn;
      } catch {
        compiledLazyCache.set(vfsPath, null);
        return null;
      }
    }
    return null;
  };
  ctx.lazyLoader = makeLazyLoader(bridge);
  bundle.registerAll(ctx);

  let booted = false;
  let bootCheckpoint: number | null = null;
  let lastOptionsVer = -1;
  let lastRoutingVer = -1;

  // Shared-nothing PHP request heap snapshot: Slice.restore() resets KV/sandbox state but keeps
  // JS heap objects live across requests, so we snapshot all mutable PHP globals/statics, class
  // static properties, and reachable boot-time singleton instances once after boot and restore
  // ONLY the mutated entries in O(changed) (~1-2ms) at the start of every request.
  interface HeapSnapshot {
    globalValues: Array<[string, any]>;
    globalKeys: Set<string>;
    constants: Map<string, any>;
    bootClassNames: Set<string>;
    staticProps: Array<[any, string, any]>;
    objPropMap: Map<any, Array<[string, any]>>;
    objKeyMap: Map<any, Set<string>>;
    trackedArraysMap: Map<PhpArray, [Array<[any, any]>, number]>;
    trackedJsArrays: Array<[any[], any[]]>;
    hookLists: Map<string, any[]>;
    callbackIds: Set<string>;
    restRouteIds: Set<string>;
    didActionCounts: Map<string, number>;
  }
  let bootHeap: HeapSnapshot | null = null;
  let bootRestHooks: Array<{ tag: string; rec: any }> = [];
  let cachedBootHooks: Array<{ id: string; tag: string; priority: number; accepted_args: number; source: string }> | null = null;
  let heapDirty = false;

  function scanReachableIntoSnap(snap: HeapSnapshot, roots: any[], seenObj: Set<any>, seenArr: Set<any>, targetCtx: PhpContext = ctx): void {
    const queue: any[] = [];
    const enqueue = (v: any) => {
      if (v === null || v === undefined || (typeof v !== "object" && typeof v !== "function")) return;
      if (v === targetCtx.globals.get("GLOBALS")?.value) return;
      if (v instanceof PhpArray) {
        if (seenArr.has(v)) return;
        seenArr.add(v);
        const raw = v.snapshotRaw();
        snap.trackedArraysMap.set(v, [raw.entries, raw.nextInt]);
        for (let i = 0; i < raw.entries.length; i++) enqueue(raw.entries[i][1]);
        return;
      }
      if (Array.isArray(v)) {
        if (seenArr.has(v)) return;
        seenArr.add(v);
        const copy = v.slice();
        snap.trackedJsArrays.push([v, copy]);
        for (let i = 0; i < copy.length; i++) enqueue(copy[i]);
        return;
      }
      if (v instanceof Map || v instanceof Set || v instanceof Date || v instanceof RegExp) return;
      if (seenObj.has(v)) return;
      if (seenObj.size > 50000) return;
      seenObj.add(v);
      queue.push(v);
    };

    for (const r of roots) enqueue(r);

    const skipFuncProps = new Set(["length", "name", "prototype", "arguments", "caller", "__php_props", "__php_meta", "__php_byref", "__gp_tracked"]);
    while (queue.length > 0) {
      const obj = queue.shift();
      const isFn = typeof obj === "function";
      const keySet = new Set<string>();
      const propsList: Array<[string, any]> = [];
      for (const k of Object.getOwnPropertyNames(obj)) {
        if (k === "__gp_tracked") continue;
        keySet.add(k);
        if (isFn && skipFuncProps.has(k)) continue;
        const desc = Object.getOwnPropertyDescriptor(obj, k);
        if (!desc || !desc.writable || desc.get || desc.set) continue;
        // Skip static/prototype method functions on classes (immutable at runtime!)
        if (isFn && typeof desc.value === "function") continue;
        if (isFn) {
          snap.staticProps.push([obj, k, desc.value]);
        } else {
          propsList.push([k, desc.value]);
        }
        enqueue(desc.value);
      }
      if (!isFn) {
        try {
          if (!obj.__gp_tracked) {
            Object.defineProperty(obj, "__gp_tracked", { value: true, enumerable: false, configurable: true });
          }
        } catch {}
        snap.objPropMap.set(obj, propsList);
        snap.objKeyMap.set(obj, keySet);
      }
    }
  }

  function snapshotBootHeap(targetCtx: PhpContext = ctx, targetBridge: HostBridge = bridge): HeapSnapshot {
    const snap: HeapSnapshot = {
      globalValues: [],
      globalKeys: new Set(targetCtx.globals.keys()),
      constants: new Map(targetCtx.constants),
      bootClassNames: new Set(targetCtx.classes.keys()),
      staticProps: [],
      objPropMap: new Map(),
      objKeyMap: new Map(),
      trackedArraysMap: new Map(),
      trackedJsArrays: [],
      hookLists: new Map(),
      callbackIds: new Set(targetBridge.callbacksById.keys()),
      restRouteIds: new Set(targetBridge.restRoutes.keys()),
      didActionCounts: new Map(targetBridge.didActionCounts),
    };
    const seenObj = new Set<any>();
    const seenArr = new Set<any>();
    const roots: any[] = [];

    for (const [gName, ref] of targetCtx.globals.entries()) {
      if (gName === "GLOBALS" || gName === "wpdb") continue;
      snap.globalValues.push([gName, ref.value]);
      roots.push(ref.value);
    }
    for (const rr of targetBridge.restRoutes.values()) {
      if (rr.cb instanceof PhpArray) roots.push(rr.cb.get(0));
      if (rr.permissionCb instanceof PhpArray) roots.push(rr.permissionCb.get(0));
    }
    for (const cls of targetCtx.classes.values()) roots.push(cls);
    for (const [tag, list] of targetBridge.hooks.entries()) {
      snap.hookLists.set(tag, list.slice());
      for (const rec of list) {
        if (rec.cb instanceof PhpArray) roots.push(rec.cb.get(0));
      }
    }
    scanReachableIntoSnap(snap, roots, seenObj, seenArr, targetCtx);
    PhpArray._dirtyList.length = 0;
    dirtyPropObjs.clear();
    newPropObjs.clear();
    return snap;
  }

  /** Snapshots newly created objects (e.g. REST controllers registered during boot-time rest_api_init)
   *  without overwriting any pre-init objects already captured in snap. */
  function snapshotExtraObjects(snap: HeapSnapshot, roots: any[]): void {
    const seenObj = new Set<any>(snap.objKeyMap.keys());
    const seenArr = new Set<any>(snap.trackedArraysMap.keys());
    for (let i = 0; i < snap.trackedJsArrays.length; i++) seenArr.add(snap.trackedJsArrays[i][0]);
    scanReachableIntoSnap(snap, roots, seenObj, seenArr, ctx);
  }

  function restoreBootHeap(snap: HeapSnapshot, targetCtx: PhpContext = ctx, targetBridge: HostBridge = bridge): void {
    // 1. Delete any request-added globals & restore changed boot globals + PHP constants
    if (targetCtx.constants.size !== snap.constants.size) {
      for (const k of Array.from(targetCtx.constants.keys())) {
        if (!snap.constants.has(k)) targetCtx.constants.delete(k);
      }
    }
    for (const [ck, cv] of snap.constants.entries()) {
      if (targetCtx.constants.get(ck) !== cv) targetCtx.constants.set(ck, cv);
    }
    if (targetCtx.globals.size !== snap.globalKeys.size) {
      for (const k of Array.from(targetCtx.globals.keys())) {
        if (!snap.globalKeys.has(k)) targetCtx.globals.delete(k);
      }
    }
    for (let i = 0; i < snap.globalValues.length; i++) {
      const [gName, val] = snap.globalValues[i];
      const ref = targetCtx.globals.get(gName);
      if (ref && ref.value !== val) ref.value = val;
    }
    // 2. True O(mutated) restore of dirty PhpArrays via global dirty list!
    const dirtyArrs = PhpArray._dirtyList;
    for (let i = 0; i < dirtyArrs.length; i++) {
      const arr = dirtyArrs[i];
      const saved = snap.trackedArraysMap.get(arr);
      if (saved) {
        arr.restoreRaw(saved[0], saved[1]);
      } else {
        arr._dirty = false;
      }
    }
    dirtyArrs.length = 0;
    // 3. Restore mutated JS arrays only if length or element changed
    for (let i = 0; i < snap.trackedJsArrays.length; i++) {
      const [arr, copy] = snap.trackedJsArrays[i];
      let diff = arr.length !== copy.length;
      if (!diff) {
        for (let j = 0; j < copy.length; j++) {
          if (arr[j] !== copy[j]) { diff = true; break; }
        }
      }
      if (diff) {
        arr.length = copy.length;
        for (let j = 0; j < copy.length; j++) arr[j] = copy[j];
      }
    }
    // 4. Delete dynamically added properties ONLY on objects that gained new props during the request!
    if (newPropObjs.size > 0) {
      for (const obj of newPropObjs) {
        const origKeys = snap.objKeyMap.get(obj);
        if (!origKeys) continue;
        const curKeys = Object.keys(obj);
        for (let j = 0; j < curKeys.length; j++) {
          const k = curKeys[j];
          if (!origKeys.has(k)) {
            try { delete obj[k]; } catch {}
          }
        }
      }
      newPropObjs.clear();
    }
    // 5. Restore mutated instance properties ONLY on dirty tracked objects + class static props!
    if (dirtyPropObjs.size > 0) {
      for (const obj of dirtyPropObjs) {
        const props = snap.objPropMap.get(obj);
        if (!props) continue;
        for (let j = 0; j < props.length; j++) {
          const [k, val] = props[j];
          if (obj[k] !== val) obj[k] = val;
        }
      }
      dirtyPropObjs.clear();
    }
    for (let i = 0; i < snap.staticProps.length; i++) {
      const [cls, k, val] = snap.staticProps[i];
      if (cls[k] !== val) cls[k] = val;
    }
    // 5b. Reset static properties on any PHP class lazy-loaded AFTER boot (e.g. WC_Admin_Settings::$settings)
    if (targetCtx.classes.size !== snap.bootClassNames.size) {
      for (const [clsKey, cls] of targetCtx.classes.entries()) {
        if (snap.bootClassNames.has(clsKey)) continue;
        const initStatics: Array<[string, any, string]> | undefined = Object.prototype.hasOwnProperty.call(cls, "__gp_init_statics")
          ? cls.__gp_init_statics
          : undefined;
        if (!Array.isArray(initStatics)) continue;
        for (let i = 0; i < initStatics.length; i++) {
          const [k, orig, kind] = initStatics[i];
          if (kind === "phparray") {
            const fresh = new PhpArray();
            fresh.restoreRaw(orig.entries, orig.nextInt);
            cls[k] = fresh;
          } else if (kind === "array") {
            cls[k] = orig.slice();
          } else if (cls[k] !== orig) {
            cls[k] = orig;
          }
        }
      }
    }
    // 6. Restore hooks, callbacks, REST routes & did_action counts
    targetBridge.hooks.clear();
    for (const [tag, list] of snap.hookLists.entries()) {
      targetBridge.hooks.set(tag, list.slice());
    }
    if (targetBridge.callbacksById.size !== snap.callbackIds.size) {
      for (const id of Array.from(targetBridge.callbacksById.keys())) {
        if (!snap.callbackIds.has(id)) targetBridge.callbacksById.delete(id);
      }
    }
    if (targetBridge.restRoutes.size !== snap.restRouteIds.size) {
      for (const id of Array.from(targetBridge.restRoutes.keys())) {
        if (!snap.restRouteIds.has(id)) targetBridge.restRoutes.delete(id);
      }
    }
    targetBridge.didActionCounts.clear();
    for (const [tag, cnt] of snap.didActionCounts.entries()) {
      targetBridge.didActionCounts.set(tag, cnt);
    }
    targetBridge.filterStack.length = 0;
    if (targetCtx === ctx) {
      heapDirty = false;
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
      hooks: cachedBootHooks ?? base.hooks,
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
    let bootOpts = payload.options;
    let bootOptsVer = typeof payload.options_ver === "number" ? payload.options_ver : 0;
    if (!bootOpts && bridge.cfg.rpcUrl) {
      const meta = bridge.callHost("get_routing_meta", {});
      if (meta && typeof meta === "object") {
        bootOpts = meta.options ?? {};
        if (typeof meta.options_ver === "number") bootOptsVer = meta.options_ver;
        syncRemoteBridges(meta);
        if (typeof meta.routing_ver === "number" && meta.routing_ver > 0) lastRoutingVer = meta.routing_ver;
      }
    }
    bridge.seedOptions(bootOpts ?? {});
    if (bootOptsVer > 0) lastOptionsVer = bootOptsVer;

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
    try { ctx.callFn("do_action", ["wp_roles_init", ctx.callFn("wp_roles", [])]); } catch {}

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

    // Snapshot clean canonical post-after_setup_theme / pre-init heap BEFORE boot-time manifest
    // discovery so every incoming HTTP request runs init() with its real $_SERVER/$_COOKIE/$_GET/$_POST
    // and clean did_action() counts (identical to real WordPress PHP-FPM).
    const preInitSnap = snapshotBootHeap();

    // Only run boot-time init + rest_api_init manifest discovery during explicit `boot`/`warm` RPCs!
    // Secondary isolates warming lazily on a live request skip double-executing init/rest_api_init
    // (saving ~75% CPU fuel & latency; the live request immediately executes its own init/rest_api_init).
    if (payload.op === "boot" || payload.op === "warm") {
      try { ctx.callFn("do_action", ["init"]); } catch {}
      const preRestCbIds = new Set<string>(bridge.callbacksById.keys());
      try { ctx.callFn("do_action", ["rest_api_init"]); } catch {}
      // Record hooks added specifically by rest_api_init (e.g. rest_post_dispatch / Cart-Token / Nonce headers)
      // so live invoke_rest requests can re-attach them in O(1) without re-instantiating all REST controllers!
      bootRestHooks = [];
      const restRoots: any[] = [];
      for (const [tag, list] of bridge.hooks.entries()) {
        for (const rec of list) {
          if (!preRestCbIds.has(rec.id)) {
            bootRestHooks.push({ tag, rec });
            if (rec.cb instanceof PhpArray) restRoots.push(rec.cb.get(0));
          }
        }
      }
      bridge.pendingRedirect = null;
      bridge.pendingHeaders = {};
      ctx.responseHeaders.length = 0;
      ctx.responseStatusCode = 200;
      ctx.resetOutput();

      // Preserve all boot-discovered callback IDs & REST route IDs (so Go BaseHooks / REST can invoke them)
      // and snapshot newly created REST controller instances (so per-request caches like has_cart_token reset).
      preInitSnap.callbackIds = new Set(bridge.callbacksById.keys());
      preInitSnap.restRouteIds = new Set(bridge.restRoutes.keys());
      for (const rr of bridge.restRoutes.values()) {
        if (rr.cb instanceof PhpArray) restRoots.push(rr.cb.get(0));
        if (rr.permissionCb instanceof PhpArray) restRoots.push(rr.permissionCb.get(0));
      }
      // Capture full boot-discovered hooks (including init-registered hooks like wp_head & wpcf7_form_elements)
      // BEFORE restoreBootHeap resets bridge.hooks back to clean pre-init state for shared-nothing requests!
      cachedBootHooks = bridge.exportManifest().hooks;
      snapshotExtraObjects(preInitSnap, restRoots);
      restoreBootHeap(preInitSnap);
    }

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

    // 3. Snapshot clean post-boot state (Slice checkpoint + shared-nothing pre-init JS heap snapshot)
    if (typeof Slice !== "undefined" && typeof Slice.checkpoint === "function") {
      bootCheckpoint = Slice.checkpoint();
    }
    bootHeap = preInitSnap;
    booted = true;
  }

  function callableSignature(cb: any): string {
    if (typeof cb === "string") return "fn:" + cb.toLowerCase();
    if (cb instanceof PhpArray && cb.length >= 2) {
      const target = cb.get(0);
      const method = phpStr(cb.get(1)).toLowerCase();
      const cls =
        typeof target === "string"
          ? target.replace(/^\\+/, "").toLowerCase()
          : (target?.constructor?.__php_meta?.n || target?.constructor?.name || "").replace(/^\\+/, "").toLowerCase();
      return `m:${cls}::${method}`;
    }
    if (typeof cb === "function" && cb.name) return "cl:" + cb.name;
    return "";
  }

  let lastReqId = "";
  const reqFiredActions = new Set<string>();

  function resetPerRequest(payload: any) {
    ensureBooted(payload);
    const incomingReqId = typeof payload.req_id === "string" ? payload.req_id : "";
    const isSameRequest = incomingReqId !== "" && incomingReqId === lastReqId;
    if (!isSameRequest) {
      if (heapDirty) {
        if (bootCheckpoint !== null && typeof Slice !== "undefined" && typeof Slice.restore === "function") {
          Slice.restore(bootCheckpoint);
        }
        if (bootHeap !== null) {
          restoreBootHeap(bootHeap);
        }
      }
      lastReqId = incomingReqId;
      reqFiredActions.clear();
    }
    heapDirty = true;
    syncRemoteBridges(payload);
    ctx.resetOutput();
    bridge.reqId = incomingReqId;
    bridge.pendingRedirect = null;
    bridge.pendingHeaders = {};
    if (!isSameRequest) {
      ctx.responseHeaders.length = 0;
      ctx.responseStatusCode = 200;
      bridge.runtimeCache.clear();
      bridge.cacheMissKeys.clear();
      bridge.reqReadCache.clear();
      bridge.enqueuedStyles = [];
      bridge.enqueuedScripts = [];
      bridge.localizedScripts = [];
      bridge.inlineStyles.clear();
      bridge.inlineScripts.clear();
      bridge.adminMenus = [];
    }
    if (payload.rpc_url) bridge.cfg.rpcUrl = payload.rpc_url;
    if (payload.site_url) bridge.cfg.siteUrl = payload.site_url;
    if (payload.home_url) bridge.cfg.homeUrl = payload.home_url;
    const incomingOptsVer = typeof payload.options_ver === "number" ? payload.options_ver : 0;
    const incomingRoutingVer = typeof payload.routing_ver === "number" ? payload.routing_ver : 0;
    const needOptsPull = incomingOptsVer > 0 && incomingOptsVer !== lastOptionsVer && !payload.options;
    const needRoutingPull = incomingRoutingVer > 0 && incomingRoutingVer !== lastRoutingVer && !Array.isArray(payload.remote_hooks) && !Array.isArray(payload.remote_shortcodes);
    if ((needOptsPull || needRoutingPull) && bridge.cfg.rpcUrl) {
      const meta = bridge.callHost("get_routing_meta", {});
      if (meta && typeof meta === "object") {
        if (meta.options) {
          bridge.seedOptions(meta.options);
          if (typeof meta.options_ver === "number" && meta.options_ver > 0) lastOptionsVer = meta.options_ver;
        }
        syncRemoteBridges(meta);
        if (typeof meta.routing_ver === "number" && meta.routing_ver > 0) lastRoutingVer = meta.routing_ver;
      }
    }
    if (payload.options) {
      const incomingVer = incomingOptsVer > 0 ? incomingOptsVer : -1;
      if (incomingVer <= 0 || incomingVer !== lastOptionsVer) {
        bridge.seedOptions(payload.options);
        if (incomingVer > 0) lastOptionsVer = incomingVer;
      }
    }
    if (incomingRoutingVer > 0 && (Array.isArray(payload.remote_hooks) || Array.isArray(payload.remote_shortcodes))) {
      lastRoutingVer = incomingRoutingVer;
    }

    state.query = payload.query ?? null;
    state.posts = Array.isArray(payload.query?.Posts) ? payload.query.Posts.map((r: any) => new WP_Post(r)) : [];
    if (Array.isArray(payload.query?.Posts)) {
      for (const r of payload.query.Posts) {
        if (r && r.ID) bridge.reqReadCache.set(`post:${Number(r.ID)}`, r);
      }
    }
    state.postIdx = -1;
    state.currentPost = state.posts[0] ?? null;
    state.user = payload.user ?? null;
    state.isAdmin = Boolean(payload.is_admin);
    if (payload.is_ajax) {
      ctx.constants.set("DOING_AJAX", true);
    } else {
      ctx.constants.delete("DOING_AJAX");
    }
    if (payload.is_cron) {
      ctx.constants.set("DOING_CRON", true);
    } else {
      ctx.constants.delete("DOING_CRON");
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
    ctx.rawInputBody = phpStr(payload.raw_body ?? payload.request?.raw_body ?? "");
    const reqUri = typeof payload.url === "string" && payload.url ? payload.url : "/";
    const hostHeader = (payload.headers?.host || bridge.cfg.homeUrl.replace(/^https?:\/\//, "").replace(/\/.*$/, ""));
    const adminScript = payload.is_admin ? `/wp-admin/${phpStr(payload.pagenow || "admin.php")}` : "/index.php";
    const serverMap: Record<string, string> = {
      REQUEST_URI: reqUri,
      REQUEST_METHOD: payload.method || "GET",
      HTTP_HOST: hostHeader,
      SERVER_NAME: hostHeader.split(":")[0],
      SERVER_PORT: hostHeader.includes(":") ? hostHeader.split(":")[1] : "80",
      HTTPS: bridge.cfg.homeUrl.startsWith("https://") ? "on" : "",
      QUERY_STRING: reqUri.includes("?") ? reqUri.split("?")[1] : "",
      SCRIPT_NAME: adminScript,
      PHP_SELF: adminScript,
      REMOTE_ADDR: "127.0.0.1",
    };
    if (payload.headers && typeof payload.headers === "object") {
      for (const [hk, hv] of Object.entries(payload.headers)) {
        serverMap["HTTP_" + hk.toUpperCase().replace(/-/g, "_")] = phpStr(hv);
      }
    }
    if (payload.request?.headers && typeof payload.request.headers === "object") {
      for (const [hk, hv] of Object.entries(payload.request.headers)) {
        const key = "HTTP_" + hk.toUpperCase().replace(/-/g, "_");
        if (!serverMap[key]) serverMap[key] = phpStr(hv);
      }
    }
    ctx.setGlobal("_SERVER", PhpArray.from(serverMap));
  }

  // Lazy on-demand WP_ADMIN runtime context: WordPress plugins branch on `if (is_admin())`
  // during top-level require_once and plugins_loaded to include their admin controllers & menus.
  // Booting a dedicated isolated admin PhpContext ONLY on the first /wp-admin/ visit keeps
  // frontend boot fast and RAM lean while giving plugins 100% authentic WP_ADMIN execution!
  interface AdminRuntimeEnv {
    ctx: PhpContext;
    bridge: HostBridge;
    state: RequestState;
    bootHeap: HeapSnapshot;
    bootIncluded: Set<string>;
    lastOptionsVer: number;
    heapDirty: boolean;
  }
  let adminEnv: AdminRuntimeEnv | null = null;

  function ensureAdminEnv(payload: any): AdminRuntimeEnv {
    ensureBooted(payload);
    if (!adminEnv) {
      const aCtx = new PhpContext();
      const aBridge = new HostBridge({
        rpcUrl: payload.rpc_url || bridge.cfg.rpcUrl,
        token: expectedToken,
        siteUrl: payload.site_url || bridge.cfg.siteUrl,
        homeUrl: payload.home_url || bridge.cfg.homeUrl,
        themeSlug: bundle.themeSlug,
        parentThemeSlug: bundle.parentThemeSlug || bundle.themeSlug,
      });
      aBridge.moduleSlug = bridge.moduleSlug;
      const aState: RequestState = {
        query: null,
        posts: [],
        postIdx: -1,
        currentPost: null,
        user: payload.user ?? null,
        themeSlug: bundle.themeSlug,
        parentThemeSlug: bundle.parentThemeSlug || bundle.themeSlug,
        isAdmin: true,
      };
      installWordPressAPI(aCtx, aBridge, aState);
      aCtx.constants.set("WP_ADMIN", true);
      if (Array.isArray(bundle.vfsPaths) && bundle.vfsPaths.length > 0) {
        aCtx.registerVfsPaths(bundle.vfsPaths);
      }
      aCtx.lazyLoader = makeLazyLoader(aBridge);
      bundle.registerAll(aCtx);

      // Copy already-warm options cache from frontend bridge (or incoming payload)
      if (payload.options) {
        aBridge.seedOptions(payload.options);
      } else {
        const seedObj: Record<string, string> = {};
        for (const [k, v] of bridge.optionCache.entries()) seedObj[k] = v;
        aBridge.seedOptions(seedObj);
      }
      aCtx.setGlobal("pagenow", "admin.php");
      aCtx.setGlobal("typenow", "");
      aCtx.setGlobal("taxnow", "");
      aCtx.setGlobal("_SERVER", PhpArray.from({
        REQUEST_URI: "/wp-admin/admin.php",
        REQUEST_METHOD: "GET",
        HTTP_HOST: aBridge.cfg.homeUrl.replace(/^https?:\/\//, "").replace(/\/.*$/, ""),
        SCRIPT_NAME: "/wp-admin/admin.php",
        PHP_SELF: "/wp-admin/admin.php",
        REMOTE_ADDR: "127.0.0.1",
      }));

      for (const p of bundle.pluginEntries) {
        aBridge.currentSource = `slicevm:plugin:${p.slug}`;
        try {
          aCtx.requireFile(p.entry, true, true);
        } catch (e) {
          if (!(e instanceof PhpExitSignal)) {
            // Non-fatal plugin admin boot isolation
          }
        }
      }
      try { aCtx.callFn("do_action", ["plugins_loaded"]); } catch {}
      try { aCtx.callFn("do_action", ["wp_roles_init", aCtx.callFn("wp_roles", [])]); } catch {}
      try { aCtx.callFn("do_action", ["setup_theme"]); } catch {}
      try { aCtx.callFn("do_action", ["after_setup_theme"]); } catch {}
      aCtx.resetOutput();
      aBridge.pendingRedirect = null;
      aBridge.pendingHeaders = {};
      aCtx.responseHeaders.length = 0;
      aCtx.responseStatusCode = 200;

      adminEnv = {
        ctx: aCtx,
        bridge: aBridge,
        state: aState,
        bootHeap: snapshotBootHeap(aCtx, aBridge),
        bootIncluded: new Set(aCtx.included),
        lastOptionsVer: typeof payload.options_ver === "number" ? payload.options_ver : lastOptionsVer,
        heapDirty: false,
      };
    }

    const env = adminEnv;
    if (env.heapDirty) {
      restoreBootHeap(env.bootHeap, env.ctx, env.bridge);
      if (env.ctx.included.size !== env.bootIncluded.size) {
        for (const f of Array.from(env.ctx.included)) {
          if (!env.bootIncluded.has(f)) env.ctx.included.delete(f);
        }
      }
      env.heapDirty = false;
    }
    env.heapDirty = true;
    env.ctx.resetOutput();
    env.ctx.responseHeaders.length = 0;
    env.ctx.responseStatusCode = 200;
    env.bridge.reqId = typeof payload.req_id === "string" ? payload.req_id : "";
    env.bridge.pendingRedirect = null;
    env.bridge.pendingHeaders = {};
    env.bridge.runtimeCache.clear();
    env.bridge.cacheMissKeys.clear();
    env.bridge.reqReadCache.clear();
    env.bridge.enqueuedStyles = [];
    env.bridge.enqueuedScripts = [];
    env.bridge.localizedScripts = [];
    env.bridge.inlineStyles.clear();
    env.bridge.inlineScripts.clear();
    env.bridge.adminMenus = [];
    env.bridge.removedMenus.clear();
    env.bridge.removedSubmenus.clear();

    if (payload.rpc_url) env.bridge.cfg.rpcUrl = payload.rpc_url;
    if (payload.site_url) env.bridge.cfg.siteUrl = payload.site_url;
    if (payload.home_url) env.bridge.cfg.homeUrl = payload.home_url;

    const incomingOptsVer = typeof payload.options_ver === "number" ? payload.options_ver : 0;
    if (payload.options) {
      env.bridge.seedOptions(payload.options);
      if (incomingOptsVer > 0) env.lastOptionsVer = incomingOptsVer;
    } else if (incomingOptsVer > 0 && incomingOptsVer !== env.lastOptionsVer && env.bridge.cfg.rpcUrl) {
      const meta = env.bridge.callHost("get_routing_meta", {});
      if (meta && meta.options) {
        env.bridge.seedOptions(meta.options);
        if (typeof meta.options_ver === "number") env.lastOptionsVer = meta.options_ver;
      }
    }

    env.state.isAdmin = true;
    env.state.user = payload.user ?? null;
    env.ctx.setGlobal("_GET", PhpArray.from(payload.get ?? {}));
    env.ctx.setGlobal("_POST", PhpArray.from(payload.post ?? {}));
    env.ctx.setGlobal("_COOKIE", PhpArray.from(payload.cookies ?? {}));
    env.ctx.setGlobal("_REQUEST", PhpArray.from({ ...(payload.get ?? {}), ...(payload.post ?? {}) }));
    env.ctx.rawInputBody = phpStr(payload.raw_body ?? "");
    const pagenow = phpStr(payload.pagenow || "admin.php");
    const reqUri = typeof payload.url === "string" && payload.url ? payload.url : `/wp-admin/${pagenow}`;
    const hostHeader = payload.headers?.host || env.bridge.cfg.homeUrl.replace(/^https?:\/\//, "").replace(/\/.*$/, "");
    const srvMap: Record<string, string> = {
      REQUEST_URI: reqUri,
      REQUEST_METHOD: payload.method || "GET",
      HTTP_HOST: hostHeader,
      SERVER_NAME: hostHeader.split(":")[0],
      SERVER_PORT: hostHeader.includes(":") ? hostHeader.split(":")[1] : "80",
      HTTPS: env.bridge.cfg.homeUrl.startsWith("https://") ? "on" : "",
      QUERY_STRING: reqUri.includes("?") ? reqUri.split("?")[1] : "",
      SCRIPT_NAME: `/wp-admin/${pagenow}`,
      PHP_SELF: `/wp-admin/${pagenow}`,
      REMOTE_ADDR: "127.0.0.1",
    };
    if (payload.headers && typeof payload.headers === "object") {
      for (const [hk, hv] of Object.entries(payload.headers)) {
        srvMap["HTTP_" + hk.toUpperCase().replace(/-/g, "_")] = phpStr(hv);
      }
    }
    env.ctx.setGlobal("_SERVER", PhpArray.from(srvMap));
    return env;
  }

  function drainResponseMeta(targetCtx: PhpContext = ctx, targetBridge: HostBridge = bridge) {
    const drainedHeaders = targetCtx.responseHeaders.splice(0, targetCtx.responseHeaders.length);
    const status = targetCtx.responseStatusCode;
    const out: Record<string, any> = {
      redirect: targetBridge.pendingRedirect,
      headers: targetBridge.pendingHeaders,
      response_headers: drainedHeaders,
      status_code: status,
    };
    if (targetBridge.enqueuedStyles.length > 0) {
      out.enqueued_styles = targetBridge.enqueuedStyles.splice(0, targetBridge.enqueuedStyles.length);
    }
    if (targetBridge.enqueuedScripts.length > 0) {
      out.enqueued_scripts = targetBridge.enqueuedScripts.splice(0, targetBridge.enqueuedScripts.length);
    }
    if (targetBridge.localizedScripts.length > 0) {
      out.localized_scripts = targetBridge.localizedScripts.splice(0, targetBridge.localizedScripts.length);
    }
    if (targetBridge.inlineStyles.size > 0) {
      const m: Record<string, string[]> = {};
      for (const [k, v] of targetBridge.inlineStyles.entries()) m[k] = v.slice();
      targetBridge.inlineStyles.clear();
      out.inline_styles = m;
    }
    if (targetBridge.inlineScripts.size > 0) {
      const m: Record<string, { before: string[]; after: string[] }> = {};
      for (const [k, v] of targetBridge.inlineScripts.entries()) {
        m[k] = { before: v.before.slice(), after: v.after.slice() };
      }
      targetBridge.inlineScripts.clear();
      out.inline_scripts = m;
    }
    return out;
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

          case "invoke_hook_batch": {
            resetPerRequest(payload);
            const hookTag = typeof payload.hook === "string" ? payload.hook : "";
            if (hookTag === "shutdown" && reqFiredActions.has("__rest_shutdown_done")) {
              return jsonResponse({ ok: true, value: payload.value, output: "", exited: false, ...drainResponseMeta() });
            }
            const cbIds: string[] = Array.isArray(payload.callback_ids) ? payload.callback_ids : [];
            const isAction = Boolean(payload.is_action);
            const baseArgs = Array.isArray(payload.args) ? payload.args : [];
            let curVal: any = payload.value;
            let didExit = false;
            if (isAction && hookTag && !reqFiredActions.has(hookTag)) {
              reqFiredActions.add(hookTag);
              bridge.didActionCounts.set(hookTag, (bridge.didActionCounts.get(hookTag) ?? 0) + 1);
            }
            const ranIds = new Set<string>();
            for (const cbId of cbIds) {
              const rec = bridge.callbacksById.get(cbId);
              if (!rec) continue;
              const tag = hookTag || rec.tag;
              const liveList = bridge.hooks.get(tag) ?? [];
              let liveRec = liveList.find((r) => r.id === rec.id);
              if (!liveRec) {
                const sig = callableSignature(rec.cb);
                if (sig) liveRec = liveList.find((r) => callableSignature(r.cb) === sig);
              }
              if (!liveRec) continue;
              ranIds.add(liveRec.id);
              const callArgs = isAction ? baseArgs : [curVal, ...baseArgs];
              try {
                const r = ctx.callCallable(liveRec.cb, callArgs.slice(0, Math.max(isAction ? 0 : 1, liveRec.acceptedArgs)));
                if (!isAction && r !== undefined) curVal = r;
              } catch (e) {
                if (e instanceof PhpExitSignal) {
                  didExit = true;
                  break;
                }
                throw e;
              }
              if (bridge.pendingRedirect) break;
            }
            // Also execute callbacks dynamically registered during this request (e.g. during template_redirect/wp)
            const dynErrors: string[] = [];
            if (
              (hookTag === "shutdown" ||
                hookTag === "wp_enqueue_scripts" ||
                hookTag === "wp_head" ||
                hookTag === "wp_footer" ||
                hookTag === "body_class") &&
              !reqFiredActions.has(`__dyn_${hookTag}`)
            ) {
              reqFiredActions.add(`__dyn_${hookTag}`);
              const bootIds = bootHeap?.callbackIds;
              for (const dyn of (bridge.hooks.get(hookTag) ?? []).slice()) {
                if (ranIds.has(dyn.id) || (bootIds && bootIds.has(dyn.id))) continue;
                const callArgs = isAction ? baseArgs : [curVal, ...baseArgs];
                try {
                  const r = ctx.callCallable(dyn.cb, callArgs.slice(0, Math.max(isAction ? 0 : 1, dyn.acceptedArgs)));
                  if (!isAction && r !== undefined) curVal = r;
                } catch (e: any) {
                  if (!(e instanceof PhpExitSignal)) {
                    dynErrors.push(`ERR:${hookTag}:${callableSignature(dyn.cb) || dyn.id}:${e?.message ?? String(e)}`);
                  }
                }
              }
            }
            const plain = curVal !== undefined ? (curVal instanceof PhpArray ? curVal.toPlain() : curVal) : payload.value;
            const outText = ctx.flushRootOutput();
            const meta = drainResponseMeta();
            if (didExit) {
              try { ctx.callFn("do_action", ["shutdown"]); } catch {}
              const lateMeta = drainResponseMeta();
              meta.response_headers.push(...lateMeta.response_headers);
              Object.assign(meta.headers, lateMeta.headers);
            }
            return jsonResponse({
              ok: true,
              value: plain,
              output: outText,
              exited: didExit,
              ...(dynErrors.length > 0 ? { prof: dynErrors } : {}),
              ...meta,
            });
          }

          case "invoke_hook": {
            resetPerRequest(payload);
            const rec = bridge.callbacksById.get(payload.callback_id);
            if (!rec) return jsonResponse({ ok: true, value: payload.value, output: "", ...drainResponseMeta() });
            const hookTag = typeof payload.hook === "string" && payload.hook ? payload.hook : rec.tag;
            if (hookTag === "shutdown" && reqFiredActions.has("__rest_shutdown_done")) {
              return jsonResponse({ ok: true, value: payload.value, output: "", exited: false, ...drainResponseMeta() });
            }
            const liveList = bridge.hooks.get(hookTag) ?? [];
            let liveRec = liveList.find((r) => r.id === rec.id);
            if (!liveRec) {
              const sig = callableSignature(rec.cb);
              if (sig) {
                liveRec = liveList.find((r) => callableSignature(r.cb) === sig);
              }
            }
            if (!liveRec) {
              return jsonResponse({ ok: true, value: payload.value, output: "", ...drainResponseMeta() });
            }
            if (payload.is_action && hookTag && !reqFiredActions.has(hookTag)) {
              reqFiredActions.add(hookTag);
              bridge.didActionCounts.set(hookTag, (bridge.didActionCounts.get(hookTag) ?? 0) + 1);
            }
            const args = payload.is_action
              ? (Array.isArray(payload.args) ? payload.args : [])
              : [payload.value, ...(Array.isArray(payload.args) ? payload.args : [])];
            let res: any = payload.value;
            let didExit = false;
            try {
              res = ctx.callCallable(liveRec.cb, args.slice(0, Math.max(payload.is_action ? 0 : 1, liveRec.acceptedArgs)));
            } catch (e) {
              if (e instanceof PhpExitSignal) {
                didExit = true;
              } else {
                throw e;
              }
            }
            // Also execute dynamically registered request-time hooks (e.g. shutdown, wp_enqueue_scripts, wp_head, wp_footer, body_class)
            const dynErrors: string[] = [];
            if (
              (hookTag === "shutdown" ||
                hookTag === "wp_enqueue_scripts" ||
                hookTag === "wp_head" ||
                hookTag === "wp_footer" ||
                hookTag === "body_class") &&
              !reqFiredActions.has(`__dyn_${hookTag}`)
            ) {
              reqFiredActions.add(`__dyn_${hookTag}`);
              const bootIds = bootHeap?.callbackIds;
              for (const dyn of (bridge.hooks.get(hookTag) ?? []).slice()) {
                if (dyn.id === liveRec.id || (bootIds && bootIds.has(dyn.id))) continue;
                const dynArgs = payload.is_action
                  ? (Array.isArray(payload.args) ? payload.args : [])
                  : [res, ...(Array.isArray(payload.args) ? payload.args : [])];
                try {
                  const r = ctx.callCallable(dyn.cb, dynArgs.slice(0, Math.max(payload.is_action ? 0 : 1, dyn.acceptedArgs)));
                  if (!payload.is_action && r !== undefined) res = r;
                } catch (e: any) {
                  if (!(e instanceof PhpExitSignal)) {
                    dynErrors.push(`ERR:${hookTag}:${callableSignature(dyn.cb) || dyn.id}:${e?.message ?? String(e)}`);
                  }
                }
              }
            }
            const plain = res !== undefined ? (res instanceof PhpArray ? res.toPlain() : res) : payload.value;
            const outText = ctx.flushRootOutput();
            const meta = drainResponseMeta();
            if (didExit) {
              try { ctx.callFn("do_action", ["shutdown"]); } catch {}
              const lateMeta = drainResponseMeta();
              meta.response_headers.push(...lateMeta.response_headers);
              Object.assign(meta.headers, lateMeta.headers);
            }
            return jsonResponse({
              ok: true,
              value: plain,
              output: outText,
              exited: didExit,
              ...(dynErrors.length > 0 ? { prof: dynErrors } : {}),
              ...meta,
            });
          }

          case "render_template": {
            resetPerRequest(payload);
            try {
              // Run ONLY local theme wp_enqueue_scripts callbacks if Go Core did not already run them
              // for this request (Go Core already dispatched plugin wp_enqueue_scripts prior to render_template).
              if (!reqFiredActions.has("wp_enqueue_scripts")) {
                reqFiredActions.add("wp_enqueue_scripts");
                bridge.didActionCounts.set("wp_enqueue_scripts", (bridge.didActionCounts.get("wp_enqueue_scripts") ?? 0) + 1);
                for (const rec of (bridge.hooks.get("wp_enqueue_scripts") ?? []).slice()) {
                  ctx.callCallable(rec.cb, []);
                }
              }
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
            if ((bridge.didActionCounts.get("init") ?? 0) === 0) {
              try { ctx.callFn("do_action", ["init"]); } catch {}
            }
            const cb = bridge.shortcodes.get(payload.tag);
            if (!cb) return jsonResponse({ ok: true, html: "", ...drainResponseMeta() });
            const res = ctx.callCallable(cb, [PhpArray.from(payload.atts ?? {}), payload.inner ?? "", payload.tag]);
            const echoed = ctx.flushRootOutput();
            return jsonResponse({ ok: true, html: echoed + phpStr(res), ...drainResponseMeta() });
          }

          case "invoke_rest": {
            resetPerRequest(payload);
            // Ensure init has fired on this isolate for the current request so request-scoped
            // services/sessions are initialized, then reuse boot-cached REST route controllers &
            // rest_api_init hooks in O(1) (falling back to full rest_api_init only for dynamic routes).
            if ((bridge.didActionCounts.get("init") ?? 0) === 0) {
              try { ctx.callFn("do_action", ["init"]); } catch {}
            }
            if ((bridge.didActionCounts.get("rest_api_init") ?? 0) === 0) {
              if (bridge.restRoutes.has(payload.callback_id)) {
                bridge.didActionCounts.set("rest_api_init", 1);
                for (let i = 0; i < bootRestHooks.length; i++) {
                  const { tag, rec } = bootRestHooks[i];
                  const list = bridge.hooks.get(tag) ?? [];
                  if (!list.some((r) => r.id === rec.id)) {
                    list.push(rec);
                    list.sort((a, b) => a.priority - b.priority);
                    bridge.hooks.set(tag, list);
                  }
                }
              } else {
                try { ctx.callFn("do_action", ["rest_api_init", ctx.callFn("rest_get_server")]); } catch {}
              }
            }
            const route = bridge.restRoutes.get(payload.callback_id);
            if (!route) return jsonResponse({ ok: false, error: "rest callback not found" }, 404);
            const ReqCls = ctx.getClass("WP_REST_Request", false);
            const wpReq = ReqCls ? new ReqCls(payload.request?.method ?? "GET", payload.request?.route ?? "") : {};
            if (typeof wpReq.set_url_params === "function") wpReq.set_url_params(payload.request?.params ?? {});
            if (typeof wpReq.set_query_params === "function") wpReq.set_query_params(payload.request?.query ?? {});
            if (typeof wpReq.set_body_params === "function") wpReq.set_body_params(payload.request?.body ?? {});
            if (typeof wpReq.set_body === "function" && payload.request?.raw_body) wpReq.set_body(payload.request.raw_body);
            if (typeof wpReq.set_headers === "function") wpReq.set_headers(payload.request?.headers ?? {});
            if (route.args && typeof wpReq.set_default_params === "function") {
              const defs = new PhpArray();
              for (const [ak, av] of PhpArray.from(route.args).entries()) {
                const spec = av instanceof PhpArray ? av : null;
                if (spec && spec.has("default")) defs.set(ak, spec.get("default"));
              }
              if (defs.length > 0) wpReq.set_default_params(defs);
            }
            const RespCls = ctx.getClass("WP_REST_Response", false);
            const ErrCls = ctx.getClass("WP_Error", false);
            let rawRes: any = null;
            let allowed = true;
            if (route.permissionCb) {
              const perm = ctx.callCallable(route.permissionCb, [wpReq]);
              if (ErrCls && perm instanceof ErrCls) {
                rawRes = perm;
                allowed = false;
              } else if (perm === false || perm === null || perm === 0 || perm === "") {
                const code = ctx.callFn("rest_authorization_required_code");
                rawRes = ErrCls ? new ErrCls("rest_forbidden", "Sorry, you are not allowed to do that.", PhpArray.from({ status: code })) : { code: "rest_forbidden", status: code };
                allowed = false;
              }
            }
            if (allowed) {
              rawRes = ctx.callCallable(route.cb, [wpReq]);
            }
            let ensured = ctx.callFn("rest_ensure_response", [rawRes]);
            ensured = ctx.callFn("apply_filters", ["rest_post_dispatch", ensured, ctx.callFn("rest_get_server"), wpReq]);
            let status = 200;
            let data: any = ensured;
            if (RespCls && ensured instanceof RespCls) {
              status = Number(ensured.get_status?.() ?? 200) || 200;
              data = ensured.get_data?.();
              const hdrs = ensured.get_headers?.();
              if (hdrs instanceof PhpArray) {
                for (const [hk, hv] of hdrs.entries()) {
                  bridge.pendingHeaders[phpStr(hk)] = phpStr(hv);
                }
              }
            } else if (ErrCls && ensured instanceof ErrCls) {
              const code = ensured.get_error_code?.() || "rest_error";
              const msg = ensured.get_error_message?.() || "REST error";
              const errDataRaw = ensured.error_data?.[code];
              const errData = errDataRaw instanceof PhpArray ? errDataRaw.toPlain() : errDataRaw;
              status = Number(errData?.status ?? 400) || 400;
              data = { code, message: msg, data: errData ?? { status } };
            }
            const plain = data instanceof PhpArray ? data.toPlain() : data;
            const meta = drainResponseMeta();
            // Fire dynamically-registered in-sandbox shutdown hooks (e.g. session/cart persistence) before returning!
            try { ctx.callFn("do_action", ["shutdown"]); } catch {}
            reqFiredActions.add("shutdown");
            reqFiredActions.add("__dyn_shutdown");
            reqFiredActions.add("__rest_shutdown_done");
            const lateMeta = drainResponseMeta();
            meta.response_headers.push(...lateMeta.response_headers);
            Object.assign(meta.headers, lateMeta.headers);
            return jsonResponse({ ok: true, status, data: plain, ...meta });
          }

          case "invoke_cron": {
            resetPerRequest({ ...payload, is_cron: true });
            if ((bridge.didActionCounts.get("init") ?? 0) === 0) {
              try { ctx.callFn("do_action", ["init"]); } catch {}
            }
            const hookName = phpStr(payload.hook ?? "");
            const args = Array.isArray(payload.args) ? payload.args : [];
            if (hookName) {
              ctx.callFn("do_action", [hookName, ...args]);
            }
            try { ctx.callFn("do_action", ["shutdown"]); } catch {}
            return jsonResponse({ ok: true, output: ctx.flushRootOutput(), ...drainResponseMeta() });
          }

          case "discover_admin_menus": {
            const env = ensureAdminEnv({ ...payload, pagenow: "index.php", url: "/wp-admin/index.php" });
            const aCtx = env.ctx;
            const aBridge = env.bridge;
            aCtx.setGlobal("pagenow", "index.php");
            aCtx.setGlobal("typenow", "");
            aCtx.setGlobal("taxnow", "");
            aCtx.setGlobal("hook_suffix", "index.php");
            aCtx.callFn("set_current_screen", ["dashboard"]);
            try {
              if ((aBridge.didActionCounts.get("init") ?? 0) === 0) {
                aCtx.callFn("do_action", ["init"]);
              }
              if ((aBridge.didActionCounts.get("wp_loaded") ?? 0) === 0) {
                aCtx.callFn("do_action", ["wp_loaded"]);
              }
              aCtx.callFn("do_action", ["admin_menu"]);
            } catch (e) {
              if (!(e instanceof PhpExitSignal)) throw e;
            }
            const visibleMenus = aBridge.adminMenus.filter((m) => {
              if (!m.parentSlug && aBridge.removedMenus.has(m.slug)) return false;
              if (m.parentSlug && aBridge.removedSubmenus.has(`${m.parentSlug}\x00${m.slug}`)) return false;
              return true;
            });
            // Honor WordPress custom_menu_order / menu_order filters if registered
            try {
              if (aCtx.callFn("apply_filters", ["custom_menu_order", false])) {
                const topSlugs = visibleMenus.filter((m) => !m.parentSlug).map((m) => m.slug);
                const ordered = aCtx.callFn("apply_filters", ["menu_order", PhpArray.from(topSlugs)]);
                if (ordered instanceof PhpArray && ordered.length > 0) {
                  const orderIdx = new Map<string, number>();
                  let idx = 0;
                  for (const s of ordered.values()) orderIdx.set(phpStr(s), idx++);
                  for (const m of visibleMenus) {
                    if (!m.parentSlug && orderIdx.has(m.slug)) {
                      m.position = 26 + (orderIdx.get(m.slug)! * 0.5);
                    }
                  }
                }
              }
            } catch {}
            const menus = visibleMenus.map((m) => ({
              parent_slug: m.parentSlug,
              title: m.title,
              menu_title: m.menuTitle,
              capability: m.capability,
              slug: m.slug,
              icon: m.icon,
              position: m.position,
              hook_suffix: m.hookSuffix,
              has_callback: Boolean(m.cb),
            }));
            return jsonResponse({ ok: true, admin_menus: menus });
          }

          case "invoke_admin_notices": {
            resetPerRequest({ ...payload, is_admin: true });
            ctx.setGlobal("pagenow", phpStr(payload.pagenow || "index.php"));
            if ((bridge.didActionCounts.get("init") ?? 0) === 0) {
              try { ctx.callFn("do_action", ["init"]); } catch {}
            }
            ctx.callFn("do_action", ["admin_head"]);
            ctx.callFn("do_action", ["admin_notices"]);
            return jsonResponse({
              ok: true,
              html: ctx.flushRootOutput(),
              admin_menus: bridge.adminMenus.map((m) => ({
                parent_slug: m.parentSlug,
                title: m.title,
                menu_title: m.menuTitle,
                capability: m.capability,
                slug: m.slug,
                icon: m.icon,
                position: m.position,
                hook_suffix: m.hookSuffix,
                has_callback: Boolean(m.cb),
              })),
            });
          }

          case "invoke_admin_page": {
            const env = ensureAdminEnv(payload);
            const aCtx = env.ctx;
            const aBridge = env.bridge;
            const slug = phpStr(payload.page_slug ?? "");
            const pagenow = phpStr(payload.pagenow || "admin.php");
            aCtx.setGlobal("pagenow", pagenow);
            aCtx.setGlobal("plugin_page", slug);
            aCtx.setGlobal("typenow", phpStr(payload.get?.post_type ?? ""));
            aCtx.setGlobal("taxnow", phpStr(payload.get?.taxonomy ?? ""));
            let headHtml = "";
            let noticesHtml = "";
            let bodyHtml = "";
            let footerHtml = "";
            let didExit = false;
            let menu: any = null;
            let hookSuffix = `toplevel_page_${slug}`;

            const expandAssets = <T extends { handle: string; deps?: string[]; inFooter?: boolean }>(
              enqueued: T[],
              registered: Map<string, T>,
            ): T[] => {
              const out: T[] = [];
              const seen = new Set<string>();
              const visiting = new Set<string>();
              const forceHead = new Set<string>();
              // First pass: if any head script depends on a handle, mark that handle & its deps as head-required
              const markHead = (h: string) => {
                if (forceHead.has(h)) return;
                forceHead.add(h);
                const reg = registered.get(h);
                if (reg?.deps) {
                  for (const d of reg.deps) markHead(d);
                }
              };
              for (const item of enqueued) {
                if (!item.inFooter) markHead(item.handle);
              }
              const visit = (item: T) => {
                if (seen.has(item.handle) || visiting.has(item.handle)) return;
                visiting.add(item.handle);
                for (const dep of item.deps ?? []) {
                  const regDep = registered.get(dep);
                  if (regDep) visit(regDep);
                }
                visiting.delete(item.handle);
                seen.add(item.handle);
                if ("inFooter" in item && forceHead.has(item.handle) && item.inFooter) {
                  out.push({ ...item, inFooter: false });
                } else {
                  out.push(item);
                }
              };
              for (const item of enqueued) visit(item);
              return out;
            };

            const serializeAdminResult = () => {
              const inlineStylesObj: Record<string, string[]> = {};
              for (const [k, v] of aBridge.inlineStyles.entries()) inlineStylesObj[k] = v;
              const inlineScriptsObj: Record<string, { before: string[]; after: string[] }> = {};
              for (const [k, v] of aBridge.inlineScripts.entries()) inlineScriptsObj[k] = v;
              const resolvedStyles = expandAssets(aBridge.enqueuedStyles, aBridge.registeredStyles);
              const resolvedScripts = expandAssets(aBridge.enqueuedScripts, aBridge.registeredScripts);
              return {
                ok: true,
                found: Boolean(menu && (menu.cb || (aBridge.hooks.get(hookSuffix)?.length ?? 0) > 0)),
                title: menu?.title || menu?.menuTitle || slug,
                menu_title: menu?.menuTitle || slug,
                capability: menu?.capability || "manage_options",
                hook_suffix: hookSuffix,
                html: bodyHtml,
                notices_html: noticesHtml,
                head_html: headHtml,
                footer_html: footerHtml,
                styles: resolvedStyles,
                scripts: resolvedScripts,
                inline_styles: inlineStylesObj,
                inline_scripts: inlineScriptsObj,
                localized: aBridge.localizedScripts,
                exited: didExit,
                ...drainResponseMeta(aCtx, aBridge),
              };
            };

            try {
              if ((aBridge.didActionCounts.get("init") ?? 0) === 0) {
                aCtx.callFn("do_action", ["init"]);
              }
              if ((aBridge.didActionCounts.get("wp_loaded") ?? 0) === 0) {
                aCtx.callFn("do_action", ["wp_loaded"]);
              }
              aCtx.callFn("do_action", ["admin_menu"]);
              // Match exact slug, query-carrying slug (e.g. `wc-admin&path=/extensions`), or base slug prefix
              const reqPath = phpStr(payload.get?.path ?? "");
              const slugWithPath = reqPath ? `${slug}&path=${reqPath}` : "";
              const findMenu = (pred: (m: any) => boolean) =>
                aBridge.adminMenus.find((m) => pred(m) && Boolean(m.cb)) ||
                aBridge.adminMenus.find((m) => pred(m)) ||
                null;
              menu =
                (slugWithPath ? findMenu((m) => m.slug === slugWithPath) : null) ||
                findMenu((m) => m.slug === slug) ||
                findMenu((m) => m.slug.startsWith(`${slug}&`)) ||
                null;
              if (!menu) {
                return jsonResponse(serializeAdminResult());
              }
              hookSuffix = menu.hookSuffix || `toplevel_page_${slug}`;
              const hasHookCbs = (aBridge.hooks.get(hookSuffix)?.length ?? 0) > 0;
              if (!menu.cb && !hasHookCbs) {
                return jsonResponse(serializeAdminResult());
              }
              aCtx.setGlobal("hook_suffix", hookSuffix);
              aCtx.setGlobal("page_hook", hookSuffix);
              aCtx.setGlobal("title", menu.title || menu.menuTitle || slug);
              aCtx.setGlobal("parent_file", menu.parentSlug || menu.slug);
              aCtx.callFn("set_current_screen", [hookSuffix]);

              // admin_init + load-{hook_suffix}: plugins process POST form saves, redirects, and table setup here
              aCtx.callFn("do_action", ["admin_init"]);
              if (aBridge.pendingRedirect) {
                try { aCtx.callFn("do_action", ["shutdown"]); } catch {}
                return jsonResponse(serializeAdminResult());
              }
              aCtx.callFn("do_action", [`load-${hookSuffix}`]);
              if (aBridge.pendingRedirect) {
                try { aCtx.callFn("do_action", ["shutdown"]); } catch {}
                return jsonResponse(serializeAdminResult());
              }

              // Discard stray output from boot/init hooks before rendering the admin screen
              aCtx.resetOutput();
              aCtx.callFn("do_action", ["admin_enqueue_scripts", hookSuffix]);
              aCtx.callFn("do_action", ["admin_head"]);
              aCtx.callFn("do_action", [`admin_head-${hookSuffix}`]);
              headHtml = aCtx.flushRootOutput();

              aCtx.callFn("do_action", ["admin_notices"]);
              aCtx.callFn("do_action", ["all_admin_notices"]);
              noticesHtml = aCtx.flushRootOutput();

              if (menu.cb) {
                aCtx.callCallable(menu.cb, []);
              }
              if ((aBridge.hooks.get(hookSuffix)?.length ?? 0) > 0) {
                aCtx.callFn("do_action", [hookSuffix]);
              }
              bodyHtml = aCtx.flushRootOutput();

              aCtx.callFn("do_action", ["admin_footer", ""]);
              aCtx.callFn("do_action", ["admin_print_footer_scripts"]);
              footerHtml = aCtx.flushRootOutput();
            } catch (e) {
              if (e instanceof PhpExitSignal) {
                didExit = true;
                const remaining = aCtx.flushRootOutput();
                if (remaining) bodyHtml += remaining;
              } else {
                throw e;
              }
            }
            try { aCtx.callFn("do_action", ["shutdown"]); } catch {}
            return jsonResponse(serializeAdminResult());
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
            exited: true,
            ...drainResponseMeta(),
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
