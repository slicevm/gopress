/**
 * GoPress SliceVM MicroVM Worker Entrypoint
 * Packed together with @gopress/php-rt, @gopress/wp-sdk, and transpiled WordPress
 * themes & plugins into a single Zero-Stat BLAKE3 .cas archive via `slice pack`.
 */

import { DirtyTracker, PhpArray, PhpContext, PhpExitSignal, compileLazyModule, createDirtyTracker, isJsIntrinsic, phpStr, setActiveDirtyTracker } from "../php-rt/context.ts";
import { jsProfOn, profFormat, profNow, profReset } from "../php-rt/prof.ts";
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
  inlineMods?: Record<string, string>;
  registerAll(ctx: PhpContext): void;
}

export function createGoPressWorker(bundle: BundleDescriptor, explicitToken?: string) {
  const expectedToken = explicitToken ?? (typeof process !== "undefined" ? (process?.env?.GOPRESS_BRIDGE_ID ?? "") : "");
  const ctx = new PhpContext();
  const frontDirtyTracker = createDirtyTracker();
  setActiveDirtyTracker(frontDirtyTracker);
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
  const prefetchedLazyCode = new Map<string, string>();
  if (bundle.inlineMods && typeof bundle.inlineMods === "object") {
    for (const [k, v] of Object.entries(bundle.inlineMods)) {
      if (typeof v === "string") prefetchedLazyCode.set(k, v);
    }
  }
  const makeLazyLoader = (b: HostBridge) => (vfsPath: string) => {
    const cached = compiledLazyCache.get(vfsPath);
    if (cached !== undefined) return cached;
    let code = prefetchedLazyCode.get(vfsPath);
    if (code !== undefined) {
      prefetchedLazyCode.delete(vfsPath);
    } else {
      const res = b.callHost("load_lazy_module", { path: vfsPath, prefetch: true });
      if (res && typeof res.code === "string") {
        code = res.code;
        if (res.extra && typeof res.extra === "object") {
          for (const [k, v] of Object.entries(res.extra)) {
            if (typeof v === "string" && !compiledLazyCache.has(k) && !prefetchedLazyCode.has(k)) {
              prefetchedLazyCode.set(k, v);
            }
          }
        }
      }
    }
    if (typeof code === "string") {
      try {
        const fn = compileLazyModule(code);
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
    included: Set<string>;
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
  const frontPostInitHeaps = new Map<number, { snap: HeapSnapshot; routingVer: number }>();
  let frontActiveSnap: string = "boot";
  const isFrontPostInitActive = () => frontActiveSnap.startsWith("post_init:");
  let bootRestHooks: Array<{ tag: string; rec: any }> = [];
  let bootErrors: string[] = [];
  let cachedBootHooks: Array<{ id: string; tag: string; priority: number; accepted_args: number; source: string }> | null = null;
  let heapDirty = false;

  function scanReachableIntoSnap(snap: HeapSnapshot, roots: any[], seenObj: Set<any>, seenArr: Set<any>, targetCtx: PhpContext = ctx): void {
    const queue: any[] = [];
    const enqueue = (v: any) => {
      if (v === null || v === undefined || (typeof v !== "object" && typeof v !== "function")) return;
      if (isJsIntrinsic(v)) return;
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

    const skipFuncProps = new Set(["length", "name", "prototype", "arguments", "caller", "__php_props", "__php_meta", "__php_byref", "__gp_tracked", "__gp_io_cache"]);
    for (let qi = 0; qi < queue.length; qi++) {
      const obj = queue[qi];
      const isFn = typeof obj === "function";
      const keySet = new Set<string>();
      const propsList: Array<[string, any]> = [];
      const ownNames = Object.getOwnPropertyNames(obj);
      for (let ki = 0; ki < ownNames.length; ki++) {
        const k = ownNames[ki];
        if (k === "__gp_tracked") continue;
        keySet.add(k);
        if (isFn) {
          if (skipFuncProps.has(k)) continue;
          const desc = Object.getOwnPropertyDescriptor(obj, k);
          if (!desc || !desc.writable || desc.get || desc.set) continue;
          if (typeof desc.value === "function") continue;
          snap.staticProps.push([obj, k, desc.value]);
          enqueue(desc.value);
        } else {
          const v = obj[k];
          propsList.push([k, v]);
          enqueue(v);
        }
      }
      if (!isFn) {
        if (!isJsIntrinsic(obj) && !obj.__gp_tracked) {
          try {
            Object.defineProperty(obj, "__gp_tracked", { value: true, enumerable: false, configurable: true });
          } catch {}
        }
        snap.objPropMap.set(obj, propsList);
        snap.objKeyMap.set(obj, keySet);
      } else {
        if (!isJsIntrinsic(obj) && !obj.__gp_tracked) {
          try {
            Object.defineProperty(obj, "__gp_tracked", { value: true, enumerable: false, configurable: true });
          } catch {}
        }
      }
    }
  }

  function snapshotBootHeap(targetCtx: PhpContext = ctx, targetBridge: HostBridge = bridge, tracker: DirtyTracker = frontDirtyTracker): HeapSnapshot {
    const snap: HeapSnapshot = {
      globalValues: [],
      globalKeys: new Set(targetCtx.globals.keys()),
      constants: new Map(targetCtx.constants),
      included: new Set(targetCtx.included),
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
    targetBridge.trackedStaticProps = snap.staticProps.map(([cls, k]) => [cls, k]);
    tracker.arrs.length = 0;
    tracker.propObjs.clear();
    tracker.newPropObjs.clear();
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

  function restoreBootHeap(snap: HeapSnapshot, targetCtx: PhpContext = ctx, targetBridge: HostBridge = bridge, tracker: DirtyTracker = frontDirtyTracker, fullScan: boolean = false): void {
    // 1. Delete any request-added globals & restore changed boot globals + PHP constants
    if (targetCtx.constants.size !== snap.constants.size) {
      for (const k of Array.from(targetCtx.constants.keys())) {
        if (!snap.constants.has(k)) targetCtx.constants.delete(k);
      }
    }
    for (const [ck, cv] of snap.constants.entries()) {
      if (targetCtx.constants.get(ck) !== cv) targetCtx.constants.set(ck, cv);
    }
    if (targetCtx.included.size !== snap.included.size) {
      for (const inc of Array.from(targetCtx.included)) {
        if (!snap.included.has(inc)) targetCtx.included.delete(inc);
      }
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
    // 2. Restore PhpArrays in O(mutated) (or full rollback when switching between snapshots)
    if (fullScan) {
      for (const [arr, saved] of snap.trackedArraysMap.entries()) {
        arr.restoreRaw(saved[0], saved[1]);
      }
      for (let i = 0; i < tracker.arrs.length; i++) {
        tracker.arrs[i]._dirty = false;
      }
      tracker.arrs.length = 0;
    } else {
      const dirtyArrs = tracker.arrs;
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
    }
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
    // 4. Delete dynamically added properties & 5. Restore mutated instance properties
    if (fullScan) {
      for (const [obj, origKeys] of snap.objKeyMap.entries()) {
        const curKeys = Object.keys(obj);
        if (curKeys.length !== origKeys.size) {
          for (let j = 0; j < curKeys.length; j++) {
            const k = curKeys[j];
            if (!origKeys.has(k)) {
              try { delete obj[k]; } catch {}
            }
          }
        }
      }
      for (const [obj, props] of snap.objPropMap.entries()) {
        for (let j = 0; j < props.length; j++) {
          const [k, val] = props[j];
          if (obj[k] !== val) obj[k] = val;
        }
      }
      tracker.newPropObjs.clear();
      tracker.propObjs.clear();
    } else {
      if (tracker.newPropObjs.size > 0) {
        for (const obj of tracker.newPropObjs) {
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
        tracker.newPropObjs.clear();
      }
      if (tracker.propObjs.size > 0) {
        for (const obj of tracker.propObjs) {
          const props = snap.objPropMap.get(obj);
          if (!props) continue;
          for (let j = 0; j < props.length; j++) {
            const [k, val] = props[j];
            if (obj[k] !== val) obj[k] = val;
          }
        }
        tracker.propObjs.clear();
      }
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
    if (Array.isArray(payload.theme_supports)) {
      for (const feat of payload.theme_supports) {
        if (typeof feat === "string" && feat) bridge.themeSupports.set(feat, true);
      }
    }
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
      boot_errors: bootErrors,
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
    if (Array.isArray(payload.theme_supports)) {
      for (const feat of payload.theme_supports) {
        if (typeof feat === "string" && feat) bridge.themeSupports.set(feat, true);
      }
    }

    // 1. Load active plugins in WordPress canonical order (batching registration RPCs into 1 host call)
    bridge.beginBatchRegistrations();
    try {
      for (const p of bundle.pluginEntries) {
        bridge.currentSource = `slicevm:plugin:${p.slug}`;
        try {
          ctx.requireFile(p.entry, true, true);
        } catch (e) {
          if (!(e instanceof PhpExitSignal)) {
            bootErrors.push(`plugin:${p.slug}: ${String((e as any)?.stack || e)}`);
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
    } finally {
      bridge.flushBatchRegistrations();
    }

    // Snapshot clean canonical post-after_setup_theme / pre-init heap BEFORE boot-time manifest
    // discovery so every incoming HTTP request runs init() with its real $_SERVER/$_COOKIE/$_GET/$_POST
    // and clean did_action() counts (identical to real WordPress PHP-FPM).
    const preInitSnap = snapshotBootHeap();

    // Only run boot-time init + rest_api_init manifest discovery during explicit `boot`/`warm` RPCs!
    // Secondary isolates warming lazily on a live request skip double-executing init/rest_api_init
    // (saving ~75% CPU fuel & latency; the live request immediately executes its own init/rest_api_init).
    if (payload.op === "boot" || payload.op === "warm") {
      bridge.beginBatchRegistrations();
      try { ctx.callFn("do_action", ["init"]); } catch {}
      const preRestCbIds = new Set<string>(bridge.callbacksById.keys());
      const srvArr = ctx.getGlobal("_SERVER");
      const prevReqUri = srvArr instanceof PhpArray ? srvArr.get("REQUEST_URI") : undefined;
      if (srvArr instanceof PhpArray) srvArr.set("REQUEST_URI", "/wp-json/");
      const wpGlob = ctx.getGlobal("wp");
      const prevRestRoute = wpGlob && wpGlob.query_vars instanceof PhpArray ? wpGlob.query_vars.get("rest_route") : undefined;
      if (wpGlob && wpGlob.query_vars instanceof PhpArray) wpGlob.query_vars.set("rest_route", "/");
      try { ctx.callFn("do_action", ["rest_api_init", ctx.callFn("rest_get_server")]); } catch {}
      if (wpGlob && wpGlob.query_vars instanceof PhpArray) {
        if (prevRestRoute !== undefined) wpGlob.query_vars.set("rest_route", prevRestRoute);
        else wpGlob.query_vars.unset("rest_route");
      }
      if (srvArr instanceof PhpArray) {
        if (prevReqUri !== undefined) srvArr.set("REQUEST_URI", prevReqUri);
        else srvArr.unset("REQUEST_URI");
      }
      bridge.flushBatchRegistrations();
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
      // Capture full boot-discovered hooks & their callable signatures BEFORE restoreBootHeap resets bridge.hooks!
      // Knowing boot-discovered signatures prevents dynamic hook passes (e.g. the_content at priority 0)
      // from double-invoking callbacks that Go Core ALREADY schedules at their proper priority (e.g. priority 9)!
      cachedBootHooks = bridge.exportManifest().hooks;
      bootHookSigs.clear();
      for (const [tag, list] of bridge.hooks.entries()) {
        const sigSet = new Set<string>();
        for (const rec of list) {
          const sig = callableSignature(rec.cb);
          if (sig) sigSet.add(sig);
        }
        if (sigSet.size > 0) bootHookSigs.set(tag, sigSet);
      }
      snapshotExtraObjects(preInitSnap, restRoots);
      restoreBootHeap(preInitSnap, ctx, bridge, frontDirtyTracker);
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
  let initialQueryObj: any = null;
  let initialQueryPost: any = null;
  let initialQueryPosts: any = null;
  let initialQueryFlags: { is_page: boolean; is_single: boolean; is_singular: boolean; is_archive: boolean; is_post_type_archive: boolean; is_404: boolean; is_home: boolean } | null = null;
  const reqFiredActions = new Set<string>();
  const localDidActions = new Set<string>();
  const bootHookSigs = new Map<string, Set<string>>();

  const deepToPlain = (val: any, depth = 0): any => {
    if (depth > 24 || val === null || val === undefined || typeof val !== "object") return val;
    if (val instanceof PhpArray) {
      if (val._obj !== null) {
        if (val._len === 0) return [];
        const src = val._obj;
        const obj: Record<string, any> = {};
        const ks = Object.keys(src);
        for (let i = 0; i < ks.length; i++) {
          const k = ks[i];
          obj[k] = deepToPlain(src[k], depth + 1);
        }
        return obj;
      }
      if (val.length === 0) return [];
      if (val.isList()) {
        const arr: any[] = [];
        val.forEach((item) => arr.push(deepToPlain(item, depth + 1)));
        return arr;
      }
      const obj: Record<string, any> = {};
      val.forEach((item, k) => { obj[String(k)] = deepToPlain(item, depth + 1); });
      return obj;
    }
    if (val.__isPhpArray && typeof val.toPlain === "function") {
      return deepToPlain(val.toPlain(), depth + 1);
    }
    if (Array.isArray(val)) {
      const arr: any[] = [];
      for (let i = 0; i < val.length; i++) arr.push(deepToPlain(val[i], depth + 1));
      return arr;
    }
    if (typeof val.get_data === "function") return deepToPlain(val.get_data(), depth + 1);
    if (typeof val.jsonSerialize === "function") return deepToPlain(val.jsonSerialize(), depth + 1);
    if (typeof val.__m_jsonSerialize === "function") return deepToPlain(val.__m_jsonSerialize(), depth + 1);
    const outObj: Record<string, any> = {};
    const keys = Object.keys(val);
    for (let i = 0; i < keys.length; i++) {
      const k = keys[i];
      const v = val[k];
      if (k.startsWith("__php_") || k.startsWith("__gp_") || k.startsWith("__m_") || typeof v === "function") continue;
      outObj[k] = deepToPlain(v, depth + 1);
    }
    return outObj;
  };

  const toPhpDeep = (val: any, depth = 0): any => {
    if (depth > 24 || val === null || val === undefined || typeof val !== "object") return val;
    if (val instanceof PhpArray) return val;
    if (Array.isArray(val)) {
      const arr = new PhpArray();
      for (const item of val) arr.push(toPhpDeep(item, depth + 1));
      return arr;
    }
    const proto = Object.getPrototypeOf(val);
    if (proto === Object.prototype || proto === null) {
      const arr = new PhpArray();
      for (const [k, v] of Object.entries(val)) {
        arr.set(k, toPhpDeep(v, depth + 1));
      }
      return arr;
    }
    return val;
  };

  function ensureFrontHooksReplayed(currentTag: string, payload: any) {
    const da = payload.did_actions;
    if (!da || typeof da !== "object") return;
    // Catch-up replay MUST stay strictly local to this sandbox: Go Core has already orchestrated
    // init / wp_loaded / template_redirect across all other sandboxes, so suppressing remoteHookTags
    // here prevents massive redundant cross-sandbox do_remote_action storms and AB-BA timeouts!
    const savedRemoteHookTags = bridge.remoteHookTags;
    bridge.remoteHookTags = new Set<string>();
    try {
      if (currentTag !== "init" && Number(da.init) > 0 && !localDidActions.has("init")) {
        localDidActions.add("init");
        try { ctx.callFn("do_action", ["init"]); } catch {}
      }
      if (currentTag !== "init" && currentTag !== "wp_loaded" && Number(da.wp_loaded) > 0 && !localDidActions.has("wp_loaded")) {
        localDidActions.add("wp_loaded");
        try { ctx.callFn("do_action", ["wp_loaded"]); } catch {}
      }
      if (
        currentTag !== "init" &&
        currentTag !== "wp_loaded" &&
        currentTag !== "template_redirect" &&
        Number(da.template_redirect) > 0 &&
        !localDidActions.has("template_redirect")
      ) {
        localDidActions.add("template_redirect");
        try { ctx.callFn("do_action", ["template_redirect"]); } catch {}
      }
    } finally {
      bridge.remoteHookTags = savedRemoteHookTags;
    }
  }

  function canUseFrontPostInit(payload: any): boolean {
    if (!bootHeap) return false;
    if (payload.is_admin || payload.is_cron || payload.is_ajax) return false;
    const method = typeof payload.method === "string" ? payload.method.toUpperCase() : "GET";
    const g = payload.get;
    const wcAjax = g && typeof g === "object" ? String(g["wc-ajax"] ?? "") : "";
    const isReadOnlyWcAjax =
      wcAjax === "get_refreshed_fragments" ||
      wcAjax === "get_variation" ||
      wcAjax === "get_customer_location";
    if (method !== "GET" && method !== "HEAD" && method !== "" && !(method === "POST" && isReadOnlyWcAjax)) {
      return false;
    }
    if (g && typeof g === "object") {
      if (g["elementor-preview"] || g.preview || g["add-to-cart"] || g.remove_item || (wcAjax && !isReadOnlyWcAjax)) {
        return false;
      }
    }
    const c = payload.cookies;
    if (c && typeof c === "object") {
      const cKeys = Object.keys(c);
      for (let i = 0; i < cKeys.length; i++) {
        const k = cKeys[i].toLowerCase();
        // Ignore client-side analytics/attribution cookies (e.g. Sourcebuster sbjs_session, GA, Clarity, Meta).
        if (
          k.startsWith("sbjs_") ||
          k.startsWith("_ga") ||
          k.startsWith("_gid") ||
          k.startsWith("_fb") ||
          k.startsWith("_cl") ||
          k.startsWith("__utm")
        ) {
          continue;
        }
        if (
          k === "woocommerce_items_in_cart" ||
          k === "phpsessid" ||
          k === "edd_items_in_cart" ||
          k.startsWith("wp_woocommerce_session_") ||
          k.startsWith("woocommerce_cart_hash") ||
          k.startsWith("wc_cart_") ||
          k.startsWith("wp_session") ||
          k.startsWith("yith_wcwl_session_")
        ) {
          return false;
        }
      }
    }
    return true;
  }

  function syncOptionsAndRouting(payload: any) {
    if (payload.rpc_url) bridge.cfg.rpcUrl = payload.rpc_url;
    if (payload.site_url) bridge.cfg.siteUrl = payload.site_url;
    if (payload.home_url) bridge.cfg.homeUrl = payload.home_url;
    syncRemoteBridges(payload);
    const incomingOptsVer = typeof payload.options_ver === "number" ? payload.options_ver : 0;
    const incomingRoutingVer = typeof payload.routing_ver === "number" ? payload.routing_ver : 0;
    if (typeof payload.data_epoch === "string") bridge.dataEpoch = payload.data_epoch;
    const needOptsPull = incomingOptsVer > 0 && incomingOptsVer !== lastOptionsVer && !payload.options;
    const needRoutingPull = incomingRoutingVer > 0 && incomingRoutingVer !== lastRoutingVer && !Array.isArray(payload.remote_hooks) && !Array.isArray(payload.remote_shortcodes);
    if ((needOptsPull || needRoutingPull) && bridge.cfg.rpcUrl) {
      const meta = bridge.callHost("get_routing_meta", {});
      if (meta && typeof meta === "object") {
        if (meta.options) {
          bridge.seedOptions(meta.options);
          if (typeof meta.options_ver === "number" && meta.options_ver > 0) lastOptionsVer = meta.options_ver;
        }
        if (Array.isArray(meta.theme_supports)) {
          for (const feat of meta.theme_supports) {
            if (typeof feat === "string" && feat) bridge.themeSupports.set(feat, true);
          }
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
    if (Array.isArray(payload.theme_supports)) {
      for (const feat of payload.theme_supports) {
        if (typeof feat === "string" && feat) bridge.themeSupports.set(feat, true);
      }
    }
  }

  function resetPerRequest(payload: any) {
    setActiveDirtyTracker(frontDirtyTracker);
    ensureBooted(payload);
    syncOptionsAndRouting(payload);
    if (payload.is_block_theme !== undefined) state.isBlockTheme = Boolean(payload.is_block_theme);
    const incomingReqId = typeof payload.req_id === "string" ? payload.req_id : "";
    const isSameRequest = incomingReqId !== "" && incomingReqId === lastReqId;
    if (!isSameRequest) {
      const reqUserId = Number(payload.user?.id ?? payload.user?.ID ?? 0) || 0;
      const incomingRoutingVer = typeof payload.routing_ver === "number" ? payload.routing_ver : 0;
      const eligible = canUseFrontPostInit(payload);
      const cachedEntry = frontPostInitHeaps.get(reqUserId);
      const routingChanged = cachedEntry ? (incomingRoutingVer > 0 && incomingRoutingVer !== cachedEntry.routingVer) : false;
      const targetSnapTag = `post_init:${reqUserId}`;

      if (eligible && cachedEntry && !routingChanged) {
        if (heapDirty || frontActiveSnap !== targetSnapTag) {
          restoreBootHeap(cachedEntry.snap, ctx, bridge, frontDirtyTracker, frontActiveSnap !== targetSnapTag);
          frontActiveSnap = targetSnapTag;
        }
        lastReqId = incomingReqId;
        reqFiredActions.clear();
        localDidActions.clear();
        reqFiredActions.add("init");
        reqFiredActions.add("wp_loaded");
        localDidActions.add("init");
        localDidActions.add("wp_loaded");
      } else if (eligible) {
        if (heapDirty || frontActiveSnap !== "boot") {
          if (bootCheckpoint !== null && typeof Slice !== "undefined" && typeof Slice.restore === "function") {
            Slice.restore(bootCheckpoint);
          }
          if (bootHeap !== null) {
            restoreBootHeap(bootHeap, ctx, bridge, frontDirtyTracker, frontActiveSnap !== "boot");
          }
          frontActiveSnap = "boot";
        }
        syncOptionsAndRouting(payload);
        bridge.reqId = incomingReqId;
        state.isAdmin = false;
        state.user = payload.user ?? null;
        ctx.setGlobal("_GET", new PhpArray());
        ctx.setGlobal("_POST", new PhpArray());
        ctx.setGlobal("_COOKIE", new PhpArray());
        ctx.setGlobal("_REQUEST", new PhpArray());
        const savedRemoteHookTags = bridge.remoteHookTags;
        bridge.remoteHookTags = new Set<string>();
        try {
          try { ctx.callFn("do_action", ["init"]); } catch {}
          try { ctx.callFn("do_action", ["wp_loaded"]); } catch {}
        } finally {
          bridge.remoteHookTags = savedRemoteHookTags;
        }
        ctx.resetOutput();
        ctx.resetPurityFlags();
        bridge.pendingRedirect = null;
        bridge.pendingHeaders = {};
        ctx.responseHeaders.length = 0;
        ctx.responseStatusCode = 200;
        const postSnap = snapshotBootHeap(ctx, bridge, frontDirtyTracker);
        if (bootHeap) {
          for (const id of bootHeap.callbackIds) postSnap.callbackIds.add(id);
          for (const id of bootHeap.restRouteIds) postSnap.restRouteIds.add(id);
        }
        if (frontPostInitHeaps.size >= 4 && !frontPostInitHeaps.has(reqUserId)) {
          const oldestKey = frontPostInitHeaps.keys().next().value;
          if (oldestKey !== undefined) frontPostInitHeaps.delete(oldestKey);
        }
        frontPostInitHeaps.set(reqUserId, { snap: postSnap, routingVer: incomingRoutingVer });
        frontActiveSnap = targetSnapTag;
        lastReqId = incomingReqId;
        reqFiredActions.clear();
        localDidActions.clear();
        reqFiredActions.add("init");
        reqFiredActions.add("wp_loaded");
        localDidActions.add("init");
        localDidActions.add("wp_loaded");
      } else {
        if (heapDirty || frontActiveSnap !== "boot") {
          if (bootCheckpoint !== null && typeof Slice !== "undefined" && typeof Slice.restore === "function") {
            Slice.restore(bootCheckpoint);
          }
          if (bootHeap !== null) {
            restoreBootHeap(bootHeap, ctx, bridge, frontDirtyTracker, frontActiveSnap !== "boot");
          }
          frontActiveSnap = "boot";
        }
        lastReqId = incomingReqId;
        reqFiredActions.clear();
        localDidActions.clear();
      }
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
      bridge.printedStyles.clear();
      bridge.printedScripts.clear();
      bridge.adminMenus = [];
    }
    if (payload.did_actions && typeof payload.did_actions === "object") {
      for (const [tag, cnt] of Object.entries(payload.did_actions)) {
        const n = Number(cnt);
        if (tag && n > (bridge.didActionCounts.get(tag) ?? 0)) {
          bridge.didActionCounts.set(tag, n);
        }
      }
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
    state.isAdmin = Boolean(payload.is_admin || payload.is_ajax);
    state.extraBodyClasses = Array.isArray(payload.extra_body_classes) ? payload.extra_body_classes : undefined;
    if (state.isAdmin) {
      ctx.constants.set("WP_ADMIN", true);
    } else {
      ctx.constants.delete("WP_ADMIN");
    }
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
    const qVarsRaw: Record<string, any> = { ...(state.query?.QueryVars ?? {}) };
    if (state.query?.ArchivePostType && !qVarsRaw.post_type) {
      qVarsRaw.post_type = state.query.ArchivePostType;
    }
    if (qVarsRaw.posts_per_page === undefined) {
      qVarsRaw.posts_per_page = state.query?.Args?.PostsPerPage || 10;
    }
    const WPQueryCls = ctx.classes.get("wp_query");
    const qObj: any = state.query
      ? Object.assign(WPQueryCls ? new WPQueryCls() : {}, {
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
          is_post_type_archive: Boolean(state.query.IsPostTypeArchive),
          is_category: Boolean(state.query.IsCategory),
          is_tag: Boolean(state.query.IsTag),
          is_tax: Boolean(state.query.IsTax),
          is_author: Boolean(state.query.IsAuthor),
          is_date: Boolean(state.query.IsDate),
          is_search: Boolean(state.query.IsSearch),
          is_404: Boolean(state.query.Is404),
          is_feed: Boolean(state.query.IsFeed),
          query_vars: PhpArray.from(qVarsRaw),
          queried_object: ctx.callFn("get_queried_object"),
          queried_object_id: ctx.callFn("get_queried_object_id"),
          __m_get_queried_object: () => ctx.callFn("get_queried_object"),
          __m_get_queried_object_id: () => ctx.callFn("get_queried_object_id"),
          __m_is_main_query: () => state.query?.IsMainQuery !== false,
          __m_is_post_type_archive: (pt: any = "") => ctx.callFn("is_post_type_archive", [pt]),
          __m_is_archive: () => Boolean(state.query?.IsArchive),
          __m_is_single: (p: any = "") => ctx.callFn("is_single", [p]),
          __m_is_page: (p: any = "") => ctx.callFn("is_page", [p]),
          __m_is_singular: (pt: any = "") => ctx.callFn("is_singular", [pt]),
          __m_is_home: () => Boolean(state.query?.IsHome),
          __m_is_front_page: () => Boolean(state.query?.IsFrontPage || state.query?.IsHome),
          __m_is_search: () => Boolean(state.query?.IsSearch),
          __m_is_tax: (tx: any = "", t: any = "") => ctx.callFn("is_tax", [tx, t]),
          __m_is_category: () => Boolean(state.query?.IsCategory),
          __m_is_tag: () => Boolean(state.query?.IsTag),
          __m_is_404: () => Boolean(state.query?.Is404),
          __m_is_feed: () => Boolean(state.query?.IsFeed),
          __m_have_posts: () => ctx.callFn("have_posts"),
          __m_the_post: () => ctx.callFn("the_post"),
          __m_setup_postdata: (p: any) => ctx.callFn("setup_postdata", [p]),
          __m_get: (k: string, def: any = "") => {
            const key = phpStr(k);
            return qObj.query_vars.has(key) ? qObj.query_vars.get(key) : def;
          },
          __m_set: (k: string, v: any) => {
            qObj.query_vars.set(phpStr(k), v);
            ctx.callFn("set_query_var", [k, v]);
          },
          setup_postdata: (p: any) => ctx.callFn("setup_postdata", [p]),
          get_queried_object: () => ctx.callFn("get_queried_object"),
          get_queried_object_id: () => ctx.callFn("get_queried_object_id"),
          is_main_query: () => state.query?.IsMainQuery !== false,
          get: (k: string, def: any = "") => {
            const key = phpStr(k);
            return qObj.query_vars.has(key) ? qObj.query_vars.get(key) : def;
          },
          set: (k: string, v: any) => {
            qObj.query_vars.set(phpStr(k), v);
            ctx.callFn("set_query_var", [k, v]);
          },
        })
      : null;
    ctx.setGlobal("wp_query", qObj);
    ctx.setGlobal("wp_the_query", qObj);
    initialQueryObj = qObj;
    initialQueryPost = qObj ? qObj.post : null;
    initialQueryPosts = qObj ? qObj.posts : null;
    initialQueryFlags = qObj
      ? {
          is_page: Boolean(qObj.is_page),
          is_single: Boolean(qObj.is_single),
          is_singular: Boolean(qObj.is_singular),
          is_archive: Boolean(qObj.is_archive),
          is_post_type_archive: Boolean(qObj.is_post_type_archive),
          is_404: Boolean(qObj.is_404),
          is_home: Boolean(qObj.is_home),
        }
      : null;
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
    dirtyTracker: DirtyTracker;
    bootHeap: HeapSnapshot;
    ajaxBootHeap: HeapSnapshot | null;
    ajaxHookTags: Set<string>;
    ajaxBootUserId: number;
    ajaxBootRoutingVer: number;
    activeSnap: "boot" | "ajax";
    bootRegisteredStyles: Map<string, any>;
    bootRegisteredScripts: Map<string, any>;
    lastOptionsVer: number;
    heapDirty: boolean;
  }
  let adminEnv: AdminRuntimeEnv | null = null;

  function ensureAdminEnv(payload: any, mode: "page" | "ajax" = "page"): AdminRuntimeEnv {
    ensureBooted(payload);
    if (!adminEnv) {
      const aTracker = createDirtyTracker();
      setActiveDirtyTracker(aTracker);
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
      aBridge.registeredHostItems = bridge.registeredHostItems;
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

      // Copy already-warm options cache & theme_supports from frontend bridge (or incoming payload)
      if (payload.options) {
        aBridge.seedOptions(payload.options);
      } else {
        const seedObj: Record<string, string> = {};
        for (const [k, v] of bridge.optionCache.entries()) seedObj[k] = v;
        aBridge.seedOptions(seedObj);
      }
      for (const [feat, val] of bridge.themeSupports.entries()) {
        aBridge.themeSupports.set(feat, val);
      }
      if (Array.isArray(payload.theme_supports)) {
        for (const feat of payload.theme_supports) {
          if (typeof feat === "string" && feat) aBridge.themeSupports.set(feat, true);
        }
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
        dirtyTracker: aTracker,
        bootHeap: snapshotBootHeap(aCtx, aBridge, aTracker),
        ajaxBootHeap: null,
        ajaxHookTags: new Set<string>(),
        ajaxBootUserId: -1,
        ajaxBootRoutingVer: -1,
        activeSnap: "boot",
        bootRegisteredStyles: new Map(aBridge.registeredStyles),
        bootRegisteredScripts: new Map(aBridge.registeredScripts),
        lastOptionsVer: typeof payload.options_ver === "number" ? payload.options_ver : lastOptionsVer,
        heapDirty: false,
      };
    }

    const env = adminEnv;
    setActiveDirtyTracker(env.dirtyTracker);
    env.bridge.reqId = typeof payload.req_id === "string" ? payload.req_id : "";
    const reqUserId = Number(payload.user?.id ?? payload.user?.ID ?? 0) || 0;
    const incomingOptsVer = typeof payload.options_ver === "number" ? payload.options_ver : 0;
    const incomingRoutingVer = typeof payload.routing_ver === "number" ? payload.routing_ver : 0;
    if (typeof payload.data_epoch === "string") bridge.dataEpoch = payload.data_epoch;
    const optsChanged = incomingOptsVer > 0 && incomingOptsVer !== env.lastOptionsVer;
    const routingChanged = incomingRoutingVer > 0 && incomingRoutingVer !== env.ajaxBootRoutingVer;

    // For AJAX / admin-filter requests (wp_ajax_*, heartbeat_received), reuse a post-admin_init
    // snapshot in O(mutated) (~0.5ms) instead of re-running init + wp_loaded + admin_init every call!
    // Non-structural option updates are synced live into bridge.optionCache below without discarding the snapshot.
    if (mode === "ajax") {
      if (env.ajaxBootHeap && !routingChanged && env.ajaxBootUserId === reqUserId && env.activeSnap === "ajax") {
        if (env.heapDirty) {
          restoreBootHeap(env.ajaxBootHeap, env.ctx, env.bridge, env.dirtyTracker);
          env.heapDirty = false;
        }
      } else {
        // Restore to clean pre-init boot heap first, then build/refresh post-admin_init snapshot
        if (env.heapDirty || env.activeSnap !== "boot") {
          restoreBootHeap(env.bootHeap, env.ctx, env.bridge, env.dirtyTracker, env.activeSnap !== "boot");
          env.heapDirty = false;
        }
        if (payload.options) {
          env.bridge.seedOptions(payload.options);
          if (incomingOptsVer > 0) env.lastOptionsVer = incomingOptsVer;
        } else if (optsChanged && env.bridge.cfg.rpcUrl) {
          const meta = env.bridge.callHost("get_routing_meta", {});
          if (meta && meta.options) {
            env.bridge.seedOptions(meta.options);
            if (typeof meta.options_ver === "number") env.lastOptionsVer = meta.options_ver;
          }
        }
        env.state.isAdmin = true;
        env.state.user = payload.user ?? null;
        env.ctx.constants.set("DOING_AJAX", true);
        env.ctx.setGlobal("pagenow", "admin-ajax.php");
        env.ctx.setGlobal("_GET", new PhpArray());
        env.ctx.setGlobal("_POST", new PhpArray());
        env.ctx.setGlobal("_REQUEST", new PhpArray());
        try { env.ctx.callFn("do_action", ["init"]); } catch {}
        try { env.ctx.callFn("do_action", ["wp_loaded"]); } catch {}
        try { env.ctx.callFn("do_action", ["admin_init"]); } catch {}
        env.ctx.constants.delete("DOING_AJAX");
        env.ctx.resetOutput();
        env.ctx.resetPurityFlags();
        env.bridge.pendingRedirect = null;
        env.bridge.pendingHeaders = {};
        env.ctx.responseHeaders.length = 0;
        env.ctx.responseStatusCode = 200;
        env.ajaxBootHeap = snapshotBootHeap(env.ctx, env.bridge, env.dirtyTracker);
        env.ajaxHookTags = new Set<string>(env.bridge.hooks.keys());
        env.ajaxBootUserId = reqUserId;
        env.ajaxBootRoutingVer = incomingRoutingVer;
        env.activeSnap = "ajax";
        env.heapDirty = false;
      }
    } else {
      if (env.heapDirty || env.activeSnap !== "boot") {
        restoreBootHeap(env.bootHeap, env.ctx, env.bridge, env.dirtyTracker, env.activeSnap !== "boot");
        env.activeSnap = "boot";
        env.heapDirty = false;
      }
    }
    env.heapDirty = true;
    env.ctx.resetOutput();
    env.ctx.resetPurityFlags();
    env.ctx.responseHeaders.length = 0;
    env.ctx.responseStatusCode = 200;
    env.bridge.reqId = typeof payload.req_id === "string" ? payload.req_id : "";
    env.bridge.pendingRedirect = null;
    env.bridge.pendingHeaders = {};
    env.bridge.runtimeCache.clear();
    env.bridge.cacheMissKeys.clear();
    env.bridge.reqReadCache.clear();
    env.bridge.registeredStyles = new Map(env.bootRegisteredStyles);
    env.bridge.registeredScripts = new Map(env.bootRegisteredScripts);
    env.bridge.enqueuedStyles = [];
    env.bridge.enqueuedScripts = [];
    env.bridge.localizedScripts = [];
    env.bridge.inlineStyles.clear();
    env.bridge.inlineScripts.clear();
    env.bridge.printedStyles.clear();
    env.bridge.printedScripts.clear();
    env.bridge.adminMenus = [];
    env.bridge.removedMenus.clear();
    env.bridge.removedSubmenus.clear();

    if (payload.rpc_url) env.bridge.cfg.rpcUrl = payload.rpc_url;
    if (payload.site_url) env.bridge.cfg.siteUrl = payload.site_url;
    if (payload.home_url) env.bridge.cfg.homeUrl = payload.home_url;
    if (typeof payload.data_epoch === "string") env.bridge.dataEpoch = payload.data_epoch;
    for (const [feat, val] of bridge.themeSupports.entries()) {
      if (!env.bridge.themeSupports.has(feat)) env.bridge.themeSupports.set(feat, val);
    }
    if (Array.isArray(payload.theme_supports)) {
      for (const feat of payload.theme_supports) {
        if (typeof feat === "string" && feat) env.bridge.themeSupports.set(feat, true);
      }
    }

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

  // Lazy on-demand REST runtime context: isolates /wp-json/* REST API execution from frontend
  // page rendering (`ctx`) so concurrent editor/SPA REST bursts (e.g. Elementor v4 / Gutenberg
  // firing 10+ parallel REST calls while a preview iframe renders) NEVER wipe frontend `ctx` heap!
  interface RestRuntimeEnv {
    ctx: PhpContext;
    bridge: HostBridge;
    state: RequestState;
    dirtyTracker: DirtyTracker;
    bootHeap: HeapSnapshot;
    postInitHeap: HeapSnapshot | null;
    postInitUserId: number;
    postInitRoutingVer: number;
    activeSnap: "boot" | "post_init";
    bootRestHooks: Array<{ tag: string; rec: any }>;
    bootRegisteredStyles: Map<string, any>;
    bootRegisteredScripts: Map<string, any>;
    lastOptionsVer: number;
    heapDirty: boolean;
  }
  let restEnv: RestRuntimeEnv | null = null;

  function ensureRestEnv(payload: any): RestRuntimeEnv {
    ensureBooted(payload);
    if (!restEnv) {
      const rTracker = createDirtyTracker();
      setActiveDirtyTracker(rTracker);
      const rCtx = new PhpContext();
      const rBridge = new HostBridge({
        rpcUrl: payload.rpc_url || bridge.cfg.rpcUrl,
        token: expectedToken,
        siteUrl: payload.site_url || bridge.cfg.siteUrl,
        homeUrl: payload.home_url || bridge.cfg.homeUrl,
        themeSlug: bundle.themeSlug,
        parentThemeSlug: bundle.parentThemeSlug || bundle.themeSlug,
      });
      rBridge.moduleSlug = bridge.moduleSlug;
      rBridge.registeredHostItems = bridge.registeredHostItems;
      const rState: RequestState = {
        query: null,
        posts: [],
        postIdx: -1,
        currentPost: null,
        user: payload.user ?? null,
        themeSlug: bundle.themeSlug,
        parentThemeSlug: bundle.parentThemeSlug || bundle.themeSlug,
        isAdmin: false,
      };
      installWordPressAPI(rCtx, rBridge, rState);
      if (Array.isArray(bundle.vfsPaths) && bundle.vfsPaths.length > 0) {
        rCtx.registerVfsPaths(bundle.vfsPaths);
      }
      rCtx.lazyLoader = makeLazyLoader(rBridge);
      bundle.registerAll(rCtx);

      if (payload.options) {
        rBridge.seedOptions(payload.options);
      } else {
        const seedObj: Record<string, string> = {};
        for (const [k, v] of bridge.optionCache.entries()) seedObj[k] = v;
        rBridge.seedOptions(seedObj);
      }
      for (const [feat, val] of bridge.themeSupports.entries()) {
        rBridge.themeSupports.set(feat, val);
      }
      if (Array.isArray(payload.theme_supports)) {
        for (const feat of payload.theme_supports) {
          if (typeof feat === "string" && feat) rBridge.themeSupports.set(feat, true);
        }
      }
      rCtx.setGlobal("_SERVER", PhpArray.from({
        REQUEST_URI: "/wp-json/",
        REQUEST_METHOD: "GET",
        HTTP_HOST: rBridge.cfg.homeUrl.replace(/^https?:\/\//, "").replace(/\/.*$/, ""),
        SCRIPT_NAME: "/index.php",
        PHP_SELF: "/index.php",
        REMOTE_ADDR: "127.0.0.1",
      }));

      for (const p of bundle.pluginEntries) {
        rBridge.currentSource = `slicevm:plugin:${p.slug}`;
        try { rCtx.requireFile(p.entry, true, true); } catch (e) { if (!(e instanceof PhpExitSignal)) {} }
      }
      try { rCtx.callFn("do_action", ["plugins_loaded"]); } catch {}
      try { rCtx.callFn("do_action", ["wp_roles_init", rCtx.callFn("wp_roles", [])]); } catch {}
      try { rCtx.callFn("do_action", ["setup_theme"]); } catch {}
      try { rCtx.callFn("do_action", ["after_setup_theme"]); } catch {}

      const preRestSnap = snapshotBootHeap(rCtx, rBridge, rTracker);
      const preRestIds = new Set<string>();
      for (const list of rBridge.hooks.values()) {
        for (const rec of list) preRestIds.add(rec.id);
      }
      try { rCtx.callFn("do_action", ["init"]); } catch {}
      try { rCtx.callFn("do_action", ["wp_loaded"]); } catch {}
      const rSrv = rCtx.getGlobal("_SERVER");
      const rPrevUri = rSrv instanceof PhpArray ? rSrv.get("REQUEST_URI") : undefined;
      if (rSrv instanceof PhpArray) rSrv.set("REQUEST_URI", "/wp-json/");
      const rWpGlob = rCtx.getGlobal("wp");
      const rPrevRR = rWpGlob && rWpGlob.query_vars instanceof PhpArray ? rWpGlob.query_vars.get("rest_route") : undefined;
      if (rWpGlob && rWpGlob.query_vars instanceof PhpArray) rWpGlob.query_vars.set("rest_route", "/");
      try { rCtx.callFn("do_action", ["rest_api_init", rCtx.callFn("rest_get_server")]); } catch {}
      if (rWpGlob && rWpGlob.query_vars instanceof PhpArray) {
        if (rPrevRR !== undefined) rWpGlob.query_vars.set("rest_route", rPrevRR);
        else rWpGlob.query_vars.unset("rest_route");
      }
      if (rSrv instanceof PhpArray) {
        if (rPrevUri !== undefined) rSrv.set("REQUEST_URI", rPrevUri);
        else rSrv.unset("REQUEST_URI");
      }
      const rBootRestHooks: Array<{ tag: string; rec: any }> = [];
      for (const [tag, list] of rBridge.hooks.entries()) {
        for (const rec of list) {
          if (!preRestIds.has(rec.id)) rBootRestHooks.push({ tag, rec });
        }
      }
      rCtx.resetOutput();
      rBridge.pendingRedirect = null;
      rBridge.pendingHeaders = {};
      rCtx.responseHeaders.length = 0;
      rCtx.responseStatusCode = 200;
      const postRestSnap = snapshotBootHeap(rCtx, rBridge, rTracker);

      restEnv = {
        ctx: rCtx,
        bridge: rBridge,
        state: rState,
        dirtyTracker: rTracker,
        bootHeap: preRestSnap,
        postInitHeap: postRestSnap,
        postInitUserId: Number(payload.user?.id ?? payload.user?.ID ?? 0) || 0,
        postInitRoutingVer: typeof payload.routing_ver === "number" ? payload.routing_ver : 0,
        activeSnap: "post_init",
        bootRestHooks: rBootRestHooks,
        bootRegisteredStyles: new Map(rBridge.registeredStyles),
        bootRegisteredScripts: new Map(rBridge.registeredScripts),
        lastOptionsVer: typeof payload.options_ver === "number" ? payload.options_ver : lastOptionsVer,
        heapDirty: false,
      };
    }

    const env = restEnv;
    setActiveDirtyTracker(env.dirtyTracker);
    env.bridge.reqId = typeof payload.req_id === "string" ? payload.req_id : "";
    const reqUserId = Number(payload.user?.id ?? payload.user?.ID ?? 0) || 0;
    const incomingOptsVer = typeof payload.options_ver === "number" ? payload.options_ver : 0;
    const incomingRoutingVer = typeof payload.routing_ver === "number" ? payload.routing_ver : 0;
    if (typeof payload.data_epoch === "string") bridge.dataEpoch = payload.data_epoch;
    const optsChanged = incomingOptsVer > 0 && incomingOptsVer !== env.lastOptionsVer;
    const routingChanged = incomingRoutingVer > 0 && incomingRoutingVer !== env.postInitRoutingVer;
    const cookieKeys = payload.cookies && typeof payload.cookies === "object" ? Object.keys(payload.cookies) : [];
    const hasSessionCookie = cookieKeys.some((k) => k.includes("session") || k.includes("cart"));
    const canReusePostInit = Boolean(env.postInitHeap) && !routingChanged && !hasSessionCookie && env.postInitUserId === reqUserId;

    if (canReusePostInit && env.activeSnap === "post_init") {
      if (env.heapDirty) {
        restoreBootHeap(env.postInitHeap!, env.ctx, env.bridge, env.dirtyTracker);
        env.heapDirty = false;
      }
    } else if (!hasSessionCookie) {
      // Refresh post-init snapshot for this user/options_ver so subsequent REST bursts run in ~10ms!
      if (env.heapDirty || env.activeSnap !== "boot") {
        restoreBootHeap(env.bootHeap, env.ctx, env.bridge, env.dirtyTracker, env.activeSnap !== "boot");
        env.heapDirty = false;
      }
      if (payload.options) {
        env.bridge.seedOptions(payload.options);
        if (incomingOptsVer > 0) env.lastOptionsVer = incomingOptsVer;
      } else if (optsChanged && env.bridge.cfg.rpcUrl) {
        const meta = env.bridge.callHost("get_routing_meta", {});
        if (meta && meta.options) {
          env.bridge.seedOptions(meta.options);
          if (typeof meta.options_ver === "number") env.lastOptionsVer = meta.options_ver;
        }
      }
      env.state.isAdmin = false;
      env.state.user = payload.user ?? null;
      try { env.ctx.callFn("do_action", ["init"]); } catch {}
      try { env.ctx.callFn("do_action", ["wp_loaded"]); } catch {}
      const eSrv = env.ctx.getGlobal("_SERVER");
      const ePrevUri = eSrv instanceof PhpArray ? eSrv.get("REQUEST_URI") : undefined;
      if (eSrv instanceof PhpArray) eSrv.set("REQUEST_URI", "/wp-json/");
      const eWpGlob = env.ctx.getGlobal("wp");
      const ePrevRR = eWpGlob && eWpGlob.query_vars instanceof PhpArray ? eWpGlob.query_vars.get("rest_route") : undefined;
      if (eWpGlob && eWpGlob.query_vars instanceof PhpArray) eWpGlob.query_vars.set("rest_route", "/");
      try { env.ctx.callFn("do_action", ["rest_api_init", env.ctx.callFn("rest_get_server")]); } catch {}
      if (eWpGlob && eWpGlob.query_vars instanceof PhpArray) {
        if (ePrevRR !== undefined) eWpGlob.query_vars.set("rest_route", ePrevRR);
        else eWpGlob.query_vars.unset("rest_route");
      }
      if (eSrv instanceof PhpArray) {
        if (ePrevUri !== undefined) eSrv.set("REQUEST_URI", ePrevUri);
        else eSrv.unset("REQUEST_URI");
      }
      env.ctx.resetOutput();
      env.ctx.resetPurityFlags();
      env.bridge.pendingRedirect = null;
      env.bridge.pendingHeaders = {};
      env.ctx.responseHeaders.length = 0;
      env.ctx.responseStatusCode = 200;
      env.postInitHeap = snapshotBootHeap(env.ctx, env.bridge, env.dirtyTracker);
      env.postInitUserId = reqUserId;
      env.postInitRoutingVer = incomingRoutingVer;
      env.activeSnap = "post_init";
      env.heapDirty = false;
    } else {
      // Stateful session-cookie REST request (e.g. WooCommerce cart): restore pre-init so session initializes cleanly
      if (env.heapDirty || env.activeSnap !== "boot") {
        restoreBootHeap(env.bootHeap, env.ctx, env.bridge, env.dirtyTracker, env.activeSnap !== "boot");
        env.activeSnap = "boot";
        env.heapDirty = false;
      }
    }
    env.heapDirty = true;
    env.ctx.resetOutput();
    env.ctx.resetPurityFlags();
    env.ctx.responseHeaders.length = 0;
    env.ctx.responseStatusCode = 200;
    env.bridge.reqId = typeof payload.req_id === "string" ? payload.req_id : "";
    env.bridge.pendingRedirect = null;
    env.bridge.pendingHeaders = {};
    env.bridge.runtimeCache.clear();
    env.bridge.cacheMissKeys.clear();
    env.bridge.reqReadCache.clear();
    env.bridge.registeredStyles = new Map(env.bootRegisteredStyles);
    env.bridge.registeredScripts = new Map(env.bootRegisteredScripts);
    env.bridge.enqueuedStyles = [];
    env.bridge.enqueuedScripts = [];
    env.bridge.localizedScripts = [];
    env.bridge.inlineStyles.clear();
    env.bridge.inlineScripts.clear();
    env.bridge.printedStyles.clear();
    env.bridge.printedScripts.clear();

    if (payload.rpc_url) env.bridge.cfg.rpcUrl = payload.rpc_url;
    if (payload.site_url) env.bridge.cfg.siteUrl = payload.site_url;
    if (payload.home_url) env.bridge.cfg.homeUrl = payload.home_url;
    if (typeof payload.data_epoch === "string") env.bridge.dataEpoch = payload.data_epoch;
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

    env.state.isAdmin = false;
    env.state.user = payload.user ?? null;
    env.ctx.setGlobal("_GET", PhpArray.from(payload.get ?? {}));
    env.ctx.setGlobal("_POST", PhpArray.from(payload.post ?? {}));
    env.ctx.setGlobal("_COOKIE", PhpArray.from(payload.cookies ?? {}));
    env.ctx.setGlobal("_REQUEST", PhpArray.from({ ...(payload.get ?? {}), ...(payload.post ?? {}) }));
    env.ctx.rawInputBody = phpStr(payload.raw_body ?? payload.request?.raw_body ?? "");
    const reqUri = typeof payload.url === "string" && payload.url ? payload.url : "/wp-json/";
    const hostHeader = payload.headers?.host || env.bridge.cfg.homeUrl.replace(/^https?:\/\//, "").replace(/\/.*$/, "");
    const srvMap: Record<string, string> = {
      REQUEST_URI: reqUri,
      REQUEST_METHOD: payload.method || payload.request?.method || "GET",
      HTTP_HOST: hostHeader,
      SERVER_NAME: hostHeader.split(":")[0],
      SERVER_PORT: hostHeader.includes(":") ? hostHeader.split(":")[1] : "80",
      HTTPS: env.bridge.cfg.homeUrl.startsWith("https://") ? "on" : "",
      QUERY_STRING: reqUri.includes("?") ? reqUri.split("?")[1] : "",
      SCRIPT_NAME: "/index.php",
      PHP_SELF: "/index.php",
      REMOTE_ADDR: "127.0.0.1",
    };
    if (payload.headers && typeof payload.headers === "object") {
      for (const [hk, hv] of Object.entries(payload.headers)) {
        srvMap["HTTP_" + hk.toUpperCase().replace(/-/g, "_")] = phpStr(hv);
      }
    }
    if (payload.request?.headers && typeof payload.request.headers === "object") {
      for (const [hk, hv] of Object.entries(payload.request.headers)) {
        const key = "HTTP_" + hk.toUpperCase().replace(/-/g, "_");
        if (!srvMap[key]) srvMap[key] = phpStr(hv);
      }
    }
    env.ctx.setGlobal("_SERVER", PhpArray.from(srvMap));
    return env;
  }

  function serializePostForHost(p: any): Record<string, any> | null {
    if (!p || typeof p !== "object") return null;
    return {
      ID: Number(p.ID ?? 0) || 0,
      post_author: Number(p.post_author ?? 0) || 0,
      post_date: phpStr(p.post_date ?? ""),
      post_date_gmt: phpStr(p.post_date_gmt ?? ""),
      post_content: phpStr(p.post_content ?? ""),
      post_title: phpStr(p.post_title ?? ""),
      post_excerpt: phpStr(p.post_excerpt ?? ""),
      post_status: phpStr(p.post_status ?? "publish"),
      comment_status: phpStr(p.comment_status ?? "closed"),
      ping_status: phpStr(p.ping_status ?? "closed"),
      post_password: phpStr(p.post_password ?? ""),
      post_name: phpStr(p.post_name ?? ""),
      post_modified: phpStr(p.post_modified ?? ""),
      post_parent: Number(p.post_parent ?? 0) || 0,
      guid: phpStr(p.guid ?? ""),
      menu_order: Number(p.menu_order ?? 0) || 0,
      post_type: phpStr(p.post_type ?? "page"),
      post_mime_type: phpStr(p.post_mime_type ?? ""),
      comment_count: Number(p.comment_count ?? 0) || 0,
    };
  }

  function drainResponseMeta(targetCtx: PhpContext = ctx, targetBridge: HostBridge = bridge, captureQueryOverride = false) {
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
    const purity = targetCtx.drainPurityFlags();
    if (purity) {
      out.purity = purity;
    }
    if (targetBridge.fragL0Hits > 0) {
      out.frag_l0_hits = targetBridge.fragL0Hits;
      targetBridge.fragL0Hits = 0;
    }
    if (targetBridge.fragL0Misses > 0) {
      out.frag_l0_misses = targetBridge.fragL0Misses;
      targetBridge.fragL0Misses = 0;
    }
    if (targetBridge.fragDirtySkips > 0) {
      out.frag_dirty_skips = targetBridge.fragDirtySkips;
      targetBridge.fragDirtySkips = 0;
    }
    if (captureQueryOverride && targetCtx === ctx && initialQueryObj) {
      const q = ctx.getGlobal("wp_query");
      if (q && typeof q === "object") {
        const postsChanged = q.posts !== initialQueryPosts || q.post !== initialQueryPost;
        const f = initialQueryFlags;
        const flagsChanged =
          f !== null &&
          (Boolean(q.is_page) !== f.is_page ||
            Boolean(q.is_single) !== f.is_single ||
            Boolean(q.is_singular) !== f.is_singular ||
            Boolean(q.is_archive) !== f.is_archive ||
            Boolean(q.is_post_type_archive) !== f.is_post_type_archive ||
            Boolean(q.is_404) !== f.is_404 ||
            Boolean(q.is_home) !== f.is_home);
        if (postsChanged || flagsChanged) {
          const qo: Record<string, any> = {
            is_page: Boolean(q.is_page),
            is_single: Boolean(q.is_single),
            is_singular: Boolean(q.is_singular),
            is_archive: Boolean(q.is_archive),
            is_post_type_archive: Boolean(q.is_post_type_archive),
            is_404: Boolean(q.is_404),
            is_home: Boolean(q.is_home),
          };
          if (postsChanged) {
            const rawPosts =
              q.posts instanceof PhpArray
                ? q.posts.values()
                : Array.isArray(q.posts)
                  ? q.posts
                  : q.post
                    ? [q.post]
                    : [];
            const serPosts: Record<string, any>[] = [];
            for (let i = 0; i < rawPosts.length; i++) {
              const sp = serializePostForHost(rawPosts[i]);
              if (sp) serPosts.push(sp);
            }
            if (serPosts.length === 0 && q.post) {
              const sp = serializePostForHost(q.post);
              if (sp) serPosts.push(sp);
            }
            qo.has_posts = true;
            qo.posts = serPosts;
          }
          out.query_override = qo;
        }
      }
    }
    return out;
  }

  return {
    fetch(req: any): Response {
      const token = req.headers?.get?.("x-gopress-token") ?? "";
      if (expectedToken && token !== expectedToken) {
        return new Response(JSON.stringify({ ok: false, error: "unauthorized" }), {
          status: 401,
          headers: { "content-type": "application/json" },
        });
      }

      const rawBody = typeof req._body === "string" ? req._body : (typeof req.textSync === "function" ? req.textSync() : "");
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

      const profT0 = jsProfOn ? profNow() : 0;
      const profLabel = jsProfOn ? `${bridge.moduleSlug}:${payload.op}:${payload.hook ?? payload.page_slug ?? payload.route ?? ""}` : "";
      if (jsProfOn) {
        profReset();
        activeProfFn = () => profFormat(profLabel, profNow() - profT0, 200);
      }
      try {
        switch (payload.op) {
          case "boot":
          case "warm": {
            ensureBooted(payload);
            if (payload.op === "warm") {
              syncOptionsAndRouting(payload);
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
            return jsonResponse({ ok: true, value: plain, output: ctx.flushRootOutput(), ...drainResponseMeta() });
          }

          case "invoke_hook_batch": {
            resetPerRequest(payload);
            const hookTag = typeof payload.hook === "string" ? payload.hook : "";
            if (isFrontPostInitActive() && (hookTag === "init" || hookTag === "wp_loaded")) {
              return jsonResponse({ ok: true, value: payload.value, output: "", ...drainResponseMeta() });
            }
            ensureFrontHooksReplayed(hookTag, payload);
            if (hookTag) localDidActions.add(hookTag);
            if (hookTag === "shutdown" && reqFiredActions.has("__rest_shutdown_done")) {
              return jsonResponse({ ok: true, value: payload.value, output: "", exited: false, ...drainResponseMeta() });
            }
            if (hookTag.startsWith("wp_ajax_")) {
              if ((bridge.didActionCounts.get("init") ?? 0) === 0) {
                try { ctx.callFn("do_action", ["init"]); } catch {}
              }
              if ((bridge.didActionCounts.get("wp_loaded") ?? 0) === 0) {
                try { ctx.callFn("do_action", ["wp_loaded"]); } catch {}
              }
              if ((bridge.didActionCounts.get("admin_init") ?? 0) === 0) {
                try { ctx.callFn("do_action", ["admin_init"]); } catch {}
              }
            }
            const cbIds: string[] = Array.isArray(payload.callback_ids) ? payload.callback_ids : [];
            const isAction = Boolean(payload.is_action);
            const rawBaseArgs = Array.isArray(payload.args) ? payload.args : [];
            const baseArgs =
              (hookTag === "pre_get_posts" || hookTag === "parse_query") && ctx.getGlobal("wp_query")
                ? [ctx.getGlobal("wp_query"), ...rawBaseArgs.slice(1)]
                : rawBaseArgs;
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
            const hasDynMin = typeof payload.dyn_min_priority === "number";
            const hasDynMax = typeof payload.dyn_max_priority === "number";
            const dynMinPrio = hasDynMin ? Number(payload.dyn_min_priority) : -Infinity;
            const dynMaxPrio = hasDynMax ? Number(payload.dyn_max_priority) : Infinity;
            const dynRunKey = hasDynMin || hasDynMax ? `__dyn_${hookTag}_${dynMinPrio}_${dynMaxPrio}` : `__dyn_${hookTag}`;
            if (
              (hookTag === "shutdown" ||
                hookTag === "wp_enqueue_scripts" ||
                hookTag === "wp_head" ||
                hookTag === "wp_footer" ||
                hookTag === "body_class" ||
                hookTag === "the_content" ||
                hookTag.startsWith("wp_ajax_")) &&
              !reqFiredActions.has(dynRunKey)
            ) {
              reqFiredActions.add(dynRunKey);
              const bootIds = bootHeap?.callbackIds;
              const knownBootSigs = bootHookSigs.get(hookTag);
              const dynList = (bridge.hooks.get(hookTag) ?? []).slice().sort((a, b) => (a.priority ?? 10) - (b.priority ?? 10));
              for (const dyn of dynList) {
                const dp = dyn.priority ?? 10;
                if (dp < dynMinPrio || dp > dynMaxPrio) continue;
                if (ranIds.has(dyn.id) || (bootIds && bootIds.has(dyn.id))) continue;
                const dSig = callableSignature(dyn.cb);
                if (dSig && knownBootSigs?.has(dSig)) continue;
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
            const meta = drainResponseMeta(ctx, bridge, hookTag === "template_include" || hookTag === "template_redirect");
            const qVarsOut =
              (hookTag === "pre_get_posts" || hookTag === "parse_query") && ctx.getGlobal("wp_query")?.query_vars instanceof PhpArray
                ? ctx.getGlobal("wp_query").query_vars.toPlain()
                : undefined;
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
              ...(qVarsOut ? { query_vars: qVarsOut } : {}),
              ...(dynErrors.length > 0 ? { prof: dynErrors } : {}),
              ...meta,
            });
          }

          case "invoke_hook": {
            const incomingHook = typeof payload.hook === "string" ? payload.hook : "";
            // Canonical WordPress: wp-admin/admin-ajax.php defines WP_ADMIN + DOING_AJAX.
            // Execute wp_ajax_* handlers inside the isolated adminEnv so admin-only AJAX
            // controllers are loaded and concurrent AJAX calls NEVER wipe frontend `ctx`!
            if (incomingHook.startsWith("wp_ajax_") && !incomingHook.startsWith("wp_ajax_nopriv_")) {
              const env = ensureAdminEnv({
                ...payload,
                pagenow: "admin-ajax.php",
                url: payload.url || "/wp-admin/admin-ajax.php",
              }, "ajax");
              const aCtx = env.ctx;
              const aBridge = env.bridge;
              aCtx.constants.set("DOING_AJAX", true);
              try {
                if ((aBridge.didActionCounts.get("init") ?? 0) === 0) {
                  try { aCtx.callFn("do_action", ["init"]); } catch {}
                }
                if ((aBridge.didActionCounts.get("wp_loaded") ?? 0) === 0) {
                  try { aCtx.callFn("do_action", ["wp_loaded"]); } catch {}
                }
                if ((aBridge.didActionCounts.get("admin_init") ?? 0) === 0) {
                  try { aCtx.callFn("do_action", ["admin_init"]); } catch {}
                }
                const ajaxList = (aBridge.hooks.get(incomingHook) ?? []).slice();
                let didExit = false;
                for (const hRec of ajaxList) {
                  try {
                    aCtx.callCallable(hRec.cb, []);
                  } catch (e) {
                    if (e instanceof PhpExitSignal) {
                      didExit = true;
                      break;
                    }
                    throw e;
                  }
                }
                const outText = aCtx.flushRootOutput();
                const meta = drainResponseMeta(aCtx, aBridge);
                if (didExit) {
                  try { aCtx.callFn("do_action", ["shutdown"]); } catch {}
                  const lateMeta = drainResponseMeta(aCtx, aBridge);
                  meta.response_headers.push(...lateMeta.response_headers);
                  Object.assign(meta.headers, lateMeta.headers);
                }
                return jsonResponse({
                  ok: true,
                  value: payload.value,
                  output: outText,
                  exited: didExit,
                  ...meta,
                });
              } finally {
                aCtx.constants.delete("DOING_AJAX");
              }
            }
            resetPerRequest(payload);
            const rec = bridge.callbacksById.get(payload.callback_id);
            if (!rec) return jsonResponse({ ok: true, value: payload.value, output: "", ...drainResponseMeta() });
            const hookTag = incomingHook || rec.tag;
            if (isFrontPostInitActive() && (hookTag === "init" || hookTag === "wp_loaded")) {
              return jsonResponse({ ok: true, value: payload.value, output: "", ...drainResponseMeta() });
            }
            ensureFrontHooksReplayed(hookTag, payload);
            if (hookTag) localDidActions.add(hookTag);
            if (hookTag === "shutdown" && reqFiredActions.has("__rest_shutdown_done")) {
              return jsonResponse({ ok: true, value: payload.value, output: "", exited: false, ...drainResponseMeta() });
            }
            if (hookTag.startsWith("wp_ajax_")) {
              if ((bridge.didActionCounts.get("init") ?? 0) === 0) {
                try { ctx.callFn("do_action", ["init"]); } catch {}
              }
              if ((bridge.didActionCounts.get("wp_loaded") ?? 0) === 0) {
                try { ctx.callFn("do_action", ["wp_loaded"]); } catch {}
              }
              if ((bridge.didActionCounts.get("admin_init") ?? 0) === 0) {
                try { ctx.callFn("do_action", ["admin_init"]); } catch {}
              }
            }
            const liveList = bridge.hooks.get(hookTag) ?? [];
            let liveRec = liveList.find((r) => r.id === rec.id);
            if (!liveRec) {
              const sig = callableSignature(rec.cb);
              if (sig) {
                liveRec = liveList.find((r) => callableSignature(r.cb) === sig);
              }
            }
            const hasDynHook =
              hookTag === "shutdown" ||
              hookTag === "wp_enqueue_scripts" ||
              hookTag === "wp_head" ||
              hookTag === "wp_footer" ||
              hookTag === "body_class" ||
              hookTag === "the_content" ||
              hookTag.startsWith("wp_ajax_");
            if (!liveRec && (!hasDynHook || reqFiredActions.has(`__dyn_${hookTag}`))) {
              return jsonResponse({ ok: true, value: payload.value, output: "", ...drainResponseMeta() });
            }
            if (payload.is_action && hookTag && !reqFiredActions.has(hookTag)) {
              reqFiredActions.add(hookTag);
              bridge.didActionCounts.set(hookTag, (bridge.didActionCounts.get(hookTag) ?? 0) + 1);
            }
            const rawArgs = payload.is_action
              ? (Array.isArray(payload.args) ? payload.args : [])
              : [payload.value, ...(Array.isArray(payload.args) ? payload.args : [])];
            const args =
              payload.is_action && (hookTag === "pre_get_posts" || hookTag === "parse_query") && ctx.getGlobal("wp_query")
                ? [ctx.getGlobal("wp_query"), ...rawArgs.slice(1)]
                : rawArgs;
            let res: any = payload.value;
            let didExit = false;
            if (liveRec) {
              try {
                res = ctx.callCallable(liveRec.cb, args.slice(0, Math.max(payload.is_action ? 0 : 1, liveRec.acceptedArgs)));
              } catch (e) {
                if (e instanceof PhpExitSignal) {
                  didExit = true;
                } else {
                  throw e;
                }
              }
            }
            // Also execute dynamically registered request-time hooks (e.g. shutdown, wp_enqueue_scripts, wp_head, wp_footer, body_class, the_content)
            const dynErrors: string[] = [];
            if (hasDynHook && !reqFiredActions.has(`__dyn_${hookTag}`)) {
              reqFiredActions.add(`__dyn_${hookTag}`);
              const bootIds = bootHeap?.callbackIds;
              const knownBootSigs = bootHookSigs.get(hookTag);
              for (const dyn of (bridge.hooks.get(hookTag) ?? []).slice()) {
                if ((liveRec && dyn.id === liveRec.id) || (bootIds && bootIds.has(dyn.id))) continue;
                const dSig = callableSignature(dyn.cb);
                if (dSig && knownBootSigs?.has(dSig)) continue;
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
            const meta = drainResponseMeta(ctx, bridge, hookTag === "template_include" || hookTag === "template_redirect");
            const qVarsOutSingle =
              (hookTag === "pre_get_posts" || hookTag === "parse_query") && ctx.getGlobal("wp_query")?.query_vars instanceof PhpArray
                ? ctx.getGlobal("wp_query").query_vars.toPlain()
                : undefined;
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
              ...(qVarsOutSingle ? { query_vars: qVarsOutSingle } : {}),
              ...(dynErrors.length > 0 ? { prof: dynErrors } : {}),
              ...meta,
            });
          }

          case "render_template": {
            resetPerRequest(payload);
            ensureFrontHooksReplayed("render_template", payload);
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
              // Child theme first, then parent theme fallback (or direct plugin template path via template_include)
              const tplRel = phpStr(payload.template_rel || "");
              if (tplRel.startsWith("plugins/") || tplRel.startsWith("themes/")) {
                ctx.requireFile(tplRel, false, false);
              } else {
                const slug = payload.theme_slug || bundle.themeSlug;
                const childRel = `themes/${slug}/${tplRel}`;
                const parentRel = `themes/${bundle.parentThemeSlug || slug}/${tplRel}`;
                if (ctx.requireFile(childRel, false, true) === false) {
                  ctx.requireFile(parentRel, false, false);
                }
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

          case "render_theme_part": {
            resetPerRequest(payload);
            try {
              const kind = phpStr(payload.kind || "header");
              const name = phpStr(payload.name || "");
              if (kind === "header") {
                if (!reqFiredActions.has("wp_enqueue_scripts")) {
                  reqFiredActions.add("wp_enqueue_scripts");
                  bridge.didActionCounts.set("wp_enqueue_scripts", (bridge.didActionCounts.get("wp_enqueue_scripts") ?? 0) + 1);
                  for (const rec of (bridge.hooks.get("wp_enqueue_scripts") ?? []).slice()) {
                    ctx.callCallable(rec.cb, []);
                  }
                }
                ctx.callFn("get_header", [name]);
              } else if (kind === "footer") {
                ctx.callFn("get_footer", [name]);
              } else if (kind === "sidebar") {
                ctx.callFn("get_sidebar", [name]);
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
            const uid = Number(state.user?.ID ?? 0) || 0;
            const pid = Number(state.currentPost?.ID ?? 0) || 0;
            const keyPayload = `${pid}|${JSON.stringify(payload.atts ?? {})}|${payload.inner ?? ""}`;
            const res = bridge.memoFragmentL0(ctx, uid, "sc", phpStr(payload.tag), keyPayload, () =>
              phpStr(ctx.callCallable(cb, [PhpArray.from(payload.atts ?? {}), payload.inner ?? "", payload.tag])),
            );
            const echoed = ctx.flushRootOutput();
            return jsonResponse({ ok: true, html: echoed + res, ...drainResponseMeta() });
          }

          case "invoke_rest": {
            const env = ensureRestEnv(payload);
            const rCtx = env.ctx;
            const rBridge = env.bridge;
            // Ensure init has fired on the isolated REST env, then reuse boot-cached REST route
            // controllers & rest_api_init hooks in O(1) without ever disturbing frontend `ctx`!
            if ((rBridge.didActionCounts.get("init") ?? 0) === 0) {
              try { rCtx.callFn("do_action", ["init"]); } catch {}
            }
            if ((rBridge.didActionCounts.get("rest_api_init") ?? 0) === 0) {
              if (rBridge.restRoutes.has(payload.callback_id)) {
                rBridge.didActionCounts.set("rest_api_init", 1);
                for (let i = 0; i < env.bootRestHooks.length; i++) {
                  const { tag, rec } = env.bootRestHooks[i];
                  const list = rBridge.hooks.get(tag) ?? [];
                  if (!list.some((r) => r.id === rec.id)) {
                    list.push(rec);
                    list.sort((a, b) => a.priority - b.priority);
                    rBridge.hooks.set(tag, list);
                  }
                }
              } else {
                try { rCtx.callFn("do_action", ["rest_api_init", rCtx.callFn("rest_get_server")]); } catch {}
              }
            }
            let route = rBridge.restRoutes.get(payload.callback_id);
            if (!route) {
              // Fallback match by original frontend route's (namespace, route, methods) signature
              const frontRoute = bridge.restRoutes.get(payload.callback_id);
              if (frontRoute) {
                for (const cand of rBridge.restRoutes.values()) {
                  if (cand.namespace === frontRoute.namespace && cand.route === frontRoute.route && cand.methods.join(",") === frontRoute.methods.join(",")) {
                    route = cand;
                    break;
                  }
                }
              }
            }
            if (!route) return jsonResponse({ ok: false, error: "rest callback not found" }, 404);
            const ReqCls = rCtx.getClass("WP_REST_Request", false);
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
            const RespCls = rCtx.getClass("WP_REST_Response", false);
            const ErrCls = rCtx.getClass("WP_Error", false);
            let rawRes: any = null;
            let allowed = true;
            if (route.permissionCb) {
              const perm = rCtx.callCallable(route.permissionCb, [wpReq]);
              if (ErrCls && perm instanceof ErrCls) {
                rawRes = perm;
                allowed = false;
              } else if (perm === false || perm === null || perm === 0 || perm === "") {
                const code = rCtx.callFn("rest_authorization_required_code");
                rawRes = ErrCls ? new ErrCls("rest_forbidden", "Sorry, you are not allowed to do that.", PhpArray.from({ status: code })) : { code: "rest_forbidden", status: code };
                allowed = false;
              }
            }
            if (allowed) {
              rawRes = rCtx.callCallable(route.cb, [wpReq]);
            }
            let ensured = rCtx.callFn("rest_ensure_response", [rawRes]);
            ensured = rCtx.callFn("apply_filters", ["rest_post_dispatch", ensured, rCtx.callFn("rest_get_server"), wpReq]);
            let status = 200;
            let data: any = ensured;
            const isRestResp =
              (RespCls && ensured instanceof RespCls) ||
              (ensured && typeof ensured === "object" && (typeof ensured.get_data === "function" || typeof ensured.__m_get_data === "function"));
            if (isRestResp) {
              const stFn = typeof ensured.get_status === "function" ? ensured.get_status : ensured.__m_get_status;
              const dtFn = typeof ensured.get_data === "function" ? ensured.get_data : ensured.__m_get_data;
              const hdFn = typeof ensured.get_headers === "function" ? ensured.get_headers : ensured.__m_get_headers;
              status = Number(typeof stFn === "function" ? stFn.call(ensured) : ensured.status ?? 200) || 200;
              data = typeof dtFn === "function" ? dtFn.call(ensured) : ensured.data;
              const hdrs = typeof hdFn === "function" ? hdFn.call(ensured) : ensured.headers;
              if (hdrs instanceof PhpArray) {
                for (const [hk, hv] of hdrs.entries()) {
                  rBridge.pendingHeaders[phpStr(hk)] = phpStr(hv);
                }
              }
            } else if ((ErrCls && ensured instanceof ErrCls) || (ensured && typeof ensured === "object" && typeof ensured.get_error_code === "function")) {
              const code = ensured.get_error_code?.() || "rest_error";
              const msg = ensured.get_error_message?.() || "REST error";
              const errDataRaw = ensured.error_data?.[code];
              const errData = deepToPlain(errDataRaw);
              status = Number(errData?.status ?? 400) || 400;
              data = { code, message: msg, data: errData ?? { status } };
            }
            const plain = deepToPlain(data);
            const meta = drainResponseMeta(rCtx, rBridge);
            // Fire dynamically-registered in-sandbox shutdown hooks (e.g. session/cart persistence) before returning!
            try { rCtx.callFn("do_action", ["shutdown"]); } catch {}
            const lateMeta = drainResponseMeta(rCtx, rBridge);
            meta.response_headers.push(...lateMeta.response_headers);
            Object.assign(meta.headers, lateMeta.headers);
            return jsonResponse({ ok: true, status, data: plain, ...meta });
          }

          case "apply_admin_filter": {
            const tag = phpStr(payload.hook ?? "");
            // Instant O(1) skip if adminEnv already discovered hooks and this plugin does not listen to `tag`!
            if (adminEnv && adminEnv.ajaxBootHeap && tag && !adminEnv.ajaxHookTags.has(tag)) {
              return jsonResponse({ ok: true, value: payload.value, skipped: true });
            }
            const env = ensureAdminEnv({
              ...payload,
              pagenow: "admin-ajax.php",
              url: payload.url || "/wp-admin/admin-ajax.php",
            }, "ajax");
            const aCtx = env.ctx;
            const aBridge = env.bridge;
            if (!tag || (aBridge.hooks.get(tag)?.length ?? 0) === 0) {
              return jsonResponse({ ok: true, value: payload.value, skipped: true, ...drainResponseMeta(aCtx, aBridge) });
            }
            aCtx.constants.set("DOING_AJAX", true);
            try {
              const phpVal = toPhpDeep(payload.value);
              const phpArgs = (Array.isArray(payload.args) ? payload.args : []).map((a: any) => toPhpDeep(a));
              const res = aCtx.callFn("apply_filters", [tag, phpVal, ...phpArgs]);
              return jsonResponse({ ok: true, value: deepToPlain(res), ...drainResponseMeta(aCtx, aBridge) });
            } finally {
              aCtx.constants.delete("DOING_AJAX");
            }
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
            // Run inside the isolated admin VM context so frontend ctx/is_admin() state is NEVER mutated
            // and cross-sandbox do_remote_action fan-out cannot AB-BA deadlock parallel plugin calls.
            const env = ensureAdminEnv({ ...payload, pagenow: phpStr(payload.pagenow || "index.php"), url: "/wp-admin/index.php" });
            const aCtx = env.ctx;
            const aBridge = env.bridge;
            aCtx.setGlobal("pagenow", phpStr(payload.pagenow || "index.php"));
            aCtx.setGlobal("typenow", "");
            aCtx.setGlobal("taxnow", "");
            aCtx.setGlobal("hook_suffix", phpStr(payload.pagenow || "index.php"));
            aCtx.callFn("set_current_screen", ["dashboard"]);
            try {
              if ((aBridge.didActionCounts.get("init") ?? 0) === 0) {
                aCtx.callFn("do_action", ["init"]);
              }
              aCtx.callFn("do_action", ["admin_head"]);
              aCtx.callFn("do_action", ["admin_notices"]);
            } catch (e) {
              if (!(e instanceof PhpExitSignal)) {
                // Non-fatal notice errors should not break admin bootstrap
              }
            }
            return jsonResponse({
              ok: true,
              html: aCtx.flushRootOutput(),
              admin_menus: aBridge.adminMenus.map((m) => ({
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
              const localizedCopy = aBridge.localizedScripts.slice();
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
                localized: localizedCopy,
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
              // Canonical WordPress admin_action_{$action} support (e.g. /wp-admin/post.php?post=100&action=elementor)
              if (slug.startsWith("admin_action:")) {
                const actionName = slug.slice("admin_action:".length);
                const actionHook = `admin_action_${actionName}`;
                aCtx.callFn("do_action", ["admin_menu"]);
                aCtx.callFn("set_current_screen", [pagenow]);
                aCtx.callFn("do_action", ["admin_init"]);
                if (aBridge.pendingRedirect) {
                  try { aCtx.callFn("do_action", ["shutdown"]); } catch {}
                  menu = { slug, title: actionName, menuTitle: actionName, capability: "edit_posts", hookSuffix: actionHook };
                  return jsonResponse(serializeAdminResult());
                }
                if ((aBridge.hooks.get(actionHook)?.length ?? 0) > 0) {
                  hookSuffix = actionHook;
                  menu = { slug, title: actionName, menuTitle: actionName, capability: "edit_posts", hookSuffix: actionHook };
                  aCtx.resetOutput();
                  try {
                    aCtx.callFn("do_action", [actionHook]);
                  } catch (ae) {
                    if (ae instanceof PhpExitSignal) {
                      didExit = true;
                    } else {
                      throw ae;
                    }
                  }
                  bodyHtml = aCtx.flushRootOutput();
                  return jsonResponse(serializeAdminResult());
                }
                return jsonResponse(serializeAdminResult());
              }
              aCtx.callFn("do_action", ["admin_menu"]);
              // Match exact slug, query-carrying slug (e.g. `wc-admin&path=/extensions`), or base slug prefix
              const reqPath = phpStr(payload.get?.path ?? "");
              const slugWithPath = reqPath ? `${slug}&path=${reqPath}` : "";
              const findMenu = (pred: (m: any) => boolean) =>
                aBridge.adminMenus.find((m) => pred(m) && Boolean(m.cb)) ||
                aBridge.adminMenus.find((m) => pred(m)) ||
                null;
              const baseMenu = findMenu((m) => m.slug === slug);
              menu =
                (slugWithPath ? findMenu((m) => m.slug === slugWithPath) : null) ||
                baseMenu ||
                findMenu((m) => m.slug.startsWith(`${slug}&`)) ||
                null;
              if (!menu) {
                return jsonResponse(serializeAdminResult());
              }
              // Canonical WordPress wp-admin/admin.php: $page_hook & get_current_screen()->id always
              // resolve from the base `$_GET['page']` slug (e.g. `woocommerce_page_wc-admin`), never
              // from query-carrying submenu aliases like `wc-admin&path=/analytics/overview`.
              hookSuffix = (baseMenu && baseMenu.hookSuffix) || menu.hookSuffix || `toplevel_page_${slug}`;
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
              aCtx.callFn("do_action", [`admin_print_styles-${hookSuffix}`]);
              aCtx.callFn("do_action", ["admin_print_styles"]);
              aCtx.callFn("do_action", [`admin_print_scripts-${hookSuffix}`]);
              aCtx.callFn("do_action", ["admin_print_scripts"]);
              aCtx.callFn("do_action", [`admin_head-${hookSuffix}`]);
              aCtx.callFn("do_action", ["admin_head"]);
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
              aCtx.callFn("do_action", [`admin_footer-${hookSuffix}`]);
              aCtx.callFn("do_action", [`admin_print_footer_scripts-${hookSuffix}`]);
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
        return jsonResponse({
          ok: false,
          error: String(err?.message ?? err),
          php_files: Array.isArray(err?.__gpFiles) ? err.__gpFiles : [],
          php_hook: typeof err?.__gpHook === "string" ? err.__gpHook : "",
          stack: String(err?.stack ?? ""),
        }, 500);
      }
    },
  };
}

let activeProfFn: (() => string) | null = null;

function jsonResponse(data: any, status = 200): Response {
  const headers: Record<string, string> = { "content-type": "application/json" };
  if (jsProfOn && activeProfFn) {
    const txt = activeProfFn();
    activeProfFn = null;
    if (txt) headers["x-gopress-js-profile"] = encodeURIComponent(txt);
  }
  return new Response(JSON.stringify(data), { status, headers });
}
