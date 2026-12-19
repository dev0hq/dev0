package app

import (
	"fmt"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/doctor"
	"github.com/dev0hq/dev0/internal/mailpit"
	"github.com/dev0hq/dev0/internal/services"
)

func (a *App) ListServices() []services.ServiceStatus { return a.svcMgr.ListStatuses() }

func (a *App) ScanRuntimes() []services.ServiceStatus {
	a.svcMgr.ScanRuntimes()
	return a.svcMgr.ListStatuses()
}

func (a *App) ReloadManifests() ([]services.ServiceStatus, error) {
	list, err := config.LoadServiceManifests(a.paths.ServicesDir)
	if err != nil {
		return nil, err
	}
	a.svcMgr.UpdateManifests(list)
	a.logBuf.Append("services", "ok", fmt.Sprintf("reloaded %d manifests", len(list)))
	return a.svcMgr.ListStatuses(), nil
}

func (a *App) StartService(id string) (services.ServiceStatus, error)   { return a.svcMgr.Start(id) }
func (a *App) StopService(id string) error                              { return a.svcMgr.Stop(id) }
func (a *App) RestartService(id string) (services.ServiceStatus, error) { return a.svcMgr.Restart(id) }
func (a *App) StartAllServices() []services.ServiceStatus               { return a.svcMgr.StartAll() }

func (a *App) StopAllServices() []services.ServiceStatus {
	a.svcMgr.StopAll()
	return a.svcMgr.ListStatuses()
}

func (a *App) SetServicePort(id string, port int) ([]services.ServiceStatus, error) {
	if err := a.svcMgr.SetPortOverride(id, port); err != nil {
		return nil, err
	}
	return a.svcMgr.ListStatuses(), nil
}

func (a *App) SetServiceBinary(id, binaryPath string) ([]services.ServiceStatus, error) {
	if err := a.svcMgr.SetBinaryOverride(id, binaryPath); err != nil {
		return nil, err
	}
	return a.svcMgr.ListStatuses(), nil
}

func (a *App) StartWatcher(site, name, command, workDir string) (services.WatcherStatus, error) {
	return a.svcMgr.StartWatcher(site, name, command, workDir)
}

func (a *App) StopWatcher(id string) error            { return a.svcMgr.StopWatcher(id) }
func (a *App) ListWatchers() []services.WatcherStatus { return a.svcMgr.ListWatchers() }

func (a *App) MailpitUnread() int { return mailpit.UnreadCount(8025) }

func (a *App) MailpitListMessages() ([]mailpit.MessageSummary, error) {
	return mailpit.ListMessages("http://127.0.0.1:8025", 50)
}

func (a *App) MailpitGetMessage(id string) (mailpit.MessageDetail, error) {
	return mailpit.GetMessage("http://127.0.0.1:8025", id)
}

func (a *App) MailpitDeleteAll() error {
	if err := mailpit.DeleteAll("http://127.0.0.1:8025"); err != nil {
		return err
	}
	a.logBuf.Append("mailpit", "info", "cleared Mailpit inbox")
	return nil
}

func (a *App) RunDoctor() doctor.Report {
	cfg := a.getConfig()
	iniPath := ""
	for _, v := range a.ListPHPVersions() {
		if cfg.ActivePHP != "" && v.Version == cfg.ActivePHP && v.IniPath != "" {
			iniPath = v.IniPath
			break
		}
		if iniPath == "" && v.IniPath != "" {
			iniPath = v.IniPath
		}
	}
	return doctor.Run(cfg, a.paths, a.ListSites(), iniPath)
}
