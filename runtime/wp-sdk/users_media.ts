/**
 * @gopress/wp-sdk — Users, User Meta, Authors, Media Attachments & Featured Images
 */

import { PhpArray, PhpContext, deref, phpBool, phpInt, phpStr } from "../php-rt/context.ts";
import { HostBridge } from "./bridge.ts";
import { RequestState, WP_User, escHtml, escUrl } from "./types.ts";

function deepPhpWrap(val: any): any {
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
}

export function installUsersAndMediaAPI(ctx: PhpContext, bridge: HostBridge, state: RequestState): void {
  ctx.defineClass("WP_User", WP_User);

  // Canonical WordPress Core WP_Role & WP_Roles (powers wp_roles(), wp_roles_init, add_role(), remove_role())
  class WP_Role_RT {
    static __php_meta = { n: "WP_Role", p: "", i: [], f: 0, file: "", m: {}, pr: {} };
    name = "";
    capabilities: PhpArray = new PhpArray();
    constructor(role = "", caps?: any) {
      this.name = phpStr(role);
      this.capabilities = PhpArray.from(deref(caps));
    }
    add_cap(cap: string, grant = true) { this.capabilities.set(phpStr(cap), phpBool(grant)); }
    remove_cap(cap: string) { this.capabilities.unset(phpStr(cap)); }
    has_cap(cap: string) { return phpBool(this.capabilities.get(phpStr(cap))); }
  }
  class WP_Roles_RT {
    static __php_meta = { n: "WP_Roles", p: "", i: [], f: 0, file: "", m: {}, pr: {} };
    roles: PhpArray = new PhpArray();
    role_objects: PhpArray = new PhpArray();
    role_names: PhpArray = new PhpArray();
    role_key = "wp_user_roles";
    use_db = true;
    constructor() {
      const defaults: Array<[string, string, Record<string, boolean>]> = [
        ["administrator", "Administrator", { manage_options: true, edit_posts: true, publish_posts: true, read: true }],
        ["editor", "Editor", { edit_posts: true, publish_posts: true, read: true }],
        ["author", "Author", { edit_posts: true, publish_posts: true, read: true }],
        ["contributor", "Contributor", { edit_posts: true, read: true }],
        ["subscriber", "Subscriber", { read: true }],
      ];
      for (const [slug, name, caps] of defaults) {
        this.add_role(slug, name, PhpArray.from(caps));
      }
    }
    add_role(role: string, displayName: string, capabilities?: any) {
      const r = phpStr(role);
      if (!r) return null;
      const caps = PhpArray.from(deref(capabilities));
      this.roles.set(r, PhpArray.from({ name: phpStr(displayName), capabilities: caps }));
      const obj = new WP_Role_RT(r, caps);
      this.role_objects.set(r, obj);
      this.role_names.set(r, phpStr(displayName));
      return obj;
    }
    remove_role(role: string) {
      const r = phpStr(role);
      this.roles.unset(r);
      this.role_objects.unset(r);
      this.role_names.unset(r);
    }
    get_role(role: string) { return this.role_objects.get(phpStr(role)) ?? null; }
    is_role(role: string) { return this.role_names.has(phpStr(role)); }
    get_names() { return this.role_names; }
    add_cap(role: string, cap: string, grant = true) {
      const r = this.get_role(role);
      if (r) r.add_cap(cap, grant);
    }
    remove_cap(role: string, cap: string) {
      const r = this.get_role(role);
      if (r) r.remove_cap(cap);
    }
  }
  ctx.defineClass("WP_Role", WP_Role_RT);
  ctx.defineClass("WP_Roles", WP_Roles_RT);
  const wpRolesInst = new WP_Roles_RT();
  ctx.setGlobal("wp_roles", wpRolesInst);
  ctx.defineFn("wp_roles", () => {
    let cur = ctx.getGlobal("wp_roles");
    if (!cur || !(cur instanceof WP_Roles_RT)) {
      cur = wpRolesInst;
      ctx.setGlobal("wp_roles", cur);
    }
    return cur;
  });
  ctx.defineFn("add_role", (role: string, displayName: string, caps?: any) => wpRolesInst.add_role(role, displayName, caps));
  ctx.defineFn("remove_role", (role: string) => wpRolesInst.remove_role(role));
  ctx.defineFn("get_role", (role: string) => wpRolesInst.get_role(role));
  ctx.defineFn("get_editable_roles", () => {
    const rolesObj = ctx.callFn("wp_roles", []);
    const allRoles = rolesObj && rolesObj.roles instanceof PhpArray ? rolesObj.roles : wpRolesInst.roles;
    return ctx.callFn("apply_filters", ["editable_roles", allRoles]);
  });
  ctx.defineFn("translate_user_role", (name: any) => {
    // Strip WP core role context suffix ("Editor|User role" -> "Editor")
    const s = phpStr(name);
    const bar = s.indexOf("|");
    return bar >= 0 ? s.slice(0, bar) : s;
  });

  const hydrateUserRoleCaps = (u: WP_User): WP_User => {
    for (const rName of u.roles.values()) {
      const roleObj = wpRolesInst.get_role(phpStr(rName));
      if (roleObj && roleObj.capabilities instanceof PhpArray) {
        for (const [ck, cv] of roleObj.capabilities.entries()) {
          if (cv && !u.allcaps.has(ck)) u.allcaps.set(ck, true);
        }
      }
    }
    return u;
  };

  const loadUserById = (uid: number): WP_User | null => {
    if (uid <= 0) return null;
    if (state.user && Number(state.user.id ?? state.user.ID) === uid) {
      return hydrateUserRoleCaps(new WP_User(state.user));
    }
    const raw = bridge.callHost("get_userdata", { user_id: uid });
    return raw && typeof raw === "object" && (raw.id || raw.ID) ? hydrateUserRoleCaps(new WP_User(raw)) : null;
  };

  // Users & Capabilities
  ctx.defineFn("wp_get_current_user", () => hydrateUserRoleCaps(new WP_User(state.user ?? {})));
  ctx.defineFn("get_current_user_id", () => Number(state.user?.id ?? state.user?.ID ?? 0) || 0);
  ctx.defineFn("get_userdata", (uid: any) => loadUserById(phpInt(uid)) ?? false);
  ctx.defineFn("get_user_by", (field: string, val: any) => {
    const raw = bridge.callHost("get_user_by", { field: phpStr(field), value: phpStr(val) });
    return raw && typeof raw === "object" && (raw.id || raw.ID) ? new WP_User(raw) : false;
  });
  ctx.defineFn("user_can", (user: any, cap: string) => {
    const u = user instanceof WP_User ? user : typeof user === "number" ? loadUserById(user) : new WP_User(user);
    return u ? u.has_cap(phpStr(cap)) : false;
  });
  ctx.defineFn("get_user_meta", (userId: any, key = "", single = false) => {
    const res = bridge.callHost("get_user_meta", { user_id: phpInt(userId), key: phpStr(key), single: phpBool(single) });
    if (Array.isArray(res) || (res && typeof res === "object" && !single)) return deepPhpWrap(res);
    return res ?? (phpBool(single) ? "" : new PhpArray());
  });
  ctx.defineFn("update_user_meta", (userId: any, key: string, val: any) =>
    Boolean(bridge.callHost("update_user_meta", { user_id: phpInt(userId), key: phpStr(key), value: val instanceof PhpArray ? val.toPlain() : val }))
  );
  ctx.defineFn("add_user_meta", (userId: any, key: string, val: any, unique = false) =>
    bridge.callHost("add_user_meta", { user_id: phpInt(userId), key: phpStr(key), value: val instanceof PhpArray ? val.toPlain() : val, unique: phpBool(unique) }) ?? false
  );
  ctx.defineFn("delete_user_meta", (userId: any, key: string, val: any = "") =>
    Boolean(bridge.callHost("delete_user_meta", { user_id: phpInt(userId), key: phpStr(key), value: val instanceof PhpArray ? val.toPlain() : val }))
  );

  // Real Author Template Tags (backed by wp_users + wp_usermeta)
  ctx.defineFn("get_the_author_meta", (field = "", uid?: any) => {
    const id = uid !== undefined && uid !== null && phpInt(uid) > 0 ? phpInt(uid) : phpInt(state.currentPost?.post_author ?? 0);
    const f = phpStr(field);
    if (f === "ID" || f === "id") return id;
    const u = loadUserById(id);
    if (u) {
      switch (f) {
        case "display_name": return u.display_name;
        case "user_nicename": case "nicename": return u.user_nicename;
        case "user_login": case "login": return u.user_login;
        case "user_email": case "email": return u.user_email;
        case "user_url": case "url": return u.user_url;
      }
      if (f) {
        return phpStr(ctx.callFn("get_user_meta", [id, f, true]));
      }
    }
    return "";
  });
  ctx.defineFn("get_the_author", () => phpStr(ctx.callFn("get_the_author_meta", ["display_name"])) || "admin");
  ctx.defineFn("the_author", () => ctx.echo(ctx.callFn("get_the_author")));

  // Media, Attachments & Featured Images
  const resolvePostId = (p?: any): number => {
    if (!p) return phpInt(state.currentPost?.ID ?? 0);
    if (typeof p === "object" && p.ID) return phpInt(p.ID);
    return phpInt(p);
  };

  ctx.defineFn("get_post_thumbnail_id", (p?: any) => {
    const pid = resolvePostId(p);
    if (pid <= 0) return 0;
    return phpInt(ctx.callFn("get_post_meta", [pid, "_thumbnail_id", true]));
  });
  ctx.defineFn("has_post_thumbnail", (p?: any) => phpInt(ctx.callFn("get_post_thumbnail_id", [p])) > 0);

  ctx.defineFn("wp_get_attachment_url", (attId: any) => {
    const id = phpInt(attId);
    if (id <= 0) return false;
    const info = bridge.callHost("get_attachment_info", { attachment_id: id });
    return info && info.url ? phpStr(info.url) : false;
  });
  ctx.defineFn("wp_get_attachment_metadata", (attId: any) => {
    const id = phpInt(attId);
    if (id <= 0) return false;
    const info = bridge.callHost("get_attachment_info", { attachment_id: id });
    if (!info || !info.metadata) return false;
    return deepPhpWrap(info.metadata);
  });
  ctx.defineFn("wp_get_attachment_image_src", (attId: any, size: any = "thumbnail") => {
    const id = phpInt(attId);
    if (id <= 0) return false;
    const info = bridge.callHost("get_attachment_info", { attachment_id: id });
    if (!info || !info.url) return false;
    let url = phpStr(info.url);
    let width = Number(info.metadata?.width ?? 0) || 0;
    let height = Number(info.metadata?.height ?? 0) || 0;
    let isIntermediate = false;
    const szName = typeof size === "string" ? size : "";
    if (szName && szName !== "full" && info.metadata?.sizes?.[szName]) {
      const sInfo = info.metadata.sizes[szName];
      if (sInfo.file) {
        const slash = url.lastIndexOf("/");
        url = (slash >= 0 ? url.slice(0, slash + 1) : "") + phpStr(sInfo.file);
        width = Number(sInfo.width ?? width) || width;
        height = Number(sInfo.height ?? height) || height;
        isIntermediate = true;
      }
    }
    return PhpArray.from([url, width, height, isIntermediate]);
  });
  ctx.defineFn("wp_get_attachment_image", (attId: any, size: any = "thumbnail", _icon = false, attr: any = new PhpArray()) => {
    const id = phpInt(attId);
    const src = ctx.callFn("wp_get_attachment_image_src", [id, size]);
    if (!(src instanceof PhpArray)) return "";
    const info = bridge.callHost("get_attachment_info", { attachment_id: id });
    const url = phpStr(src.get(0));
    const w = phpInt(src.get(1));
    const h = phpInt(src.get(2));
    const szSlug = typeof size === "string" ? size : "custom";
    const attrs: Record<string, string> = {
      src: escUrl(url),
      class: `attachment-${szSlug} size-${szSlug} wp-post-image`,
      alt: info?.alt && info.alt !== "<nil>" ? phpStr(info.alt) : "",
    };
    if (w > 0) attrs.width = String(w);
    if (h > 0) attrs.height = String(h);
    const extra = deref(attr);
    if (extra instanceof PhpArray) {
      for (const [k, v] of extra.entries()) attrs[phpStr(k)] = phpStr(v);
    }
    const attrStr = Object.entries(attrs)
      .map(([k, v]) => `${escHtml(k)}="${escHtml(v)}"`)
      .join(" ");
    return `<img ${attrStr} />`;
  });
  ctx.defineFn("get_the_post_thumbnail", (p?: any, size: any = "post-thumbnail", attr: any = "") => {
    const thumbId = phpInt(ctx.callFn("get_post_thumbnail_id", [p]));
    if (thumbId <= 0) return "";
    return ctx.callFn("wp_get_attachment_image", [thumbId, size, false, attr]);
  });
  ctx.defineFn("the_post_thumbnail", (size: any = "post-thumbnail", attr: any = "") => {
    ctx.echo(ctx.callFn("get_the_post_thumbnail", [null, size, attr]));
  });
  ctx.defineFn("get_the_post_thumbnail_url", (p?: any, size: any = "post-thumbnail") => {
    const thumbId = phpInt(ctx.callFn("get_post_thumbnail_id", [p]));
    if (thumbId <= 0) return false;
    const src = ctx.callFn("wp_get_attachment_image_src", [thumbId, size]);
    return src instanceof PhpArray ? phpStr(src.get(0)) : false;
  });
  ctx.defineFn("wp_upload_dir", () => {
    const now = new Date();
    const ym = `/${now.getUTCFullYear()}/${String(now.getUTCMonth() + 1).padStart(2, "0")}`;
    const baseurl = `${bridge.cfg.siteUrl}/wp-content/uploads`;
    const basedir = "wp-content/uploads";
    return new PhpArray([
      ["path", basedir + ym],
      ["url", baseurl + ym],
      ["subdir", ym],
      ["basedir", basedir],
      ["baseurl", baseurl],
      ["error", false],
    ]);
  });
  ctx.defineFn("wp_get_upload_dir", () => ctx.callFn("wp_upload_dir", []));
  // Bridge static asset writes/reads under wp-content/uploads/ (e.g. Elementor post-N.css)
  // to GoPress Core's zero-trust OCap uploads storage so compiled CSS is served directly at 0.1ms.
  const uploadRelOf = (p: any): string => {
    const norm = ctx.normalizeVfsPath(phpStr(p));
    return norm.startsWith("uploads/") ? norm.slice("uploads/".length) : "";
  };
  const STATIC_DATA_EXT_RE = /\.(json|svg|css|js|txt|xml|csv|html|htm|md|map|mo|po|ya?ml)$/i;
  const moduleAssetRelOf = (p: any): string => {
    const norm = ctx.normalizeVfsPath(phpStr(p));
    if ((norm.startsWith("plugins/") || norm.startsWith("themes/")) && STATIC_DATA_EXT_RE.test(norm)) {
      return norm;
    }
    return "";
  };
  const missingModuleAssets = new Set<string>();
  const readModuleAssetCached = (modRel: string): string | null => {
    const cached = ctx.vfsFiles.get(modRel);
    if (cached !== undefined) return cached;
    if (missingModuleAssets.has(modRel)) return null;
    const raw = bridge.callHost("read_module_file", { rel: modRel });
    if (typeof raw === "string") {
      ctx.vfsFiles.set(modRel, raw);
      return raw;
    }
    missingModuleAssets.add(modRel);
    return null;
  };
  const origPut = ctx.functions.get("file_put_contents");
  ctx.defineFn("file_put_contents", (p: string, data: any) => {
    const s = phpStr(data);
    const rel = uploadRelOf(p);
    if (rel) {
      const written = bridge.callHost("write_upload_file", { rel, content: s });
      if (typeof written === "number") {
        ctx.vfsFiles.set("uploads/" + rel, s);
        return written;
      }
      ctx.vfsFiles.delete("uploads/" + rel);
      return false;
    }
    return origPut ? origPut(p, data) : s.length;
  });
  const origGet = ctx.functions.get("file_get_contents");
  ctx.defineFn("file_get_contents", (p: string) => {
    const rel = uploadRelOf(p);
    if (rel) {
      const cached = ctx.vfsFiles.get("uploads/" + rel);
      if (cached !== undefined) return cached;
      const raw = bridge.callHost("read_upload_file", { rel });
      if (typeof raw === "string") {
        ctx.vfsFiles.set("uploads/" + rel, raw);
        return raw;
      }
      return false;
    }
    const modRel = moduleAssetRelOf(p);
    if (modRel) {
      const raw = readModuleAssetCached(modRel);
      if (raw !== null) return raw;
    }
    return origGet ? origGet(p) : false;
  });
  const origExists = ctx.functions.get("file_exists");
  ctx.defineFn("file_exists", (p: string) => {
    const rel = uploadRelOf(p);
    if (rel) {
      if (ctx.vfsFiles.has("uploads/" + rel)) return true;
      const raw = bridge.callHost("read_upload_file", { rel });
      if (typeof raw === "string") {
        ctx.vfsFiles.set("uploads/" + rel, raw);
        return true;
      }
      return false;
    }
    const modRel = moduleAssetRelOf(p);
    if (modRel && readModuleAssetCached(modRel) !== null) return true;
    return origExists ? origExists(p) : false;
  });
  const readUploadAssetCached = (rel: string): string | null => {
    const key = "uploads/" + rel;
    const cached = ctx.vfsFiles.get(key);
    if (cached !== undefined) return cached;
    const raw = bridge.callHost("read_upload_file", { rel });
    if (typeof raw === "string") {
      ctx.vfsFiles.set(key, raw);
      return raw;
    }
    return null;
  };
  const origIsFile = ctx.functions.get("is_file");
  ctx.defineFn("is_file", (p: string) => {
    const rel = uploadRelOf(p);
    if (rel && readUploadAssetCached(rel) !== null) return true;
    const modRel = moduleAssetRelOf(p);
    if (modRel && readModuleAssetCached(modRel) !== null) return true;
    return origIsFile ? origIsFile(p) : false;
  });
  const origIsReadable = ctx.functions.get("is_readable");
  ctx.defineFn("is_readable", (p: string) => {
    const rel = uploadRelOf(p);
    if (rel && readUploadAssetCached(rel) !== null) return true;
    const modRel = moduleAssetRelOf(p);
    if (modRel && readModuleAssetCached(modRel) !== null) return true;
    return origIsReadable ? origIsReadable(p) : false;
  });
  const origFilesize = ctx.functions.get("filesize");
  ctx.defineFn("filesize", (p: string) => {
    const rel = uploadRelOf(p);
    if (rel) {
      const raw = readUploadAssetCached(rel);
      if (raw !== null) return raw.length;
    }
    const modRel = moduleAssetRelOf(p);
    if (modRel) {
      const raw = readModuleAssetCached(modRel);
      if (raw !== null) return raw.length;
    }
    return origFilesize ? origFilesize(p) : false;
  });
  const origIsWritable = ctx.functions.get("is_writable");
  ctx.defineFn("wp_mkdir_p", (p: any) => {
    const norm = ctx.normalizeVfsPath(phpStr(p)).replace(/\/+$/, "");
    if (norm) ctx.vfsDirs.add(norm);
    return true;
  });
  ctx.defineFn("wp_is_writable", (p: string) => ctx.callFn("is_writable", [p]));
  ctx.defineFn("wp_delete_file", (p: string) => { ctx.callFn("unlink", [p]); });
  ctx.defineFn("is_writable", (p: string) => {
    const norm = ctx.normalizeVfsPath(phpStr(p));
    if (norm === "uploads" || norm.startsWith("uploads/")) return true;
    return origIsWritable ? origIsWritable(p) : false;
  });
  ctx.defineFn("is_writeable", (p: string) => ctx.callFn("is_writable", [p]));
  const origUnlink = ctx.functions.get("unlink");
  ctx.defineFn("unlink", (p: string) => {
    const rel = uploadRelOf(p);
    if (rel) {
      ctx.vfsFiles.delete("uploads/" + rel);
      bridge.callHost("delete_upload_file", { rel });
      return true;
    }
    return origUnlink ? origUnlink(p) : true;
  });
  const origRename = ctx.functions.get("rename");
  ctx.defineFn("rename", (oldPath: string, newPath: string) => {
    const oldRel = uploadRelOf(oldPath);
    const newRel = uploadRelOf(newPath);
    if (oldRel && newRel) {
      const content = ctx.callFn("file_get_contents", [oldPath]);
      if (content === false) return false;
      const ok = ctx.callFn("file_put_contents", [newPath, content]);
      if (ok === false) return false;
      ctx.callFn("unlink", [oldPath]);
      return true;
    }
    return origRename ? origRename(oldPath, newPath) : false;
  });

  // WordPress Core WP_Filesystem API (OCap-sandboxed to GoPress's VFS + uploads RPC)
  class WP_Filesystem_Base {
    method = "direct";
    errors: any = null;
    __m_abspath() { return phpStr(ctx.constants.get("ABSPATH") ?? "/"); }
    __m_wp_content_dir() { return phpStr(ctx.constants.get("WP_CONTENT_DIR") ?? "/wp-content"); }
    __m_find_folder(folder: any) { return phpStr(folder); }
    __m_exists(file: any) { return !!ctx.callFn("file_exists", [phpStr(file)]); }
    __m_is_file(file: any) { return !!ctx.callFn("is_file", [phpStr(file)]); }
    __m_is_dir(path: any) {
      const p = phpStr(path);
      const norm = ctx.normalizeVfsPath(p).replace(/\/+$/, "");
      if (norm === "uploads" || norm.startsWith("uploads/")) return true;
      return !!ctx.callFn("is_dir", [p]);
    }
    __m_is_readable(file: any) { return !!ctx.callFn("is_readable", [phpStr(file)]); }
    __m_is_writable(file: any) { return !!ctx.callFn("is_writable", [phpStr(file)]); }
    __m_size(file: any) { return ctx.callFn("filesize", [phpStr(file)]); }
    __m_get_contents(file: any) { return ctx.callFn("file_get_contents", [phpStr(file)]); }
    __m_put_contents(file: any, contents: any, _mode?: any) {
      return ctx.callFn("file_put_contents", [phpStr(file), phpStr(contents)]) !== false;
    }
    __m_delete(file: any, _recursive?: any, _type?: any) {
      return !!ctx.callFn("unlink", [phpStr(file)]);
    }
    __m_move(source: any, destination: any, _overwrite?: any) {
      return !!ctx.callFn("rename", [phpStr(source), phpStr(destination)]);
    }
    __m_mkdir(path: any) { return !!ctx.callFn("wp_mkdir_p", [phpStr(path)]); }
    __m_rmdir(_path: any) { return true; }
    __m_chmod(_file: any) { return true; }
  }
  class WP_Filesystem_Direct extends WP_Filesystem_Base {
    constructor(_arg?: any) { super(); }
  }
  ctx.defineClass("WP_Filesystem_Base", WP_Filesystem_Base);
  ctx.defineClass("WP_Filesystem_Direct", WP_Filesystem_Direct);
  ctx.defineFn("WP_Filesystem", (_args?: any, _context?: any, _relaxed?: any) => {
    const cur = ctx.getGlobal("wp_filesystem");
    if (!cur || typeof cur !== "object") {
      ctx.setGlobal("wp_filesystem", new WP_Filesystem_Direct());
    }
    return true;
  });
  ctx.defineFn("get_site_icon_url", () => {
    const iconId = phpInt(ctx.callFn("get_option", ["site_icon", 0]));
    if (iconId > 0) {
      const u = ctx.callFn("wp_get_attachment_url", [iconId]);
      if (u) return phpStr(u);
    }
    return "";
  });
}
