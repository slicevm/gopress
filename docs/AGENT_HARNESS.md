# GoPress AI Agent Harness (v2 — ACP + Full-Scope MCP + Staging Sandbox)

GoPress ships a production-grade **Dual-Engine AI Agent Harness** designed for real plugin/theme engineering, Gutenberg/FSE content authoring, and zero-trust WordPress site operations.

## Architecture Overview

1. **Pluggable Battle-Tested External Harnesses via ACP (Agent Client Protocol):**
   - Auto-detects installed open-source & frontier ACP harnesses on PATH: **`opencode acp`**, **`claude-code-acp`**, **`codex-acp`**, or any custom binary via `GOPRESS_ACP_CMD`.
   - Spawns the ACP harness inside a per-session jailed workspace, auto-injects GoPress's live **MCP server** (`?modes=<mode>`), translates ACP `session/request_permission` gates directly into GoPress's HITL approval queue, and streams all ACP updates live to the React 19 Admin SPA over SSE.
2. **Upgraded Zero-Dependency Native Go Harness:**
   - Native wire-format support for **Anthropic Messages API** (`ANTHROPIC_API_KEY`), **Google Gemini API** (`GEMINI_API_KEY` / `GOOGLE_API_KEY`), **OpenAI / OpenRouter** (`OPENAI_API_KEY`), local **Ollama**, plus a built-in deterministic copilot for zero-key testing.
   - Real-time **Server-Sent Events (`POST /wp-json/gopress/v1/agent/stream`)**, persistent multi-turn sessions (`<contentDir>/.gopress-agent/sessions/`), automatic context compaction, `PreToolUse`/`PostToolUse` hooks, and `DoomLoopDetector`.
3. **Isolated Staging Sandbox + Ephemeral SliceVM Test Runner:**
   - Coding agents edit multi-file PHP or Native TypeScript plugins freely inside `<contentDir>/.gopress-staging/<sessionID>/` (`staged: true`) without touching production `plugins/` or `themes/`.
   - **`workspace_checkpoint`**, **`workspace_diff`**, and **`workspace_rollback`** let the agent experiment safely and recover from regressions in milliseconds.
   - **`verify_transpile_and_pack`** (PHP → ES2022 → `.cas`), **`verify_pack_ts_plugin`** (`slice check` + `slice pack`), and **`verify_run_plugin_test`** (ephemeral zero-trust SliceVM MicroVM test execution with deterministic fuel & memory caps and deny-all network) close the autonomous build → test → fix loop.
   - **`stage_promote`** presents **ONE atomic HITL diff + verified test badge** card; clicking **Approve & Hot-Deploy** atomically writes files to live disk, packs `.cas` modules, hot-swaps warm SliceVM sandboxes via `SandboxManager`, and purges PageCache/MemoCache.

---

## Strict 4-Mode RBAC & Tool Matrix

| Mode | WP Capability | Capabilities & Tools |
| :--- | :--- | :--- |
| **Mode 1 · Importer** | `manage_options` | Ephemeral credential vault (`30m` TTL, zero disk persistence), `importer_inspect_remote`, `importer_sync_staging`, `importer_inspect_report`. |
| **Mode 2 · Editor & FSE** | `edit_posts` | `editor_list_posts`, `editor_get_post`, `editor_search_posts`, `editor_create_post` (HITL), `editor_propose_edit` (HITL), `editor_manage_terms`, `editor_list_media`, `editor_read_theme_json`, `editor_propose_theme_json_edit` (HITL), `editor_read_fse_template`, `editor_propose_fse_template_edit` (HITL). Strictly blocked from plugins/settings/code tools. |
| **Mode 3 · Admin Ops** | `manage_options` | `admin_site_health`, `admin_transpiler_xray`, `admin_xray_traces`, `admin_list_plugins`, `admin_toggle_plugin` (HITL), `admin_update_ocap_policy` (HITL), `admin_purge_caches`, `admin_list_users`, `admin_update_setting` (HITL). |
| **Mode 4 · Developer** | `manage_options` | `site_inspect_architecture`, `site_read_skill`, `fs_list_tree`, `fs_grep`, `fs_read_file`, `fs_write_file`, `fs_edit_file`, `fs_delete_file`, `fs_move_file`, `workspace_checkpoint`, `workspace_diff`, `workspace_rollback`, `stage_promote` (HITL), `verify_transpile_and_pack`, `verify_pack_ts_plugin`, `verify_run_plugin_test`, `verify_http_route`, `admin_transpiler_xray`. |

---

## Connecting External Harnesses via MCP

GoPress exposes a full-scope **Model Context Protocol (MCP) JSON-RPC 2.0** server at:

```text
POST http://localhost:8080/wp-json/gopress/v1/mcp
```

- Automatically enforces WordPress RBAC: `editor` accounts only see `editor_*` tools; `administrator` accounts see all 4 domains (or narrow scope via `?modes=developer,editor`).
- Supports `initialize`, `tools/list`, `tools/call`, `resources/list`, `resources/read`, `prompts/list`, and `prompts/get`.

### Stdio Bridge (`gopress-mcp`) for OpenCode, Claude Code, Codex CLI & Cursor

Build the tiny Go stdio bridge once:

```bash
go build -o bin/gopress-mcp ./cmd/gopress-mcp
```

Add to your harness MCP config (or click **Copy MCP** inside the GoPress Admin SPA Agent Drawer):

```json
{
  "mcpServers": {
    "gopress": {
      "command": "gopress-mcp",
      "args": ["--url", "http://localhost:8080/wp-json/gopress/v1/mcp"],
      "env": {
        "GOPRESS_USER": "admin",
        "GOPRESS_APP_PASSWORD": "<your-wp-application-password>"
      }
    }
  }
}
```

### Using OpenCode / Claude Code / Codex Directly Inside GoPress Admin SPA (ACP)

1. Install any ACP-compatible harness (e.g., `opencode` — GoPress automatically runs `opencode acp`) or set `GOPRESS_ACP_CMD="<binary> <args>"`.
2. Open the **GoPress AI Agent** drawer in `/wp-admin/` and choose your harness from the **Engine Selector** dropdown.
3. GoPress streams all tool calls, test results, HITL permission cards, and assistant responses live over `POST /wp-json/gopress/v1/agent/stream`.

---

## REST API Reference

| Endpoint | Method | Purpose |
| :--- | :--- | :--- |
| `/wp-json/gopress/v1/agent/stream` | `POST` | Live SSE streaming turn (`session`, `token`, `tool_start`, `tool_done`, `test_result`, `approval_required`, `done`, `error`). |
| `/wp-json/gopress/v1/agent/chat` | `POST` | Synchronous JSON turn (backwards-compatible wrapper over the streaming engine). |
| `/wp-json/gopress/v1/agent/approve` | `POST` | Approve or reject a HITL `PendingApproval` card (`stage_promote`, `editor_create_post`, `admin_update_ocap_policy`, etc.). |
| `/wp-json/gopress/v1/agent/harnesses` | `GET` | Discover available Native & ACP harnesses plus ready-to-copy `gopress-mcp` config. |
| `/wp-json/gopress/v1/agent/sessions` | `GET` | List persisted multi-turn sessions for the current user. |
| `/wp-json/gopress/v1/agent/sessions/:id` | `DELETE` | Delete a session and clean up its staging workspace. |
| `/wp-json/gopress/v1/agent/staging/rollback` | `POST` | Roll back a session's staging workspace to a checkpoint or `live`. |
| `/wp-json/gopress/v1/agent/skills` | `GET` | List progressive-disclosure GoPress engineering skills. |
| `/wp-json/gopress/v1/agent/audit` | `GET` | View secret-redacted agent tool audit log. |
| `/wp-json/gopress/v1/mcp` | `POST` | Full-scope RBAC-enforced MCP JSON-RPC 2.0 server. |
