# GoPress

**WordPress reimagined in Go + Zero-Trust SliceVM MicroVMs.**

Keep the WordPress ecosystem you already rely on — FSE block themes, Gutenberg blocks, Elementor, WooCommerce, Stripe Payment Gateway, BuddyPress, bbPress, ACF, Contact Form 7, Redirection, The SEO Framework — while replacing PHP-FPM bottlenecks, shared-process plugin RCEs, and legacy admin reloads with a single Go binary, per-plugin capability sandboxes, a React 19 Admin SPA, and native AI/MCP tooling.

> **New here?** Jump straight into the **[GoPress Documentation Hub (`docs/`)](docs/README.md)** or boot a real 6,216-file Elementor + WooCommerce + Stripe WordPress site in 30 seconds below.

---

## What Makes GoPress Different

| Pillar | Legacy PHP WordPress | **GoPress (Go Core + SliceVM)** |
| :--- | :--- | :--- |
| **Speed** | `5–10 RPS` (`250–600 ms` P50) | **`5,600–10,000+ RPS`** (`~0.5 ms` P50) with built-in L1 RAM + Valkey/Redis edge cache & single-flight |
| **Zero-Trust Security** | 1 vulnerable plugin owns the entire PHP process, filesystem & DB | **Per-plugin OCap `.cas` MicroVMs** (CPU fuel, RAM cap, deny-all network allowlists, DB-write & mail gates), safe `unserialize`, parameterized `$wpdb`, SSRF guard, secret DLP |
| **Full Ecosystem + Native Paths** | PHP only | Run unmodified **WordPress PHP plugins/themes** (transpiled to `.cas`) **OR** write **GoPress-native FSE themes** (zero PHP) & **native Go / TypeScript plugins** |
| **Modern UX & AI** | 2005-era PHP form reloads | **Embedded React 19 Admin SPA** (`Cmd+K`, Gutenberg & Visual FSE Site Editor, OCap Policy Editor, X-Ray Waterfall) + **4-Mode AI Agent** & **Native MCP Server** |

---

## Live Benchmarks & Safety Scorecard

<!-- GOPRESS-BENCH:START -->
> **Measured Live Benchmarks** (auto-updated `2026-12-17` via `gopress-bench --update-docs` with **7 active plugins including WooCommerce 11.3.1** on shared MariaDB 11.4 — see full [docs/BENCHMARK_REPORT.md](docs/BENCHMARK_REPORT.md)). Built-in L1 RAM + Valkey edge cache vs stock PHP 8.4 WordPress, plus pure uncached dynamic execution below:

| Route (`c=8, n=100` Built-In Edge Cache) | GoPress (`:8080`) | PHP 8.4 WordPress (`:8081`) | Speedup |
| :--- | :---: | :---: | :---: |
| **`/`** (Homepage (Full Stack)) | **8149 RPS** (`p50 0.56 ms`) | 5.0 RPS (`p50 607 ms`) | **1630× faster** |
| **`/about/`** (About Page (ACF + TSF SEO)) | **10042 RPS** (`p50 0.53 ms`) | 4.6 RPS (`p50 540 ms`) | **2178× faster** |
| **`/contact/`** (Contact Page (CF7 Shortcode)) | **5957 RPS** (`p50 0.54 ms`) | 5.5 RPS (`p50 370 ms`) | **1093× faster** |
| **`/shop/`** (WooCommerce Shop Catalog) | **9562 RPS** (`p50 0.55 ms`) | 5.0 RPS (`p50 554 ms`) | **1912× faster** |
| **`/wp-json/wp/v2/posts`** (WP Core REST API (/posts)) | **9285 RPS** (`p50 0.57 ms`) | 6.5 RPS (`p50 441 ms`) | **1424× faster** |
| **`/wp-json/wc/store/v1/products`** (WooCommerce Store API (/products)) | **9527 RPS** (`p50 0.53 ms`) | 10.6 RPS (`p50 261 ms`) | **897× faster** |

| Pure Uncached Dynamic Route (`nocache=1`) | GoPress P50 | PHP 8.4 WordPress P50 | Dynamic Latency |
| :--- | :---: | :---: | :---: |
| **`/`** (Homepage (Uncached SSR)) | **213.5 ms** | 2018.5 ms | **9.46× faster** |
| **`/shop/`** (WooCommerce Shop (Uncached SSR)) | **478.4 ms** | 2285.0 ms | **4.78× faster** |
| **`/wp-json/wc/store/v1/cart`** (WC Store API Cart (Uncached)) | **67.9 ms** | 390.0 ms | **5.74× faster** |

- **Memory & Bundle Footprint:** Go Core **`84.4 MB RSS`**, SliceVM Warm Pool (`11` isolated sandboxes) **`1877.8 MB RSS`** (**`1962.2 MB`** total stack, **`3.21 MB`** shared `gopress-runtime.cas` bundle deduplicated across all sandboxes + SHA-256 on-demand lazy cold modules).
- **Security & Safety Audit:** **9 / 9 PASS** — Per-plugin OCap MicroVMs, Zero POP-Chain `unserialize`, Parameterized SQL, SSRF Guard, Egress DLP, and XML-RPC disabled.
- **Real-World PHP Transpilation:** **4665 / 4667 clean PHP files (99.96%)** including unmodified **WooCommerce 11.3.1** (3,660 files), **ACF**, **Contact Form 7**, **Redirection**, **The SEO Framework**, and **Akismet**.
<!-- GOPRESS-BENCH:END -->

> Re-run the benchmark & safety audit anytime with `.\bin\gopress-bench.exe --update-docs`.

---

## Quick Start

### Option 1: Docker Compose (Turnkey Stack)

```bash
docker compose up -d --build
# Site:         http://localhost:8080/
# Admin SPA:    http://localhost:8080/wp-admin/  (admin / gopress_admin_pass)
# X-Ray UI:     http://localhost:8080/_gopress/
# Mailpit:      http://localhost:8025/

# Teardown when done:
docker compose down -v
```

### Option 2: Build From Source

```powershell
# Build GoPress + site-template CLI (see go.mod for required Go toolchain)
go build -o .\bin\gopress.exe ./cmd/gopress
go build -o .\bin\gopress-site.exe ./cmd/gopress-site
```

See **[docs/getting-started.md](docs/getting-started.md)** for full SQLite, MariaDB, Valkey/Redis, and Admin SPA build instructions, or **[CHANGELOG.md](CHANGELOG.md)** & **[docs/releasing.md](docs/releasing.md)** for versioned releases.

---

## Try Real Migrated GitHub WordPress Sites (Boot, Compare & Teardown)

GoPress ships with **`gopress-site`**, a one-command dev & parity harness that clones real public GitHub WordPress stacks, migrates them via `gopress-migrate`, transpiles them into isolated `.cas` sandboxes, and optionally boots a matching **Stock PHP 8.4 WordPress Docker Oracle** side-by-side:

| Template | Public GitHub Stack | PHP Files | GoPress / PHP Oracle |
| :--- | :--- | :---: | :---: |
| **`realestate`** | Colorlib `south-wp` FSE + `south-listings` + `wpcasa` | `229` | `:8095` / `:8096` |
| **`community`** | `OllieWP/ollie` FSE + `bbpress/bbPress` + `buddypress/BuddyPress-build` | `1,047` | `:8097` / `:8098` |
| **`commerce`** | `elementor/hello-theme` + `elementor/elementor` + WooCommerce 11 + `woocommerce-gateway-stripe` | `6,216` | `:8099` / `:8100` |

### Boot & Compare Side-by-Side

```powershell
# 1. List available site templates
.\bin\gopress-site.exe list

# 2. Boot GoPress only (zero Docker required, uses SQLite under .cache/sites/<id>/)
.\bin\gopress-site.exe up commerce

# 3. OR boot GoPress + Stock PHP 8.4 WordPress Oracle side-by-side (requires Docker)
docker compose -f env\docker-compose.yml up -d db valkey mailpit
.\bin\gopress-site.exe up commerce --oracle     # GoPress :8099  vs  PHP 8.4 WP :8100
# (or: .\bin\gopress-site.exe up community --oracle   ->  :8097  vs  :8098)
# (or: .\bin\gopress-site.exe up realestate --oracle  ->  :8095  vs  :8096)

# 4. In a second terminal, run the automated side-by-side HTTP / latency / CSS / parity check
.\bin\gopress-site.exe compare commerce
```

### Clean Teardown (Free Ports, Containers & Cache)

```powershell
# 1. Press Ctrl+C in the `gopress-site up` terminal to stop the GoPress server

# 2. Stop & remove the Stock PHP 8.4 WordPress Oracle Docker container(s)
.\bin\gopress-site.exe down commerce
.\bin\gopress-site.exe down community
.\bin\gopress-site.exe down realestate

# 3. (Optional) Stop shared MariaDB / Valkey / Mailpit containers
docker compose -f env\docker-compose.yml down

# 4. (Optional) Remove cached GitHub clones, SQLite DBs & .cas bundles
Remove-Item -Recurse -Force .\.cache\sites
```

### Run the Automated E2E Migration Tests

```powershell
.\bin\gopress-site.exe stage community
go test -v -count=1 ./tests/migration_e2e/...
```

---

## Documentation

| Guide | Topics Covered |
| :--- | :--- |
| **[Docs Hub](docs/README.md)** | Complete sitemap of all GoPress guides and reports |
| **[Getting Started](docs/getting-started.md)** | Docker, SQLite, MariaDB, Valkey/Redis & environment variables |
| **[Using GoPress](docs/using-gopress.md)** | React 19 Admin SPA, Gutenberg & Visual FSE Editor, OCap Policy Editor, X-Ray |
| **[Migrating WordPress](docs/migrating-wordpress.md)** | `gopress-migrate`, `gopress-transpile`, `.cas` + `lazy_mods.bin`, `.zip` hot-swap |
| **[Writing Native Themes](docs/native-themes.md)** | Zero-PHP FSE Block Themes (`theme.json` v3, block style variations, patterns, bindings) |
| **[Writing Native Plugins](docs/native-plugins.md)** | Native TypeScript SliceVM `.cas` plugins & Native Go Core extensions |
| **[Site Templates & Oracle](docs/site-templates.md)** | `gopress-site` workflow, adding custom templates, and clean teardown |
| **[AI Agent Harness & MCP](docs/AGENT_HARNESS.md)** | 4-Mode AI Agent (`Import`/`Editor`/`Admin`/`Dev`) & `POST /wp-json/gopress/v1/mcp` |
| **[Benchmark & Safety Report](docs/BENCHMARK_REPORT.md)** | Full latency percentiles, memory footprint, and 9/9 security audit |

---

## Running Core Tests

```powershell
go vet ./...
go test -count=1 ./internal/... ./transpiler/... ./cmd/gopress-bench/...
```
