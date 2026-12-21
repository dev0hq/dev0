# Declarative Workspaces (`.dev0.json` v2)

`dev0 v2.0.0` introduces versioned declarative workspaces (`internal/workspace`, `internal/config/workspace_v2.go`) with deterministic lockfiles and fail-closed trust approval so repositories can safely check in local runtime, service, route, watcher, and task definitions.

## JSON Schemas

Public Draft 2020-12 JSON Schemas are served with the docs site for editor autocomplete and validation:

- Workspace manifest: [`/schemas/dev0.v2.schema.json`](/schemas/dev0.v2.schema.json)
- Service manifest (`services.d/*.json`): [`/schemas/service.v2.schema.json`](/schemas/service.v2.schema.json)

## `.dev0.json` v2 Manifest

Add `"$schema"` for inline IDE completion (note: strict validation uses `additionalProperties: false` against the canonical v2 fields in [`internal/config/workspace_v2.go`](../../internal/config/workspace_v2.go)):

```json
{
  "schemaVersion": 2,
  "name": "My App",
  "domain": "myapp.test",
  "runtime": "php",
  "editor": "vscode",
  "docRoot": "public",
  "runtimes": {
    "php": "8.3",
    "node": "22",
    "composer": "2"
  },
  "services": ["nginx", "php", "mysql", "redis"],
  "database": {
    "engine": "mysql",
    "name": "myapp_local",
    "seedCommand": "php artisan db:seed"
  },
  "routes": [
    { "path": "/api", "proxyPass": "http://127.0.0.1:8000", "description": "API server" }
  ],
  "watchers": [
    { "name": "vite", "command": "npm run dev", "autoStart": true }
  ],
  "tasks": [
    { "name": "test", "command": "php artisan test", "description": "Run test suite" }
  ],
  "env": { "APP_ENV": "local" },
  "hooks": { "afterStart": "echo ready" },
  "logFiles": ["storage/logs/laravel.log"]
}
```

### Key Sections

| Section | Purpose | Trust Required? |
| --- | --- | --- |
| `runtimes` | Desired `php`, `node`, and `composer` versions | No (metadata/drift check) |
| `services` | Local service IDs required by this project | No |
| `database` | `engine` (`mysql`, `mariadb`, `postgres`, `postgresql`, `sqlite`, `sqlite3`), `name`, `seedCommand` | `seedCommand` only when executed |
| `routes` | Reverse-proxy route entries (`path` starting with `/`, `target` / `proxyPass`, `description`) | No |
| `watchers` | Background watcher commands (`name`, `command`, `workDir?`, `autoStart?`) | **Yes** |
| `tasks` | Named project task commands (`name`, `command`, `workDir?`, `description?`) | **Yes** |
| `hooks` | Lifecycle hook commands | **Yes** |
| `env` | Non-privileged environment variable overrides | No |
| `logFiles` | Relative project log paths surfaced in **Logs** | No |

Relative paths are validated against traversal, and network/UNC paths are rejected.

## Lockfile (`.dev0.lock`)

`.dev0.lock` pins the approved manifest SHA-256 digest and resolved local runtime versions (`version`, optional `sha256`, `path`) so teams can detect runtime or manifest drift:

```json
{
  "version": 1,
  "manifestSha256": "<64-char-hex-sha256>",
  "generatedAt": "2026-12-21T04:00:00Z",
  "runtimes": {
    "php": { "version": "8.3.x" },
    "node": { "version": "22.x" }
  }
}
```

- Written atomically via `fsutil.WriteAtomicTemp`.
- Refuses to read or overwrite symlinked or non-regular `.dev0.lock` files.
- Max size: `512 KiB`.

## Trust Approval Model (`trusted_workspaces`)

Execution of workspace-declared commands (`watchers`, `tasks`, `hooks`) is **strictly fail-closed** via `WorkspacesModule.RequireTrusted` and `workspace.TrustStore`:

1. Approvals are stored in SQLite table `trusted_workspaces` (`path`, `manifest_sha256`, `approved_at`) keyed by canonical non-symlink, non-network directory path.
2. Verification computes the live SHA-256 digest of `.dev0.json` and compares it in constant time against `manifest_sha256`.
3. Any missing approval record, read error, symlinked manifest/directory, or digest mismatch **invalidates trust** immediately — editing `.dev0.json` requires re-approving the workspace.
4. Trusting and revoking a workspace are explicit UI/RPC actions (`TrustWorkspace`, `RevokeWorkspaceTrust` on `WorkspacesAPI`), never automatic on clone or discovery.

## `workspace` CLI Commands

All subcommands default `[dir]` to the current directory (`.`) and emit the unified v2 JSON envelope (pass `--legacy-json` for raw v1 JSON):

| Command | Behavior |
| --- | --- |
| `dev0.exe --cli workspace status [dir]` | Inspect manifest, trust status, and lockfile drift (`InspectWorkspace`) |
| `dev0.exe --cli workspace doctor [dir]` | Check manifest validity, runtime availability, and drift (`WorkspaceDoctor`) |
| `dev0.exe --cli workspace lock [dir]` | Generate or update `.dev0.lock` atomically (`GenerateWorkspaceLock`) |
| `dev0.exe --cli workspace migrate [dir]` | Back up v1 `.dev0.json` to `.dev0.v1.<timestamp>.bak.json` (`0600`) and write canonical v2 JSON |
| `dev0.exe --cli workspace trust-status [dir]` | Report fail-closed trust status and manifest SHA-256 comparison |

See also [Upgrading from v1.9.0 to v2.0.0](../migration/v1-to-v2.md) and [CLI & Helper Flags](../reference/cli.md).
