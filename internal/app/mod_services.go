package app

import (
	"context"
	"fmt"
	"sync"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/mailpit"
	"github.com/dev0hq/dev0/internal/services"

	"github.com/wailsapp/wails/v3/pkg/application"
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
	statuses := mgr.ListStatuses()
	unread := 0
	for _, st := range statuses {
		if st.ID == "mailpit" && st.Status == "running" {
			port := st.ActivePort
			if port <= 0 {
				port = 8025
			}
			unread = mailpit.UnreadCount(port)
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
	m.mu.Lock()
	mgr := m.svcMgr
	m.svcMgr = nil
	m.mu.Unlock()
	if mgr != nil {
		mgr.Close()
	}
	return nil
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

func (m *ServicesModule) StartService(id string) error {
	mgr, deps, err := m.state()
	if err != nil {
		return err
	}
	_, err = mgr.Start(id)
	if err != nil && deps.Notify != nil {
		deps.Notify("dev0-alert", "Service start failed", fmt.Sprintf("%s: %v", id, err))
	}
	return err
}

func (m *ServicesModule) StopService(id string) error {
	mgr, _, err := m.state()
	if err != nil {
		return err
	}
	return mgr.Stop(id)
}

func (m *ServicesModule) RestartService(id string) error {
	mgr, deps, err := m.state()
	if err != nil {
		return err
	}
	_, err = mgr.Restart(id)
	if err != nil && deps.Notify != nil {
		deps.Notify("dev0-alert", "Service restart failed", fmt.Sprintf("%s: %v", id, err))
	}
	return err
}

func (m *ServicesModule) RestartRunning() {
	mgr, _, err := m.state()
	if err != nil {
		return
	}
	for _, st := range mgr.ListStatuses() {
		if st.Status == "running" {
			_, _ = mgr.Restart(st.ID)
		}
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
	mgr, deps, err := api.m.state()
	if err != nil {
		return services.ServiceStatus{}, err
	}
	st, err := mgr.Start(id)
	if deps.OnServiceStateChanged != nil {
		deps.OnServiceStateChanged()
	}
	if err != nil && deps.Notify != nil {
		deps.Notify("dev0-alert", "Service start failed", fmt.Sprintf("%s: %v", id, err))
	}
	return st, err
}

func (api *ServicesAPI) StopService(id string) error {
	mgr, deps, err := api.m.state()
	if err != nil {
		return err
	}
	err = mgr.Stop(id)
	if deps.OnServiceStateChanged != nil {
		deps.OnServiceStateChanged()
	}
	return err
}

func (api *ServicesAPI) RestartService(id string) (services.ServiceStatus, error) {
	mgr, deps, err := api.m.state()
	if err != nil {
		return services.ServiceStatus{}, err
	}
	st, err := mgr.Restart(id)
	if deps.OnServiceStateChanged != nil {
		deps.OnServiceStateChanged()
	}
	if err != nil && deps.Notify != nil {
		deps.Notify("dev0-alert", "Service restart failed", fmt.Sprintf("%s: %v", id, err))
	}
	return st, err
}

func (api *ServicesAPI) StartAllServices() []services.ServiceStatus {
	mgr, deps, err := api.m.state()
	if err != nil {
		return []services.ServiceStatus{}
	}
	list := mgr.StartAll()
	if deps.OnServiceStateChanged != nil {
		deps.OnServiceStateChanged()
	}
	return list
}

func (api *ServicesAPI) StopAllServices() []services.ServiceStatus {
	mgr, deps, err := api.m.state()
	if err != nil {
		return []services.ServiceStatus{}
	}
	mgr.StopAll()
	list := mgr.ListStatuses()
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
	if _, _, err := m.state(); err != nil {
		return "", err
	}
	_, port := m.mailpitStatus()
	if port <= 0 {
		port = 8025
	}
	return fmt.Sprintf("http://127.0.0.1:%d", port), nil
}

func (api *ServicesAPI) MailpitUnread() int {
	running, port := api.m.mailpitStatus()
	if !running {
		return 0
	}
	return mailpit.UnreadCount(port)
}

func (api *ServicesAPI) MailpitListMessages() ([]mailpit.MessageSummary, error) {
	base, err := api.m.mailpitBaseURL()
	if err != nil {
		return nil, err
	}
	return mailpit.ListMessages(base, 50)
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
