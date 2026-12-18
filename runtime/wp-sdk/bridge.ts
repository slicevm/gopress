import { jsProfOn, profAdd, profNow } from "../php-rt/prof.ts";
import { dirtyTrackerBox } from "../php-rt/array.ts";
import type { PhpContext } from "../php-rt/context.ts";

declare const process: { env?: Record<string, string | undefined> } | undefined;

const FRAG_L0_MAX_ENTRIES = 512;
const FRAG_L0_MAX_BYTES = 131072; // 128 KB max per L0 fragment entry

let cachedFragL0Mode: string | null = null;
function getFragL0Mode(): string {
  if (cachedFragL0Mode === null) {
    cachedFragL0Mode = typeof process !== "undefined" ? (process?.env?.GOPRESS_MEMO_FRAGMENTS ?? "1") : "1";
  }
  return cachedFragL0Mode;
}

// Strict allowlist of read-only Host RPC operations safe inside a pure L0 fragment.
// Note: wp_create_nonce is intentionally EXCLUDED so L0 never caches raw nonce tokens
// (L1 Go MemoCache handles per-user nonce-split templating).
const PURE_L0_HOST_OPS = new Set<string>([
  "get_option",
  "get_post",
  "get_posts",
  "get_post_meta",
  "get_term_meta",
  "get_user_meta",
  "get_terms",
  "get_object_terms",
  "get_taxonomy",
  "get_post_type",
  "get_permalink",
  "get_user",
  "get_user_by",
  "wp_cache_get",
  "get_transient",
  "load_lazy_module",
  "get_bundle_descriptor",
  "get_routing_meta",
  "batch_register",
  "register_post_type",
  "register_taxonomy",
  "register_rest_route",
  "register_block_type",
  "check_file_exists",
  "read_upload_file",
  "list_upload_dir",
  "get_attachment_metadata",
  "get_nav_menu_items",
  "get_nav_menus",
  "get_comments",
  "zip_inspect",
  "zip_read_entry",
  "gd_inspect",
]);

function fnv1aHex(s: string): string {
  let h1 = 0x811c9dc5 >>> 0;
  let h2 = 0x050c5d1f >>> 0;
  for (let i = 0; i < s.length; i++) {
    const c = s.charCodeAt(i);
    h1 ^= c & 0xff;
    h1 = Math.imul(h1, 0x01000193) >>> 0;
    h2 ^= (c >>> 8) ^ (c & 0xff);
    h2 = Math.imul(h2, 0x01000193) >>> 0;
  }
  return h1.toString(16).padStart(8, "0") + h2.toString(16).padStart(8, "0");
}

/**
 * @gopress/wp-sdk — Synchronous Host RPC Bridge (SliceVM -> GoPress Core)
 * Uses SliceVM's native Slice.fetchSync() to execute synchronous WordPress Core calls
 * without JS async/await coloring, authenticated with a per-process shared token.
 */

declare const Slice: {
  fetchSync(url: string, init?: { method?: string; headers?: Record<string, string>; body?: string }): {
    status: number;
    ok: boolean;
    _body?: string;
  };
  checkpoint(): number;
  restore(id: number): void;
  releaseCheckpoint(id: number): void;
  kv: {
    get(key: string): string | null;
    set(key: string, val: string): void;
    del(key: string): void;
  };
};

export interface HostConfig {
  rpcUrl: string;
  token: string;
  siteUrl: string;
  homeUrl: string;
  themeSlug: string;
  parentThemeSlug?: string;
}

export interface HookCallbackRecord {
  id: string;
  tag: string;
  priority: number;
  acceptedArgs: number;
  source: string;
  cb: any;
  fn?: ((...args: any[]) => any) | null;
}

export interface RegisteredRestRoute {
  namespace: string;
  route: string;
  methods: string[];
  callbackId: string;
  cb: any;
  permissionCb?: any;
  args?: any;
  schemaCb?: any;
}

export interface AdminMenuRecord {
  parentSlug: string;
  title: string;
  menuTitle: string;
  capability: string;
  slug: string;
  icon: string;
  position: number;
  hookSuffix: string;
  cb?: any;
}

export class HostBridge {
  cfg: HostConfig;
  optionCache: Map<string, string> = new Map();
  decodedOptionCache: Map<string, any> = new Map();
  missingOptionCache: Set<string> = new Set();
  registeredHostItems: Set<string> = new Set();
  runtimeCache: Map<string, any> = new Map();
  cacheMissKeys: Set<string> = new Set();
  reqReadCache: Map<string, any> = new Map();
  nonPersistentGroups: Set<string> = new Set();
  pendingRedirect: { location: string; status: number; headers: Record<string, string> } | null = null;
  pendingHeaders: Record<string, string> = {};
  hooks: Map<string, HookCallbackRecord[]> = new Map();
  callbacksById: Map<string, HookCallbackRecord> = new Map();
  shortcodes: Map<string, any> = new Map();
  restRoutes: Map<string, RegisteredRestRoute> = new Map();
  didActionCounts: Map<string, number> = new Map();
  filterStack: string[] = [];
  registeredStyles: Map<string, { handle: string; src: string; deps: string[]; ver: string; media: string }> = new Map();
  registeredScripts: Map<string, { handle: string; src: string; deps: string[]; ver: string; inFooter: boolean }> = new Map();
  enqueuedStyles: Array<{ handle: string; src: string; deps: string[]; ver: string; media: string }> = [];
  enqueuedScripts: Array<{ handle: string; src: string; deps: string[]; ver: string; inFooter: boolean }> = [];
  inlineStyles: Map<string, string[]> = new Map();
  inlineScripts: Map<string, { before: string[]; after: string[] }> = new Map();
  localizedScripts: Array<{ handle: string; objectName: string; data: any }> = [];
  printedStyles: Set<string> = new Set();
  printedScripts: Set<string> = new Set();
  themeSupports: Map<string, any> = new Map();
  navMenus: Map<string, string> = new Map();
  sidebars: Array<any> = [];
  adminMenus: AdminMenuRecord[] = [];
  removedMenus: Set<string> = new Set();
  removedSubmenus: Set<string> = new Set();
  remoteHookTags: Set<string> = new Set();
  remoteShortcodes: Set<string> = new Set();
  moduleSlug = "site";
  currentSource = "slicevm:plugin";
  reqId = "";
  dataEpoch = "";
  fragL0Hits = 0;
  fragL0Misses = 0;
  fragDirtySkips = 0;
  trackedStaticProps: Array<[any, string]> = [];
  private purityStack: number[] = [];
  private l0KeyRing: string[] = [];
  private l0KeySet: Set<string> = new Set();
  private nextCbId = 1;

  constructor(cfg: HostConfig) {
    this.cfg = cfg;
  }

  seedOptions(opts: Record<string, string> | undefined): void {
    if (!opts) return;
    // Incremental option cache sync: keep decodedOptionCache warm for unchanged options
    // (avoids re-unserializing large 19KB+ options like rewrite_rules when an unrelated option changes!).
    const incoming = new Set<string>();
    for (const [k, v] of Object.entries(opts)) {
      incoming.add(k);
      const prev = this.optionCache.get(k);
      if (prev !== v) {
        this.optionCache.set(k, v);
        this.decodedOptionCache.delete(k);
        this.missingOptionCache.delete(k);
      }
    }
    for (const k of Array.from(this.optionCache.keys())) {
      if (!incoming.has(k)) {
        this.optionCache.delete(k);
        this.decodedOptionCache.delete(k);
      }
    }
  }

  /** Invalidate per-request L1 read cache entries matching prefix (or all if omitted). */
  invalidateReadCache(prefix?: string): void {
    if (!prefix) {
      this.reqReadCache.clear();
      return;
    }
    for (const k of Array.from(this.reqReadCache.keys())) {
      if (k.startsWith(prefix)) this.reqReadCache.delete(k);
    }
  }

  batchRegisterQueue: Array<{ op: string; params: Record<string, any> }> | null = null;

  beginBatchRegistrations(): void {
    this.batchRegisterQueue = [];
  }

  flushBatchRegistrations(): void {
    const q = this.batchRegisterQueue;
    this.batchRegisterQueue = null;
    if (!q || q.length === 0) return;
    this.callHost("batch_register", { items: q });
  }

  /** Idempotent host registration RPC — fires at most once per sandbox lifetime. */
  callHostOnce(dedupKey: string, op: string, params: Record<string, any> = {}): any {
    if (this.registeredHostItems.has(dedupKey)) return true;
    this.registeredHostItems.add(dedupKey);
    if (this.batchRegisterQueue !== null) {
      this.batchRegisterQueue.push({ op, params });
      return true;
    }
    return this.callHost(op, params);
  }

  lastError = "";

  /** Synchronous RPC into GoPress Core via SliceVM's native Slice.fetchSync */
  callHost(op: string, params: Record<string, any> = {}): any {
    this.lastError = "";
    if (this.purityStack.length > 0 && !this.isPureL0Op(op, params)) {
      for (let i = 0; i < this.purityStack.length; i++) {
        this.purityStack[i] |= 1;
      }
    }
    if (!this.cfg.rpcUrl) return null;
    const t0 = jsProfOn ? profNow() : 0;
    try {
      const res = Slice.fetchSync(this.cfg.rpcUrl, {
        method: "POST",
        headers: {
          "content-type": "application/json",
          "x-gopress-token": this.cfg.token,
        },
        body: JSON.stringify({ op, req_id: this.reqId || undefined, params }),
      });
      if (!res || !res._body) return null;
      const parsed = JSON.parse(res._body);
      if (!parsed.ok) {
        this.lastError = parsed.error ? String(parsed.error) : "host rpc error";
        return null;
      }
      return parsed.data;
    } catch (err: any) {
      this.lastError = err?.message ? String(err.message) : String(err ?? "host rpc error");
      return null;
    } finally {
      if (jsProfOn) profAdd("rpc:" + op, profNow() - t0);
    }
  }

  private isPureL0Op(op: string, params?: Record<string, any>): boolean {
    if (PURE_L0_HOST_OPS.has(op)) return true;
    if (op === "wpdb_query") {
      const mode = String(params?.mode ?? "");
      if (mode && mode !== "exec") return true;
      const sql = String(params?.sql ?? "").trim().toUpperCase();
      return sql.startsWith("SELECT ") || sql.startsWith("SHOW ") || sql.startsWith("DESCRIBE ") || sql.startsWith("EXPLAIN ");
    }
    return false;
  }

  private captureAssetMark() {
    const inStyleLens = new Map<string, number>();
    for (const [k, v] of this.inlineStyles.entries()) inStyleLens.set(k, v.length);
    const inScriptLens = new Map<string, [number, number]>();
    for (const [k, v] of this.inlineScripts.entries()) inScriptLens.set(k, [v.before.length, v.after.length]);
    return {
      styles: this.enqueuedStyles.length,
      scripts: this.enqueuedScripts.length,
      localized: this.localizedScripts.length,
      inStyleLens,
      inScriptLens,
    };
  }

  private diffAssetOps(mark: ReturnType<HostBridge["captureAssetMark"]>) {
    const styles = this.enqueuedStyles.slice(mark.styles);
    const scripts = this.enqueuedScripts.slice(mark.scripts);
    const localized = this.localizedScripts.slice(mark.localized);
    const inlineStyles: Array<[string, string[]]> = [];
    for (const [k, v] of this.inlineStyles.entries()) {
      const prev = mark.inStyleLens.get(k) ?? 0;
      if (v.length > prev) inlineStyles.push([k, v.slice(prev)]);
    }
    const inlineScripts: Array<[string, string[], string[]]> = [];
    for (const [k, v] of this.inlineScripts.entries()) {
      const prev = mark.inScriptLens.get(k) ?? [0, 0];
      const b = v.before.length > prev[0] ? v.before.slice(prev[0]) : [];
      const a = v.after.length > prev[1] ? v.after.slice(prev[1]) : [];
      if (b.length > 0 || a.length > 0) inlineScripts.push([k, b, a]);
    }
    if (styles.length === 0 && scripts.length === 0 && localized.length === 0 && inlineStyles.length === 0 && inlineScripts.length === 0) {
      return null;
    }
    return { styles, scripts, localized, inlineStyles, inlineScripts };
  }

  private replayAssetOps(ops: any): void {
    if (!ops) return;
    if (Array.isArray(ops.styles)) {
      for (let i = 0; i < ops.styles.length; i++) this.enqueuedStyles.push(ops.styles[i]);
    }
    if (Array.isArray(ops.scripts)) {
      for (let i = 0; i < ops.scripts.length; i++) this.enqueuedScripts.push(ops.scripts[i]);
    }
    if (Array.isArray(ops.localized)) {
      for (let i = 0; i < ops.localized.length; i++) this.localizedScripts.push(ops.localized[i]);
    }
    if (Array.isArray(ops.inlineStyles)) {
      for (let i = 0; i < ops.inlineStyles.length; i++) {
        const [k, list] = ops.inlineStyles[i];
        let arr = this.inlineStyles.get(k);
        if (!arr) { arr = []; this.inlineStyles.set(k, arr); }
        for (let j = 0; j < list.length; j++) arr.push(list[j]);
      }
    }
    if (Array.isArray(ops.inlineScripts)) {
      for (let i = 0; i < ops.inlineScripts.length; i++) {
        const [k, before, after] = ops.inlineScripts[i];
        let pair = this.inlineScripts.get(k);
        if (!pair) { pair = { before: [], after: [] }; this.inlineScripts.set(k, pair); }
        for (let j = 0; j < before.length; j++) pair.before.push(before[j]);
        for (let j = 0; j < after.length; j++) pair.after.push(after[j]);
      }
    }
  }

  /**
   * Plan 04 L0 In-Isolate Fragment Memoization (<0.6 us via Slice.kv).
   * Strictly keyed by Go's multi-domain dataEpoch + userId + fragment arguments,
   * and guarded by Host RPC purity stack, PhpContext purity flags, and DirtyTracker
   * external PHP singleton/global mutation detection.
   */
  memoFragmentL0(
    ctx: PhpContext,
    userId: number,
    kind: string,
    tag: string,
    keyPayload: string,
    fn: () => string,
  ): string {
    const mode = getFragL0Mode();
    if (mode === "0" || !this.dataEpoch || typeof Slice === "undefined" || !Slice?.kv) {
      return fn();
    }
    const key = `f0:${this.moduleSlug}:${this.dataEpoch}:${userId}:${kind}:${tag}:${fnv1aHex(keyPayload)}`;
    try {
      const hitRaw = Slice.kv.get(key);
      if (typeof hitRaw === "string" && hitRaw.length > 0) {
        const parsed = JSON.parse(hitRaw);
        if (parsed && typeof parsed.r === "string") {
          if (parsed.a) this.replayAssetOps(parsed.a);
          if (typeof parsed.e === "string" && parsed.e.length > 0) ctx.echo(parsed.e);
          this.fragL0Hits++;
          return parsed.r;
        }
      }
    } catch {}

    this.fragL0Misses++;
    const tracker = dirtyTrackerBox.current;
    const mutBefore = tracker.mutGen;
    const globalSnap: Array<[string, any]> = [];
    for (const [gk, gref] of ctx.globals.entries()) {
      if (gk !== "GLOBALS") globalSnap.push([gk, gref.value]);
    }
    const globalCountBefore = ctx.globals.size;
    const staticPairs = this.trackedStaticProps;
    const staticSnap = staticPairs.length > 0 ? new Array<any>(staticPairs.length) : null;
    if (staticSnap) {
      for (let i = 0; i < staticPairs.length; i++) {
        staticSnap[i] = staticPairs[i][0][staticPairs[i][1]];
      }
    }
    const purityBefore = ctx.purityFlagsMask();
    const assetMark = this.captureAssetMark();
    const hdrCountBefore = ctx.responseHeaders.length;
    const redirectBefore = this.pendingRedirect;
    this.purityStack.push(0);
    ctx.obStart();
    const t0 = Date.now();
    let retVal = "";
    let echoed = "";
    let threw = false;
    try {
      retVal = fn();
    } catch (e) {
      threw = true;
      throw e;
    } finally {
      echoed = ctx.obGetClean();
      const impureMask = this.purityStack.pop() ?? 1;
      if (echoed.length > 0) ctx.echo(echoed);
      if (!threw) {
        const elapsedMs = Date.now() - t0;
        let mutatedGlobal = ctx.globals.size !== globalCountBefore;
        if (!mutatedGlobal) {
          for (let i = 0; i < globalSnap.length; i++) {
            const ref = ctx.globals.get(globalSnap[i][0]);
            if (!ref || ref.value !== globalSnap[i][1]) {
              mutatedGlobal = true;
              break;
            }
          }
        }
        let mutatedStatic = false;
        if (staticSnap) {
          for (let i = 0; i < staticPairs.length; i++) {
            if (staticPairs[i][0][staticPairs[i][1]] !== staticSnap[i]) {
              mutatedStatic = true;
              break;
            }
          }
        }
        const mutatedHeap = tracker.mutGen !== mutBefore || mutatedGlobal || mutatedStatic;
        if (mutatedHeap) {
          this.fragDirtySkips++;
        } else {
          const purityAfter = ctx.purityFlagsMask();
          const pure =
            impureMask === 0 &&
            purityAfter === purityBefore &&
            ctx.responseHeaders.length === hdrCountBefore &&
            this.pendingRedirect === redirectBefore;
          const admitCost = mode === "always" || elapsedMs >= 5;
          if (pure && admitCost) {
            const assetOps = this.diffAssetOps(assetMark);
            const serialized = JSON.stringify(
              assetOps ? { r: retVal, e: echoed, a: assetOps } : (echoed ? { r: retVal, e: echoed } : { r: retVal }),
            );
            if (serialized.length <= FRAG_L0_MAX_BYTES) {
              try {
                if (!this.l0KeySet.has(key)) {
                  if (this.l0KeyRing.length >= FRAG_L0_MAX_ENTRIES) {
                    const victim = this.l0KeyRing.shift();
                    if (victim) {
                      this.l0KeySet.delete(victim);
                      try { Slice.kv.del(victim); } catch {}
                    }
                  }
                  this.l0KeyRing.push(key);
                  this.l0KeySet.add(key);
                }
                Slice.kv.set(key, serialized);
              } catch {}
            }
          }
        }
      }
    }
    return retVal;
  }

  private callableKey(cb: any): string {
    if (typeof cb === "string") return `fn:${cb}`;
    if (typeof cb === "function") return cb.name ? `js:${cb.name}` : "closure";
    if (cb && typeof cb === "object") {
      let c0: any;
      let c1: any;
      if (typeof cb.get === "function") {
        c0 = cb.get(0);
        c1 = cb.get(1);
      } else if (Array.isArray(cb) && cb.length >= 2) {
        c0 = cb[0];
        c1 = cb[1];
      }
      if (c0 !== undefined && typeof c1 === "string" && c1 !== "") {
        if (typeof c0 === "string") return `cls:${c0}::${c1}`;
        if (c0 && typeof c0 === "object") {
          const cls = c0.__phpClass || c0.constructor?.__phpClass || c0.constructor?.name || "obj";
          return `obj:${cls}::${c1}`;
        }
      }
    }
    return `cb_${this.nextCbId++}`;
  }

  registerHook(tag: string, cb: any, priority = 10, acceptedArgs = 1, resolvedFn?: ((...args: any[]) => any) | null): string {
    // Deterministic content-addressed callback ID scoped to (moduleSlug, tag, priority, callableKey)
    // so autoscaled replicas always assign identical callback IDs even if unrelated boot hooks differ.
    const baseId = `${this.moduleSlug}:${tag}:${priority}:${this.callableKey(cb)}`;
    let id = baseId;
    let dup = 1;
    while (this.callbacksById.has(id)) {
      dup++;
      id = `${baseId}#${dup}`;
    }
    const rec: HookCallbackRecord = {
      id,
      tag,
      priority,
      acceptedArgs,
      source: this.currentSource,
      cb,
      fn: resolvedFn,
    };
    const prev = this.hooks.get(tag);
    // Copy-on-write hook list: guarantees readers (apply_filters / do_action) never need `.slice()`!
    const list = prev ? prev.slice() : [];
    const prevLen = list.length;
    list.push(rec);
    if (prevLen > 0 && priority < list[prevLen - 1].priority) {
      list.sort((a, b) => a.priority - b.priority);
    }
    this.hooks.set(tag, list);
    this.callbacksById.set(id, rec);
    return id;
  }

  registerShortcode(tag: string, cb: any): void {
    this.shortcodes.set(tag, cb);
  }

  registerRestRoute(namespace: string, route: string, methods: string[], cb: any, permissionCb?: any, args?: any, schemaCb?: any): string {
    const callbackId = `${this.moduleSlug}:rest:${namespace}:${route}:${methods.join(",")}`;
    this.restRoutes.set(callbackId, { namespace, route, methods, callbackId, cb, permissionCb, args, schemaCb });
    return callbackId;
  }

  exportManifest(): {
    hooks: Array<{ id: string; tag: string; priority: number; accepted_args: number; source: string }>;
    shortcodes: string[];
    rest_routes: Array<{ namespace: string; route: string; methods: string[]; callback_id: string }>;
  } {
    const hooksOut: Array<{ id: string; tag: string; priority: number; accepted_args: number; source: string }> = [];
    for (const list of this.hooks.values()) {
      for (const rec of list) {
        hooksOut.push({
          id: rec.id,
          tag: rec.tag,
          priority: rec.priority,
          accepted_args: rec.acceptedArgs,
          source: rec.source,
        });
      }
    }
    const restOut: Array<{ namespace: string; route: string; methods: string[]; callback_id: string }> = [];
    for (const r of this.restRoutes.values()) {
      restOut.push({
        namespace: r.namespace,
        route: r.route,
        methods: r.methods,
        callback_id: r.callbackId,
      });
    }
    return {
      hooks: hooksOut,
      shortcodes: Array.from(this.shortcodes.keys()),
      rest_routes: restOut,
    };
  }
}
