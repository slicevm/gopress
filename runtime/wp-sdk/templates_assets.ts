/**
 * @gopress/wp-sdk — Theme Templates, Menus, Enqueued Assets & Admin Screens
 */

import { PhpArray, PhpContext, deref, phpBool, phpStr } from "../php-rt/context.ts";
import { HostBridge } from "./bridge.ts";
import { RequestState, escHtml, escUrl } from "./types.ts";

export function installTemplatesAndAssetsAPI(ctx: PhpContext, bridge: HostBridge, state: RequestState): void {
  const requireThemeFile = (rel: string) => {
    const child = `themes/${state.themeSlug}/${rel}`;
    if (ctx.requireFile(child, false, true) !== false) return true;
    const parent = state.parentThemeSlug || state.themeSlug;
    if (parent !== state.themeSlug) {
      return ctx.requireFile(`themes/${parent}/${rel}`, false, true) !== false;
    }
    return false;
  };

  ctx.defineFn("get_header", (name = "") => {
    ctx.callFn("do_action", ["get_header", name]);
    if (name && requireThemeFile(`header-${phpStr(name)}.php`)) return;
    requireThemeFile("header.php");
  });
  ctx.defineFn("get_footer", (name = "") => {
    ctx.callFn("do_action", ["get_footer", name]);
    if (name && requireThemeFile(`footer-${phpStr(name)}.php`)) return;
    requireThemeFile("footer.php");
  });
  ctx.defineFn("get_sidebar", (name = "") => {
    ctx.callFn("do_action", ["get_sidebar", name]);
    if (name && requireThemeFile(`sidebar-${phpStr(name)}.php`)) return;
    requireThemeFile("sidebar.php");
  });
  ctx.defineFn("get_template_part", (slug: string, name = "", args: any = new PhpArray()) => {
    const s = phpStr(slug);
    const n = phpStr(name);
    ctx.callFn("do_action", [`get_template_part_${s}`, s, n, args]);
    ctx.callFn("do_action", ["get_template_part", s, n, new PhpArray(), args]);
    if (n && requireThemeFile(`${s}-${n}.php`)) return;
    requireThemeFile(`${s}.php`);
  });
  ctx.defineFn("locate_template", (templateNames: any, load = false, requireOnce = true, args: any = new PhpArray()) => {
    const list = PhpArray.from(deref(templateNames)).values().map(phpStr).filter(Boolean);
    let located = "";
    const themeDirs = [`themes/${state.themeSlug}`];
    if (state.parentThemeSlug && state.parentThemeSlug !== state.themeSlug) {
      themeDirs.push(`themes/${state.parentThemeSlug}`);
    }
    for (const rawName of list) {
      const clean = rawName.replace(/^\/+/, "");
      for (const dir of themeDirs) {
        const candidate = `${dir}/${clean}`;
        if (ctx.modules.has(candidate) || ctx.vfsPaths.has(candidate) || ctx.vfsFiles.has(candidate)) {
          located = `/var/www/html/wp-content/${candidate}`;
          break;
        }
      }
      if (located) break;
    }
    if (phpBool(load) && located) {
      ctx.callFn("load_template", [located, requireOnce, args]);
    }
    return located;
  });
  ctx.defineFn("load_template", (templateFile: string, requireOnce = true, args: any = new PhpArray()) => {
    const path = phpStr(templateFile);
    if (!path) return;
    ctx.setGlobal("args", PhpArray.from(deref(args)));
    ctx.requireFile(path, phpBool(requireOnce), false);
  });
  ctx.defineFn("comments_template", () => {
    requireThemeFile("comments.php");
  });
  ctx.defineFn("wp_get_theme", (stylesheet?: any) => {
    const slug = phpStr(stylesheet || state.themeSlug || "twentytwentyone");
    return {
      get: (k: string) => (k === "Version" ? "2.4" : k === "Name" ? slug : slug),
      get_stylesheet: () => slug,
      get_template: () => state.parentThemeSlug || slug,
      get_stylesheet_directory: () => `/var/www/html/wp-content/themes/${slug}`,
      get_template_directory: () => `/var/www/html/wp-content/themes/${state.parentThemeSlug || slug}`,
      get_theme_root: () => "/var/www/html/wp-content/themes",
      exists: () => true,
      parent: () => (state.parentThemeSlug && state.parentThemeSlug !== slug ? ctx.callFn("wp_get_theme", [state.parentThemeSlug]) : false),
    };
  });

  // Head / Footer / Body / Post Classes
  ctx.defineFn("wp_head", () => {
    const siteName = escHtml(ctx.callFn("get_bloginfo", ["name"]));
    const title = state.currentPost && (state.query?.IsSingle || state.query?.IsPage)
      ? `${escHtml(state.currentPost.post_title)} &#8211; ${siteName}`
      : siteName;
    ctx.echo(`<title>${title}</title>\n`);
    ctx.callFn("do_action", ["wp_head"]);
    for (const s of bridge.enqueuedStyles) {
      if (s.src) {
        const href = s.ver ? `${s.src}${s.src.includes("?") ? "&" : "?"}ver=${encodeURIComponent(s.ver)}` : s.src;
        ctx.echo(`<link rel='stylesheet' id='${escHtml(s.handle)}-css' href='${escUrl(href)}' media='${escHtml(s.media)}' />\n`);
      }
      const inline = bridge.inlineStyles.get(s.handle);
      if (inline && inline.length > 0) {
        ctx.echo(`<style id='${escHtml(s.handle)}-inline-css'>\n${inline.join("\n")}\n</style>\n`);
      }
    }
    for (const s of bridge.enqueuedScripts) {
      if (!s.inFooter && s.src) {
        ctx.echo(`<script src='${escUrl(s.src)}' id='${escHtml(s.handle)}-js'></script>\n`);
      }
    }
  });
  ctx.defineFn("wp_footer", () => {
    ctx.callFn("do_action", ["wp_footer"]);
    for (const loc of bridge.localizedScripts) {
      ctx.echo(`<script id='${escHtml(loc.handle)}-js-extra'>var ${loc.objectName} = ${JSON.stringify(loc.data)};</script>\n`);
    }
    for (const s of bridge.enqueuedScripts) {
      if (s.inFooter && s.src) ctx.echo(`<script src='${escUrl(s.src)}' id='${escHtml(s.handle)}-js'></script>\n`);
    }
  });
  ctx.defineFn("wp_body_open", () => ctx.callFn("do_action", ["wp_body_open"]));
  ctx.defineFn("get_body_class", (extra: any = "") => {
    const classes: string[] = ["wp-embed-responsive", `wp-theme-${state.themeSlug}`];
    if (state.query?.IsHome) classes.push("home", "blog", "hfeed");
    if (state.query?.IsSingle) classes.push("single", "single-post");
    if (state.query?.IsPage) classes.push("page");
    if (state.query?.IsArchive) classes.push("archive");
    if (state.query?.Is404) classes.push("error404");
    if (extra) {
      if (extra instanceof PhpArray) classes.push(...extra.values().map(phpStr));
      else classes.push(...phpStr(extra).split(/\s+/).filter(Boolean));
    }
    return PhpArray.from(ctx.callFn("apply_filters", ["body_class", PhpArray.from(classes), extra]));
  });
  ctx.defineFn("body_class", (extra: any = "") => {
    const arr: PhpArray = ctx.callFn("get_body_class", [extra]);
    ctx.echo(`class="${escHtml(arr.values().map(phpStr).filter(Boolean).join(" "))}"`);
  });
  ctx.defineFn("get_post_class", (extra: any = "") => {
    const p = state.currentPost;
    const classes = ["post", p ? `post-${p.ID}` : "", p ? `type-${p.post_type}` : "", p ? `status-${p.post_status}` : "", "hentry"].filter(Boolean);
    if (extra) classes.push(phpStr(extra));
    return PhpArray.from(ctx.callFn("apply_filters", ["post_class", PhpArray.from(classes), extra, p?.ID ?? 0]));
  });
  ctx.defineFn("post_class", (extra: any = "") => {
    const arr: PhpArray = ctx.callFn("get_post_class", [extra]);
    ctx.echo(`class="${escHtml(arr.values().map(phpStr).filter(Boolean).join(" "))}"`);
  });

  // Theme Support, Menus & Sidebars
  ctx.defineFn("add_theme_support", (feat: string, ...args: any[]) => { bridge.themeSupports.set(phpStr(feat), args.length ? args : true); });
  ctx.defineFn("current_theme_supports", (feat: string) => bridge.themeSupports.has(phpStr(feat)));
  ctx.defineFn("get_theme_support", (feat: string) => {
    const v = bridge.themeSupports.get(phpStr(feat));
    if (v === undefined) return false;
    return Array.isArray(v) ? PhpArray.from(v) : v;
  });
  ctx.defineFn("get_background_color", () => {
    const sup = bridge.themeSupports.get("custom-background");
    let defColor = "";
    if (Array.isArray(sup) && sup[0] instanceof PhpArray) {
      defColor = phpStr(sup[0].get("default-color") ?? "");
    }
    const mod = ctx.callFn("get_theme_mod", ["background_color", defColor]);
    return phpStr(mod || defColor).replace(/^#/, "");
  });
  ctx.defineFn("register_nav_menus", (locs: any) => {
    for (const [k, v] of PhpArray.from(locs).entries()) bridge.navMenus.set(String(k), phpStr(v));
  });
  ctx.defineFn("has_nav_menu", (loc: string) => bridge.navMenus.has(phpStr(loc)));
  ctx.defineFn("wp_nav_menu", (args: any = new PhpArray()) => {
    const a = PhpArray.from(deref(args));
    const menuClass = escHtml(phpStr(a.get("menu_class") || "menu-wrapper"));
    const containerVal = a.has("container") ? a.get("container") : "div";
    const containerClass = escHtml(phpStr(a.get("container_class") || "primary-menu-container"));
    const itemsWrap = a.has("items_wrap") ? phpStr(a.get("items_wrap")) : `<ul id="primary-menu-list" class="${menuClass}">%3$s</ul>`;
    const pages = bridge.callHost("get_posts", { post_type: ["page"], post_status: ["publish"], posts_per_page: 10, orderby: "menu_order", order: "ASC" }) ?? [];
    const items: string[] = [
      `<li class="menu-item"><a href="${escUrl(bridge.cfg.homeUrl + "/")}">Home</a></li>`,
    ];
    for (const pg of (Array.isArray(pages) ? pages : [])) {
      items.push(`<li class="menu-item"><a href="${escUrl(bridge.cfg.homeUrl + "/" + pg.post_name + "/")}">${escHtml(pg.post_title)}</a></li>`);
    }
    items.push(`<li class="menu-item"><a href="${escUrl(bridge.cfg.siteUrl + "/wp-admin/")}">WP Admin</a></li>`);
    const wrapped = itemsWrap.replace("%3$s", items.join("")).replace("%1$s", "primary-menu-list").replace("%2$s", menuClass);
    const html = containerVal === false || containerVal === "" ? wrapped : `<div class="${containerClass}">${wrapped}</div>`;
    const echoFlag = a.has("echo") ? phpBool(a.get("echo")) : true;
    if (echoFlag) ctx.echo(html);
    return html;
  });
  ctx.defineFn("register_sidebar", (args: any) => { bridge.sidebars.push(args); return `sidebar-${bridge.sidebars.length}`; });
  ctx.defineFn("is_active_sidebar", () => false);
  ctx.defineFn("dynamic_sidebar", () => false);

  // Enqueued Styles & Scripts
  ctx.defineFn("wp_register_style", (handle: string, src = "", deps: any = [], ver = "", media = "all") => {
    const h = phpStr(handle);
    bridge.registeredStyles.set(h, {
      handle: h,
      src: phpStr(src),
      deps: deps instanceof PhpArray ? deps.values().map(phpStr) : [],
      ver: phpStr(ver),
      media: phpStr(media) || "all",
    });
    return true;
  });
  ctx.defineFn("wp_enqueue_style", (handle: string, src = "", deps: any = [], ver = "", media = "all") => {
    const h = phpStr(handle);
    let rec = bridge.registeredStyles.get(h);
    if (phpStr(src) || !rec) {
      rec = {
        handle: h,
        src: phpStr(src),
        deps: deps instanceof PhpArray ? deps.values().map(phpStr) : [],
        ver: phpStr(ver),
        media: phpStr(media) || "all",
      };
      bridge.registeredStyles.set(h, rec);
    }
    if (!bridge.enqueuedStyles.some((e) => e.handle === h)) bridge.enqueuedStyles.push(rec);
  });
  ctx.defineFn("wp_style_add_data", () => true);
  ctx.defineFn("wp_add_inline_style", (handle: string, css: string) => {
    const h = phpStr(handle);
    const list = bridge.inlineStyles.get(h) ?? [];
    list.push(phpStr(css));
    bridge.inlineStyles.set(h, list);
    return true;
  });
  ctx.defineFn("wp_register_script", (handle: string, src = "", deps: any = [], ver = "", inFooter = false) => {
    const h = phpStr(handle);
    bridge.registeredScripts.set(h, {
      handle: h,
      src: phpStr(src),
      deps: deps instanceof PhpArray ? deps.values().map(phpStr) : [],
      ver: phpStr(ver),
      inFooter: phpBool(inFooter),
    });
    return true;
  });
  ctx.defineFn("wp_enqueue_script", (handle: string, src = "", deps: any = [], ver = "", inFooter = false) => {
    const h = phpStr(handle);
    let rec = bridge.registeredScripts.get(h);
    if (phpStr(src) || !rec) {
      rec = {
        handle: h,
        src: phpStr(src),
        deps: deps instanceof PhpArray ? deps.values().map(phpStr) : [],
        ver: phpStr(ver),
        inFooter: phpBool(inFooter),
      };
      bridge.registeredScripts.set(h, rec);
    }
    if (!bridge.enqueuedScripts.some((e) => e.handle === h)) bridge.enqueuedScripts.push(rec);
  });
  ctx.defineFn("wp_add_inline_script", () => true);
  ctx.defineFn("wp_style_is", (handle: string) => bridge.enqueuedStyles.some((e) => e.handle === phpStr(handle)));
  ctx.defineFn("wp_script_is", (handle: string) => bridge.enqueuedScripts.some((e) => e.handle === phpStr(handle)));
  ctx.defineFn("wp_localize_script", (handle: string, objName: string, data: any) => {
    bridge.localizedScripts.push({
      handle: phpStr(handle),
      objectName: phpStr(objName),
      data: data instanceof PhpArray ? data.toPlain() : data,
    });
    return true;
  });

  // Admin Menu & Screen Registration
  const pushMenu = (pageTitle: any, menuTitle: any, cap: any, slug: any, cb?: any) => {
    const s = phpStr(slug);
    if (!bridge.adminMenus.some((m) => m.slug === s)) {
      bridge.adminMenus.push({ title: phpStr(pageTitle), menuTitle: phpStr(menuTitle), capability: phpStr(cap), slug: s, cb });
    }
    return s;
  };
  ctx.defineFn("add_menu_page", pushMenu);
  ctx.defineFn("add_submenu_page", (_parent: any, pt: any, mt: any, cap: any, slug: any, cb?: any) => pushMenu(pt, mt, cap, slug, cb));
  ctx.defineFn("add_options_page", pushMenu);
}
