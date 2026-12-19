# Contributing to GoPress

Thank you for your interest in contributing to **GoPress** (`slicevm/gopress`)! GoPress reimagines WordPress in Go + Zero-Trust SliceVM MicroVMs while maintaining general compatibility with unmodified WordPress themes and plugins.

---

## 1. Repository Architecture

| Path | Purpose |
| :--- | :--- |
| [`cmd/`](./cmd) | CLI entrypoints (`gopress`, `gopress-mcp`, `gopress-transpile`, `gopress-migrate`, `gopress-bench`, `gopress-site`, `gopress-release`) |
| [`internal/lifecycle/`](./internal/lifecycle) | Core WordPress request lifecycle, HostBridge RPCs, Purity & MemoCache engine, native Go `gd`/`ZipArchive` shims |
| [`internal/runtime/`](./internal/runtime) | Per-module SliceVM MicroVM manager, autoscaling `SandboxPool`, OCap enforcement, cross-sandbox hook batching |
| [`internal/db/`](./internal/db) | Parameterized `$wpdb` abstraction (MariaDB/MySQL & SQLite) and query translation |
| [`internal/cache/`](./internal/cache) | L1 RAM + Valkey/Redis edge `PageCache`, single-flight coalescing, and deterministic `MemoCache` |
| [`internal/admin/`](./internal/admin) | Admin REST API, embedded plugin screen host, FSE Visual Site Editor API, and SPA server |
| [`internal/agent/`](./internal/agent) & [`internal/mcp/`](./internal/mcp) | 4-mode AI Agent harness (staging sandbox, checkpoints, ACP client) & RBAC MCP server |
| [`internal/security/`](./internal/security) | SafeJoin path guard, SSRF IP firewall, constant-time token checks, OCap audit log, Egress DLP |
| [`transpiler/`](./transpiler) | PHP AST bridge (nikic/php-parser), ES2022 code generator, shared `gopress-runtime.cas` & lazy module packer |
| [`runtime/`](./runtime) | TypeScript PHP runtime (`php-rt/` incl. `intl`, `gd`, `ZipArchive`), WordPress SDK (`wp-sdk/`), and SliceVM worker (`worker/`) |
| [`web/admin/`](./web/admin) | Embedded React 19 + Vite Admin SPA (`web/admin/dist/` embedded into the Go binary) |
| [`docs/`](./docs) | Multi-page user, migration, native theme/plugin, architecture, and live benchmark documentation |

---

## 2. Prerequisites & Local Setup

- **Go:** Toolchain specified in [`go.mod`](./go.mod)
- **Node.js 22+ & npm:** Required when editing the React 19 Admin SPA under `web/admin/`
- **SliceVM CLI (`slice`):** Placed at `bin/slice` (`bin/slice.exe` on Windows) or available on `PATH`
- **Docker (optional):** Required for side-by-side PHP 8.4 WordPress Oracle comparisons (`make example-oracle`) and live benchmarks (`make bench`)

### Common Development Commands

```bash
# Vet and run unit tests
go vet ./...
go test -race -count=1 ./internal/... ./transpiler/... ./cmd/...

# Rebuild the embedded React 19 Admin SPA (required after editing web/admin/src/)
cd web/admin && npm ci && npm run build && cd ../..

# Boot a real migrated WordPress site (commerce | community | realestate)
make example-up SITE=commerce

# Boot GoPress side-by-side with Stock PHP 8.4 WordPress Oracle and compare
make example-oracle SITE=commerce
make example-compare SITE=commerce
make example-down

# Check single-source version sync
go run ./cmd/gopress-release check
```

---

## 3. Core Engineering & Security Guidelines

1. **100% General WordPress Compatibility (Zero Cherry-Picking):**
   - Never hardcode workarounds for a specific plugin or theme slug. Always trace incompatibilities back to general Go Core, PHP transpiler, `php-rt`, or `wp-sdk` behavior.
2. **Zero Ambient Authority (OCap Everywhere):**
   - Every new HostBridge RPC in `internal/lifecycle/host_bridge.go` must enforce OCap checks in `internal/runtime/manager_rpc.go`, validate paths via `security.SafeJoin`, and be explicitly classified in `internal/lifecycle/purity.go` (fail-closed by default).
3. **Single-Source Versioning:**
   - Never manually edit version numbers in `VERSION`, `internal/version/version.go`, `web/admin/package.json`, or hardcode versions in docs/code. Use `go run ./cmd/gopress-release bump <patch|minor|major>`. See [`docs/releasing.md`](./docs/releasing.md).
4. **Admin SPA Build Freshness:**
   - Always run `npm run build` inside `web/admin/` after modifying `web/admin/src/` so `//go:embed` picks up the latest bundle.
5. **Clean Commits & Style:**
   - Use Conventional Commits (`feat(runtime): ...`, `fix(admin): ...`, `perf(cache): ...`, `docs: ...`). Keep temporary scratch/plan files inside git-ignored `plans/`.

---

## 4. Submitting a Pull Request

1. Fork `slicevm/gopress` and create a feature branch from `main`.
2. Add unit or integration tests covering your changes (including `-race` coverage for Go packages and SliceVM/codegen tests for `php-rt`/`wp-sdk` additions).
3. Verify all checks pass locally:
   - `go run ./cmd/gopress-release check`
   - `go vet ./...`
   - `go test -race -count=1 ./internal/... ./transpiler/... ./cmd/...`
4. Open a Pull Request completing the PR template checklist.

---

## License

By contributing to GoPress, you agree that your contributions will be licensed under the repository's [`LICENSE`](./LICENSE) (GoPress Source-Available License: free for self-hosting and internal use; commercial license from SliceVM required for third-party cloud/managed hosting services).
