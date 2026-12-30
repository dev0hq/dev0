package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/httpclient"
	"github.com/dev0hq/dev0/internal/phpmgr"
	"github.com/dev0hq/dev0/internal/proxy"
	"github.com/dev0hq/dev0/internal/vhosts"
)

// NativeProxyStatus describes the live state of the in-process pure-Go reverse proxy.
type NativeProxyStatus struct {
	Running          bool   `json:"running"`
	HTTPAddr         string `json:"httpAddr,omitempty"`
	HTTPSAddr        string `json:"httpsAddr,omitempty"`
	RouteCount       int    `json:"routeCount"`
	FastCGIKeepAlive bool   `json:"fastCgiKeepAlive"`
	HTTPOnlyFallback bool   `json:"httpOnlyFallback,omitempty"`
	LastError        string `json:"lastError,omitempty"`
}

type nativeProxyBridge struct {
	mu               sync.Mutex
	srv              *proxy.Server
	httpAddr         string
	httpsAddr        string
	bindAddr         string
	fcgiKeepAlive    bool
	httpOnlyFallback bool
	routeCount       int
	lastErr          string
	tap              proxy.TapFunc
}

func isNativeProxyActive(cfg config.Config) bool {
	return strings.EqualFold(strings.TrimSpace(cfg.Proxy.Engine), "native")
}

func daemonOwnsProxy(deps Deps, cfg config.Config) bool {
	return !deps.InProcess && cfg.Daemon.Enabled && DaemonOwnershipConfigFromConfig(cfg.Daemon).OwnProxy
}

func resolveNativeProxyAddrs(cfg config.Config) (bindAddr, httpAddr, httpsAddr string) {
	return proxy.ResolveAddrs(cfg)
}

// Start launches the native pure-Go proxy on boot when configured as the active engine,
// or auto-syncs external web server vhosts (Nginx/Caddy/Apache) when WWWRoots are configured.
func (m *SitesModule) Start(ctx context.Context) {
	_, deps, err := m.state()
	if err != nil {
		return
	}
	cfg := deps.Config()
	if isNativeProxyActive(cfg) {
		if !daemonOwnsProxy(deps, cfg) {
			_, _ = m.syncNativeProxy(ctx, true)
		}
		return
	}
	if deps.Paths.BaseDir != "" && len(cfg.WWWRoots) > 0 {
		m.autoSyncWebServer(true)
	}
}

// OnConfigChanged reacts to Settings saves by refreshing daemon ownership flags and
// starting, reloading, or stopping the native proxy (or auto-syncing external web configs).
func (m *SitesModule) OnConfigChanged(prev, next config.Config) {
	_, deps, err := m.state()
	if err != nil {
		return
	}
	if !deps.InProcess && (prev.Daemon != next.Daemon || prev.Proxy != next.Proxy || prev.BindAddress != next.BindAddress) {
		notifyDaemonConfigReload(prev.Daemon, next.Daemon)
	}
	if !isNativeProxyActive(next) {
		m.stopNativeProxy()
		changed := prev.Proxy.Engine != next.Proxy.Engine ||
			prev.TLD != next.TLD ||
			prev.BindAddress != next.BindAddress ||
			prev.ActivePHP != next.ActivePHP ||
			!slices.Equal(prev.WWWRoots, next.WWWRoots)
		if changed && deps.Paths.BaseDir != "" {
			m.autoSyncWebServer(true)
		}
		return
	}
	if daemonOwnsProxy(deps, next) {
		m.stopNativeProxy()
		return
	}
	ctx := deps.StopCtx
	if ctx == nil {
		ctx = context.Background()
	}
	_, _ = m.syncNativeProxy(ctx, true)
}

func notifyDaemonConfigReload(prevCfg, nextCfg config.DaemonConfig) {
	if !prevCfg.Enabled && !nextCfg.Enabled {
		return
	}
	go func() {
		ep, err := daemon.DefaultEndpoint()
		if err != nil || ep == "" {
			return
		}
		client := daemon.NewClient(ep, 2*time.Second)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		var out map[string]any
		_ = client.Call(ctx, "daemon.config.reload", nil, &out)
	}()
}

// SetProxyTap attaches or clears a tap callback invoked for every request served by the native proxy.
// The callback persists across proxy restarts triggered by configuration changes.
//
// Integrator hookup (3 lines in app.go after modules initialize):
//
//	sitesMod.SetProxyTap(func(ev proxy.TapEvent) {
//		if a.GetConfig().Proxy.TrafficCapture { httpMod.trafficProxy().Record(NativeProxyTapToExchange(ev)) }
//	})
func (m *SitesModule) SetProxyTap(fn proxy.TapFunc) {
	b := m.ensureProxyBridge()
	b.mu.Lock()
	b.tap = fn
	srv := b.srv
	b.mu.Unlock()
	if srv != nil {
		srv.SetTap(fn)
	}
}

// NativeProxyTapToExchange converts a proxy.TapEvent into a redacted-ready httpclient.CapturedExchange.
func NativeProxyTapToExchange(ev proxy.TapEvent) httpclient.CapturedExchange {
	capturedAt := ""
	if !ev.CapturedAt.IsZero() {
		capturedAt = ev.CapturedAt.UTC().Format(time.RFC3339Nano)
	}
	return httpclient.CapturedExchange{
		Method:      ev.Method,
		URL:         ev.URL,
		Host:        ev.Host,
		StatusCode:  ev.StatusCode,
		DurationMs:  ev.DurationMs,
		ReqHeaders:  flattenHTTPHeader(ev.ReqHeaders),
		ReqBody:     string(ev.ReqBody),
		RespHeaders: flattenHTTPHeader(ev.RespHeaders),
		RespBody:    string(ev.RespBody),
		CapturedAt:  capturedAt,
		Truncated:   ev.Truncated,
	}
}

func flattenHTTPHeader(h http.Header) map[string]string {
	if len(h) == 0 {
		return map[string]string{}
	}
	out := make(map[string]string, len(h))
	for k, vals := range h {
		out[k] = strings.Join(vals, ", ")
	}
	return out
}

func (m *SitesModule) ensureProxyBridge() *nativeProxyBridge {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.proxyBridge == nil {
		m.proxyBridge = &nativeProxyBridge{}
	}
	return m.proxyBridge
}

func (m *SitesModule) stopNativeProxy() {
	b := m.ensureProxyBridge()
	b.mu.Lock()
	srv := b.srv
	b.srv = nil
	b.httpAddr = ""
	b.httpsAddr = ""
	b.bindAddr = ""
	b.httpOnlyFallback = false
	b.routeCount = 0
	b.lastErr = ""
	b.mu.Unlock()
	if srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Stop(ctx)
	}
}

func (m *SitesModule) nativeProxyStatus() NativeProxyStatus {
	b := m.ensureProxyBridge()
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.srv == nil || !b.srv.Running() {
		return NativeProxyStatus{
			Running:          false,
			RouteCount:       b.routeCount,
			FastCGIKeepAlive: b.fcgiKeepAlive,
			LastError:        b.lastErr,
		}
	}
	return NativeProxyStatus{
		Running:          true,
		HTTPAddr:         b.srv.HTTPAddr(),
		HTTPSAddr:        b.srv.HTTPSAddr(),
		RouteCount:       b.routeCount,
		FastCGIKeepAlive: b.srv.FastCGIKeepAlive(),
		HTTPOnlyFallback: b.httpOnlyFallback,
		LastError:        b.lastErr,
	}
}

var queryDaemonProxyStatusFn = QueryDaemonProxyStatus

func daemonProxyOwnerToNativeStatus(dst daemon.ProxyOwnerStatus, bindAddr string) NativeProxyStatus {
	bind := strings.TrimSpace(bindAddr)
	if bind == "" {
		bind = "127.0.0.1"
	}
	httpAddr := ""
	if dst.HTTPPort > 0 {
		httpAddr = net.JoinHostPort(bind, strconv.Itoa(dst.HTTPPort))
	}
	httpsAddr := ""
	if dst.HTTPSPort > 0 {
		httpsAddr = net.JoinHostPort(bind, strconv.Itoa(dst.HTTPSPort))
	}
	return NativeProxyStatus{
		Running:          dst.Running,
		HTTPAddr:         httpAddr,
		HTTPSAddr:        httpsAddr,
		RouteCount:       dst.Routes,
		FastCGIKeepAlive: dst.FastCGIKeepAlive,
		HTTPOnlyFallback: dst.HTTPOnlyFallback,
		LastError:        dst.LastError,
	}
}

// GetNativeProxyStatus returns the current status of the built-in Go reverse proxy,
// querying dev0d IPC v6 `proxy.status` when daemon.ownProxy is active.
func (api *SitesAPI) GetNativeProxyStatus() NativeProxyStatus {
	if _, deps, err := api.m.state(); err == nil && deps.Config != nil {
		cfg := deps.Config()
		if daemonOwnsProxy(deps, cfg) {
			ctx, cancel := context.WithTimeout(context.Background(), daemonListTimeout)
			defer cancel()
			dst, qErr := queryDaemonProxyStatusFn(ctx, "")
			if qErr != nil {
				return NativeProxyStatus{
					Running:          false,
					FastCGIKeepAlive: cfg.Proxy.FastCGIKeepAlive,
					LastError:        qErr.Error(),
				}
			}
			return daemonProxyOwnerToNativeStatus(dst, cfg.BindAddress)
		}
	}
	return api.m.nativeProxyStatus()
}

func (m *SitesModule) reloadNativeProxyIfRunning() {
	b := m.ensureProxyBridge()
	b.mu.Lock()
	running := b.srv != nil && b.srv.Running()
	b.mu.Unlock()
	if !running {
		return
	}
	_, deps, err := m.state()
	if err != nil {
		return
	}
	ctx := deps.StopCtx
	if ctx == nil {
		ctx = context.Background()
	}
	_, _ = m.syncNativeProxy(ctx, true)
}

func (m *SitesModule) syncNativeProxy(ctx context.Context, startIfStopped bool) (NativeProxyStatus, error) {
	_, deps, err := m.state()
	if err != nil {
		return NativeProxyStatus{}, err
	}
	cfg := deps.Config()
	bindAddr, httpAddr, httpsAddr := resolveNativeProxyAddrs(cfg)
	routes := m.buildProxyRoutes(deps, cfg, bindAddr)

	b := m.ensureProxyBridge()
	b.mu.Lock()
	srv := b.srv
	sameAddrs := srv != nil && srv.Running() &&
		b.httpAddr == httpAddr &&
		b.httpsAddr == httpsAddr &&
		b.bindAddr == bindAddr &&
		b.fcgiKeepAlive == cfg.Proxy.FastCGIKeepAlive
	tapFn := b.tap
	b.mu.Unlock()

	if sameAddrs {
		if rErr := srv.Reload(routes); rErr != nil {
			b.mu.Lock()
			b.lastErr = rErr.Error()
			b.mu.Unlock()
			if deps.Log != nil {
				deps.Log("proxy", "warn", fmt.Sprintf("native proxy reload failed: %v", rErr))
			}
			return m.nativeProxyStatus(), rErr
		}
		b.mu.Lock()
		b.routeCount = len(routes)
		if !b.httpOnlyFallback {
			b.lastErr = ""
		}
		b.mu.Unlock()
		if deps.Log != nil {
			deps.Log("proxy", "ok", fmt.Sprintf("native proxy reloaded %d route(s)", len(routes)))
		}
		return m.nativeProxyStatus(), nil
	}

	if !startIfStopped {
		b.mu.Lock()
		b.routeCount = len(routes)
		b.fcgiKeepAlive = cfg.Proxy.FastCGIKeepAlive
		b.mu.Unlock()
		return m.nativeProxyStatus(), nil
	}

	// Stop previous listener before rebinding on updated addresses.
	m.stopNativeProxy()

	if ctx == nil {
		ctx = context.Background()
	}
	newSrv, sErr := proxy.NewServerFromConfigWithPaths(cfg, deps.Paths, routes, tapFn, func(format string, args ...any) {
		if deps.Log != nil {
			deps.Log("proxy", "warn", fmt.Sprintf(format, args...))
		}
	})
	if sErr != nil {
		b.mu.Lock()
		b.lastErr = sErr.Error()
		b.routeCount = len(routes)
		b.fcgiKeepAlive = cfg.Proxy.FastCGIKeepAlive
		b.mu.Unlock()
		if deps.Log != nil {
			deps.Log("proxy", "err", fmt.Sprintf("native proxy init failed: %v", sErr))
		}
		return m.nativeProxyStatus(), sErr
	}

	httpOnly, fallbackErr, startErr := newSrv.StartWithHTTPFallback(ctx)
	if startErr != nil {
		b.mu.Lock()
		b.lastErr = startErr.Error()
		b.routeCount = len(routes)
		b.fcgiKeepAlive = cfg.Proxy.FastCGIKeepAlive
		b.httpOnlyFallback = false
		b.mu.Unlock()
		if deps.Log != nil {
			deps.Log("proxy", "err", fmt.Sprintf("native proxy start failed (%s / %s): %v", httpAddr, httpsAddr, startErr))
		}
		return m.nativeProxyStatus(), startErr
	}

	lastErr := ""
	if httpOnly && fallbackErr != nil {
		lastErr = fallbackErr.Error()
	}
	b.mu.Lock()
	b.srv = newSrv
	b.httpAddr = httpAddr
	b.httpsAddr = httpsAddr
	b.bindAddr = bindAddr
	b.fcgiKeepAlive = cfg.Proxy.FastCGIKeepAlive
	b.httpOnlyFallback = httpOnly
	b.routeCount = len(routes)
	b.lastErr = lastErr
	b.mu.Unlock()
	if deps.Log != nil {
		if httpOnly {
			deps.Log("proxy", "warn", fmt.Sprintf("native proxy listening on %s (HTTP-only fallback; https bind failed: %v) with %d route(s)", newSrv.HTTPAddr(), fallbackErr, len(routes)))
		} else {
			deps.Log("proxy", "ok", fmt.Sprintf("native proxy listening on %s (https %s) with %d route(s)", newSrv.HTTPAddr(), newSrv.HTTPSAddr(), len(routes)))
		}
	}
	return m.nativeProxyStatus(), nil
}

func (m *SitesModule) buildProxyRoutes(deps Deps, cfg config.Config, bindAddr string) []proxy.Route {
	var versions []phpmgr.PHPVersion
	if deps.ListPHPVersions != nil {
		versions = deps.ListPHPVersions()
	}
	sites := m.sitesWithAliases(deps)
	routes := make([]proxy.Route, 0, len(sites))
	usedHosts := make(map[string]bool, len(sites)*2)

	for _, s := range sites {
		if vhosts.ValidateDomain(s.Domain) != nil {
			continue
		}
		normDomain, err := proxy.NormalizeHost(s.Domain)
		if err != nil || usedHosts[normDomain] {
			continue
		}
		usedHosts[normDomain] = true

		var aliases []string
		for _, a := range s.Aliases {
			na, aErr := proxy.NormalizeHost(a)
			if aErr != nil || usedHosts[na] {
				continue
			}
			usedHosts[na] = true
			aliases = append(aliases, na)
		}

		phpPort := 0
		if !strings.EqualFold(strings.TrimSpace(s.Runtime), "static") {
			sitePHP := ""
			if s.Manifest != nil {
				sitePHP = s.Manifest.PHPVersion
			}
			phpPort = phpmgr.ResolvePort(versions, cfg.ActivePHP, sitePHP, 9000)
		}

		rt := proxy.Route{
			Domain:      normDomain,
			Aliases:     aliases,
			DocRoot:     s.DocRoot,
			Runtime:     s.Runtime,
			BindAddress: bindAddr,
			ProxyPort:   s.ProxyPort,
			PHPPort:     phpPort,
		}
		if s.TLSEnabled {
			certFile := filepath.Join(deps.Paths.CertsDir, s.Domain+".crt")
			keyFile := filepath.Join(deps.Paths.CertsDir, s.Domain+".key")
			if _, cErr := os.Stat(certFile); cErr == nil {
				if _, kErr := os.Stat(keyFile); kErr == nil {
					rt.TLSEnabled = true
					rt.CertFile = certFile
					rt.KeyFile = keyFile
				}
			}
		}
		if wsManifest, _, mErr := config.LoadWorkspaceManifest(s.Path); mErr == nil && wsManifest != nil && len(wsManifest.Routes) > 0 {
			rt.PathRoutes = workspaceRoutesToProxy(wsManifest.Routes, bindAddr)
		}
		routes = append(routes, rt)
	}
	return routes
}

func workspaceRoutesToProxy(in []config.WorkspaceRouteV2, bindAddr string) []proxy.PathRoute {
	out := make([]proxy.PathRoute, 0, len(in))
	for _, r := range in {
		prefix := strings.TrimSpace(r.Path)
		if prefix == "" || !strings.HasPrefix(prefix, "/") {
			continue
		}
		target := strings.TrimSpace(r.ProxyPass)
		if target == "" {
			target = strings.TrimSpace(r.Target)
		}
		if target == "" {
			continue
		}
		var cand proxy.PathRoute
		if port, err := strconv.Atoi(strings.TrimPrefix(target, ":")); err == nil && port > 0 && port <= 65535 {
			cand = proxy.PathRoute{
				Prefix:      prefix,
				BindAddress: bindAddr,
				ProxyPort:   port,
			}
		} else {
			cand = proxy.PathRoute{
				Prefix: prefix,
				Target: target,
			}
		}
		// Validate individually so one malformed workspace route never breaks all other sites.
		if _, err := proxy.NewRouteTable(proxy.Route{Domain: "validate.test", PathRoutes: []proxy.PathRoute{cand}}); err == nil {
			out = append(out, cand)
		}
	}
	return out
}

func (m *SitesModule) renderNativeRoutesJSON(deps Deps) (string, error) {
	cfg := deps.Config()
	bindAddr, _, _ := resolveNativeProxyAddrs(cfg)
	routes := m.buildProxyRoutes(deps, cfg, bindAddr)
	data, err := json.MarshalIndent(routes, "", "  ")
	if err != nil {
		return "", err
	}
	return string(data) + "\n", nil
}
