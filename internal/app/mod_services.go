package app

import (
	"context"
	"fmt"
	"sync"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/mailpit"
	"github.com/dev0hq/dev0/internal/services"
)

// ServicesModule owns local service daemon supervision, site watchers, and Mailpit inbox RPCs.
type ServicesModule struct {
	mu     sync.RWMutex
	deps   Deps
	svcMgr *services.Manager
	api    *ServicesAPI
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
	mgr, err := services.NewManager(deps.Paths, deps.Config().BindAddress, manifests, deps.Log)
	if err != nil {
		return err
	}
	m.mu.Lock()
	m.deps = deps
	m.svcMgr = mgr
	m.mu.Unlock()
	deps.Log("config", "info", fmt.Sprintf("loaded %d service manifests from defaults + services.d", len(manifests)))
	return nil
}

func (m *ServicesModule) Start(ctx context.Context) {
	mgr, deps, err := m.state()
	if err != nil {
		return
	}
	if deps.Config().AutoStartServices {
		go mgr.StartAll()
	}
}

func (m *ServicesModule) Bootstrap(_ context.Context) any {
	mgr, _, err := m.state()
	if err != nil {
		return nil
	}
	return map[string]any{
		"services":      mgr.ListStatuses(),
		"watchers":      mgr.ListWatchers(),
		"mailpitUnread": mailpit.UnreadCount(8025),
	}
}

func (m *ServicesModule) Close() error {
	m.mu.Lock()
	mgr := m.svcMgr
	m.svcMgr = nil
	m.mu.Unlock()
	if mgr != nil {
		mgr.Close()
	}
	return nil
}

func (m *ServicesModule) RPC() any { return m.api }

func (m *ServicesModule) state() (*services.Manager, Deps, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.svcMgr == nil {
		return nil, Deps{}, moduleDisabledError("services")
	}
	return m.svcMgr, m.deps, nil
}

// Helper methods exposed cleanly for shell tray callbacks and narrow Deps hooks.
func (m *ServicesModule) StartAll() {
	if mgr, _, err := m.state(); err == nil {
		mgr.StartAll()
	}
}

func (m *ServicesModule) StopAll() {
	if mgr, _, err := m.state(); err == nil {
		mgr.StopAll()
	}
}

func (m *ServicesModule) ListStatuses() []services.ServiceStatus {
	if mgr, _, err := m.state(); err == nil {
		return mgr.ListStatuses()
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
	mgr, _, err := m.state()
	if err != nil {
		return err
	}
	return mgr.SetBinaryOverride(id, binPath)
}

func (m *ServicesModule) SetPortOverride(id string, port int) error {
	mgr, _, err := m.state()
	if err != nil {
		return err
	}
	return mgr.SetPortOverride(id, port)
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
	mgr, _, err := api.m.state()
	if err != nil {
		return services.ServiceStatus{}, err
	}
	return mgr.Start(id)
}

func (api *ServicesAPI) StopService(id string) error {
	mgr, _, err := api.m.state()
	if err != nil {
		return err
	}
	return mgr.Stop(id)
}

func (api *ServicesAPI) RestartService(id string) (services.ServiceStatus, error) {
	mgr, _, err := api.m.state()
	if err != nil {
		return services.ServiceStatus{}, err
	}
	return mgr.Restart(id)
}

func (api *ServicesAPI) StartAllServices() []services.ServiceStatus {
	mgr, _, err := api.m.state()
	if err != nil {
		return []services.ServiceStatus{}
	}
	return mgr.StartAll()
}

func (api *ServicesAPI) StopAllServices() []services.ServiceStatus {
	mgr, _, err := api.m.state()
	if err != nil {
		return []services.ServiceStatus{}
	}
	mgr.StopAll()
	return mgr.ListStatuses()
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

func (api *ServicesAPI) MailpitUnread() int {
	if _, _, err := api.m.state(); err != nil {
		return 0
	}
	return mailpit.UnreadCount(8025)
}

func (api *ServicesAPI) MailpitListMessages() ([]mailpit.MessageSummary, error) {
	if _, _, err := api.m.state(); err != nil {
		return nil, err
	}
	return mailpit.ListMessages("http://127.0.0.1:8025", 50)
}

func (api *ServicesAPI) MailpitGetMessage(id string) (mailpit.MessageDetail, error) {
	if _, _, err := api.m.state(); err != nil {
		return mailpit.MessageDetail{}, err
	}
	return mailpit.GetMessage("http://127.0.0.1:8025", id)
}

func (api *ServicesAPI) MailpitDeleteAll() error {
	_, deps, err := api.m.state()
	if err != nil {
		return err
	}
	if err := mailpit.DeleteAll("http://127.0.0.1:8025"); err != nil {
		return err
	}
	deps.Log("mailpit", "info", "cleared Mailpit inbox")
	return nil
}
