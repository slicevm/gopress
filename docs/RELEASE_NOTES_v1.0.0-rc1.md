# GoPress `v1.0.0-rc1` Release Notes

GoPress `v1.0.0-rc1` brings WordPress compatibility, Zero-Trust SliceVM sandboxing, real-world migration proof, visual Gutenberg/FSE authoring, and a modern AI Coding Agent Harness + MCP server into a single production-ready release candidate.

---

## Highlights

### 1. 100% Differential Parity & Full WooCommerce 11.3.1 Coverage
- **Zero-Cherry-Picking PHP → ES2022 → SliceVM (`.cas`) Runtime:** Cleanly transpiles **4,665+ PHP files** including unmodified **WooCommerce 11.3.1** (3,660 files), **ACF**, **Contact Form 7**, **Redirection**, **The SEO Framework**, and **Akismet**.
- **Static Asset VFS Indexing (`collectStaticAssetVFSPaths`):** Indexes `.js`, `.css`, `.json`, images, fonts, and `.mo` files inside SliceVM VFS so `file_exists()` / `is_readable()` asset checks pass natively (eliminating false WooCommerce dev-build notices).
- **Full WP-Admin Core Asset Dependency Graph & Plugin Iframe Isolation:** Supports `pagenow`, `$hook_suffix`, `$GLOBALS['page_hook']`, WordPress-canonical grouped sidebar menus, and embedded plugin screens (`wp-admin/admin.php?page=...&embedded=1`).

### 2. Real-World E2E Site Migration Proof (`gopress-migrate`)
- Verified end-to-end migration (`tests/migration_e2e/realestate_migration_test.go`) against real public GitHub WordPress Real Estate repositories (**Colorlib `south-wp` FSE Block Theme + `south-listings`** and **WPCasa `wpcasa` v1.4.3**):
  - `718` files extracted, PHP-serialization-safe URL rewrite verified (`phpser.Unserialize` clean), `229 / 229` PHP files cleanly transpiled & warm-booted, Custom Post Types (`property`, `south_agent`, `listing`) & 10 shortcodes active, HTTP 200 live FSE rendering & uploads serving.

### 3. Interactive Gutenberg Block Editor & Visual FSE Site Editor
- **Block Canvas Editor (`GutenbergBlockEditor.tsx`):** Bidirectional `<!-- wp:* -->` parser & serializer, Visual / Code mode toggle, rich block inserter (`Paragraph`, `Heading H1–H4`, `Quote`, `List`, `Image`, `Button`, `Shortcode` picker, `Code`, `Divider`, lossless `Block HTML`), reorder/duplicate/delete controls.
- **Visual FSE Site Editor (`SiteEditorView.tsx` + `internal/admin/fse_api.go`):** Split-pane editor for `templates/*.html`, `parts/*.html`, and `theme.json` / `wp_global_styles` with DB override save/reset, automatic Edge Page Cache purge, and live server-rendered preview across Desktop / Tablet / Mobile viewports.

### 4. Re-Architected 4-Mode AI Agent Harness & Native MCP Server
- **Mode 4 (`Dev AI` — Site Developer Harness):** Multi-turn stateful sessions with automatic context compaction, 12-step agent loop, `PreToolUse`/`PostToolUse` hooks, `DoomLoopDetector`, workspace repo map, progressive-disclosure engineering skills (`gopress-plugin-authoring`, `gopress-fse-theming`, `gopress-woocommerce-ext`, `gopress-debugging`), jailed ACI coding tools, and closed-loop `verify_transpile_and_pack` + `verify_http_route` verification.
- **Native MCP JSON-RPC 2.0 Server (`POST /wp-json/gopress/v1/mcp`):** Connect Claude Code, Codex CLI, Cursor, Windsurf, or Antigravity directly to any running GoPress site. See [docs/AGENT_HARNESS.md](AGENT_HARNESS.md).

### 5. Turnkey CI, Docker Compose Quickstart & Automated Benchmarks
- **GitHub Actions CI (`.github/workflows/ci.yml`):** Automated React SPA build, `go vet`, `go test -race`, 4-binary release build, and multi-stage Docker image build.
- **One-Command Docker Quickstart (`docker-compose.yml`):** `docker compose up -d --build` launches MariaDB 11.4 + Valkey 8 + Mailpit + GoPress `:8080`.
- **Reproducible Benchmarks & Safety Scorecard (`cmd/gopress-bench`):** Auto-updates [docs/BENCHMARK_REPORT.md](BENCHMARK_REPORT.md), [docs/benchmarks/latest.json](benchmarks/latest.json), and [README.md](../README.md).
