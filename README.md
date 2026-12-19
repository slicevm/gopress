<div align="center">

# GOPRESS

**WordPress Reimagined in Go + Zero-Trust SliceVM MicroVMs**

Run unmodified WordPress themes and plugins (Elementor, WooCommerce, Stripe, BuddyPress, bbPress, ACF, Contact Form 7, FSE Block Themes) at **`10,600+ RPS`** (`~0.53 ms` P50) inside isolated per-plugin Object-Capability (OCap) sandboxes — with an embedded React 19 Admin SPA and native AI/MCP tooling.

[![CI](https://github.com/slicevm/gopress/actions/workflows/ci.yml/badge.svg)](https://github.com/slicevm/gopress/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/slicevm/gopress?color=blue)](https://github.com/slicevm/gopress/releases)
[![Powered by SliceVM](https://img.shields.io/badge/sandbox-SliceVM%20OCap-blueviolet)](https://github.com/slicevm/slice)
[![License](https://img.shields.io/badge/license-Source--Available%20(Self--Host%20Free)-green)](./LICENSE)
[![Security](https://img.shields.io/badge/security-9%2F9%20Zero--Trust-brightgreen)](./SECURITY.md)
[![Docs](https://img.shields.io/badge/docs-index-informational)](./docs/README.md)
[![Sponsor](https://img.shields.io/badge/sponsor-GitHub%20Sponsors-ea4aaa?logo=githubsponsors)](https://github.com/sponsors/slicevm)

[Quickstart](#quickstart) | [GoPress vs. WordPress](#gopress-vs-legacy-php-wordpress) | [Zero-Trust Containment](#untrusted-plugins--contained) | [Benchmarks](#live-benchmarks--safety-scorecard) | [Example Sites](#try-real-migrated-github-wordpress-sites) | [Docs](#documentation) | [License](#license--commercial-cloud-hosting)

</div>

---

## Quickstart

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

### Option 2: Boot a Real 6,216-File Elementor + WooCommerce + Stripe Site Locally

```bash
# Zero Docker required (SQLite + Go Core + SliceVM sandboxes)
make example-up SITE=commerce

# Or boot GoPress side-by-side with Stock PHP 8.4 WordPress Oracle (Docker)
make example-oracle SITE=commerce
make example-compare SITE=commerce
make example-down
```

### Option 3: Build From Source

```bash
# Build GoPress Core + CLIs (see go.mod for required Go toolchain)
make build
```

See **[docs/getting-started.md](docs/getting-started.md)** for full SQLite, MariaDB, Valkey/Redis, and Admin SPA build instructions, or **[CHANGELOG.md](CHANGELOG.md)** & **[docs/releasing.md](docs/releasing.md)** for release history.

---

## GoPress vs. Legacy PHP WordPress

| Capability | Legacy PHP WordPress | **GoPress (Go Core + SliceVM)** |
| :--- | :--- | :--- |
| **Edge Throughput** | `5–11 RPS` (`280–560 ms` P50) | **`5,900–10,600+ RPS`** (`~0.53 ms` P50) with built-in L1 RAM + Valkey/Redis edge cache & single-flight |
| **Uncached Dynamic SSR** | `~650 ms` P50 (WooCommerce Shop / Home) | **`157–199 ms` P50** (`3.2×–4.1×` faster, with automatic cross-sandbox hook batching & deterministic MemoCache) |
| **Plugin Security Model** | 1 vulnerable plugin owns the entire PHP process, filesystem & DB | **Per-plugin OCap `.cas` MicroVMs** (CPU fuel, RAM cap, deny-all network allowlists, DB-write & mail gates) |
| **Ecosystem & Native Paths** | PHP only | Run unmodified **WordPress PHP plugins/themes** (transpiled to `.cas`) **OR** write **zero-PHP FSE themes** & **native Go / TypeScript plugins** |
| **PHP Extensions** | C extensions (`gd`, `zip`, `intl`, etc.) | **Native Go stdlib (`image/*`, `archive/zip`) + SliceVM Rust ICU (`Intl.*`)** — zero CGO, strict OCap VFS |
| **Admin UX & AI** | Legacy PHP page reloads | **Embedded React 19 Admin SPA** (`Cmd+K`, Gutenberg & Visual FSE Editor, OCap Policy Editor, X-Ray Waterfall) + **4-Mode AI Agent** & **RBAC MCP Server** |

> **Security boundary note:** Every PHP plugin and theme executes inside an isolated [SliceVM](https://github.com/slicevm/slice) MicroVM process with explicit Object-Capability allowlists, frozen JS primordials, deterministic CPU/RAM limits, resolved-IP SSRF protection, and Egress Secret DLP. See [`SECURITY.md`](./SECURITY.md) for our full 5-ring security architecture.

---

## Untrusted Plugins -> Contained

Every WordPress plugin starts with **zero ambient authority** — no outbound network, no unrestricted filesystem access, no `eval()`, and no POP-chain object injection:

| Threat / Plugin Behavior | What Happens in GoPress |
| :--- | :--- |
| `eval($payload)` backdoor | **Blocked at Transpilation & Runtime**: `Expr_Eval` is rejected by Zero-Trust OCap (flagged transparently in X-Ray) |
| `unserialize($untrusted)` POP chain | **Neutralized**: Safe non-instantiating PHP deserializer prevents gadget chains (`0` POP chains) |
| Infinite loop / ReDoS DoS | **CPU Fuel Cage**: Preempted deterministically by SliceVM `--fuel` budget |
| `file_get_contents('wp-config.php')` / Zip Slip | **VFS + SafeJoin Guard**: Reads/writes and `ZipArchive::extractTo()` are strictly jailed inside `wp-content/uploads/` with extension allowlists |
| `wp_remote_get('http://169.254.169.254/...')` | **OCap `allow_net` + SSRF Shield**: Denied by default (`allow_net: []`) and resolved-IP firewall blocks cloud metadata & private ranges |
| `$wpdb->query(...)` SQL injection | **Parameterized `$wpdb` + `allow_db_write` Gate**: Read-only plugins cannot write to DB; all queries use bound parameters |
| `xmlrpc.php` brute-force / DDoS | **Attack Surface Removed**: Disabled by default (`HTTP 404`) |

---

## Live Benchmarks & Safety Scorecard

<!-- GOPRESS-BENCH:START -->
> **Measured Live Benchmarks** (auto-updated `2026-12-18` via `gopress-bench --update-docs` with **7 active plugins including WooCommerce 11.3.1** on shared MariaDB 11.4 — see full [docs/BENCHMARK_REPORT.md](docs/BENCHMARK_REPORT.md)). Built-in L1 RAM + Valkey edge cache vs stock PHP 8.4 WordPress, plus pure uncached dynamic execution below:

| Route (`c=8, n=100` Built-In Edge Cache) | GoPress (`:8080`) | PHP 8.4 WordPress (`:8081`) | Speedup |
| :--- | :---: | :---: | :---: |
| **`/`** (Homepage (Full Stack)) | **9043 RPS** (`p50 0.54 ms`) | 6.7 RPS (`p50 329 ms`) | **1354× faster** |
| **`/about/`** (About Page (ACF + TSF SEO)) | **10627 RPS** (`p50 0.53 ms`) | 5.2 RPS (`p50 557 ms`) | **2048× faster** |
| **`/contact/`** (Contact Page (CF7 Shortcode)) | **8527 RPS** (`p50 0.58 ms`) | 5.3 RPS (`p50 480 ms`) | **1603× faster** |
| **`/shop/`** (WooCommerce Shop Catalog) | **9414 RPS** (`p50 0.53 ms`) | 6.5 RPS (`p50 479 ms`) | **1460× faster** |
| **`/wp-json/wp/v2/posts`** (WP Core REST API (/posts)) | **9916 RPS** (`p50 0.60 ms`) | 5.4 RPS (`p50 515 ms`) | **1843× faster** |
| **`/wp-json/wc/store/v1/products`** (WooCommerce Store API (/products)) | **5934 RPS** (`p50 0.59 ms`) | 11.4 RPS (`p50 286 ms`) | **521× faster** |

| Pure Uncached Dynamic Route (`nocache=1`) | GoPress P50 | PHP 8.4 WordPress P50 | Dynamic Latency |
| :--- | :---: | :---: | :---: |
| **`/`** (Homepage (Uncached SSR)) | **157.2 ms** | 648.4 ms | **4.12× faster** |
| **`/shop/`** (WooCommerce Shop (Uncached SSR)) | **199.5 ms** | 647.2 ms | **3.24× faster** |
| **`/wp-json/wc/store/v1/cart`** (WC Store API Cart (Uncached)) | **85.8 ms** | 345.8 ms | **4.03× faster** |

- **Memory & Bundle Footprint:** Go Core **`76.2 MB RSS`**, SliceVM Warm Pool (`10` isolated sandboxes) **`1691.8 MB RSS`** (**`1768.0 MB`** total stack, **`3.6 MB`** `.cas` bundles with SHA-256 on-demand lazy cold modules).
- **Security & Safety Audit:** **9 / 9 PASS** — Per-plugin OCap MicroVMs, Zero POP-Chain `unserialize`, Parameterized SQL, SSRF Guard, Egress DLP, and XML-RPC disabled.
- **Real-World PHP Transpilation:** **4667 / 4667 clean PHP files (100.00%)** including unmodified **WooCommerce 11.3.1** (3,660 files), **ACF**, **Contact Form 7**, **Redirection**, **The SEO Framework**, and **Akismet**.
<!-- GOPRESS-BENCH:END -->

> Re-run the benchmark & safety audit anytime with `make bench` (`go run ./cmd/gopress-bench --update-docs`).

---

## Try Real Migrated GitHub WordPress Sites

GoPress ships with **`gopress-site`**, a one-command dev & parity harness that clones real public GitHub WordPress stacks, migrates them via `gopress-migrate`, transpiles them into isolated `.cas` sandboxes, and optionally boots a matching **Stock PHP 8.4 WordPress Docker Oracle** side-by-side:

| Template | Public GitHub Stack | PHP Files | GoPress / PHP Oracle |
| :--- | :--- | :---: | :---: |
| **`realestate`** | Colorlib `south-wp` FSE + `south-listings` + `wpcasa` | `229` | `:8095` / `:8096` |
| **`community`** | `OllieWP/ollie` FSE + `bbpress/bbPress` + `buddypress/BuddyPress-build` | `1,047` | `:8097` / `:8098` |
| **`commerce`** | `elementor/hello-theme` + `elementor/elementor` + WooCommerce 11 + `woocommerce-gateway-stripe` | `6,216` | `:8099` / `:8100` |

```bash
# Boot GoPress only (zero Docker, SQLite) — pick commerce | community | realestate
make example-up SITE=commerce

# OR boot GoPress + Stock PHP 8.4 WordPress Oracle side-by-side (Docker)
make example-oracle SITE=commerce

# In a second terminal, run the automated side-by-side parity check
make example-compare SITE=commerce

# Tear down ALL running example & Docker containers cleanly (Ctrl+C the server first)
make example-down

# (Optional) Tear down + wipe cached clones, SQLite DBs & .cas bundles
make example-clean
```

*(Shortcuts: `make example-commerce`, `make example-community`, `make example-realestate`, `make example-list`, `make down`. Without `make`, run `go run ./cmd/gopress-site up|compare|down <id>`.)*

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
| **[Releasing & Versioning](docs/releasing.md)** | Single-source `VERSION`, `gopress-release` CLI, and automated GitHub Releases |

---

## Contributing & Security

- Read **[CONTRIBUTING.md](./CONTRIBUTING.md)** for architecture overview, local test setup (`make test`), and OCap/compatibility guidelines.
- Read **[SECURITY.md](./SECURITY.md)** to report security or sandbox isolation issues privately via [GitHub Security Advisories](https://github.com/slicevm/gopress/security/advisories/new).
- Participation is governed by our **[Code of Conduct](./CODE_OF_CONDUCT.md)**.

---

## License & Commercial Cloud Hosting

GoPress is licensed under the **[GoPress Source-Available License](./LICENSE)**:

- **Free for Self-Hosting & Internal Use:** You may freely use, modify, compile, and self-host GoPress for personal projects, your own business websites, and individual client sites.
- **Commercial License Required for Cloud / Managed Hosting Providers:** Offering GoPress (or a substantial portion of its functionality) to third parties as a hosted, managed, cloud, SaaS, or PaaS WordPress hosting service requires a commercial license from **SliceVM**.

For commercial cloud licensing, managed partnerships, or enterprise SLAs, visit **[slicevm.com](https://slicevm.com)** or contact `licensing@slicevm.com`.
