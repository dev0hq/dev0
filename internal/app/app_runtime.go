package app

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/downloader"
	"github.com/dev0hq/dev0/internal/editors"
	"github.com/dev0hq/dev0/internal/importer"
	"github.com/dev0hq/dev0/internal/phpmgr"
	"github.com/dev0hq/dev0/internal/ports"
	"github.com/dev0hq/dev0/internal/services"
)

func (a *App) collectRuntimeBinDirs() []string {
	cfg := a.getConfig()
	var dirs []string
	versions := a.ListPHPVersions()
	for _, v := range versions {
		if cfg.ActivePHP != "" && v.Version == cfg.ActivePHP {
			dirs = append(dirs, v.Dir)
			break
		}
	}
	if len(dirs) == 0 && len(versions) > 0 {
		dirs = append(dirs, versions[0].Dir)
	}
	for _, bin := range a.svcMgr.BinaryPaths() {
		if bin != "" {
			dirs = append(dirs, filepath.Dir(bin))
		}
	}
	return dirs
}

// PHP versions & php.ini management.
func (a *App) ListPHPVersions() []phpmgr.PHPVersion {
	return phpmgr.ScanVersions(a.getConfig().RuntimeDir, nil)
}

func (a *App) ReadPHPIni(iniPath string) (phpmgr.PHPIniSettings, error) {
	if err := phpmgr.ValidateIniPath(iniPath, a.ListPHPVersions()); err != nil {
		return phpmgr.PHPIniSettings{}, err
	}
	return phpmgr.ReadPHPIni(iniPath)
}

func (a *App) WritePHPIni(iniPath string, patch phpmgr.PHPIniPatch) (string, error) {
	if err := phpmgr.ValidateIniPath(iniPath, a.ListPHPVersions()); err != nil {
		return "", err
	}
	bak, err := phpmgr.WritePHPIni(iniPath, patch)
	if err == nil {
		a.logBuf.Append("php", "ok", fmt.Sprintf("updated %s", filepath.Base(iniPath)))
	}
	return bak, err
}

func (a *App) SetActivePHP(version string) ([]services.ServiceStatus, error) {
	clean := strings.TrimSpace(version)
	next := a.getConfig()
	next.ActivePHP = clean
	if _, err := a.SaveConfig(next); err != nil {
		return nil, err
	}
	for _, v := range a.ListPHPVersions() {
		if v.Version == clean && v.CGIExe != "" {
			if err := a.svcMgr.SetBinaryOverride("php", v.CGIExe); err == nil {
				a.logBuf.Append("php", "ok", fmt.Sprintf("switched global PHP to %s (%s)", v.Version, v.Source))
			}
			break
		}
	}
	return a.svcMgr.ListStatuses(), nil
}

// Port conflict inspection & reassignment.
func (a *App) InspectServicePorts() map[int]ports.PortOwner {
	statuses := a.svcMgr.ListStatuses()
	portList := make([]int, 0, len(statuses)*2)
	managedPIDs := make(map[int]bool)
	for _, st := range statuses {
		if st.ActivePort > 0 {
			portList = append(portList, st.ActivePort)
		}
		for _, p := range st.Ports {
			portList = append(portList, p)
		}
		if st.PID > 0 {
			managedPIDs[st.PID] = true
		}
	}
	return ports.InspectPorts(portList, managedPIDs)
}

func (a *App) KillPortOwner(port, expectedPID int, expectedName string) error {
	managedPIDs := make(map[int]bool)
	for _, st := range a.svcMgr.ListStatuses() {
		if st.PID > 0 {
			managedPIDs[st.PID] = true
		}
	}
	if err := ports.KillPortOwner(port, expectedPID, expectedName, managedPIDs); err != nil {
		return err
	}
	a.logBuf.Append("ports", "ok", fmt.Sprintf("terminated conflicting process %s (PID %d) on port %d", expectedName, expectedPID, port))
	return nil
}

func (a *App) KillPortProcess(pid int) error {
	managedPIDs := make(map[int]bool)
	statuses := a.svcMgr.ListStatuses()
	portList := make([]int, 0, len(statuses)*2)
	for _, st := range statuses {
		if st.ActivePort > 0 {
			portList = append(portList, st.ActivePort)
		}
		for _, p := range st.Ports {
			portList = append(portList, p)
		}
		if st.PID > 0 {
			managedPIDs[st.PID] = true
		}
	}
	owners := ports.InspectPorts(portList, managedPIDs)
	for port, owner := range owners {
		if owner.PID == pid {
			return a.KillPortOwner(port, pid, owner.ProcessName)
		}
	}
	return fmt.Errorf("PID %d is not currently listening on a managed service port", pid)
}

func (a *App) AssignFreeServicePort(id string, preferred int) (int, error) {
	freePort, err := ports.FindFreePort(a.getConfig().BindAddress, preferred)
	if err != nil {
		return 0, err
	}
	if err := a.svcMgr.SetPortOverride(id, freePort); err != nil {
		return 0, err
	}
	a.logBuf.Append("ports", "ok", fmt.Sprintf("moved %s to free port %d", id, freePort))
	return freePort, nil
}

// Editors & stack shell.
func (a *App) ListEditors() []editors.EditorInfo {
	return editors.DetectEditors(a.getConfig().CustomEditors)
}

func (a *App) OpenInEditor(folderPath, editorID string) error {
	clean, err := validateDirInRoots(folderPath, a.getConfig().WWWRoots)
	if err != nil {
		return err
	}
	list := a.ListEditors()
	chosen := editors.ResolveEditor(list, a.getConfig().DefaultEditor, editorID)
	if chosen == nil {
		return fmt.Errorf("no editor found; add one in Settings > Paths & Stack")
	}
	if err := editors.LaunchEditor(*chosen, clean); err != nil {
		return err
	}
	a.logBuf.Append("editor", "ok", fmt.Sprintf("opened %s in %s", filepath.Base(clean), chosen.Name))
	return nil
}

func (a *App) OpenStackShell(folderPath string) error {
	clean, err := validateDirInRoots(folderPath, a.getConfig().WWWRoots)
	if err != nil {
		return err
	}
	binDirs := a.collectRuntimeBinDirs()
	if err := editors.OpenStackShell(clean, binDirs, map[string]string{"DEV0_ACTIVE": "1"}); err != nil {
		return err
	}
	a.logBuf.Append("shell", "ok", fmt.Sprintf("opened stack shell in %s", filepath.Base(clean)))
	return nil
}

// Runtime installer.
func (a *App) OfficialDownloadPages() map[string]string {
	return downloader.OfficialDownloadPages()
}

func (a *App) ResolveLatestRuntime(serviceID string) (downloader.ReleaseAsset, error) {
	return downloader.ResolveLatestRelease(serviceID)
}

func (a *App) InstallServiceRuntime(serviceID, url, expectedSHA256 string) ([]services.ServiceStatus, error) {
	id := strings.ToLower(strings.TrimSpace(serviceID))
	if err := downloader.ValidateServiceID(id); err != nil {
		return nil, err
	}
	runtimeDir := a.getConfig().RuntimeDir
	dest := filepath.Join(runtimeDir, id)
	if ok, err := isPathWithin(runtimeDir, dest); err != nil || !ok {
		return nil, fmt.Errorf("invalid runtime destination for %q", id)
	}
	baseCtx := a.stopCtx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(baseCtx, 5*time.Minute)
	defer cancel()
	sum, err := downloader.DownloadAndExtractZipContext(ctx, strings.TrimSpace(url), strings.TrimSpace(expectedSHA256), dest)
	if err != nil {
		a.logBuf.Append("installer", "err", fmt.Sprintf("%s install failed: %v", id, err))
		return nil, err
	}
	a.logBuf.Append("installer", "ok", fmt.Sprintf("installed %s (sha256 %s...)", id, sum[:min(12, len(sum))]))
	a.svcMgr.ScanRuntimes()
	return a.svcMgr.ListStatuses(), nil
}

// External stack importer & Apache preset.
func (a *App) ScanExternalStacks(extraDir string) []importer.DetectedStack {
	var extras []string
	if strings.TrimSpace(extraDir) != "" {
		extras = append(extras, extraDir)
	}
	return importer.ScanExternalStacks(extras)
}

func (a *App) ApplyStackImport(stack importer.DetectedStack, addWWW, installApache bool, apachePort int) (config.Config, error) {
	next, apacheInstalled, err := importer.ApplyImport(a.getConfig(), a.paths.ServicesDir, stack, addWWW, installApache, apachePort)
	if err != nil {
		return config.Config{}, err
	}
	saved, err := a.SaveConfig(next)
	if err != nil {
		return config.Config{}, err
	}
	if apacheInstalled {
		_, _ = a.ReloadManifests()
		a.logBuf.Append("importer", "ok", fmt.Sprintf("installed Apache preset on port %d", apachePort))
	}
	a.svcMgr.ScanRuntimes()
	a.logBuf.Append("importer", "ok", fmt.Sprintf("imported %s stack (%s)", stack.Kind, stack.RootDir))
	return saved, nil
}

func (a *App) InstallApachePreset(port int) ([]services.ServiceStatus, error) {
	if port <= 0 {
		port = 8080
	}
	if _, err := importer.InstallApachePreset(a.paths.ServicesDir, "", port); err != nil {
		return nil, err
	}
	a.logBuf.Append("services", "ok", fmt.Sprintf("installed Apache preset in services.d/apache.json (port %d)", port))
	return a.ReloadManifests()
}
