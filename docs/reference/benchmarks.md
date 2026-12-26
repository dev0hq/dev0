# Footprint & Benchmarks

`dev0` avoids both the Linux VM / WSL 2 memory cost of Docker Desktop and the bundled-Chromium overhead of Electron by pairing a native Go binary with Windows WebView2 and running local daemons directly inside Windows Job Objects.

## Tool Comparison

| Feature | dev0 | Laragon | XAMPP | Docker Desktop |
| --- | --- | --- | --- | --- |
| Runtime model | Native Windows binaries (Job Objects) | Native Windows binaries | Native Windows binaries | Linux VM / WSL 2 containers |
| Desktop shell | Go + Wails + system WebView2 | Native Windows GUI | Native control panel | Electron + daemon |
| Binary / stack footprint | `43.56 MB` `dev0.exe` + `12.58 MB` `dev0d.exe` (stripped release `v7.0.0`; `60.06 MB` / `18.52 MB` unstripped); downloads only needed runtimes | Lightweight app; bundles or adds runtimes | Heavy all-in-one bundle | Large installer + VM disk + idle daemon RAM |
| Custom services | Declarative `services.d/*.json` | Manual / menu-based | Fixed stack | `docker-compose.yml` |
| Auto `.test` + local TLS | Built-in (`--sync-hosts`, per-user CA trust) | Built-in | Manual config | Manual proxy / certs |
| Built-in DB, Redis, SSH & PR tools | Yes | External tools (HeidiSQL, Cmder) | phpMyAdmin only | Separate tools |
| Least-privilege GUI | Never runs GUI as Admin | Often needs Admin | Often needs Admin | Privileged backend service |

## Measured `v8.0.0` Engineering Footprint & Targets

> **Integrator stamp note:** Binary sizes (`dev0.exe`, `dev0d.exe`) and final generated Wails v3 RPC/model counts below show the verified `v7.0.0` / Wave 3 baseline until the release integrator stamps the final `v8.0.0` Wave 4 build numbers.

| Metric | Value / Target | Notes |
| --- | --- | --- |
| `dev0.exe` binary size (stripped) | `<= 48 MB` *(v7.0.0 ref: `43.56 MB`)* | `-trimpath -tags production -ldflags "-H windowsgui -s -w"` — *stamp after Wave 4 final build* |
| `dev0.exe` binary size (unstripped) | `<= 65 MB` *(v7.0.0 ref: `60.06 MB`)* | *stamp after Wave 4 final build* |
| `dev0d.exe` binary size (stripped) | `<= 15 MB` *(v7.0.0 ref: `12.58 MB`)* | `-trimpath -ldflags "-s -w"` — *stamp after Wave 4 final build* |
| `dev0d.exe` binary size (unstripped) | `<= 24 MB` *(v7.0.0 ref: `18.52 MB`)* | `IPC Protocol v7`, persistent PTY, MCP Hub v3, `WindowSyncHub` v3, `DBPoolBroker` v2 |
| Eager `index.js` chunk | `<= 80 kB` raw / `<= 26 kB` gz | Wave 3 baseline: `72.82 kB` raw / `24.12 kB` gz (CI-enforced; new `v8.0` panes lazy-loaded) |
| Weekly Go fuzz targets | `48` | 4-way sharded matrix (`12` targets/shard) + PR `5s` touched-package smoke |
| Frontend & E2E suites | `79/79` unit tests · `12` E2E specs (`39` tests) | Playwright covers `smoke`, `database`, `v6`, `v7`, `v8`, `worktrees`, `backups-explain`, `mcp-plugins`, `updater-settings`, `redis-studio`, `http-studio`, `reviews-ci` |
| Generated Wails v3 surface | *stamp after Wave 4 merge* | Wave 3 baseline: `16` services / `636` methods / `333` models (`frontend/bindings/`) |
| Modularity ceilings (`arch_test.go`) | `0` Go files `> 800 LOC`, `0` `.svelte` files `> 450 LOC` | Zero grandfathered exceptions |

## Historical Process Memory Baseline (`v1.x` Local Snapshot)

Measured on Windows 11 Pro (`10.0.26300`), Intel Core i5-1235U, `31.7 GB` RAM — using **Private Working Set** (`WorkingSetPrivate`, closest to Windows Task Manager) and **Total Working Set** across each app's full process tree:

| Metric | Value | Notes |
| --- | --- | --- |
| `dev0.exe` binary size (`v1.x` ref) | `32.2 MB` | Historical pre-daemon baseline; embedded UI was `~149 kB` gzipped |
| `dev0` startup (window handle) | `887 ms` median | 3 runs: `1045 ms`, `887 ms`, `629 ms` (WebView2 first paint follows briefly after) |
| `dev0` backend only (idle) | `10.9 MB` PrivWS | `41.5 MB` Total WS (`dev0.exe` × 1) |
| `dev0` WebView2 shell (idle) | `98.6 MB` PrivWS | `339.6 MB` Total WS (`msedgewebview2.exe` × 6) |
| `dev0` total GUI (idle, no services) | `109.5 MB` PrivWS | `381.1 MB` Total WS (3-run median: `383.8 MB` Total WS) |
| `laragon.exe` GUI only (same PC) | `6.6 MB` PrivWS | `44.4 MB` Total WS (already-running instance; child processes `httpd`, `redis-server`, `mysqld`, and helpers added `571.7 MB` PrivWS) |

::: info Honest takeaway
Laragon's native Win32 GUI uses less idle RAM than `dev0`'s WebView2 shell (`6.6 MB` vs `109.5 MB` PrivWS). In practice, local databases like `mysqld.exe` (`538.1 MB` PrivWS in the snapshot above) dominate total stack memory, and `dev0` trades `~100 MB` of WebView2 RAM to replace separate DB/Redis/SSH/terminal apps while still avoiding Docker/WSL 2 VM overhead. XAMPP and Docker Desktop were not installed on the test machine.
:::

## Reproduce in PowerShell

```powershell
$all = Get-CimInstance Win32_Process
$perf = Get-CimInstance Win32_PerfFormattedData_PerfProc_Process
$byId = @{}; foreach ($pf in $perf) { $byId[[int]$pf.IDProcess] = $pf }
$roots = $all | Where-Object { $_.Name -eq 'dev0.exe' }
$ids = New-Object 'System.Collections.Generic.HashSet[int]'
$q = New-Object 'System.Collections.Generic.Queue[int]'
foreach ($r in $roots) { if ($ids.Add([int]$r.ProcessId)) { $q.Enqueue([int]$r.ProcessId) } }
while ($q.Count -gt 0) {
  $p = $q.Dequeue()
  foreach ($c in ($all | Where-Object { $_.ParentProcessId -eq $p })) {
    if ($ids.Add([int]$c.ProcessId)) { $q.Enqueue([int]$c.ProcessId) }
  }
}
$all | Where-Object { $ids.Contains([int]$_.ProcessId) } |
  Group-Object Name |
  ForEach-Object {
    $priv = ($_.Group | ForEach-Object { [double]$byId[[int]$_.ProcessId].WorkingSetPrivate } | Measure-Object -Sum).Sum
    $tot  = ($_.Group | Measure-Object WorkingSetSize -Sum).Sum
    "{0} x{1}: PrivWS={2:N1} MB | TotalWS={3:N1} MB" -f $_.Name, $_.Count, ($priv/1MB), ($tot/1MB)
  }
```
