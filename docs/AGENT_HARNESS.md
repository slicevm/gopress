# GoPress Modern AI Agent Harness & MCP Server

GoPress ships a **4-Mode, Security-Bounded AI Agent Harness** (`internal/agent/`) plus a native **Model Context Protocol (MCP) JSON-RPC 2.0 server** (`POST /wp-json/gopress/v1/mcp`) built on modern coding-agent principles:

- **Strict Server-Side Mode Tool Allowlists** (immune to prompt injection across capability boundaries)
- **Stateful Multi-Turn Sessions with Automatic Context Compaction** (`SessionStore` + `DELETE /wp-json/gopress/v1/agent/sessions/{id}`)
- **Progressive-Disclosure Engineering Skills** (`site_read_skill` — zero system-prompt bloat; loads domain playbooks only when needed)
- **Workspace Repo-Map Orientation** (`site_inspect_architecture` & `fs_list_tree`)
- **Actionable Agent-Computer Interface (ACI) Coding Tools** (`fs_read_file`, `fs_grep`, `fs_edit_file`, `fs_write_file`) strictly jailed to `plugins/` and `themes/`
- **Closed-Loop Build & Live Verification** (`verify_transpile_and_pack` runs the real PHP → ES2022 → SliceVM `.cas` packer; `verify_http_route` executes an in-process HTTP request through `lifecycle.Engine`)
- **PreToolUse / PostToolUse Hooks & Doom-Loop Detection** (`ToolHook` + `DoomLoopDetector` breaks repeated identical failing tool calls with structured corrective nudges)
- **Human-in-the-Loop (HITL) Approval Gates & Immutable Audit Log** — every code write, patch, plugin toggle, post edit, or option change renders as an explicit Accept/Reject diff card before mutating disk or database.

---

## The 4 Isolated Agent Modes

| Mode | Required WP Capability | Purpose | Key Tools |
| :--- | :--- | :--- | :--- |
| **`importer`** (Mode 1) | `manage_options` | Vaulted SFTP/FTP/DB site discovery, staging sync, and compatibility X-Ray | `importer_inspect_remote`, `importer_sync_staging`, `importer_inspect_report` |
| **`editor`** (Mode 2) | `edit_posts` | Editorial drafting, Gutenberg block authoring, internal link search, ACF suggestions | `editor_get_post`, `editor_search_posts`, `editor_propose_edit` |
| **`admin`** (Mode 3) | `manage_options` | SliceVM telemetry, transpiler diagnostics, safe plugin & option management | `admin_site_health`, `admin_transpiler_xray`, `admin_toggle_plugin`, `admin_update_setting` |
| **`developer`** (Mode 4) | `manage_options` | Modern site-extension coding harness (plugins, FSE themes, WooCommerce extensions) | `site_inspect_architecture`, `site_read_skill`, `fs_list_tree`, `fs_grep`, `fs_read_file`, `fs_edit_file`, `fs_write_file`, `verify_transpile_and_pack`, `verify_http_route`, `admin_transpiler_xray` |

---

## Built-In Progressive-Disclosure Engineering Skills

Query `GET /wp-json/gopress/v1/agent/skills` or invoke `site_read_skill`:

1. **`gopress-plugin-authoring`** — OCap-safe WordPress plugin architecture, hooks, shortcodes, REST routes, parameterized `$wpdb`, and `.cas` verification.
2. **`gopress-fse-theming`** — Full Site Editing (`theme.json` v3, `templates/*.html`, `parts/*.html`, dynamic block rendering, and preview verification).
3. **`gopress-woocommerce-ext`** — Extending WooCommerce on GoPress (HPOS order APIs, Store API, `wc-ajax`, transactional email templates).
4. **`gopress-debugging`** — Systematic SliceVM debugging using `admin_transpiler_xray`, `verify_transpile_and_pack`, `verify_http_route`, and `/_gopress/` traces.

---

## Connecting External Frontier Coding Agents via MCP

GoPress exposes a standards-compliant **MCP JSON-RPC 2.0** endpoint (`protocolVersion: "2024-11-05"`) at:

```text
POST http://localhost:8080/wp-json/gopress/v1/mcp
```

Supported MCP methods:
- `initialize`
- `tools/list` — exposes all 10 `developer` mode ACI coding & verification tools
- `tools/call` — runs read/verify tools immediately and returns structured HITL approval payloads for `fs_edit_file` / `fs_write_file`
- `resources/list` — exposes `gopress://site/architecture` and `gopress://skills/<name>`
- `resources/read` — reads live site architecture JSON or progressive-disclosure skill markdown

### Example MCP JSON-RPC Request (`curl`)

```bash
curl -s -X POST http://localhost:8080/wp-json/gopress/v1/mcp \
  -H "Content-Type: application/json" \
  -b cookies.txt \
  -d '{
    "jsonrpc": "2.0",
    "id": 1,
    "method": "tools/list",
    "params": {}
  }'
```

### Security Boundaries Enforced Across Both Built-In & MCP Calls

- **Path Jailing:** All filesystem tools resolve strictly inside `plugins/` and `themes/`. Path traversal (`..`), `.env`, `.git/`, `.key`, and `.pem` files are rejected before any disk read or write.
- **Static Unsafe-PHP Policy:** `fs_write_file` blocks dangerous primitives (`eval(`, `shell_exec(`, `passthru(`, `proc_open(`, `system(`) that violate GoPress OCap MicroVM design.
- **Secret Redaction:** Every tool output, final LLM response, and audit log entry passes through `security.RedactSecrets()`.
