# Custom Services (`services.d`)

Extend `dev0` with any local daemon (Caddy, Meilisearch, MinIO, MongoDB, Apache, and more) by dropping a single JSON file into `%AppData%\dev0\services.d\`.

## Quick Example: Caddy

Create `%AppData%\dev0\services.d\caddy.json`:

```json
{
  "id": "caddy",
  "name": "Caddy",
  "category": "web",
  "binaryNames": ["caddy.exe"],
  "defaultPorts": [2019, 8080],
  "argsTemplate": ["run", "--config", "{{.ConfigFile}}"],
  "logPaths": ["{{.LogsDir}}/caddy.log"],
  "healthProbe": "http:http://127.0.0.1:2019/config/",
  "enabled": true
}
```

Then press `Ctrl+K` → **Reload services.d manifests** (or restart `dev0`).

## Built-In Service IDs

Use one of the built-in IDs below to override defaults shipped in [`internal/config/services.go`](../../internal/config/services.go):

| ID | Default Name | Category | Default Ports | Health Probe |
| --- | --- | --- | --- | --- |
| `nginx` | Nginx | `web` | `80`, `443` | `tcp:80` |
| `php` | PHP-CGI / FPM | `runtime` | `9000` | `tcp:9000` |
| `mysql` | MySQL / MariaDB | `database` | `3306` | `tcp:3306` |
| `postgres` | PostgreSQL | `database` | `5432` | `tcp:5432` |
| `redis` | Redis | `cache` | `6379` | `tcp:6379` |
| `mailpit` | Mailpit | `mail` | `8025`, `1025` | `http:http://127.0.0.1:8025/api/v1/messages` |

## Field Reference

Full schema documentation is maintained in [Configuration — Service Manifest](/configuration#3-service-manifest-appdata-dev0-services-d-json). Key notes:

- `id`: Required lowercase identifier matching `^[a-z0-9][a-z0-9_-]*$`.
- `binaryNames`: Executable filenames only — path separators (`/`, `\`), `..`, and control characters are rejected.
- `argsTemplate`: Supports Go template placeholders such as `{{.ConfigDir}}`, `{{.ConfigFile}}`, `{{.DataDir}}`, `{{.LogsDir}}`, and `{{.Port}}`.
- `healthProbe`: Either `tcp:<port>` or `http:<url>`.
- `downloadUrl` / `downloadSha256`: Optional portable archive URL with SHA-256 verification.

## Validation Guardrails

- Maximum file size: `512 KiB` per manifest.
- Maximum manifest count: `200` files in `services.d/`.
- Blocked `env` keys: `PATH`, `COMSPEC`, `PATHEXT`, `SYSTEMROOT`, `WINDIR`, `APPDATA`, `USERPROFILE`, `HOME`, `PHPRC`, `PHP_INI_SCAN_DIR`.

These guardrails prevent path traversal and runtime hijacking from untrusted service definitions.
