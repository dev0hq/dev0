# Packs & Plugins (`packs.d/` and `plugins.d/`)

`dev0` uses a two-tier extension model (`internal/plugins`, `internal/app/mod_plugins*.go`) so community stacks and extra databases stay out of core with least-privilege isolation. In **`v8.0.0`**, Tier B plugins support **Plugin Protocol v6** (`NegotiateProtocolV6` with automatic `v6` / `v5` / `v4` fallback negotiation; legacy **`v3` retired**), incremental newline-delimited DB query streaming (`db.query.stream.chunk` / `db.query.stream.end`), Ed25519-signed registries, bidirectional JSON-RPC 2.0, and OS resource caps.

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

## Tier B — Out-of-Process Plugins (`%AppData%\dev0\plugins.d\`, Protocol v6)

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

### What's New in Plugin Protocol v6 (`v8.0.0`)

1. **Negotiated Protocol v6 (`MinPluginProtocolVersion = 4`, v3 retired):** `internal/plugins/protocol_v6.go` negotiates `protocolVersion: 6` with `v6` / `v5` / `v4` fallback; legacy **Protocol v3 is rejected cleanly**.
2. **Incremental Streaming Frames (No 1 MiB Cap):** Replaces single-shot `db.query.stream` `{chunks:[...]}` with newline-delimited `db.query.stream.chunk` and `db.query.stream.end` notifications (bounded per-frame + total row/timeout safety caps, zero OOM).
3. **Inherited Capabilities & Security Foundations:** `log:parser` (`log.parse`), `ui:tab`, `formatter:sql` / `formatter:redis`, `mcp:tool`, bidirectional JSON-RPC 2.0, Ed25519-signed remote registry verification (`registry_sig.go`), OS sandbox resource caps (`sandbox_windows.go` / `sandbox_other.go`), and fail-closed `plugin_approvals` SHA-256 + capability pinning.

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
