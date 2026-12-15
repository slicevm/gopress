# Site Templates & Side-by-Side Oracle Comparison (`gopress-site`)

[← Writing Native Plugins](native-plugins.md) · [Docs Home](README.md)

GoPress includes **`gopress-site`** — a turnkey developer CLI that clones real, complex public GitHub WordPress websites, migrates them via `gopress-migrate`, transpiles them into isolated SliceVM `.cas` sandboxes, and boots **GoPress side-by-side against Stock PHP 8.4 WordPress** for live visual & HTTP parity testing.

---

## Available Full-Site Templates

| Template ID | Public GitHub Repos | PHP Files | GoPress Port | PHP 8.4 Oracle Port | Highlights |
| :--- | :--- | :---: | :---: | :---: | :--- |
| **`realestate`** | [`south-wp`](https://github.com/ColorlibHQ/south-wp) + `south-listings` + [`wpcasa`](https://github.com/wpsight/wpcasa) | `229` | `:8095` | `:8096` | FSE Block Theme, WP 6.5+ Block Bindings, 4-column property search form, WPCasa CPTs & shortcodes |
| **`community`** | [`OllieWP/ollie`](https://github.com/OllieWP/ollie) + [`bbpress/bbPress`](https://github.com/bbpress/bbPress) + [`buddypress/BuddyPress-build`](https://github.com/buddypress/BuddyPress-build) | `1,047` | `:8097` | `:8098` | Flagship FSE theme (`theme.json` v3, 50+ patterns, WP 6.6+ block style variations), bbPress Forums/Topics/Replies (17 shortcodes), BuddyPress Social Network & REST API (`buddypress/v1`) |
| **`commerce`** | [`hello-theme`](https://github.com/elementor/hello-theme) + [`elementor`](https://github.com/elementor/elementor) + WooCommerce 11 + [`woocommerce-gateway-stripe`](https://github.com/woocommerce/woocommerce-gateway-stripe) | `6,216` | `:8099` | `:8100` | Massive real-world commerce stack: Elementor Flexbox Container JSON + live compiled CSS (`post-*.css`), WooCommerce 11 catalog/cart/checkout/Store API, Stripe Payment Gateway co-located via `Requires Plugins:` with OCap `allow_net` isolation |

All downloaded repos, SQLite databases, and `.cas` bundles live strictly inside `.cache/sites/<id>/` (git-ignored, never polluting the repository).

---

## Quick Commands

### 1. Build & List Templates

```powershell
go build -o .\bin\gopress.exe ./cmd/gopress
go build -o .\bin\gopress-site.exe ./cmd/gopress-site

.\bin\gopress-site.exe list
```

### 2. Boot a Full Site (GoPress Only — Zero Docker Required)

```powershell
# Clones (cached), migrates into SQLite, transpiles .cas sandboxes, and starts GoPress
.\bin\gopress-site.exe up community
# -> Live site:  http://127.0.0.1:8097/
# -> Admin SPA:  http://127.0.0.1:8097/wp-admin/  (admin / gopress_admin_pass)
# -> X-Ray:      http://127.0.0.1:8097/_gopress/
```

### 3. Boot Side-by-Side with Stock PHP 8.4 WordPress Oracle (Docker)

Make sure the shared dev MariaDB container (`gopress-db`) is running first:

```powershell
docker compose -f env\docker-compose.yml up -d db valkey mailpit

# Boot BOTH GoPress (:8097) AND Stock PHP 8.4 WordPress Oracle (:8098) with identical data!
.\bin\gopress-site.exe up community --oracle
```

*(Pass `--retranspile` after modifying the transpiler or `runtime/wp-sdk` to force rebuilding `.cas` bundles; pass `--no-serve` to prepare the site and Oracle container without blocking in the foreground.)*

### 4. Run Automated Side-by-Side Parity Diff

In a second terminal while both servers are running:

```powershell
.\bin\gopress-site.exe compare commerce
.\bin\gopress-site.exe compare community
.\bin\gopress-site.exe compare realestate
```

`compare` checks every route on both servers and prints:
- HTTP status codes & live uncached latency (`GoPress` vs. `PHP 8.4 WP`)
- Enqueued stylesheet counts
- Expected rendered content assertions & zero old-URL leak verification

---

## Clean Teardown (Important!)

Always tear down Oracle containers when you're done testing to free ports & RAM:

```powershell
# 1. Stop GoPress foreground server: press Ctrl+C in its terminal

# 2. Stop and remove the Stock PHP 8.4 WordPress Oracle Docker container for a template
.\bin\gopress-site.exe down commerce
.\bin\gopress-site.exe down community
.\bin\gopress-site.exe down realestate

# 3. (Optional) Stop shared MariaDB / Valkey / Mailpit containers
docker compose -f env\docker-compose.yml down

# 4. (Optional) Wipe cached clones, SQLite DBs & .cas bundles for a fresh slate
Remove-Item -Recurse -Force .\.cache\sites\community
```

---

## Running the Automated E2E Migration Tests

All three templates are wired into Go's test runner (requires staging once via `gopress-site stage <id>`):

```powershell
.\bin\gopress-site.exe stage commerce
go test -v -count=1 ./tests/migration_e2e/...
```

## Adding Your Own Site Template

Register a new `&TemplateSpec{...}` in [`internal/sitetemplates/registry.go`](../internal/sitetemplates/registry.go) with its GitHub repos, seed SQL, and verification routes — it immediately works with `gopress-site list / stage / up / compare / down`.

---

[← Writing Native Plugins](native-plugins.md) · [Docs Home](README.md)
