package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/httpclient"
	"github.com/dev0hq/dev0/internal/phpmgr"
	"github.com/dev0hq/dev0/internal/services"
	"github.com/dev0hq/dev0/internal/vhosts"
)

// TrafficProxy returns the daemon-owned TrafficProxy capture ring (lazily initialized if nil).
func (h *daemonRuntimeHost) TrafficProxy() *httpclient.TrafficProxy {
	if h == nil {
		return nil
	}
	h.tpMu.Lock()
	if h.trafficProxy == nil {
		h.trafficProxy = httpclient.NewTrafficProxy(redactDaemonText)
	}
	tp := h.trafficProxy
	h.tpMu.Unlock()
	return tp
}

// recordDaemonProxyTap converts a daemon ProxyTapEvent into a redacted CapturedExchange
// stored inside the daemon TrafficProxy ring so proxy_recent_requests works headless.
func recordDaemonProxyTap(tp *httpclient.TrafficProxy, ev daemon.ProxyTapEvent) {
	if tp == nil {
		return
	}
	host := strings.TrimSpace(ev.Host)
	if host == "" {
		host = strings.TrimSpace(ev.RouteDomain)
	}
	displayURL := ev.URL
	if host != "" && !strings.HasPrefix(strings.ToLower(displayURL), "http://") && !strings.HasPrefix(strings.ToLower(displayURL), "https://") {
		if displayURL == "" || displayURL[0] != '/' {
			displayURL = "/" + displayURL
		}
		displayURL = "http://" + host + displayURL
	}
	capturedAt := ev.CapturedAt
	if strings.TrimSpace(capturedAt) == "" {
		capturedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	tp.Record(httpclient.CapturedExchange{
		Method:      ev.Method,
		URL:         displayURL,
		Host:        host,
		StatusCode:  ev.StatusCode,
		DurationMs:  ev.DurationMs,
		ReqHeaders:  ev.ReqHeaders,
		ReqBody:     ev.ReqBody,
		RespHeaders: ev.RespHeaders,
		RespBody:    ev.RespBody,
		CapturedAt:  capturedAt,
		Truncated:   ev.Truncated,
	})
}

func (h *daemonRuntimeHost) loadCfg() config.Config {
	if h == nil {
		return config.Config{}
	}
	cfg, err := config.Load(h.paths)
	if err != nil {
		return config.Defaults(h.paths)
	}
	return cfg
}

func (h *daemonRuntimeHost) discoverSitesWithAliases(cfg config.Config) []vhosts.Site {
	sites := vhosts.DiscoverSites(cfg.WWWRoots, cfg.TLD, h.paths.CertsDir)
	if h.db != nil {
		if registered, rerr := h.db.ListRegisteredSites(); rerr == nil && len(registered) > 0 {
			seen := make(map[string]bool, len(sites))
			for _, s := range sites {
				seen[strings.ToLower(s.Domain)] = true
			}
			for _, rs := range registered {
				if seen[strings.ToLower(rs.Domain)] {
					continue
				}
				if _, serr := os.Stat(rs.Path); serr != nil {
					continue
				}
				seen[strings.ToLower(rs.Domain)] = true
				sites = append(sites, vhosts.BuildSiteFromPath(rs.ID, rs.Domain, rs.Path, rs.Runtime, rs.ProxyPort, rs.TLSEnabled, cfg.TLD, h.paths.CertsDir, true))
			}
		}
	}
	return daemonSitesWithAliases(sites, h.db)
}

// BuildPHPPoolSpecs discovers PHP runtimes and site counts for daemon-owned PHP-CGI pool control.
func (h *daemonRuntimeHost) BuildPHPPoolSpecs() []services.PHPPoolSpec {
	if h == nil {
		return []services.PHPPoolSpec{}
	}
	cfg := h.loadCfg()
	versions := phpmgr.ScanVersions(h.paths.RuntimesDir, nil)
	siteCounts := make(map[string]int)
	active := strings.TrimSpace(cfg.ActivePHP)
	for _, s := range h.discoverSitesWithAliases(cfg) {
		if !strings.EqualFold(s.Runtime, "php") {
			continue
		}
		ver := active
		if s.Manifest != nil && strings.TrimSpace(s.Manifest.PHPVersion) != "" {
			ver = strings.TrimSpace(s.Manifest.PHPVersion)
		}
		if ver != "" {
			siteCounts[ver]++
		} else if len(versions) > 0 {
			siteCounts[versions[0].Version]++
		}
	}
	specs := make([]services.PHPPoolSpec, 0, len(versions))
	for i, v := range versions {
		port := v.Port
		if port < 1024 || port > 65535 {
			port = 9080 + i
		}
		count := siteCounts[v.Version]
		for sv, n := range siteCounts {
			if sv != v.Version && strings.HasPrefix(v.Version, sv) {
				count += n
			}
		}
		workers := services.MinPHPPoolWorkers
		if h.mgr != nil {
			workers = h.mgr.GetPHPPoolWorkers(v.Version)
		}
		specs = append(specs, services.PHPPoolSpec{
			Version:   v.Version,
			CGIExe:    v.CGIExe,
			Port:      port,
			SiteCount: count,
			Workers:   workers,
		})
	}
	return specs
}

// ListPHPPools returns all detected PHP-CGI pools with live status and telemetry.
func (h *daemonRuntimeHost) ListPHPPools() []services.PHPPoolStatus {
	if h == nil || h.mgr == nil {
		return []services.PHPPoolStatus{}
	}
	return h.mgr.ListPHPPools(h.BuildPHPPoolSpecs())
}

// StartPHPPool starts a dedicated loopback PHP-CGI pool for version using its configured worker count.
func (h *daemonRuntimeHost) StartPHPPool(version string) (services.PHPPoolStatus, error) {
	if h == nil || h.mgr == nil {
		return services.PHPPoolStatus{}, errors.New("service manager unavailable")
	}
	return h.StartPHPPoolWithWorkers(version, h.mgr.GetPHPPoolWorkers(version))
}

// StartPHPPoolWithWorkers starts a dedicated loopback PHP-CGI pool for version with 1..4 workers.
func (h *daemonRuntimeHost) StartPHPPoolWithWorkers(version string, workers int) (services.PHPPoolStatus, error) {
	if h == nil || h.mgr == nil {
		return services.PHPPoolStatus{}, errors.New("service manager unavailable")
	}
	target := strings.TrimSpace(version)
	if target == "" {
		return services.PHPPoolStatus{}, errors.New("PHP version is required")
	}
	clamped := services.ClampPHPPoolWorkers(workers)
	for _, sp := range h.BuildPHPPoolSpecs() {
		if strings.EqualFold(sp.Version, target) || strings.HasPrefix(sp.Version, target) {
			st, err := h.mgr.StartPHPPoolWithWorkers(sp.Version, sp.CGIExe, sp.Port, clamped)
			if err != nil {
				return st, err
			}
			st.SiteCount = sp.SiteCount
			return st, nil
		}
	}
	return services.PHPPoolStatus{}, fmt.Errorf("PHP version %q not detected", version)
}

// SetPHPPoolWorkers updates the worker count (1..4) for version, restarting cleanly if running.
func (h *daemonRuntimeHost) SetPHPPoolWorkers(version string, workers int) ([]services.PHPPoolStatus, error) {
	if h == nil || h.mgr == nil {
		return nil, errors.New("service manager unavailable")
	}
	target := strings.TrimSpace(version)
	if target == "" {
		return nil, errors.New("PHP version is required")
	}
	clamped := services.ClampPHPPoolWorkers(workers)
	specs := h.BuildPHPPoolSpecs()
	var matched *services.PHPPoolSpec
	for i := range specs {
		if strings.EqualFold(specs[i].Version, target) || strings.HasPrefix(specs[i].Version, target) {
			matched = &specs[i]
			break
		}
	}
	if matched == nil {
		return nil, fmt.Errorf("PHP version %q not detected", version)
	}
	wasRunning := false
	for _, st := range h.mgr.ListPHPPools(specs) {
		if strings.EqualFold(st.Version, matched.Version) && st.Status == "running" {
			wasRunning = true
			break
		}
	}
	h.mgr.SetPHPPoolWorkers(matched.Version, clamped)
	if wasRunning {
		if err := h.mgr.StopPHPPool(matched.Version); err != nil {
			return nil, err
		}
		if _, err := h.mgr.StartPHPPoolWithWorkers(matched.Version, matched.CGIExe, matched.Port, clamped); err != nil {
			return nil, err
		}
	}
	return h.mgr.ListPHPPools(h.BuildPHPPoolSpecs()), nil
}

// StopPHPPool stops a running concurrent PHP-CGI pool for version.
func (h *daemonRuntimeHost) StopPHPPool(version string) error {
	if h == nil || h.mgr == nil {
		return errors.New("service manager unavailable")
	}
	return h.mgr.StopPHPPool(version)
}

// SyncSitePHPPools starts PHP-CGI pools for all versions referenced by discovered PHP sites.
func (h *daemonRuntimeHost) SyncSitePHPPools() ([]services.PHPPoolStatus, error) {
	if h == nil || h.mgr == nil {
		return nil, errors.New("service manager unavailable")
	}
	return h.mgr.SyncPHPPools(h.BuildPHPPoolSpecs())
}

// GetDNSStatus returns the live status of the daemon-owned loopback wildcard DNS responder.
func (h *daemonRuntimeHost) GetDNSStatus() vhosts.DNSStatus {
	if h == nil {
		return vhosts.DNSStatus{Port: vhosts.DefaultDNSPort, TLD: "test"}
	}
	h.dnsMu.Lock()
	srv := h.dnsSrv
	h.dnsMu.Unlock()
	if srv != nil {
		return srv.Status()
	}
	cfg := h.loadCfg()
	port := cfg.DNSPort
	if port == 0 {
		port = vhosts.DefaultDNSPort
	}
	return vhosts.DNSStatus{Running: false, Port: port, TLD: cfg.TLD}
}

// SetLoopbackDNS enables or disables the daemon-owned loopback wildcard DNS responder.
func (h *daemonRuntimeHost) SetLoopbackDNS(ctx context.Context, enabled bool, port int) (vhosts.DNSStatus, error) {
	if h == nil {
		return vhosts.DNSStatus{}, errors.New("daemon runtime host unavailable")
	}
	cfg := h.loadCfg()
	if port == 0 {
		port = cfg.DNSPort
	}
	if port == 0 {
		port = vhosts.DefaultDNSPort
	}
	if err := vhosts.ValidateDNSPort(port); err != nil {
		return vhosts.DNSStatus{}, err
	}
	if !enabled {
		h.StopDNS()
		return vhosts.DNSStatus{Running: false, Port: port, TLD: cfg.TLD}, nil
	}
	domains := vhosts.CollectSiteDomains(h.discoverSitesWithAliases(cfg))
	srv, err := vhosts.NewDNSServerWithBind(cfg.BindAddress, port, cfg.TLD, domains)
	if err != nil {
		return vhosts.DNSStatus{}, err
	}
	h.dnsMu.Lock()
	prev := h.dnsSrv
	h.dnsMu.Unlock()
	if prev != nil && prev.Status().Port == port {
		h.StopDNS()
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := srv.Start(ctx); err != nil {
		return vhosts.DNSStatus{}, err
	}
	h.dnsMu.Lock()
	old := h.dnsSrv
	h.dnsSrv = srv
	h.dnsMu.Unlock()
	if old != nil && old != srv {
		_ = old.Stop()
	}
	return srv.Status(), nil
}

// RefreshDNSDomains updates domains served by the running daemon DNS responder.
func (h *daemonRuntimeHost) RefreshDNSDomains() {
	if h == nil {
		return
	}
	h.dnsMu.Lock()
	srv := h.dnsSrv
	h.dnsMu.Unlock()
	if srv == nil {
		return
	}
	cfg := h.loadCfg()
	srv.SetTLD(cfg.TLD)
	srv.SetDomains(vhosts.CollectSiteDomains(h.discoverSitesWithAliases(cfg)))
}

// StopDNS shuts down the daemon-owned loopback DNS responder if running.
func (h *daemonRuntimeHost) StopDNS() {
	if h == nil {
		return
	}
	h.dnsMu.Lock()
	srv := h.dnsSrv
	h.dnsSrv = nil
	h.dnsMu.Unlock()
	if srv != nil {
		_ = srv.Stop()
	}
}

// GenerateWebServerConfig writes virtual host configuration for server ("nginx", "caddy", "apache", or "native").
func (h *daemonRuntimeHost) GenerateWebServerConfig(server string) (string, error) {
	if h == nil {
		return "", errors.New("daemon runtime host unavailable")
	}
	cfg := h.loadCfg()
	target := strings.ToLower(strings.TrimSpace(server))
	if target == "" {
		target = strings.ToLower(strings.TrimSpace(cfg.Proxy.Engine))
	}
	if target == "" {
		target = "nginx"
	}
	versions := phpmgr.ScanVersions(h.paths.RuntimesDir, nil)
	sites := h.discoverSitesWithAliases(cfg)
	resolvePort := func(s vhosts.Site) int {
		sitePHP := ""
		if s.Manifest != nil {
			sitePHP = s.Manifest.PHPVersion
		}
		return phpmgr.ResolvePort(versions, cfg.ActivePHP, sitePHP, 9000)
	}
	if target == "native" {
		routes := loadDaemonProxyRoutes(h.paths, cfg, h.db)
		raw, err := json.MarshalIndent(routes, "", "  ")
		if err != nil {
			return "", err
		}
		return string(raw), nil
	}
	res, err := vhosts.SyncVhosts(target, h.paths.BaseDir, h.paths.CertsDir, cfg.BindAddress, sites, resolvePort)
	if err != nil {
		return "", err
	}
	switch target {
	case "caddy":
		raw, err := os.ReadFile(res.CaddyFile)
		if err != nil {
			return "", err
		}
		return string(raw), nil
	case "apache":
		raw, err := os.ReadFile(res.ApacheFile)
		if err != nil {
			return "", err
		}
		return string(raw), nil
	default:
		return res.NginxDir, nil
	}
}

// registerRuntimeProviderHandlers exposes PHP pool, loopback DNS, and vhost generation RPCs on dev0d.
func registerRuntimeProviderHandlers(srv *daemon.Server, host *daemonRuntimeHost, logFn services.LogSink) error {
	if srv == nil || host == nil {
		return nil
	}
	if err := srv.Register("php.pools.list", func(_ context.Context, _ json.RawMessage) (any, error) {
		return host.ListPHPPools(), nil
	}); err != nil {
		return err
	}
	if err := srv.Register("php.pools.start", func(_ context.Context, params json.RawMessage) (any, error) {
		var req struct {
			Version string `json:"version"`
			Workers int    `json:"workers,omitempty"`
		}
		if len(params) == 0 || json.Unmarshal(params, &req) != nil {
			return nil, errors.New("invalid php.pools.start params")
		}
		if req.Workers > 0 {
			return host.StartPHPPoolWithWorkers(req.Version, req.Workers)
		}
		return host.StartPHPPool(req.Version)
	}); err != nil {
		return err
	}
	if err := srv.Register("php.pools.stop", func(_ context.Context, params json.RawMessage) (any, error) {
		var req struct {
			Version string `json:"version"`
		}
		if len(params) == 0 || json.Unmarshal(params, &req) != nil {
			return nil, errors.New("invalid php.pools.stop params")
		}
		if err := host.StopPHPPool(req.Version); err != nil {
			return nil, err
		}
		return map[string]bool{"stopped": true}, nil
	}); err != nil {
		return err
	}
	if err := srv.Register("php.pools.workers", func(_ context.Context, params json.RawMessage) (any, error) {
		var req struct {
			Version string `json:"version"`
			Workers int    `json:"workers"`
		}
		if len(params) == 0 || json.Unmarshal(params, &req) != nil {
			return nil, errors.New("invalid php.pools.workers params")
		}
		return host.SetPHPPoolWorkers(req.Version, req.Workers)
	}); err != nil {
		return err
	}
	if err := srv.Register("php.pools.sync", func(_ context.Context, _ json.RawMessage) (any, error) {
		return host.SyncSitePHPPools()
	}); err != nil {
		return err
	}
	if err := srv.Register("dns.status", func(_ context.Context, _ json.RawMessage) (any, error) {
		return host.GetDNSStatus(), nil
	}); err != nil {
		return err
	}
	if err := srv.Register("dns.set", func(ctx context.Context, params json.RawMessage) (any, error) {
		var req struct {
			Enabled bool `json:"enabled"`
			Port    int  `json:"port,omitempty"`
		}
		if len(params) == 0 || json.Unmarshal(params, &req) != nil {
			return nil, errors.New("invalid dns.set params")
		}
		st, err := host.SetLoopbackDNS(ctx, req.Enabled, req.Port)
		if err != nil {
			return nil, err
		}
		if logFn != nil {
			if st.Running {
				logFn("dns", "ok", fmt.Sprintf("loopback DNS listening on %s for *.%s", st.ListenAddr, st.TLD))
			} else {
				logFn("dns", "info", "loopback DNS stopped")
			}
		}
		return st, nil
	}); err != nil {
		return err
	}
	return srv.Register("vhosts.generate", func(_ context.Context, params json.RawMessage) (any, error) {
		var req struct {
			Server string `json:"server,omitempty"`
		}
		if len(params) > 0 && json.Unmarshal(params, &req) != nil {
			return nil, errors.New("invalid vhosts.generate params")
		}
		out, err := host.GenerateWebServerConfig(req.Server)
		if err != nil {
			return nil, err
		}
		return map[string]string{"output": out}, nil
	})
}
