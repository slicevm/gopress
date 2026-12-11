/**
 * @gopress/wp-sdk — WordPress Settings API, Meta Boxes, Customizer theme_mods & Plugin Activation Hooks
 */

import { PhpArray, PhpContext, deref, phpBool, phpStr } from "../php-rt/context.ts";
import { HostBridge } from "./bridge.ts";
import { RequestState, escHtml } from "./types.ts";

interface RegisteredSetting {
  optionGroup: string;
  optionName: string;
  type: string;
  description: string;
  sanitizeCallback: any;
  defaultValue: any;
  hasDefault: boolean;
}

interface SettingsSection {
  id: string;
  title: string;
  callback: any;
  args: PhpArray;
}

interface SettingsField {
  id: string;
  title: string;
  callback: any;
  args: PhpArray;
}

interface SettingsError {
  setting: string;
  code: string;
  message: string;
  type: string;
}

export function installSettingsAndMetaAPI(ctx: PhpContext, bridge: HostBridge, state: RequestState): void {
  const registeredSettings = new Map<string, RegisteredSetting>();
  const settingsSections = new Map<string, Map<string, SettingsSection>>(); // page -> sectionId -> section
  const settingsFields = new Map<string, Map<string, Map<string, SettingsField>>>(); // page -> sectionId -> fieldId -> field
  const settingsErrors: SettingsError[] = [];

  // =========================================================================
  // 1. Customizer theme_mods (backed by wp_options `theme_mods_{stylesheet}`)
  // =========================================================================
  const themeModsOptionName = () => `theme_mods_${state.themeSlug || phpStr(ctx.callFn("get_option", ["stylesheet", "twentytwentyone"]))}`;

  ctx.defineFn("get_theme_mods", () => {
    const raw = ctx.callFn("get_option", [themeModsOptionName(), false]);
    if (raw instanceof PhpArray) return raw;
    if (raw && typeof raw === "object") return PhpArray.from(raw);
    return new PhpArray();
  });
  ctx.defineFn("get_theme_mod", (name: string, def: any = false) => {
    const k = phpStr(name);
    const mods: PhpArray = ctx.callFn("get_theme_mods");
    const val = mods.has(k) ? mods.get(k) : def;
    return ctx.callFn("apply_filters", [`theme_mod_${k}`, val]);
  });
  ctx.defineFn("set_theme_mod", (name: string, val: any) => {
    const k = phpStr(name);
    const mods: PhpArray = ctx.callFn("get_theme_mods").clone();
    const oldVal = mods.has(k) ? mods.get(k) : false;
    const filtered = ctx.callFn("apply_filters", [`pre_set_theme_mod_${k}`, val, oldVal]);
    mods.set(k, filtered);
    return Boolean(ctx.callFn("update_option", [themeModsOptionName(), mods]));
  });
  ctx.defineFn("remove_theme_mod", (name: string) => {
    const k = phpStr(name);
    const mods: PhpArray = ctx.callFn("get_theme_mods").clone();
    if (!mods.has(k)) return;
    mods.unset(k);
    ctx.callFn("update_option", [themeModsOptionName(), mods]);
  });
  ctx.defineFn("remove_theme_mods", () => {
    ctx.callFn("delete_option", [themeModsOptionName()]);
  });

  // =========================================================================
  // 2. WordPress Settings API
  // =========================================================================
  ctx.defineFn("register_setting", (optionGroup: string, optionName: string, args: any = new PhpArray()) => {
    const grp = phpStr(optionGroup);
    const opt = phpStr(optionName);
    let sanitizeCb: any = null;
    let type = "string";
    let description = "";
    let defaultVal: any = undefined;
    let hasDefault = false;

    const rawArgs = deref(args);
    if (typeof rawArgs === "function" || typeof rawArgs === "string") {
      sanitizeCb = rawArgs;
    } else if (rawArgs instanceof PhpArray) {
      if (rawArgs.has("sanitize_callback")) sanitizeCb = rawArgs.get("sanitize_callback");
      if (rawArgs.has("type")) type = phpStr(rawArgs.get("type"));
      if (rawArgs.has("description")) description = phpStr(rawArgs.get("description"));
      if (rawArgs.has("default")) {
        defaultVal = rawArgs.get("default");
        hasDefault = true;
      }
    }

    registeredSettings.set(opt, {
      optionGroup: grp,
      optionName: opt,
      type,
      description,
      sanitizeCallback: sanitizeCb,
      defaultValue: defaultVal,
      hasDefault,
    });
    if (sanitizeCb) {
      ctx.callFn("add_filter", [`sanitize_option_${opt}`, sanitizeCb, 10, 3]);
    }
    if (hasDefault) {
      ctx.callFn("add_filter", [`default_option_${opt}`, () => defaultVal, 10, 3]);
    }
    bridge.callHostOnce(`setting:${grp}:${opt}`, "register_setting", { group: grp, name: opt });
    return true;
  });

  ctx.defineFn("unregister_setting", (optionGroup: string, optionName: string) => {
    const grp = phpStr(optionGroup);
    const opt = phpStr(optionName);
    const rec = registeredSettings.get(opt);
    if (rec && rec.sanitizeCallback) {
      ctx.callFn("remove_filter", [`sanitize_option_${opt}`, rec.sanitizeCallback]);
    }
    registeredSettings.delete(opt);
    bridge.callHost("unregister_setting", { group: grp, name: opt });
    return true;
  });

  ctx.defineFn("get_registered_settings", () => {
    const out = new PhpArray();
    for (const [k, rec] of registeredSettings.entries()) {
      const item = new PhpArray([
        ["group", rec.optionGroup],
        ["type", rec.type],
        ["description", rec.description],
        ["sanitize_callback", rec.sanitizeCallback],
      ]);
      if (rec.hasDefault) item.set("default", rec.defaultValue);
      out.set(k, item);
    }
    return out;
  });

  ctx.defineFn("add_settings_section", (id: string, title: string, callback: any, page: string, args: any = new PhpArray()) => {
    const pg = phpStr(page);
    const sid = phpStr(id);
    if (!settingsSections.has(pg)) settingsSections.set(pg, new Map());
    settingsSections.get(pg)!.set(sid, {
      id: sid,
      title: phpStr(title),
      callback,
      args: PhpArray.from(deref(args)),
    });
  });

  ctx.defineFn("add_settings_field", (id: string, title: string, callback: any, page: string, section = "default", args: any = new PhpArray()) => {
    const pg = phpStr(page);
    const sec = phpStr(section) || "default";
    const fid = phpStr(id);
    if (!settingsFields.has(pg)) settingsFields.set(pg, new Map());
    const secMap = settingsFields.get(pg)!;
    if (!secMap.has(sec)) secMap.set(sec, new Map());
    secMap.get(sec)!.set(fid, {
      id: fid,
      title: phpStr(title),
      callback,
      args: PhpArray.from(deref(args)),
    });
  });

  ctx.defineFn("settings_fields", (optionGroup: string) => {
    const grp = escHtml(phpStr(optionGroup));
    ctx.echo(`<input type="hidden" name="option_page" value="${grp}" />`);
    ctx.echo(`<input type="hidden" name="action" value="update" />`);
    ctx.callFn("wp_nonce_field", [`${phpStr(optionGroup)}-options`]);
  });

  ctx.defineFn("do_settings_fields", (page: string, section: string) => {
    const fields = settingsFields.get(phpStr(page))?.get(phpStr(section));
    if (!fields || fields.size === 0) return;
    for (const field of fields.values()) {
      const cls = field.args.has("class") ? ` class="${escHtml(phpStr(field.args.get("class")))}"` : "";
      ctx.echo(`<tr${cls}>`);
      if (field.args.has("label_for") && phpStr(field.args.get("label_for"))) {
        ctx.echo(`<th scope="row"><label for="${escHtml(phpStr(field.args.get("label_for")))}">${field.title}</label></th>`);
      } else {
        ctx.echo(`<th scope="row">${field.title}</th>`);
      }
      ctx.echo("<td>");
      if (field.callback) ctx.callCallable(field.callback, [field.args]);
      ctx.echo("</td></tr>");
    }
  });

  ctx.defineFn("do_settings_sections", (page: string) => {
    const pg = phpStr(page);
    const secs = settingsSections.get(pg);
    if (!secs || secs.size === 0) return;
    for (const sec of secs.values()) {
      if (sec.title) ctx.echo(`<h2>${sec.title}</h2>\n`);
      if (sec.callback) {
        const argArr = new PhpArray([["id", sec.id], ["title", sec.title], ["callback", sec.callback]]);
        ctx.callCallable(sec.callback, [argArr]);
      }
      const fields = settingsFields.get(pg)?.get(sec.id);
      if (fields && fields.size > 0) {
        ctx.echo('<table class="form-table" role="presentation">');
        ctx.callFn("do_settings_fields", [pg, sec.id]);
        ctx.echo("</table>");
      }
    }
  });

  ctx.defineFn("get_submit_button", (text = "", type: any = "primary large", name = "submit", wrap = true, otherAttrs: any = null) => {
    const label = phpStr(text) || "Save Changes";
    const rawType = deref(type);
    const typeTokens = rawType instanceof PhpArray
      ? rawType.values().flatMap((v) => phpStr(v).split(/\s+/))
      : phpStr(rawType).split(/\s+/);
    const classes = typeTokens
      .filter(Boolean)
      .map((c) => (c === "primary" || c === "secondary" || c === "delete" ? `button-${c}` : c));
    if (!classes.includes("button")) classes.unshift("button");
    const nm = escHtml(phpStr(name) || "submit");
    let extra = "";
    const oa = deref(otherAttrs);
    if (oa instanceof PhpArray) {
      for (const [k, v] of oa.entries()) extra += ` ${escHtml(phpStr(k))}="${escHtml(phpStr(v))}"`;
    } else if (typeof oa === "string" && oa.trim()) {
      extra = " " + oa.trim();
    }
    let btn = `<input type="submit" name="${nm}" id="${nm}" class="${escHtml(classes.join(" "))}" value="${escHtml(label)}"${extra} />`;
    if (phpBool(wrap)) btn = `<p class="submit">${btn}</p>`;
    return btn;
  });

  ctx.defineFn("submit_button", (text = "", type = "primary", name = "submit", wrap = true, otherAttrs: any = null) => {
    ctx.echo(ctx.callFn("get_submit_button", [text, type, name, wrap, otherAttrs]));
  });

  ctx.defineFn("add_settings_error", (setting: string, code: string, message: string, type = "error") => {
    settingsErrors.push({ setting: phpStr(setting), code: phpStr(code), message: phpStr(message), type: phpStr(type) || "error" });
  });

  ctx.defineFn("get_settings_errors", (setting = "") => {
    const s = phpStr(setting);
    const list = s ? settingsErrors.filter((e) => e.setting === s) : settingsErrors;
    return PhpArray.from(list.map((e) => new PhpArray([["setting", e.setting], ["code", e.code], ["message", e.message], ["type", e.type]])));
  });

  ctx.defineFn("settings_errors", (setting = "") => {
    const errs: PhpArray = ctx.callFn("get_settings_errors", [setting]);
    for (const item of errs.values()) {
      const t = escHtml(phpStr(item.get("type") || "error"));
      const code = escHtml(phpStr(item.get("code") || ""));
      const msg = phpStr(item.get("message") || "");
      ctx.echo(`<div id="setting-error-${code}" class="notice notice-${t} settings-error is-dismissible"><p><strong>${msg}</strong></p></div>\n`);
    }
  });

  // =========================================================================
  // 3. WordPress Meta Boxes Registry ($GLOBALS['wp_meta_boxes'])
  // =========================================================================
  const ensureMetaBoxesGlobal = (): PhpArray => {
    let g = ctx.getGlobal("wp_meta_boxes");
    if (!(g instanceof PhpArray)) {
      g = new PhpArray();
      ctx.setGlobal("wp_meta_boxes", g);
    }
    return g;
  };

  ctx.defineFn("add_meta_box", (id: string, title: string, callback: any, screen: any = "post", context = "advanced", priority = "default", cbArgs: any = null) => {
    const root = ensureMetaBoxesGlobal();
    const screens = screen instanceof PhpArray ? screen.values().map(phpStr) : [phpStr(screen) || "post"];
    const ctxName = phpStr(context) || "advanced";
    const prio = phpStr(priority) || "default";
    const boxId = phpStr(id);
    for (const scr of screens) {
      if (!root.has(scr)) root.set(scr, new PhpArray());
      const scrArr: PhpArray = root.get(scr);
      if (!scrArr.has(ctxName)) scrArr.set(ctxName, new PhpArray());
      const ctxArr: PhpArray = scrArr.get(ctxName);
      if (!ctxArr.has(prio)) ctxArr.set(prio, new PhpArray());
      const prioArr: PhpArray = ctxArr.get(prio);
      prioArr.set(boxId, new PhpArray([
        ["id", boxId],
        ["title", phpStr(title)],
        ["callback", callback],
        ["args", cbArgs],
      ]));
    }
  });

  ctx.defineFn("remove_meta_box", (id: string, screen: any, context: string) => {
    const root = ensureMetaBoxesGlobal();
    const screens = screen instanceof PhpArray ? screen.values().map(phpStr) : [phpStr(screen) || "post"];
    const ctxName = phpStr(context) || "advanced";
    const boxId = phpStr(id);
    for (const scr of screens) {
      const ctxArr = root.get(scr)?.get?.(ctxName);
      if (ctxArr instanceof PhpArray) {
        for (const prio of ["high", "core", "default", "low"]) {
          const prioArr = ctxArr.get(prio);
          if (prioArr instanceof PhpArray && prioArr.has(boxId)) {
            prioArr.set(boxId, false);
          }
        }
      }
    }
  });

  ctx.defineFn("do_meta_boxes", (screen: string, context: string, dataObject: any) => {
    const root = ensureMetaBoxesGlobal();
    const ctxArr = root.get(phpStr(screen))?.get?.(phpStr(context));
    if (!(ctxArr instanceof PhpArray)) return 0;
    let count = 0;
    for (const prio of ["high", "sorted", "core", "default", "low"]) {
      const prioArr = ctxArr.get(prio);
      if (!(prioArr instanceof PhpArray)) continue;
      for (const box of prioArr.values()) {
        if (!(box instanceof PhpArray) || !box.get("id")) continue;
        count++;
        const boxId = escHtml(phpStr(box.get("id")));
        const title = phpStr(box.get("title"));
        ctx.echo(`<div id="${boxId}" class="postbox"><div class="postbox-header"><h2>${title}</h2></div><div class="inside">`);
        const cb = box.get("callback");
        if (cb) ctx.callCallable(cb, [dataObject, box]);
        ctx.echo("</div></div>");
      }
    }
    return count;
  });

  // =========================================================================
  // 4. Plugin Activation, Deactivation & Uninstall Hooks
  // =========================================================================
  ctx.defineFn("register_activation_hook", (file: string, callback: any) => {
    const base = phpStr(ctx.callFn("plugin_basename", [file]));
    ctx.callFn("add_action", [`activate_${base}`, callback]);
  });
  ctx.defineFn("register_deactivation_hook", (file: string, callback: any) => {
    const base = phpStr(ctx.callFn("plugin_basename", [file]));
    ctx.callFn("add_action", [`deactivate_${base}`, callback]);
  });
  ctx.defineFn("register_uninstall_hook", (file: string, callback: any) => {
    const base = phpStr(ctx.callFn("plugin_basename", [file]));
    ctx.callFn("add_action", [`uninstall_${base}`, callback]);
  });
}
