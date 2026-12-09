/**
 * @gopress/wp-sdk — Gutenberg Block Registry, Dynamic register_block_type() & Block Parsing/Rendering
 */

import { PhpArray, PhpContext, deref, phpStr } from "../php-rt/context.ts";
import { HostBridge } from "./bridge.ts";
import { RequestState } from "./types.ts";

export interface RegisteredBlockType {
  name: string;
  render_callback: any;
  attributes: PhpArray;
  title: string;
  category: string;
}

const BLOCK_TOKEN_RE = /<!--\s+(\/)?wp:([a-z][a-z0-9_-]*(?:\/[a-z][a-z0-9_-]*)?)\s+(?:(\{[\s\S]*?\})\s+)?(\/)?-->/g;

function parseBlocksJS(src: string): any[] {
  if (!src || !src.includes("<!-- wp:")) {
    if (!src || !src.trim()) return [];
    return [{ blockName: null, attrs: {}, innerBlocks: [], innerHTML: src, innerContent: [src] }];
  }
  const root: any[] = [];
  const stack: any[] = [];
  let pos = 0;

  const pushFreeform = (chunk: string) => {
    if (!chunk) return;
    if (stack.length === 0) {
      if (chunk.trim()) root.push({ blockName: null, attrs: {}, innerBlocks: [], innerHTML: chunk, innerContent: [chunk] });
    } else {
      const top = stack[stack.length - 1];
      top.innerHTML += chunk;
      top.innerContent.push(chunk);
    }
  };

  BLOCK_TOKEN_RE.lastIndex = 0;
  let m: RegExpExecArray | null;
  while ((m = BLOCK_TOKEN_RE.exec(src)) !== null) {
    pushFreeform(src.slice(pos, m.index));
    const isClose = m[1] === "/";
    let name = m[2];
    if (!name.includes("/")) name = "core/" + name;
    let attrs: Record<string, any> = {};
    if (m[3]) {
      try { attrs = JSON.parse(m[3]); } catch { attrs = {}; }
    }
    const isSelfClose = m[4] === "/";
    if (isClose) {
      if (stack.length > 0) {
        const done = stack.pop();
        if (stack.length === 0) root.push(done);
        else {
          stack[stack.length - 1].innerBlocks.push(done);
          stack[stack.length - 1].innerContent.push(null);
        }
      }
    } else if (isSelfClose) {
      const blk = { blockName: name, attrs, innerBlocks: [], innerHTML: "", innerContent: [] };
      if (stack.length === 0) root.push(blk);
      else {
        stack[stack.length - 1].innerBlocks.push(blk);
        stack[stack.length - 1].innerContent.push(null);
      }
    } else {
      stack.push({ blockName: name, attrs, innerBlocks: [], innerHTML: "", innerContent: [] });
    }
    pos = BLOCK_TOKEN_RE.lastIndex;
  }
  pushFreeform(src.slice(pos));
  while (stack.length > 0) {
    const done = stack.pop();
    if (stack.length === 0) root.push(done);
    else stack[stack.length - 1].innerBlocks.push(done);
  }
  return root;
}

function blockToPhpArray(b: any): PhpArray {
  return new PhpArray([
    ["blockName", b.blockName],
    ["attrs", PhpArray.from(b.attrs ?? {})],
    ["innerBlocks", PhpArray.from((b.innerBlocks ?? []).map(blockToPhpArray))],
    ["innerHTML", b.innerHTML ?? ""],
    ["innerContent", PhpArray.from(b.innerContent ?? [])],
  ]);
}

export function installBlocksAPI(ctx: PhpContext, bridge: HostBridge, state: RequestState): void {
  const registryMap = new Map<string, RegisteredBlockType>();

  class WP_Block_Type_Registry_RT {
    private static instance: WP_Block_Type_Registry_RT | null = null;
    static get_instance(): WP_Block_Type_Registry_RT {
      if (!this.instance) this.instance = new WP_Block_Type_Registry_RT();
      return this.instance;
    }
    register(name: string, args: any = new PhpArray()): RegisteredBlockType {
      const n = phpStr(name);
      const a = PhpArray.from(deref(args));
      const rec: RegisteredBlockType = {
        name: n,
        render_callback: a.get("render_callback") ?? null,
        attributes: a.get("attributes") instanceof PhpArray ? a.get("attributes") : new PhpArray(),
        title: phpStr(a.get("title") ?? n),
        category: phpStr(a.get("category") ?? "widgets"),
      };
      registryMap.set(n, rec);
      return rec;
    }
    unregister(name: string): boolean {
      return registryMap.delete(phpStr(name));
    }
    is_registered(name: string): boolean {
      return registryMap.has(phpStr(name));
    }
    get_registered(name: string): RegisteredBlockType | null {
      return registryMap.get(phpStr(name)) ?? null;
    }
    get_all_registered(): PhpArray {
      const out = new PhpArray();
      for (const [k, v] of registryMap.entries()) out.set(k, v);
      return out;
    }
  }
  ctx.defineClass("WP_Block_Type_Registry", WP_Block_Type_Registry_RT);

  const registerBlock = (blockTypeOrPath: any, args: any = new PhpArray()) => {
    const a = PhpArray.from(deref(args)).clone();
    let blockName = phpStr(blockTypeOrPath);

    // Support block.json metadata path inside packed VFS
    if (blockName.endsWith("block.json") || blockName.includes("/") && !/^[a-z][a-z0-9-]*\/[a-z][a-z0-9-]*$/.test(blockName)) {
      const metaPath = ctx.normalizeVfsPath(blockName.endsWith("block.json") ? blockName : `${blockName.replace(/\/+$/, "")}/block.json`);
      const rawJson = ctx.vfsFiles.get(metaPath);
      if (rawJson) {
        try {
          const parsed = JSON.parse(rawJson);
          if (parsed.name) blockName = String(parsed.name);
          if (parsed.title && !a.has("title")) a.set("title", String(parsed.title));
          if (parsed.category && !a.has("category")) a.set("category", String(parsed.category));
          if (parsed.attributes && !a.has("attributes")) a.set("attributes", PhpArray.from(parsed.attributes));
        } catch {
          // ignore malformed metadata
        }
      }
    }
    const rec = WP_Block_Type_Registry_RT.get_instance().register(blockName, a);
    bridge.callHostOnce(`block:${blockName}`, "register_block_type", { name: blockName, has_callback: Boolean(rec.render_callback) });
    return rec;
  };

  ctx.defineFn("register_block_type", registerBlock);
  ctx.defineFn("register_block_type_from_metadata", registerBlock);
  ctx.defineFn("unregister_block_type", (name: string) => WP_Block_Type_Registry_RT.get_instance().unregister(name));

  const renderBlockObj = (b: any): string => {
    let inner = "";
    let childIdx = 0;
    const chunks: any[] = Array.isArray(b.innerContent) ? b.innerContent : [];
    const children: any[] = Array.isArray(b.innerBlocks) ? b.innerBlocks : [];
    for (const ch of chunks) {
      if (ch === null && childIdx < children.length) {
        inner += renderBlockObj(children[childIdx++]);
      } else if (typeof ch === "string") {
        inner += ch;
      }
    }
    if (!inner && b.innerHTML) inner = String(b.innerHTML);

    if (b.blockName) {
      const rec = registryMap.get(b.blockName);
      if (rec && rec.render_callback) {
        const mergedAttrs = new PhpArray();
        for (const [k, def] of rec.attributes.entries()) {
          if (def instanceof PhpArray && def.has("default")) mergedAttrs.set(k, def.get("default"));
        }
        for (const [k, v] of Object.entries(b.attrs ?? {})) mergedAttrs.set(k, v);
        const out = phpStr(ctx.callCallable(rec.render_callback, [mergedAttrs, inner, blockToPhpArray(b)]));
        return phpStr(ctx.callFn("apply_filters", ["render_block", out, blockToPhpArray(b)]));
      }
    }
    return inner;
  };

  ctx.defineFn("parse_blocks", (content: string) => PhpArray.from(parseBlocksJS(phpStr(content)).map(blockToPhpArray)));
  ctx.defineFn("render_block", (block: any) => {
    const plain = deref(block) instanceof PhpArray ? deref(block).toPlain() : deref(block);
    return plain && typeof plain === "object" ? renderBlockObj(plain) : "";
  });
  ctx.defineFn("do_blocks", (content: string) => {
    const s = phpStr(content);
    if (!s.includes("<!-- wp:")) return s;
    const parsed = parseBlocksJS(s);
    const hasLocalDynamic = (list: any[]): boolean =>
      list.some((b) => (b.blockName && registryMap.get(b.blockName)?.render_callback) || hasLocalDynamic(b.innerBlocks ?? []));
    if (hasLocalDynamic(parsed)) {
      return parsed.map(renderBlockObj).join("");
    }
    const remote = bridge.callHost("do_blocks", { content: s });
    return typeof remote === "string" ? remote : parsed.map(renderBlockObj).join("");
  });
  ctx.defineFn("has_blocks", (postOrContent?: any) => {
    let s = "";
    if (typeof postOrContent === "string") s = postOrContent;
    else if (postOrContent && typeof postOrContent === "object") s = phpStr(postOrContent.post_content ?? "");
    else s = phpStr(state.currentPost?.post_content ?? "");
    return s.includes("<!-- wp:");
  });
  ctx.defineFn("has_block", (blockName: string, postOrContent?: any) => {
    let s = "";
    if (typeof postOrContent === "string") s = postOrContent;
    else if (postOrContent && typeof postOrContent === "object") s = phpStr(postOrContent.post_content ?? "");
    else s = phpStr(state.currentPost?.post_content ?? "");
    let name = phpStr(blockName);
    if (name.startsWith("core/")) {
      const short = name.slice(5);
      return s.includes(`<!-- wp:${short} `) || s.includes(`<!-- wp:${short}-->`) || s.includes(`<!-- wp:${name} `);
    }
    return s.includes(`<!-- wp:${name} `) || s.includes(`<!-- wp:${name}-->`);
  });
}
