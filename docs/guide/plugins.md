# Packs & Plugins (`packs.d/` and `plugins.d/`)

`dev0` uses a two-tier extension model (`internal/plugins`, `internal/app/mod_plugins*.go`) so community stacks and extra databases stay out of core with least-privilege isolation. In **`v4.0.0`**, Tier B plugins upgrade to **Plugin Protocol v3** (Ed25519-signed registries, bidirectional JSON-RPC 2.0, and OS resource caps).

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

## Tier B — Out-of-Process Plugins (`%AppData%\dev0\plugins.d\`, Protocol v3)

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

### What's New in Plugin Protocol v3 (`v4.0.0`)

1. **Bidirectional JSON-RPC 2.0 (`ProtocolVersion = 3`):** Granted plugins can invoke `host.query` (`read:sites`, `read:services`, `read:logs` redacted snapshots on demand) and push `ui.panel.update` notifications. A Protocol v2 adapter shim remains active throughout `v4.0.x` with a deprecation notice.
2. **Ed25519-Signed Remote Registries (`internal/plugins/registry_sig.go`):** `VerifyRegistrySignature` verifies Ed25519 signatures over remote `RegistryIndex` manifests fail-closed whenever a pinned public key or signature is present. Includes one-click **"Official dev0 Registry"** bookmark, update diffing, symlink-safe uninstall, and SHA-verified opt-in `autoStart`.
3. **OS Sandbox Resource Caps (`sandbox_windows.go` / `sandbox_other.go`):** Supervised child processes run inside Windows Job Objects with memory/process caps (or POSIX process groups with best-effort rlimits).
4. **Fail-Closed `plugin_approvals`:** Every binary digest (`sha256`) and capability list is verified in constant time before start or call; any drift or update requires explicit re-approval showing the exact SHA/capability diff.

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
