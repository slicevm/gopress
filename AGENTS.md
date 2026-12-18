# GoPress Agent & Contributor Guide

This repository uses strict single-source versioning, clean modular architecture, and zero-hardcoding WordPress compatibility. **All future AI sessions and contributors must follow these rules.**

---

## 1. Versioning & Releasing (Central Single Source of Truth)

GoPress versions are managed centrally from the root [`VERSION`](VERSION) file via the cross-platform Go CLI [`cmd/gopress-release`](cmd/gopress-release/main.go).

### Commands

```bash
# Inspect current version, git commit, latest tag, and sync status
go run ./cmd/gopress-release show

# Verify VERSION, internal/version/version.go, and web/admin/package.json are in sync (also enforced by `go test ./internal/version/...`)
go run ./cmd/gopress-release check

# Bump version atomically (updates VERSION, internal/version/version.go, web/admin/package.json, CHANGELOG.md)
go run ./cmd/gopress-release bump patch        # e.g. 0.1.0 -> 0.1.1
go run ./cmd/gopress-release bump minor        # e.g. 0.1.0 -> 0.2.0
go run ./cmd/gopress-release bump major        # e.g. 0.1.0 -> 1.0.0
go run ./cmd/gopress-release bump 0.2.0-rc.1   # explicit SemVer / pre-release

# Bump, create the release commit, and create the annotated SemVer git tag in one step:
go run ./cmd/gopress-release bump minor --commit --tag
```

*(Convenience `Makefile` targets: `make version`, `make version-check`, `make bump-patch`, `make bump-minor`, `make bump-major`.)*

### Strict Rules for Version Hygiene
1. **Never manually edit version strings in isolation.** Always use `go run ./cmd/gopress-release bump ...` so `VERSION`, `internal/version/version.go`, `web/admin/package.json`, and `CHANGELOG.md` stay atomically synced.
2. **Never hardcode GoPress version numbers in `README.md`, `docs/*.md`, or application code.**
   - In Go code, always import `github.com/gopress/gopress/internal/version` (`version.Version`, `version.Tag()`, `version.Current()`).
   - In the Admin SPA, always read `boot.version` from `GET /wp-json/gopress/v1/bootstrap` (shown in the sidebar version pill & **About GoPress** popup).
   - In docs, link to [`CHANGELOG.md`](CHANGELOG.md) or GitHub Releases instead of writing hardcoded version strings.
3. **GitHub Releases & Milestones:**
   - Track planned work under GitHub Milestones named `vX.Y.Z` (e.g., `v0.2.0`, `v1.0.0`).
   - Pushing a SemVer tag (`git push origin main vX.Y.Z`) automatically triggers [`.github/workflows/release.yml`](.github/workflows/release.yml), which verifies `VERSION` sync, builds cross-platform stamped binaries + `SHA256SUMS.txt`, and publishes a GitHub Release with auto-generated notes.
   - See [`docs/releasing.md`](docs/releasing.md) for the full checklist.

---

## 2. Core Engineering Conventions

- **100% General WordPress Compatibility:** Never cherry-pick or hardcode fixes for a specific plugin or theme slug. Always trace issues to the underlying Go Core, PHP transpiler, `php-rt`, or `wp-sdk` behavior.
- **Plans & Archives:** Keep active engineering plans inside git-ignored `plans/`; move completed plans and retired docs into git-ignored `.archive/`. Do not commit temporary scratch/plan `.md` files to the repo root.
- **Admin SPA Builds:** After editing anything under `web/admin/src/`, run `npm run build` in `web/admin/` so `web/admin/dist/` stays fresh for Go's `//go:embed`.
- **Verification Before Finishing:** Always run `go vet ./...` and `go test -race -count=1` on modified packages, and cleanly shut down any temporary background servers started during testing.
