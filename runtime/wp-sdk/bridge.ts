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
    delete(key: string): void;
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
}

export interface RegisteredRestRoute {
  namespace: string;
  route: string;
  methods: string[];
  callbackId: string;
  cb: any;
  permissionCb?: any;
  args?: any;
}

export class HostBridge {
  cfg: HostConfig;
  optionCache: Map<string, string> = new Map();
  decodedOptionCache: Map<string, any> = new Map();
  missingOptionCache: Set<string> = new Set();
  registeredHostItems: Set<string> = new Set();
  runtimeCache: Map<string, any> = new Map();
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
  localizedScripts: Array<{ handle: string; objectName: string; data: any }> = [];
  themeSupports: Map<string, any> = new Map();
  navMenus: Map<string, string> = new Map();
  sidebars: Array<any> = [];
  adminMenus: Array<{ title: string; menuTitle: string; capability: string; slug: string; cb?: any }> = [];
  remoteHookTags: Set<string> = new Set();
  remoteShortcodes: Set<string> = new Set();
  moduleSlug = "site";
  currentSource = "slicevm:plugin";
  reqId = "";
  private nextCbId = 1;

  constructor(cfg: HostConfig) {
    this.cfg = cfg;
  }

  seedOptions(opts: Record<string, string> | undefined): void {
    this.optionCache.clear();
    this.decodedOptionCache.clear();
    this.missingOptionCache.clear();
    if (!opts) return;
    for (const [k, v] of Object.entries(opts)) {
      this.optionCache.set(k, v);
    }
  }

  /** Idempotent host registration RPC — fires at most once per sandbox lifetime. */
  callHostOnce(dedupKey: string, op: string, params: Record<string, any> = {}): any {
    if (this.registeredHostItems.has(dedupKey)) return true;
    this.registeredHostItems.add(dedupKey);
    return this.callHost(op, params);
  }

  /** Synchronous RPC into GoPress Core via SliceVM's native Slice.fetchSync */
  callHost(op: string, params: Record<string, any> = {}): any {
    if (!this.cfg.rpcUrl) return null;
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
      if (!parsed.ok) return null;
      return parsed.data;
    } catch {
      return null;
    }
  }

  registerHook(tag: string, cb: any, priority = 10, acceptedArgs = 1): string {
    const id = `${this.moduleSlug}:cb_${this.nextCbId++}`;
    const rec: HookCallbackRecord = {
      id,
      tag,
      priority,
      acceptedArgs,
      source: this.currentSource,
      cb,
    };
    const list = this.hooks.get(tag) ?? [];
    list.push(rec);
    list.sort((a, b) => a.priority - b.priority);
    this.hooks.set(tag, list);
    this.callbacksById.set(id, rec);
    return id;
  }

  registerShortcode(tag: string, cb: any): void {
    this.shortcodes.set(tag, cb);
  }

  registerRestRoute(namespace: string, route: string, methods: string[], cb: any, permissionCb?: any, args?: any): string {
    const callbackId = `${this.moduleSlug}:rest:${namespace}:${route}:${methods.join(",")}`;
    this.restRoutes.set(callbackId, { namespace, route, methods, callbackId, cb, permissionCb, args });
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
