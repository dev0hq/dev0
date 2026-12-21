# Packs & Plugins (`packs.d/` and `plugins.d/`)

`dev0 v2.0.0` introduces a two-tier extension model (`internal/plugins`, `internal/app/mod_plugins.go`) so community stacks and extra databases stay out of core while keeping strict least-privilege isolation.

::: info Core stays lean
Extra engines such as **MongoDB** stay out-of-core as optional presets (`services.d/mongodb.json`) or external plugins rather than bloating the core binary with unused drivers.
:::

::: warning Module is opt-in (disabled by default)
The `plugins` module registers with `DefaultEnabled: false`. Enable `"plugins"` in `config.json` (`modules.enabledModules`) or **Settings → Modules** before calling `PluginsAPI` or `--cli plugins` subcommands.
:::

---

## Tier A — Declarative JSON Packs (`%AppData%\dev0\packs.d\`)

Tier A packs contain **zero executable code**. Drop a `*.json` file into `%AppData%\dev0\packs.d\` to bundle:

- `serviceManifests` — reusable `ServiceManifest` definitions (validated against the same rules as `services.d/`)
- `logParsers` — structured regex parsers (`id`, `name`, `source?`, `pattern`, `levelGroup?`, `messageGroup?`)
- `httpTemplates` — reusable HTTP request templates (`GET`, `POST`, `PUT`, `PATCH`, `DELETE`, `HEAD`, `OPTIONS`)
- `scaffolds` — static project file templates (`files` map, zero command execution)

### Limits & Hardening

- Max pack file size: `512 KiB`; max `200` pack files; max `128` items per section.
- Regex pattern cap: `512` bytes; inline scaffold file cap: `128 KiB`.
- Symlinks, directories, and non-regular files are skipped.
- Unknown JSON fields are rejected so packs cannot smuggle executable directives.

---

## Tier B — Out-of-Process Plugins (`%AppData%\dev0\plugins.d\`)

Tier B plugins run as **isolated child processes** supervised over newline-delimited **stdio JSON-RPC 2.0** (never in-process Go plugins or DLL injection into the GUI).

Place each plugin inside its own subdirectory `%AppData%\dev0\plugins.d\<plugin-id>\` containing `plugin.json` and its entry binary:

```json
{
  "id": "mongodb-helper",
  "name": "MongoDB Helper",
  "version": "1.0.0",
  "entry": "mongodb-helper.exe",
  "sha256": "<64-char-lowercase-hex-sha256>",
  "capabilities": ["read:services", "db:driver"],
  "description": "Optional external MongoDB inspection helper"
}
```

### Manifest Guardrails

- `id`: matches `^[a-z0-9][a-z0-9_-]{0,63}$`.
- `plugin.json` max size: `64 KiB`; max `200` plugin directories scanned.
- `entry`: relative path only (no traversal, absolute paths, or symlinks outside the plugin directory).
- `sha256`: mandatory 64-character hex digest verified against the entry file on disk before every start/call.

### Capability Allowlist

Only the following declared capability identifiers are accepted in `plugin.json` (duplicates or unknown capabilities are rejected):

| Capability | Meaning |
| --- | --- |
| `read:sites` | Read-only access to discovered local site metadata |
| `read:services` | Read-only access to managed service status |
| `read:logs` | Read-only access to redacted log streams |
| `http:loopback` | Loopback-only HTTP inspection requests |
| `db:driver` | External database driver integration (e.g., optional MongoDB plugin) |
| `ui:panel` | Optional plugin UI panel contribution |

### Approval Model (`plugin_approvals`)

Tier B execution is **strictly opt-in and fail-closed**:

1. Discovered plugins start unapproved (`ErrPluginNotApproved`).
2. Explicitly approving a plugin (`ApprovePlugin(id)` via UI/RPC) records `(id, sha256, capabilities_json, approved_at)` in SQLite table `plugin_approvals`.
3. Before starting or invoking a plugin, `dev0` verifies:
   - The entry file exists and its live SHA-256 matches both `plugin.json` and the approved digest in `plugin_approvals` (constant-time check).
   - Declared `capabilities` match the approved snapshot.
4. Updating a plugin binary or requesting a new capability invalidates approval until you explicitly re-approve it. Use `RevokePlugin(id)` to clear approval and stop the process.

### Supervision & JSON-RPC Transport

- Managed via `plugins.Supervisor` inside OS process groups / Windows Job Objects (`internal/winproc`).
- Newline-delimited JSON-RPC `2.0` over stdin/stdout capped at `1 MiB` per frame (`DefaultRPCTimeout: 10s`).
- Stderr is captured up to `64 KiB` (`4 KiB` max line), redacted via `store.Redact`, and forwarded to the `Logs` view under source `plugin:<id>`.
- Graceful stop timeout defaults to `3s` before forced termination.

---

## Plugin Runtime v2 Bridges & SHA-256 Registry

Starting in `v2.5.0`, `internal/plugins/capabilities.go`, `internal/plugins/registry.go`, and `PluginsAPI` add least-privilege runtime bridges and a read-only registry:

- **`db:driver` (`QueryPluginDB`):** Forwards `db.query` (`64 KiB` cap, no null bytes) to an approved plugin. Whenever `safety.safeModeDefault` is `true` (or config is unavailable — fail-closed), queries pass through both `internal/db.ValidateQuery` (SQL) and `CheckPluginDBQueryNoSQL` (blocking destructive JSON commands such as `drop`, `dropDatabase`, `deleteMany`, `eval`, `shutdown`, `$out`, and `$merge`).
- **`ui:panel` (`RenderPluginPanel`):** Invokes `ui.panel` and validates the response against strict `PluginPanelSchema` (cards, tables, actions — unknown fields like `html`, `rawHtml`, or `script` are rejected). The UI renders strictly escaped text nodes in `PanelPreview.svelte` with **zero raw HTML**.
- **`http:loopback` (`ProxyPluginLoopbackHTTP`):** Executes HTTP requests strictly against `localhost`, `127.0.0.1`, or `::1` (`netguard.IsLoopbackHost`), rejects URL credentials and redirects, caps bodies at `1 MiB`, and strips `Set-Cookie` and `Authorization` response headers.
- **Read-only SHA-256 Registry (`ListPluginRegistry`, `InstallFromRegistry`):** Fetches a `1 MiB`-capped `index.json` over HTTPS, loopback HTTP, or local `file://` in the **Registry** tab (`RegistryTab.svelte`). Artifacts are verified in constant time against `sha256` before writing, `.zip` installs reject zip-slip traversal, and installed plugins are **never auto-enabled or auto-approved**.

For complete JSON-RPC 2.0 wire contracts, Go/Node.js starters, registry index format, and the out-of-core `dev0-plugin-mongodb` contract, see the [Plugin Authoring Guide](/guide/plugin-authoring).

---

## `plugins` CLI Commands

| Command | Behavior |
| --- | --- |
| `dev0.exe --cli plugins` *(or `plugins list`)* | List discovered Tier B plugins, approval status, digest verification, and runtime state |
| `dev0.exe --cli plugins packs` | List validated Tier A declarative packs loaded from `packs.d/` |
| `dev0.exe --cli plugins verify [id]` | Verify SHA-256 digests and capability snapshots against `plugin_approvals` |

RPC methods on `PluginsAPI` (`internal/app/mod_plugins.go`): `ListPacks`, `ListPlugins`, `ApprovePlugin`, `RevokePlugin`, `StartPlugin`, `StopPlugin`, `CallPluginAction`, `QueryPluginDB`, `RenderPluginPanel`, `ProxyPluginLoopbackHTTP`, `ListPluginRegistry`, and `InstallFromRegistry`.
