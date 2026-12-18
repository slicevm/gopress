# Releasing & Versioning GoPress

[← Docs Home](README.md)

GoPress uses [Semantic Versioning](https://semver.org/) (`MAJOR.MINOR.PATCH`, optionally with `-rc.N` / `-beta.N` pre-release suffixes), a single-source [`VERSION`](../VERSION) file, and automated tag-driven GitHub Releases paired with GitHub Milestones.

---

## Single Source of Truth

All versioned files in the repository are kept strictly synchronized and verified in CI (`go test ./internal/version/...` and `go run ./cmd/gopress-release check`):

| File | Purpose |
| :--- | :--- |
| [`VERSION`](../VERSION) | Canonical plain-text SemVer (`X.Y.Z`) |
| [`internal/version/version.go`](../internal/version/version.go) | Compiled Go version, commit, build date (`-ldflags` overridable), exposed via `--version`, MCP/ACP metadata, and `/wp-json/gopress/v1/bootstrap` |
| [`web/admin/package.json`](../web/admin/package.json) | Embedded React 19 Admin SPA package version |
| [`CHANGELOG.md`](../CHANGELOG.md) | Human-readable release history |

> **Rule:** Never hardcode GoPress release numbers across `README.md`, `docs/`, or Go/TS code. Reference `internal/version` in Go, `boot.version` in the Admin SPA (displayed in the sidebar badge and **About GoPress** popup), and `CHANGELOG.md` in documentation.

---

## How to Bump a Version & Cut a Release

### 1. Plan & Close the GitHub Milestone
- Create a GitHub Milestone named `vX.Y.Z` (e.g., `v0.2.0`) and assign all target issues and PRs to it.
- Ensure CI (`.github/workflows/ci.yml`) is green on `main`.

### 2. Bump Version Atomically
Run the central release CLI from the repository root:

```bash
# Check current version & sync state
go run ./cmd/gopress-release show

# Bump patch (0.1.0 -> 0.1.1), minor (0.1.0 -> 0.2.0), major (0.1.0 -> 1.0.0), or explicit SemVer:
go run ./cmd/gopress-release bump minor
```

This updates `VERSION`, `internal/version/version.go`, `web/admin/package.json`, and rolls `## [Unreleased]` in `CHANGELOG.md` into `## [vX.Y.Z] - YYYY-MM-DD`.

### 3. Commit, Tag & Push
Review `CHANGELOG.md`, then commit and tag (or pass `--commit --tag` directly to `gopress-release bump`):

```bash
git add VERSION internal/version/version.go web/admin/package.json CHANGELOG.md
git commit -m "chore(release): vX.Y.Z"
git tag -a vX.Y.Z -m "GoPress vX.Y.Z"
git push origin main vX.Y.Z
```

### 4. Automated GitHub Release
Pushing any `v*.*.*` tag automatically runs [`.github/workflows/release.yml`](../.github/workflows/release.yml):
1. Validates that the git tag matches `VERSION` and that all version files are synchronized.
2. Builds the React 19 Admin SPA (`web/admin/dist`).
3. Cross-compiles `gopress`, `gopress-mcp`, `gopress-transpile`, `gopress-migrate`, and `gopress-site` for `linux/amd64`, `linux/arm64`, `darwin/arm64`, and `windows/amd64` with version/commit/build-date `-ldflags` stamped into every binary.
4. Publishes `SHA256SUMS.txt` and creates the GitHub Release (`GoPress vX.Y.Z`) with categorized release notes from [`.github/release.yml`](../.github/release.yml).
5. Close the matching `vX.Y.Z` GitHub Milestone once the release is published.
