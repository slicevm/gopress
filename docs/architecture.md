# Codebase Architecture & Repository Map

[← Docs Home](README.md)

GoPress is organized into small, single-purpose layers so Go core, PHP transpilation, SliceVM sandboxing, and the React 19 Admin SPA stay cleanly decoupled.

---

## Top-Level Layout

```text
gopress/
├── cmd/                       # Focused CLI entrypoints
│   ├── gopress/               # Main GoPress HTTP/REST/Admin/MCP server
│   ├── gopress-transpile/     # PHP -> TypeScript -> SliceVM (.cas + lazy_mods.bin) compiler
│   ├── gopress-migrate/       # WordPress backup importer + phpser-safe URL rewriter
│   ├── gopress-site/          # Full GitHub site-template runner & PHP Oracle comparator
│   ├── gopress-bench/         # Live throughput, memory & 9-vector zero-trust safety harness
│   ├── gopress-mcp/           # Stdio-to-HTTP MCP bridge for external coding harnesses
│   └── gopress-release/       # Central SemVer version bumper & sync checker
├── internal/                  # Go Core packages (strictly private to GoPress)
├── transpiler/                # PHP AST bridge, ES2022 codegen, .cas packer & reports
├── runtime/                   # TypeScript runtime bundled inside each SliceVM .cas sandbox
│   ├── php-rt/                # PHP stdlib, PhpArray, Ref, SPL, serialization, VFS
│   ├── wp-sdk/                # WordPress Core API (hooks, WP_Query, wpdb, REST, assets, roles)
│   └── worker/                # SliceVM worker lifecycle, boot snapshot/restore & Host RPC bridge
├── web/                       # Embedded React 19 Admin SPA (web/admin/ + web/embed.go)
├── docs/                      # Multi-page user, migration, native authoring & benchmark docs
├── tests/                     # Integration suites: parity/ (vs PHP 8.4 WP) & migration_e2e/
├── env/                       # Dev Docker Compose (MariaDB, Valkey, Mailpit, WP Oracle) & seeds
├── deploy/                    # Kubernetes deployment manifests
├── scripts/                   # Developer helper scripts (reference WP fixture fetcher)
├── themes/                    # Local showcase theme fixtures
├── tools/php-ast-dump/        # Nikic PHP-Parser JSON AST bridge (transpile-time only)
├── plans/                     # (git-ignored) Active engineering plans & working artifacts
└── .archive/                  # (git-ignored) Retired plans & historical logs
```

---

## Go Core Package Responsibilities (`internal/`)

| Package | Responsibility |
| :--- | :--- |
| `lifecycle` | Full WordPress request lifecycle, purity-tracked MemoCache + nonce-splitting, Gutenberg core blocks, shortcodes, Host RPC bridge |
| `runtime` | Shared `gopress-runtime.cas` + adaptive warm per-module SliceVM replica pool, OCap enforcement, cross-sandbox RPC & lazy archive loader |
| `template` | WordPress template hierarchy, `theme.json` v3 Global Styles, WP 6.6+ block style variations & patterns |
| `query` | `WP_Query`, posts/meta/taxonomies/users/comments repositories & SQL query builder |
| `db` | MariaDB/MySQL & SQLite `WPDB`, parameterized `Prepare()`, `dbDelta()`, SQLite dialect normalization |
| `hooks` | Priority-sorted WordPress action/filter registry (native Go + batched SliceVM callbacks) |
| `cache` | L1 in-process Go LRU + L2 Valkey/Redis/Dragonfly/KeyDB RESP2 client + single-flight page cache |
| `rest` | `/wp-json/` REST router, core `wp/v2` controllers & dynamic sandbox REST route dispatch |
| `admin` | Embedded Admin SPA APIs, FSE Site Editor API, plugin `.zip` hot-swap & OCap policy editor |
| `agent` | 4-Mode AI Coding & Ops Agent (`Import`/`Editor`/`Admin`/`Dev`), skills, HITL gates & native MCP server |
| `security` | `SafeJoin` path jailing, SSRF private-IP guard, egress secret DLP & OCap audit log |
| `auth` | Session cookies, `phpass` + WP 6.8+ `bcrypt`, nonces, Application Passwords & capability checks |
| `phpser` | Passive safe PHP `serialize()` / `unserialize()` (zero gadget instantiation) & URL rewriter |
| `importer` | WordPress backup extraction, SQL import, URL rewriting & OCap readiness reporting |
| `sitetemplates` | Registry & runner for full GitHub WordPress site templates (`realestate`, `community`, `commerce`) |
| `version` | Single-source release version, commit & build metadata (`VERSION` + `-ldflags`) |
| `assets`, `content`, `cron`, `httpapi`, `i18n`, `media`, `observability`, `options`, `rewrite`, `showcase`, `config` | Focused WordPress subsystems (enqueued CSS/JS, `wpautop`/shortcodes, Go WP-Cron, safe `wp_remote_*`, GNU gettext `.mo`/`.l10n.php`, uploads, X-Ray traces, options, permalinks, `/_gopress/` UI) |

---

## Local Git-Ignored Working Folders

- **`plans/`** — Put new implementation plans, architecture proposals, audits, and temporary artifacts here.
- **`.archive/`** — Move retired plans, old logs, or superseded scripts here instead of cluttering the repository root.
- **`.cache/`** — Cloned GitHub site templates, local SQLite test DBs, and temporary `.cas` bundles created by `gopress-site`.

---

[← Docs Home](README.md)
