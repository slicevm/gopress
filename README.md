# GoPress (POC)

**A WordPress-compatible backend in Go paired with a PHP-to-TypeScript-to-SliceVM (`.cas`) transpiler and zero-trust plugin/theme execution sandbox.**

See [MASTER_PLAN.md](MASTER_PLAN.md) for the full architecture and [PROGRESS.md](PROGRESS.md) for live implementation logs and benchmark metrics.

---

## Architecture Highlights

- **GoPress Core (`internal/*`):** Implements the canonical WordPress execution cycle in Go (`muplugins_loaded` → `plugins_loaded` → `setup_theme` → `after_setup_theme` → `init` → `widgets_init` → `wp_loaded` → `parse_request` → `pre_get_posts` → `the_posts` → `wp` → `template_redirect` → `template_include` → `wp_head`/`wp_footer` → `shutdown`), native WordPress MySQL/MariaDB 12-table schema (+ embedded SQLite test mode), PHP `serialize`/`unserialize` (+ serialization-safe URL rewriter), `WP_Query`, `WP_Rewrite`, `WP_REST_Server`, pluggable **Valkey / Redis / Dragonfly / KeyDB RESP2 + Go LRU Object Cache** (`wp_cache_*` & transients), **Sub-2ms WordPress-Safe Full-Page Edge Cache** (with automatic invalidation), native Go **WP-Cron scheduler** (`/wp-cron.php`), Media Library with magic-byte MIME validation, Template Hierarchy + Block Themes, Shortcodes, Gutenberg Blocks, `WP_Scripts`/`WP_Styles`, and `phpass` + WP 6.8+ `bcrypt` auth/cookies/nonces.
- **Per-Module PHP → TypeScript → SliceVM `.cas` Transpiler & Warm Pool (`cmd/gopress-transpile`, `internal/runtime/`):** Uses `nikic/PHP-Parser` v5 (streaming NDJSON AST) → Go IR & TypeScript compiler (`transpiler/codegen`), saving each plugin & theme's readable TypeScript tree (`bundles/{plugins,themes}/<slug>/ts/`) alongside its own standalone Zero-Stat BLAKE3 `.cas` archive (`plugin.cas` / `theme.cas`) and least-privilege `manifest.json` OCap policy. `SandboxManager` pre-warms all active sandboxes concurrently with keep-alive pools, `Slice.checkpoint()` sub-5µs rollback, general cross-sandbox interop, and zero-downtime `.zip` plugin upload & hot-swap.
- **2026 Slack + Asana + WordPress Admin UI & Built-In 3-Mode AI Agent (`web/admin/`, `internal/agent/`, `internal/importer/`):** Embedded React 19 Admin SPA (`/wp-admin/`) with dual-rail navigation, `Cmd+K` Command Palette, Posts Table & Kanban Board, slide-over Block Editor + ACF + Revisions Drawer, Saved TS Source Inspector, Full Dark Mode, and a 3-Mode OpenAI/OpenRouter AI Copilot (`Importer` FTP/SFTP/DB Vault, `Editor`, and HITL-gated `Admin`).
- **Zero-Trust Security From Day One:**
  - **Go Core:** Strict parameterized `$wpdb->prepare`, passive safe PHP `unserialize` (immune to POP gadget chains + depth/size DoS guards), constant-time auth/nonce comparison, canonical `SafeJoin` path jailing, SSRF private-IP & host-allowlist guard on `wp_remote_*`, static `.php` source download blocking, and secret DLP redaction.
  - **SliceVM Sandbox:** `slice serve <site.cas>` executes transpiled plugins & themes inside SES-locked OCap MicroVM isolates with zero FS/exec capabilities, loopback-only Host RPC via authenticated `Slice.fetchSync`, deterministic `--fuel` CPU & `--memory` heap cages, `--audit-egress` DLP, and sub-5µs `Slice.checkpoint()` / `Slice.restore()` per-request isolation.
- **Zero Cherry-Picking:** No plugin-specific or theme-specific branches in core or transpiler—only general WordPress APIs and PHP language semantics.

---

## Quick Start

```powershell
# 1. Fetch latest WordPress core + Twenty Twenty-One + Contact Form 7 + ACF Free
powershell -ExecutionPolicy Bypass -File .\scripts\fetch-reference.ps1

# 2. Boot MariaDB + Mailpit + Official PHP WordPress Oracle (:8081) & seed deterministic content
docker compose -f env\docker-compose.yml up -d db mailpit wp-php
docker compose -f env\docker-compose.yml --profile seed run --rm wp-seed

# 3. Transpile theme + plugins into standalone per-module TS + .cas sandboxes
go run ./cmd/gopress-transpile

# 4. Build the embedded React 19 Admin SPA + run GoPress (:8080)
cd web/admin; npm ci; npm run build; cd ../..
go run ./cmd/gopress

# 5. Open:
#    - 2026 Admin UI & 3-Mode AI Agent: http://localhost:8080/wp-admin/ (admin / gopress_admin_pass)
#    - Live Site (Twenty Twenty-One):   http://localhost:8080/
#    - Parity Showcase & Telemetry:     http://localhost:8080/_gopress/
```

## Production Docker Build

```powershell
docker build -t gopress:latest .
docker compose -f env/docker-compose.prod.yml up -d
```

## Running Tests

```powershell
# All GoPress Core, Security, Transpiler Golden & SliceVM .cas Integration Tests
go vet ./...
go test -v ./internal/... ./transpiler/...

# Automated Differential Parity Tests (requires GoPress :8080 + PHP Oracle :8081 running)
go test -v ./tests/parity/...

# SliceVM 6-Vector Zero-Trust Security Verification
npx --yes @slicevm/cli verify-security
```
