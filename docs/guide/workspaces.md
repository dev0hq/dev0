# Declarative Workspaces (`.dev0.json` v11)

Declarative workspaces (`internal/workspace`, `internal/config/workspace_v11.go`, `internal/config/bundle.go`) let repositories check in versioned runtime, service, proxy, remote, route, watcher, task, **overlay**, per-workspace `activeOverlay`, shared SQL `queriesDir`, and declarative **`worktree`** stack template definitions (`postCreate`/`preTeardown` SHA-256 trusted hooks, default `cloneDb`/`redisPrefix`, Redis prefix cleanup, PR-close teardown metadata) alongside path-free **`.dev0.lock` v2** lockfiles (`LockfileVersionV1` retired in `v8.0.0`), encrypted **`.dev0.vault`** secret bundles, and zero-secret **`.dev0.bundle`** team bundles (with field-level conflict resolution UI) — all guarded by fail-closed SHA-256 trust approval. Schema: [`/schemas/dev0.v11.schema.json`](/schemas/dev0.v11.schema.json).

## `.dev0.json` v11 Manifest

`schemaVersion: 11` is the canonical manifest format in `v12.0.0` (existing `v8`, `v9`, and `v10` manifests auto-adapt losslessly in memory with `needsMigration: true`; manifests `< v8` including `v7`–`v2` are rejected — upgrade via `v11.x` first):

```json
{
  "schemaVersion": 11,
  "name": "My App",
  "domain": "myapp.test",
  "runtime": "php",
  "editor": "vscode",
  "docRoot": "public",
  "runtimes": {
    "php": "8.4",
    "node": "22",
    "composer": "2"
  },
  "services": ["php", "mysql", "redis"],
  "database": {
    "engine": "mysql",
    "name": "myapp_local",
    "seedCommand": "php artisan db:seed"
  },
  "proxy": {
    "engine": "native",
    "httpPort": 80,
    "httpsPort": 443,
    "trafficCapture": false
  },
  "remote": {
    "devbox": "staging-eu",
    "workDir": "/srv/app",
    "autoUse": false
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
  "hooks": { "onUp": "echo ready" },
  "logFiles": ["storage/logs/laravel.log"],
  "queriesDir": ".dev0/queries",
  "worktree": {
    "domainSuffix": "test",
    "cloneDb": true
  },
  "overlays": {
    "local": {
      "env": "local",
      "dbConnId": "local-mysql",
      "httpEnv": "local",
      "safeMode": false
    },
    "staging": {
      "env": "staging",
      "dbConnId": "staging-pg",
      "httpEnv": "staging",
      "sshTunnels": ["staging-eu"],
      "safeMode": true
    },
    "prod-tunneled": {
      "env": "production",
      "dbConnId": "prod-ro",
      "httpEnv": "production",
      "sshTunnels": ["prod-eu"],
      "safeMode": true
    }
  }
}
```

### Environment Overlays (`local`, `staging`, `prod-tunneled`)

`overlays` lets a single `.dev0.json` v10 declare non-secret target profiles (`env`, `dbConnId`, `httpEnv`, `sshTunnels`, `safeMode`). Credentials stay strictly in the OS keyring — inline URI credentials (`://user:pass@`) and control characters are rejected on validation.

- **Production guardrail (`IsProdOverlay`):** overlays whose name or `env` is `prod`, `production`, or `live` require explicit `confirmProd = true` confirmation and auto-arm **Safe Mode** by default when applying via `ApplyWorkspaceOverlay`.
- **Active overlay:** persisted per workspace in `.dev0.json` v10 (`activeOverlay`) or globally in `config.json` `activeOverlay` (validated against `^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`).

### Key Sections

| Section | Purpose | Trust Required? |
| --- | --- | --- |
| `runtimes` | Desired `php`, `node` (resolved via `nodemgr.ScanVersions`), and `composer` versions | No (metadata/drift check) |
| `services` | Local service IDs & PHP pool required by this project | No |
| `proxy` | Per-project reverse-proxy engine, ports, and capture tap | No |
| `remote` | Linked remote SSH devbox (`autoUse` tunnels stay `confirmProd`-guarded) | **Yes** |
| `database` | `engine`, `name`, `seedCommand` | `seedCommand` only when executed |
| `routes` | Reverse-proxy path-prefix route entries | No |
| `watchers` | Background watcher commands (`name`, `command`, `workDir?`, `autoStart?`) | **Yes** |
| `tasks` | Named project task commands | **Yes** |
| `hooks` | Lifecycle hook commands (`onUp` / `onDown`, previewed in Trust dialog) | **Yes** |
| `env` | Non-privileged environment variable overrides (injected into Terminal PTY & Runner) | No |
| `logFiles` | Relative project log paths surfaced in **Logs** | No |
| `overlays` | Non-secret environment overlays (`env`, `dbConnId`, `httpEnv`, `sshTunnels`, `safeMode`); `prod`/`production`/`live` require `confirmProd` and auto-arm Safe Mode | `confirmProd` on prod |
| `queriesDir` | Relative repo SQL folder (default `.dev0/queries/*.sql` with `-- @dev0 name: ... connection: ...` frontmatter; included credential-free in `.dev0.bundle`) | No |
| `worktree` | Reusable template for ephemeral branch stacks (`baseDir`, `domainSuffix`, `cloneDb`, `envOverrides`, `postCreate`; DB cloning strictly refused on `prod`) | `confirmProd` / prod refusal |

Relative paths are validated against traversal, and network/UNC paths are rejected.

## Path-Free Lockfile (`.dev0.lock` v2)

In `v4.0.0`+, `workspace lock` emits **path-free `.dev0.lock` `version: 2`** only (`LockfileVersionV1` retired in `v8.0.0`) — omitting machine-local absolute binary paths so checking `.dev0.lock` into Git produces zero cross-OS or cross-teammate diff churn:

```json
{
  "version": 2,
  "manifestSha256": "<64-char-hex-sha256>",
  "generatedAt": "2026-12-22T04:00:00Z",
  "runtimes": {
    "php": { "version": "8.4.x" },
    "node": { "version": "22.x" }
  }
}
```

- Written atomically via `fsutil.WriteAtomicTemp`.
- Refuses to read or overwrite symlinked or non-regular `.dev0.lock` files (`512 KiB` cap).

## Trust Approval Model (`trusted_workspaces`)

Execution of workspace-declared commands (`watchers`, `tasks`, `hooks`) and remote tunnels is **strictly fail-closed** via `WorkspacesModule.RequireTrusted` and `workspace.TrustStore`:

1. Approvals are stored in SQLite `trusted_workspaces` (`path`, `manifest_sha256`, `approved_at`) keyed by canonical non-symlink, non-network directory path.
2. Verification compares the live SHA-256 of `.dev0.json` against `manifest_sha256` in constant time.
3. Any missing approval record, symlink, or digest change invalidates trust until explicitly re-approved (exact hook/watcher commands are displayed in the Trust dialog).

## Live Orchestration (`up` / `down` / `switch`)

- **`WorkspaceUp(dir)`:** Requires fail-closed trust, starts declared `services`, required PHP pool, `watchers`, `proxy` settings, trust-gated `hooks.onUp`, and optional non-production `remote` tunnels.
- **`WorkspaceDown(dir)`:** Stops active watchers associated with `dir`, runs `hooks.onDown` if trusted, and clears the active workspace marker.
- **`WorkspaceSwitch(dir)`:** Tears down the prior workspace's watchers before running `WorkspaceUp(dir)` and persisting `active_workspace` in SQLite `kv_state`. Accessible from **TitleBar Workspace Switcher**, **Tray Popover**, and **`Ctrl+K` (`Switch workspace…`)**.

## Zero-Secret Team Bundles (`.dev0.bundle`)

`internal/config/bundle.go` (`TeamBundleSchemaVersion = 1`) exports sanitized, shareable `.dev0.bundle` artifacts containing `workspace` metadata (including `overlays`), `dbTemplates`, `redisTemplates`, `sshTemplates`, `savedQueries`, and `httpCollections`.

- **Fail-closed secret scanning:** `ParseTeamBundle` uses `DisallowUnknownFields`, rejects trailing JSON, caps payloads at `2 MiB` (`maxBundleJSONDepth = 24`, `maxBundleItems = 500`), recursively rejects forbidden key names (`password`, `secret`, `secretRef`, `token`, `apiKey`, `privateKey`, `dsn`, `connectionString`, `authorization`, `cookie`, etc.), and blocks PEM private keys, inline URI credentials, and `Bearer` tokens (including sensitive HTTP headers).
- **SHA-256 verification:** `MarshalTeamBundle` embeds `digestSha256`; `VerifyAndParseTeamBundle` verifies both the embedded digest and caller-supplied `expectedSha256` in constant time (`crypto/subtle.ConstantTimeCompare`) before importing. Zero `SecretRef` entries are imported.

## Encrypted Workspace Secrets (`.dev0.vault`)

`internal/config/vault.go` encrypts team secrets into `.dev0.vault` (`scrypt` + **AES-256-GCM**, `1 MiB` cap) with zero plaintext on disk. Seal and unseal directly into the OS keyring via the **Workspaces** UI modal or CLI:

```powershell
dev0.exe --cli vault seal [dir]
dev0.exe --cli vault unseal [dir]
```

## `workspace` CLI Commands

| Command | Behavior |
| --- | --- |
| `dev0.exe --cli workspace status [dir]` | Inspect `.dev0.json` v10, trust status, and `.dev0.lock` v2 drift |
| `dev0.exe --cli workspace doctor [dir]` | Check manifest validity, runtime availability, and drift |
| `dev0.exe --cli workspace lock [dir]` | Generate or update path-free `.dev0.lock` v2 atomically |
| `dev0.exe --cli workspace migrate [dir]` | Back up v7/v8/v9 `.dev0.json` to `.dev0.v{version}.<timestamp>.bak.json` (`0600`) and write canonical v10 JSON |
| `dev0.exe --cli workspace trust-status [dir]` | Report fail-closed trust status and manifest SHA-256 comparison |
| `dev0.exe --cli workspace up [dir]` | Start declared services, pools, watchers, hooks & tunnels (trust required) |
| `dev0.exe --cli workspace down [dir]` | Stop active watchers for `[dir]` |
| `dev0.exe --cli workspace switch [dir]` | Tear down prior workspace, bring up `[dir]`, and persist as active |

See also [Upgrading v10 → v11](../migration/v10-to-v11.md), [Upgrading v9 → v10](../migration/v9-to-v10.md), [Upgrading v8 → v9](../migration/v8-to-v9.md), [Upgrading v7 → v8](../migration/v7-to-v8.md), [Upgrading v6 → v7](../migration/v6-to-v7.md), [Upgrading v4/v5 → v6](../migration/v5-to-v6.md), and [CLI & Helper Flags](../reference/cli.md).
