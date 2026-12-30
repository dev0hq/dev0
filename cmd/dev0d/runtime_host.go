package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/httpclient"
	"github.com/dev0hq/dev0/internal/logs"
	"github.com/dev0hq/dev0/internal/phpmgr"
	"github.com/dev0hq/dev0/internal/proxy"
	"github.com/dev0hq/dev0/internal/services"
	"github.com/dev0hq/dev0/internal/ssh"
	"github.com/dev0hq/dev0/internal/store"
	"github.com/dev0hq/dev0/internal/vhosts"
)

func initRuntimeHost(srv *daemon.Server) (*daemonRuntimeHost, error) {
	paths, err := config.ResolvePaths("")
	if err != nil {
		return nil, err
	}
	cfg, err := config.Load(paths)
	if err != nil {
		cfg = config.Defaults(paths)
	}
	manifests, err := config.LoadServiceManifests(paths.ServicesDir)
	if err != nil {
		return nil, err
	}
	logBuf := logs.NewRingBuffer(2000)
	logIdx := logs.NewSessionIndex(logs.DefaultSessionIndexMaxBytes)
	logFn := func(source, level, msg string) {
		entry := logBuf.Append(source, level, msg)
		logIdx.Add(entry)
		if srv != nil {
			_ = srv.Publish(daemon.EventLogLive, entry)
		}
	}
	mgr, err := services.NewManager(paths, cfg.BindAddress, manifests, logFn)
	if err != nil {
		return nil, err
	}
	mgr.LoadOverrides(cfg.ServicePorts, cfg.ServiceBinaries)
	mgr.SetLogRotation(cfg.LogRotateMaxMB, cfg.LogRotateKeep)
	mgr.SetRuntimeBinDirs(func() []string {
		return collectDaemonRuntimeBinDirs(paths, mgr)
	})
	mgr.SetOnStateChange(func(id, event, detail string) {
		if srv != nil {
			_ = srv.Publish(daemon.EventServiceState, daemon.ServiceStateEvent{
				ID:        id,
				Event:     event,
				Detail:    detail,
				Timestamp: time.Now().UTC().Format(time.RFC3339),
			})
		}
	})
	var (
		storeDB *store.DB
		secrets store.SecretStore = store.NewKeyringStore("")
		sshMgr  *ssh.Manager
		sqlMgr  *db.Manager
	)
	mgr.SetVaultEnvResolver(newVaultEnvResolver(secrets))
	if opened, dErr := store.Open(paths.Database); dErr == nil {
		storeDB = opened
		sshMgr = ssh.NewManager(filepath.Join(paths.BaseDir, "known_hosts"), newSSHHostLookup(storeDB, secrets))
		sshMgr.SetProxyCommandLookup(newSSHProxyCommandLookup(storeDB))
		sqlMgr = db.NewManager(sshMgr.Dial)
	} else {
		fmt.Fprintf(os.Stderr, "dev0d: metadata store unavailable (tunnels/scheduler disabled): %v\n", dErr)
	}
	return &daemonRuntimeHost{
		mgr:          mgr,
		logBuf:       logBuf,
		logIdx:       logIdx,
		paths:        paths,
		db:           storeDB,
		secret:       secrets,
		sshMgr:       sshMgr,
		sqlMgr:       sqlMgr,
		trafficProxy: httpclient.NewTrafficProxy(store.Redact),
	}, nil
}

func loadDaemonProxyRoutes(paths config.Paths, cfg config.Config, storeDB *store.DB) []proxy.Route {
	bindAddr, _, _ := proxy.ResolveAddrs(cfg)
	versions := phpmgr.ScanVersions(paths.RuntimesDir, nil)
	sites := daemonSitesWithAliases(vhosts.DiscoverSites(cfg.WWWRoots, cfg.TLD, paths.CertsDir), storeDB)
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
			certFile := filepath.Join(paths.CertsDir, s.Domain+".crt")
			keyFile := filepath.Join(paths.CertsDir, s.Domain+".key")
			if _, cErr := os.Stat(certFile); cErr == nil {
				if _, kErr := os.Stat(keyFile); kErr == nil {
					rt.TLSEnabled = true
					rt.CertFile = certFile
					rt.KeyFile = keyFile
				}
			}
		}
		if wsManifest, _, mErr := config.LoadWorkspaceManifest(s.Path); mErr == nil && wsManifest != nil && len(wsManifest.Routes) > 0 {
			rt.PathRoutes = daemonWorkspaceRoutesToProxy(wsManifest.Routes, bindAddr)
		}
		routes = append(routes, rt)
	}
	return routes
}

func daemonWorkspaceRoutesToProxy(in []config.WorkspaceRouteV2, bindAddr string) []proxy.PathRoute {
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
		if _, err := proxy.NewRouteTable(proxy.Route{Domain: "validate.test", PathRoutes: []proxy.PathRoute{cand}}); err == nil {
			out = append(out, cand)
		}
	}
	return out
}
