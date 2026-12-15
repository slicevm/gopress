# Migrating WordPress Sites, Themes & Plugins

[← Using GoPress](using-gopress.md) · [Docs Home](README.md) · [Next: Writing Native Themes →](native-themes.md)

GoPress runs unmodified WordPress themes and plugins **without PHP-FPM at runtime**. PHP code is parsed once with Nikic PHP-Parser, lowered to ES2022 TypeScript, and packed into standalone, capability-sandboxed **SliceVM `.cas` MicroVMs** (`bundles/{plugins,themes}/<slug>/`).

---

## 1. Full-Site Migration (`gopress-migrate`)

If you have a WordPress backup directory or `.zip` archive (containing `wp-content/` and a `.sql` dump):

```powershell
# Migrate a WordPress backup into SQLite or MariaDB + wp-content, with PHP-serialization-safe URL rewriting
.\bin\gopress-migrate.exe `
  --source .\my-wp-backup\ `
  --target .\my-gopress-site\ `
  --db-driver sqlite `
  --db-dsn .\my-gopress-site\site.db `
  --old-url https://old-production-site.com `
  --new-url http://127.0.0.1:8080
```

What `gopress-migrate` does automatically:
1. Extracts `wp-content/themes/`, `wp-content/plugins/`, and `wp-content/uploads/`.
2. Imports SQL dumps into MariaDB/MySQL or translates MySQL DDL into SQLite cleanly.
3. Rewrites `--old-url` → `--new-url` across `wp_posts`, `wp_postmeta`, and `wp_options` using GoPress's native **`phpser`** engine — **preserving exact `s:N:"..."` byte lengths** inside PHP-serialized options and widget configs so nothing ever corrupts.
4. Generates a **Migration & OCap Readiness Report** detecting FSE block themes vs. classic PHP themes and flagging plugins that need outbound network allowlists or DB write permissions.

---

## 2. Transpiling Themes & Plugins (`gopress-transpile`)

After placing any WordPress theme in `wp-content/themes/<slug>/` or plugin in `wp-content/plugins/<slug>/`:

```powershell
# Transpile all themes and plugins under wp-content/ into isolated .cas sandboxes under bundles/
$env:RUST_MIN_STACK = '16777216'
.\bin\gopress-transpile.exe `
  --content-dir .\my-gopress-site\wp-content `
  --bundle-dir  .\my-gopress-site\bundles
```

### How `.cas` + `lazy_mods.bin` Packing Works
- **Small modules (≤ 25 PHP files):** All transpiled TypeScript modules are bundled eagerly into a single BLAKE3-addressed `plugin.cas` / `theme.cas`.
- **Large modules (> 25 PHP files — e.g. WooCommerce 3,660 files, BuddyPress 687 files, bbPress 242 files):**
  - Entrypoints and hot files pack into `plugin.cas` (`~5–6 MB`).
  - Cold/admin/CLI files pack into a SHA-256-verified **`lazy_mods.bin`** archive loaded strictly on demand, cutting per-sandbox RAM usage by ~80%.
- **Automatic OCap Tiers:** `manifest.json` is emitted alongside each `.cas` with scaled fuel/memory defaults (`200M fuel / 512 MB` for standard plugins, `1000M / 1024 MB` for 500+ file engines like BuddyPress, `2000M / 1024 MB` for 2,000+ file platforms like WooCommerce).

### Verified Complex Third-Party WordPress Stacks

| Plugin / Theme | PHP Files | Clean Parse | Verified Features |
| :--- | :---: | :---: | :--- |
| **WooCommerce 11.3.1** | `3,660` | `100%` | `dbDelta` (36 tables), HPOS, `[products]`, Store API, `wc-ajax` cart/checkout, COD orders, SMTP emails |
| **BuddyPress 14.5** | `687` | `100%` | Warm sandbox, `buddypress` CPT, `/wp-json/buddypress/v1/`, Activity/Members/XProfile |
| **ACF 6.8+** | `293` | `100%` | Custom fields, meta caching, `[acf]` shortcode, Admin SPA integration |
| **The SEO Framework** | `276` | `100%` | PHP 8 namespaces, generators, canonical/OG/JSON-LD tags |
| **bbPress 2.7** | `242` | `100%` | `forum`/`topic`/`reply` CPTs, 17 shortcodes (`[bbp-forum-index]`, `[bbp-topic-index]`, `[bbp-stats]`), breadcrumbs, CSS |
| **Redirection** | `188` | `100%` | Custom DB tables, regex 301/302 redirects, REST API |
| **WPCasa** | `180` | `100%` | `listing` CPT, 6 property shortcodes, taxonomies |
| **Contact Form 7** | `171` | `100%` | Forms, shortcodes, REST API validation & mail |
| **OllieWP/ollie** (FSE) | `118` | `100%` | `theme.json` v3, 50+ block patterns, WP 6.6+ block style variations, per-block CSS |
| **Colorlib `south-wp`** (FSE) | `41` | `100%` | `theme.json`, WP 6.5+ Block Bindings, custom search/property templates |

---

## 3. Zero-Downtime Plugin Installation from `/wp-admin/`

You don't even need the CLI for single plugins:
1. Open `/wp-admin/` → **Plugins** → **Upload Plugin (.zip)**.
2. Select any standard WordPress `.zip` plugin.
3. GoPress transpiles, packs `plugin.cas`, warms the sandbox, and hot-swaps it into live routing with zero downtime.

---

## 4. Troubleshooting Imported Plugins

- **Outbound HTTP blocked (`ocap denied: allow_net`):** By default, sandboxes cannot make external HTTP calls. Add the required API hostname (e.g. `api.stripe.com`) in **Admin → Plugins → OCap** or `bundles/plugins/<slug>/manifest.json`.
- **Custom DB tables missing:** Ensure the plugin's `allow_db_write` capability is enabled and trigger activation (or run its installer hook) so GoPress's `dbDelta()` creates the tables.
- **Debugging hook/SQL behavior:** Open `/_gopress/` to see the full hook & SQL waterfall for any request, or inspect the generated `.ts` source in `bundles/plugins/<slug>/ts/`.

---

[← Using GoPress](using-gopress.md) · [Docs Home](README.md) · [Next: Writing Native Themes →](native-themes.md)
