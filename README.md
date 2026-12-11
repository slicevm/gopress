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
| **AI & Agentic Operations** | Bolted-on third-party plugins with brittle hooks | **Native 3-Mode AI Copilot** (OpenAI / OpenRouter / Ollama / Groq) with **HITL Approval Gating**, Credential-Vaulted Migration, Gutenberg+ACF Drafting, and **SliceVM MCP** |
| **Admin Experience** | 2005-era PHP form reloads | **Embedded React 19 Admin SPA** (`Cmd+K` Command Palette, Posts Kanban, Slide-Over Block+ACF Editor, Dark Mode, Live X-Ray Waterfall, Saved TS Inspector) |
| **Operations & Caching** | External Nginx/Varnish/Memcached glue | **Built-in Valkey / Redis / Dragonfly / KeyDB RESP2 + Go LRU Object Cache**, L1/L2 Full-Page Edge Cache, Native Go WP-Cron, **Zero-Downtime `.zip` Plugin Hot-Swap** |

---

## Live Benchmarks & Safety Scorecard

<!-- GOPRESS-BENCH:START -->
> **Measured Live Benchmarks** (auto-updated `2026-12-11` via `gopress-bench --update-docs` with **7 active plugins including WooCommerce 11.3.1** on shared MariaDB 11.4 — see full [docs/BENCHMARK_REPORT.md](docs/BENCHMARK_REPORT.md)). Built-in L1 RAM + Valkey edge cache vs stock PHP 8.4 WordPress, plus pure uncached dynamic execution below:

| Route (`c=8, n=100` Built-In Edge Cache) | GoPress (`:8080`) | PHP 8.4 WordPress (`:8081`) | Speedup |
| :--- | :---: | :---: | :---: |
| **`/`** (Homepage (Full Stack)) | **8675 RPS** (`p50 0.56 ms`) | 4.9 RPS (`p50 426 ms`) | **1756× faster** |
| **`/about/`** (About Page (ACF + TSF SEO)) | **10015 RPS** (`p50 0.53 ms`) | 4.4 RPS (`p50 621 ms`) | **2261× faster** |
| **`/contact/`** (Contact Page (CF7 Shortcode)) | **6338 RPS** (`p50 0.58 ms`) | 4.7 RPS (`p50 522 ms`) | **1354× faster** |
| **`/shop/`** (WooCommerce Shop Catalog) | **10024 RPS** (`p50 0.53 ms`) | 6.7 RPS (`p50 328 ms`) | **1501× faster** |
| **`/wp-json/wp/v2/posts`** (WP Core REST API (/posts)) | **9993 RPS** (`p50 0.53 ms`) | 6.8 RPS (`p50 318 ms`) | **1465× faster** |
| **`/wp-json/wc/store/v1/products`** (WooCommerce Store API (/products)) | **10074 RPS** (`p50 0.53 ms`) | 10.9 RPS (`p50 188 ms`) | **923× faster** |

| Pure Uncached Dynamic Route (`nocache=1`) | GoPress P50 | PHP 8.4 WordPress P50 | Dynamic Latency |
| :--- | :---: | :---: | :---: |
| **`/`** (Homepage (Uncached SSR)) | **683.3 ms** | 2296.1 ms | **3.36× faster** |
| **`/shop/`** (WooCommerce Shop (Uncached SSR)) | **1130.0 ms** | 655.6 ms | 0.58× (`1.7×` slower) |
| **`/wp-json/wc/store/v1/cart`** (WC Store API Cart (Uncached)) | **554.9 ms** | 347.9 ms | 0.63× (`1.6×` slower) |

- **Memory & Bundle Footprint:** Go Core **`33.9 MB RSS`**, SliceVM Warm Pool (`8` isolated sandboxes) **`544.2 MB RSS`** (**`578.1 MB`** total stack, **`48.1 MB`** `.cas` bundles with SHA-256 on-demand lazy cold modules).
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

## First-Class AI & Agentic Integration

GoPress is built from day one to be **AI-native and safe for autonomous agents**:

- **Built-In 3-Mode AI Copilot (`internal/agent/`):** Provider-agnostic (`OpenAI`, `OpenRouter`, `Ollama`, `Groq`, or any OpenAI-compatible `/chat/completions` API) directly inside `/wp-admin/`:
  1. **Importer Mode:** Connect via credential-vaulted SFTP/FTP/DB to inventory an existing WordPress site, stage plugins/themes, and run an automated compatibility X-Ray.
  2. **Editor Mode:** Read/search posts, Gutenberg blocks, and ACF custom fields, and propose structured edits as clean **Accept/Reject diff cards**.
  3. **Admin Mode:** Inspect live health, SliceVM isolate telemetry, and transpiler diagnostics, and propose plugin toggles or option updates behind **Human-in-the-Loop (HITL) approval gates** with a full audit trail.
- **Machine-Readable Introspection & MCP Ready:** Structured JSON telemetry (`/_gopress/api/status`, `/_gopress/api/traces`, `/_gopress/api/report`), clean human-readable TypeScript output for every transpiled plugin (`bundles/*/ts/`), and native SliceVM MCP (`slice mcp`) support.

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
- **Native Go WP-Cron & Modern Storage:** Built-in background cron scheduler (`DOING_CRON=true` sandbox execution + custom plugin intervals), MariaDB 11.4 + embedded SQLite test mode, and single-binary deployment.

---

## Quick Start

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
#    - Live Site + WooCommerce Shop:    http://localhost:8080/  &  http://localhost:8080/shop/
#    - 2026 Admin UI & 3-Mode AI Agent: http://localhost:8080/wp-admin/ (admin / gopress_admin_pass)
#    - Parity Showcase & X-Ray:         http://localhost:8080/_gopress/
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

See [MASTER_PLAN.md](MASTER_PLAN.md) for architecture details, [PROGRESS.md](PROGRESS.md) for engineering logs, and [docs/BENCHMARK_REPORT.md](docs/BENCHMARK_REPORT.md) for the complete auto-generated benchmark & safety report.
