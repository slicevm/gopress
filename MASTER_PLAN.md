# GoPress — Master Architecture & POC Implementation Plan

> **Status:** Approved & In Implementation  
> **Project:** GoPress (WordPress-Compatible Backend in Go + PHP-to-SliceVM Transpiler)  
> **Scope:** Proof of Concept (POC) — Full WordPress Execution Cycle, Dynamic Transpiled Themes & Plugins, Side-by-Side Parity Showcase

---

## 0. Non-Negotiable Engineering Principles

Every commit in GoPress must adhere to these five pillars:

1. **Zero Cherry-Picking / General Solutions Only:** Never add plugin-specific or theme-specific branches (`if plugin == "contact-form-7"`, `if theme == "twentytwentyone"`, etc.) in GoPress Core, the transpiler, or the runtime. When any theme or plugin surfaces a gap, implement the **general WordPress API, hook contract, or PHP language semantic** so every plugin/theme using that pattern works automatically.
2. **Security-First From Day One (Go + SliceVM):**
   - **Go Core:** Parameterized SQL everywhere (`$wpdb->prepare` + safe query builder), safe `phpser` unserializer (blocks object-injection gadget chains), constant-time auth/HMAC/nonce verification, strict path canonicalization/jail on template & VFS access, SSRF private-IP blocking on `wp_remote_*`, security headers, zero `exec`/shell paths.
   - **SliceVM Sandbox:** Default-deny capability manifest per plugin/theme (`allow_read` scoped to own paths, explicit `allow_net` domain allowlists, zero `allow_exec`), SES frozen primordials, per-request CPU fuel & heap caps, egress DLP secret redaction, and sub-5µs stateful rollback preventing cross-request state leaks.
3. **Small, Modular, Low-Tech-Debt Codebase:** Focused Go packages with crisp interfaces, small files (target <300 LOC), zero circular imports, table-driven tests, and `go vet` clean.
4. **Comprehensive Automated Testing:** Unit tests, security/abuse tests, golden PHP→TS transpiler tests, runtime isolation tests, and side-by-side differential parity tests against real PHP WordPress.
5. **Continuous Progress Documentation:** Every phase, architectural decision, test result, and compatibility finding is recorded in [PROGRESS.md](PROGRESS.md).

---

## 1. Executive Summary & Architectural Assessment

### What I Think About This Idea
This is an ambitious, genuinely compelling architecture. Re-implementing WordPress's core execution cycle in Go while isolating third-party themes and plugins inside **SliceVM (`slicevm.com`)** solves WordPress's three biggest historical weaknesses simultaneously:

1. **Cold-Boot Overhead per Request:** Traditional PHP WordPress re-evaluates hundreds of PHP files (core + every active plugin + theme) on every HTTP request. With Go handling the core engine and SliceVM holding **pre-booted `.cas` snapshots**, per-request overhead drops from tens of milliseconds to microseconds while preserving PHP's **shared-nothing per-request isolation** (via SliceVM's sub-5µs stateful checkpoints/rollbacks).
2. **Security & Multi-Tenancy:** Traditional WP plugins run with full OS/filesystem/network privileges inside the web server process. SliceVM runs transpiled plugins inside capability-sandboxed SES isolates (`allow_net`, `allow_read`, CPU fuel limits, heap cages, SSRF/DLP protection).
3. **Ecosystem Compatibility Without Rewriting the World:** Rather than asking developers to rewrite 60,000 plugins in Go, transpiling PHP ASTs into packed runtime modules lets existing themes and plugins run dynamically against a Go-native WordPress core.

### The Core Engineering Reality (Being Honest Upfront)
Achieving **100% fidelity to the WordPress execution cycle** in Go is very achievable for a POC. The real engineering frontier is **PHP language semantics** (dynamic arrays with copy-on-write, pass-by-reference `&$x`, `global` state, `ob_start()` output buffering, magic methods `__get`/`__call`, dynamic `require_once`) and **re-entrant Go ↔ Plugin hook calls** (Go calls a plugin hook → plugin calls `WP_Query` in Go → Go fires `pre_get_posts` back into another plugin).

This master plan is designed specifically to tackle those hard parts cleanly from day one, avoiding dead ends.

---

## 2. Core Architectural Decisions

### Decision 1: SliceVM Target — **TypeScript vs. WebAssembly (WASM)**

**Verdict: Transpile PHP → TypeScript (packed into SliceVM `.cas` bundles), and reserve WASM strictly for optional native C-extension polyfills.**

| Dimension | PHP → TypeScript (SliceVM Native) | PHP → Go/Rust → WASM |
|---|---|---|
| **Language Semantics Match** | **High.** JS/TS natively supports dynamic typing, closures, insertion-ordered `Map` (matches PHP `array`), `Proxy` (matches `__get`/`__set`/`__call`), template literals (matches inline HTML/PHP), and dynamic dispatch. | **Poor.** Static typing forces boxing every PHP value into a heavy dynamic `PhpVal` interpreter inside WASM, erasing static-typing benefits. |
| **SliceVM Integration** | **First-class.** SliceVM is purpose-built for TS/JS: ~1 µs cold starts, `.cas` content-addressable packing (`slice pack`), SES compartments, and <5 µs state checkpoints/rollbacks. | **Secondary.** Running Go-compiled WASM incurs multi-MB binaries per plugin, GC overhead, and heavy serialization across WASM linear memory on every WP hook call. |
| **Build & Dynamic Load Speed** | **Milliseconds.** Transpile PHP → TS → `.cas` bundle dynamically on plugin upload/activation. | **Seconds–Minutes.** Requires invoking a full Go/TinyGo/Rust compiler toolchain per plugin. |
| **Debuggability** | **Excellent.** Emitted TS is human-readable with source maps back to original `.php` lines. | **Painful.** Debugging transpiled-PHP-inside-WASM stack traces is extremely hard. |
| **Where WASM Still Wins** | N/A | Heavy C-extension parity if needed later (e.g., `PCRE2` exact regex, `libxml2`/`DOMDocument`, `GD` image processing) — loadable *inside* SliceVM via its WebAssembly support or handled in Go core. |

**Bottom Line:** Compiling PHP into clean TypeScript + a compact runtime library (`@gopress/php-rt`) + WordPress SDK bridge (`@gopress/wp-sdk`) packed into a single SliceVM `.cas` bundle is **10× simpler, faster to build, and far more compatible** with real-world WordPress plugins than targeting WASM.

---

### Decision 2: PHP AST Parser & Transpilation Pipeline

**Verdict: Use `nikic/PHP-Parser` v5 as the primary AST frontend feeding a Go-native IR & TypeScript Codegen engine, behind a swappable `Parser` interface.**

Why a two-stage pipeline (`PHP AST → Canonical JSON → Go Transpiler → TypeScript → Slice CAS`)?
1. **Zero Parser Bugs on Real Plugins:** `nikic/PHP-Parser` v5 is the undisputed industry standard (powers Rector and PHPStan), supporting 100% of PHP 7.0 through PHP 8.4 syntax, and ships with built-in `NameResolver` (resolves `namespace`, `use`, aliases, and relative class names automatically) and comment/docblock preservation. PHP 8.4 + Composer are already installed in this workspace.
2. **Transpiler Core Stays in Go:** All semantic analysis, reference-escape analysis, built-in function rewriting, WP API call detection, TypeScript emission, diagnostics reporting, and `.cas` orchestration live cleanly in Go (`cmd/gopress-transpile`).
3. **Future Zero-PHP Standalone Mode:** Because the Go transpiler consumes an internal IR, we can later swap in `VKCOM/php-parser` (Go-native) or `Mago` (Rust) as an alternative parser backend without rewriting the code generator.

```
┌──────────────────┐   nikic/PHP-Parser v5   ┌───────────────────┐   Go Transpiler   ┌──────────────────┐   slice pack   ┌────────────────┐
│ WP Plugin / Theme│ ──────────────────────► │ Normalized AST    │ ────────────────► │ TypeScript +     │ ─────────────► │ Precompiled    │
│ (.php, .json,    │   (NameResolver +       │ (Canonical JSON)  │  • PHP stdlib map │ Source Maps +    │  + @gopress/rt │ SliceVM .cas   │
│  templates)      │    Docblocks + Spans)   │                   │  • Ref analysis   │ manifest.json    │                │ Bundle         │
└──────────────────┘                         └───────────────────┘  • HTML->echo()   └──────────────────┘                └────────────────┘
                                                                    • Compat Report
```

---

### Decision 3: Go Core ↔ SliceVM Bridge & Sync vs. Async Execution

This is the most subtle architectural detail in the entire project.

**The Trap ("Colored Functions" in JS):**
PHP is 100% synchronous (`$x = get_option('siteurl');`). In JavaScript, if host calls to Go are `async` (`await wp.get_option(...)`), every PHP function that might transitively call a WP function becomes `async`. Worse, JavaScript **`Proxy` traps** (`__get`, `__set`, `__isset`) and **`toString()` / `Symbol.toPrimitive`** (`__toString`) **cannot be `async`**.

**How We Solve This Cleanly (3-Tier Bridge):**

1. **Tier 1 — In-Isolate Pure Runtime (`@gopress/php-rt` + `@gopress/wp-sdk`):**
   - Pure PHP stdlib functions (`strlen`, `explode`, `preg_match`, `array_merge`, `sprintf`, `json_encode`, `htmlspecialchars`, etc.) and pure WordPress helpers (`esc_html`, `esc_attr`, `esc_url`, `wp_parse_args`, `sanitize_title`, `trailingslashit`, `add_action`/`add_filter` registration) execute **locally inside SliceVM** with zero IPC crossings.
   - **Smart Hook Short-Circuiting:** During boot, SliceVM registers all plugin/theme hook tags with Go Core. When Go Core fires `apply_filters('foo', $val)` and no plugin/theme subscribed to `'foo'`, Go skips SliceVM completely.

2. **Tier 2 — Pre-Seeded Request Snapshot (Zero-IPC Fast Path for Hot Reads):**
   - Before invoking a request inside SliceVM, Go Core passes the compact request context (autoloaded `wp_options`, current `WP_User`, current `WP_Query`/`$post`, superglobals `$_GET`/`$_POST`/`$_COOKIE`/`$_SERVER`, active query vars) directly into the isolate's virtual memory / `Slice.kv`.
   - Reads like `get_option('blogname')`, `is_singular()`, `get_the_ID()`, `current_user_can()` resolve in nanoseconds without crossing the process boundary!

3. **Tier 3 — Synchronous Host Extension Bridge (Go ↔ SliceVM Worker Pool):**
   - For dynamic writes, uncached DB queries (`$wpdb->get_results`), `WP_Query` execution, `wp_remote_post`, `wp_mail`, and re-entrant `do_action`/`apply_filters` callbacks back into Go:
   - **Recommended Implementation (Rust `gopress-slice-host`):** Because SliceVM exposes native Rust embedding crates (`slice-engine`, `slice-cas`, `slice-sandbox`) with capability-gated host extensions (`Slice.ext.gopress.*`) and **Rust/Cargo is already available in this environment**, we build a small (~400 LOC) Rust worker daemon (`runtime/slice-host`) that embeds SliceVM, manages a warm pool of pre-booted isolates with sub-5µs checkpoint/rollback, and exposes **synchronous `Slice.ext.gopress.call(op, payload)`** backed by a persistent duplex local socket/pipe to GoPress Core.
   - **Fallback / Quick-Bootstrap Mode:** While building Phase 1–2, we also define a clean `RuntimeExecutor` Go interface so we can test immediately against `npx @slicevm/cli` (or an embedded JS runner for fast `go test` unit runs) before turning on full SliceVM Rust host checkpoints.

> **Why this hybrid is a superpower:**
> - **Go** owns HTTP, routing, DB, SQL, auth, REST API, caching, core WP objects, and orchestration.
> - **SliceVM** owns untrusted transpiled PHP (themes & plugins), sandboxing, `.cas` packing, and warm checkpoint/rollback pools.
> - **No `async` coloring nightmare** on PHP transpilation, and **re-entrant Go ↔ Plugin ↔ Go hooks** work naturally!

---

### Decision 4: GoPress Core Engine & Database Strategy

**Verdict: 100% Native WordPress MySQL/MariaDB Schema as Canonical Target + Pure-Go SQLite Mode for Instant Local Testing.**

- **Canonical Storage (MariaDB 11 / MySQL 8 via Docker):**
  - Uses the **exact 12 native WordPress tables** (`wp_posts`, `wp_postmeta`, `wp_options`, `wp_users`, `wp_usermeta`, `wp_terms`, `wp_term_taxonomy`, `wp_term_relationships`, `wp_termmeta`, `wp_comments`, `wp_commentmeta`, `wp_links`) plus any plugin-created tables (`dbDelta`).
  - Why? This lets **real PHP WordPress** and **GoPress** point at the **exact same database** simultaneously for 1-to-1 parity testing!
- **Embedded Fast-Test Mode (SQLite via `modernc.org/sqlite`):**
  - Translates simple WP schema/queries (similar to WordPress's official SQLite drop-in) so `go test ./...` runs in <2 seconds with zero Docker dependency.
- **Native PHP Serialization Codec in Go (`internal/phpser`):**
  - WordPress stores `active_plugins`, `rewrite_rules`, `wp_user_roles`, `wp_capabilities`, widget configs, and ACF/CF7 metadata using PHP `serialize()` format (`a:2:{i:0;s:19:"akismet/akismet.php";...}`).
  - GoPress will include a 100% faithful PHP `serialize`/`unserialize` encoder/decoder (supporting ordered maps, typed scalars, `stdClass`/object tags, references `R:`/`r:`).
- **WordPress Auth & Cookie Parity (`internal/auth`):**
  - Support both legacy `phpass` (`$P$B...`) and modern WordPress 6.8+ `bcrypt` (`$wp$2y$...`) password verification.
  - Implement exact `wp_hash()` / `wordpress_logged_in_*` cookie signing & nonce (`wp_create_nonce` / `wp_verify_nonce`) algorithms using `wp-config` salts.

---

### Decision 5: PHP Runtime Semantics Fidelity (`@gopress/php-rt`)

To make real-world plugins actually run (not just toy scripts), the transpiler + TypeScript runtime must handle PHP's signature quirks systematically:

| PHP Feature | Transpilation / Runtime Strategy |
|---|---|
| **PHP `array` (List + Ordered Map + Copy-on-Write)** | Dedicated `PhpArray` class backed by JS `Map<string \| number, any>` with auto-increment integer key tracking, PHP key-casting (`"1"` → `1`), and explicit `.clone()` on value assignment / pass-by-value when mutated. |
| **Pass-by-Reference (`&$x`) & `global $post`** | AST pass marks reference-taken variables/params and wraps them in a lightweight `Ref<T>` box (`{ get v(), set v() }`). `global $x` binds to `$ctx.globals.ref("x")`. |
| **Weak Typing & Truthiness** | Helper ops (`phpBool`, `phpEq`, `phpAdd`, `phpConcat`) preserving PHP quirks (`"0"` is falsy, `"12" + 3 === 15`, `"a" . "b" === "ab"`). Strict operators (`===`, `!==`) emit native JS `===`/`!==`. |
| **Inline HTML & Output Buffering** | Inline HTML outside `<?php ... ?>` compiles to `$ctx.echo("...")`. Full nested stack for `ob_start`, `ob_get_contents`, `ob_get_clean`, `ob_end_clean`, `ob_end_flush`. |
| **Dynamic `include` / `require_once`** | Resolved statically at transpile time against the plugin/theme VFS table into module registry lookups (`$ctx.requireOnce("akismet/class.akismet.php")`), supporting conditional includes & variable paths! |
| **Classes, Traits, Magic Methods** | ES6 classes + trait method flattening at transpile time + JS `Proxy` wrapper ONLY on classes defining `__get`, `__set`, `__isset`, `__unset`, or `__call`. |
| **Constants & Conditional Definitions** | `define('FOO', 1)` / `defined('FOO')` via `$ctx.constants`; `if (!function_exists('foo'))` via `$ctx.defineFn('foo', ...)` so pluggable WP functions and child themes work naturally. |
| **PHP Stdlib Shims** | Prioritized stdlib coverage in `@gopress/php-rt`: `string`, `array`, `pcre` (`preg_match`/`preg_replace_callback`), `date/time` (`DateTime`, `strtotime`), `json`, `url`, `hash/crypto`, `serialize`, `filesystem` (mapped to SliceVM virtual FS), `spl`. |

---

## 3. System Architecture & 100% WordPress Execution Cycle

### High-Level Architecture

```mermaid
flowchart TB
    Client["Browser / API Client / Parity Harness"]

    subgraph GoPress["GoPress Core Server (Go)"]
        HTTP["HTTP Router & Middleware\n(wp-login, wp-admin, wp-json, front)"]
        Lifecycle["WP Execution Lifecycle Engine\n(muplugins -> plugins -> theme -> init -> wp -> template)"]
        Hooks["Dual Hook Registry\n(Go Callbacks + SliceVM Hook Manifest)"]
        CoreAPIs["WP Core Subsystems\n(WP_Rewrite, WP_Query, WP_REST_Server,\nWP_Scripts/Styles, Auth/Nonces, Shortcodes, Blocks)"]
        WPDB["wpdb + Query Builder\n+ Object Cache + PHP Serializer"]
        Bridge["Bridge Manager\n(Pool Router + Re-entrant RPC)"]
    end

    subgraph SlicePool["SliceVM Worker Pool (Warm Pre-Booted Isolates)"]
        CAS["Precompiled .cas Bundle\n(@gopress/php-rt + @gopress/wp-sdk +\nTranspiled Plugins + Active Theme)"]
        Checkpoint["Warm Post-Boot Snapshot\n(Active Plugins + functions.php Loaded)"]
        Iso1["Request Isolate #1\n(Sub-5us Rollback / Per-Request Globals)"]
        Iso2["Request Isolate #2\n(Capability-Sandboxed SES Realm)"]
        CAS --> Checkpoint
        Checkpoint --> Iso1
        Checkpoint --> Iso2
    end

    DB[("MariaDB / MySQL\n(Native WP Schema)\nor SQLite (Test Mode)")]

    Client --> HTTP
    HTTP --> Lifecycle
    Lifecycle <--> Hooks
    Lifecycle <--> CoreAPIs
    CoreAPIs <--> WPDB
    WPDB <--> DB
    Hooks <--> Bridge
    CoreAPIs <--> Bridge
    Bridge <--> Iso1
    Bridge <--> Iso2
```

### Complete WordPress Execution Cycle (Mirrored Stage-by-Stage)

GoPress reproduces the exact WordPress lifecycle (`index.php` → `wp-blog-header.php` → `wp-load.php` → `wp-settings.php` → `wp()` → `template-loader.php`):

| Phase | WordPress File / Stage | GoPress Execution | Hooks Fired (in exact order) |
|---|---|---|---|
| **0. Boot (Once at Startup / Snapshot)** | `wp-config.php`, `wp-settings.php` | Load config/salts, connect DB, load autoloaded `wp_options`, load active plugins & theme `functions.php` into SliceVM, record hook manifest, **take SliceVM warm checkpoint**. | `muplugins_loaded` → `plugins_loaded` → `sanitize_comment_cookies` → `setup_theme` → `after_setup_theme` |
| **1. Request Init** | `init` / `wp_loaded` | Restore SliceVM isolate from warm checkpoint (clean globals/OB/request state), authenticate user cookies, initialize post types/taxonomies/rewrite rules, fire request-level init hooks. | `init` → `widgets_init` → `register_sidebar` → `wp_loaded` |
| **2. Routing & Parse** | `WP::main()` (`parse_request`) | Match URL against `WP_Rewrite` rules. Route `/wp-json/*` → `WP_REST_Server`, `/wp-admin/admin-ajax.php` → AJAX handler, `/wp-login.php` → Auth handler, `/wp-admin/*` → Admin router, else Frontend. | `parse_request` → `send_headers` → `parse_query` → `pre_get_posts` |
| **3. Main Query** | `WP_Query::get_posts()` | Build & execute SQL (posts, meta_query, tax_query, pagination, sticky posts), hydrate `WP_Post` objects, run query filters. | `posts_where` → `posts_join` → `posts_orderby` → `posts_results` → `the_posts` → `wp` |
| **4. Template Resolution** | `template-loader.php` | Resolve classic Template Hierarchy (`front-page.php`, `single-{type}.php`, `page-{slug}.php`, `archive.php`, `search.php`, `404.php`, `index.php`) **or** Block Theme (`theme.json` + `templates/*.html`). | `template_redirect` → `template_include` |
| **5. Render & Assets** | Theme Template + The Loop | Execute resolved template in SliceVM (`get_header`, `while(have_posts())`, `the_title`, `the_content`, `do_blocks`, `do_shortcode`, `get_footer`), emit enqueued CSS/JS via `wp_head`/`wp_footer`. | `wp_enqueue_scripts` → `wp_head` → `loop_start` → `the_post` → `the_title` → `the_content` → `loop_end` → `wp_footer` |
| **6. Teardown** | `shutdown` | Flush output buffer + headers to HTTP response, run shutdown hooks, rollback/recycle SliceVM isolate to warm checkpoint. | `shutdown` |

---

## 4. Proposed Repository Structure

```text
gopress/
├── MASTER_PLAN.md                 # This master plan
├── .gitignore                     # Ignores reference/wordpress, build artifacts, .env, tmp DBs
├── go.mod / go.sum                # GoPress module (Go 1.26)
├── Makefile / Taskfile.yml        # One-command build, transpile, test, showcase
│
├── cmd/
│   ├── gopress/                   # Main GoPress HTTP server binary
│   └── gopress-transpile/         # CLI tool: transpile WP theme/plugin -> TS + .cas + report
│
├── internal/                      # GoPress Core Engine (WordPress in Go)
│   ├── config/                    # wp-config loader, constants, salts
│   ├── db/                        # wpdb abstraction (MySQL/MariaDB + SQLite), dbDelta, prepare()
│   ├── phpser/                    # 100% faithful PHP serialize() / unserialize()
│   ├── hooks/                     # WordPress action/filter engine + SliceVM dispatch
│   ├── lifecycle/                 # Exact wp-settings -> wp() -> template-loader orchestrator
│   ├── options/                   # wp_options + autoload cache + transients
│   ├── query/                     # WP_Query, WP_Post, WP_Term, WP_Comment, Meta/Tax query SQL
│   ├── rewrite/                   # WP_Rewrite permalink & URL parser
│   ├── auth/                      # WP_User, roles/caps, phpass+bcrypt, cookies, nonces
│   ├── rest/                      # WP_REST_Server (/wp-json/wp/v2/* + plugin route registration)
│   ├── template/                  # Template Hierarchy + Block Theme (theme.json / templates/*.html)
│   ├── content/                   # Shortcodes, wpautop, wptexturize, core Gutenberg block renderer
│   ├── assets/                    # WP_Scripts & WP_Styles dependency resolver
│   ├── admin/                     # wp-login, admin-ajax, Settings API, admin menu & notices
│   ├── httpapi/                   # wp_remote_get/post + wp_mail (Mailpit capture in dev)
│   └── runtime/                   # RuntimeExecutor interface + SliceVM worker pool client
│
├── transpiler/                    # PHP -> TypeScript Transpiler (Go)
│   ├── astbridge/                 # Invokes nikic/PHP-Parser v5 -> Canonical JSON AST
│   ├── ir/                        # Normalized AST/IR + Pass-by-ref & Scope Analyzer
│   ├── codegen/                   # TypeScript emitter + source maps + module registry
│   ├── rewriter/                  # PHP stdlib & WP core API call classifier
│   ├── packer/                    # Packs TS + @gopress/rt + assets -> SliceVM .cas bundle
│   └── report/                    # Compatibility analyzer (coverage %, unsupported features)
│
├── tools/
│   └── php-ast-dump/              # Minimal Composer project wrapping nikic/PHP-Parser v5
│
├── runtime/
│   ├── php-rt/                    # @gopress/php-rt (TypeScript): PhpArray, Ref, OB, PHP stdlib
│   ├── wp-sdk/                    # @gopress/wp-sdk (TypeScript): WP template tags & host bridge
│   └── slice-host/                # Thin Rust daemon embedding SliceVM crates + sync host ext
│
├── reference/                     # (gitignored) Downloaded latest WordPress + target plugins/themes
│   ├── wordpress/                 # Official latest WordPress core (source of truth)
│   ├── plugins/                   # Downloaded target plugins (CF7, ACF, etc.)
│   └── themes/                    # Downloaded target classic & block themes
│
├── env/                           # Showcase & Parity Test Environment
│   ├── docker-compose.yml         # MariaDB + Official PHP WordPress (:8081) + GoPress (:8080) + Mailpit
│   ├── seed/                      # Reproducible DB seed (posts, pages, menus, CF7 form, ACF fields)
│   └── showcase/                  # Side-by-side diff UI & execution trace waterfall
│
└── tests/
    ├── unit/                      # GoPress core + PHP serializer + transpiler unit tests
    ├── transpiler/                # Golden PHP -> TS fixture tests
    └── parity/                    # Automated differential test suite (PHP WP :8081 vs GoPress :8080)
```

---

## 5. POC Target Selection (Theme + Plugins)

To thoroughly stress-test both the **GoPress Core** and the **PHP→SliceVM Transpiler**, we select a progressive compatibility ladder:

### Themes
1. **Primary Classic PHP Theme — `Twenty Twenty-One` (or `Underscores (_s)`):**
   - Exercises the full PHP template transpiler: `functions.php`, `header.php`, `footer.php`, `index.php`, `single.php`, `page.php`, `archive.php`, `search.php`, `404.php`, `comments.php`, `get_template_part()`, The Loop, `wp_nav_menu()`, `wp_enqueue_style/script`, `dynamic_sidebar()`.
2. **Bundled Latest Default Block Theme (from downloaded latest WordPress, e.g., `Twenty Twenty-Five` / `Ipsum`):**
   - Exercises GoPress's native Block Theme loader (`theme.json`, `templates/*.html`, `parts/*.html`) + transpiled PHP block patterns (`patterns/*.php`) and `functions.php`.

### Included WordPress Plugins
1. **Hello Dolly** *(Level 0 — Smoke Test)*:
   - Single-file plugin, `add_action('admin_notices')`, `add_action('admin_head')`, string/array stdlib, `esc_html`, `wptexturize`.
2. **Akismet Anti-Spam** *(Level 1 — Core Plugin Mechanics)*:
   - Multi-file OOP classes & static methods, `get_option`/`update_option`, comment pipeline hooks (`preprocess_comment`, `comment_post`), outbound HTTP via `wp_remote_post` (tests SliceVM egress capability rules!), nonces, admin settings page, WP-Cron scheduling.

### 2 Well-Used & Challenging Real-World Plugins
3. **Contact Form 7 (`contact-form-7`)** *(Level 2 — 10M+ installs)*:
   - **Why it's a great challenge:** Custom Post Types (`wpcf7_contact_form`), complex Shortcode & custom form-tag regex parser (`preg_replace_callback`), custom REST API route registration (`/wp-json/contact-form-7/v1/contact-forms/{id}/feedback`), JSON AJAX submission & validation, `wp_mail()` delivery pipeline, `wp_localize_script`, i18n (`__`, `_x`), heavy OOP & singleton classes.
4. **Advanced Custom Fields — ACF Free (`advanced-custom-fields`)** *(Level 3 — 2M+ installs)*:
   - **Why it's a great challenge:** Cross-boundary **plugin-to-theme API calls** (`get_field()`, `the_field()`, `have_rows()` called directly from the transpiled theme!), Custom Post Types (`acf-field-group`, `acf-field`), complex serialized `postmeta`, dynamic `require_once` class loading, admin metabox hooks, `WP_Query` `meta_query` integration, and JSON sync (`acf-json` via SliceVM VFS).
   - *(Alternative option if you prefer: **Yoast SEO** instead of ACF — which would stress-test Composer PSR-4 autoloading, custom `dbDelta` tables, `wp_head` meta injection, and XML sitemap rewrite rules. Happy to swap if you prefer Yoast!)*

---

## 6. Test, Parity & Showcase Environment

The POC is only convincing if you can **see it side-by-side** against real WordPress and run automated parity checks.

### Docker Compose Stack (`env/docker-compose.yml`)
- **`db` (MariaDB 11):** Single shared WordPress database pre-seeded with realistic content (posts, pages, categories, tags, comments, users, a Contact Form 7 form, ACF field groups attached to posts).
- **`wp-php` (`http://localhost:8081`):** Official latest WordPress running on PHP 8.4 — the live **Ground Truth Oracle**.
- **`gopress` (`http://localhost:8080`):** GoPress Core + SliceVM Worker Pool reading the **exact same database** and running the **transpiled `.cas` bundles** of the exact same theme & plugins.
- **`mailpit` (`http://localhost:8025`):** Captures `wp_mail()` emails sent by Contact Form 7 from both `wp-php` and `gopress` so we can diff them!

### Built-In Showcase & Diagnostics Dashboard (`http://localhost:8080/_gopress/`)
1. **Side-by-Side Live Preview:** Split-screen iframe comparing `wp-php:8081` vs `gopress:8080` on any URL.
2. **Execution Lifecycle Waterfall:** Visual trace of every WordPress hook fired during the request, showing which callbacks ran in Go vs SliceVM, exact SQL queries, and sub-millisecond timing.
3. **Transpiler Inspector:** Shows transpiled plugins/themes, `.cas` bundle sizes, PHP→TS side-by-side code view, and compatibility score/warnings.
4. **Live Benchmark Runner:** One-click RPS & p99 latency comparison between `wp-php` and `gopress`.

### Automated Differential Test Suite (`tests/parity/`)
- Normalizes nondeterministic tokens (nonces, timestamps, random Hello Dolly lyrics) and asserts **structural HTML / HTTP status / JSON REST parity** across:
  - Homepage, Single Post (with ACF custom fields!), Page (with Contact Form 7 shortcode!), Category Archive, Search, 404, RSS Feed
  - `/wp-json/wp/v2/posts`, `/pages`, `/categories`, `/users`
  - `POST /wp-json/contact-form-7/v1/contact-forms/{id}/feedback` (validation error + successful submission + Mailpit email verification)
  - Comment submission passing through Akismet hooks
  - Authenticated `/wp-admin/` smoke test (Hello Dolly notice + plugin settings pages)

---

## 7. Phased Implementation Roadmap

### Phase 0: Repository Setup & Reference Acquisition
- `git init`, `.gitignore`, `go.mod`, directory scaffolding.
- Download latest official WordPress release into `reference/wordpress/` (gitignored) for exact behavioral reference.
- Download target theme (`Twenty Twenty-One`) and plugins (`Contact Form 7`, `ACF Free`; `Hello Dolly` + `Akismet` + default block theme come inside WordPress).
- Set up `env/docker-compose.yml` with MariaDB + official PHP WordPress (`:8081`) + Mailpit (`:8025`) + deterministic seed script so our **Oracle** is running from Day 1.
- **Exit Criteria:** `http://localhost:8081` serves a seeded WordPress site with active theme + all 4 target plugins working cleanly.

### Phase 1: GoPress Core Engine (100% Execution Cycle in Go)
- Implement `internal/phpser` (PHP serialize/unserialize), `internal/db` (`wpdb` MySQL + SQLite), `internal/options` (autoloaded options & transients), `internal/hooks` (prioritized actions/filters with `did_action`, `doing_filter`, `remove_action`).
- Implement `internal/auth` (WP cookies, `phpass`+`bcrypt`, nonces, roles/capabilities).
- Implement `internal/query` (`WP_Query`, `WP_Post`, `WP_Term`, `WP_Comment`, `meta_query`, `tax_query`), `internal/rewrite` (`WP_Rewrite`), and `internal/content` (`wpautop`, `wptexturize`, shortcodes, core blocks).
- Implement `internal/lifecycle` (full `wp-settings` → `wp()` → `template-loader` pipeline with hook tracing) and `internal/rest` (`/wp-json/wp/v2/*`).
- Implement `internal/template` (Template Hierarchy + `theme.json`/Block Theme basics) and `internal/assets` (`WP_Scripts`/`WP_Styles`).
- **Exit Criteria:** GoPress (`:8080`) boots against the shared MariaDB, serves `/wp-json/wp/v2/*` with parity against `:8081`, and passes core lifecycle & query parity tests.

### Phase 2: SliceVM Execution Layer & Bridge
- Build `@gopress/php-rt` (TypeScript PHP runtime: `PhpArray`, `Ref<T>`, `OutputBuffer`, PHP stdlib core modules) and `@gopress/wp-sdk` (WordPress template tags, hook registration, host bridge).
- Build `runtime/slice-host` (thin Rust SliceVM worker host exposing warm `.cas` isolate pool, sub-5µs checkpoint/rollback per request, and synchronous `Slice.ext.gopress` host calls back to GoPress Core).
- Wire `internal/runtime` in GoPress to route subscribed hooks and template execution to SliceVM with full re-entrancy (Go → SliceVM → Go → SliceVM).
- **Exit Criteria:** A hand-written TS test plugin + theme packed into `.cas` runs inside SliceVM, registers hooks, queries `wpdb` via GoPress, renders HTML via `ob_start()`, and resets cleanly between concurrent requests.

### Phase 3: PHP → TypeScript Transpiler (`cmd/gopress-transpile`)
- Set up `tools/php-ast-dump` with `nikic/PHP-Parser` v5 (`NameResolver` + canonical JSON AST).
- Build Go transpiler pipeline: IR builder → Pass-by-ref & scope analyzer → PHP stdlib/WP API rewriter → TypeScript codegen (with source maps) → `slice pack` `.cas` bundler → Compatibility Diagnostics Report.
- Build comprehensive golden test suite (`tests/transpiler/`) covering tricky PHP idioms (references, globals, arrays, magic methods, inline HTML, `ob_start`, `extract`, `preg_replace_callback`, traits, dynamic `require_once`).
- **Exit Criteria:** `gopress-transpile` compiles a multi-file PHP plugin into a runnable `.cas` bundle with zero manual edits and outputs a clear compatibility report.

### Phase 4: Theme & Level 0–1 Plugin Transpilation (Theme + Hello Dolly + Akismet)
- Transpile `Twenty Twenty-One` (plus bundled default block theme patterns) and verify full frontend rendering parity (homepage, single post, page, archive, search, 404, comments, nav menus, enqueued CSS/JS).
- Transpile & dynamically load **Hello Dolly** and **Akismet**; verify admin notices, comment filtering hooks, and capability-gated `wp_remote_post`.
- **Exit Criteria:** Automated parity tests pass for theme rendering + Hello Dolly + Akismet against `:8081`.

### Phase 5: Challenging Plugins (Contact Form 7 + ACF Free)
- Transpile **Contact Form 7**: close any PHP stdlib/WP API gaps discovered by the diagnostics report; verify shortcode rendering, custom REST route registration, validation errors, form submission, and captured `wp_mail()` in Mailpit.
- Transpile **ACF Free**: verify cross-plugin-to-theme `get_field()` / `the_field()` calls, `postmeta` serialization, `meta_query`, and field group rendering.
- **Exit Criteria:** Both challenging plugins run dynamically from packed `.cas` bundles inside SliceVM with passing end-to-end parity tests.

### Phase 6: Showcase UI, Benchmarks & Polish
- Wire the `/_gopress/` live side-by-side showcase dashboard (diff viewer, hook waterfall trace, transpiler inspector, benchmark widget).
- Run comparative load benchmarks (`wp-php` vs `gopress`) measuring cold start, RPS, p50/p99 latency, and memory footprint.
- Document architecture, known limitations, and Phase 2 roadmap (e.g., WooCommerce, full `wp-admin` parity, multi-tenant site hosting).

---

## 8. Key Technical Risks & Mitigations

| Risk | Impact | Mitigation |
|---|---|---|
| **Dynamic PHP constructs (`eval`, `extract`, `$$var`)** | Plugins using `extract()` (common in WP shortcodes) or variable-variables break naive transpilers. | Support `extract()` via scoped locals map in functions that call it; emit explicit compatibility warnings for `eval()` with clean diagnostic locations. |
| **PHP Copy-on-Write Arrays vs JS Reference Semantics** | Mutating an array passed by value in PHP must NOT mutate the caller's array. | `PhpArray` tracks copy-on-write / clones on pass-by-value unless the AST marks the parameter as `&$ref`. |
| **Massive WP Core Function Surface (~3,000 functions)** | Trying to implement all of WP upfront would stall the POC. | Implement the **core 80/20 spine** (hooks, query, options, posts, meta, terms, users, REST, template tags, formatting, assets) first, then let the transpiler's **Undefined WP Function Scanner** automatically generate the exact missing-API checklist for each target plugin! |
| **SliceVM Rust Crate / Windows Build Friction** | Embedding SliceVM crates locally on Windows could hit toolchain/OS snags. | Keep `RuntimeExecutor` behind a clean Go interface; support both Linux (Docker, where `gopress` + `slice-host` run natively) and local Windows dev via `@slicevm/cli` or WSL/Docker. |
| **PCRE Regex Differences (PHP vs JS RegExp)** | PHP supports PCRE modifiers (`s`, `x`, `U`, lookbehinds, `\K`, recursive patterns) that JS `RegExp` lacks. | Build a PCRE→JS translator in `@gopress/php-rt` for common flags (`i`, `m`, `s`, `u`, `x`), and delegate exotic PCRE patterns to Go/WASM PCRE2 fallback if needed. |

---

## 9. Approved Decisions

All POC parameters are locked in:

1. **Challenging Plugins:** **Contact Form 7** + **Advanced Custom Fields (ACF Free)** (plus bundled **Hello Dolly** + **Akismet**).
2. **POC Themes:** **Twenty Twenty-One** (classic PHP theme) + latest bundled WordPress default block theme.
3. **SliceVM Target:** **TypeScript (`.cas`)** + SliceVM v0.15.5 (`slice pack` + `slice serve` + `Slice.fetchSync` + `Slice.checkpoint`/`restore`).
4. **Database:** **MariaDB in Docker** (shared side-by-side with real PHP WordPress) + **embedded SQLite** for fast unit tests.

---

## 10. Phase 2 Expansion: Modern Admin UI, WP Admin Infrastructure & 3-Mode AI Agent

See **[ADMIN_AND_AI_PLAN.md](ADMIN_AND_AI_PLAN.md)** for the complete architectural plan covering:
- **2026 WordPress Admin Design System** (Slack dual-rail + `Cmd+K` + Asana Table/Kanban/Drawer workflows + editorial kick).
- **WordPress Admin Infrastructure Port** (full write REST API, `admin_menu`, Settings API, Meta Boxes, Media Library, Block Editor, Revisions, `WP_List_Table`, `admin-ajax`, WP-Cron).
- **Built-In 3-Mode AI Agent** (**Mode 1: FTP/DB Site & Plugin Importer**, **Mode 2: Editor Copilot**, **Mode 3: Admin Operations Copilot**) with strict mode-scoped permissions, HITL approval gates, and zero-trust credential handling.
