# Native Go Proxy & FastCGI Engine

Starting in **`v4.0.0`**, `dev0`'s pure-Go loopback reverse proxy, static file server, and PHP FastCGI v1 client (`internal/proxy`) is the **default engine (`"native"`) for fresh installs**.

::: info Existing configs preserved
Upgrading an existing `v2`/`v3`/`v4` `config.json` preserves your saved `"nginx"`, `"caddy"`, or `"apache"` choice unchanged. All 4 engines (`native`, `nginx`, `caddy`, `apache`) remain selectable in **Settings → Stack & Network** and stack profiles.
:::

## Selecting the Engine

### Global (`config.json` `schemaVersion: 10`)

`config.json` v10 configures the proxy under `proxy.engine` (`/schemas/config.v10.schema.json`):

```json
{
  "proxy": {
    "engine": "native",
    "httpPort": 80,
    "httpsPort": 443,
    "trafficCapture": false
  }
}
```

Valid engines: `"native"` *(fresh default)*, `"nginx"`, `"caddy"`, `"apache"`. Port bounds: `1–65535`. If port `80`/`443` is busy, `dev0` reports the exact owning PID from `internal/ports` and lets you configure fallback ports (e.g. `8080`/`8443`).

### Per-Project (`.dev0.json` `schemaVersion: 10`)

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

- Lock-free lookup by normalized `Host` header, supporting per-site **Aliases** and **path-prefix routes** (`/api` → upstream port).
- `Server.Reload(routes)` validates **every** route first (domain syntax, duplicate detection, port ranges, TLS cert/key presence), then swaps the pointer atomically on every `SyncVhostsNow`.
- If validation fails, the previous route table remains active untouched.

### 3. Dynamic SNI TLS 1.2+ with HTTP/2 ALPN & Auto-Renewal

[`internal/proxy/tls_sni.go`](../../internal/proxy/tls_sni.go) configures `tls.Config` with `MinVersion: tls.VersionTLS12`, `NextProtos: []string{"h2", "http/1.1"}`, dynamic `GetCertificate` lookup, and a bounded `256`-entry LRU cache that reloads updated certs automatically. Leaf certificates generated in `internal/vhosts/tls.go` auto-renew within `30` days of expiry.

### 4. Reverse Proxy, WebSocket & SSE Passthrough

For routes with `proxyPort > 0`, `serveReverseProxy` forwards to the configured loopback target using `httputil.ReverseProxy` with `FlushInterval: -1` (instant SSE flush), `http.Hijacker` support (WebSockets), `X-Forwarded-*` / `X-Real-IP` headers, HTTP→HTTPS redirect when TLS is enabled, and `Proxy: nil` transport isolation.

### 5. PHP FastCGI v1 Client, Front-Controller Fallback & Keep-Alive Pool

[`internal/proxy/fcgi.go`](../../internal/proxy/fcgi.go) implements FastCGI v1 directly in pure Go:

- **Unix-socket FastCGI (`v11.0.0`):** Supports `unix:///path.sock` FastCGI dialing on macOS/Linux (`fcgi_dial_other.go`) alongside TCP pools.
- **Cleartext `h2c` & gRPC-Web (`v11.0.0`):** Supports stdlib `http.Protocols` cleartext HTTP/2 (`h2c`) and gRPC-Web upstream proxying.

- **Front-controller `/index.php` fallback:** cleanly routes Laravel, Symfony, and WordPress pretty URLs (e.g. `/users/42` → `public/index.php`) with accurate `SCRIPT_FILENAME` and `PATH_INFO`.
- **Streaming `FCGI_STDIN` & optional `FCGI_KEEP_CONN` pool:** streams request bodies in chunks instead of pre-buffering and reuses FastCGI connections safely across concurrent PHP-CGI workers.
- **Strict document-root confinement:** rejects null bytes, control chars, backslashes, invalid UTF-8, `..` traversal, and symlinks escaping `docRoot`.
- **Hardening & caps:** strips `HTTP_PROXY` (*httpoxy* protection), drops hop-by-hop headers, validates CGI `Status` (`100–599`), and caps headers (`64 KiB`), stderr (`16 KiB`), params (`1 MiB`), and body (`32 MiB`).

### 6. Live HTTP Traffic Inspector Integration

When `proxy.trafficCapture: true`, `Server.SetTap` feeds `TrafficProxy.Record` in real time over `EventBus` (`http:traffic-captured`), allowing one-click **Replay** and **"Save as Assertion"** in the **HTTP → Traffic** tab with `256 KiB` body caps and automatic header/secret redaction.

## Fuzzing & Verification

`internal/proxy` ships two fuzz targets in [`internal/proxy/fuzz_test.go`](../../internal/proxy/fuzz_test.go):

- `FuzzProxyRouter` — host normalization, route validation, and document-root confinement.
- `FuzzFastCGIRecord` — FastCGI v1 wire record decoding and padding invariants.

```powershell
go test ./internal/proxy/...
```
