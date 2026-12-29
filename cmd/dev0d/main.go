package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/logs"
	"github.com/dev0hq/dev0/internal/phpmgr"
	"github.com/dev0hq/dev0/internal/proxy"
	"github.com/dev0hq/dev0/internal/services"
	"github.com/dev0hq/dev0/internal/ssh"
	"github.com/dev0hq/dev0/internal/store"
	"github.com/dev0hq/dev0/internal/vhosts"
)

// version is stamped at release time via -ldflags "-X main.version=...".
var version = "9.0.0-dev"

type daemonRuntimeHost struct {
	mgr    *services.Manager
	logBuf *logs.RingBuffer
	logIdx *logs.SessionIndex
	paths  config.Paths
	db     *store.DB
	secret store.SecretStore
	sshMgr *ssh.Manager
	sqlMgr *db.Manager
}

type dev0TunnelHook struct {
	sshMgr *ssh.Manager
}

func (h *dev0TunnelHook) Up(_ context.Context, req daemon.TunnelUpRequest) (daemon.TunnelRecord, error) {
	if h == nil || h.sshMgr == nil {
		return daemon.TunnelRecord{}, fmt.Errorf("ssh tunnel manager unavailable")
	}
	if req.HostID == "" {
		return daemon.TunnelRecord{}, fmt.Errorf("tunnel hostId is required for daemon-managed SSH tunnel %q", req.ID)
	}
	st, err := h.sshMgr.StartTunnelByKind(req.ID, req.HostID, req.Kind, req.LocalAddr, req.RemoteAddr)
	if err != nil {
		return daemon.TunnelRecord{}, err
	}
	return daemon.TunnelRecord{
		ID:         st.ID,
		Name:       req.Name,
		HostID:     st.HostID,
		Kind:       st.Kind,
		LocalAddr:  st.LocalAddr,
		RemoteAddr: st.RemoteAddr,
		Env:        req.Env,
		State:      "up",
		StartedAt:  st.StartedAt,
		UpdatedAt:  time.Now().UTC().Format(time.RFC3339),
	}, nil
}

func (h *dev0TunnelHook) Down(_ context.Context, id string) error {
	if h == nil || h.sshMgr == nil {
		return nil
	}
	return h.sshMgr.StopTunnel(id)
}

func newSSHHostLookup(storeDB *store.DB, secrets store.SecretStore) ssh.HostLookup {
	return func(id string) (store.SSHHost, string, error) {
		if storeDB == nil {
			return store.SSHHost{}, "", fmt.Errorf("metadata database unavailable")
		}
		h, ok, err := storeDB.GetSSHHost(id)
		if err != nil {
			return store.SSHHost{}, "", err
		}
		if !ok {
			return store.SSHHost{}, "", fmt.Errorf("ssh host %q not found", id)
		}
		if h.SecretRef == "" {
			return h, "", nil
		}
		if secrets == nil {
			return store.SSHHost{}, "", fmt.Errorf("%w: OS keyring store unavailable", daemon.ErrTunnelAuthLocked)
		}
		secret, serr := secrets.Get(h.SecretRef)
		if serr != nil {
			if store.IsSecretNotFound(serr) {
				if h.AuthType == "password" {
					return store.SSHHost{}, "", fmt.Errorf("%w: missing SSH credential in OS keyring", daemon.ErrTunnelAuthLocked)
				}
				return h, "", nil
			}
			return store.SSHHost{}, "", fmt.Errorf("%w: %w", daemon.ErrTunnelAuthLocked, serr)
		}
		return h, secret, nil
	}
}

func syncBackupScheduleJobs(owner *daemon.SchedulerOwner, storeDB *store.DB) []store.DBBackupSchedule {
	if owner == nil || storeDB == nil {
		return nil
	}
	scheds, err := storeDB.ListDBBackupSchedules("")
	if err != nil {
		return nil
	}
	active := make(map[string]bool, len(scheds))
	for _, s := range scheds {
		active[s.ID] = true
		_ = owner.UpsertJob(daemon.ScheduledJob{
			ID:         s.ID,
			Name:       s.Label,
			Schedule:   s.Cron,
			Kind:       "backup",
			TargetID:   s.ConnectionID,
			Enabled:    s.Enabled,
			LastRunAt:  s.LastRunAt,
			LastStatus: s.LastStatus,
		})
	}
	for _, j := range owner.List() {
		if j.Kind == "backup" && !active[j.ID] {
			owner.RemoveJob(j.ID)
		}
	}
	return scheds
}

func newBackupJobTrigger(storeDB *store.DB, sqlMgr *db.Manager, secrets store.SecretStore, logFn func(source, level, msg string)) daemon.JobTriggerFunc {
	return func(ctx context.Context, job daemon.ScheduledJob) (string, error) {
		if storeDB == nil || sqlMgr == nil {
			return "", fmt.Errorf("backup scheduler runtime unavailable")
		}
		sched, ok, err := storeDB.GetDBBackupSchedule(job.ID)
		if err != nil {
			return "", err
		}
		if !ok {
			return "", fmt.Errorf("backup schedule %q not found", job.ID)
		}
		conn, ok, err := storeDB.GetDBConnection(sched.ConnectionID)
		if err != nil {
			return "", err
		}
		if !ok {
			return "", fmt.Errorf("database connection %q not found", sched.ConnectionID)
		}
		dbPassword := ""
		if conn.SecretRef != "" {
			if secrets == nil {
				return "", fmt.Errorf("OS keyring unavailable for connection %q", conn.Label)
			}
			dbPassword, err = secrets.Get(conn.SecretRef)
			if err != nil {
				return "", fmt.Errorf("read database credential for %q from OS keyring: %w", conn.Label, err)
			}
		}
		res, runErr := db.RunScheduledEncryptedBackup(ctx, sqlMgr, conn, dbPassword, sched, secrets)
		if runErr != nil {
			redacted := store.Redact(runErr.Error())
			_ = storeDB.RecordDBBackupScheduleRun(sched.ID, "error", redacted, "", time.Now().UTC().Format(time.RFC3339))
			if logFn != nil {
				logFn("scheduler", "err", fmt.Sprintf("scheduled encrypted backup %s failed: %s", sched.Label, redacted))
			}
			return "", fmt.Errorf("%s", redacted)
		}
		_ = storeDB.RecordDBBackupScheduleRun(sched.ID, "ok", "", res.FileName, res.ExecutedAt)
		if logFn != nil {
			logFn("scheduler", "ok", fmt.Sprintf("scheduled encrypted backup %s -> %s (%d rows, %d ms)", sched.Label, res.FileName, res.Rows, res.DurationMs))
		}
		return fmt.Sprintf("encrypted backup %s (%d rows)", res.FileName, res.Rows), nil
	}
}

func (h *daemonRuntimeHost) ListStatuses() []services.ServiceStatus {
	return h.mgr.ListStatuses()
}

func (h *daemonRuntimeHost) Start(id string) (services.ServiceStatus, error) {
	return h.mgr.Start(id)
}

func (h *daemonRuntimeHost) Stop(id string) (services.ServiceStatus, error) {
	if err := h.mgr.Stop(id); err != nil {
		return services.ServiceStatus{ID: id, Status: "stopped"}, err
	}
	for _, st := range h.mgr.ListStatuses() {
		if st.ID == id {
			return st, nil
		}
	}
	return services.ServiceStatus{ID: id, Status: "stopped"}, nil
}

func (h *daemonRuntimeHost) Restart(id string) (services.ServiceStatus, error) {
	return h.mgr.Restart(id)
}

func (h *daemonRuntimeHost) StartAll() []services.ServiceStatus {
	return h.mgr.StartAll()
}

func (h *daemonRuntimeHost) StopAll() []services.ServiceStatus {
	h.mgr.StopAll()
	return h.mgr.ListStatuses()
}

func (h *daemonRuntimeHost) RecentLogs(source string, limit int) []logs.Entry {
	return h.logBuf.Query(source, "", "", limit)
}

func (h *daemonRuntimeHost) QueryLogsV2(opts logs.QueryV2Options) ([]logs.Entry, error) {
	if h.logIdx == nil {
		return []logs.Entry{}, nil
	}
	return h.logIdx.QueryV2(opts)
}

func main() {
	socketPath := flag.String("socket", "", "override per-user IPC endpoint path (Named Pipe on Windows, Unix socket elsewhere)")
	showVersion := flag.Bool("version", false, "print dev0d version and exit")
	printEndpoint := flag.Bool("print-endpoint", false, "print resolved per-user IPC endpoint and exit")
	noServices := flag.Bool("no-services", false, "run protocol-only daemon without loading local service manifests")
	flag.Parse()

	if *showVersion {
		fmt.Printf("dev0d %s (ipc v%d)\n", version, daemon.ProtocolVersion)
		return
	}

	endpoint := *socketPath
	if endpoint == "" {
		var err error
		endpoint, err = daemon.DefaultEndpoint()
		if err != nil {
			log.Fatalf("dev0d: resolve default endpoint: %v", err)
		}
	}
	if err := daemon.ValidateEndpoint(endpoint); err != nil {
		log.Fatalf("dev0d: %v", err)
	}
	if *printEndpoint {
		fmt.Println(endpoint)
		return
	}

	ln, err := daemon.Listen(endpoint)
	if err != nil {
		log.Fatalf("dev0d: listen %s: %v", endpoint, err)
	}
	defer func() { _ = ln.Close() }()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var (
		host *daemonRuntimeHost
		srv  *daemon.Server
	)

	srv = daemon.NewServer(daemon.ServerConfig{
		Version:  version,
		Endpoint: endpoint,
		StatusProvider: func() any {
			if host == nil || host.mgr == nil {
				return nil
			}
			statuses := host.mgr.ListStatuses()
			running := 0
			for _, st := range statuses {
				if st.Status == "running" {
					running++
				}
			}
			return map[string]any{
				"servicesTotal":   len(statuses),
				"servicesRunning": running,
			}
		},
	})

	if !*noServices {
		host, err = initRuntimeHost(srv)
		if err != nil {
			fmt.Fprintf(os.Stderr, "dev0d: service supervisor unavailable (continuing protocol-only): %v\n", err)
		} else {
			defer func() {
				if host.sqlMgr != nil {
					host.sqlMgr.ClosePools()
				}
				if host.sshMgr != nil {
					host.sshMgr.Close()
				}
				if host.db != nil {
					_ = host.db.Close()
				}
				if host.mgr != nil {
					host.mgr.Close()
				}
			}()
		}
	}

	var runtimeHost daemon.RuntimeHost
	if host != nil {
		runtimeHost = host
	}
	if err := daemon.RegisterSupervisionHandlers(srv, runtimeHost, stop); err != nil {
		log.Fatalf("dev0d: register supervision handlers: %v", err)
	}
	broker := daemon.NewDBPoolBroker()
	broker.SetOnEvict(func(poolID string) {
		db.EvictPool(poolID)
		_ = srv.Publish("db.pool.evicted", map[string]string{"poolId": poolID})
	})
	winHub := daemon.NewWindowSyncHub()
	if err := daemon.RegisterIPCv5Handlers(srv, broker, winHub); err != nil {
		log.Fatalf("dev0d: register ipc v5 handlers: %v", err)
	}
	if err := daemon.RegisterPoolBrokerUpsertHandler(srv, broker); err != nil {
		log.Fatalf("dev0d: register db.pool.upsert handler: %v", err)
	}
	if err := daemon.RegisterWindowLockHandlers(srv, winHub); err != nil {
		log.Fatalf("dev0d: register window.lock handlers: %v", err)
	}
	var (
		ownProxy, ownTunnels, ownScheduler, ownPTY, ownMCP, ownDataPlane bool
		initCfg                                                          config.Config
	)
	cfgPaths, pErr := config.ResolvePaths("")
	if pErr == nil {
		if cfg, cErr := config.Load(cfgPaths); cErr == nil {
			initCfg = cfg
			ownProxy = cfg.Daemon.OwnProxy
			ownTunnels = cfg.Daemon.OwnTunnels
			ownScheduler = cfg.Daemon.OwnScheduler
			ownPTY = cfg.Daemon.Enabled && cfg.Daemon.OwnPTY
			ownMCP = cfg.Daemon.Enabled && cfg.Daemon.OwnMCP
			ownDataPlane = cfg.Daemon.Enabled && cfg.Daemon.OwnDataPlane
		}
	}
	dataPlane := daemon.NewDataPlaneBroker(broker, ownDataPlane)
	dpExec := wireDev0DataPlane(srv, broker, dataPlane, host)
	defer func() {
		dataPlane.CloseAllStreams()
		dpExec.Close()
	}()
	var (
		tunnelHook daemon.TunnelOwnerHook
		jobTrigger daemon.JobTriggerFunc
		logFn      services.LogSink
	)
	if host != nil {
		logFn = func(source, level, msg string) {
			entry := host.logBuf.Append(source, level, msg)
			host.logIdx.Add(entry)
			_ = srv.Publish(daemon.EventLogLive, entry)
		}
		if host.sshMgr != nil {
			tunnelHook = &dev0TunnelHook{sshMgr: host.sshMgr}
		}
		if host.db != nil && host.sqlMgr != nil {
			jobTrigger = newUnifiedJobTrigger(host.db, host.sqlMgr, host.secret, logFn, func() []string {
				return collectDaemonRuntimeBinDirs(host.paths, host.mgr)
			})
		}
	}
	var (
		proxyOwner  *daemon.ProxyOwner
		tunnelOwner *daemon.TunnelOwner
		schedOwner  *daemon.SchedulerOwner
		mcpWiring   *DaemonMCPWiring
	)
	applyOwnership := func(cfg config.Config) {
		if proxyOwner != nil {
			proxyOwner.SetOwned(cfg.Daemon.OwnProxy)
		}
		if tunnelOwner != nil {
			tunnelOwner.SetOwned(cfg.Daemon.OwnTunnels)
		}
		if schedOwner != nil {
			schedOwner.SetOwned(cfg.Daemon.OwnScheduler)
		}
		dataPlane.SetOwned(cfg.Daemon.Enabled && cfg.Daemon.OwnDataPlane)
		if mcpWiring != nil && mcpWiring.Hub != nil {
			mcpWiring.Hub.SetOwned(cfg.Daemon.Enabled && cfg.Daemon.OwnMCP)
		}
	}
	refreshOwnership := func() (config.Config, error) {
		if host != nil {
			cfgPaths = host.paths
		}
		cfg, cErr := config.Load(cfgPaths)
		if cErr != nil {
			return cfg, cErr
		}
		applyOwnership(cfg)
		return cfg, nil
	}
	var proxyHooks *daemon.LiveProxyHooks
	if host != nil {
		paths := host.paths
		storeDB := host.db
		proxyHooks = daemon.NewLiveProxyHooks(daemon.LiveProxyConfig{
			LoadConfig: func() (config.Config, error) {
				loaded, cErr := config.Load(paths)
				if cErr != nil {
					return config.Defaults(paths), nil
				}
				return loaded, nil
			},
			LoadPaths: func() config.Paths {
				return paths
			},
			OnConfigLoad: applyOwnership,
			LoadRoutes: func(cfg config.Config) ([]proxy.Route, error) {
				return loadDaemonProxyRoutes(paths, cfg, storeDB), nil
			},
			Publish: srv.Publish,
			Log: func(level, msg string) {
				if logFn != nil {
					logFn("proxy", level, msg)
				}
			},
		})
		defer func() { _ = proxyHooks.Close() }()
		if ownProxy {
			if _, pErr := proxyHooks.Start(ctx); pErr != nil && logFn != nil {
				logFn("proxy", "warn", fmt.Sprintf("daemon proxy autostart failed: %v", pErr))
			}
		}
	}
	var proxyHook daemon.ProxyOwnerHook
	if proxyHooks != nil {
		proxyHook = proxyHooks
	}
	proxyOwner = daemon.NewProxyOwner(ownProxy, proxyHook)
	tunnelOwner = daemon.NewTunnelOwner(ownTunnels, tunnelHook)
	schedOwner = daemon.NewSchedulerOwner(ownScheduler, jobTrigger)
	if err := srv.Register("daemon.config.reload", func(rCtx context.Context, _ json.RawMessage) (any, error) {
		cfg, rErr := refreshOwnership()
		if rErr != nil {
			return nil, rErr
		}
		if proxyHooks != nil {
			if cfg.Daemon.OwnProxy && cfg.Daemon.Enabled {
				_, _ = proxyHooks.Reload(rCtx)
			} else {
				_ = proxyHooks.Stop(rCtx)
			}
		}
		res := map[string]any{
			"ownProxy":     cfg.Daemon.OwnProxy,
			"ownTunnels":   cfg.Daemon.OwnTunnels,
			"ownScheduler": cfg.Daemon.OwnScheduler,
			"ownPty":       cfg.Daemon.Enabled && cfg.Daemon.OwnPTY,
			"ownMcp":       cfg.Daemon.Enabled && cfg.Daemon.OwnMCP,
			"ownDataPlane": dataPlane.IsOwned(),
		}
		_ = srv.Publish("daemon.ownership.reloaded", res)
		return res, nil
	}); err != nil {
		log.Fatalf("dev0d: register daemon.config.reload handler: %v", err)
	}
	if host != nil && host.db != nil {
		syncAllSchedulerJobs(schedOwner, host.db)
		unifiedSched := services.NewScheduler(nil, nil, logFn)
		unifiedSched.SetTickHook(func(now time.Time) {
			_, _ = refreshOwnership()
			if !schedOwner.IsOwned() {
				return
			}
			tickUnifiedScheduler(ctx, schedOwner, host.db, now)
		})
		unifiedSched.Start(ctx)
		defer unifiedSched.Close()
	}
	if err := daemon.RegisterIPCv6Handlers(srv, daemon.IPCv6Deps{
		Proxy:     proxyOwner,
		Tunnels:   tunnelOwner,
		Scheduler: schedOwner,
		Hub:       winHub,
	}); err != nil {
		log.Fatalf("dev0d: register ipc v6 handlers: %v", err)
	}
	mcpWiring, err = wireDaemonMCPFromRuntime(srv, ownMCP, version, initCfg, host, logFn)
	if err != nil {
		log.Fatalf("dev0d: wire mcp v4: %v", err)
	}
	defer func() { _ = mcpWiring.Close() }()
	if err := daemon.RegisterIPCv7Handlers(srv, daemon.IPCv7Deps{
		Hub:    winHub,
		Broker: broker,
		MCP:    mcpWiring.Handler,
	}); err != nil {
		log.Fatalf("dev0d: register ipc v7 handlers: %v", err)
	}
	if err := daemon.RegisterIPCv8Handlers(srv, daemon.IPCv8Deps{
		Hub:       winHub,
		Broker:    broker,
		DataPlane: dataPlane,
		MCP:       mcpWiring.Handler,
	}); err != nil {
		log.Fatalf("dev0d: register ipc v8 handlers: %v", err)
	}
	ptyMux := daemon.NewPTYMux(nil, srv)
	ptyMux.StartReaper(time.Minute)
	ptyMux.SetEnabled(ownPTY)
	defer ptyMux.CloseAll()
	if err := daemon.RegisterPTYHandlers(srv, ptyMux); err != nil {
		log.Fatalf("dev0d: register pty handlers: %v", err)
	}

	fmt.Fprintf(os.Stderr, "dev0d %s listening on %s (ipc v%d)\n", version, endpoint, daemon.ProtocolVersion)
	if err := srv.Serve(ctx, ln); err != nil {
		log.Fatalf("dev0d: serve: %v", err)
	}
	fmt.Fprintln(os.Stderr, "dev0d stopped")
}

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
		mgr:    mgr,
		logBuf: logBuf,
		logIdx: logIdx,
		paths:  paths,
		db:     storeDB,
		secret: secrets,
		sshMgr: sshMgr,
		sqlMgr: sqlMgr,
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
