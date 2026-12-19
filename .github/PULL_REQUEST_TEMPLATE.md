## Summary

<!-- Briefly describe the changes in this Pull Request and link any related issue. -->

## Subsystem

- [ ] Go Core (`internal/lifecycle`, `internal/db`, `internal/cache`, `internal/query`, `internal/rest`)
- [ ] SliceVM Runtime & OCap (`internal/runtime`, `internal/security`)
- [ ] PHP Transpiler & Runtime (`transpiler/`, `runtime/php-rt`, `runtime/wp-sdk`, `runtime/worker`)
- [ ] React 19 Admin SPA & Embedded Screen Host (`web/admin/`, `internal/admin/`)
- [ ] AI Agent Harness & MCP Server (`internal/agent/`, `internal/mcp/`, `cmd/gopress-mcp`)
- [ ] CLI, Site Templates & Benchmarks (`cmd/*`, `docs/`, CI)

## Verification & Security Checklist

- [ ] `go run ./cmd/gopress-release check` passes
- [ ] `go vet ./...` passes with zero warnings
- [ ] `go test -race -count=1` passes across modified packages
- [ ] If `web/admin/src/` was edited, `npm run build` was run in `web/admin/`
- [ ] Fix is 100% general WordPress compatibility (zero plugin/theme-slug hardcoding)
- [ ] New HostBridge RPCs enforce OCap guards (`internal/runtime/manager_rpc.go`), `security.SafeJoin` path checks, and explicit Purity classification (`internal/lifecycle/purity.go`)
- [ ] Unit or integration tests added for new functionality or bug fixes
