# GoPress

### **WordPress Reimagined in Go + Zero-Trust SliceVM MicroVMs**

**Keep your entire WordPress ecosystem — themes, Gutenberg blocks, ACF, Contact Form 7, Redirection, The SEO Framework, and even full 3,660-file WooCommerce — while leaving PHP-FPM bottlenecks, plugin RCEs, and legacy admin UX behind.**

GoPress replaces WordPress's single-process Zend PHP runtime with a **high-concurrency Go 1.26 Core** paired with a **zero-cherry-picking PHP → TypeScript → SliceVM (`.cas`) transpiler** that runs every plugin and theme inside its own **least-privilege, capability-sandboxed MicroVM**.

---

## Why GoPress Beats Legacy WordPress

| Pillar | Legacy PHP WordPress | **GoPress (Go Core + SliceVM MicroVMs)** |
| :--- | :--- | :--- |
| **Throughput & Latency** | `4–12 RPS` (`220–600 ms` P50 under load) | **`6,000–10,000+ RPS`** (`~0.5 ms` P50) — Go Core + L1 RAM/Valkey Edge Cache + Single-Flight + Batched/Parallel Hooks |
| **Plugin Security Model** | Shared root PHP process — 1 vulnerable plugin owns your entire server & DB | **Per-Plugin OCap MicroVMs** — independent CPU fuel limits, RAM cages, deny-all network allowlists, DB-write & mail capability gates |
| **Deserialization & SQL** | PHP Object Injection (POP chains) & raw SQL concatenation risk | **Passive Safe `unserialize()`** (zero gadget execution), **100% Parameterized `$wpdb`**, **SSRF Private-IP Guard**, **Egress Secret DLP**, **XML-RPC Disabled** |
| **AI & Agentic Operations** | Bolted-on third-party plugins with brittle hooks | **Native 4-Mode AI Agent Harness & MCP Server** (Importer, Editor, Admin, **Dev AI Coding Harness**) with multi-turn session compaction, progressive skills, jailed ACI coding tools, transpile/HTTP verify loop, HITL diff cards, and **`POST /wp-json/gopress/v1/mcp`** |
| **Admin Experience** | 2005-era PHP form reloads | **Embedded React 19 Admin SPA** (`Cmd+K` Command Palette, **Interactive Gutenberg Block Editor**, **Visual FSE Site Editor** with live preview, WP-canonical plugin menus, Posts Kanban, Dark Mode, Live X-Ray Waterfall) |
| **Operations & Caching** | External Nginx/Varnish/Memcached glue | **Built-in Valkey / Redis / Dragonfly / KeyDB RESP2 + Go LRU Object Cache**, L1/L2 Full-Page Edge Cache, Native Go WP-Cron, **Zero-Downtime `.zip` Plugin Hot-Swap** |

---

## Live Benchmarks & Safety Scorecard

<!-- GOPRESS-BENCH:START -->
> **Measured Live Benchmarks** (auto-updated `2026-12-12` via `gopress-bench --update-docs` with **7 active plugins including WooCommerce 11.3.1** on shared MariaDB 11.4 — see full [docs/BENCHMARK_REPORT.md](docs/BENCHMARK_REPORT.md)). Built-in L1 RAM + Valkey edge cache vs stock PHP 8.4 WordPress, plus pure uncached dynamic execution below:

| Route (`c=8, n=100` Built-In Edge Cache) | GoPress (`:8080`) | PHP 8.4 WordPress (`:8081`) | Speedup |
| :--- | :---: | :---: | :---: |
| **`/`** (Homepage (Full Stack)) | **9019 RPS** (`p50 0.53 ms`) | 5.0 RPS (`p50 547 ms`) | **1807× faster** |
| **`/about/`** (About Page (ACF + TSF SEO)) | **9985 RPS** (`p50 0.53 ms`) | 4.8 RPS (`p50 596 ms`) | **2063× faster** |
| **`/contact/`** (Contact Page (CF7 Shortcode)) | **5611 RPS** (`p50 0.54 ms`) | 5.4 RPS (`p50 340 ms`) | **1033× faster** |
| **`/shop/`** (WooCommerce Shop Catalog) | **9418 RPS** (`p50 0.57 ms`) | 5.4 RPS (`p50 500 ms`) | **1757× faster** |
| **`/wp-json/wp/v2/posts`** (WP Core REST API (/posts)) | **7824 RPS** (`p50 1.04 ms`) | 6.9 RPS (`p50 337 ms`) | **1132× faster** |
| **`/wp-json/wc/store/v1/products`** (WooCommerce Store API (/products)) | **9591 RPS** (`p50 0.53 ms`) | 10.4 RPS (`p50 254 ms`) | **923× faster** |

| Pure Uncached Dynamic Route (`nocache=1`) | GoPress P50 | PHP 8.4 WordPress P50 | Dynamic Latency |
| :--- | :---: | :---: | :---: |
| **`/`** (Homepage (Uncached SSR)) | **685.3 ms** | 2351.1 ms | **3.43× faster** |
| **`/shop/`** (WooCommerce Shop (Uncached SSR)) | **1347.3 ms** | 2309.2 ms | **1.71× faster** |
| **`/wp-json/wc/store/v1/cart`** (WC Store API Cart (Uncached)) | **743.1 ms** | 356.5 ms | 0.48× (`2.1×` slower) |

- **Memory & Bundle Footprint:** Go Core **`34.4 MB RSS`**, SliceVM Warm Pool (`8` isolated sandboxes) **`555.1 MB RSS`** (**`589.5 MB`** total stack, **`49.1 MB`** `.cas` bundles with SHA-256 on-demand lazy cold modules).
- **Security & Safety Audit:** **9 / 9 PASS** — Per-plugin OCap MicroVMs, Zero POP-Chain `unserialize`, Parameterized SQL, SSRF Guard, Egress DLP, and XML-RPC disabled.
- **Real-World PHP Transpilation:** **4665 / 4667 clean PHP files (99.96%)** including unmodified **WooCommerce 11.3.1** (3,660 files), **ACF**, **Contact Form 7**, **Redirection**, **The SEO Framework**, and **Akismet**.
<!-- GOPRESS-BENCH:END -->

> Re-run the full performance, memory, and live zero-trust safety audit anytime with `.\bin\gopress-bench.exe --update-docs` (auto-updates [docs/BENCHMARK_REPORT.md](docs/BENCHMARK_REPORT.md), [docs/benchmarks/latest.json](docs/benchmarks/latest.json), and this README).

---

## Built-In Zero-Trust Security (Not an Afterthought)

Traditional WordPress security relies on WAFs and hope because every plugin executes inside the same unsandboxed PHP process with full filesystem, shell, network, and database access. GoPress fixes the architecture itself:

- **Per-Module OCap MicroVM Cages:** Every plugin and theme compiles into its own standalone Zero-Stat BLAKE3 `.cas` archive (`bundles/{plugins,themes}/<slug>/*.cas`) with an explicit `manifest.json` capability policy (`--fuel`, `--memory`, `--allow-net`, `allow_db_write`, `allow_mail`) and SES lockdown.
- **Zero Filesystem / Shell Escape:** Sandboxed plugins have **zero host filesystem or `exec()` access** — they communicate strictly over authenticated loopback Host RPC (`Slice.fetchSync`).
- **Immune to PHP Object Injection (POP Chains):** Native Go passive `phpser` + safe `unserialize()` with depth and payload DoS guards never instantiate arbitrary PHP gadget classes.
- **Defense-in-Depth Go Core:** Strict parameterized `$wpdb->prepare`, constant-time auth & nonce checks, `phpass` + WP 6.8+ `bcrypt`, canonical `SafeJoin` path jailing, SSRF private-network blocking on `wp_remote_*`, static `.php` download blocking, disabled `xmlrpc.php`, and automatic **Egress Secret DLP** (`--audit-egress` + response redaction).

---

## First-Class AI & Modern Coding Agent Harness (Native MCP)

GoPress is built from day one to be **AI-native and safe for autonomous coding and operations agents** — see [docs/AGENT_HARNESS.md](docs/AGENT_HARNESS.md):

- **Built-In 4-Mode AI Agent Harness (`internal/agent/`):** Provider-agnostic (`OpenAI`, `Anthropic` via OpenRouter, `Ollama`, `Groq`, or any OpenAI-compatible `/chat/completions` API) directly inside `/wp-admin/`:
  1. **Importer Mode (`Import AI`):** Connect via credential-vaulted SFTP/FTP/DB to inventory an existing WordPress site, stage plugins/themes, and run an automated compatibility X-Ray.
  2. **Editor Mode (`Editor AI`):** Read/search posts, Gutenberg blocks, and ACF custom fields, and propose structured edits as clean **Accept/Reject diff cards**.
  3. **Admin Mode (`Admin AI`):** Inspect live health, SliceVM isolate telemetry, and transpiler diagnostics, and propose plugin toggles or option updates behind **Human-in-the-Loop (HITL) approval gates** with a full redacted audit trail.
  4. **Site Developer Harness (`Dev AI`):** Stateful multi-turn sessions with automatic context compaction, `PreToolUse`/`PostToolUse` hooks, `DoomLoopDetector`, workspace repo map, progressive-disclosure engineering skills (`gopress-plugin-authoring`, `gopress-fse-theming`, `gopress-woocommerce-ext`, `gopress-debugging`), jailed ACI coding tools (`fs_read_file`, `fs_grep`, `fs_edit_file`, `fs_write_file`), and closed-loop verification (`verify_transpile_and_pack` + `verify_http_route`).
- **Native MCP JSON-RPC 2.0 Server (`POST /wp-json/gopress/v1/mcp`):** Connect external frontier coding harnesses (**Claude Code**, **Codex CLI**, **Cursor**, **Windsurf**, **Antigravity**) directly to any live GoPress site to inspect architecture, read engineering skills, edit plugins/themes behind HITL approval, transpile `.cas` bundles, and verify live routes.

---

## Real-World WordPress & WooCommerce Compatibility (Zero Cherry-Picking)

Every PHP language feature, SPL interface, Reflection API, and WordPress Core hook in GoPress is implemented **generically** — zero plugin-specific shortcuts:

- **Full Unmodified WooCommerce 11.3.1 (3,660 PHP files):**
  - Cleanly transpiles `3,660 / 3,660` PHP files (`0` parse errors, `0` unsupported AST nodes) into a **`6.1 MB` `.cas` sandbox** with a SHA-256-verified on-demand lazy cold module archive (boots in `~4.5s`, ~`188 MB` isolated RSS).
  - Runs `WC_Install::create_tables()` (`36` custom MariaDB tables via Go `dbDelta()`), **HPOS** (`wp_wc_orders`, `wp_wc_order_addresses`, `wp_wc_order_operational_data`), `[products]` storefront catalog, Store API (`/wp-json/wc/store/v1/products`, `/cart`, `/checkout`), `wc-ajax` cart sessions + multi-`Set-Cookie`, COD `process_payment()` → `wc-processing`, rendered transactional emails (`extract()` + `include` templates) delivered live via SMTP/Mailpit, WP-Admin notices, and WP-Cron / Action Scheduler!
- **Verified Complex Plugin Suite (Differential Parity vs PHP 8.4 WordPress 7.1.5):**
  - **WooCommerce 11.3.1** (E-Commerce / DI Container / Reflection / HPOS / Store API)
  - **Advanced Custom Fields (ACF 6.8+)** (293 PHP files, custom fields & shortcodes)
  - **The SEO Framework** (276 PHP files, PHP 8 namespaces, coroutine generators, OG/Canonical/JSON-LD)
  - **Redirection** (188 PHP files, custom DB tables, regex 301/302 redirects, REST API)
  - **Contact Form 7** (171 PHP files, forms, shortcodes, REST API)
  - **Akismet** & **Hello Dolly** + **Twenty Twenty-One** Child & FSE Block Themes (with GNU gettext `.mo`/`.l10n.php` i18n)

---

## Advanced Platform Features Beyond Standard WordPress

- **Two-Tier Edge & Object Caching Out of the Box:** Sub-millisecond in-process Go L1 RAM cache + pluggable **Valkey / Redis / Dragonfly / KeyDB RESP2** L2 cache with **single-flight stampede protection** and automatic WordPress/WooCommerce cache invalidation & dynamic session bypass.
- **Live Execution X-Ray & Side-by-Side Oracle Inspector (`/_gopress/`):** Real-time request waterfall showing every Go and SliceVM hook timing, SQL query trace, transpiler compatibility report, and live GoPress vs. PHP WordPress benchmark UI.
- **Zero-Downtime Plugin Hot-Swap:** Upload a standard WordPress `.zip` plugin in `/wp-admin/` — GoPress transpiles, packs its isolated `.cas`, pre-warms the MicroVM, and atomically swaps it into live traffic with zero downtime.
- **Real-World Migration Proof (`gopress-migrate` + `tests/migration_e2e/`):** Verified end-to-end migration of public GitHub Real Estate WordPress sites (**Colorlib `south-wp` FSE Block Theme + `south-listings`** + **WPCasa `wpcasa` v1.4.3**): `718` files extracted, PHP-serialization-safe URL rewrite, `229 / 229` PHP files cleanly transpiled & warm-booted, CPTs & shortcodes live over HTTP 200.
- **Interactive Gutenberg Block Editor & Visual FSE Site Editor:** Visual block canvas (`Paragraph`, `Heading`, `Quote`, `List`, `Image`, `Button`, `Shortcode`, `Code`, `Divider`, `Block HTML`) + split-pane Full Site Editing (`templates/*.html`, `parts/*.html`, `theme.json` / `wp_global_styles`) with live server-rendered responsive preview inside `/wp-admin/`.

---

## Quick Start

### Option A: One-Command Docker Compose Quickstart

```bash
docker compose up -d --build
# Open http://localhost:8080/wp-admin/ (Visual FSE + 4-Mode AI Agent)
# Open http://localhost:8080/_gopress/ (Live X-Ray Waterfall & Telemetry)
# Open http://localhost:8025/          (Mailpit Email Inbox)
```

### Option B: Local Dev Stack with PHP 8.4 WordPress Oracle

```powershell
# 1. Fetch WordPress core + themes + plugins
powershell -ExecutionPolicy Bypass -File .\scripts\fetch-reference.ps1

# 2. Boot MariaDB + Valkey + Mailpit + Official PHP 8.4 WordPress Oracle (:8081)
docker compose -f env\docker-compose.yml up -d db valkey mailpit wp-php
docker compose -f env\docker-compose.yml --profile seed run --rm wp-seed

# 3. Transpile themes + plugins (including WooCommerce) into chunked per-module .cas sandboxes
go build -o .\bin\gopress-transpile.exe ./cmd/gopress-transpile
$env:RUST_MIN_STACK='16777216'; .\bin\gopress-transpile.exe

# 4. Build the embedded React 19 Admin SPA + run GoPress (:8080)
cd web/admin; npm ci; npm run build; cd ../..
go build -o .\bin\gopress.exe ./cmd/gopress
$env:GOPRESS_DB_DRIVER='mysql'
$env:GOPRESS_DB_DSN='wordpress:wordpress_dev_pass@tcp(127.0.0.1:3307)/wordpress?parseTime=false'
$env:GOPRESS_CACHE_URL='valkey://127.0.0.1:6379/0'
$env:GOPRESS_PAGE_CACHE_TTL='60'
.\bin\gopress.exe

# 5. Open:
#    - Live Site + WooCommerce Shop:        http://localhost:8080/  &  http://localhost:8080/shop/
#    - 2026 Admin UI, FSE & 4-Mode AI:      http://localhost:8080/wp-admin/ (admin / gopress_admin_pass)
#    - MCP JSON-RPC 2.0 Server:             POST http://localhost:8080/wp-json/gopress/v1/mcp
#    - Parity Showcase & X-Ray:             http://localhost:8080/_gopress/
```

---

## Running the Benchmark, Memory & Safety Harness

```powershell
# Build the standalone benchmark & safety CLI
go build -o .\bin\gopress-bench.exe ./cmd/gopress-bench

# Run full GoPress vs. PHP WordPress benchmark + memory + 9-check zero-trust safety audit
# and auto-update docs/BENCHMARK_REPORT.md, docs/benchmarks/latest.json, and README.md:
.\bin\gopress-bench.exe --update-docs
```

## Full Website Templates & Side-by-Side Comparison (`gopress-site`)

Boot real multi-plugin GitHub WordPress websites (auto-cloned, migrated via `gopress-migrate`, transpiled into isolated `.cas` sandboxes) alongside a live **Stock PHP 8.4 WordPress Docker Oracle** in one command:

| Template ID | Public GitHub Stack | PHP Files | GoPress / Oracle Ports |
| :--- | :--- | :---: | :---: |
| `realestate` | `south-wp` FSE + `south-listings` + `wpcasa` | `229` | `:8095` / `:8096` |
| `community` | `OllieWP/ollie` FSE + `bbpress/bbPress` + `buddypress/BuddyPress-build` | `1,047` | `:8097` / `:8098` |

```powershell
# Build the site-template dev & comparison CLI
go build -o .\bin\gopress-site.exe ./cmd/gopress-site

# List available templates
.\bin\gopress-site.exe list

# Fetch, migrate, transpile, and boot GoPress + Stock PHP 8.4 WordPress Oracle side-by-side
.\bin\gopress-site.exe up community --oracle

# Run automated side-by-side HTTP, latency, stylesheet & content parity checks
.\bin\gopress-site.exe compare community

# Stop the PHP 8.4 WordPress Oracle container when finished
.\bin\gopress-site.exe down community
```

## Running Tests & Production Docker Build

```powershell
# All Go Core, Security, Transpiler & SliceVM Unit/Integration Suites
go vet ./...
go test -count=1 ./internal/... ./transpiler/... ./cmd/gopress-bench/...

# Automated Differential Parity + Full WooCommerce Empirical Suite (requires live :8080 + :8081)
$env:GOPRESS_WC_EMPIRICAL='1'; go test -v -count=1 -timeout 240s ./tests/parity/...

# Production Docker Deployment
docker build -t gopress:latest .
docker compose -f env/docker-compose.prod.yml up -d
```

See [MASTER_PLAN.md](MASTER_PLAN.md) for architecture details, [docs/AGENT_HARNESS.md](docs/AGENT_HARNESS.md) for the 4-Mode AI Coding Harness & MCP server, [docs/RELEASE_NOTES_v1.0.0-rc1.md](docs/RELEASE_NOTES_v1.0.0-rc1.md) for `v1.0.0-rc1` highlights, [PROGRESS.md](PROGRESS.md) for engineering logs, and [docs/BENCHMARK_REPORT.md](docs/BENCHMARK_REPORT.md) for the complete auto-generated benchmark & safety report.
