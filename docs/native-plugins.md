# Writing Native GoPress Plugins

[← Writing Native Themes](native-themes.md) · [Docs Home](README.md) · [Next: Site Templates →](site-templates.md)

GoPress gives plugin authors **three** clean paths — choose the one that fits your workload:

| Authoring Mode | Runtime | Isolation | Best For |
| :--- | :--- | :--- | :--- |
| **1. Native TypeScript SliceVM Plugin** *(Recommended)* | SliceVM `.cas` MicroVM | Full per-plugin OCap cage (CPU fuel, RAM, net allowlist, DB/mail gates) | Multi-tenant / user-installed plugins, zero PHP baggage, hot-swappable without recompiling GoPress |
| **2. Native Go Core Plugin** | Compiled into GoPress binary | In-process Go `1.27` | Ultra-low-latency custom blocks, high-RPS REST endpoints, deep infrastructure integrations |
| **3. Standard WordPress PHP Plugin** | Transpiled to `.cas` | Full per-plugin OCap cage | Keeping 100% compatibility with existing WordPress.org plugins |

---

## Path 1: Native TypeScript Plugin (SliceVM `.cas` — Zero PHP)

Because GoPress's sandbox runtime (`@gopress/wp-sdk`) is already native TypeScript running inside SliceVM, you can write plugins **directly in TypeScript** using the exact WordPress hooks, shortcodes, REST API, CPTs, and `$wpdb` — skipping PHP parsing completely!

### 1. Create the Module Layout

```text
bundles/plugins/my-ts-plugin/
├── manifest.json     # OCap capability policy & sandbox metadata
└── ts/
    ├── index.ts      # SliceVM worker entrypoint
    └── plugin.ts     # Your native TypeScript plugin code
```

### 2. Write `ts/plugin.ts`

```ts
import { PhpArray, PhpContext } from "./runtime/php-rt/context.ts";

export function registerMyPlugin(ctx: PhpContext): void {
  // 1. Register a Custom Post Type on `init`
  ctx.callFn("add_action", [
    "init",
    () => {
      ctx.callFn("register_post_type", [
        "changelog",
        PhpArray.from({
          label: "Changelogs",
          public: true,
          show_in_rest: true,
          rewrite: PhpArray.from({ slug: "changelog" }),
        }),
      ]);
    },
  ]);

  // 2. Register a Shortcode: [release_badge version="1.0"]
  ctx.callFn("add_shortcode", [
    "release_badge",
    (rawAtts: any) => {
      const atts = PhpArray.from(rawAtts);
      const ver = String(atts.get("version") || "1.0.0");
      return `<span class="gp-badge">GoPress v${ver}</span>`;
    },
  ]);

  // 3. Register a REST API endpoint: GET /wp-json/my-plugin/v1/status
  ctx.callFn("add_action", [
    "rest_api_init",
    () => {
      ctx.callFn("register_rest_route", [
        "my-plugin/v1",
        "/status",
        PhpArray.from({
          methods: "GET",
          permission_callback: "__return_true",
          callback: () => PhpArray.from({ ok: true, engine: "gopress-native-ts" }),
        }),
      ]);
    },
  ]);
}
```

### 3. Wire `ts/index.ts` and `manifest.json`

```ts
// bundles/plugins/my-ts-plugin/ts/index.ts
import { createGoPressWorker } from "./runtime/worker/index.ts";
import { PhpContext } from "./runtime/php-rt/context.ts";
import { registerMyPlugin } from "./plugin.ts";

export default createGoPressWorker({
  moduleSlug: "my-ts-plugin",
  moduleKind: "plugin",
  themeSlug: "",
  pluginEntries: [{ slug: "my-ts-plugin", entry: "plugins/my-ts-plugin/my-ts-plugin.ts" }],
  registerAll(ctx: PhpContext) {
    ctx.registerModule("plugins/my-ts-plugin/my-ts-plugin.ts", (c) => {
      registerMyPlugin(c);
      return 1;
    });
  },
});
```

```json
{
  "slug": "my-ts-plugin",
  "kind": "plugin",
  "entry_file": "my-ts-plugin/my-ts-plugin.ts",
  "cas_file": "plugin.cas",
  "ocap": {
    "fuel_limit": 200000000,
    "memory_mb": 256,
    "allow_net": [],
    "allow_db_write": false,
    "allow_mail": false
  }
}
```

### 4. Pack with SliceVM & Activate

```bash
# Copy GoPress's runtime/ directory into ts/runtime/ and pack a Zero-Stat BLAKE3 .cas archive
slice pack bundles/plugins/my-ts-plugin/ts/index.ts -o bundles/plugins/my-ts-plugin/plugin.cas
```

Add `my-ts-plugin/my-ts-plugin.ts` to `active_plugins` (or activate via `/wp-admin/` → **Plugins**). GoPress warm-boots your `.cas` isolate with strict OCap enforcement!

---

## Path 2: Native Go Core Plugin (Zero-Overhead In-Process)

For maximum throughput (`10,000+ RPS`, zero serialization overhead), register native Go plugins directly against `lifecycle.Engine` before starting the HTTP server in `cmd/gopress/main.go`:

```go
package myplugin

import (
	"context"
	"fmt"
	"net/http"

	"github.com/gopress/gopress/internal/content"
	"github.com/gopress/gopress/internal/lifecycle"
	"github.com/gopress/gopress/internal/rest"
)

func Register(eng *lifecycle.Engine) {
	// 1. WordPress-compatible Filter Hook
	eng.BaseHooks.AddFilter("the_content", "myplugin_banner", 20, func(_ context.Context, v any, _ ...any) (any, error) {
		return fmt.Sprint(v) + `<p class="gp-note">Powered by native Go.</p>`, nil
	})

	// 2. Native Shortcode: [hello name="World"]
	eng.Shortcodes.Register("hello", func(_ context.Context, atts map[string]string, _ string) (string, error) {
		name := atts["name"]
		if name == "" {
			name = "World"
		}
		return fmt.Sprintf("<strong>Hello, %s!</strong>", content.EscHTML(name)), nil
	})

	// 3. Native Gutenberg Block: <!-- wp:myplugin/callout {"tone":"info"} /-->
	eng.Blocks.Register("myplugin/callout", func(_ context.Context, attrs map[string]any, inner string, _ content.Block) (string, error) {
		tone := fmt.Sprint(attrs["tone"])
		return fmt.Sprintf(`<aside class="callout callout-%s">%s</aside>`, content.EscAttr(tone), inner), nil
	})

	// 4. Native REST API Endpoint: GET /wp-json/myplugin/v1/ping
	eng.REST.RegisterRoute("myplugin/v1", "/ping", http.MethodGet, func(w http.ResponseWriter, r *http.Request) {
		rest.WriteJSON(w, http.StatusOK, map[string]any{
			"ok":     true,
			"engine": "gopress-go-core",
		})
	})
}
```

### Security Rules for Native Go Plugins
- Always use `eng.WPDB.Prepare(...)` or parameterized `?` placeholders — never concatenate user input into SQL.
- Always jail filesystem reads with `security.SafeJoin(rootDir, userPath)`.
- Always escape HTML/attributes/URLs via `content.EscHTML`, `content.EscAttr`, and `content.EscURL`.
- Always protect write/admin REST endpoints with `eng.Auth.RequireCapability(...)` and nonce checks.

---

## Path 3: Standard PHP Plugin (Portable WordPress Ecosystem)

Write a standard WordPress plugin in `wp-content/plugins/<slug>/<slug>.php` (with standard WordPress plugin header), or ask **Dev AI** inside `/wp-admin/` (or Claude Code / Cursor via MCP) to scaffold, transpile, and verify it for you!

---

[← Writing Native Themes](native-themes.md) · [Docs Home](README.md) · [Next: Site Templates →](site-templates.md)
