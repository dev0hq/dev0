package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/logs"
	"github.com/dev0hq/dev0/internal/services"
)

// version is stamped at release time via -ldflags "-X main.version=...".
var version = "7.0.0-dev"

type daemonRuntimeHost struct {
	mgr    *services.Manager
	logBuf *logs.RingBuffer
	logIdx *logs.SessionIndex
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
			defer host.mgr.Close()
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
	winHub := daemon.NewWindowSyncHub()
	if err := daemon.RegisterIPCv5Handlers(srv, broker, winHub); err != nil {
		log.Fatalf("dev0d: register ipc v5 handlers: %v", err)
	}
	var ownProxy, ownTunnels, ownScheduler bool
	if paths, pErr := config.ResolvePaths(""); pErr == nil {
		if cfg, cErr := config.Load(paths); cErr == nil {
			ownProxy = cfg.Daemon.OwnProxy
			ownTunnels = cfg.Daemon.OwnTunnels
			ownScheduler = cfg.Daemon.OwnScheduler
		}
	}
	if err := daemon.RegisterIPCv6Handlers(srv, daemon.IPCv6Deps{
		Proxy:     daemon.NewProxyOwner(ownProxy, nil),
		Tunnels:   daemon.NewTunnelOwner(ownTunnels, nil),
		Scheduler: daemon.NewSchedulerOwner(ownScheduler, nil),
		Hub:       winHub,
	}); err != nil {
		log.Fatalf("dev0d: register ipc v6 handlers: %v", err)
	}
	ptyMux := daemon.NewPTYMux(nil, srv)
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
	return &daemonRuntimeHost{mgr: mgr, logBuf: logBuf, logIdx: logIdx}, nil
}
