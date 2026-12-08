# GoPress — Modern Admin Panel, Design System & 3-Mode AI Agent Plan

> **Status:** Architectural Plan for Review  
> **Pivot Scope:**
> 1. Fresh **2026 WordPress Admin** UX blending **Slack's navigation clarity & command speed** with **Asana's structured content workflows & tactile polish**.
> 2. Scalable **Design System & Modular UI Codebase** embedded into the single GoPress binary.
> 3. Progressive, general **WordPress Admin Infrastructure Port** (Menus, Settings API, Meta Boxes, Media, Block Editor, Revisions, `WP_List_Table`, `admin-ajax`, WP-Cron).
> 4. Built-in **3-Mode AI Agent** (**Mode 1: Site & Plugin Importer**, **Mode 2: Editor**, **Mode 3: Admin**) with strict capability boundaries, human-in-the-loop approvals, and SliceVM sandbox verification.

---

## 1. Visual Identity & Design System ("Slack + Asana + 2026 WordPress Kick")

### Aesthetic Direction
Instead of porting WordPress's 2013 `wp-admin` chrome verbatim, GoPress introduces a crisp, fast, 2026 editorial workspace that still feels unmistakably **WordPress** to seasoned users:

- **Slack-Inspired Navigation & Command Ergonomics:**
  - **Dual-Rail Left Shell:**
    - *Workspace Rail (52px):* Site switcher (multi-site ready), quick-switch between **Admin**, **Live Site**, **GoPress Inspector**, and the **AI Agent**.
    - *Section Sidebar (244px, collapsible):* Deep refined charcoal-indigo (`#181A20`) with crisp active pills, unread/pending badges (e.g., pending comments, draft count), grouped cleanly into **Workspace** (Dashboard, Content, Media, Comments), **Design & Extensions** (Appearance, Plugins, Plugin-Registered Screens), and **System** (Users, Settings, Sandbox & Health).
  - **Global `Cmd+K` / `Ctrl+K` Command Palette:** Instant jump to any Post, Page, Plugin, Setting, or AI Agent command without touching the mouse.
  - **Ambient Top Bar (48px):** Breadcrumbs, compact **Hello Dolly** ambient quote pill (honoring classic WP!), quick `+ New` button, and **AI Agent Mode Switcher** (`Importer` | `Editor` | `Admin`).
- **Asana-Inspired Content & Workflow Clarity:**
  - **Multi-View Content Surfaces:** Switch Posts & Pages seamlessly between **Table/List View** (WordPress DataViews style), **Board View** (Kanban columns: `Draft` → `Pending Review` → `Published` → `Scheduled`), and **Calendar View**.
  - **Slide-Over Detail Drawer:** Click any post, comment, or plugin to inspect/edit metadata, ACF custom fields, or SliceVM capabilities in a smooth right-hand drawer without losing your scroll position.
  - **Tactile Status Pills, Clean Whitespace, Subtle Elevation:** Warm-cool neutral canvas (`#F6F7F9`), crisp `#FFFFFF` cards with `1px solid #E5E7EB` hairline borders, soft focus rings, and zero visual clutter.
- **The 2026 WordPress Kick:**
  - **Editorial Indigo-Blue Accent (`#3858E9`)** paired with WordPress heritage blue (`#2271B1`) and subtle mint/emerald status tokens.
  - **Distraction-Free Block Writer:** Clean serif/sans editorial canvas saving 100% standard WordPress Gutenberg block HTML (`<!-- wp:paragraph -->...<!-- /wp:paragraph -->`).
  - **Zero-Friction Legacy Plugin Compatibility:** Transpiled PHP plugins registering classic WP screens (`add_menu_page`, `add_options_page`, `add_meta_box`) render inside a seamlessly themed **Plugin Surface** that maps classic `.wp-list-table`, `.form-table`, `.button-primary`, and `.notice` classes directly to GoPress design tokens!

### Design Tokens (`web/admin/src/design-system/tokens.css`)

| Token Group | Light Theme (Default) | Dark Theme (Optional Toggle) |
|---|---|---|
| **Canvas / Surface** | `--bg-canvas: #F6F7F9`, `--bg-surface: #FFFFFF`, `--bg-subtle: #F0F2F5` | `--bg-canvas: #0F1115`, `--bg-surface: #161920`, `--bg-subtle: #1E222B` |
| **Sidebar Rail** | `--bg-rail: #12141A`, `--bg-sidebar: #1A1D24`, `--text-sidebar: #D1D5DB` | `--bg-rail: #0B0D11`, `--bg-sidebar: #12151C`, `--text-sidebar: #D1D5DB` |
| **Brand Accent** | `--accent-primary: #3858E9`, `--accent-hover: #2744CC`, `--accent-soft: #EEF1FE` | `--accent-primary: #5B78F6`, `--accent-hover: #758EF8`, `--accent-soft: #1E2642` |
| **Semantic Status** | `--status-published: #10B981`, `--status-draft: #6B7280`, `--status-pending: #F59E0B`, `--status-danger: #EF4444`, `--status-sandbox: #0EA5E9` | Same hues tuned for AA/AAA contrast |
| **Typography** | UI: `Inter, system-ui, sans-serif`; Mono: `JetBrains Mono, monospace`; Editorial: `Newsreader / Georgia` | Same |
| **Spacing & Radius** | 4px base scale (`--sp-1`..`--sp-12`), `--radius-sm: 6px`, `--radius-md: 10px`, `--radius-lg: 14px`, `--radius-pill: 999px` | Same |
| **Motion** | `--ease-out: cubic-bezier(0.16, 1, 0.3, 1)`, 150ms hover / 220ms drawer transitions | Same |

### Shell Layout Diagram

```mermaid
flowchart LR
    subgraph Shell["GoPress 2026 Admin Shell"]
        Rail["Workspace Rail\n52px\n• Site Icon\n• Admin\n• Live Site\n• Inspector\n• AI Agent"]
        Sidebar["Slack-Style Sidebar\n244px\n• Cmd+K Search\n• Dashboard\n• Posts / Pages\n• Media / Comments\n• Appearance / Plugins\n• Dynamic Plugin Menus\n• Users / Settings"]
        subgraph MainCol["Main Workspace"]
            TopBar["Top Bar (48px): Breadcrumbs | Hello Dolly Pill | + New | AI Mode Switcher"]
            Canvas["Asana-Style Canvas\n(DataViews Table / Kanban Board / Block Editor / Settings / Plugin Frame)"]
        end
        Drawer["Right Collapsible Panel (380px)\n• AI Agent Copilot (Import / Editor / Admin)\n• OR Item Inspector / ACF Meta Drawer"]
    end
    Rail --- Sidebar --- MainCol --- Drawer
```

---

## 2. Frontend Architecture & Organized UI Codebase

**Recommended Stack: React 19 + TypeScript + Vite + CSS Modules + Design Tokens, embedded directly into the Go binary via `//go:embed`.**

Why this keeps tech debt near zero:
- **No more HTML-in-Go `fmt.Sprintf` strings** for complex interactive screens (Kanban, Block Editor, Media Grid, Command Palette, Streaming AI Chat + Diffs).
- **Single-binary deployment preserved:** `npm run build` outputs static assets to `web/admin/dist`, which Go serves cleanly under `/wp-admin/` via `embed.FS` (with zero Node runtime needed in production). During development, Vite HMR proxies API calls straight to GoPress `:8080`.
- **100% API-Driven:** Every Admin screen uses the **real WordPress REST API (`/wp-json/wp/v2/*`)** plus clean GoPress extensions (`/wp-json/gopress/v1/*` for SliceVM telemetry, transpilation, dynamic plugin menus, and the AI Agent).

### Modular Directory Structure

```text
web/admin/
├── package.json
├── vite.config.ts
├── tsconfig.json
└── src/
    ├── main.tsx
    ├── App.tsx                        # Router + Auth Guard + Shell layout
    ├── design-system/                 # Reusable, domain-agnostic UI primitives
    │   ├── tokens.css                 # Color, spacing, typography, elevation tokens
    │   ├── reset.css
    │   ├── primitives/
    │   │   ├── Button.tsx
    │   │   ├── Badge.tsx
    │   │   ├── Card.tsx
    │   │   ├── Input.tsx
    │   │   ├── Select.tsx
    │   │   ├── Tabs.tsx
    │   │   ├── Modal.tsx
    │   │   ├── Drawer.tsx             # Asana-style slide-over inspector
    │   │   ├── Toast.tsx
    │   │   └── EmptyState.tsx
    │   ├── patterns/
    │   │   ├── AppShell.tsx           # Slack dual-rail + TopBar + Right AI/Inspector pane
    │   │   ├── CommandPalette.tsx     # Cmd+K global launcher
    │   │   ├── DataTable.tsx          # Sortable, filterable WP DataViews table
    │   │   ├── KanbanBoard.tsx        # Asana-style status board for Posts/Pages
    │   │   └── DiffCard.tsx           # Before/After confirmation card for AI Agent
    │   └── index.ts
    ├── api/                           # Typed REST + SSE streaming clients
    │   ├── client.ts                  # Cookie + X-WP-Nonce auth wrapper
    │   ├── wpV2.ts                    # /wp-json/wp/v2/* (posts, pages, media, comments, users, settings)
    │   ├── gopress.ts                 # /wp-json/gopress/v1/* (menus, plugins, themes, transpile, traces)
    │   └── agent.ts                   # /wp-json/gopress/v1/agent/* (SSE streaming + tool approvals)
    └── features/                      # Cohesive feature modules (small, independent)
        ├── dashboard/                 # At a Glance, Activity Feed, Quick Draft, Sandbox Health
        ├── content/                   # Posts & Pages (List + Kanban + Calendar) + Block Editor + Revisions
        ├── media/                     # Drag-and-drop Media Library + Image metadata
        ├── comments/                  # Moderation queue + Akismet spam stats
        ├── appearance/                # Themes gallery + Menus builder + Template Hierarchy inspector
        ├── plugins/                   # Plugin manager + Upload & Transpile wizard + X-Ray report
        ├── plugin-host/               # Sandboxed host surface for PHP plugin admin screens
        ├── users/                     # Users, Roles & Capabilities matrix
        ├── settings/                  # General, Reading, Writing, Discussion, Permalinks
        └── agent/                     # Built-in 3-Mode AI Agent UI
            ├── AgentPanel.tsx         # Docked Slack-style copilot + Mode Switcher
            ├── ImporterWizard.tsx     # Mode 1: FTP/SFTP + DB migration pipeline UI
            ├── EditorCopilot.tsx      # Mode 2: Inline block drafting & ACF field assistant
            └── AdminCopilot.tsx       # Mode 3: Ops diagnostics + HITL approval cards
```

---

## 3. Porting WordPress Admin Infrastructure (General & Scalable)

To preserve our **zero cherry-picking** principle, we port WordPress's real underlying Admin subsystems in Go (`internal/admin/`, `internal/media/`, `internal/rest/`, `internal/cron/`) and `@gopress/wp-sdk` so **any** plugin or theme integrates automatically:

| Layer | WordPress Subsystem | General GoPress Implementation | Unlocks Automatically |
|---|---|---|---|
| **Tier 1 (Core Admin REST & Shell)** | Full `/wp-json/wp/v2/*` Write APIs | Add `POST`/`PUT`/`DELETE` to `posts`, `pages`, `comments`, `categories`, `tags`, `users`, `settings` with `X-WP-Nonce` + `current_user_can()` enforcement. | SPA Admin, Gutenberg, WP-CLI/external clients, AI Editor & Admin modes. |
| **Tier 2 (Menus & Admin Discovery)** | `admin_menu` Registry (`$menu`, `$submenu`) | Sync `add_menu_page`, `add_submenu_page`, `add_options_page`, `add_theme_page`, `add_plugins_page`, `add_management_page` from SliceVM into `/wp-json/gopress/v1/admin-menus`. | CF7, ACF, Akismet, Yoast, WooCommerce menus appear automatically in the sidebar! |
| **Tier 2 (Settings API)** | `register_setting`, `add_settings_section`, `add_settings_field`, `options.php` | Implement general `wp-admin/options.php` POST handler + Settings API rendering in `@gopress/wp-sdk` with `check_admin_referer()`. | Plugin settings pages save cleanly to `wp_options` with zero custom code. |
| **Tier 2 (Meta Boxes)** | `add_meta_box`, `do_meta_boxes`, `save_post` | Expose registered post meta boxes via `/wp-json/gopress/v1/metaboxes?post_id=N`; render them inside the Block Editor's right drawer and fire `save_post` on save! | **ACF Free** field groups, SEO boxes, and custom plugin metaboxes render natively in the editor! |
| **Tier 2 (Media Library)** | `wp_handle_upload`, `/wp-json/wp/v2/media`, Image Sizes | Strict MIME magic-byte allowlist (blocks `.php`/`.phtml`/SVG XSS), Go `image` thumbnail generation (`thumbnail`, `medium`, `large`), `attachment` post + `_wp_attachment_metadata` serialized PHP metadata. | Full drag-and-drop Media Library + Featured Images + Theme Custom Logos. |
| **Tier 2 (Revisions & Menus)** | `post_type='revision'`, `nav_menu` / `nav_menu_item` | Auto-create revisions on post update + visual diff drawer; full DB-backed WordPress Nav Menu editor (`wp_nav_menu` reads real DB menus!). | Real WordPress editing history & menu builder parity. |
| **Tier 3 (Legacy Plugin Admin Surface)** | `WP_List_Table`, `WP_Screen`, `get_current_screen()`, `admin-ajax.php`, `check_admin_referer` | Provide clean general shims for `WP_List_Table` + `WP_Screen` in `@gopress/wp-sdk`, wire `admin-ajax.php` bidirectional calls into SliceVM, and wrap rendered PHP admin screens in our design-system compatibility stylesheet. | Rich plugin admin UIs (CF7 Form Editor, ACF Field Group Builder, Akismet Stats) work inside the new UI! |
| **Tier 3 (Background Jobs)** | WP-Cron (`wp_schedule_event`, `wp_cron`) | Lightweight Go ticker (`internal/cron`) firing due events inside SliceVM with fuel/memory caps. | Scheduled posts, Akismet background checks, transient cleanup. |

---

## 4. Built-In 3-Mode AI Agent Architecture (`internal/agent/`)

### Core Agent Platform Design
The agent runs **inside GoPress Core (`internal/agent/`)**—NOT inside the untrusted plugin sandbox—so it can orchestrate Go tools, SliceVM builds, and REST APIs with **strict RBAC, mode-scoped tool allowlists, Human-in-the-Loop (HITL) approvals, and full audit logging**:

```mermaid
flowchart TB
    UI["Admin UI: Right Copilot Drawer / Importer Wizard\n(SSE Live Token + Tool Event Stream)"]
    Router["GoPress Agent Orchestrator (internal/agent)\n• Provider Adapter (Gemini / OpenAI / Anthropic / Ollama)\n• Strict Mode Policy Enforcer\n• HITL Approval Gate\n• Audit Logger + Secret Redactor"]

    subgraph M1["Mode 1: Importer Agent"]
        T1["FTP/SFTP Read-Only Client\nRemote DB Inspector & phpser-Safe Importer\nAST Transpiler & .cas Packer\nPreview Sandbox Verifier"]
    end

    subgraph M2["Mode 2: Editor Agent"]
        T2["Post/Block Reader & Drafter\nACF Meta Suggester\nMedia Library Picker\nSEO & Readability Checker"]
    end

    subgraph M3["Mode 3: Admin Agent"]
        T3["Site Health & SliceVM Telemetry\nPlugin/Theme Manager\nSettings & Comment Moderation\nParity & Route Verifier"]
    end

    UI <-->|"POST /agent/chat (SSE)\nPOST /agent/approve"| Router
    Router -->|"Mode == importer\n(cap: manage_options)"| M1
    Router -->|"Mode == editor\n(cap: edit_posts)"| M2
    Router -->|"Mode == admin\n(cap: manage_options)"| M3
```

### Security & Governance Model (Non-Negotiable)
1. **Strict Mode Tool Isolation:** A request in `editor` mode literally **cannot** see or invoke `importer` (FTP/DB) or `admin` (plugins/settings/users) tools—enforced server-side in Go before sending tool definitions to the LLM and again before tool execution.
2. **WordPress Capability Enforcement:** Every agent call executes under the authenticated `auth.User`:
   - `importer` mode requires `manage_options` + `install_plugins`.
   - `editor` mode requires `edit_posts` (and `publish_posts` to publish; otherwise saves as `draft`).
   - `admin` mode requires `manage_options`.
3. **Human-in-the-Loop (HITL) Approval Gates:**
   - **Tier A (Read-Only):** Runs automatically (inspect remote files, query site health, read posts, run transpiler X-Ray, preview diffs).
   - **Tier B (Scoped Draft / Preview):** Runs into isolated staging (`imports/<job-id>/` or post draft/suggestion card) and shows a visual **Accept / Reject** diff.
   - **Tier C (Mutating Live State):** Always pauses and emits a structured **Approval Card** in the UI (`Approve` / `Reject` signed with CSRF nonce) before modifying live DB options, activating plugins, switching themes, promoting an imported site, or deleting data.
4. **Zero-Trust Credential Handling (Importer Mode):**
   - FTP/SFTP and remote DB credentials are stored **strictly in ephemeral in-memory session vaults** (TTL 30 min, wiped on job completion), **NEVER** written to disk, database, or LLM prompt context, and immediately registered with `security.RedactSecrets` + SliceVM `--audit-egress`.
5. **Audit Trail:** Every agent session, tool call, approval decision, and error is logged in `wp_gopress_agent_audit` (redacted of secrets).

---

### Mode 1: Site & Plugin Importer Agent (`mode: "importer"`)
**Goal:** Give the agent an FTP/SFTP connection + remote MySQL/MariaDB connection (or `.sql` dump), and let it autonomously inventory, import, transpile, adapt, pack, and verify your entire WordPress site into GoPress!

**End-to-End Autonomous Pipeline:**
1. **Connect & Inventory (`remote_connect`, `remote_discover_wp`):**
   - Connects via **SFTP** (`pkg/sftp`), **FTPS** (TLS), or **FTP** (`jlaffaye/ftp`) + remote **MySQL/MariaDB** (with TLS support).
   - Reads `wp-config.php` (extracts `$table_prefix` only—strips DB credentials/salts before returning metadata to the LLM!).
   - Queries `wp_options` (`siteurl`, `home`, `template`, `stylesheet`, `active_plugins`) and lists installed themes, plugins, and `wp-content/uploads/`.
   - Presents an interactive **Migration Plan Card** (what will be imported, estimated sizes, potential complexity flags).
2. **Sync Content, Media & Database (`import_db_and_media`):**
   - Streams remote WordPress tables into a staging database/schema.
   - Runs **PHP-Serialization-Aware URL Search & Replace** powered by `internal/phpser` (re-serializing byte lengths `s:len:"..."` accurately so ACF, Elementor, widgets, and theme mods are never corrupted!).
   - Downloads `wp-content/uploads/`, active theme (+ parent theme if child theme!), and active plugins safely through `security.SafeJoin` into `imports/<job-id>/`.
3. **Transpile & Analyze (`transpile_and_xray`):**
   - Runs `gopress-transpile` on the imported theme + every active plugin.
   - Inspects the JSON `BundleReport` (clean AST %, parse errors, top unresolved WP/PHP calls, dynamic plugin shortcodes & REST routes).
4. **Autonomous Remediation (`inspect_source`, `propose_runtime_shim`, `create_local_theme_adapter`):**
   - If a theme or plugin hits an unresolved standard WP/PHP API or layout quirk, the agent reads the exact source lines, checks whether a general runtime/SDK helper or clean child-theme adapter is needed, writes it into the **staging workspace**, and re-runs `gopress-transpile`.
5. **Pack, Preview & Parity Verify (`pack_and_verify_preview`):**
   - Packs `imports/<job-id>/preview.cas` via `slice pack` and boots an ephemeral SliceVM preview sandbox.
   - Renders `/`, sample posts, sample pages, `/wp-json/wp/v2/posts`, checks CSS `<link>` status, shortcodes, and zero runtime errors.
   - Outputs a **Migration Readiness Scorecard** + live preview link.
6. **Promote to Live (HITL Approval):**
   - User reviews the scorecard and clicks **"Promote Imported Site to Live"** → atomically swaps active `.cas` bundle & DB config with instant rollback snapshot!

### Mode 2: Editor Agent (`mode: "editor"`)
**Goal:** Seamless editorial partner inside the Block Editor & Content workspace.

**Tools:**
- `get_editor_context` (current post title, Gutenberg blocks, ACF fields, categories/tags, status)
- `search_site_content` (find existing posts/pages for internal links and voice consistency)
- `propose_content_edit` (emits structured Gutenberg block patches / new sections / shortcode insertions like `[contact-form-7 ...]`)
- `propose_meta_updates` (populates ACF custom fields like `article_subtitle`, `reading_minutes`, excerpt, slug, categories, tags)
- `find_media` (searches local Media Library & generates accessible `alt` text)
- `audit_seo_and_readability` (heading hierarchy, reading time, link checks, meta description length)

### Mode 3: Admin Agent (`mode: "admin"`)
**Goal:** Operational & engineering copilot for site administrators.

**Tools:**
- `inspect_site_health` (DB stats, active theme/plugins, SliceVM isolate latency/fuel/memory, recent HTTP/hook/SQL traces)
- `inspect_transpiler_report` (read `bundles/report.json`, explain compatibility warnings)
- `manage_plugins` *(HITL gated for mutations)* — activate/deactivate plugins, trigger `gopress-transpile` `.cas` hot-rebuild
- `manage_themes` *(HITL gated for mutations)* — inspect template hierarchy for any URL, switch active theme
- `manage_settings` *(HITL gated for mutations)* — inspect/update `wp_options` (`blogname`, `blogdescription`, reading/permalink settings)
- `moderate_comments` *(HITL gated for bulk mutations)* — summarize pending/spam comments, approve/mark spam
- `manage_users` *(HITL gated for mutations)* — audit roles/capabilities (hard-blocks removing last administrator!)
- `verify_url_health` — fetch any site route, verify HTTP status, CSS loading, and hook waterfall

---

## 5. Phased Implementation Roadmap

### Phase A: Design System & React+Vite Admin Foundation
- Scaffold `web/admin/` (React 19 + TypeScript + Vite) + complete **Design System** (`tokens.css`, primitives, `AppShell` with Slack dual-rail + `Cmd+K` Command Palette + Asana `DataTable`/`KanbanBoard`/`Drawer`).
- Expand GoPress REST API (`/wp-json/wp/v2/*` full write CRUD + `/wp-json/gopress/v1/*` admin endpoints with `X-WP-Nonce` CSRF).
- Embed `web/admin/dist` into `bin/gopress.exe` via `//go:embed` (replacing raw HTML strings while keeping `/wp-login.php` seamless).
- **Exit Criteria:** Modern Slack+Asana+WP2026 `/wp-admin/` live for Dashboard (with Hello Dolly pill), Posts/Pages (List + Kanban + Slide-Over Drawer), Comments, Themes, Plugins, Users, and Settings — visually verified in Chrome!

### Phase B: Core WordPress Admin Infrastructure Port
- **Block Editor** (Gutenberg-compatible block writer + live preview + ACF Meta Box Inspector Drawer + Revisions history diff).
- **Media Library** (`/wp-json/wp/v2/media`, secure MIME magic-byte upload, Go thumbnail generation, `_wp_attachment_metadata`).
- **Dynamic Plugin Admin Bridge:** Sync `admin_menu` / `add_meta_box` / Settings API from SliceVM into the React sidebar & Plugin Surface + `WP_List_Table` / `WP_Screen` / `admin-ajax.php` shims.
- **Nav Menu Editor & WP-Cron Runner** (`internal/cron`).
- **Exit Criteria:** Creating/editing a post with Gutenberg blocks + uploaded image + ACF fields works end-to-end; Contact Form 7 & ACF admin menu entries appear dynamically in the sidebar.

### Phase C: Built-In AI Agent Core (`internal/agent/`) + Modes 2 & 3 (Editor + Admin)
- Build provider-agnostic LLM client (`internal/agent/provider`: Gemini, OpenAI, Anthropic, Ollama via env/BYOK settings UI — encrypted/redacted cleanly).
- Build Agent Orchestrator with SSE streaming, strict Mode-scoped Tool Registry, HITL Approval Gate, and `wp_gopress_agent_audit` table.
- Wire **Mode 2 (Editor Agent)** directly into the Block Editor (inline diffs + ACF/SEO suggestions) and **Mode 3 (Admin Agent)** into the global right-hand Copilot pane (Site Health, Plugin/Theme/Settings/Comments management with confirmation cards).
- Add comprehensive Go unit + mock-LLM security tests (verifying Mode 2 cannot call Mode 3/1 tools, unapproved mutations are blocked, secrets are redacted).

### Phase D: Mode 1 — Site & Plugin Importer Agent (FTP/SFTP + DB)
- Implement `internal/importer/` (`sftp`/`ftps`/`ftp` read-only connector, remote MySQL/MariaDB inspector & dumper, **`phpser`-aware serialized URL rewriter**, staged workspace jailing, ephemeral secret vault).
- Wire **Mode 1 (Importer Agent)** tools + Asana-style **Migration Pipeline Wizard UI** (`Connect → Inventory → Sync → Transpile & Pack → Auto-Verify → Promote Live`).
- Test end-to-end by importing our **live Docker PHP WordPress Oracle (`:8081` + MariaDB)** into a fresh GoPress instance automatically and verifying 100% parity!

### Phase E: Visual Polish, Security Audit & End-to-End Tests
- Full browser visual audit of Light/Dark themes, responsive layouts, all 3 AI modes, and legacy plugin admin screens.
- End-to-end security test suite (RBAC, CSRF `X-WP-Nonce`, SSRF, upload MIME polyglot rejection, agent mode-escape prevention, ephemeral FTP credential wipe).

---

## 6. Quick Decisions Before Starting Phase A

Please confirm or tweak these 3 choices so we build Phase A cleanly on the first shot:

1. **Frontend Stack:** Confirmed **React 19 + TypeScript + Vite + CSS Design Tokens** embedded into the single Go binary via `//go:embed`?
2. **Default Theme Appearance:** **Dark Slack-style Sidebar + Crisp Light Asana Canvas** as default (with a 1-click Full Dark Mode toggle)?
3. **AI Agent LLM Provider:** Build the provider-agnostic interface (`Gemini` / `OpenAI` / `Anthropic` / `Ollama`), with **Gemini** (or **OpenAI** / **local Ollama**) configured via env var or Settings UI — which provider do you want to test live with first?
