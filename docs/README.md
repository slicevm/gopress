# GoPress Documentation

Welcome to **GoPress** — a WordPress-compatible Go core paired with a PHP-to-TypeScript-to-SliceVM (`.cas`) transpiler that isolates every plugin and theme inside its own least-privilege, capability-sandboxed MicroVM.

---

## Documentation Map

| Guide | What You'll Learn |
| :--- | :--- |
| **[1. Getting Started](getting-started.md)** | Run GoPress in 60 seconds with Docker Compose, SQLite, or MariaDB + Valkey, plus every environment variable. |
| **[2. Using GoPress](using-gopress.md)** | Day-to-day guide to the React 19 Admin SPA, Gutenberg Block Editor, Visual FSE Site Editor, OCap Policies, Caching, and Live X-Ray Inspector. |
| **[3. Migrating WordPress Sites, Themes & Plugins](migrating-wordpress.md)** | Import existing WordPress backups (`gopress-migrate`), transpile PHP plugins & themes into `.cas` sandboxes (`gopress-transpile`), and hot-swap `.zip` plugins with zero downtime. |
| **[4. Writing Native GoPress Themes](native-themes.md)** | Author zero-PHP Full Site Editing (FSE) Block Themes with `theme.json` v3, block style variations, templates, template parts, and patterns rendered natively in Go. |
| **[5. Writing Native GoPress Plugins](native-plugins.md)** | Build native GoPress extensions in **TypeScript (SliceVM `.cas`)** or **Go Core modules** with explicit OCap capability manifests, hooks, shortcodes, blocks, and REST routes. |
| **[6. Site Templates & Side-by-Side Comparison](site-templates.md)** | One-command boot, parity diff, and clean teardown of real multi-plugin GitHub WordPress sites (`realestate`, `community`) alongside Stock PHP 8.4 WordPress. |
| **[7. Codebase Architecture & Repo Map](architecture.md)** | High-level map of `cmd/`, `internal/`, `transpiler/`, `runtime/`, `web/`, and local `plans/` & `.archive/` conventions. |

---

## Deep Dives & Reports

- **[AI Agent Harness & Native MCP Server](AGENT_HARNESS.md)** — Architecture of GoPress's 4-Mode AI Agent (`Import AI`, `Editor AI`, `Admin AI`, `Dev AI`) and connecting external coding agents (Claude Code, Cursor, Codex CLI, Antigravity) via `POST /wp-json/gopress/v1/mcp`.
- **[Benchmarks, Memory & Security Report](BENCHMARK_REPORT.md)** — Auto-generated GoPress vs. Stock PHP 8.4 WordPress throughput, P50/P99 latency, RSS footprint, and 9-vector zero-trust safety audit (`gopress-bench --update-docs`).
- **[Changelog (`CHANGELOG.md`)](../CHANGELOG.md)** — Versioned release history synced from the single-source `VERSION` file.
- **[Releasing & Versioning Guide](releasing.md)** — How to bump versions (`gopress-release`), tag SemVer GitHub Releases, and track GitHub Milestones.
