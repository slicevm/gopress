# Security Policy

GoPress is engineered as a **Zero-Trust WordPress runtime in Go + SliceVM MicroVMs**, isolating unmodified WordPress PHP plugins and themes inside per-module capability sandboxes instead of running all plugins inside one shared PHP process. Any bypass of our sandbox, capability, SQL, VFS, or authentication boundaries is treated as a critical security vulnerability.

---

## Supported Versions

Security fixes are applied to the latest release series on `main`. See [`CHANGELOG.md`](./CHANGELOG.md) and [GitHub Releases](https://github.com/slicevm/gopress/releases) for the current release version.

| Release Series | Supported |
| :--- | :--- |
| Latest release on `main` | Yes |
| Older pre-release / archived tags | No (upgrade to latest) |

---

## What Qualifies as a Security Vulnerability

We welcome responsible reports affecting any of GoPress's **5 Security & Defense Rings**:

1. **Ring 1 — Per-Plugin Object-Capability (OCap) MicroVM Isolation (`internal/runtime`, `internal/lifecycle`)**:
   - Escaping a plugin or theme's SliceVM `.cas` sandbox or escalating capabilities beyond its manifest (`allow_net`, `allow_db_write`, `allow_mail`, `fuel_limit`, `memory_mb`).
   - Bypassing HostBridge token authentication (`X-GoPress-Token`) or calling write RPCs (`update_option`, `wpdb_*`, `write_upload_file`, `zip_extract`, `gd_transform`) from a sandbox without `allow_db_write`.
   - Bypassing deterministic CPU fuel limits or memory ceilings (`--fuel`, `--memory`).
2. **Ring 2 — Transpiler & Zero-POP-Chain PHP Runtime (`transpiler/`, `runtime/php-rt`)**:
   - Executing arbitrary dynamic code (`eval`, `create_function`) or bypassing GoPress's Zero-Trust `Expr_Eval` block.
   - Triggering PHP Object Injection (POP chains) via `unserialize()` or `maybe_unserialize()`.
   - Mutating frozen JS primordials / SES lockdown boundaries inside SliceVM.
3. **Ring 3 — Parameterized SQL, SafeJoin VFS/Zip Slip & XSS Escaping (`internal/db`, `internal/security`, `internal/content`, `internal/lifecycle/ext_shims.go`)**:
   - SQL injection through `$wpdb->prepare()` or query translation (MySQL / MariaDB / SQLite).
   - Path traversal or Zip Slip escapes outside `wp-content/` or `wp-content/uploads/` (including via `ZipArchive::extractTo`, `gd_transform`, media uploads, or static file serving).
   - Stored or reflected XSS bypassing `esc_html`, `esc_attr`, `esc_url`, or `wp_kses`.
4. **Ring 4 — Resolved-IP SSRF Shield, Egress Secret DLP & Attack Surface Hardening (`internal/security`)**:
   - Reaching loopback, link-local, RFC-1918/ULA private ranges, or cloud metadata endpoints (`169.254.169.254`, `fd00:ec2::254`, etc.) via `wp_remote_get`/`wp_remote_post` or redirects.
   - Exfiltrating registered secrets through outbound responses or sandbox egress.
   - Exposing `wp-config.php`, raw `.php` source files, or disabled legacy endpoints (`xmlrpc.php`).
5. **Ring 5 — Admin Auth, RBAC Nonces & AI Agent HITL Sandbox (`internal/auth`, `internal/admin`, `internal/agent`, `internal/mcp`)**:
   - Authentication bypass, cookie forgery, privilege escalation across WordPress roles/capabilities, or CSRF/nonce bypass on admin/REST mutations.
   - AI Agent or MCP tool calls mutating live site files, database rows, or OCap policies without explicit RBAC scope and human-in-the-loop (HITL) approval.

---

## Reporting a Vulnerability

**Please do NOT open a public GitHub issue for security vulnerabilities.**

Instead, report suspected vulnerabilities privately via:

- **GitHub Private Vulnerability Reporting:** [https://github.com/slicevm/gopress/security/advisories/new](https://github.com/slicevm/gopress/security/advisories/new)
- **Direct Security Contact:** `security@slicevm.com`

Please include:
1. Affected GoPress version (`gopress --version`) and OS/architecture.
2. Minimal reproduction steps, PHP snippet, HTTP request, or `.cas` manifest demonstrating the issue.
3. Expected vs. actual behavior and potential impact.

### Response Timeline
- **Acknowledgement:** Within 48 hours.
- **Triage & Severity Assessment:** Within 5 business days.
- **Fix & Coordinated Disclosure:** Patches are developed in a private fork/advisory branch and released with credit (unless anonymity is requested) once verified.
