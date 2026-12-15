# Getting Started

[← Docs Home](README.md) · [Next: Using GoPress →](using-gopress.md)

GoPress runs as a single Go binary with an embedded React 19 Admin SPA. You can start with **Docker Compose** (turnkey MariaDB + Valkey + Mailpit), **local SQLite** (zero external dependencies), or **local MariaDB + Valkey** alongside a Stock PHP 8.4 WordPress Oracle.

---

## Option 1: Docker Compose (Fastest Production-Like Stack)

```bash
docker compose up -d --build
```

Services started:
- **Live Site:** `http://localhost:8080/`
- **React 19 Admin SPA:** `http://localhost:8080/wp-admin/` (default dev login: `admin` / `gopress_admin_pass`)
- **Live X-Ray Inspector:** `http://localhost:8080/_gopress/`
- **Mailpit Email Inbox:** `http://localhost:8025/`
- **Native MCP Endpoint:** `POST http://localhost:8080/wp-json/gopress/v1/mcp`

Stop and remove containers cleanly:

```bash
docker compose down
# Add -v to also wipe database volumes:
docker compose down -v
```

---

## Option 2: Run From Source (Go 1.27 + Node 22)

### Prerequisites
- **Go `1.27+`**
- **Node.js `22+`** (only required when rebuilding the embedded Admin SPA in `web/admin/`)
- **SliceVM CLI (`slice`)** on `PATH` (for running transpiled PHP/TS `.cas` plugin sandboxes)
- **PHP `8.2+` CLI** (only required at transpile time by `gopress-transpile` for Nikic PHP-Parser AST extraction — **not** used at runtime)

### Build Binaries

```powershell
# Build the embedded React 19 Admin SPA (once, or after frontend edits)
cd web/admin
npm ci
npm run build
cd ../..

# Build GoPress CLI suite
go build -o .\bin\gopress.exe ./cmd/gopress
go build -o .\bin\gopress-transpile.exe ./cmd/gopress-transpile
go build -o .\bin\gopress-migrate.exe ./cmd/gopress-migrate
go build -o .\bin\gopress-site.exe ./cmd/gopress-site
go build -o .\bin\gopress-bench.exe ./cmd/gopress-bench
```

*(On Linux/macOS, drop `.exe` and use `./bin/gopress`.)*

### Run with Zero-Dependency SQLite

```powershell
$env:GOPRESS_DB_DRIVER = 'sqlite'
$env:GOPRESS_DB_DSN    = './site.db'
$env:GOPRESS_ADDR      = ':8080'
$env:GOPRESS_SITE_URL  = 'http://127.0.0.1:8080'
$env:GOPRESS_HOME_URL  = 'http://127.0.0.1:8080'
.\bin\gopress.exe
```

### Run with MariaDB + Valkey/Redis + Mailpit

```powershell
docker compose -f env\docker-compose.yml up -d db valkey mailpit

$env:GOPRESS_DB_DRIVER      = 'mysql'
$env:GOPRESS_DB_DSN         = 'wordpress:wordpress_dev_pass@tcp(127.0.0.1:3307)/wordpress?parseTime=false'
$env:GOPRESS_CACHE_URL      = 'valkey://127.0.0.1:6379/0'
$env:GOPRESS_PAGE_CACHE_TTL = '60'
$env:GOPRESS_MAIL_HOST      = '127.0.0.1'
$env:GOPRESS_MAIL_PORT      = '1025'
.\bin\gopress.exe
```

---

## Configuration Reference (Environment Variables)

| Variable | Default | Description |
| :--- | :--- | :--- |
| `GOPRESS_ADDR` | `:8080` | HTTP listen address (`:8080`, `127.0.0.1:8095`, etc.). |
| `GOPRESS_DB_DRIVER` | `mysql` | Database driver: `mysql` (MariaDB/MySQL) or `sqlite`. |
| `GOPRESS_DB_DSN` | *(dev MariaDB)* | Go `database/sql` DSN (include `?parseTime=false` for MySQL/MariaDB). |
| `GOPRESS_TABLE_PREFIX` | `wp_` | WordPress table prefix (strictly SQL-identifier validated). |
| `GOPRESS_SITE_URL` / `GOPRESS_HOME_URL` | `http://localhost:8080` | Canonical site & home URLs. |
| `GOPRESS_CONTENT_DIR` | `./wp-content` | Directory containing `themes/`, `plugins/`, and `uploads/`. |
| `GOPRESS_BUNDLE_DIR` | `./bundles` | Directory containing transpiled `.cas` MicroVM bundles (`plugins/` & `themes/`). |
| `GOPRESS_CACHE_URL` | *(in-memory LRU)* | Optional Redis-compatible L2 cache URL: `valkey://`, `redis://`, `rediss://` (supports Valkey, Redis, Dragonfly, KeyDB). |
| `GOPRESS_PAGE_CACHE_TTL` | `0` (off) | Full-page L1/L2 edge cache TTL in seconds (automatically bypasses logged-in users, POST requests, and WooCommerce cart/checkout cookies). |
| `GOPRESS_SANDBOX_REPLICAS` | *(auto)* | Optional multi-instance pooling for hot plugins (e.g. `woocommerce=2,bbpress=2`). |
| `GOPRESS_MAIL_HOST` / `GOPRESS_MAIL_PORT` | `127.0.0.1` / `1025` | Outbound SMTP relay for `wp_mail()`. |
| `GOPRESS_AI_API_KEY` / `GOPRESS_AI_BASE_URL` / `GOPRESS_AI_MODEL` | *(built-in tool copilot)* | Configure any OpenAI-compatible provider (OpenAI, OpenRouter/Anthropic, Ollama, Groq) for the 4-Mode AI Agent. |

---

[← Docs Home](README.md) · [Next: Using GoPress →](using-gopress.md)
