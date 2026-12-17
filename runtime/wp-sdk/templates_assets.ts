/**
 * @gopress/wp-sdk — Theme Templates, Menus, Enqueued Assets & Admin Screens
 */

import { PhpArray, PhpContext, deref, phpBool, phpInt, phpStr } from "../php-rt/context.ts";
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
    const n = phpStr(name);
    ctx.callFn("do_action", ["get_header", n]);
    if (n && requireThemeFile(`header-${n}.php`)) return;
    if (requireThemeFile("header.php")) return;
    const remote = bridge.callHost("render_theme_part", { kind: "header", name: n });
    if (typeof remote === "string" && remote) ctx.echo(remote);
  });
  ctx.defineFn("get_footer", (name = "") => {
    const n = phpStr(name);
    ctx.callFn("do_action", ["get_footer", n]);
    if (n && requireThemeFile(`footer-${n}.php`)) return;
    if (requireThemeFile("footer.php")) return;
    const remote = bridge.callHost("render_theme_part", { kind: "footer", name: n });
    if (typeof remote === "string" && remote) ctx.echo(remote);
  });
  ctx.defineFn("get_sidebar", (name = "") => {
    const n = phpStr(name);
    ctx.callFn("do_action", ["get_sidebar", n]);
    if (n && requireThemeFile(`sidebar-${n}.php`)) return;
    if (requireThemeFile("sidebar.php")) return;
    const remote = bridge.callHost("render_theme_part", { kind: "sidebar", name: n });
    if (typeof remote === "string" && remote) ctx.echo(remote);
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
  if (!ctx.constants.has("WP_USE_THEMES")) ctx.constants.set("WP_USE_THEMES", true);
  ctx.defineFn("wp_using_themes", () => !state.isAdmin && phpBool(ctx.constants.get("WP_USE_THEMES") ?? true));
  ctx.defineFn("wp_is_block_theme", () => Boolean(state.isBlockTheme));
  ctx.defineFn("locate_block_template", (template: any = "", type: any = "", templates: any = new PhpArray()) => {
    const raw = deref(templates);
    const list =
      raw instanceof PhpArray
        ? raw.values().map(phpStr).filter(Boolean)
        : Array.isArray(raw)
          ? raw.map(phpStr).filter(Boolean)
          : [];
    const found = bridge.callHost("locate_block_template", {
      template: phpStr(template),
      type: phpStr(type),
      templates: list,
    });
    if (typeof found === "string" && found) {
      return found;
    }
    return phpStr(template);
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
    if (!state.isAdmin) {
      // Print cross-sandbox plugin stylesheets/scripts collected by Go Core BEFORE theme stylesheets
      // so active theme CSS cascades after plugin defaults (canonical WordPress order).
      const localStyleHandles = bridge.enqueuedStyles.map((s) => s.handle);
      const localScriptHandles = bridge.enqueuedScripts.filter((s) => !s.inFooter).map((s) => s.handle);
      const crossHead = bridge.callHost("render_enqueued_assets", {
        in_footer: false,
        exclude_styles: localStyleHandles,
        exclude_scripts: localScriptHandles,
      });
      if (crossHead && typeof crossHead === "object") {
        if (typeof crossHead.styles_html === "string" && crossHead.styles_html) ctx.echo(crossHead.styles_html);
        if (typeof crossHead.scripts_html === "string" && crossHead.scripts_html) ctx.echo(crossHead.scripts_html);
      }
    }
    renderLocalStyles();
    renderLocalScripts(false);
  });
  ctx.defineFn("wp_footer", () => {
    ctx.callFn("do_action", ["wp_footer"]);
    if (!state.isAdmin) {
      const localStyleHandles = bridge.enqueuedStyles.map((s) => s.handle);
      const localFooterHandles = bridge.enqueuedScripts.filter((s) => s.inFooter).map((s) => s.handle);
      const crossFoot = bridge.callHost("render_enqueued_assets", {
        in_footer: true,
        exclude_styles: localStyleHandles,
        exclude_scripts: localFooterHandles,
      });
      if (crossFoot && typeof crossFoot === "object") {
        if (typeof crossFoot.styles_html === "string" && crossFoot.styles_html) ctx.echo(crossFoot.styles_html);
        if (typeof crossFoot.scripts_html === "string" && crossFoot.scripts_html) ctx.echo(crossFoot.scripts_html);
      }
    }
    renderLocalStyles();
    renderLocalScripts(true);
  });
  ctx.defineFn("wp_body_open", () => ctx.callFn("do_action", ["wp_body_open"]));
  ctx.defineFn("get_body_class", (extra: any = "") => {
    const classes: string[] = ["wp-embed-responsive", `wp-theme-${state.themeSlug}`];
    if (state.query?.IsHome) classes.push("home", "blog", "hfeed");
    if (state.query?.IsSingle) classes.push("single", "single-post");
    if (state.query?.IsPage) classes.push("page");
    if (state.query?.IsArchive) classes.push("archive");
    if (state.query?.Is404) classes.push("error404");
    if (Array.isArray(state.extraBodyClasses)) {
      for (const c of state.extraBodyClasses) {
        if (c && !classes.includes(c)) classes.push(c);
      }
    }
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
  ctx.defineFn("add_theme_support", (feat: string, ...args: any[]) => {
    const f = phpStr(feat);
    bridge.themeSupports.set(f, args.length ? args : true);
    bridge.callHostOnce(`theme_support:${f}`, "register_theme_support", { feature: f });
  });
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
    // Canonical WordPress Core behavior: when fallback_cb is explicitly false and no nav menu
    // is assigned to the requested theme_location, return false instead of synthesizing a page list.
    const fallbackCb = a.has("fallback_cb") ? deref(a.get("fallback_cb")) : "wp_page_menu";
    const themeLoc = a.has("theme_location") ? phpStr(a.get("theme_location")) : "";
    if (fallbackCb === false || fallbackCb === "" || fallbackCb === null) {
      let hasAssigned = false;
      if (themeLoc) {
        const locs = ctx.callFn("get_theme_mod", ["nav_menu_locations", new PhpArray()]);
        if (locs instanceof PhpArray && phpInt(locs.get(themeLoc)) > 0) hasAssigned = true;
      }
      if (!hasAssigned) return false;
    }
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
  const enqueueStyleWithDeps = (h: string, seen = new Set<string>()) => {
    if (!h || seen.has(h)) return;
    seen.add(h);
    const rec = bridge.registeredStyles.get(h);
    if (!rec) return;
    for (const dep of rec.deps) {
      if (dep && bridge.registeredStyles.has(dep)) enqueueStyleWithDeps(dep, seen);
    }
    if (!bridge.enqueuedStyles.some((e) => e.handle === h)) bridge.enqueuedStyles.push(rec);
  };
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
    enqueueStyleWithDeps(h);
  });
  ctx.defineFn("wp_style_add_data", () => true);
  ctx.defineFn("wp_enqueue_block_style", (blockName: string, args: any) => {
    const a = PhpArray.from(deref(args));
    const handle = phpStr(a.get("handle") || `wp-block-${phpStr(blockName).replace(/[^a-z0-9_-]+/gi, "-")}`);
    const src = phpStr(a.get("src") || "");
    const deps = a.get("deps") ?? new PhpArray();
    const ver = phpStr(a.get("ver") || "");
    const media = phpStr(a.get("media") || "all");
    if (!handle || !src) return;
    ctx.callFn("wp_register_style", [handle, src, deps, ver, media]);
    ctx.callFn("wp_enqueue_style", [handle, src, deps, ver, media]);
  });
  ctx.defineFn("wp_add_inline_style", (handle: string, css: string) => {
    const h = phpStr(handle);
    const list = bridge.inlineStyles.get(h) ?? [];
    list.push(phpStr(css));
    bridge.inlineStyles.set(h, list);
    return true;
  });
  const parseInFooter = (arg: any): boolean => {
    if (arg instanceof PhpArray) return phpBool(arg.get("in_footer"));
    return phpBool(arg);
  };
  ctx.defineFn("wp_register_script", (handle: string, src = "", deps: any = [], ver = "", inFooter: any = false) => {
    const h = phpStr(handle);
    bridge.registeredScripts.set(h, {
      handle: h,
      src: phpStr(src),
      deps: deps instanceof PhpArray ? deps.values().map(phpStr) : [],
      ver: phpStr(ver),
      inFooter: parseInFooter(inFooter),
    });
    return true;
  });
  const enqueueScriptWithDeps = (h: string, seen = new Set<string>()) => {
    if (!h || seen.has(h)) return;
    seen.add(h);
    const rec = bridge.registeredScripts.get(h);
    if (!rec) return;
    for (const dep of rec.deps) {
      if (dep && bridge.registeredScripts.has(dep)) enqueueScriptWithDeps(dep, seen);
    }
    if (!bridge.enqueuedScripts.some((e) => e.handle === h)) bridge.enqueuedScripts.push(rec);
  };
  ctx.defineFn("wp_enqueue_script", (handle: string, src = "", deps: any = [], ver = "", inFooter: any = false) => {
    const h = phpStr(handle);
    let rec = bridge.registeredScripts.get(h);
    if (phpStr(src) || !rec) {
      rec = {
        handle: h,
        src: phpStr(src),
        deps: deps instanceof PhpArray ? deps.values().map(phpStr) : [],
        ver: phpStr(ver),
        inFooter: parseInFooter(inFooter),
      };
      bridge.registeredScripts.set(h, rec);
    }
    enqueueScriptWithDeps(h);
  });
  ctx.defineFn("wp_add_inline_script", (handle: string, data: string, position = "after") => {
    const h = phpStr(handle);
    const code = phpStr(data);
    if (!h || !code) return false;
    let rec = bridge.inlineScripts.get(h);
    if (!rec) {
      rec = { before: [], after: [] };
      bridge.inlineScripts.set(h, rec);
    }
    if (phpStr(position).toLowerCase() === "before") {
      rec.before.push(code);
    } else {
      rec.after.push(code);
    }
    return true;
  });
  ctx.defineFn("wp_dequeue_style", (handle: string) => {
    const h = phpStr(handle);
    if (!h) return;
    bridge.enqueuedStyles = bridge.enqueuedStyles.filter((e) => e.handle !== h);
  });
  ctx.defineFn("wp_deregister_style", (handle: string) => {
    const h = phpStr(handle);
    if (!h) return;
    bridge.registeredStyles.delete(h);
    bridge.enqueuedStyles = bridge.enqueuedStyles.filter((e) => e.handle !== h);
  });
  ctx.defineFn("wp_dequeue_script", (handle: string) => {
    const h = phpStr(handle);
    if (!h) return;
    bridge.enqueuedScripts = bridge.enqueuedScripts.filter((e) => e.handle !== h);
  });
  ctx.defineFn("wp_deregister_script", (handle: string) => {
    const h = phpStr(handle);
    if (!h) return;
    bridge.registeredScripts.delete(h);
    bridge.enqueuedScripts = bridge.enqueuedScripts.filter((e) => e.handle !== h);
  });
  ctx.defineFn("wp_style_is", (handle: string, list = "enqueued") => {
    const h = phpStr(handle);
    const l = phpStr(list) || "enqueued";
    if (l === "registered") return bridge.registeredStyles.has(h);
    if (l === "done") return bridge.printedStyles.has(h);
    return bridge.enqueuedStyles.some((e) => e.handle === h);
  });
  ctx.defineFn("wp_script_is", (handle: string, list = "enqueued") => {
    const h = phpStr(handle);
    const l = phpStr(list) || "enqueued";
    if (l === "registered") return bridge.registeredScripts.has(h);
    if (l === "done") return bridge.printedScripts.has(h);
    return bridge.enqueuedScripts.some((e) => e.handle === h);
  });
  ctx.defineFn("wp_localize_script", (handle: string, objName: string, data: any) => {
    bridge.localizedScripts.push({
      handle: phpStr(handle),
      objectName: phpStr(objName),
      data: data instanceof PhpArray ? data.toPlain() : data,
    });
    return true;
  });
  ctx.defineFn("wp_script_add_data", () => true);
  ctx.defineFn("wp_set_script_translations", () => true);
  // Pre-register WordPress Core canonical default styles & scripts (mirroring wp_default_styles / wp_default_scripts)
  // so standalone editors & admin_action_* views resolve jQuery, Backbone, Underscore, React, jQuery UI, and @wordpress/* deps.
  const coreDefaultStyles: Array<[string, string, string[]]> = [
    ["dashicons", "/wp-includes/css/dashicons.min.css", []],
    ["buttons", "/wp-includes/css/buttons.min.css", []],
    ["common", "/wp-admin/css/common.min.css", []],
    ["forms", "/wp-admin/css/forms.min.css", []],
    ["wp-color-picker", "/wp-admin/css/color-picker.min.css", []],
    ["wp-components", "/wp-includes/css/dist/components/style.min.css", ["dashicons"]],
    ["wp-auth-check", "/wp-includes/css/wp-auth-check.min.css", ["dashicons"]],
    ["media-views", "/wp-includes/css/media-views.min.css", ["buttons", "dashicons"]],
    ["imgareaselect", "/wp-includes/js/imgareaselect/imgareaselect.css", []],
    ["editor-buttons", "/wp-includes/css/editor.min.css", ["dashicons"]],
  ];
  for (const [h, rel, deps] of coreDefaultStyles) {
    if (!bridge.registeredStyles.has(h)) {
      bridge.registeredStyles.set(h, { handle: h, src: rel, deps, ver: "", media: "all" });
    }
  }
  const coreDefaultScripts: Array<[string, string, string[]]> = [
    ["jquery-core", "/wp-includes/js/jquery/jquery.min.js", []],
    ["jquery-migrate", "/wp-includes/js/jquery/jquery-migrate.min.js", ["jquery-core"]],
    ["jquery", "", ["jquery-core", "jquery-migrate"]],
    ["underscore", "/wp-includes/js/underscore.min.js", []],
    ["backbone", "/wp-includes/js/backbone.min.js", ["underscore", "jquery"]],
    ["wp-util", "/wp-includes/js/wp-util.min.js", ["underscore", "jquery"]],
    ["wp-backbone", "/wp-includes/js/wp-backbone.min.js", ["backbone", "wp-util"]],
    ["lodash", "/wp-includes/js/dist/vendor/lodash.min.js", []],
    ["moment", "/wp-includes/js/dist/vendor/moment.min.js", []],
    ["regenerator-runtime", "/wp-includes/js/dist/vendor/regenerator-runtime.min.js", []],
    ["wp-polyfill", "/wp-includes/js/dist/vendor/wp-polyfill.min.js", ["regenerator-runtime"]],
    ["react", "/wp-includes/js/dist/vendor/react.min.js", []],
    ["react-dom", "/wp-includes/js/dist/vendor/react-dom.min.js", ["react"]],
    ["react-jsx-runtime", "/wp-includes/js/dist/vendor/react-jsx-runtime.min.js", ["react"]],
    ["imagesloaded", "/wp-includes/js/imagesloaded.min.js", []],
    ["masonry", "/wp-includes/js/masonry.min.js", ["imagesloaded"]],
    ["hoverIntent", "/wp-includes/js/hoverIntent.min.js", ["jquery"]],
    ["heartbeat", "/wp-includes/js/heartbeat.min.js", ["jquery", "wp-hooks"]],
    ["utils", "/wp-includes/js/utils.min.js", []],
    ["common", "/wp-admin/js/common.min.js", ["jquery", "hoverIntent", "utils", "wp-a11y"]],
    ["quicktags", "/wp-includes/js/quicktags.min.js", ["jquery"]],
    ["wplink", "/wp-includes/js/wplink.min.js", ["jquery", "wp-a11y", "wp-i18n", "jquery-ui-autocomplete"]],
    ["jquery-ui-core", "/wp-includes/js/jquery/ui/core.min.js", ["jquery"]],
    ["jquery-ui-mouse", "/wp-includes/js/jquery/ui/mouse.min.js", ["jquery-ui-core"]],
    ["jquery-ui-draggable", "/wp-includes/js/jquery/ui/draggable.min.js", ["jquery-ui-core", "jquery-ui-mouse"]],
    ["jquery-ui-droppable", "/wp-includes/js/jquery/ui/droppable.min.js", ["jquery-ui-draggable"]],
    ["jquery-ui-resizable", "/wp-includes/js/jquery/ui/resizable.min.js", ["jquery-ui-core", "jquery-ui-mouse"]],
    ["jquery-ui-selectable", "/wp-includes/js/jquery/ui/selectable.min.js", ["jquery-ui-core", "jquery-ui-mouse"]],
    ["jquery-ui-sortable", "/wp-includes/js/jquery/ui/sortable.min.js", ["jquery-ui-core", "jquery-ui-mouse"]],
    ["jquery-ui-slider", "/wp-includes/js/jquery/ui/slider.min.js", ["jquery-ui-core", "jquery-ui-mouse"]],
    ["jquery-ui-datepicker", "/wp-includes/js/jquery/ui/datepicker.min.js", ["jquery-ui-core"]],
    ["jquery-ui-dialog", "/wp-includes/js/jquery/ui/dialog.min.js", ["jquery-ui-core", "jquery-ui-draggable", "jquery-ui-resizable"]],
    ["jquery-ui-tabs", "/wp-includes/js/jquery/ui/tabs.min.js", ["jquery-ui-core"]],
    ["jquery-ui-tooltip", "/wp-includes/js/jquery/ui/tooltip.min.js", ["jquery-ui-core"]],
    ["jquery-ui-menu", "/wp-includes/js/jquery/ui/menu.min.js", ["jquery-ui-core"]],
    ["jquery-ui-autocomplete", "/wp-includes/js/jquery/ui/autocomplete.min.js", ["jquery-ui-core", "jquery-ui-menu"]],
    ["jquery-ui-accordion", "/wp-includes/js/jquery/ui/accordion.min.js", ["jquery-ui-core"]],
    ["jquery-ui-button", "/wp-includes/js/jquery/ui/button.min.js", ["jquery-ui-core"]],
    ["jquery-ui-progressbar", "/wp-includes/js/jquery/ui/progressbar.min.js", ["jquery-ui-core"]],
    ["jquery-ui-spinner", "/wp-includes/js/jquery/ui/spinner.min.js", ["jquery-ui-core", "jquery-ui-button"]],
    ["jquery-ui-widget", "", ["jquery-ui-core"]],
    ["jquery-ui-position", "", ["jquery-ui-core"]],
    ["iris", "/wp-admin/js/iris.min.js", ["jquery-ui-draggable", "jquery-ui-slider"]],
    ["wp-color-picker", "/wp-admin/js/color-picker.min.js", ["iris", "wp-i18n"]],
    ["wp-hooks", "/wp-includes/js/dist/hooks.min.js", []],
    ["wp-i18n", "/wp-includes/js/dist/i18n.min.js", ["wp-hooks"]],
    ["wp-dom-ready", "/wp-includes/js/dist/dom-ready.min.js", []],
    ["wp-url", "/wp-includes/js/dist/url.min.js", []],
    ["wp-escape-html", "/wp-includes/js/dist/escape-html.min.js", []],
    ["wp-html-entities", "/wp-includes/js/dist/html-entities.min.js", []],
    ["wp-is-shallow-equal", "/wp-includes/js/dist/is-shallow-equal.min.js", []],
    ["wp-deprecated", "/wp-includes/js/dist/deprecated.min.js", ["wp-hooks"]],
    ["wp-warning", "/wp-includes/js/dist/warning.min.js", []],
    ["wp-priority-queue", "/wp-includes/js/dist/priority-queue.min.js", []],
    ["wp-private-apis", "/wp-includes/js/dist/private-apis.min.js", []],
    ["wp-a11y", "/wp-includes/js/dist/a11y.min.js", ["wp-dom-ready", "wp-i18n"]],
    ["wp-dom", "/wp-includes/js/dist/dom.min.js", ["wp-deprecated"]],
    ["wp-keycodes", "/wp-includes/js/dist/keycodes.min.js", ["wp-i18n"]],
    ["wp-blob", "/wp-includes/js/dist/blob.min.js", []],
    ["wp-undo-manager", "/wp-includes/js/dist/undo-manager.min.js", ["wp-is-shallow-equal"]],
    ["wp-element", "/wp-includes/js/dist/element.min.js", ["react", "react-dom", "react-jsx-runtime", "wp-escape-html"]],
    ["wp-theme", "/wp-includes/js/dist/theme.min.js", ["react-jsx-runtime", "wp-compose", "wp-deprecated", "wp-element", "wp-private-apis"]],
    ["wp-primitives", "/wp-includes/js/dist/primitives.min.js", ["react-jsx-runtime", "wp-element"]],
    ["wp-compose", "/wp-includes/js/dist/compose.min.js", ["react", "react-jsx-runtime", "wp-deprecated", "wp-dom", "wp-element", "wp-is-shallow-equal", "wp-keycodes", "wp-priority-queue", "wp-private-apis", "wp-undo-manager"]],
    ["wp-redux-routine", "/wp-includes/js/dist/redux-routine.min.js", []],
    ["wp-data", "/wp-includes/js/dist/data.min.js", ["react-jsx-runtime", "wp-compose", "wp-deprecated", "wp-element", "wp-is-shallow-equal", "wp-priority-queue", "wp-private-apis", "wp-redux-routine"]],
    ["wp-data-controls", "/wp-includes/js/dist/data-controls.min.js", ["wp-api-fetch", "wp-data", "wp-deprecated"]],
    ["wp-api-fetch", "/wp-includes/js/dist/api-fetch.min.js", ["wp-hooks", "wp-i18n", "wp-private-apis", "wp-url"]],
    ["wp-date", "/wp-includes/js/dist/date.min.js", ["moment", "wp-deprecated"]],
    ["wp-rich-text", "/wp-includes/js/dist/rich-text.min.js", ["wp-a11y", "wp-compose", "wp-data", "wp-deprecated", "wp-dom", "wp-element", "wp-escape-html", "wp-i18n", "wp-keycodes", "wp-private-apis"]],
    ["wp-components", "/wp-includes/js/dist/components.min.js", ["react", "react-dom", "react-jsx-runtime", "wp-a11y", "wp-compose", "wp-date", "wp-deprecated", "wp-dom", "wp-element", "wp-escape-html", "wp-hooks", "wp-html-entities", "wp-i18n", "wp-is-shallow-equal", "wp-keycodes", "wp-primitives", "wp-private-apis", "wp-rich-text", "wp-theme", "wp-warning"]],
    ["wp-notices", "/wp-includes/js/dist/notices.min.js", ["react-jsx-runtime", "wp-components", "wp-data"]],
    ["wp-preferences-persistence", "/wp-includes/js/dist/preferences-persistence.min.js", ["wp-api-fetch"]],
    ["wp-preferences", "/wp-includes/js/dist/preferences.min.js", ["react-jsx-runtime", "wp-a11y", "wp-components", "wp-compose", "wp-data", "wp-deprecated", "wp-element", "wp-i18n", "wp-preferences-persistence", "wp-primitives", "wp-private-apis"]],
    ["wp-upload-media", "/wp-includes/js/dist/upload-media.min.js", ["react-jsx-runtime", "wp-blob", "wp-compose", "wp-data", "wp-element", "wp-i18n", "wp-private-apis", "wp-url"]],
    ["wp-block-serialization-default-parser", "/wp-includes/js/dist/block-serialization-default-parser.min.js", []],
    ["wp-style-engine", "/wp-includes/js/dist/style-engine.min.js", []],
    ["wp-blocks", "/wp-includes/js/dist/blocks.min.js", ["react-jsx-runtime", "wp-autop", "wp-blob", "wp-block-serialization-default-parser", "wp-data", "wp-deprecated", "wp-dom", "wp-element", "wp-hooks", "wp-html-entities", "wp-i18n", "wp-is-shallow-equal", "wp-private-apis", "wp-rich-text", "wp-shortcode", "wp-warning"]],
    ["wp-keyboard-shortcuts", "/wp-includes/js/dist/keyboard-shortcuts.min.js", ["react-jsx-runtime", "wp-data", "wp-element", "wp-keycodes"]],
    ["wp-commands", "/wp-includes/js/dist/commands.min.js", ["react", "react-dom", "react-jsx-runtime", "wp-components", "wp-data", "wp-element", "wp-i18n", "wp-keyboard-shortcuts", "wp-preferences", "wp-primitives", "wp-private-apis"]],
    ["wp-block-editor", "/wp-includes/js/dist/block-editor.min.js", ["react", "react-dom", "react-jsx-runtime", "wp-a11y", "wp-blob", "wp-block-serialization-default-parser", "wp-blocks", "wp-commands", "wp-components", "wp-compose", "wp-data", "wp-date", "wp-deprecated", "wp-dom", "wp-element", "wp-hooks", "wp-html-entities", "wp-i18n", "wp-is-shallow-equal", "wp-keyboard-shortcuts", "wp-keycodes", "wp-notices", "wp-preferences", "wp-primitives", "wp-priority-queue", "wp-private-apis", "wp-rich-text", "wp-style-engine", "wp-theme", "wp-token-list", "wp-upload-media", "wp-url", "wp-warning"]],
    ["wp-core-data", "/wp-includes/js/dist/core-data.min.js", ["react-jsx-runtime", "wp-api-fetch", "wp-block-editor", "wp-blocks", "wp-compose", "wp-data", "wp-deprecated", "wp-element", "wp-hooks", "wp-html-entities", "wp-i18n", "wp-private-apis", "wp-rich-text", "wp-undo-manager", "wp-url", "wp-warning"]],
    ["wp-media-utils", "/wp-includes/js/dist/media-utils.min.js", ["react", "react-dom", "react-jsx-runtime", "wp-a11y", "wp-api-fetch", "wp-blob", "wp-components", "wp-compose", "wp-core-data", "wp-data", "wp-date", "wp-deprecated", "wp-element", "wp-i18n", "wp-keycodes", "wp-notices", "wp-preferences", "wp-primitives", "wp-private-apis", "wp-rich-text", "wp-theme", "wp-url", "wp-warning"]],
    ["wp-plugins", "/wp-includes/js/dist/plugins.min.js", ["react-jsx-runtime", "wp-compose", "wp-deprecated", "wp-element", "wp-hooks", "wp-is-shallow-equal", "wp-primitives"]],
    ["wp-viewport", "/wp-includes/js/dist/viewport.min.js", ["wp-compose", "wp-data", "wp-element"]],
    ["wp-wordcount", "/wp-includes/js/dist/wordcount.min.js", []],
    ["wp-shortcode", "/wp-includes/js/dist/shortcode.min.js", []],
    ["wp-autop", "/wp-includes/js/dist/autop.min.js", []],
    ["wp-token-list", "/wp-includes/js/dist/token-list.min.js", []],
    ["wp-router", "/wp-includes/js/dist/router.min.js", ["react-jsx-runtime", "wp-compose", "wp-element", "wp-private-apis", "wp-url"]],
    ["wp-core-commands", "/wp-includes/js/dist/core-commands.min.js", ["react-jsx-runtime", "wp-commands", "wp-compose", "wp-core-data", "wp-data", "wp-element", "wp-html-entities", "wp-i18n", "wp-primitives", "wp-private-apis", "wp-router", "wp-url"]],
    ["wp-server-side-render", "/wp-includes/js/dist/server-side-render.min.js", ["react-jsx-runtime", "wp-api-fetch", "wp-blocks", "wp-components", "wp-compose", "wp-data", "wp-element", "wp-i18n", "wp-url"]],
    ["wp-patterns", "/wp-includes/js/dist/patterns.min.js", ["react", "react-dom", "react-jsx-runtime", "wp-a11y", "wp-block-editor", "wp-blocks", "wp-components", "wp-compose", "wp-core-data", "wp-data", "wp-element", "wp-html-entities", "wp-i18n", "wp-notices", "wp-primitives", "wp-private-apis", "wp-theme", "wp-url"]],
    ["wp-widgets", "/wp-includes/js/dist/widgets.min.js", ["react-jsx-runtime", "wp-api-fetch", "wp-block-editor", "wp-blocks", "wp-components", "wp-compose", "wp-core-data", "wp-data", "wp-element", "wp-i18n", "wp-notices", "wp-primitives"]],
    ["wp-editor", "/wp-includes/js/dist/editor.min.js", ["react", "react-dom", "react-jsx-runtime", "wp-a11y", "wp-api-fetch", "wp-blob", "wp-block-editor", "wp-block-serialization-default-parser", "wp-blocks", "wp-commands", "wp-components", "wp-compose", "wp-core-data", "wp-data", "wp-date", "wp-deprecated", "wp-dom", "wp-element", "wp-hooks", "wp-html-entities", "wp-i18n", "wp-keyboard-shortcuts", "wp-keycodes", "wp-media-utils", "wp-notices", "wp-patterns", "wp-plugins", "wp-preferences", "wp-primitives", "wp-private-apis", "wp-rich-text", "wp-server-side-render", "wp-style-engine", "wp-theme", "wp-upload-media", "wp-url", "wp-viewport", "wp-warning", "wp-wordcount"]],
    ["wp-auth-check", "/wp-includes/js/wp-auth-check.min.js", ["heartbeat"]],
    ["shortcode", "/wp-includes/js/shortcode.min.js", ["underscore"]],
    ["wp-api-request", "/wp-includes/js/api-request.min.js", ["jquery"]],
    ["clipboard", "/wp-includes/js/clipboard.min.js", []],
    ["media-models", "/wp-includes/js/media-models.min.js", ["wp-backbone"]],
    ["media-views", "/wp-includes/js/media-views.min.js", ["utils", "media-models", "jquery-ui-sortable", "wp-api-request", "wp-a11y", "clipboard"]],
    ["media-editor", "/wp-includes/js/media-editor.min.js", ["shortcode", "media-views"]],
    ["editor", "/wp-admin/js/editor.min.js", ["utils", "jquery"]],
  ];
  for (const [h, rel, deps] of coreDefaultScripts) {
    if (!bridge.registeredScripts.has(h)) {
      bridge.registeredScripts.set(h, { handle: h, src: rel, deps, ver: "", inFooter: false });
    }
  }
  // Canonical WordPress Core wp_editor() (wp-includes/general-template.php + class-wp-editor.php)
  ctx.defineFn("wp_editor", (content: any = "", editorId: any = "content", settings: any = new PhpArray()) => {
    const id = phpStr(editorId) || "content";
    const s = settings instanceof PhpArray ? settings : PhpArray.from(deref(settings) ?? {});
    const name = phpStr(s.get("textarea_name") ?? id) || id;
    const rows = phpInt(s.get("textarea_rows") ?? 10) || 10;
    const edClass = phpStr(s.get("editor_class") ?? "");
    const safeId = escHtml(id);
    const safeName = escHtml(name);
    ctx.callFn("wp_enqueue_script", ["quicktags"]);
    ctx.callFn("wp_localize_script", [
      "quicktags",
      "quicktagsL10n",
      PhpArray.from({
        closeAllOpenTags: "Close all open tags",
        closeTags: "close tags",
        enterURL: "Enter the URL",
        enterImageURL: "Enter the URL of the image",
        enterImageDescription: "Enter a description of the image",
        textdirection: "text direction",
        toggleTextdirection: "Toggle Editor Text Direction",
        dfw: "Distraction-free writing mode",
        strong: "Bold",
        strongClose: "Close bold tag",
        em: "Italic",
        emClose: "Close italic tag",
        link: "Insert link",
        blockquote: "Blockquote",
        blockquoteClose: "Close blockquote tag",
        del: "Deleted text (strikethrough)",
        delClose: "Close deleted text tag",
        ins: "Inserted text",
        insClose: "Close inserted text tag",
        image: "Insert image",
        ul: "Bulleted list",
        ulClose: "Close bulleted list tag",
        ol: "Numbered list",
        olClose: "Close numbered list tag",
        li: "List item",
        liClose: "Close list item tag",
        code: "Code",
        codeClose: "Close code tag",
        more: "Insert Read More tag",
      }),
    ]);
    ctx.callFn("wp_enqueue_script", ["wplink"]);
    ctx.callFn("wp_enqueue_script", ["editor"]);
    ctx.echo(
      `<div id="wp-${safeId}-wrap" class="wp-core-ui wp-editor-wrap html-active">` +
        `<div id="wp-${safeId}-editor-container" class="wp-editor-container">` +
        `<textarea class="wp-editor-area ${escHtml(edClass)}" rows="${rows}" autocomplete="off" cols="40" name="${safeName}" id="${safeId}">${escHtml(phpStr(content))}</textarea>` +
        `</div></div>`
    );
  });

  const escAssetAttr = (s: string) =>
    s.replace(/&/g, "&amp;").replace(/"/g, "&quot;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
  const resolveAssetUrl = (src: string, ver: string): string => {
    if (!src) return "";
    let full = src;
    if (full.startsWith("/")) {
      const base = (bridge.cfg.siteUrl || "").replace(/\/+$/, "");
      if (base) full = base + full;
    }
    return ver ? `${full}${full.includes("?") ? "&" : "?"}ver=${encodeURIComponent(ver)}` : full;
  };
  const expandLocalQueue = <T extends { handle: string; deps?: string[] }>(
    queue: T[],
    reg: Map<string, T>
  ): T[] => {
    const out: T[] = [];
    const seen = new Set<string>();
    const visiting = new Set<string>();
    const visit = (item: T) => {
      if (!item || !item.handle || seen.has(item.handle) || visiting.has(item.handle)) return;
      visiting.add(item.handle);
      for (const dep of item.deps ?? []) {
        const d = reg.get(dep);
        if (d) visit(d);
      }
      visiting.delete(item.handle);
      seen.add(item.handle);
      out.push(item);
    };
    for (const item of queue) visit(item);
    return out;
  };
  const renderLocalStyles = (handles?: any): string[] => {
    const printed: string[] = [];
    const roots = handles
      ? (handles instanceof PhpArray ? handles.values().map(phpStr) : [phpStr(handles)])
          .map((h) => bridge.enqueuedStyles.find((s) => s.handle === h) || bridge.registeredStyles.get(h))
          .filter(Boolean) as any[]
      : bridge.enqueuedStyles;
    const list = expandLocalQueue(roots, bridge.registeredStyles);
    for (const st of list) {
      if (!st || bridge.printedStyles.has(st.handle)) continue;
      bridge.printedStyles.add(st.handle);
      printed.push(st.handle);
      if (st.src) {
        const href = resolveAssetUrl(st.src, st.ver);
        ctx.echo(`<link rel='stylesheet' id='${escAssetAttr(st.handle)}-css' href='${escAssetAttr(href)}' media='${escAssetAttr(st.media || "all")}' />\n`);
      }
      const inlines = bridge.inlineStyles.get(st.handle);
      if (inlines && inlines.length > 0) {
        ctx.echo(`<style id='${escAssetAttr(st.handle)}-inline-css'>\n${inlines.join("\n")}\n</style>\n`);
      }
    }
    return printed;
  };
  const emitAdminGlobalsOnce = () => {
    if (!state.isAdmin || bridge.printedScripts.has("__gp_admin_globals")) return;
    bridge.printedScripts.add("__gp_admin_globals");
    const siteBase = (bridge.cfg.siteUrl || "").replace(/\/+$/, "");
    const restNonce = phpStr(ctx.callFn("wp_create_nonce", ["wp_rest"]));
    const ajaxUrl = `${siteBase}/wp-admin/admin-ajax.php`;
    const restRoot = `${siteBase}/wp-json/`;
    const pagenow = phpStr(ctx.getGlobal("pagenow") || "admin.php");
    const typenow = phpStr(ctx.getGlobal("typenow") || "");
    ctx.echo(
      `<script id='gopress-wp-admin-env'>\n` +
        `window.ajaxurl = ${JSON.stringify(ajaxUrl)};\n` +
        `window.pagenow = ${JSON.stringify(pagenow)};\n` +
        `window.typenow = ${JSON.stringify(typenow)};\n` +
        `window.adminpage = ${JSON.stringify(pagenow.replace(/\./g, "-"))};\n` +
        `window.wpApiSettings = ${JSON.stringify({ root: restRoot, nonce: restNonce, versionString: "wp/v2/" })};\n` +
        `</script>\n`
    );
  };
  const renderLocalScripts = (inFooter: boolean, handles?: any): string[] => {
    emitAdminGlobalsOnce();
    const printed: string[] = [];
    const roots = handles
      ? (handles instanceof PhpArray ? handles.values().map(phpStr) : [phpStr(handles)])
          .map((h) => bridge.enqueuedScripts.find((s) => s.handle === h) || bridge.registeredScripts.get(h))
          .filter(Boolean) as any[]
      : inFooter
        ? bridge.enqueuedScripts
        : bridge.enqueuedScripts.filter((s) => !s.inFooter);
    const list = expandLocalQueue(roots, bridge.registeredScripts);
    for (const sc of list) {
      if (!sc || bridge.printedScripts.has(sc.handle)) continue;
      bridge.printedScripts.add(sc.handle);
      printed.push(sc.handle);
      for (const loc of bridge.localizedScripts) {
        if (loc.handle === sc.handle && loc.objectName) {
          ctx.echo(`<script id='${escAssetAttr(sc.handle)}-js-extra'>\nvar ${loc.objectName} = ${JSON.stringify(loc.data ?? {})};\n</script>\n`);
        }
      }
      const inl = bridge.inlineScripts.get(sc.handle);
      if (inl?.before?.length) {
        ctx.echo(`<script id='${escAssetAttr(sc.handle)}-js-before'>\n${inl.before.join("\n")}\n</script>\n`);
      }
      if (sc.src) {
        const src = resolveAssetUrl(sc.src, sc.ver);
        ctx.echo(`<script src='${escAssetAttr(src)}' id='${escAssetAttr(sc.handle)}-js'></script>\n`);
      }
      if (sc.handle === "wp-api-fetch") {
        const siteBase = (bridge.cfg.siteUrl || "").replace(/\/+$/, "");
        const restNonce = phpStr(ctx.callFn("wp_create_nonce", ["wp_rest"]));
        const restRoot = `${siteBase}/wp-json/`;
        const ajaxUrl = `${siteBase}/wp-admin/admin-ajax.php?action=rest-nonce`;
        ctx.echo(
          `<script id='wp-api-fetch-js-after'>\n` +
            `if (window.wp && window.wp.apiFetch) {\n` +
            `  wp.apiFetch.use( wp.apiFetch.createRootURLMiddleware( ${JSON.stringify(restRoot)} ) );\n` +
            `  wp.apiFetch.nonceMiddleware = wp.apiFetch.createNonceMiddleware( ${JSON.stringify(restNonce)} );\n` +
            `  wp.apiFetch.use( wp.apiFetch.nonceMiddleware );\n` +
            `  wp.apiFetch.use( wp.apiFetch.mediaUploadMiddleware );\n` +
            `  wp.apiFetch.nonceEndpoint = ${JSON.stringify(ajaxUrl)};\n` +
            `}\n` +
            `</script>\n`
        );
      }
      if (inl?.after?.length) {
        ctx.echo(`<script id='${escAssetAttr(sc.handle)}-js-after'>\n${inl.after.join("\n")}\n</script>\n`);
      }
    }
    return printed;
  };
  ctx.defineFn("wp_enqueue_scripts", () => {
    ctx.callFn("do_action", ["wp_enqueue_scripts"]);
  });
  ctx.defineFn("wp_print_styles", (handles: any = false) => {
    ctx.callFn("do_action", ["wp_print_styles"]);
    return PhpArray.from(renderLocalStyles(handles || undefined));
  });
  ctx.defineFn("wp_print_scripts", (handles: any = false) => {
    ctx.callFn("do_action", ["wp_print_scripts"]);
    return PhpArray.from(renderLocalScripts(false, handles || undefined));
  });
  ctx.defineFn("wp_print_head_scripts", () => {
    if (!ctx.callFn("did_action", ["wp_print_scripts"])) {
      ctx.callFn("do_action", ["wp_print_scripts"]);
    }
    return PhpArray.from(renderLocalScripts(false));
  });
  ctx.defineFn("wp_print_footer_scripts", () => {
    ctx.callFn("do_action", ["wp_print_footer_scripts"]);
    renderLocalStyles();
    return PhpArray.from(renderLocalScripts(true));
  });
  ctx.defineFn("wp_site_icon", () => {});
  ctx.defineFn("wp_auth_check_html", () => {});

  // =========================================================================
  // WordPress Admin Menu, Screen & WP_List_Table Core APIs
  // =========================================================================
  const coreParentPrefixes: Record<string, string> = {
    "index.php": "dashboard",
    "edit.php": "posts",
    "upload.php": "media",
    "link-manager.php": "links",
    "edit.php?post_type=page": "pages",
    "edit-comments.php": "comments",
    "themes.php": "appearance",
    "plugins.php": "plugins",
    "users.php": "users",
    "tools.php": "tools",
    "options-general.php": "settings",
    "settings.php": "settings",
  };

  const computeHookSuffix = (slug: string, parentSlug: string): string => {
    const cleanSlug = slug.replace(/\.php$/i, "").replace(/[^a-zA-Z0-9_\-]/g, "-");
    // WordPress core rule: top-level menus and self-referencing first submenus share toplevel_page_{slug}
    if (!parentSlug || slug === parentSlug) return `toplevel_page_${cleanSlug}`;
    const corePrefix = coreParentPrefixes[parentSlug];
    if (corePrefix) return `${corePrefix}_page_${cleanSlug}`;
    const parentMenu = bridge.adminMenus.find((m) => !m.parentSlug && m.slug === parentSlug);
    const strippedParentTitle = (parentMenu ? parentMenu.menuTitle : parentSlug).replace(/<[^>]*>/g, " ").trim();
    const parentBase = strippedParentTitle
      .toLowerCase()
      .replace(/[^a-z0-9_\-]+/g, "-")
      .replace(/^-+|-+$/g, "") || "admin";
    return `${parentBase}_page_${cleanSlug}`;
  };

  const ensureMenuGlobals = () => {
    let menu = ctx.getGlobal("menu");
    if (!(menu instanceof PhpArray)) {
      menu = new PhpArray();
      ctx.setGlobal("menu", menu);
    }
    let submenu = ctx.getGlobal("submenu");
    if (!(submenu instanceof PhpArray)) {
      submenu = new PhpArray();
      ctx.setGlobal("submenu", submenu);
    }
    let pageHooks = ctx.getGlobal("admin_page_hooks");
    if (!(pageHooks instanceof PhpArray)) {
      pageHooks = new PhpArray();
      ctx.setGlobal("admin_page_hooks", pageHooks);
    }
    return { menu, submenu, pageHooks };
  };

  const pushMenu = (
    parentSlug: string,
    pageTitle: any,
    menuTitle: any,
    cap: any,
    slug: any,
    cb?: any,
    iconUrl: any = "",
    position: any = null
  ): string => {
    const s = phpStr(slug);
    const p = phpStr(parentSlug);
    if (!s) return "";
    const pt = phpStr(pageTitle);
    const mt = phpStr(menuTitle) || pt || s;
    const capability = phpStr(cap) || "manage_options";
    const icon = phpStr(iconUrl);
    const pos = position !== null && position !== undefined && position !== "" ? Number(position) : 100 + bridge.adminMenus.length;
    const hookSuffix = computeHookSuffix(s, p);

    const existingIdx = bridge.adminMenus.findIndex((m) => m.slug === s && m.parentSlug === p);
    const record = {
      parentSlug: p,
      title: pt,
      menuTitle: mt,
      capability,
      slug: s,
      icon,
      position: Number.isFinite(pos) ? pos : 100,
      hookSuffix,
      cb: cb || undefined,
    };
    if (existingIdx >= 0) {
      bridge.adminMenus[existingIdx] = record;
    } else {
      bridge.adminMenus.push(record);
    }

    const { menu, submenu, pageHooks } = ensureMenuGlobals();
    if (!p) {
      menu.push(PhpArray.from([mt, capability, s, pt, "menu-top", hookSuffix, icon]));
      const cleanBase = mt.replace(/<[^>]*>/g, " ").trim().toLowerCase().replace(/[^a-z0-9_\-]+/g, "-").replace(/^-+|-+$/g, "");
      if (cleanBase) pageHooks.set(s, cleanBase);
    } else {
      let sub = submenu.get(p);
      if (!(sub instanceof PhpArray)) {
        sub = new PhpArray();
        submenu.set(p, sub);
      }
      sub.push(PhpArray.from([mt, capability, s, pt]));
    }
    return hookSuffix;
  };

  ctx.defineFn("add_menu_page", (pt: any, mt: any, cap: any, slug: any, cb: any = "", icon: any = "", pos: any = null) =>
    pushMenu("", pt, mt, cap, slug, cb, icon, pos)
  );
  ctx.defineFn("add_submenu_page", (parent: any, pt: any, mt: any, cap: any, slug: any, cb: any = "", pos: any = null) =>
    pushMenu(phpStr(parent), pt, mt, cap, slug, cb, "", pos)
  );
  ctx.defineFn("add_options_page", (pt: any, mt: any, cap: any, slug: any, cb: any = "", pos: any = null) =>
    pushMenu("options-general.php", pt, mt, cap, slug, cb, "", pos)
  );
  ctx.defineFn("add_management_page", (pt: any, mt: any, cap: any, slug: any, cb: any = "", pos: any = null) =>
    pushMenu("tools.php", pt, mt, cap, slug, cb, "", pos)
  );
  ctx.defineFn("add_theme_page", (pt: any, mt: any, cap: any, slug: any, cb: any = "", pos: any = null) =>
    pushMenu("themes.php", pt, mt, cap, slug, cb, "", pos)
  );
  ctx.defineFn("add_plugins_page", (pt: any, mt: any, cap: any, slug: any, cb: any = "", pos: any = null) =>
    pushMenu("plugins.php", pt, mt, cap, slug, cb, "", pos)
  );
  ctx.defineFn("add_users_page", (pt: any, mt: any, cap: any, slug: any, cb: any = "", pos: any = null) =>
    pushMenu("users.php", pt, mt, cap, slug, cb, "", pos)
  );
  ctx.defineFn("add_dashboard_page", (pt: any, mt: any, cap: any, slug: any, cb: any = "", pos: any = null) =>
    pushMenu("index.php", pt, mt, cap, slug, cb, "", pos)
  );
  ctx.defineFn("add_posts_page", (pt: any, mt: any, cap: any, slug: any, cb: any = "", pos: any = null) =>
    pushMenu("edit.php", pt, mt, cap, slug, cb, "", pos)
  );
  ctx.defineFn("add_media_page", (pt: any, mt: any, cap: any, slug: any, cb: any = "", pos: any = null) =>
    pushMenu("upload.php", pt, mt, cap, slug, cb, "", pos)
  );
  ctx.defineFn("add_pages_page", (pt: any, mt: any, cap: any, slug: any, cb: any = "", pos: any = null) =>
    pushMenu("edit.php?post_type=page", pt, mt, cap, slug, cb, "", pos)
  );
  ctx.defineFn("add_comments_page", (pt: any, mt: any, cap: any, slug: any, cb: any = "", pos: any = null) =>
    pushMenu("edit-comments.php", pt, mt, cap, slug, cb, "", pos)
  );
  ctx.defineFn("add_links_page", (pt: any, mt: any, cap: any, slug: any, cb: any = "", pos: any = null) =>
    pushMenu("link-manager.php", pt, mt, cap, slug, cb, "", pos)
  );
  ctx.defineFn("remove_menu_page", (slug: any) => {
    const s = phpStr(slug);
    bridge.removedMenus.add(s);
    const idx = bridge.adminMenus.findIndex((m) => !m.parentSlug && m.slug === s);
    if (idx < 0) return false;
    const [removed] = bridge.adminMenus.splice(idx, 1);
    return PhpArray.from([removed.menuTitle, removed.capability, removed.slug, removed.title]);
  });
  ctx.defineFn("remove_submenu_page", (parentSlug: any, slug: any) => {
    const p = phpStr(parentSlug);
    const s = phpStr(slug);
    bridge.removedSubmenus.add(`${p}\x00${s}`);
    const idx = bridge.adminMenus.findIndex((m) => m.parentSlug === p && m.slug === s);
    if (idx < 0) return false;
    const [removed] = bridge.adminMenus.splice(idx, 1);
    return PhpArray.from([removed.menuTitle, removed.capability, removed.slug, removed.title]);
  });
  ctx.defineFn("get_plugin_page_hookname", (pluginPage: any, parentPage: any = "") =>
    computeHookSuffix(phpStr(pluginPage), phpStr(parentPage))
  );
  ctx.defineFn("get_plugin_page_hook", (pluginPage: any, parentPage: any = "") =>
    computeHookSuffix(phpStr(pluginPage), phpStr(parentPage))
  );
  ctx.defineFn("menu_page_url", (slug: any, display = true) => {
    const s = phpStr(slug);
    const found = bridge.adminMenus.find((m) => m.slug === s);
    const base = found && found.parentSlug && found.parentSlug.endsWith(".php") ? found.parentSlug : "admin.php";
    const sep = base.includes("?") ? "&" : "?";
    const amp = s.indexOf("&");
    const pageParam = amp >= 0 ? `${encodeURIComponent(s.slice(0, amp))}${s.slice(amp)}` : encodeURIComponent(s);
    const url = `${bridge.cfg.siteUrl}/wp-admin/${base}${sep}page=${pageParam}`;
    if (phpBool(display)) ctx.echo(url);
    return url;
  });
  ctx.defineFn("get_admin_page_title", () => phpStr(ctx.getGlobal("title") || ""));
  ctx.defineFn("get_admin_page_parent", (parent = "") => phpStr(parent) || phpStr(ctx.getGlobal("parent_file") || "admin.php"));
  ctx.defineFn("self_admin_url", (path = "", scheme?: any) => ctx.callFn("admin_url", [path, scheme]));
  ctx.defineFn("network_admin_url", (path = "", scheme?: any) => ctx.callFn("admin_url", [path, scheme]));
  ctx.defineFn("user_admin_url", (path = "", scheme?: any) => ctx.callFn("admin_url", [path, scheme]));
  ctx.defineFn("is_network_admin", () => false);
  ctx.defineFn("is_user_admin", () => false);
  ctx.defineFn("is_blog_admin", () => state.isAdmin);
  ctx.defineFn("screen_icon", () => "");
  ctx.defineFn("get_screen_icon", () => "");
  ctx.defineFn("wp_admin_notice", (message: any, args: any = new PhpArray()) => {
    const a = PhpArray.from(deref(args));
    const type = phpStr(a.get("type") || "info");
    const dismissible = phpBool(a.get("dismissible")) ? " is-dismissible" : "";
    const extra = phpStr(a.get("additional_classes") || "");
    ctx.echo(`<div class="notice notice-${escHtml(type)}${dismissible} ${escHtml(extra)}"><p>${phpStr(message)}</p></div>\n`);
  });

  // WP_Screen class + get_current_screen / set_current_screen
  class WP_Screen {
    id: string;
    base: string;
    action = "";
    post_type = "";
    taxonomy = "";
    parent_base = "";
    parent_file = "";
    is_network = false;
    is_user = false;
    private helpTabs: Map<string, any> = new Map();
    private helpSidebar = "";
    private options: Map<string, any> = new Map();

    constructor(id = "admin") {
      const raw = phpStr(id) || "admin";
      this.id = raw.replace(/\.php$/i, "");
      this.base = this.id;
    }
    static get(hookName: any = ""): WP_Screen {
      const id = hookName instanceof WP_Screen ? hookName.id : phpStr(hookName || ctx.getGlobal("hook_suffix") || "admin");
      const scr = new WP_Screen(id);
      scr.post_type = phpStr(ctx.getGlobal("typenow") || "");
      if (!scr.post_type && scr.base === "post") {
        const req = ctx.getGlobal("_REQUEST");
        const pid = req instanceof PhpArray ? Number(req.get("post") || 0) : 0;
        if (pid > 0) {
          const p = ctx.callFn("get_post", [pid]);
          if (p && p.post_type) scr.post_type = phpStr(p.post_type);
        }
      }
      scr.taxonomy = phpStr(ctx.getGlobal("taxnow") || "");
      scr.parent_file = phpStr(ctx.getGlobal("parent_file") || "");
      return scr;
    }
    in_admin(admin: any = null): boolean {
      if (!admin) return state.isAdmin;
      return phpStr(admin) === "site" ? state.isAdmin : false;
    }
    is_block_editor(): boolean {
      return false;
    }
    add_help_tab(args: any): void {
      const a = PhpArray.from(deref(args));
      const id = phpStr(a.get("id") || "");
      if (id) this.helpTabs.set(id, a);
    }
    get_help_tabs(): PhpArray {
      const out = new PhpArray();
      for (const [k, v] of this.helpTabs.entries()) out.set(k, v);
      return out;
    }
    remove_help_tab(id: any): void {
      this.helpTabs.delete(phpStr(id));
    }
    remove_help_tabs(): void {
      this.helpTabs.clear();
    }
    set_help_sidebar(content: any): void {
      this.helpSidebar = phpStr(content);
    }
    get_help_sidebar(): string {
      return this.helpSidebar;
    }
    add_option(option: any, args: any = new PhpArray()): void {
      this.options.set(phpStr(option), args);
    }
    get_option(option: any, key: any = false): any {
      const opt = this.options.get(phpStr(option));
      if (!opt) return null;
      if (key && opt instanceof PhpArray) return opt.get(phpStr(key));
      return opt;
    }
    render_screen_meta(): void {}
  }
  ctx.defineClass("WP_Screen", WP_Screen);
  ctx.defineFn("set_current_screen", (hookName: any = "") => {
    const scr = hookName instanceof WP_Screen ? hookName : WP_Screen.get(hookName);
    ctx.setGlobal("current_screen", scr);
    ctx.callFn("do_action", ["current_screen", scr]);
    return scr;
  });
  ctx.defineFn("get_current_screen", () => {
    const cur = ctx.getGlobal("current_screen");
    if (cur instanceof WP_Screen) return cur;
    return state.isAdmin ? WP_Screen.get() : null;
  });
  ctx.defineFn("add_screen_option", (option: any, args: any = new PhpArray()) => {
    const scr = ctx.callFn("get_current_screen");
    if (scr && typeof scr.add_option === "function") scr.add_option(option, args);
  });
  ctx.defineFn("get_column_headers", (screen: any) => {
    const scr = screen instanceof WP_Screen ? screen : WP_Screen.get(screen);
    const id = scr?.id || "admin";
    const cols = ctx.callFn("apply_filters", [`manage_${id}_columns`, new PhpArray()]);
    return cols instanceof PhpArray ? cols : PhpArray.from(deref(cols));
  });
  ctx.defineFn("get_hidden_columns", (screen: any) => {
    const scr = screen instanceof WP_Screen ? screen : WP_Screen.get(screen);
    const id = scr?.id || "admin";
    const cols = ctx.callFn("apply_filters", ["hidden_columns", new PhpArray(), scr, false]);
    return cols instanceof PhpArray ? cols : new PhpArray();
  });

  // WP_List_Table base class (wp-admin/includes/class-wp-list-table.php)
  class WP_List_Table {
    items: any = new PhpArray();
    _args: PhpArray = new PhpArray();
    _pagination_args: PhpArray = new PhpArray();
    screen: any = null;
    _column_headers: any = null;
    compat_fields: PhpArray = PhpArray.from(["_args", "_pagination_args", "screen", "_actions", "_pagination"]);
    compat_methods: PhpArray = new PhpArray();

    constructor(args: any = new PhpArray()) {
      this.__construct(args);
    }
    private _callOverride(name: string, ...args: any[]): any {
      const mFn = (this as any)[`__m_${name}`];
      if (typeof mFn === "function") return mFn.apply(this, args);
      const fn = (this as any)[name];
      if (typeof fn === "function") return fn.apply(this, args);
      return undefined;
    }
    __construct(args: any = new PhpArray()): void {
      const a = PhpArray.from(deref(args));
      if (!a.has("plural")) a.set("plural", "");
      if (!a.has("singular")) a.set("singular", "");
      if (!a.has("ajax")) a.set("ajax", false);
      this._args = a;
      this.screen = a.get("screen") || ctx.callFn("get_current_screen") || WP_Screen.get();
    }
    ajax_user_can(): boolean {
      return true;
    }
    prepare_items(): void {}
    set_pagination_args(args: any): void {
      const a = PhpArray.from(deref(args));
      const totalItems = Number(a.get("total_items") ?? 0) || 0;
      const perPage = Number(a.get("per_page") ?? 20) || 20;
      const totalPages = Number(a.get("total_pages") ?? (perPage > 0 ? Math.ceil(totalItems / perPage) : 1)) || 1;
      a.set("total_items", totalItems);
      a.set("per_page", perPage);
      a.set("total_pages", totalPages);
      this._pagination_args = a;
    }
    get_pagination_arg(key: any): any {
      return this._pagination_args.get(phpStr(key));
    }
    has_items(): boolean {
      if (this.items instanceof PhpArray) return this.items.length > 0;
      if (Array.isArray(this.items)) return this.items.length > 0;
      return Boolean(this.items);
    }
    no_items(): void {
      ctx.echo("No items found.");
    }
    search_box(text: any, inputId: any): void {
      const id = escHtml(`${phpStr(inputId)}-search-input`);
      const val = escHtml(phpStr(ctx.getGlobal("_REQUEST")?.get?.("s") || ""));
      ctx.echo(`<p class="search-box"><label class="screen-reader-text" for="${id}">${escHtml(phpStr(text))}:</label>`);
      ctx.echo(`<input type="search" id="${id}" name="s" value="${val}" />`);
      ctx.echo(`<input type="submit" id="search-submit" class="button" value="${escHtml(phpStr(text))}" /></p>`);
    }
    get_views(): PhpArray {
      return new PhpArray();
    }
    views(): void {
      const v = this._callOverride("get_views");
      if (!(v instanceof PhpArray) || v.length === 0) return;
      ctx.echo('<ul class="subsubsub">');
      const items: string[] = [];
      for (const [k, html] of v.entries()) {
        items.push(`<li class="${escHtml(phpStr(k))}">${phpStr(html)}</li>`);
      }
      ctx.echo(items.join(" | "));
      ctx.echo("</ul>");
    }
    get_bulk_actions(): PhpArray {
      return new PhpArray();
    }
    bulk_actions(which = ""): void {
      const actions = this._callOverride("get_bulk_actions");
      if (!(actions instanceof PhpArray) || actions.length === 0) return;
      const name = which === "bottom" ? "action2" : "action";
      ctx.echo(`<select name="${name}" id="bulk-action-selector-${escHtml(which || "top")}"><option value="-1">Bulk actions</option>`);
      for (const [k, label] of actions.entries()) {
        ctx.echo(`<option value="${escHtml(phpStr(k))}">${escHtml(phpStr(label))}</option>`);
      }
      ctx.echo(`</select><input type="submit" class="button action" value="Apply" />`);
    }
    current_action(): any {
      const req = ctx.getGlobal("_REQUEST");
      const a1 = phpStr(req?.get?.("action") || "");
      if (a1 && a1 !== "-1") return a1;
      const a2 = phpStr(req?.get?.("action2") || "");
      if (a2 && a2 !== "-1") return a2;
      return false;
    }
    row_actions(actions: any, alwaysVisible = false): string {
      const a = PhpArray.from(deref(actions));
      if (a.length === 0) return "";
      const parts: string[] = [];
      for (const [k, v] of a.entries()) {
        parts.push(`<span class="${escHtml(phpStr(k))}">${phpStr(v)}</span>`);
      }
      return `<div class="${alwaysVisible ? "row-actions visible" : "row-actions"}">${parts.join(" | ")}</div>`;
    }
    get_pagenum(): number {
      const p = Number(ctx.getGlobal("_REQUEST")?.get?.("paged") ?? 1);
      return Number.isFinite(p) && p > 0 ? Math.floor(p) : 1;
    }
    get_items_per_page(_option: any, defaultVal = 20): number {
      return Number(defaultVal) || 20;
    }
    get_columns(): PhpArray {
      return ctx.callFn("get_column_headers", [this.screen]);
    }
    get_hidden_columns(): PhpArray {
      return new PhpArray();
    }
    get_sortable_columns(): PhpArray {
      return new PhpArray();
    }
    get_default_primary_column_name(): string {
      const cols = this.get_column_info().get(0);
      if (cols instanceof PhpArray) {
        for (const [k] of cols.entries()) {
          if (phpStr(k) !== "cb") return phpStr(k);
        }
      }
      return "";
    }
    get_primary_column_name(): string {
      return this._callOverride("get_default_primary_column_name");
    }
    get_column_info(): PhpArray {
      if (this._column_headers instanceof PhpArray && this._column_headers.length >= 3) {
        return this._column_headers;
      }
      let cols = this._callOverride("get_columns");
      if (!(cols instanceof PhpArray) || cols.length === 0) {
        cols = ctx.callFn("get_column_headers", [this.screen]);
      }
      const hidden = this._callOverride("get_hidden_columns");
      const sortable = this._callOverride("get_sortable_columns");
      let primary = "";
      if (cols instanceof PhpArray) {
        for (const [k] of cols.entries()) {
          if (phpStr(k) !== "cb") { primary = phpStr(k); break; }
        }
      }
      this._column_headers = PhpArray.from([cols, hidden, sortable, primary]);
      return this._column_headers;
    }
    get_column_count(): number {
      const info = this.get_column_info();
      const cols = info.get(0);
      const hidden = info.get(1);
      const total = cols instanceof PhpArray ? cols.length : 0;
      const hid = hidden instanceof PhpArray ? hidden.length : 0;
      return Math.max(1, total - hid);
    }
    print_column_headers(_withId = true): void {
      const info = this.get_column_info();
      const cols = info.get(0);
      const hiddenArr = info.get(1) instanceof PhpArray ? (info.get(1) as PhpArray).values().map(phpStr) : [];
      if (!(cols instanceof PhpArray)) return;
      for (const [key, label] of cols.entries()) {
        const k = phpStr(key);
        if (hiddenArr.includes(k)) continue;
        if (k === "cb") {
          ctx.echo(`<td class="manage-column column-cb check-column">${phpStr(label)}</td>`);
        } else {
          ctx.echo(`<th scope="col" class="manage-column column-${escHtml(k)}">${phpStr(label)}</th>`);
        }
      }
    }
    get_table_classes(): PhpArray {
      const plural = phpStr(this._args.get("plural") || "");
      return PhpArray.from(["widefat", "fixed", "striped", "table-view-list", plural].filter(Boolean));
    }
    column_default(item: any, colName: any): string {
      const k = phpStr(colName);
      if (item instanceof PhpArray) return phpStr(item.get(k) ?? "");
      if (item && typeof item === "object" && k in item) return phpStr(item[k] ?? "");
      return "";
    }
    column_cb(_item: any): string {
      return "";
    }
    single_row_columns(item: any): void {
      const info = this.get_column_info();
      const cols = info.get(0);
      const hiddenArr = info.get(1) instanceof PhpArray ? (info.get(1) as PhpArray).values().map(phpStr) : [];
      if (!(cols instanceof PhpArray)) return;
      for (const [key] of cols.entries()) {
        const k = phpStr(key);
        if (hiddenArr.includes(k)) continue;
        if (k === "cb") {
          // Open <th> BEFORE invoking column_cb so both return-based AND echo-based subclasses stay inside the cell!
          ctx.echo(`<th scope="row" class="check-column">`);
          const cbRet = this._callOverride("column_cb", item);
          if (cbRet !== undefined && cbRet !== null && cbRet !== false && cbRet !== "") {
            ctx.echo(phpStr(cbRet));
          }
          ctx.echo("</th>");
          continue;
        }
        const methodName = `column_${k}`;
        // Open <td> BEFORE invoking column callback so echo-based column_{name}() methods never foster-parent above <thead>!
        ctx.echo(`<td class="${escHtml(k)} column-${escHtml(k)}">`);
        let cell: any;
        if (typeof (this as any)[`__m_${methodName}`] === "function") {
          cell = (this as any)[`__m_${methodName}`](item);
        } else if (typeof (this as any)[methodName] === "function") {
          cell = (this as any)[methodName](item);
        } else {
          cell = this._callOverride("column_default", item, k);
        }
        if (cell !== undefined && cell !== null && cell !== false && cell !== "") {
          ctx.echo(phpStr(cell));
        }
        ctx.echo("</td>");
      }
    }
    single_row(item: any): void {
      ctx.echo("<tr>");
      this._callOverride("single_row_columns", item);
      ctx.echo("</tr>");
    }
    display_rows(): void {
      const list = this.items instanceof PhpArray ? this.items.values() : Array.isArray(this.items) ? this.items : [];
      for (const item of list) {
        this._callOverride("single_row", item);
      }
    }
    display_rows_or_placeholder(): void {
      if (this.has_items()) {
        this._callOverride("display_rows");
      } else {
        ctx.echo(`<tr class="no-items"><td class="colspanchange" colspan="${this.get_column_count()}">`);
        this._callOverride("no_items");
        ctx.echo("</td></tr>");
      }
    }
    pagination(_which = "top"): void {
      const total = Number(this._pagination_args.get("total_items") ?? 0);
      if (!total) return;
      ctx.echo(`<div class="tablenav-pages"><span class="displaying-num">${total} items</span></div>`);
    }
    extra_tablenav(_which = ""): void {}
    display_tablenav(which: any): void {
      const w = phpStr(which) || "top";
      ctx.echo(`<div class="tablenav ${escHtml(w)}"><div class="alignleft actions bulkactions">`);
      this._callOverride("bulk_actions", w);
      ctx.echo("</div>");
      this._callOverride("extra_tablenav", w);
      this._callOverride("pagination", w);
      ctx.echo('<br class="clear" /></div>');
    }
    display(): void {
      const clsArr = this._callOverride("get_table_classes");
      const classes = clsArr instanceof PhpArray ? clsArr.values().map(phpStr).join(" ") : "widefat fixed striped";
      this._callOverride("display_tablenav", "top");
      ctx.echo(`<table class="wp-list-table ${escHtml(classes)}"><thead><tr>`);
      this.print_column_headers(true);
      ctx.echo('</tr></thead><tbody id="the-list">');
      this.display_rows_or_placeholder();
      ctx.echo("</tbody><tfoot><tr>");
      this.print_column_headers(false);
      ctx.echo("</tr></tfoot></table>");
      this._callOverride("display_tablenav", "bottom");
    }
  }
  ctx.defineClass("WP_List_Table", WP_List_Table);

  // WP_Importer base class & importer registry (wp-admin/includes/class-wp-importer.php + import.php)
  class WP_Importer {
    constructor() {}
    __construct(): void {}
    get_imported_posts(_importer_name: any, _bid: any): PhpArray { return new PhpArray(); }
    count_imported_posts(_importer_name: any, _bid: any): number { return 0; }
    set_blog(_blog_id: any): number { return 1; }
    set_user(_user_id: any): number { return 1; }
    get_page(_url: any, _response_code = 200): any { return false; }
    min_whitespace(str: any): string { return phpStr(str).replace(/\s+/g, " ").trim(); }
    table_exists(_table: any): boolean { return true; }
    bump_request_timeout(_val: any): number { return 60; }
    cmpr_strlen(a: any, b: any): number { return phpStr(b).length - phpStr(a).length; }
    get_tag(str: any, tag: any): string {
      const m = new RegExp(`<${phpStr(tag)}[^>]*>([\\s\\S]*?)<\\/${phpStr(tag)}>`, "i").exec(phpStr(str));
      return m ? m[1].trim() : "";
    }
    is_user_over_quota(): boolean { return false; }
    stop_the_insanity(): void {}
  }
  ctx.defineClass("WP_Importer", WP_Importer);
  ctx.defineFn("register_importer", (id: any, name: any, description: any, callback: any) => {
    let imps = ctx.getGlobal("wp_importers");
    if (!(imps instanceof PhpArray)) {
      imps = new PhpArray();
      ctx.setGlobal("wp_importers", imps);
    }
    imps.set(phpStr(id), PhpArray.from([phpStr(name), phpStr(description), callback]));
  });
  ctx.defineFn("wp_import_handle_upload", () => new PhpArray([["error", "No file uploaded."]]));
  ctx.defineFn("wp_import_cleanup", (_id: any) => true);
}
