# Changelog

All notable changes to **GoPress** are documented in this file.  
Releases follow [Semantic Versioning](https://semver.org/) and are published as GitHub Releases tied to SemVer tags (`vX.Y.Z`) and matching GitHub Milestones.

## [Unreleased]

## [v0.1.0] - 2026-12-18

### Highlights
- **Go Core + Zero-Trust SliceVM Per-Module Runtime:** Full WordPress lifecycle, FSE block theme engine (`theme.json` v2/v3, templates, parts, patterns), Gutenberg blocks, and PHP-to-ES2022-to-SliceVM (`.cas`) transpiler with shared `gopress-runtime.cas` + SHA-256 lazy module loading.
- **High-Throughput Edge Caching & Parity:** Built-in L1 RAM + Valkey/Redis edge PageCache & cookie-aware MemoCache, differential parity proven across real migrated GitHub WordPress sites (`realestate`, `community`, `commerce` with Elementor, WooCommerce, and Stripe).
- **React 19 Admin SPA:** Modern workspace with `Cmd+K` command palette, Gutenberg Block Editor, Visual FSE Site Editor, OCap Policy Editor, X-Ray Waterfall Inspector, and embedded plugin screens.
- **Dual-Engine 4-Mode AI Agent Harness:** Isolated per-session staging sandbox, checkpoint/rollback, ephemeral SliceVM plugin test runner, atomic hot-deploy diff cards, native Anthropic/Gemini/OpenAI/Ollama providers, pluggable ACP harness client (`opencode acp`, `claude-code-acp`, `codex-acp`), full-scope RBAC MCP server + `gopress-mcp` stdio bridge, and SSE live streaming.
- **Central Release & Version Stamping:** Single-source `VERSION`, `gopress-release` CLI, Admin SPA About popup, and automated tag-driven GitHub Releases.
