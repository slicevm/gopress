/**
 * GoPress Shared Precompiled SliceVM Runtime Host
 *
 * Packed ONCE into a single `gopress-runtime.cas` archive shared across ALL WordPress plugins
 * and themes via read-only OS mmap pages. Each plugin/theme still runs in its own zero-trust
 * SliceVM OCap sandbox process (--allow-net, --fuel, --memory, DB/Mail guards) and receives its
 * lightweight BundleDescriptor + SHA-256-verified module archive on boot (or lazily on secondary
 * worker isolates via authenticated Host RPC `get_bundle_descriptor`).
 */

import { createGoPressWorker } from "./index.ts";

declare const process: { env?: Record<string, string | undefined> } | undefined;

let activeWorker: { fetch(req: Request): Promise<Response> } | null = null;

export default {
  async fetch(req: Request): Promise<Response> {
    if (!activeWorker) {
      const clone = req.clone();
      const payload = await clone.json();
      let desc = payload?.bundle_descriptor;
      let inlineMods = payload?.inline_mods;
      if (!desc && payload?.rpc_url) {
        const tok = typeof process !== "undefined" ? (process?.env?.GOPRESS_BRIDGE_ID ?? "") : "";
        const resp = await fetch(payload.rpc_url, {
          method: "POST",
          headers: { "Content-Type": "application/json", "X-GoPress-Token": tok },
          body: JSON.stringify({ op: "get_bundle_descriptor", params: {} }),
        });
        if (resp.ok) {
          const parsed: any = await resp.json();
          if (parsed?.ok && parsed?.data?.bundle_descriptor) {
            desc = parsed.data.bundle_descriptor;
            inlineMods = parsed.data.inline_mods;
          }
        }
      }
      if (!desc) {
        return new Response(
          JSON.stringify({ ok: false, error: "shared runtime: missing bundle_descriptor on boot" }),
          { status: 400, headers: { "Content-Type": "application/json" } },
        );
      }
      activeWorker = createGoPressWorker({
        moduleSlug: desc.module_slug ?? "",
        moduleKind: desc.module_kind ?? "plugin",
        themeSlug: desc.theme_slug ?? "",
        parentThemeSlug: desc.parent_theme_slug || undefined,
        themeFunctions: desc.theme_functions || undefined,
        parentThemeFunctions: desc.parent_theme_functions || undefined,
        pluginEntries: Array.isArray(desc.plugin_entries) ? desc.plugin_entries : [],
        vfsPaths: Array.isArray(desc.vfs_paths) ? desc.vfs_paths : undefined,
        inlineMods: inlineMods && typeof inlineMods === "object" ? inlineMods : undefined,
        registerAll() {},
      });
    }
    return activeWorker.fetch(req);
  },
};
