package app

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/remote"
	"github.com/dev0hq/dev0/internal/workspace"
)

// Bootstrap hydrates the active workspace directory on frame 0 via BootstrapPayload.ModuleData["workspaces"].
func (m *WorkspacesModule) Bootstrap(_ context.Context) any {
	active, _ := m.api.ActiveWorkspace()
	return map[string]any{
		"activeWorkspace": active,
	}
}

// GenerateWorkspaceLockPortable writes a team-portable .dev0.lock omitting machine-local binary
// paths and OS-specific binary SHA-256 hashes.
func (api *WorkspacesAPI) GenerateWorkspaceLockPortable(projectDir string) (workspace.Lockfile, error) {
	return api.generateWorkspaceLockWithOptions(projectDir, workspace.LockfileOptions{Portable: true})
}

func (api *WorkspacesAPI) generateWorkspaceLockWithOptions(projectDir string, opts workspace.LockfileOptions) (workspace.Lockfile, error) {
	deps, err := api.m.state()
	if err != nil {
		return workspace.Lockfile{}, err
	}
	clean, err := validateExistingLocalDir(projectDir)
	if err != nil {
		return workspace.Lockfile{}, err
	}
	manifest, _, err := config.LoadWorkspaceManifest(clean)
	if err != nil {
		return workspace.Lockfile{}, err
	}
	if manifest == nil {
		return workspace.Lockfile{}, errors.New("no .dev0.json manifest found")
	}
	runtimes := resolveWorkspaceRuntimes(deps, manifest)
	lf, err := workspace.BuildLockfileWithOptions(clean, runtimes, opts)
	if err != nil {
		return workspace.Lockfile{}, err
	}
	if err := workspace.WriteLockfile(clean, lf); err != nil {
		return workspace.Lockfile{}, err
	}
	return lf, nil
}

// GetDaemonStatus returns live reachability and configuration status for the opt-in dev0d daemon.
func (api *WorkspacesAPI) GetDaemonStatus() DaemonBridgeStatus {
	deps, err := api.m.state()
	if err != nil {
		return DaemonBridgeStatus{Error: err.Error()}
	}
	var cfg config.DaemonConfig
	if deps.Config != nil {
		cfg = deps.Config().Daemon
	}
	return ProbeDaemonStatus(cfg, "")
}

// StartDaemon starts the per-user dev0d daemon in the background and returns its updated status.
func (api *WorkspacesAPI) StartDaemon() (DaemonBridgeStatus, error) {
	deps, err := api.m.state()
	if err != nil {
		return DaemonBridgeStatus{}, err
	}
	ctx := deps.StopCtx
	if ctx == nil {
		ctx = context.Background()
	}
	if err := StartDaemonProcess(ctx, ""); err != nil {
		return api.GetDaemonStatus(), err
	}
	return api.GetDaemonStatus(), nil
}

// StopDaemon asks the running dev0d daemon to shut down cleanly and returns its updated status.
func (api *WorkspacesAPI) StopDaemon() (DaemonBridgeStatus, error) {
	deps, err := api.m.state()
	if err != nil {
		return DaemonBridgeStatus{}, err
	}
	ctx := deps.StopCtx
	if ctx == nil {
		ctx = context.Background()
	}
	if err := StopDaemonProcess(ctx, ""); err != nil {
		return api.GetDaemonStatus(), err
	}
	return api.GetDaemonStatus(), nil
}

func workspaceRemotesModule(deps Deps) *RemotesModule {
	if deps.Host == nil {
		return nil
	}
	modAny, ok := deps.Host.Get("remotes")
	if !ok {
		return nil
	}
	rm, _ := modAny.(*RemotesModule)
	return rm
}

func workspaceSitesModule(deps Deps) *SitesModule {
	if deps.Host == nil {
		return nil
	}
	modAny, ok := deps.Host.Get("sites")
	if !ok {
		return nil
	}
	sm, _ := modAny.(*SitesModule)
	return sm
}

// activateWorkspaceRemote activates declared remote devbox tunnels for a trusted workspace
// with strict fail-closed confirmProd=false enforcement (production devboxes are never
// auto-tunneled silently during WorkspaceUp).
func (m *WorkspacesModule) activateWorkspaceRemote(deps Deps, canon string, manifest *config.WorkspaceManifestV4, res *WorkspaceActionResult) {
	if manifest == nil || manifest.Remote == nil {
		return
	}
	remSpec := manifest.Remote
	devboxRef := strings.TrimSpace(remSpec.Devbox)
	hostRef := strings.TrimSpace(remSpec.Host)
	if devboxRef == "" && hostRef == "" {
		return
	}

	rm := workspaceRemotesModule(deps)
	if rm == nil {
		res.Errors = append(res.Errors, "remote activation skipped: remotes module unavailable")
		return
	}
	boxes, err := rm.api.ListRemotes()
	if err != nil {
		res.Errors = append(res.Errors, fmt.Sprintf("list remotes: %v", err))
		return
	}
	var matched *remote.Devbox
	for i := range boxes {
		b := &boxes[i]
		if devboxRef != "" && (strings.EqualFold(b.ID, devboxRef) || strings.EqualFold(b.Name, devboxRef)) {
			matched = b
			break
		}
		if hostRef != "" && (strings.EqualFold(b.Host, hostRef) || strings.EqualFold(b.SSHHostID, hostRef)) {
			matched = b
			break
		}
	}
	if matched == nil {
		label := devboxRef
		if label == "" {
			label = hostRef
		}
		res.Errors = append(res.Errors, fmt.Sprintf("remote devbox %q not found in Remotes", label))
		return
	}
	if len(matched.Tunnels) == 0 {
		return
	}

	allowAuto := remSpec.AutoUse
	if deps.Config != nil && deps.Config().Remotes.AllowAutoTunnel {
		allowAuto = true
	}
	if !allowAuto {
		return
	}

	// Never auto-open production tunnels without explicit interactive confirmation.
	if strings.EqualFold(strings.TrimSpace(matched.Env), "production") || strings.EqualFold(strings.TrimSpace(matched.Env), "prod") {
		res.Errors = append(res.Errors, fmt.Sprintf("remote %q is marked production: confirm and start tunnels explicitly in Remotes", matched.Name))
		return
	}

	started, sErr := rm.api.StartRemoteTunnels(matched.ID, false)
	if sErr != nil {
		res.Errors = append(res.Errors, fmt.Sprintf("start remote tunnels for %q: %v", matched.ID, sErr))
		return
	}
	for _, st := range started {
		res.RemoteTunnelsStarted = append(res.RemoteTunnelsStarted, st.ID)
	}
	m.recordRemoteDevbox(canon, matched.ID)
}

func (m *WorkspacesModule) stopWorkspaceRemotes(deps Deps, targetDir string) []string {
	m.mu.Lock()
	var ids []string
	for dir, list := range m.remoteDevboxes {
		if sameWorkspacePath(dir, targetDir) {
			ids = append(ids, list...)
			delete(m.remoteDevboxes, dir)
		}
	}
	m.mu.Unlock()
	if len(ids) == 0 {
		return nil
	}
	rm := workspaceRemotesModule(deps)
	if rm == nil {
		return nil
	}
	var errs []string
	for _, id := range ids {
		if _, err := rm.api.StopRemoteTunnels(id); err != nil {
			errs = append(errs, fmt.Sprintf("stop remote tunnels %q: %v", id, err))
		}
	}
	return errs
}

func (m *WorkspacesModule) recordRemoteDevbox(canon, devboxID string) {
	if strings.TrimSpace(devboxID) == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.remoteDevboxes == nil {
		m.remoteDevboxes = make(map[string][]string)
	}
	for _, existing := range m.remoteDevboxes[canon] {
		if existing == devboxID {
			return
		}
	}
	m.remoteDevboxes[canon] = append(m.remoteDevboxes[canon], devboxID)
}

// activateWorkspaceProxy applies declared manifest.Proxy engine/ports/trafficCapture overrides
// onto configuration and syncs the native proxy when active.
func (m *WorkspacesModule) activateWorkspaceProxy(deps Deps, manifest *config.WorkspaceManifestV4, res *WorkspaceActionResult) {
	if manifest == nil || manifest.Proxy == nil {
		return
	}
	px := manifest.Proxy
	engine := strings.ToLower(strings.TrimSpace(px.Engine))
	if engine != "" {
		switch engine {
		case "nginx", "caddy", "apache", "native":
		default:
			res.Errors = append(res.Errors, fmt.Sprintf("unsupported workspace proxy engine %q", px.Engine))
			return
		}
	}

	if deps.Config != nil && deps.SaveConfig != nil {
		cfg := deps.Config()
		changed := false
		if engine != "" && (cfg.WebServer != engine || cfg.Proxy.Engine != engine) {
			cfg.WebServer = engine
			cfg.Proxy.Engine = engine
			changed = true
		}
		if px.HTTPPort > 0 && px.HTTPPort <= 65535 && cfg.Proxy.HTTPPort != px.HTTPPort {
			cfg.Proxy.HTTPPort = px.HTTPPort
			changed = true
		}
		if px.HTTPSPort > 0 && px.HTTPSPort <= 65535 && cfg.Proxy.HTTPSPort != px.HTTPSPort {
			cfg.Proxy.HTTPSPort = px.HTTPSPort
			changed = true
		}
		if px.TrafficCapture != cfg.Proxy.TrafficCapture {
			cfg.Proxy.TrafficCapture = px.TrafficCapture
			changed = true
		}
		if changed {
			if _, err := deps.SaveConfig(cfg); err != nil {
				res.Errors = append(res.Errors, fmt.Sprintf("apply workspace proxy settings: %v", err))
				return
			}
		}
	}

	if sitesMod := workspaceSitesModule(deps); sitesMod != nil && engine == "native" {
		if _, err := sitesMod.api.SyncVhostsNow(true); err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("sync native proxy: %v", err))
		}
	}

	label := engine
	if label == "" {
		label = "default"
	}
	if px.TrafficCapture {
		label += "+capture"
	}
	res.ProxyApplied = label
}
