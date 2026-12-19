# Changelog

All notable changes to **GoPress** are documented in this file.  
Releases follow [Semantic Versioning](https://semver.org/) and are published as GitHub Releases tied to SemVer tags (`vX.Y.Z`) and matching GitHub Milestones.

## [Unreleased]

## [v0.2.1] - 2026-12-19

### Security & CI Hardening
- **Supply-Chain Hardened Workflows:** Enforced `permissions: {}` default-deny with least-privilege per-job tokens (`contents: write` scoped strictly to `publish-release`), `persist-credentials: false` on all checkouts, full 40-character SHA pinning on Node 24-native GitHub Actions, `npm ci --ignore-scripts` and `composer install --no-scripts --no-plugins`, isolated `mktemp -d` SHA-256-verified SliceVM binary downloads (zero `curl | sh`), job timeouts, and 7-day Dependabot supply-chain cooldowns.
- **Repository Governance & Licensing:** Added `CODEOWNERS`, `LICENSE` (Source-Available; free self-hosting/internal/single-client use, commercial license via `contact@slicevm.com` for hosted cloud offerings), `SECURITY.md`, `CONTRIBUTING.md`, `CODE_OF_CONDUCT.md`, and issue/PR templates.

### Dependencies & Build
- **Admin SPA Toolchain Update:** Updated React 19 Admin SPA build dependencies (including Vite 8) and added `web/admin/src/vite-env.d.ts` for strict TypeScript CSS side-effect import compatibility, cutting production bundle build time to ~344ms.

## [v0.2.0] - 2026-12-19

### Added
- **Native Go & ICU PHP Extension Shims:** Added zero-IPC PHP `intl` (`NumberFormatter`, `IntlDateFormatter`, `Collator`, `Normalizer`, `Locale`, RFC 3492 `idn_to_ascii`/`idn_to_utf8`, `grapheme_*`) and Go stdlib-backed OCap-sandboxed `ZipArchive` (`archive/zip` with Zip Slip & extension guards) and `gd` (`image/*` with bilinear resampling, PNG/JPEG/GIF/WebP inspection & transforms).
- **Example Site DX (`make example-*`):** Added `make example-up`, `make example-oracle`, `make example-compare`, `make example-down`, and `make example-clean` targets plus live Admin SPA & Oracle links in console and `/_gopress/`.
- **Sandbox Boot Diagnostics:** Surfaced `BootErrors` in `BootManifest` and sandbox boot logs so plugin initialization failures are never silently hidden.

### Performance
- **2.4× Faster Uncached WooCommerce SSR (`478.4 ms` → `199.5 ms` P50) & 26% Faster Uncached Homepage (`213.5 ms` → `157.2 ms` P50):** Added consecutive same-sandbox `invoke_hook_batch` coalescing in `doRemoteAction()` and `applyRemoteFilters()`, pre-hook MemoCache fast-path, and zero-goroutine uncontended slot acquisition.
- **10,627 RPS Peak Edge Cache & −194 MB Stack RAM:** Fixed idle burst replica reaping (`lastUsedNs == 0` fallback to `bootedAt`, `45s` default idle TTL), freed single-worker `bootInlineMods` after boot, eliminated cross-sandbox AB-BA deadlocks under concurrent SSR, and tuned short-TTL public PageCache for `IMPURE:non_deterministic` anonymous pages.
- **100% Clean Showcase PHP Transpilation:** Reached `4,667 / 4,667` clean PHP files on the benchmark stack and `6,216 / 6,216` on the `commerce` stack (`0` unsupported AST types; `Expr_Eval` tracked transparently as Zero-Trust OCap blocked).

### Fixed
- **Full 53-Page Admin & WordPress Core Parity:** Implemented `DateInterval`, `DateTime` (`valueOf`, `add`, `sub`, `diff`, `modify`, `createFromFormat`), `DateTimeImmutable`, automatic `__m_*` prototype aliasing for `parent::*()` on built-in SDK classes (`WP_List_Table`), `get_editable_roles()`, `translate_user_role()`, `wp_convert_hr_to_bytes()`, `PHP_OS`/`WP_MEMORY_LIMIT`/`ini_get` defaults, screen-specific `admin_print_scripts-{$hook}` / `admin_footer-{$hook}` hooks, `<body>` screen classes, `jQuery.ready`-before-`window.load` ordering, lossless Valkey/MariaDB transient deserialization (`decodeCacheVal`), and zero iframe SPA inception.

## [v0.1.0] - 2026-12-18

### Highlights
- **Go Core + Zero-Trust SliceVM Per-Module Runtime:** Full WordPress lifecycle, FSE block theme engine (`theme.json` v2/v3, templates, parts, patterns), Gutenberg blocks, and PHP-to-ES2022-to-SliceVM (`.cas`) transpiler with shared `gopress-runtime.cas` + SHA-256 lazy module loading.
- **High-Throughput Edge Caching & Parity:** Built-in L1 RAM + Valkey/Redis edge PageCache & cookie-aware MemoCache, differential parity proven across real migrated GitHub WordPress sites (`realestate`, `community`, `commerce` with Elementor, WooCommerce, and Stripe).
- **React 19 Admin SPA:** Modern workspace with `Cmd+K` command palette, Gutenberg Block Editor, Visual FSE Site Editor, OCap Policy Editor, X-Ray Waterfall Inspector, and embedded plugin screens.
- **Dual-Engine 4-Mode AI Agent Harness:** Isolated per-session staging sandbox, checkpoint/rollback, ephemeral SliceVM plugin test runner, atomic hot-deploy diff cards, native Anthropic/Gemini/OpenAI/Ollama providers, pluggable ACP harness client (`opencode acp`, `claude-code-acp`, `codex-acp`), full-scope RBAC MCP server + `gopress-mcp` stdio bridge, and SSE live streaming.
- **Central Release & Version Stamping:** Single-source `VERSION`, `gopress-release` CLI, Admin SPA About popup, and automated tag-driven GitHub Releases.
