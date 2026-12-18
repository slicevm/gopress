// Native Go-backed PHP `zip` (`ZipArchive`) and `gd` (`GdImage`, `getimagesize`, `image*`) extension shims.
import { PhpArray, deref } from "./array.ts";
import { phpInt, phpStr } from "./coercion.ts";
import type { PhpContext } from "./context.ts";
import type { HostBridge } from "../wp-sdk/bridge.ts";

function strToBase64(str: string): string {
  const bytes = new Uint8Array(str.length);
  for (let i = 0; i < str.length; i++) bytes[i] = str.charCodeAt(i) & 0xff;
  if (typeof btoa === "function") {
    let bin = "";
    for (let i = 0; i < bytes.length; i++) bin += String.fromCharCode(bytes[i]);
    return btoa(bin);
  }
  return "";
}

function base64ToStr(b64: string): string {
  if (!b64) return "";
  if (typeof atob === "function") return atob(b64);
  return "";
}

export function installZipAndGDExtensions(ctx: PhpContext, bridge: HostBridge): void {
  // ---------------- ZipArchive (backed by Go stdlib archive/zip) ----------------
  class PhpZipArchive {
    static CREATE = 1;
    static EXCL = 2;
    static CHECKCONS = 4;
    static OVERWRITE = 8;
    static RDONLY = 16;
    static ER_OK = 0;
    static ER_MULTIDISK = 1;
    static ER_RENAME = 2;
    static ER_CLOSE = 3;
    static ER_SEEK = 4;
    static ER_READ = 5;
    static ER_WRITE = 6;
    static ER_CRC = 7;
    static ER_ZIPCLOSED = 8;
    static ER_NOENT = 9;
    static ER_EXISTS = 10;
    static ER_OPEN = 11;
    static ER_TMPOPEN = 12;
    static ER_ZLIB = 13;
    static ER_MEMORY = 14;
    static ER_CHANGED = 15;
    static ER_COMPNOTSUPP = 16;
    static ER_EOF = 17;
    static ER_INVAL = 18;
    static ER_NOZIP = 19;
    static ER_INTERNAL = 20;
    static ER_INCONS = 21;
    static ER_REMOVE = 22;
    static ER_DELETED = 23;
    static FL_NOCASE = 1;
    static FL_NODIR = 2;

    status = 0;
    statusSys = 0;
    numFiles = 0;
    filename = "";
    comment = "";

    private opened = false;
    private dirty = false;
    private sourceB64 = "";
    private entries: Array<{ name: string; content_b64?: string; content?: string; is_dir?: boolean; size: number; compressed_size: number; crc: number; mtime: number }> = [];

    open(filename: any, flags: any = 0): true | number {
      const path = phpStr(filename);
      const fl = phpInt(flags);
      this.filename = path;
      this.entries = [];
      this.sourceB64 = "";
      this.dirty = false;
      this.status = 0;
      const isCreate = (fl & PhpZipArchive.CREATE) !== 0 || (fl & PhpZipArchive.OVERWRITE) !== 0;

      // Try inspecting an existing zip file (from host or VFS) unless OVERWRITE
      if ((fl & PhpZipArchive.OVERWRITE) === 0) {
        const res = bridge.callHost("zip_inspect", { path });
        if (res && Array.isArray(res.entries)) {
          this.opened = true;
          this.entries = res.entries.map((e: any) => ({
            name: String(e.name || ""),
            is_dir: Boolean(e.is_dir),
            size: Number(e.size || 0),
            compressed_size: Number(e.compressed_size || 0),
            crc: Number(e.crc || 0),
            mtime: Number(e.mtime || 0),
          }));
          this.numFiles = this.entries.length;
          return true;
        }
        // Fallback: check in-memory VFS
        const vfsRaw = ctx.readVirtualFile(path);
        if (vfsRaw !== null && vfsRaw.length > 0) {
          const b64 = strToBase64(vfsRaw);
          const vRes = bridge.callHost("zip_inspect", { content_b64: b64 });
          if (vRes && Array.isArray(vRes.entries)) {
            this.opened = true;
            this.sourceB64 = b64;
            this.entries = vRes.entries.map((e: any) => ({
              name: String(e.name || ""),
              is_dir: Boolean(e.is_dir),
              size: Number(e.size || 0),
              compressed_size: Number(e.compressed_size || 0),
              crc: Number(e.crc || 0),
              mtime: Number(e.mtime || 0),
            }));
            this.numFiles = this.entries.length;
            return true;
          }
        }
      }

      if (isCreate) {
        this.opened = true;
        this.dirty = true;
        this.numFiles = 0;
        return true;
      }
      this.status = PhpZipArchive.ER_NOENT;
      return PhpZipArchive.ER_NOENT;
    }

    addFromString(name: any, content: any): boolean {
      if (!this.opened) return false;
      const n = phpStr(name).replace(/\\/g, "/").replace(/^\/+/, "");
      const s = phpStr(content);
      const b64 = strToBase64(s);
      const idx = this.entries.findIndex((e) => e.name === n);
      const rec = { name: n, content_b64: b64, is_dir: false, size: s.length, compressed_size: s.length, crc: 0, mtime: Math.floor(Date.now() / 1000) };
      if (idx >= 0) this.entries[idx] = rec;
      else this.entries.push(rec);
      this.numFiles = this.entries.length;
      this.dirty = true;
      return true;
    }

    addFile(filepath: any, entryname?: any): boolean {
      if (!this.opened) return false;
      const src = phpStr(filepath);
      const target = entryname !== undefined && entryname !== null && phpStr(entryname) !== "" ? phpStr(entryname) : src.replace(/^.*[\\/]/, "");
      const raw = ctx.callFn("file_get_contents", [src]);
      if (raw === false || raw === null || raw === undefined) return false;
      return this.addFromString(target, raw);
    }

    addEmptyDir(dirname: any): boolean {
      if (!this.opened) return false;
      let n = phpStr(dirname).replace(/\\/g, "/").replace(/^\/+/, "");
      if (!n.endsWith("/")) n += "/";
      if (!this.entries.some((e) => e.name === n)) {
        this.entries.push({ name: n, is_dir: true, size: 0, compressed_size: 0, crc: 0, mtime: Math.floor(Date.now() / 1000) });
        this.numFiles = this.entries.length;
        this.dirty = true;
      }
      return true;
    }

    getNameIndex(index: any): string | false {
      const i = phpInt(index);
      return i >= 0 && i < this.entries.length ? this.entries[i].name : false;
    }

    locateName(name: any, flags: any = 0): number | false {
      const target = phpStr(name);
      const fl = phpInt(flags);
      const noCase = (fl & PhpZipArchive.FL_NOCASE) !== 0;
      const noDir = (fl & PhpZipArchive.FL_NODIR) !== 0;
      for (let i = 0; i < this.entries.length; i++) {
        let cand = this.entries[i].name;
        if (noDir) cand = cand.replace(/^.*\//, "");
        if (noCase ? cand.toLowerCase() === target.toLowerCase() : cand === target) return i;
      }
      return false;
    }

    statIndex(index: any): PhpArray | false {
      const i = phpInt(index);
      if (i < 0 || i >= this.entries.length) return false;
      const e = this.entries[i];
      return PhpArray.from({
        name: e.name,
        index: i,
        crc: e.crc,
        size: e.size,
        mtime: e.mtime,
        comp_size: e.compressed_size,
        comp_method: 8,
      });
    }

    statName(name: any, flags: any = 0): PhpArray | false {
      const idx = this.locateName(name, flags);
      return idx === false ? false : this.statIndex(idx);
    }

    getFromName(name: any, _len?: any, flags: any = 0): string | false {
      const idx = this.locateName(name, flags);
      return idx === false ? false : this.getFromIndex(idx);
    }

    getFromIndex(index: any): string | false {
      const i = phpInt(index);
      if (i < 0 || i >= this.entries.length) return false;
      const e = this.entries[i];
      if (e.content_b64 !== undefined) return base64ToStr(e.content_b64);
      const params: Record<string, any> = { name: e.name };
      if (this.sourceB64) params.content_b64 = this.sourceB64;
      else params.path = this.filename;
      const res = bridge.callHost("zip_read_entry", params);
      if (!res || typeof res.content_b64 !== "string") return false;
      e.content_b64 = res.content_b64;
      return base64ToStr(res.content_b64);
    }

    deleteIndex(index: any): boolean {
      const i = phpInt(index);
      if (i < 0 || i >= this.entries.length) return false;
      this.entries.splice(i, 1);
      this.numFiles = this.entries.length;
      this.dirty = true;
      return true;
    }

    deleteName(name: any): boolean {
      const idx = this.locateName(name);
      return idx === false ? false : this.deleteIndex(idx);
    }

    renameName(oldName: any, newName: any): boolean {
      const idx = this.locateName(oldName);
      if (idx === false) return false;
      this.entries[idx].name = phpStr(newName);
      this.dirty = true;
      return true;
    }

    extractTo(dest: any, entries?: any): boolean {
      if (!this.opened) return false;
      const params: Record<string, any> = { dest: phpStr(dest) };
      if (this.sourceB64) params.content_b64 = this.sourceB64;
      else params.path = this.filename;
      if (entries !== undefined && entries !== null) {
        const e = deref(entries);
        params.entries = e instanceof PhpArray ? e.values().map(phpStr) : [phpStr(e)];
      }
      const res = bridge.callHost("zip_extract", params);
      return Boolean(res && typeof res.extracted === "number");
    }

    getStatusString(): string {
      return this.status === 0 ? "No error" : `ZipArchive error ${this.status}`;
    }

    close(): boolean {
      if (!this.opened) return false;
      let ok = true;
      if (this.dirty) {
        // Hydrate any unmodified existing entries before re-packing
        for (let i = 0; i < this.entries.length; i++) {
          if (!this.entries[i].is_dir && this.entries[i].content_b64 === undefined) {
            this.getFromIndex(i);
          }
        }
        const res = bridge.callHost("zip_create", {
          path: this.filename,
          entries: this.entries.map((e) => ({ name: e.name, content_b64: e.content_b64 || "", is_dir: Boolean(e.is_dir) })),
        });
        if (res && typeof res.content_b64 === "string") {
          this.sourceB64 = res.content_b64;
          ctx.writeVirtualFile(this.filename, base64ToStr(res.content_b64));
        } else {
          ok = false;
        }
      }
      this.opened = false;
      this.dirty = false;
      return ok;
    }
  }
  ctx.defineClass("ZipArchive", PhpZipArchive);

  // ---------------- GD Image Extension (backed by Go stdlib image/*) ----------------
  ctx.constants.set("IMG_GIF", 1);
  ctx.constants.set("IMG_JPG", 2);
  ctx.constants.set("IMG_JPEG", 2);
  ctx.constants.set("IMG_PNG", 4);
  ctx.constants.set("IMG_WBMP", 8);
  ctx.constants.set("IMG_WEBP", 32);
  ctx.constants.set("IMAGETYPE_GIF", 1);
  ctx.constants.set("IMAGETYPE_JPEG", 2);
  ctx.constants.set("IMAGETYPE_PNG", 3);
  ctx.constants.set("IMAGETYPE_BMP", 6);
  ctx.constants.set("IMAGETYPE_WEBP", 18);

  class GdImage {
    width: number;
    height: number;
    sourcePath = "";
    sourceB64 = "";
    fillColor: { r: number; g: number; b: number; a: number } | null = null;
    cropRect: { x: number; y: number; width: number; height: number } | null = null;
    resizeTarget: { width: number; height: number } | null = null;
    destroyed = false;

    constructor(w: number, h: number) {
      this.width = Math.max(1, Math.floor(w));
      this.height = Math.max(1, Math.floor(h));
    }
  }
  ctx.defineClass("GdImage", GdImage);

  ctx.defineFn("gd_info", () =>
    PhpArray.from({
      "GD Version": "bundled (GoPress native Go image/*)",
      "FreeType Support": false,
      "GIF Read Support": true,
      "GIF Create Support": true,
      "JPEG Support": true,
      "PNG Support": true,
      "WebP Support": true,
    })
  );
  ctx.defineFn("imagetypes", () => 1 | 2 | 4 | 32);

  const mimeMap: Record<number, string> = {
    1: "image/gif",
    2: "image/jpeg",
    3: "image/png",
    6: "image/bmp",
    18: "image/webp",
  };
  const extMap: Record<number, string> = {
    1: ".gif",
    2: ".jpeg",
    3: ".png",
    6: ".bmp",
    18: ".webp",
  };
  ctx.defineFn("image_type_to_mime_type", (t: any) => mimeMap[phpInt(t)] || "application/octet-stream");
  ctx.defineFn("image_type_to_extension", (t: any, includeDot: any = true) => {
    const e = extMap[phpInt(t)];
    if (!e) return false;
    return includeDot ? e : e.slice(1);
  });

  const buildSizeResult = (info: any): PhpArray | false => {
    if (!info || !info.width || !info.height) return false;
    const arr = new PhpArray();
    arr.set(0, Number(info.width));
    arr.set(1, Number(info.height));
    arr.set(2, Number(info.type || 3));
    arr.set(3, `width="${info.width}" height="${info.height}"`);
    arr.set("bits", Number(info.bits || 8));
    arr.set("channels", Number(info.channels || 4));
    arr.set("mime", String(info.mime || "image/png"));
    return arr;
  };

  ctx.defineFn("getimagesize", (filename: any) => {
    const path = phpStr(filename);
    let info = bridge.callHost("gd_inspect", { path });
    if (!info || !info.width) {
      const vfs = ctx.readVirtualFile(path);
      if (vfs) info = bridge.callHost("gd_inspect", { content_b64: strToBase64(vfs) });
    }
    return buildSizeResult(info);
  });
  ctx.defineFn("getimagesizefromstring", (data: any) => {
    const raw = phpStr(data);
    if (!raw) return false;
    const info = bridge.callHost("gd_inspect", { content_b64: strToBase64(raw) });
    return buildSizeResult(info);
  });

  const loadGdFromPath = (filename: any): GdImage | false => {
    const path = phpStr(filename);
    let info = bridge.callHost("gd_inspect", { path });
    let b64 = "";
    if (!info || !info.width) {
      const vfs = ctx.readVirtualFile(path);
      if (!vfs) return false;
      b64 = strToBase64(vfs);
      info = bridge.callHost("gd_inspect", { content_b64: b64 });
    }
    if (!info || !info.width) return false;
    const img = new GdImage(info.width, info.height);
    img.sourcePath = b64 ? "" : path;
    img.sourceB64 = b64;
    return img;
  };

  ctx.defineFn("imagecreatetruecolor", (w: any, h: any) => new GdImage(phpInt(w), phpInt(h)));
  ctx.defineFn("imagecreate", (w: any, h: any) => new GdImage(phpInt(w), phpInt(h)));
  ctx.defineFn("imagecreatefrompng", loadGdFromPath);
  ctx.defineFn("imagecreatefromjpeg", loadGdFromPath);
  ctx.defineFn("imagecreatefromgif", loadGdFromPath);
  ctx.defineFn("imagecreatefromwebp", loadGdFromPath);
  ctx.defineFn("imagecreatefromstring", (data: any) => {
    const raw = phpStr(data);
    if (!raw) return false;
    const b64 = strToBase64(raw);
    const info = bridge.callHost("gd_inspect", { content_b64: b64 });
    if (!info || !info.width) return false;
    const img = new GdImage(info.width, info.height);
    img.sourceB64 = b64;
    return img;
  });

  ctx.defineFn("imagesx", (img: any) => (deref(img) instanceof GdImage ? deref(img).width : false));
  ctx.defineFn("imagesy", (img: any) => (deref(img) instanceof GdImage ? deref(img).height : false));
  ctx.defineFn("imagealphablending", () => true);
  ctx.defineFn("imagesavealpha", () => true);
  ctx.defineFn("imageinterlace", () => 0);
  ctx.defineFn("imagecolorallocate", (_img: any, r: any, g: any, b: any) => ((phpInt(r) & 0xff) << 16) | ((phpInt(g) & 0xff) << 8) | (phpInt(b) & 0xff));
  ctx.defineFn("imagecolorallocatealpha", (_img: any, r: any, g: any, b: any, a: any) => ((phpInt(a) & 0x7f) << 24) | ((phpInt(r) & 0xff) << 16) | ((phpInt(g) & 0xff) << 8) | (phpInt(b) & 0xff));
  ctx.defineFn("imagefill", (img: any, _x: any, _y: any, color: any) => {
    const g = deref(img);
    if (!(g instanceof GdImage)) return false;
    const c = phpInt(color);
    const alpha7 = (c >>> 24) & 0x7f;
    g.fillColor = { r: (c >>> 16) & 0xff, g: (c >>> 8) & 0xff, b: c & 0xff, a: Math.round((127 - alpha7) * (255 / 127)) };
    return true;
  });

  const copyResample = (dst: any, src: any, _dx: any, _dy: any, sx: any, sy: any, dw: any, dh: any, sw: any, sh: any) => {
    const d = deref(dst);
    const s = deref(src);
    if (!(d instanceof GdImage) || !(s instanceof GdImage)) return false;
    d.sourcePath = s.sourcePath;
    d.sourceB64 = s.sourceB64;
    if (phpInt(sx) > 0 || phpInt(sy) > 0 || phpInt(sw) !== s.width || phpInt(sh) !== s.height) {
      d.cropRect = { x: phpInt(sx), y: phpInt(sy), width: phpInt(sw), height: phpInt(sh) };
    }
    d.resizeTarget = { width: phpInt(dw) || d.width, height: phpInt(dh) || d.height };
    d.width = d.resizeTarget.width;
    d.height = d.resizeTarget.height;
    return true;
  };
  ctx.defineFn("imagecopyresampled", copyResample);
  ctx.defineFn("imagecopyresized", copyResample);
  ctx.defineFn("imagecopy", (dst: any, src: any, dx: any, dy: any, sx: any, sy: any, sw: any, sh: any) =>
    copyResample(dst, src, dx, dy, sx, sy, sw, sh, sw, sh)
  );
  ctx.defineFn("imagecrop", (src: any, rect: any) => {
    const s = deref(src);
    const r = PhpArray.from(deref(rect));
    if (!(s instanceof GdImage)) return false;
    const w = phpInt(r.get("width") ?? s.width);
    const h = phpInt(r.get("height") ?? s.height);
    const out = new GdImage(w, h);
    out.sourcePath = s.sourcePath;
    out.sourceB64 = s.sourceB64;
    out.cropRect = { x: phpInt(r.get("x") ?? 0), y: phpInt(r.get("y") ?? 0), width: w, height: h };
    return out;
  });
  ctx.defineFn("imagescale", (src: any, newW: any, newH: any = -1) => {
    const s = deref(src);
    if (!(s instanceof GdImage)) return false;
    const w = Math.max(1, phpInt(newW));
    const h = phpInt(newH) > 0 ? phpInt(newH) : Math.max(1, Math.round((s.height * w) / Math.max(1, s.width)));
    const out = new GdImage(w, h);
    out.sourcePath = s.sourcePath;
    out.sourceB64 = s.sourceB64;
    out.resizeTarget = { width: w, height: h };
    return out;
  });

  const emitGd = (format: string, img: any, file?: any, quality?: any): boolean => {
    const g = deref(img);
    if (!(g instanceof GdImage) || g.destroyed) return false;
    const params: Record<string, any> = {
      format,
      width: g.width,
      height: g.height,
    };
    if (g.sourceB64) params.content_b64 = g.sourceB64;
    else if (g.sourcePath) params.path = g.sourcePath;
    if (g.fillColor) params.fill = g.fillColor;
    if (g.cropRect) params.crop = g.cropRect;
    if (g.resizeTarget) params.resize = g.resizeTarget;
    if (quality !== undefined && quality !== null) params.quality = phpInt(quality);
    const outFile = file !== undefined && file !== null && phpStr(file) !== "" ? phpStr(file) : "";
    if (outFile) params.out_path = outFile;

    const res = bridge.callHost("gd_transform", params);
    if (!res || typeof res.content_b64 !== "string") return false;
    const raw = base64ToStr(res.content_b64);
    if (outFile) {
      ctx.writeVirtualFile(outFile, raw);
    } else {
      ctx.echo(raw);
    }
    return true;
  };
  ctx.defineFn("imagepng", (img: any, file?: any, quality?: any) => emitGd("png", img, file, quality));
  ctx.defineFn("imagejpeg", (img: any, file?: any, quality?: any) => emitGd("jpeg", img, file, quality));
  ctx.defineFn("imagegif", (img: any, file?: any) => emitGd("gif", img, file));
  ctx.defineFn("imagedestroy", (img: any) => {
    const g = deref(img);
    if (g instanceof GdImage) {
      g.destroyed = true;
      return true;
    }
    return false;
  });
}
