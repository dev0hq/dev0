# Packs & Plugins (`packs.d/` and `plugins.d/`)

`dev0` uses a two-tier extension model (`internal/plugins`, `internal/app/mod_plugins*.go`) so community stacks and extra databases stay out of core with least-privilege isolation. In **`v12.0.0`**, Tier B plugins speak **Plugin Protocol v10** (`MinPluginProtocolVersion = 8`; legacy **`v7` retired**, `ErrPluginProtocolV7Retired`) with short-lived capability-scoped session tokens (`DEV0_PLUGIN_SESSION_TOKEN`), Linux `PR_SET_NO_NEW_PRIVS` + CPU/RAM sandbox caps (`DefaultPluginCPUTimeLimitSec = 3600`, `setpriv --no-new-privs --`), `db.query.stream.cancel` + flow-control credits, mandatory Ed25519/Cosign or TOFU-pinned registries (unpinned self-signed fallback removed), bidirectional JSON-RPC 2.0, and cross-OS sandbox enforcement including macOS (`setrlimit` / process-group watchdog) and Windows `CREATE_SUSPENDED` JobObjects. Schema: [`/schemas/plugin.v10.schema.json`](/schemas/plugin.v10.schema.json).

::: info Core stays lean
Extra engines such as **MongoDB** stay out-of-core as optional presets (`services.d/mongodb.json`) or external plugins (`dev0-plugin-mongodb`) rather than bloating the core binary.
:::

::: warning Module is opt-in (disabled by default)
The `plugins` module registers with `DefaultEnabled: false`. Enable `"plugins"` in `config.json` (`modules.enabledModules`) or **Settings → Modules & Shortcuts** before using `PluginsAPI` or `--cli plugins`.
:::

---

## Tier A — Declarative JSON Packs (`%AppData%\dev0\packs.d\`)

Tier A packs contain **zero executable code**. Drop a `*.json` file into `%AppData%\dev0\packs.d\` to bundle `serviceManifests`, `logParsers`, `httpTemplates`, and `scaffolds`. Per-file parse errors are surfaced cleanly in the UI without silently swallowing bad packs, and reloading packs notifies `ServicesModule` and `HTTPModule` automatically.

- Max pack file size: `512 KiB`; max `200` pack files; max `128` items per section; regex cap `512` bytes; inline scaffold file cap `128 KiB`.
- Symlinks, non-regular files, and unknown JSON fields are rejected.

---

## Tier B — Out-of-Process Plugins (`%AppData%\dev0\plugins.d\`, Protocol v10)

Tier B plugins run as **isolated child processes** supervised over newline-delimited **stdio JSON-RPC 2.0** (never in-process Go plugins or DLL injection).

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

### Capability Allowlist

| Capability | Meaning |
| --- | --- |
| `read:sites` | Scoped, redacted snapshots and on-demand `host.query` of local site metadata |
| `read:services` | Scoped, redacted snapshots and on-demand `host.query` of managed service status |
| `read:logs` | Scoped, redacted snapshots and on-demand `host.query` of recent log entries |
| `http:loopback` | Loopback-only HTTP inspection requests (`127.0.0.1` / `::1` / `localhost`, zero redirects/credentials) |
| `db:driver` | External database driver integrated directly into the **Databases** sidebar & query sheet (Safe Mode + NoSQL guard enforced) |
| `ui:panel` | Zero-HTML schema-validated UI panels (`PluginPanelSchema`) with streaming `ui.panel.update` notifications |
| `ui:tab` | Custom workbench tab declaration (`PluginTabSpec`, `ui.tab.update`) validated against safe route/ID rules |
| `formatter:sql` | Custom SQL formatter invoked via `formatter.sql` (`512 KiB` input cap) |
| `formatter:redis` | Custom Redis value formatter invoked via `formatter.redis` (`512 KiB` input cap) |
| `mcp:tool` | Custom MCP tool contribution via `mcp.tools.list` (max `64` tools) and `mcp.tools.call` (federated as `plugin:<id>:<tool>`) |
| `log:parser` | Structured log parsing via `log.parse` (max `1000` lines / `16 KiB` per line) — Protocol v5 |
| `db:driver:stream` | Incremental streaming DB query frames (`db.query.stream.chunk` / `db.query.stream.end`, Safe Mode enforced) — Protocol v6 |

### What's New in Plugin Protocol v10 (`v12.0.0`)

1. **Negotiated Protocol v10 (`MinPluginProtocolVersion = 8`, v7 retired):** Rejects Protocol `v7` and older (`ErrPluginProtocolV7Retired`) and negotiates `v8`–`v10` (`protocolVersion` enum `[8, 9, 10]` in [`/schemas/plugin.v10.schema.json`](/schemas/plugin.v10.schema.json)).
2. **Zero-Trust Session Token & Registry Audit UI:** Issues short-lived capability-scoped session tokens (`DEV0_PLUGIN_SESSION_TOKEN`) with UI inspection & revocation, and verifies remote plugin registries against pinned Ed25519 keys, Cosign/Sigstore bundles, or approved TOFU keys with pin reset/pinning controls.
3. **Cross-OS Sandbox & Streaming Foundations:** Clamps Linux `RLIMIT_CPU`/`RLIMIT_AS` irreversibly via `SYS_PRLIMIT64` and `setpriv --no-new-privs --` (`DefaultPluginCPUTimeLimitSec = 3600`) alongside macOS `setrlimit`/process-group watchdog enforcement and Windows `CREATE_SUSPENDED` JobObjects, keeping `db.query.stream.{chunk,end,cancel,credit}`, `log:parser`, `ui:tab`, `formatter:sql`/`formatter:redis`, `mcp:tool`, and fail-closed `plugin_approvals` SHA-256 + capability pinning.

For full wire contracts and starters, see the [Plugin Authoring Guide](/guide/plugin-authoring).

---

## `plugins` CLI Commands

| Command | Behavior |
| --- | --- |
| `dev0.exe --cli plugins [list]` | List discovered Tier B plugins, approval status, digest verification, and runtime state |
| `dev0.exe --cli plugins packs` | List validated Tier A declarative packs and any parse errors |
| `dev0.exe --cli plugins verify [id]` | Verify SHA-256 digests and capability snapshots against `plugin_approvals` |
| `dev0.exe --cli plugins start\|stop <id>` | Start or stop an approved plugin process |
| `dev0.exe --cli plugins approve <id> --sha256 <hex>` | Pin explicit SHA-256 and capability approval |
| `dev0.exe --cli plugins revoke\|uninstall <id>` | Revoke approval or symlink-safely remove a plugin/pack |
