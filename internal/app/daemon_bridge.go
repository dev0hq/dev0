package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/logs"
	"github.com/dev0hq/dev0/internal/services"
	"github.com/dev0hq/dev0/internal/winproc"
)

const (
	daemonListTimeout   = 500 * time.Millisecond
	daemonMutateTimeout = 4 * time.Second
	daemonBootWait      = 2 * time.Second
)

// ServiceBackend abstracts managed service lifecycle operations so ServicesModule can
// delegate transparently to a running dev0d daemon when cfg.Daemon.Enabled is true
// while falling back gracefully to the in-process services.Manager.
type ServiceBackend interface {
	ListStatuses() []services.ServiceStatus
	Start(id string) (services.ServiceStatus, error)
	Stop(id string) (services.ServiceStatus, error)
	Restart(id string) (services.ServiceStatus, error)
	StartAll() []services.ServiceStatus
	StopAll() []services.ServiceStatus
	IsRemoteDaemon() bool
}

// InProcessServiceBackend wraps a local *services.Manager as a ServiceBackend.
type InProcessServiceBackend struct {
	mgr *services.Manager
}

// NewInProcessServiceBackend constructs a ServiceBackend backed by mgr.
func NewInProcessServiceBackend(mgr *services.Manager) *InProcessServiceBackend {
	return &InProcessServiceBackend{mgr: mgr}
}

func (b *InProcessServiceBackend) ListStatuses() []services.ServiceStatus {
	if b == nil || b.mgr == nil {
		return nil
	}
	return b.mgr.ListStatuses()
}

func (b *InProcessServiceBackend) Start(id string) (services.ServiceStatus, error) {
	if b == nil || b.mgr == nil {
		return services.ServiceStatus{}, errors.New("service manager unavailable")
	}
	return b.mgr.Start(id)
}

func (b *InProcessServiceBackend) Stop(id string) (services.ServiceStatus, error) {
	if b == nil || b.mgr == nil {
		return services.ServiceStatus{}, errors.New("service manager unavailable")
	}
	if err := b.mgr.Stop(id); err != nil {
		return services.ServiceStatus{ID: id, Status: "stopped"}, err
	}
	for _, st := range b.mgr.ListStatuses() {
		if st.ID == id {
			return st, nil
		}
	}
	return services.ServiceStatus{ID: id, Status: "stopped"}, nil
}

func (b *InProcessServiceBackend) Restart(id string) (services.ServiceStatus, error) {
	if b == nil || b.mgr == nil {
		return services.ServiceStatus{}, errors.New("service manager unavailable")
	}
	return b.mgr.Restart(id)
}

func (b *InProcessServiceBackend) StartAll() []services.ServiceStatus {
	if b == nil || b.mgr == nil {
		return nil
	}
	return b.mgr.StartAll()
}

func (b *InProcessServiceBackend) StopAll() []services.ServiceStatus {
	if b == nil || b.mgr == nil {
		return nil
	}
	b.mgr.StopAll()
	return b.mgr.ListStatuses()
}

func (b *InProcessServiceBackend) IsRemoteDaemon() bool { return false }

// DaemonServiceBackend delegates service supervision RPCs to a running dev0d daemon when
// enabled and reachable, falling back cleanly to the in-process ServiceBackend otherwise.
type DaemonServiceBackend struct {
	client   *daemon.Client
	fallback ServiceBackend
	enabled  func() bool
	logFn    func(source, level, msg string)
}

// NewDaemonServiceBackend creates an opt-in dev0d supervision bridge with in-process fallback.
func NewDaemonServiceBackend(endpoint string, fallback ServiceBackend, enabled func() bool, logFn func(source, level, msg string)) *DaemonServiceBackend {
	return &DaemonServiceBackend{
		client:   daemon.NewClient(endpoint, daemon.DefaultDialTimeout),
		fallback: fallback,
		enabled:  enabled,
		logFn:    logFn,
	}
}

func (b *DaemonServiceBackend) useDaemon() bool {
	if b == nil || b.client == nil {
		return false
	}
	if b.enabled != nil && !b.enabled() {
		return false
	}
	return true
}

func (b *DaemonServiceBackend) shouldFallback(err error) bool {
	if err == nil {
		return false
	}
	var ipcErr *daemon.IPCError
	if errors.As(err, &ipcErr) {
		return ipcErr.Code == daemon.ErrCodeMethodNotFound || ipcErr.Code == daemon.ErrCodeShutdown
	}
	// Transport / dial errors fall back to in-process supervision.
	return true
}

func (b *DaemonServiceBackend) IsRemoteDaemon() bool {
	if !b.useDaemon() {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), daemon.DefaultDialTimeout)
	defer cancel()
	return b.client.Ping(ctx) == nil
}

func (b *DaemonServiceBackend) ListStatuses() []services.ServiceStatus {
	if b.useDaemon() {
		ctx, cancel := context.WithTimeout(context.Background(), daemonListTimeout)
		statuses, err := b.client.ListServices(ctx)
		cancel()
		if err == nil {
			return statuses
		}
	}
	if b.fallback != nil {
		return b.fallback.ListStatuses()
	}
	return nil
}

func (b *DaemonServiceBackend) Start(id string) (services.ServiceStatus, error) {
	if b.useDaemon() {
		ctx, cancel := context.WithTimeout(context.Background(), daemonMutateTimeout)
		st, err := b.client.StartService(ctx, id)
		cancel()
		if err == nil {
			return st, nil
		}
		if !b.shouldFallback(err) {
			return st, err
		}
	}
	if b.fallback != nil {
		return b.fallback.Start(id)
	}
	return services.ServiceStatus{}, errors.New("service backend unavailable")
}

func (b *DaemonServiceBackend) Stop(id string) (services.ServiceStatus, error) {
	if b.useDaemon() {
		ctx, cancel := context.WithTimeout(context.Background(), daemonMutateTimeout)
		st, err := b.client.StopService(ctx, id)
		cancel()
		if err == nil {
			return st, nil
		}
		if !b.shouldFallback(err) {
			return st, err
		}
	}
	if b.fallback != nil {
		return b.fallback.Stop(id)
	}
	return services.ServiceStatus{}, errors.New("service backend unavailable")
}

func (b *DaemonServiceBackend) Restart(id string) (services.ServiceStatus, error) {
	if b.useDaemon() {
		ctx, cancel := context.WithTimeout(context.Background(), daemonMutateTimeout)
		st, err := b.client.RestartService(ctx, id)
		cancel()
		if err == nil {
			return st, nil
		}
		if !b.shouldFallback(err) {
			return st, err
		}
	}
	if b.fallback != nil {
		return b.fallback.Restart(id)
	}
	return services.ServiceStatus{}, errors.New("service backend unavailable")
}

func (b *DaemonServiceBackend) StartAll() []services.ServiceStatus {
	if b.useDaemon() {
		ctx, cancel := context.WithTimeout(context.Background(), daemonMutateTimeout)
		statuses, err := b.client.StartAllServices(ctx)
		cancel()
		if err == nil {
			return statuses
		}
	}
	if b.fallback != nil {
		return b.fallback.StartAll()
	}
	return nil
}

func (b *DaemonServiceBackend) StopAll() []services.ServiceStatus {
	if b.useDaemon() {
		ctx, cancel := context.WithTimeout(context.Background(), daemonMutateTimeout)
		statuses, err := b.client.StopAllServices(ctx)
		cancel()
		if err == nil {
			return statuses
		}
	}
	if b.fallback != nil {
		return b.fallback.StopAll()
	}
	return nil
}

// DaemonBridgeStatus describes the configured and live status of the per-user dev0d daemon.
type DaemonBridgeStatus struct {
	Enabled         bool     `json:"enabled"`
	AutoStart       bool     `json:"autoStart"`
	Reachable       bool     `json:"reachable"`
	Endpoint        string   `json:"endpoint"`
	Version         string   `json:"version,omitempty"`
	ProtocolVersion int      `json:"protocolVersion,omitempty"`
	Capabilities    []string `json:"capabilities,omitempty"`
	PID             int      `json:"pid,omitempty"`
	UptimeSeconds   int64    `json:"uptimeSeconds,omitempty"`
	Clients         int      `json:"clients,omitempty"`
	Subscribers     int      `json:"subscribers,omitempty"`
	MemoryAllocMB   float64  `json:"memoryAllocMb,omitempty"`
	Error           string   `json:"error,omitempty"`
}

// ProbeDaemonStatus queries dev0d on endpoint (or the default per-user endpoint when empty).
func ProbeDaemonStatus(cfg config.DaemonConfig, endpoint string) DaemonBridgeStatus {
	ep := strings.TrimSpace(endpoint)
	if ep == "" {
		var err error
		ep, err = daemon.DefaultEndpoint()
		if err != nil {
			return DaemonBridgeStatus{
				Enabled:   cfg.Enabled,
				AutoStart: cfg.AutoStart,
				Error:     err.Error(),
			}
		}
	}
	out := DaemonBridgeStatus{
		Enabled:   cfg.Enabled,
		AutoStart: cfg.AutoStart,
		Endpoint:  ep,
	}
	ctx, cancel := context.WithTimeout(context.Background(), daemon.DefaultDialTimeout)
	defer cancel()
	st, err := daemon.NewClient(ep, daemon.DefaultDialTimeout).Status(ctx)
	if err != nil {
		out.Error = err.Error()
		return out
	}
	out.Reachable = true
	out.Version = st.Version
	out.ProtocolVersion = st.ProtocolVersion
	out.Capabilities = st.Capabilities
	out.PID = st.PID
	out.UptimeSeconds = st.UptimeSeconds
	out.Clients = st.Clients
	out.Subscribers = st.Subscribers
	out.MemoryAllocMB = st.MemoryAllocMB
	return out
}

// ResolveDaemonBinary locates the sibling dev0d executable next to the running binary or in PATH.
func ResolveDaemonBinary() (string, error) {
	name := "dev0d"
	if runtime.GOOS == "windows" {
		name = "dev0d.exe"
	}
	if exe, err := os.Executable(); err == nil && exe != "" {
		cand := filepath.Join(filepath.Dir(exe), name)
		if info, sErr := os.Stat(cand); sErr == nil && !info.IsDir() {
			return cand, nil
		}
	}
	if found, err := exec.LookPath(name); err == nil {
		return found, nil
	}
	return "", fmt.Errorf("%s binary not found next to dev0 or in PATH", name)
}

// StartDaemonProcess launches dev0d detached in the background and waits briefly for IPC readiness.
func StartDaemonProcess(ctx context.Context, endpoint string) error {
	ep := strings.TrimSpace(endpoint)
	if ep == "" {
		var err error
		ep, err = daemon.DefaultEndpoint()
		if err != nil {
			return err
		}
	}
	client := daemon.NewClient(ep, daemon.DefaultDialTimeout)
	if client.Ping(ctx) == nil {
		return nil
	}
	bin, err := ResolveDaemonBinary()
	if err != nil {
		return err
	}
	args := []string{}
	if strings.TrimSpace(endpoint) != "" {
		args = append(args, "-socket", ep)
	}
	cmd := exec.CommandContext(context.Background(), bin, args...)
	winproc.ConfigureHiddenWindow(cmd)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("launch dev0d: %w", err)
	}
	_ = cmd.Process.Release()

	deadline := time.Now().Add(daemonBootWait)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		pCtx, cancel := context.WithTimeout(ctx, daemon.DefaultDialTimeout)
		pErr := client.Ping(pCtx)
		cancel()
		if pErr == nil {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return fmt.Errorf("dev0d started but did not respond on %s within %s", ep, daemonBootWait)
}

// StopDaemonProcess requests graceful shutdown from the running dev0d instance on endpoint.
func StopDaemonProcess(ctx context.Context, endpoint string) error {
	ep := strings.TrimSpace(endpoint)
	if ep == "" {
		var err error
		ep, err = daemon.DefaultEndpoint()
		if err != nil {
			return err
		}
	}
	cCtx, cancel := context.WithTimeout(ctx, daemonMutateTimeout)
	defer cancel()
	return daemon.NewClient(ep, daemon.DefaultDialTimeout).Shutdown(cCtx)
}

// CheckDaemonUpgradeHandoff performs an IPC v4 hello handshake against endpoint and reports
// whether a running dev0d instance has a mismatched version requiring graceful handoff.
func CheckDaemonUpgradeHandoff(ctx context.Context, endpoint, expectedVersion string) (daemon.HelloResult, error) {
	ep := strings.TrimSpace(endpoint)
	if ep == "" {
		var err error
		ep, err = daemon.DefaultEndpoint()
		if err != nil {
			return daemon.HelloResult{}, err
		}
	}
	hCtx, cancel := context.WithTimeout(ctx, daemonListTimeout)
	defer cancel()
	return daemon.NewClient(ep, daemon.DefaultDialTimeout).CheckUpgradeHandoff(hCtx, expectedVersion)
}

// EnsureDaemonReadyWithHandoff ensures dev0d is running and performs a graceful restart handoff
// when the running daemon's version mismatches expectedVersion and autoStart is enabled.
func EnsureDaemonReadyWithHandoff(ctx context.Context, endpoint, expectedVersion string, autoStart bool, logFn func(string, string, string)) {
	if hello, err := CheckDaemonUpgradeHandoff(ctx, endpoint, expectedVersion); err == nil {
		if hello.UpgradeRequired && hello.HandoffReady && autoStart {
			if logFn != nil {
				logFn("daemon", "info", fmt.Sprintf("dev0d version skew (%s -> %s); performing graceful handoff", hello.Version, expectedVersion))
			}
			_ = StopDaemonProcess(ctx, endpoint)
			time.Sleep(100 * time.Millisecond)
			if err := StartDaemonProcess(ctx, endpoint); err != nil && logFn != nil {
				logFn("daemon", "warn", fmt.Sprintf("dev0d handoff restart skipped (using in-process): %v", err))
			}
		}
		return
	}
	if autoStart {
		if err := StartDaemonProcess(ctx, endpoint); err != nil && logFn != nil {
			logFn("daemon", "warn", fmt.Sprintf("dev0d auto-start skipped (using in-process): %v", err))
		}
	}
}

// DaemonFanOut subscribes to dev0d's logs:live and services:state event streams and forwards
// updates into callbacks without blocking the IPC receive loop.
type DaemonFanOut struct {
	mu     sync.Mutex
	cancel context.CancelFunc
	done   chan struct{}
}

// DaemonFanOutHandlers bundles callbacks for all dev0d IPC v7 event streams.
type DaemonFanOutHandlers struct {
	OnLog         func(logs.Entry)
	OnState       func(daemon.ServiceStateEvent)
	OnProxyTap    func(json.RawMessage)
	OnWindowState func(daemon.WindowState)
	OnWindowSync  func(daemon.WindowSyncMessage)
	OnDBPool      func(event string, payload json.RawMessage)
	OnMCP         func(event string, payload json.RawMessage)
}

// StartDaemonFanOut opens a subscription on endpoint and invokes onLog / onState asynchronously.
func StartDaemonFanOut(
	parent context.Context,
	endpoint string,
	onLog func(logs.Entry),
	onState func(daemon.ServiceStateEvent),
) (*DaemonFanOut, error) {
	return StartDaemonFanOutWithHandlers(parent, endpoint, DaemonFanOutHandlers{
		OnLog:   onLog,
		OnState: onState,
	})
}

// StartDaemonFanOutWithHandlers opens a full dev0d IPC v7 event subscription covering
// logs:live, services:state, proxy:tap, window.state, window.sync, db.pool.*, and mcp.*.
func StartDaemonFanOutWithHandlers(
	parent context.Context,
	endpoint string,
	handlers DaemonFanOutHandlers,
) (*DaemonFanOut, error) {
	ep := strings.TrimSpace(endpoint)
	if ep == "" {
		var err error
		ep, err = daemon.DefaultEndpoint()
		if err != nil {
			return nil, err
		}
	}
	ctx, cancel := context.WithCancel(parent)
	sub, err := daemon.NewClient(ep, daemon.DefaultDialTimeout).Subscribe(ctx, []string{
		daemon.EventLogLive,
		daemon.EventServiceState,
		daemon.EventProxyTap,
		"window.state",
		"window.sync",
		"db.pool.*",
		"mcp.*",
	})
	if err != nil {
		cancel()
		return nil, err
	}
	fo := &DaemonFanOut{
		cancel: cancel,
		done:   make(chan struct{}),
	}
	go func() {
		defer close(fo.done)
		defer func() { _ = sub.Close() }()
		for {
			select {
			case <-ctx.Done():
				return
			case f, ok := <-sub.Events():
				if !ok {
					return
				}
				switch {
				case f.Event == daemon.EventLogLive:
					if handlers.OnLog != nil && len(f.Params) > 0 {
						var entry logs.Entry
						if json.Unmarshal(f.Params, &entry) == nil {
							handlers.OnLog(entry)
						}
					}
				case f.Event == daemon.EventServiceState:
					if handlers.OnState != nil && len(f.Params) > 0 {
						var ev daemon.ServiceStateEvent
						if json.Unmarshal(f.Params, &ev) == nil {
							handlers.OnState(ev)
						}
					}
				case f.Event == daemon.EventProxyTap:
					if handlers.OnProxyTap != nil && len(f.Params) > 0 {
						handlers.OnProxyTap(f.Params)
					}
				case f.Event == "window.state":
					if handlers.OnWindowState != nil && len(f.Params) > 0 {
						var st daemon.WindowState
						if json.Unmarshal(f.Params, &st) == nil {
							handlers.OnWindowState(st)
						}
					}
				case f.Event == "window.sync":
					if handlers.OnWindowSync != nil && len(f.Params) > 0 {
						var msg daemon.WindowSyncMessage
						if json.Unmarshal(f.Params, &msg) == nil {
							handlers.OnWindowSync(msg)
						}
					}
				case strings.HasPrefix(f.Event, "db.pool."):
					if handlers.OnDBPool != nil {
						handlers.OnDBPool(f.Event, f.Params)
					}
				case strings.HasPrefix(f.Event, "mcp."):
					if handlers.OnMCP != nil {
						handlers.OnMCP(f.Event, f.Params)
					}
				}
			}
		}
	}()
	return fo, nil
}

// Close terminates the daemon event fan-out subscription and waits for cleanup.
func (f *DaemonFanOut) Close() {
	if f == nil {
		return
	}
	f.mu.Lock()
	cancel := f.cancel
	f.cancel = nil
	f.mu.Unlock()
	if cancel != nil {
		cancel()
		<-f.done
	}
}
