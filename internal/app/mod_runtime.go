package app

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/doctor"
	"github.com/dev0hq/dev0/internal/downloader"
	"github.com/dev0hq/dev0/internal/editors"
	"github.com/dev0hq/dev0/internal/importer"
	"github.com/dev0hq/dev0/internal/phpmgr"
	"github.com/dev0hq/dev0/internal/ports"
	"github.com/dev0hq/dev0/internal/remote"
	"github.com/dev0hq/dev0/internal/services"
)

// RuntimeAPI exposes always-available PHP, port, editor, runtime installer, importer, and Doctor RPCs.
type RuntimeAPI struct {
	deps func() Deps
}

func (api *RuntimeAPI) collectRuntimeBinDirs() []string {
	deps := api.deps()
	cfg := deps.Config()
	var dirs []string
	versions := api.ListPHPVersions()
	for _, v := range versions {
		if cfg.ActivePHP != "" && v.Version == cfg.ActivePHP {
			dirs = append(dirs, v.Dir)
			break
		}
	}
	if len(dirs) == 0 && len(versions) > 0 {
		dirs = append(dirs, versions[0].Dir)
	}
	if deps.RuntimeBinPaths != nil {
		for _, bin := range deps.RuntimeBinPaths() {
			if bin != "" {
				dirs = append(dirs, filepath.Dir(bin))
			}
		}
	}
	return dirs
}

func (api *RuntimeAPI) switchActivePHP(version string) error {
	deps := api.deps()
	clean := strings.TrimSpace(version)
	for _, v := range api.ListPHPVersions() {
		if v.Version == clean && v.CGIExe != "" {
			if deps.SetServiceBinary != nil {
				if err := deps.SetServiceBinary("php", v.CGIExe); err == nil {
					deps.Log("php", "ok", fmt.Sprintf("switched global PHP to %s (%s)", v.Version, v.Source))
				}
			}
			break
		}
	}
	return nil
}

// ListPHPVersions discovers installed PHP binaries and php.ini paths.
func (api *RuntimeAPI) ListPHPVersions() []phpmgr.PHPVersion {
	return phpmgr.ScanVersions(api.deps().Config().RuntimeDir, nil)
}

func (api *RuntimeAPI) ReadPHPIni(iniPath string) (phpmgr.PHPIniSettings, error) {
	if err := phpmgr.ValidateIniPath(iniPath, api.ListPHPVersions()); err != nil {
		return phpmgr.PHPIniSettings{}, err
	}
	return phpmgr.ReadPHPIni(iniPath)
}

func (api *RuntimeAPI) WritePHPIni(iniPath string, patch phpmgr.PHPIniPatch) (string, error) {
	if err := phpmgr.ValidateIniPath(iniPath, api.ListPHPVersions()); err != nil {
		return "", err
	}
	bak, err := phpmgr.WritePHPIni(iniPath, patch)
	if err == nil {
		api.deps().Log("php", "ok", fmt.Sprintf("updated %s", filepath.Base(iniPath)))
	}
	return bak, err
}

func (api *RuntimeAPI) SetActivePHP(version string) ([]services.ServiceStatus, error) {
	deps := api.deps()
	clean := strings.TrimSpace(version)
	next := deps.Config()
	next.ActivePHP = clean
	if _, err := deps.SaveConfig(next); err != nil {
		return nil, err
	}
	_ = api.switchActivePHP(clean)
	if deps.ListServiceStatuses != nil {
		return deps.ListServiceStatuses(), nil
	}
	return []services.ServiceStatus{}, nil
}

func (api *RuntimeAPI) InspectServicePorts() map[int]ports.PortOwner {
	deps := api.deps()
	var statuses []services.ServiceStatus
	if deps.ListServiceStatuses != nil {
		statuses = deps.ListServiceStatuses()
	}
	portList := make([]int, 0, len(statuses)*2)
	managedPIDs := make(map[int]bool)
	for _, st := range statuses {
		if st.ActivePort > 0 {
			portList = append(portList, st.ActivePort)
		}
		portList = append(portList, st.Ports...)
		if st.PID > 0 {
			managedPIDs[st.PID] = true
		}
	}
	return ports.InspectPorts(portList, managedPIDs)
}

func (api *RuntimeAPI) KillPortOwner(port, expectedPID int, expectedName string) error {
	deps := api.deps()
	managedPIDs := make(map[int]bool)
	if deps.ListServiceStatuses != nil {
		for _, st := range deps.ListServiceStatuses() {
			if st.PID > 0 {
				managedPIDs[st.PID] = true
			}
		}
	}
	if err := ports.KillPortOwner(port, expectedPID, expectedName, managedPIDs); err != nil {
		return err
	}
	deps.Log("ports", "ok", fmt.Sprintf("terminated conflicting process %s (PID %d) on port %d", expectedName, expectedPID, port))
	return nil
}

func (api *RuntimeAPI) KillPortProcess(pid int) error {
	deps := api.deps()
	managedPIDs := make(map[int]bool)
	var statuses []services.ServiceStatus
	if deps.ListServiceStatuses != nil {
		statuses = deps.ListServiceStatuses()
	}
	portList := make([]int, 0, len(statuses)*2)
	for _, st := range statuses {
		if st.ActivePort > 0 {
			portList = append(portList, st.ActivePort)
		}
		portList = append(portList, st.Ports...)
		if st.PID > 0 {
			managedPIDs[st.PID] = true
		}
	}
	owners := ports.InspectPorts(portList, managedPIDs)
	for port, owner := range owners {
		if owner.PID == pid {
			return api.KillPortOwner(port, pid, owner.ProcessName)
		}
	}
	return fmt.Errorf("PID %d is not currently listening on a managed service port", pid)
}

func (api *RuntimeAPI) AssignFreeServicePort(id string, preferred int) (int, error) {
	deps := api.deps()
	freePort, err := ports.FindFreePort(deps.Config().BindAddress, preferred)
	if err != nil {
		return 0, err
	}
	if deps.SetServicePort != nil {
		if err := deps.SetServicePort(id, freePort); err != nil {
			return 0, err
		}
	}
	deps.Log("ports", "ok", fmt.Sprintf("moved %s to free port %d", id, freePort))
	return freePort, nil
}

func (api *RuntimeAPI) ListEditors() []editors.EditorInfo {
	return editors.DetectEditors(api.deps().Config().CustomEditors)
}

func (api *RuntimeAPI) OpenInEditor(folderPath, editorID string) error {
	deps := api.deps()
	clean, err := validateDirInRoots(folderPath, deps.Config().WWWRoots)
	if err != nil {
		return err
	}
	list := api.ListEditors()
	chosen := editors.ResolveEditor(list, deps.Config().DefaultEditor, editorID)
	if chosen == nil {
		return fmt.Errorf("no editor found; add one in Settings > Paths & Stack")
	}
	if err := editors.LaunchEditor(*chosen, clean); err != nil {
		return err
	}
	deps.Log("editor", "ok", fmt.Sprintf("opened %s in %s", filepath.Base(clean), chosen.Name))
	return nil
}

func (api *RuntimeAPI) OpenStackShell(folderPath string) error {
	deps := api.deps()
	clean, err := validateDirInRoots(folderPath, deps.Config().WWWRoots)
	if err != nil {
		return err
	}
	binDirs := api.collectRuntimeBinDirs()
	if err := editors.OpenStackShell(clean, binDirs, map[string]string{"DEV0_ACTIVE": "1"}); err != nil {
		return err
	}
	deps.Log("shell", "ok", fmt.Sprintf("opened stack shell in %s", filepath.Base(clean)))
	return nil
}

func (api *RuntimeAPI) OfficialDownloadPages() map[string]string {
	return downloader.OfficialDownloadPages()
}

func (api *RuntimeAPI) ResolveLatestRuntime(serviceID string) (downloader.ReleaseAsset, error) {
	return downloader.ResolveLatestRelease(serviceID)
}

func (api *RuntimeAPI) InstallServiceRuntime(serviceID, url, expectedSHA256 string) ([]services.ServiceStatus, error) {
	return api.InstallServiceRuntimeVersion(serviceID, "", url, expectedSHA256)
}

// InstallServiceRuntimeVersion installs a SHA-256 verified archive into runtimes/<id>/ (or
// runtimes/<id>/<version>/ for side-by-side multi-version runtimes).
func (api *RuntimeAPI) InstallServiceRuntimeVersion(serviceID, version, url, expectedSHA256 string) ([]services.ServiceStatus, error) {
	deps := api.deps()
	id := strings.ToLower(strings.TrimSpace(serviceID))
	if err := downloader.ValidateServiceID(id); err != nil {
		return nil, err
	}
	runtimeDir := deps.Config().RuntimeDir
	dest := filepath.Join(runtimeDir, id)
	ver := strings.TrimSpace(version)
	if ver != "" {
		if strings.Contains(ver, "..") || strings.ContainsAny(ver, `/\`) {
			return nil, fmt.Errorf("invalid runtime version %q", version)
		}
		for _, r := range ver {
			if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '.' && r != '_' && r != '-' {
				return nil, fmt.Errorf("invalid runtime version %q", version)
			}
		}
		dest = filepath.Join(dest, ver)
	}
	if ok, err := isPathWithin(runtimeDir, dest); err != nil || !ok {
		return nil, fmt.Errorf("invalid runtime destination for %q", id)
	}
	baseCtx := deps.StopCtx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(baseCtx, 5*time.Minute)
	defer cancel()
	sum, err := downloader.DownloadAndInstallRuntimeContext(ctx, strings.TrimSpace(url), strings.TrimSpace(expectedSHA256), dest, "")
	if err != nil {
		deps.Log("installer", "err", fmt.Sprintf("%s install failed: %v", id, err))
		return nil, err
	}
	deps.Log("installer", "ok", fmt.Sprintf("installed %s (sha256 %s...)", id, sum[:min(12, len(sum))]))
	if deps.ScanRuntimes != nil {
		deps.ScanRuntimes()
	}
	if deps.ListServiceStatuses != nil {
		return deps.ListServiceStatuses(), nil
	}
	return []services.ServiceStatus{}, nil
}

func (api *RuntimeAPI) ScanExternalStacks(extraDir string) []importer.DetectedStack {
	var extras []string
	if strings.TrimSpace(extraDir) != "" {
		extras = append(extras, extraDir)
	}
	return importer.ScanExternalStacks(extras)
}

func (api *RuntimeAPI) ApplyStackImport(stack importer.DetectedStack, addWWW, installApache bool, apachePort int) (config.Config, error) {
	deps := api.deps()
	next, apacheInstalled, err := importer.ApplyImport(deps.Config(), deps.Paths.ServicesDir, stack, addWWW, installApache, apachePort)
	if err != nil {
		return config.Config{}, err
	}
	saved, err := deps.SaveConfig(next)
	if err != nil {
		return config.Config{}, err
	}
	if apacheInstalled && deps.ReloadManifests != nil {
		_ = deps.ReloadManifests()
		deps.Log("importer", "ok", fmt.Sprintf("installed Apache preset on port %d", apachePort))
	}
	if deps.ScanRuntimes != nil {
		deps.ScanRuntimes()
	}
	deps.Log("importer", "ok", fmt.Sprintf("imported %s stack (%s)", stack.Kind, stack.RootDir))
	return saved, nil
}

func (api *RuntimeAPI) InstallApachePreset(port int) ([]services.ServiceStatus, error) {
	deps := api.deps()
	if port <= 0 {
		port = 8080
	}
	if _, err := importer.InstallApachePreset(deps.Paths.ServicesDir, "", port); err != nil {
		return nil, err
	}
	deps.Log("services", "ok", fmt.Sprintf("installed Apache preset in services.d/apache.json (port %d)", port))
	if deps.ReloadManifests != nil {
		if err := deps.ReloadManifests(); err != nil {
			return nil, err
		}
	}
	if deps.ListServiceStatuses != nil {
		return deps.ListServiceStatuses(), nil
	}
	return []services.ServiceStatus{}, nil
}

// RunDoctor executes stack diagnostics using the active PHP ini, services, nginx, keyring, and discovered sites.
func (api *RuntimeAPI) RunDoctor() doctor.Report {
	deps := api.deps()
	cfg := deps.Config()
	phpVersions := api.ListPHPVersions()
	iniPath := ""
	for _, v := range phpVersions {
		if cfg.ActivePHP != "" && v.Version == cfg.ActivePHP && v.IniPath != "" {
			iniPath = v.IniPath
			break
		}
		if iniPath == "" && v.IniPath != "" {
			iniPath = v.IniPath
		}
	}
	var svcs []services.ServiceStatus
	if deps.ListServiceStatuses != nil {
		svcs = deps.ListServiceStatuses()
	}
	nginxExe := ""
	if deps.RuntimeBinPaths != nil {
		for _, bin := range deps.RuntimeBinPaths() {
			base := strings.ToLower(filepath.Base(bin))
			if base == "nginx.exe" || base == "nginx" {
				nginxExe = bin
				break
			}
		}
	}
	sites := deps.ListSites()
	nativeProbe, proxyPortOwners := collectDoctorNativeProxy(deps, cfg, svcs)
	return doctor.RunWithOptions(cfg, deps.Paths, sites, iniPath, doctor.Options{
		Services:        svcs,
		PHPVersions:     phpVersions,
		NginxExe:        nginxExe,
		SecretsHealth:   probeSecretsHealth(deps.Secrets),
		DaemonStatus:    collectDoctorDaemonStatus(),
		NativeProxy:     nativeProbe,
		PortOwners:      proxyPortOwners,
		PluginApprovals: collectDoctorPluginApprovals(deps),
		RemotesTrust:    collectDoctorRemotesTrust(deps),
	})
}

func collectDoctorDaemonStatus() *doctor.DaemonProbeResult {
	ep, err := daemon.DefaultEndpoint()
	if err != nil {
		return &doctor.DaemonProbeResult{Error: err.Error()}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	st, err := daemon.NewClient(ep, 250*time.Millisecond).Status(ctx)
	if err != nil {
		return &doctor.DaemonProbeResult{Endpoint: ep, Error: err.Error()}
	}
	return &doctor.DaemonProbeResult{
		Reachable:       true,
		PID:             st.PID,
		Version:         st.Version,
		ProtocolVersion: st.ProtocolVersion,
		Endpoint:        ep,
	}
}

// ProbeDaemonStatus reports live dev0d reachability, protocol version, and capabilities.
func (api *RuntimeAPI) ProbeDaemonStatus() DaemonBridgeStatus {
	return ProbeDaemonStatus(api.deps().Config().Daemon, "")
}

// GetDaemonOwnershipStatus queries dev0d IPC v6 ownership state across proxy, tunnels, and jobs.
func (api *RuntimeAPI) GetDaemonOwnershipStatus() DaemonOwnershipSnapshot {
	ctx, cancel := context.WithTimeout(context.Background(), daemonListTimeout)
	defer cancel()
	return GetDaemonOwnershipSnapshot(ctx, "")
}

func collectDoctorNativeProxy(deps Deps, cfg config.Config, svcs []services.ServiceStatus) (*doctor.NativeProxyProbe, map[int]ports.PortOwner) {
	var probe *doctor.NativeProxyProbe
	if own := DaemonOwnershipConfigFromConfig(cfg.Daemon); cfg.Daemon.Enabled && own.OwnProxy {
		ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
		st, err := QueryDaemonProxyStatus(ctx, "")
		cancel()
		if err == nil && st.Owned {
			probe = &doctor.NativeProxyProbe{
				Running:   st.Running,
				Routes:    st.Routes,
				LastError: st.LastError,
			}
			if st.HTTPPort > 0 {
				probe.HTTPAddr = fmt.Sprintf("%s:%d", cfg.BindAddress, st.HTTPPort)
			}
			if st.HTTPSPort > 0 {
				probe.HTTPSAddr = fmt.Sprintf("%s:%d", cfg.BindAddress, st.HTTPSPort)
			}
			if st.Running {
				return probe, nil
			}
		}
	}
	if probe == nil && deps.Host != nil {
		if modAny, ok := deps.Host.Get("sites"); ok {
			if sm, ok := modAny.(*SitesModule); ok {
				st := sm.nativeProxyStatus()
				probe = &doctor.NativeProxyProbe{
					Running:   st.Running,
					HTTPAddr:  st.HTTPAddr,
					HTTPSAddr: st.HTTPSAddr,
					Routes:    st.RouteCount,
					LastError: st.LastError,
				}
			}
		}
	}
	if !isNativeProxyActive(cfg) || (probe != nil && probe.Running) {
		return probe, nil
	}
	httpPort := cfg.Proxy.HTTPPort
	if httpPort <= 0 {
		httpPort = 80
	}
	httpsPort := cfg.Proxy.HTTPSPort
	if httpsPort <= 0 {
		httpsPort = 443
	}
	managedPIDs := make(map[int]bool, len(svcs))
	for _, st := range svcs {
		if st.PID > 0 {
			managedPIDs[st.PID] = true
		}
	}
	owners := ports.InspectPorts([]int{httpPort, httpsPort}, managedPIDs)
	return probe, owners
}

func collectDoctorPluginApprovals(deps Deps) map[string]doctor.PluginApprovalRecord {
	if deps.DB == nil || deps.DB.SQL() == nil {
		return nil
	}
	rows, err := deps.DB.SQL().QueryContext(context.Background(), `SELECT id, sha256, capabilities_json FROM plugin_approvals`)
	if err != nil {
		return nil
	}
	defer func() { _ = rows.Close() }()
	out := make(map[string]doctor.PluginApprovalRecord)
	for rows.Next() {
		var id, sha, capsJSON string
		if err := rows.Scan(&id, &sha, &capsJSON); err != nil {
			continue
		}
		var caps []string
		_ = json.Unmarshal([]byte(capsJSON), &caps)
		out[id] = doctor.PluginApprovalRecord{
			ID:           id,
			SHA256:       sha,
			Capabilities: caps,
		}
	}
	_ = rows.Err()
	return out
}

func collectDoctorRemotesTrust(deps Deps) []doctor.RemoteTrustRecord {
	if deps.DB == nil || deps.DB.SQL() == nil {
		return nil
	}
	sqlDB := deps.DB.SQL()
	approvals := make(map[string]string)
	if tRows, err := sqlDB.QueryContext(context.Background(), `SELECT id, spec_sha256 FROM trusted_remotes`); err == nil {
		defer func() { _ = tRows.Close() }()
		for tRows.Next() {
			var id, sha string
			if tRows.Scan(&id, &sha) == nil {
				approvals[id] = strings.ToLower(strings.TrimSpace(sha))
			}
		}
		_ = tRows.Err()
	}

	dRows, err := sqlDB.QueryContext(context.Background(), `SELECT id, name, host, port, username, env, supervisor, ssh_host_id, services_json, tunnels_json FROM remote_devboxes ORDER BY id ASC`)
	if err != nil {
		return nil
	}
	defer func() { _ = dRows.Close() }()

	var out []doctor.RemoteTrustRecord
	for dRows.Next() {
		var box remote.Devbox
		var svcJSON, tunJSON string
		if err := dRows.Scan(&box.ID, &box.Name, &box.Host, &box.Port, &box.User, &box.Env, &box.Supervisor, &box.SSHHostID, &svcJSON, &tunJSON); err != nil {
			continue
		}
		_ = json.Unmarshal([]byte(svcJSON), &box.Services)
		_ = json.Unmarshal([]byte(tunJSON), &box.Tunnels)

		rec := doctor.RemoteTrustRecord{
			ID:   box.ID,
			Name: box.Name,
		}
		approvedSHA, hasApproval := approvals[box.ID]
		rec.ApprovedSHA256 = approvedSHA
		curSHA, sErr := remote.SpecSHA256(box)
		if sErr != nil {
			rec.Drifted = hasApproval
			rec.Reason = sErr.Error()
			out = append(out, rec)
			continue
		}
		rec.CurrentSHA256 = curSHA
		if !hasApproval {
			rec.Reason = "remote devbox is not trusted"
		} else if approvedSHA == "" || subtle.ConstantTimeCompare([]byte(approvedSHA), []byte(curSHA)) != 1 {
			rec.Drifted = true
			rec.Reason = "remote devbox spec sha256 changed since approval"
		} else {
			rec.Trusted = true
		}
		out = append(out, rec)
	}
	_ = dRows.Err()
	return out
}
