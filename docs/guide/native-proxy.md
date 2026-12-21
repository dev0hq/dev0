# Native Go Proxy & FastCGI Engine

Starting in `v3.0.0`, `dev0` includes a pure-Go loopback reverse proxy, static file server, and PHP FastCGI v1 client (`internal/proxy`) as an **opt-in 4th selectable engine** (`"native"`) alongside `nginx`, `caddy`, and `apache`.

The default engine stays **`"nginx"`** — opting into `"native"` is explicit.

## Selecting the Engine

### Global (`config.json` `schemaVersion: 3`)

Set `proxy.engine` (or `network.webServer`) to `"native"`:

```json
{
  "network": {
    "webServer": "native"
  },
  "proxy": {
    "engine": "native",
    "httpPort": 80,
    "httpsPort": 443,
    "trafficCapture": false
  }
}
```

Valid engines: `"nginx"` *(default)*, `"caddy"`, `"apache"`, `"native"`. Port bounds: `1–65535`.

### Per-Project (`.dev0.json` `schemaVersion: 3`)

```json
{
  "proxy": {
    "engine": "native",
    "httpPort": 8080,
    "httpsPort": 8443,
    "trafficCapture": false
  }
}
```

## Key Features

### 1. Strict Loopback Binding

`ValidateLoopbackListenAddr` enforces that both `HTTPAddr` and `HTTPSAddr` bind strictly to `127.0.0.1` or `::1` via `config.ValidateLoopbackBindAddress`. Non-loopback bindings are rejected before any socket opens.

### 2. Zero-Downtime Atomic Hot-Swap (`RouteTable`)

[`internal/proxy/router.go`](../../internal/proxy/router.go) stores the immutable route snapshot behind an `atomic.Pointer[routeSnapshot]`:

- Request dispatch performs lock-free lookups by normalized `Host` header.
- `Server.Reload(routes)` validates **every** route first (domain syntax, duplicate detection, port ranges, TLS cert/key presence), then swaps the pointer atomically.
- If validation fails, the previous route table remains active untouched.

### 3. Dynamic SNI TLS 1.2+ with HTTP/2 ALPN (`SNIStore`)

[`internal/proxy/tls_sni.go`](../../internal/proxy/tls_sni.go) configures `tls.Config` with:

- `MinVersion: tls.VersionTLS12`
- `NextProtos: []string{"h2", "http/1.1"}`
- Dynamic `GetCertificate` lookup against the active `RouteTable` (using normalized SNI server name).
- Bounded LRU certificate cache (`defaultMaxTLSCache = 256`) that automatically reloads keypairs when cert/key paths, modification times, or file sizes change, plus explicit `Invalidate(domain)`.

### 4. Reverse Proxy, WebSocket & SSE Passthrough

For routes with `proxyPort > 0`, `serveReverseProxy` forwards to `http://127.0.0.1:<proxyPort>` using `httputil.ReverseProxy`:

- `FlushInterval: -1` flushes Server-Sent Events (SSE) and streaming responses immediately.
- `tapResponseWriter` implements `http.Flusher`, `http.Hijacker`, and `Unwrap()`, preserving WebSocket upgrades and streaming when traffic capture is enabled.
- Preserves the incoming `Host`, sets `X-Forwarded-*` (including `X-Forwarded-Proto: https` when TLS is active), and sets `X-Real-IP`.
- Uses a dedicated `http.Transport` with `Proxy: nil` (no accidental outbound system proxy routing).

### 5. PHP FastCGI v1 Client & Path Confinement

[`internal/proxy/fcgi.go`](../../internal/proxy/fcgi.go) implements FastCGI v1 directly in pure Go (no external proxy binary required):

- **Strict document-root confinement:** `ResolveStaticPath` and `ResolveScriptFilename` reject null bytes, control chars, backslashes, invalid UTF-8, explicit `..` segments, and symlinks resolving outside `docRoot` (including ancestor symlink checks for non-existent paths).
- **Safe `PATH_INFO` handling:** splits `.php/...` URLs cleanly and falls back to `index.php` for directory requests (or `index.html` for static sites).
- **Hard protocol limits:**
  - `FastCGITimeout`: `60s` default.
  - `MaxBodyBytes` (`fcgiDefaultMaxStdin`): `32 MiB`.
  - `fcgiMaxHeaderBytes`: `64 KiB`.
  - `fcgiMaxStderrBytes`: `16 KiB`.
  - `fcgiMaxParamLen`: `1 MiB`.
- **Hardening:** strips `HTTP_PROXY` to prevent *httpoxy*, drops hop-by-hop headers from CGI responses, validates `Status` codes (`100–599`), rejects CRLF/malformed headers, and verifies 8-byte record padding and `FCGI_REQUEST_COMPLETE`.

### 6. Optional Traffic Capture Tap

`Server.SetTap(fn)` atomically installs or clears an in-process `TapFunc` via `atomic.Pointer[TapFunc]`:

- Default off (`proxy.trafficCapture: false`, zero overhead when `nil`).
- Captures request/response metadata, headers, and bodies capped at `256 KiB` (`defaultMaxTapBodyBytes`), setting `Truncated: true` when clipped.
- Skips body buffering for WebSocket upgrade requests (`Upgrade: websocket`).
- Uses only stdlib types (`TapEvent`), keeping `internal/proxy` decoupled from `internal/app`.

## Default Timeouts

| Setting | Default |
| --- | --- |
| `ReadHeaderTimeout` | `10s` |
| `IdleTimeout` | `120s` |
| `FastCGITimeout` | `60s` |
| `MaxTLSCache` | `256` entries |
| `MaxTapBodyBytes` | `256 KiB` |

## Fuzzing & Verification

`internal/proxy` ships two fuzz targets in [`internal/proxy/fuzz_test.go`](../../internal/proxy/fuzz_test.go):

- `FuzzProxyRouter` — fuzzes host normalization, route validation, and document-root confinement.
- `FuzzFastCGIRecord` — fuzzes FastCGI v1 wire record decoding and padding invariants.

```powershell
go test ./internal/proxy/...
```
