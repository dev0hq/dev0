package app

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/fsutil"
	"github.com/dev0hq/dev0/internal/logs"
	"github.com/dev0hq/dev0/internal/mailpit"
	"github.com/dev0hq/dev0/internal/services"
	"github.com/dev0hq/dev0/internal/vhosts"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// ServicesModule owns local service daemon supervision, site watchers, and Mailpit inbox RPCs.
type ServicesModule struct {
	mu           sync.RWMutex
	deps         Deps
	svcMgr       *services.Manager
	backend      ServiceBackend
	daemonFanOut *DaemonFanOut
	api          *ServicesAPI
}

// NewServicesModule constructs the Services module.
func NewServicesModule() *ServicesModule {
	m := &ServicesModule{}
	m.api = &ServicesAPI{m: m}
	return m
}

func (m *ServicesModule) Manifest() ModuleManifest {
	return ModuleManifest{
		ID:             "services",
		Label:          "Services",
		Description:    "Managed local daemons declared in services.d/*.json",
		Icon:           "services",
		Order:          10,
		DefaultEnabled: true,
	}
}

func (m *ServicesModule) Init(deps Deps) error {
	manifests, err := config.LoadServiceManifests(deps.Paths.ServicesDir)
	if err != nil {
		return err
	}
	cfg := deps.Config()
	mgr, err := services.NewManager(deps.Paths, cfg.BindAddress, manifests, deps.Log)
	if err != nil {
		return err
	}
	mgr.LoadOverrides(cfg.ServicePorts, cfg.ServiceBinaries)
	mgr.SetLogRotation(cfg.LogRotateMaxMB, cfg.LogRotateKeep)
	mgr.SetRuntimeBinDirs(deps.RuntimeBinDirs)
	if deps.Secrets != nil {
		mgr.SetVaultEnvResolver(func(serviceID string, keys []string) map[string]string {
			out := make(map[string]string, len(keys))
			for _, k := range keys {
				if val, err := deps.Secrets.Get("dev0/service/" + serviceID + "/" + k); err == nil && val != "" {
					out[k] = val
				} else if val, err := deps.Secrets.Get("dev0/vault/" + k); err == nil && val != "" {
					out[k] = val
				}
			}
			return out
		})
	}
	mgr.SetOnStateChange(func(id, event, detail string) {
		if deps.OnServiceStateChanged != nil {
			deps.OnServiceStateChanged()
		}
		if deps.Notify != nil {
			switch event {
			case "crashed":
				deps.Notify("dev0-alert", "Service exited unexpectedly", detail)
			case "restarted":
				deps.Notify("dev0-info", "Service auto-restarted", detail)
			case "restart-exhausted":
				deps.Notify("dev0-alert", "Service restart failed", detail)
			}
		}
	})
	localBackend := NewInProcessServiceBackend(mgr)
	bridgeBackend := NewDaemonServiceBackend("", localBackend, func() bool {
		return !deps.InProcess && deps.Config != nil && deps.Config().Daemon.Enabled
	}, deps.Log)
	m.mu.Lock()
	m.deps = deps
	m.svcMgr = mgr
	m.backend = bridgeBackend
	m.mu.Unlock()
	deps.Log("config", "info", fmt.Sprintf("loaded %d service manifests from defaults + services.d", len(manifests)))
	return nil
}

// OnConfigChanged keeps the service supervisor aligned with bind address and persisted override changes.
func (m *ServicesModule) OnConfigChanged(prev, next config.Config) {
	mgr, deps, err := m.state()
	if err != nil {
		return
	}
	if prev.BindAddress != next.BindAddress {
		if err := mgr.SetBindAddress(next.BindAddress); err != nil {
			deps.Log("services", "warn", fmt.Sprintf("ignored invalid bind address update: %v", err))
		}
	}
	mgr.SyncOverrides(next.ServicePorts, next.ServiceBinaries)
	if prev.LogRotateMaxMB != next.LogRotateMaxMB || prev.LogRotateKeep != next.LogRotateKeep {
		mgr.SetLogRotation(next.LogRotateMaxMB, next.LogRotateKeep)
	}
}

func (m *ServicesModule) prepareServiceStart(id string, deps Deps) {
	if id == "nginx" && deps.Paths.BaseDir != "" {
		if _, _, err := vhosts.EnsureNginxBaseFiles(deps.Paths.BaseDir); err != nil {
			deps.Log("nginx", "warn", fmt.Sprintf("failed to prepare nginx base config: %v", err))
		}
	}
}

func (m *ServicesModule) Start(ctx context.Context) {
	_, deps, err := m.state()
	if err != nil {
		return
	}
	cfg := deps.Config()
	if !deps.InProcess && cfg.Daemon.Enabled {
		go m.attachDaemonBridge(ctx, deps, cfg.Daemon)
	}
	if cfg.AutoStartServices {
		m.prepareServiceStart("nginx", deps)
		go func() { _ = m.activeBackend().StartAll() }()
	}
	m.startScheduler(ctx, deps)
}

func (m *ServicesModule) attachDaemonBridge(ctx context.Context, deps Deps, dcfg config.DaemonConfig) {
	EnsureDaemonReadyWithHandoff(ctx, "", AppVersion, dcfg.AutoStart, deps.Log)
	fo, err := StartDaemonFanOut(ctx, "",
		func(entry logs.Entry) {
			if deps.Log != nil {
				deps.Log(entry.Source, entry.Level, entry.Message)
			}
		},
		func(_ daemon.ServiceStateEvent) {
			if deps.OnServiceStateChanged != nil {
				deps.OnServiceStateChanged()
			}
		},
	)
	if err != nil {
		return
	}
	m.mu.Lock()
	prev := m.daemonFanOut
	m.daemonFanOut = fo
	m.mu.Unlock()
	if prev != nil {
		prev.Close()
	}
}

func (m *ServicesModule) Bootstrap(_ context.Context) any {
	mgr, deps, err := m.state()
	if err != nil {
		return nil
	}
	statuses := mgr.ListStatuses()
	unread := 0
	for _, st := range statuses {
		if st.ID == "mailpit" && st.Status == "running" {
			port := st.ActivePort
			if port <= 0 {
				port = 8025
			}
			unread = mailpit.UnreadCountForAddr(deps.Config().BindAddress, port)
			break
		}
	}
	return map[string]any{
		"services":      statuses,
		"watchers":      mgr.ListWatchers(),
		"mailpitUnread": unread,
	}
}

func (m *ServicesModule) Close() error {
	m.stopScheduler()
	m.mu.Lock()
	mgr := m.svcMgr
	fo := m.daemonFanOut
	m.svcMgr = nil
	m.backend = nil
	m.daemonFanOut = nil
	m.mu.Unlock()
	if fo != nil {
		fo.Close()
	}
	if mgr != nil {
		mgr.Close()
	}
	return nil
}

func (m *ServicesModule) CLICommands() []CLICommand {
	return []CLICommand{
		{
			Name:    "services",
			Summary: "Manage local services: services [list|start|stop|restart|start-all|stop-all|pools|jobs] [args...]",
			Run: func(args []string) (any, error) {
				action := "list"
				if len(args) > 0 && strings.TrimSpace(args[0]) != "" {
					action = strings.ToLower(strings.TrimSpace(args[0]))
				}
				switch action {
				case "list":
					return m.ListStatuses(), nil
				case "start":
					if len(args) < 2 {
						return nil, fmt.Errorf("usage: services start <id>")
					}
					return m.api.StartService(args[1])
				case "stop":
					if len(args) < 2 {
						return nil, fmt.Errorf("usage: services stop <id>")
					}
					if err := m.api.StopService(args[1]); err != nil {
						return nil, err
					}
					return map[string]any{"ok": true, "id": args[1]}, nil
				case "restart":
					if len(args) < 2 {
						return nil, fmt.Errorf("usage: services restart <id>")
					}
					return m.api.RestartService(args[1])
				case "start-all":
					return m.api.StartAllServices(), nil
				case "stop-all":
					return m.api.StopAllServices(), nil
				case "pools":
					return m.runPoolsCLI(args[1:])
				case "jobs":
					return m.runJobsCLI(args[1:])
				default:
					return nil, fmt.Errorf("unknown services action %q", action)
				}
			},
		},
	}
}

func (m *ServicesModule) runPoolsCLI(args []string) (any, error) {
	sub := "list"
	if len(args) > 0 && strings.TrimSpace(args[0]) != "" {
		sub = strings.ToLower(strings.TrimSpace(args[0]))
	}
	switch sub {
	case "list":
		return m.api.ListPHPPools(), nil
	case "sync":
		return m.api.SyncSitePHPPools()
	case "start":
		if len(args) < 2 || strings.TrimSpace(args[1]) == "" {
			return nil, fmt.Errorf("usage: services pools start <version> [workers]")
		}
		if len(args) >= 3 && strings.TrimSpace(args[2]) != "" {
			w, err := strconv.Atoi(strings.TrimSpace(args[2]))
			if err != nil {
				return nil, fmt.Errorf("invalid workers count %q: %w", args[2], err)
			}
			return m.api.StartPHPPoolWithWorkers(args[1], w)
		}
		return m.api.StartPHPPool(args[1])
	case "stop":
		if len(args) < 2 || strings.TrimSpace(args[1]) == "" {
			return nil, fmt.Errorf("usage: services pools stop <version>")
		}
		if err := m.api.StopPHPPool(args[1]); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true, "version": args[1]}, nil
	default:
		return nil, fmt.Errorf("unknown pools action %q (expected list|sync|start|stop)", sub)
	}
}

func (m *ServicesModule) runJobsCLI(args []string) (any, error) {
	sub := "list"
	if len(args) > 0 && strings.TrimSpace(args[0]) != "" {
		sub = strings.ToLower(strings.TrimSpace(args[0]))
	}
	switch sub {
	case "list":
		return m.api.ListScheduledJobs(), nil
	case "run":
		if len(args) < 2 || strings.TrimSpace(args[1]) == "" {
			return nil, fmt.Errorf("usage: services jobs run <id>")
		}
		return m.api.RunScheduledJobNow(args[1])
	case "runs":
		jobID := ""
		if len(args) >= 2 {
			jobID = strings.TrimSpace(args[1])
		}
		return m.api.ListScheduledJobRuns(jobID, 30), nil
	default:
		return nil, fmt.Errorf("unknown jobs action %q (expected list|run|runs)", sub)
	}
}

func (m *ServicesModule) Service() application.Service { return application.NewService(m.api) }

func (m *ServicesModule) state() (*services.Manager, Deps, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.svcMgr == nil {
		return nil, Deps{}, moduleDisabledError("services")
	}
	return m.svcMgr, m.deps, nil
}

func (m *ServicesModule) activeBackend() ServiceBackend {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.backend != nil {
		return m.backend
	}
	if m.svcMgr != nil {
		return NewInProcessServiceBackend(m.svcMgr)
	}
	return nil
}

// Helper methods exposed cleanly for shell tray callbacks and narrow Deps hooks.
func (m *ServicesModule) StartAll() {
	if b := m.activeBackend(); b != nil {
		_ = b.StartAll()
	}
}

func (m *ServicesModule) StopAll() {
	if b := m.activeBackend(); b != nil {
		_ = b.StopAll()
	}
}

func (m *ServicesModule) StartService(id string) error {
	_, deps, err := m.state()
	if err != nil {
		return err
	}
	m.prepareServiceStart(id, deps)
	_, err = m.activeBackend().Start(id)
	if err != nil && deps.Notify != nil {
		deps.Notify("dev0-alert", "Service start failed", fmt.Sprintf("%s: %v", id, err))
	}
	return err
}

func (m *ServicesModule) StopService(id string) error {
	if _, _, err := m.state(); err != nil {
		return err
	}
	_, err := m.activeBackend().Stop(id)
	return err
}

func (m *ServicesModule) RestartService(id string) error {
	_, deps, err := m.state()
	if err != nil {
		return err
	}
	m.prepareServiceStart(id, deps)
	_, err = m.activeBackend().Restart(id)
	if err != nil && deps.Notify != nil {
		deps.Notify("dev0-alert", "Service restart failed", fmt.Sprintf("%s: %v", id, err))
	}
	return err
}

func (m *ServicesModule) RestartRunning() {
	_, deps, err := m.state()
	if err != nil {
		return
	}
	b := m.activeBackend()
	for _, st := range b.ListStatuses() {
		if st.Status == "running" {
			m.prepareServiceStart(st.ID, deps)
			_, _ = b.Restart(st.ID)
		}
	}
}

func (m *ServicesModule) ListStatuses() []services.ServiceStatus {
	if b := m.activeBackend(); b != nil {
		return b.ListStatuses()
	}
	return []services.ServiceStatus{}
}

func (m *ServicesModule) ListWatchers() []services.WatcherStatus {
	if mgr, _, err := m.state(); err == nil {
		return mgr.ListWatchers()
	}
	return []services.WatcherStatus{}
}

func (m *ServicesModule) BinaryPaths() []string {
	if mgr, _, err := m.state(); err == nil {
		return mgr.BinaryPaths()
	}
	return nil
}

func (m *ServicesModule) SetBinaryOverride(id, binPath string) error {
	mgr, deps, err := m.state()
	if err != nil {
		return err
	}
	if err := mgr.SetBinaryOverride(id, binPath); err != nil {
		return err
	}
	if deps.SaveConfig != nil && deps.Config != nil {
		next := deps.Config().Clone()
		if next.ServiceBinaries == nil {
			next.ServiceBinaries = make(map[string]string)
		}
		next.ServiceBinaries[id] = binPath
		if _, serr := deps.SaveConfig(next); serr != nil {
			deps.Log(id, "err", fmt.Sprintf("failed to persist binary override: %v", serr))
			return fmt.Errorf("persist binary override: %w", serr)
		}
	}
	return nil
}

func (m *ServicesModule) SetPortOverride(id string, port int) error {
	mgr, deps, err := m.state()
	if err != nil {
		return err
	}
	if err := mgr.SetPortOverride(id, port); err != nil {
		return err
	}
	if deps.SaveConfig != nil && deps.Config != nil {
		next := deps.Config().Clone()
		if next.ServicePorts == nil {
			next.ServicePorts = make(map[string]int)
		}
		next.ServicePorts[id] = port
		if _, serr := deps.SaveConfig(next); serr != nil {
			deps.Log(id, "err", fmt.Sprintf("failed to persist port override: %v", serr))
			return fmt.Errorf("persist port override: %w", serr)
		}
	}
	return nil
}

func (m *ServicesModule) Scan() {
	if mgr, _, err := m.state(); err == nil {
		mgr.ScanRuntimes()
	}
}

func (m *ServicesModule) ReloadManifests() error {
	mgr, deps, err := m.state()
	if err != nil {
		return err
	}
	list, err := config.LoadServiceManifests(deps.Paths.ServicesDir)
	if err != nil {
		return err
	}
	mgr.UpdateManifests(list)
	deps.Log("services", "ok", fmt.Sprintf("reloaded %d manifests", len(list)))
	return nil
}

// ServicesAPI exposes local service daemon, watcher, and Mailpit RPC methods to Wails.
type ServicesAPI struct {
	m *ServicesModule
}

func (api *ServicesAPI) ListServices() []services.ServiceStatus { return api.m.ListStatuses() }

func (api *ServicesAPI) ScanRuntimes() []services.ServiceStatus {
	mgr, _, err := api.m.state()
	if err != nil {
		return []services.ServiceStatus{}
	}
	mgr.ScanRuntimes()
	return mgr.ListStatuses()
}

func (api *ServicesAPI) ReloadManifests() ([]services.ServiceStatus, error) {
	if err := api.m.ReloadManifests(); err != nil {
		return nil, err
	}
	return api.m.ListStatuses(), nil
}

func (api *ServicesAPI) StartService(id string) (services.ServiceStatus, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return services.ServiceStatus{}, err
	}
	api.m.prepareServiceStart(id, deps)
	st, err := api.m.activeBackend().Start(id)
	if deps.OnServiceStateChanged != nil {
		deps.OnServiceStateChanged()
	}
	if err != nil && deps.Notify != nil {
		deps.Notify("dev0-alert", "Service start failed", fmt.Sprintf("%s: %v", id, err))
	}
	return st, err
}

func (api *ServicesAPI) StopService(id string) error {
	_, deps, err := api.m.state()
	if err != nil {
		return err
	}
	_, err = api.m.activeBackend().Stop(id)
	if deps.OnServiceStateChanged != nil {
		deps.OnServiceStateChanged()
	}
	return err
}

func (api *ServicesAPI) RestartService(id string) (services.ServiceStatus, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return services.ServiceStatus{}, err
	}
	api.m.prepareServiceStart(id, deps)
	st, err := api.m.activeBackend().Restart(id)
	if deps.OnServiceStateChanged != nil {
		deps.OnServiceStateChanged()
	}
	if err != nil && deps.Notify != nil {
		deps.Notify("dev0-alert", "Service restart failed", fmt.Sprintf("%s: %v", id, err))
	}
	return st, err
}

func (api *ServicesAPI) StartAllServices() []services.ServiceStatus {
	_, deps, err := api.m.state()
	if err != nil {
		return []services.ServiceStatus{}
	}
	api.m.prepareServiceStart("nginx", deps)
	list := api.m.activeBackend().StartAll()
	if deps.OnServiceStateChanged != nil {
		deps.OnServiceStateChanged()
	}
	return list
}

func (api *ServicesAPI) StopAllServices() []services.ServiceStatus {
	_, deps, err := api.m.state()
	if err != nil {
		return []services.ServiceStatus{}
	}
	list := api.m.activeBackend().StopAll()
	if deps.OnServiceStateChanged != nil {
		deps.OnServiceStateChanged()
	}
	return list
}

func (api *ServicesAPI) SetServicePort(id string, port int) ([]services.ServiceStatus, error) {
	if err := api.m.SetPortOverride(id, port); err != nil {
		return nil, err
	}
	return api.m.ListStatuses(), nil
}

func (api *ServicesAPI) SetServiceBinary(id, binaryPath string) ([]services.ServiceStatus, error) {
	if err := api.m.SetBinaryOverride(id, binaryPath); err != nil {
		return nil, err
	}
	return api.m.ListStatuses(), nil
}

func (api *ServicesAPI) StartWatcher(site, name, command, workDir string) (services.WatcherStatus, error) {
	mgr, _, err := api.m.state()
	if err != nil {
		return services.WatcherStatus{}, err
	}
	return mgr.StartWatcher(site, name, command, workDir)
}

func (api *ServicesAPI) StopWatcher(id string) error {
	mgr, _, err := api.m.state()
	if err != nil {
		return err
	}
	return mgr.StopWatcher(id)
}

func (api *ServicesAPI) ListWatchers() []services.WatcherStatus { return api.m.ListWatchers() }

func (m *ServicesModule) mailpitStatus() (running bool, port int) {
	mgr, _, err := m.state()
	if err != nil {
		return false, 0
	}
	for _, st := range mgr.ListStatuses() {
		if st.ID == "mailpit" {
			p := st.ActivePort
			if p <= 0 {
				p = 8025
			}
			return st.Status == "running", p
		}
	}
	return false, 8025
}

func (m *ServicesModule) mailpitBaseURL() (string, error) {
	_, deps, err := m.state()
	if err != nil {
		return "", err
	}
	_, port := m.mailpitStatus()
	if port <= 0 {
		port = 8025
	}
	host := strings.TrimSpace(deps.Config().BindAddress)
	if host == "" {
		host = "127.0.0.1"
	}
	return fmt.Sprintf("http://%s", net.JoinHostPort(host, strconv.Itoa(port))), nil
}

func (api *ServicesAPI) MailpitUnread() int {
	_, deps, err := api.m.state()
	if err != nil {
		return 0
	}
	running, port := api.m.mailpitStatus()
	if !running {
		return 0
	}
	return mailpit.UnreadCountForAddr(deps.Config().BindAddress, port)
}

func (api *ServicesAPI) MailpitListMessages() ([]mailpit.MessageSummary, error) {
	base, err := api.m.mailpitBaseURL()
	if err != nil {
		return nil, err
	}
	return mailpit.ListMessages(base, 50)
}

func (api *ServicesAPI) MailpitSearchMessages(query string, start, limit int) (mailpit.MessagePage, error) {
	base, err := api.m.mailpitBaseURL()
	if err != nil {
		return mailpit.MessagePage{}, err
	}
	return mailpit.SearchMessages(base, query, start, limit)
}

func (api *ServicesAPI) MailpitGetRawMessage(id string) (string, error) {
	base, err := api.m.mailpitBaseURL()
	if err != nil {
		return "", err
	}
	return mailpit.GetRawMessage(base, id)
}

func (api *ServicesAPI) MailpitMarkRead(id string, read bool) error {
	base, err := api.m.mailpitBaseURL()
	if err != nil {
		return err
	}
	return mailpit.MarkMessageRead(base, id, read)
}

func (api *ServicesAPI) MailpitMarkAllRead() error {
	base, err := api.m.mailpitBaseURL()
	if err != nil {
		return err
	}
	return mailpit.MarkAllRead(base)
}

func (api *ServicesAPI) MailpitGetMessage(id string) (mailpit.MessageDetail, error) {
	base, err := api.m.mailpitBaseURL()
	if err != nil {
		return mailpit.MessageDetail{}, err
	}
	return mailpit.GetMessage(base, id)
}

func (api *ServicesAPI) MailpitDeleteMessage(id string) error {
	_, deps, err := api.m.state()
	if err != nil {
		return err
	}
	base, err := api.m.mailpitBaseURL()
	if err != nil {
		return err
	}
	if err := mailpit.DeleteMessage(base, id); err != nil {
		return err
	}
	deps.Log("mailpit", "info", "deleted Mailpit message")
	return nil
}

func (api *ServicesAPI) MailpitDeleteAll() error {
	_, deps, err := api.m.state()
	if err != nil {
		return err
	}
	base, err := api.m.mailpitBaseURL()
	if err != nil {
		return err
	}
	if err := mailpit.DeleteAll(base); err != nil {
		return err
	}
	deps.Log("mailpit", "info", "cleared Mailpit inbox")
	return nil
}

// MailpitGetHeaders retrieves raw email headers for a Mailpit message.
func (api *ServicesAPI) MailpitGetHeaders(id string) (map[string][]string, error) {
	base, err := api.m.mailpitBaseURL()
	if err != nil {
		return nil, err
	}
	return mailpit.GetHeaders(base, id)
}

// MailpitExtractQuickActions detects OTP codes and verification/reset links in a message.
func (api *ServicesAPI) MailpitExtractQuickActions(id string) ([]mailpit.ExtractedAction, error) {
	base, err := api.m.mailpitBaseURL()
	if err != nil {
		return nil, err
	}
	msg, err := mailpit.GetMessage(base, id)
	if err != nil {
		return nil, err
	}
	return mailpit.ExtractQuickActions(msg.Text, msg.HTML), nil
}

// MailpitSaveAttachment downloads an email attachment into %AppData%\dev0\downloads\mailpit safely.
func (api *ServicesAPI) MailpitSaveAttachment(msgID, partID, fileName string) (string, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return "", err
	}
	base, err := api.m.mailpitBaseURL()
	if err != nil {
		return "", err
	}
	data, _, err := mailpit.DownloadAttachment(base, msgID, partID)
	if err != nil {
		return "", err
	}
	cleanName := filepath.Base(strings.TrimSpace(fileName))
	if cleanName == "" || cleanName == "." || cleanName == ".." {
		cleanName = "attachment-" + partID + ".bin"
	}
	cleanName = strings.NewReplacer(":", "_", "/", "_", "\\", "_", "*", "_", "?", "_", "\"", "_", "<", "_", ">", "_", "|", "_").Replace(cleanName)
	dlDir := filepath.Join(deps.Paths.BaseDir, "downloads", "mailpit")
	if err := os.MkdirAll(dlDir, 0o755); err != nil {
		return "", err
	}
	target := filepath.Join(dlDir, cleanName)
	if _, err := canonicalPath(target); err != nil {
		return "", fmt.Errorf("invalid attachment destination: %w", err)
	}
	if err := fsutil.WriteAtomicTemp(dlDir, "mailpit-dl-*.tmp", target, data, 0o600); err != nil {
		return "", err
	}
	deps.Log("mailpit", "ok", fmt.Sprintf("saved attachment %s (%d bytes)", cleanName, len(data)))
	return target, nil
}
