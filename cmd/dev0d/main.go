package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/httpclient"
	"github.com/dev0hq/dev0/internal/logs"
	"github.com/dev0hq/dev0/internal/proxy"
	"github.com/dev0hq/dev0/internal/services"
	"github.com/dev0hq/dev0/internal/ssh"
	"github.com/dev0hq/dev0/internal/store"
	"github.com/dev0hq/dev0/internal/vhosts"
)

// version is stamped at release time via -ldflags "-X main.version=...".
var version = "12.0.0-dev"

type daemonRuntimeHost struct {
	mgr          *services.Manager
	logBuf       *logs.RingBuffer
	logIdx       *logs.SessionIndex
	paths        config.Paths
	db           *store.DB
	secret       store.SecretStore
	sshMgr       *ssh.Manager
	sqlMgr       *db.Manager
	tpMu         sync.Mutex
	trafficProxy *httpclient.TrafficProxy
	dnsMu        sync.Mutex
	dnsSrv       *vhosts.DNSServer
	mailWiring   *DaemonMailWiring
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

type daemonOwnershipTargets struct {
	proxyOwner  *daemon.ProxyOwner
	tunnelOwner *daemon.TunnelOwner
	schedOwner  *daemon.SchedulerOwner
	ptyMux      *daemon.PTYMux
	dataPlane   *daemon.DataPlaneBroker
	mcpWiring   *DaemonMCPWiring
	logFn       services.LogSink
}

func (t *daemonOwnershipTargets) apply(cfg config.Config) {
	enabled := cfg.Daemon.Enabled
	if t.proxyOwner != nil {
		t.proxyOwner.SetOwned(enabled && cfg.Daemon.OwnProxy)
	}
	if t.tunnelOwner != nil {
		t.tunnelOwner.SetOwned(enabled && cfg.Daemon.OwnTunnels)
	}
	if t.schedOwner != nil {
		t.schedOwner.SetOwned(enabled && cfg.Daemon.OwnScheduler)
	}
	if t.ptyMux != nil {
		t.ptyMux.SetEnabled(enabled && cfg.Daemon.OwnPTY)
	}
	if t.dataPlane != nil {
		t.dataPlane.SetOwned(enabled && cfg.Daemon.OwnDataPlane)
	}
	if t.mcpWiring != nil && t.mcpWiring.Hub != nil {
		t.mcpWiring.Hub.SetOwned(enabled && cfg.Daemon.OwnMCP)
	}
}

func (t *daemonOwnershipTargets) reload(rCtx context.Context, cfg config.Config, proxyHooks *daemon.LiveProxyHooks) map[string]any {
	t.apply(cfg)
	enabled := cfg.Daemon.Enabled
	if proxyHooks != nil {
		if enabled && cfg.Daemon.OwnProxy {
			_, _ = proxyHooks.Reload(rCtx)
		} else {
			_ = proxyHooks.Stop(rCtx)
		}
	}
	if t.mcpWiring != nil && t.mcpWiring.Hub != nil {
		if enabled && cfg.Daemon.OwnMCP {
			if !t.mcpWiring.Hub.Status().Running {
				mode := resolveDaemonMCPMode(cfg)
				if _, tok, startErr := t.mcpWiring.Hub.Start(mode, 0); startErr != nil {
					if t.logFn != nil {
						t.logFn("mcp", "warn", fmt.Sprintf("daemon mcp hub start on reload failed: %v", store.Redact(startErr.Error())))
					}
				} else {
					t.mcpWiring.setToken(tok)
				}
			}
		} else {
			if t.mcpWiring.Hub.Status().Running {
				_ = t.mcpWiring.Hub.Stop()
			}
			t.mcpWiring.setToken("")
		}
	}
	return map[string]any{
		"ownProxy":     enabled && cfg.Daemon.OwnProxy,
		"ownTunnels":   enabled && cfg.Daemon.OwnTunnels,
		"ownScheduler": enabled && cfg.Daemon.OwnScheduler,
		"ownPty":       enabled && cfg.Daemon.OwnPTY,
		"ownMcp":       enabled && cfg.Daemon.OwnMCP,
		"ownDataPlane": t.dataPlane != nil && t.dataPlane.IsOwned(),
	}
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
			ownProxy = cfg.Daemon.Enabled && cfg.Daemon.OwnProxy
			ownTunnels = cfg.Daemon.Enabled && cfg.Daemon.OwnTunnels
			ownScheduler = cfg.Daemon.Enabled && cfg.Daemon.OwnScheduler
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
	ownership := &daemonOwnershipTargets{
		dataPlane: dataPlane,
		logFn:     logFn,
	}
	applyOwnership := ownership.apply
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
			Publish: func(event string, payload any) error {
				if event == daemon.EventProxyTap {
					if ev, ok := payload.(daemon.ProxyTapEvent); ok {
						recordDaemonProxyTap(host.TrafficProxy(), ev)
					}
				}
				return srv.Publish(event, payload)
			},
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
	proxyOwner := daemon.NewProxyOwner(ownProxy, proxyHook)
	tunnelOwner := daemon.NewTunnelOwner(ownTunnels, tunnelHook)
	schedOwner := daemon.NewSchedulerOwner(ownScheduler, jobTrigger)
	ownership.proxyOwner = proxyOwner
	ownership.tunnelOwner = tunnelOwner
	ownership.schedOwner = schedOwner
	if err := srv.Register("daemon.config.reload", func(rCtx context.Context, _ json.RawMessage) (any, error) {
		if host != nil {
			cfgPaths = host.paths
		}
		cfg, rErr := config.Load(cfgPaths)
		if rErr != nil {
			return nil, rErr
		}
		res := ownership.reload(rCtx, cfg, proxyHooks)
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
	mcpWiring, err := wireDaemonMCPFromRuntime(srv, ownMCP, version, initCfg, host, logFn)
	if err != nil {
		log.Fatalf("dev0d: wire mcp v4: %v", err)
	}
	ownership.mcpWiring = mcpWiring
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
	if err := daemon.RegisterIPCv9Handlers(srv, daemon.IPCv9Deps{
		Hub:       winHub,
		Broker:    broker,
		DataPlane: dataPlane,
		MCP:       mcpWiring.Handler,
	}); err != nil {
		log.Fatalf("dev0d: register ipc v9 handlers: %v", err)
	}
	if err := daemon.RegisterIPCv10Handlers(srv, daemon.IPCv10Deps{
		Hub:       winHub,
		Broker:    broker,
		DataPlane: dataPlane,
		MCP:       mcpWiring.Handler,
	}); err != nil {
		log.Fatalf("dev0d: register ipc v10 handlers: %v", err)
	}
	if err := daemon.RegisterIPCv11Handlers(srv, daemon.IPCv11Deps{
		Hub:       winHub,
		Broker:    broker,
		DataPlane: dataPlane,
		MCP:       mcpWiring.Handler,
	}); err != nil {
		log.Fatalf("dev0d: register ipc v11 handlers: %v", err)
	}
	var cdcResolver CDCHandleResolver
	if dpExec != nil && host != nil && host.sqlMgr != nil {
		cdcResolver = func(_ context.Context, connID, _ string) (*sql.DB, string, func(), error) {
			conn, pw, rErr := dpExec.resolveSQLConn(connID, "")
			if rErr != nil {
				return nil, "", nil, rErr
			}
			handle, release, hErr := host.sqlMgr.AcquireHandle(conn, pw)
			if hErr != nil {
				return nil, "", nil, scrubDPErr(hErr, pw)
			}
			var pgConnStr string
			if strings.EqualFold(conn.Engine, "postgres") && strings.TrimSpace(conn.SSHHostID) == "" {
				pgConnStr = buildDaemonPostgresConnString(conn, pw)
			}
			return handle, pgConnStr, release, nil
		}
	}
	cdcReg, err := RegisterCDCStreamHandlers(srv, CDCWiringOptions{
		Resolver:   cdcResolver,
		CheckOwned: dataPlane.IsOwned,
	})
	if err != nil {
		log.Fatalf("dev0d: register cdc stream handlers: %v", err)
	}
	defer cdcReg.Close()
	ptyMux := daemon.NewPTYMux(nil, srv)
	ownership.ptyMux = ptyMux
	ptyMux.StartReaper(time.Minute)
	ptyMux.SetEnabled(ownPTY)
	defer ptyMux.CloseAll()
	if err := daemon.RegisterPTYHandlers(srv, ptyMux); err != nil {
		log.Fatalf("dev0d: register pty handlers: %v", err)
	}
	mailWiring := newDaemonMailWiring(host, logFn)
	if host != nil {
		host.mailWiring = mailWiring
		defer host.StopDNS()
	}
	if err := mailWiring.Register(srv); err != nil {
		log.Fatalf("dev0d: register mail fallback handlers: %v", err)
	}
	if err := registerRuntimeProviderHandlers(srv, host, logFn); err != nil {
		log.Fatalf("dev0d: register runtime provider handlers: %v", err)
	}
	defer func() { _ = mailWiring.Close() }()

	fmt.Fprintf(os.Stderr, "dev0d %s listening on %s (ipc v%d)\n", version, endpoint, daemon.ProtocolVersion)
	if err := srv.Serve(ctx, ln); err != nil {
		log.Fatalf("dev0d: serve: %v", err)
	}
	fmt.Fprintln(os.Stderr, "dev0d stopped")
}
