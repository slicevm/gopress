# Using GoPress

[← Getting Started](getting-started.md) · [Docs Home](README.md) · [Next: Migrating WordPress →](migrating-wordpress.md)

GoPress ships with an embedded **React 19 Admin SPA** (`/wp-admin/`), a **Visual Gutenberg & FSE Site Editor**, a **4-Mode AI Coding & Ops Agent**, and a real-time **Execution X-Ray Inspector** (`/_gopress/`).

---

## 1. The Modern Admin SPA (`/wp-admin/`)

Sign in with any WordPress administrator account (standard `phpass` and WordPress 6.8+ `bcrypt` hashes are both supported).

Key productivity features:
- **`Cmd+K` / `Ctrl+K` Command Palette:** Jump straight to any post, page, Custom Post Type, plugin admin screen, theme template, or setting.
- **WordPress-Canonical Navigation:** Automatically reflects all registered Custom Post Types (`Products`, `Forums`, `Topics`, `Properties`, etc.) and plugin admin pages (`WooCommerce`, `Contact Form 7`, `Redirection`, `ACF`, etc.) rendered inside isolated SliceVM sandboxes.
- **Content Views:** Switch between list view and **Kanban status board** (`Draft`, `Pending`, `Published`) for posts, pages, and CPTs.
- **Dark Mode & Responsive Layout:** Persistent theme preference with zero page reloads.

---

## 2. Interactive Gutenberg Block Editor & Visual FSE Site Editor

### Editing Posts & Pages
Open any post or page in `/wp-admin/` to use the built-in visual block canvas:
- Add, reorder, duplicate, and edit blocks (`Paragraph`, `Heading`, `Quote`, `List`, `Image`, `Button`, `Shortcode`, `Code`, `Divider`, `Block HTML`).
- Edit **ACF / custom post meta fields** inline alongside block content.
- Toggle raw Gutenberg HTML (`<!-- wp:... -->`) anytime for precision edits.

### Visual Full Site Editing (`Appearance → Site Editor`)
When running an FSE Block Theme (such as **Ollie** or **South WP**):
- Browse and edit `templates/*.html`, `parts/*.html`, and `theme.json` Global Styles (`wp_global_styles`).
- Save customizations cleanly to `wp_template` / `wp_global_styles` database overrides without mutating theme files on disk.
- Preview changes live inside the split-pane responsive preview (`Desktop`, `Tablet`, `Mobile`).

---

## 3. Managing Plugins & Zero-Trust OCap Policies (`Plugins`)

Every active plugin runs in its own isolated SliceVM MicroVM (`.cas` archive + optional SHA-256-verified `lazy_mods.bin`). In **Admin → Plugins**, you can:
- Inspect live warm sandbox telemetry: boot time, last call latency (`µs`), fuel consumed, registered shortcodes, exported functions, and REST namespaces.
- **Inspect Generated TypeScript (`</> TS`):** View the exact ES2022/TypeScript code transpiled from any plugin's PHP files.
- **Edit OCap Policies (`OCap`):** Tighten or grant per-plugin capabilities without touching code:
  - **Fuel Limit** (CPU execution cap per request)
  - **Memory Cap** (MB ceiling per MicroVM)
  - **Outbound Network Allowlist (`allow_net`)** — deny-all by default; SSRF to private/loopback IPs is always blocked by Go Core
  - **DB Write Gate (`allow_db_write`)** — lock read-only plugins from mutating SQL tables
  - **Mail Gate (`allow_mail`)** — prevent unauthorized `wp_mail()` spam
- **Zero-Downtime `.zip` Upload:** Upload any standard WordPress `.zip` plugin directly in the UI. GoPress extracts, transpiles, packs its `.cas`, warms the new MicroVM, and atomically swaps it into live traffic.

---

## 4. Built-In 4-Mode AI Agent & Native MCP

Click **Import AI**, **Editor AI**, **Admin AI**, or **Dev AI** in the top bar (see [docs/AGENT_HARNESS.md](AGENT_HARNESS.md) for the complete architecture):
- **Import AI:** Inventory a remote WordPress site over SFTP/DB and run a compatibility pre-flight.
- **Editor AI:** Draft or refactor posts/blocks/ACF fields with **Accept/Reject diff cards**.
- **Admin AI:** Diagnose performance/errors and propose option or plugin toggles behind **Human-in-the-Loop (HITL)** approval.
- **Dev AI:** Full coding harness with repo map, progressive GoPress engineering skills, jailed file tools, and automated `verify_transpile_and_pack` + `verify_http_route` verification loops.
- **External AI IDEs (MCP):** Point Claude Code, Cursor, Codex CLI, or Antigravity at `POST http://localhost:8080/wp-json/gopress/v1/mcp` using a WordPress Application Password or Bearer token.

---

## 5. Caching & Live Execution X-Ray (`/_gopress/`)

Open `http://localhost:8080/_gopress/` to inspect:
- **Request Waterfall:** Exact Go Core + SliceVM hook timings and every SQL query per request.
- **Cache Controls:** L1 in-process RAM + L2 Valkey/Redis/Dragonfly hit rates and instant purge.
- **Transpiler Report:** Per-module clean PHP parse ratio and bundle sizes.

---

[← Getting Started](getting-started.md) · [Docs Home](README.md) · [Next: Migrating WordPress →](migrating-wordpress.md)
