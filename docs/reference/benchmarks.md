# Footprint & Benchmarks

`dev0` avoids both the Linux VM / WSL 2 memory cost of Docker Desktop and the bundled-Chromium overhead of Electron by pairing a native Go binary with Windows WebView2 and running local daemons directly inside Windows Job Objects.

## Tool Comparison

| Feature | dev0 | Laragon | XAMPP | Docker Desktop |
| --- | --- | --- | --- | --- |
| Runtime model | Native Windows binaries (Job Objects) | Native Windows binaries | Native Windows binaries | Linux VM / WSL 2 containers |
| Desktop shell | Go + Wails + system WebView2 | Native Windows GUI | Native control panel | Electron + daemon |
| Binary / stack footprint | `45.15 MiB` `dev0.exe` + `24.33 MiB` `dev0d.exe` (stripped baseline); downloads only needed runtimes | Lightweight app; bundles or adds runtimes | Heavy all-in-one bundle | Large installer + VM disk + idle daemon RAM |
| Custom services | Declarative `services.d/*.json` | Manual / menu-based | Fixed stack | `docker-compose.yml` |
| Auto `.test` + local TLS | Built-in (`--sync-hosts`, per-user CA trust) | Built-in | Manual config | Manual proxy / certs |
| Built-in DB, Redis, SSH & PR tools | Yes | External tools (HeidiSQL, Cmder) | phpMyAdmin only | Separate tools |
| Least-privilege GUI | Never runs GUI as Admin | Often needs Admin | Often needs Admin | Privileged backend service |

## Measured `v12.0.0` Engineering Footprint

| Metric | Measured (`amd64`) | Notes |
| --- | --- | --- |
| `dev0.exe` binary size (stripped) | `45.15 MiB` | `-trimpath -tags production -ldflags "-s -w -H windowsgui"`; `-2.09 MiB` vs `v11.0.0` (`47.24 MiB`) via gzipped `embed.tar.gz` assets (`<= 48 MiB` budget) |
| `dev0d.exe` binary size (stripped) | `24.33 MiB` | `-trimpath -ldflags "-s -w"`; within `<= 25 MiB` budget (decoupled from `internal/downloader` via `internal/runtimescan`; `IPC v11`, live data plane, unified `mcpcore` Hub `23/23` tools) |
| Eager `index.js` chunk | `73.39 kB` raw / `24.19 kB` gz | Within `<= 80 kB / <= 26 kB` gz CI budget |
| Weekly Go fuzz targets | `84` | `6×14` sharded matrix + PR `5s` touched-package smoke |
| Frontend & E2E suites | `322` unit tests (`52` files) · `30` E2E specs (`129` tests) | Parallel `fullyParallel` + `2×` CI matrix shards; `svelte-check --fail-on-warnings`: **`0` errors, `0` warnings** |
| Generated Wails v3 surface | `16` services / `689` methods / `3` enums / `379` models | `frontend/bindings/` |
| Modularity ceilings (`arch_test.go`) | `496` Go files (`<= 800`), `351` `.svelte` files (`<= 450`) | Zero grandfathered exceptions; `noctx` enabled, `golangci-lint` `0 issues.` |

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
