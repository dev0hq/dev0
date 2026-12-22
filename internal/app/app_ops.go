package app

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/fsutil"
	"github.com/dev0hq/dev0/internal/services"
	"github.com/dev0hq/dev0/internal/share"
	"github.com/dev0hq/dev0/internal/store"
	"github.com/dev0hq/dev0/internal/vhosts"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// RestoreWindow unhides, unminimizes, and focuses the primary window.
func (a *App) RestoreWindow() {
	if _, mw := a.getWails(); mw != nil {
		mw.Show()
		mw.UnMinimise()
		mw.Focus()
	}
}

// WindowMinimize minimizes the main window.
func (a *App) WindowMinimize() {
	if _, win := a.getWails(); win != nil {
		win.Minimise()
	}
}

// WindowToggleMaximize toggles maximized state of the main window.
func (a *App) WindowToggleMaximize() {
	if _, win := a.getWails(); win != nil {
		win.ToggleMaximise()
	}
}

// WindowHideToTray hides the main window to the system tray.
func (a *App) WindowHideToTray() {
	if _, win := a.getWails(); win != nil {
		win.Hide()
	}
}

// WindowClose hides to tray when MinimizeToTray is enabled, otherwise quits.
func (a *App) WindowClose() {
	if a.getConfig().MinimizeToTray {
		if _, win := a.getWails(); win != nil {
			win.Hide()
		}
		return
	}
	a.QuitApp()
}

// ConfirmQuitWithCriticalOps asks the user before exiting while a DB import or dump is running.
func (a *App) ConfirmQuitWithCriticalOps() bool {
	w, win := a.getWails()
	if w == nil || w.Dialog == nil {
		return true
	}
	confirmed := false
	dlg := w.Dialog.Question().
		SetTitle("Operation in progress").
		SetMessage("A database import or dump is currently running. Quitting now may leave it incomplete.")
	cancelBtn := dlg.AddButton("Keep running")
	cancelBtn.SetAsCancel().SetAsDefault()
	quitBtn := dlg.AddButton("Quit anyway")
	quitBtn.OnClick(func() { confirmed = true })
	if win != nil {
		dlg.AttachToWindow(win)
	}
	dlg.Show()
	if !confirmed {
		a.quitting.Store(false)
	}
	return confirmed
}

// QuitGUIOnly exits the GUI while leaving the dev0d background stack running.
func (a *App) QuitGUIOnly() {
	a.stopStackOnQuit.Store(false)
	a.quitting.Store(true)
	if w, _ := a.getWails(); w != nil {
		w.Quit()
	}
}

// QuitAndStopStack stops managed local services and shuts down dev0d before exiting the GUI.
func (a *App) QuitAndStopStack() {
	a.stopStackOnQuit.Store(true)
	a.quitting.Store(true)
	if w, _ := a.getWails(); w != nil {
		w.Quit()
	}
}

// QuitApp signals full shutdown (stopping the local stack and dev0d) and exits the Wails v3 application.
func (a *App) QuitApp() {
	a.QuitAndStopStack()
}

// ReadKnownHosts returns trusted SSH fingerprints for inspection in Settings.
func (a *App) ReadKnownHosts() string {
	if a.host != nil {
		if m, ok := a.host.Get("ssh"); ok {
			if sm, ok := m.(*SSHModule); ok {
				if out, err := sm.ReadKnownHosts(); err == nil {
					return out
				}
				return ""
			}
		}
	}
	a.knownHostsFallback.RLock()
	defer a.knownHostsFallback.RUnlock()
	data, err := fsutil.ReadFileCapped(filepath.Join(a.paths.BaseDir, "known_hosts"), 2<<20)
	if err != nil {
		return ""
	}
	return string(data)
}

// RemoveKnownHost removes a single exact entry line from known_hosts so rotated host keys can be re-verified.
func (a *App) RemoveKnownHost(targetLine string) (string, error) {
	if a.host != nil {
		if m, ok := a.host.Get("ssh"); ok {
			if sm, ok := m.(*SSHModule); ok {
				out, err := sm.RemoveKnownHost(targetLine)
				if err == nil {
					a.logBuf.Append("ssh", "info", "removed trusted SSH host key entry")
					return out, nil
				}
				if !strings.Contains(err.Error(), moduleDisabledError("ssh").Error()) {
					return out, err
				}
			}
		}
	}
	want := strings.TrimSpace(targetLine)
	if want == "" {
		return "", fmt.Errorf("known_hosts entry required")
	}
	a.knownHostsFallback.Lock()
	defer a.knownHostsFallback.Unlock()
	path := filepath.Join(a.paths.BaseDir, "known_hosts")
	data, err := fsutil.ReadFileCapped(path, 2<<20)
	if err != nil {
		return "", err
	}
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	kept := make([]string, 0, len(lines))
	removed := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if !removed && trimmed == want {
			removed = true
			continue
		}
		kept = append(kept, line)
	}
	if !removed {
		return string(data), fmt.Errorf("entry not found in known_hosts")
	}
	out := ""
	if len(kept) > 0 {
		out = strings.Join(kept, "\n") + "\n"
	}
	if err := fsutil.WriteAtomicTemp(filepath.Dir(path), "known_hosts-*.tmp", path, []byte(out), 0o600); err != nil {
		return "", err
	}
	a.logBuf.Append("ssh", "info", "removed trusted SSH host key entry")
	return out, nil
}

// ListModules returns all registered backend module manifests in display order.
func (a *App) ListModules() []ModuleManifest { return a.host.Manifests() }

// Bootstrap returns initial settings, manifests, module payloads, logs, and persisted UI state.
func (a *App) Bootstrap() BootstrapPayload {
	cfg := a.getConfig()
	lastView, ok, _ := a.db.GetKV("last_view")
	if !ok || strings.TrimSpace(lastView) == "" {
		lastView = "services"
	}
	modData := a.host.BootstrapEnabled(a.stopCtx)

	svcs := []services.ServiceStatus{}
	watchers := []services.WatcherStatus{}
	mailpitUnread := 0
	if raw, ok := modData["services"].(map[string]any); ok {
		if v, ok := raw["services"].([]services.ServiceStatus); ok {
			svcs = v
		}
		if v, ok := raw["watchers"].([]services.WatcherStatus); ok {
			watchers = v
		}
		if v, ok := raw["mailpitUnread"].(int); ok {
			mailpitUnread = v
		}
	}
	sitesList := []vhosts.Site{}
	tunnels := []share.TunnelInfo{}
	if raw, ok := modData["sites"].(map[string]any); ok {
		if v, ok := raw["sites"].([]vhosts.Site); ok {
			sitesList = v
		}
		if v, ok := raw["shareTunnels"].([]share.TunnelInfo); ok {
			tunnels = v
		}
	}

	return BootstrapPayload{
		Version:       AppVersion,
		Platform:      runtime.GOOS + "/" + runtime.GOARCH,
		GoVer:         runtime.Version(),
		Paths:         a.paths,
		Config:        cfg,
		Modules:       a.host.Manifests(),
		ModuleData:    modData,
		Services:      svcs,
		Sites:         sitesList,
		Watchers:      watchers,
		ShareTunnels:  tunnels,
		MailpitUnread: mailpitUnread,
		LastView:      lastView,
		Logs:          a.logBuf.Query("all", "all", "", 150),
	}
}

// GetConfig returns a deep copy of the active configuration.
func (a *App) GetConfig() config.Config { return a.getConfig() }

// SaveConfig validates, persists, reconciles enabled modules, and notifies active modules.
func (a *App) SaveConfig(next config.Config) (config.Config, error) {
	prev := a.getConfig()
	if next.MCPEnabled != prev.MCPEnabled && next.MCP.Enabled == prev.MCP.Enabled {
		next.MCP.Enabled = next.MCPEnabled
	} else if next.MCP.Enabled != prev.MCP.Enabled && next.MCPEnabled == prev.MCPEnabled {
		next.MCPEnabled = next.MCP.Enabled
	}
	if err := config.Validate(next); err != nil {
		return config.Config{}, err
	}
	normalized := config.Normalize(next, a.paths)
	if err := validateSafeDir("backup directory", normalized.BackupDir); err != nil {
		return config.Config{}, err
	}
	if err := validateSafeDir("runtime directory", normalized.RuntimeDir); err != nil {
		return config.Config{}, err
	}
	if _, err := config.ValidateLoopbackBindAddress(normalized.BindAddress); err != nil {
		return config.Config{}, err
	}
	if err := config.Save(a.paths, normalized); err != nil {
		return config.Config{}, err
	}
	if normalized.LaunchAtStartup != prev.LaunchAtStartup {
		if err := a.setLaunchAtStartup(normalized.LaunchAtStartup); err != nil {
			a.logBuf.Append("config", "warn", fmt.Sprintf("startup entry update failed: %v", err))
		}
	}
	a.setConfig(normalized)
	if w, _ := a.getWails(); w != nil {
		a.syncKeyBindings(w, prev, normalized)
		a.syncGlobalHotkey(w, prev.GlobalHotkey, normalized.GlobalHotkey)
	}
	if normalized.AutoCheckUpdates != prev.AutoCheckUpdates {
		a.logBuf.Append("updater", "info", "auto-check updates preference saved (applies on next restart)")
	}
	if err := a.host.ReconcileConfig(normalized); err != nil {
		a.logBuf.Append("config", "warn", fmt.Sprintf("module reconcile warning: %v", err))
	}
	a.host.NotifyConfigChanged(prev, normalized)
	a.BroadcastConfigChanged(normalized)
	a.logBuf.Append("config", "ok", "saved config.json")
	return normalized.Clone(), nil
}

func (a *App) setLaunchAtStartup(enabled bool) error {
	w, _ := a.getWails()
	if w == nil || w.Autostart == nil {
		return fmt.Errorf("autostart manager unavailable")
	}
	if enabled {
		return w.Autostart.EnableWithOptions(application.AutostartOptions{
			Identifier: "dev0",
		})
	}
	return w.Autostart.Disable()
}

// GetAutostartStatus reports whether dev0 is currently registered to launch at login via the OS.
func (a *App) GetAutostartStatus() (bool, error) {
	w, _ := a.getWails()
	if w == nil || w.Autostart == nil {
		return false, nil
	}
	return w.Autostart.IsEnabled()
}

// SaveFileWithDialog prompts with the native OS Save dialog and writes content strictly to the chosen path.
func (a *App) SaveFileWithDialog(title, defaultFilename, filterName, pattern, content string) (string, error) {
	w, win := a.getWails()
	if w == nil {
		return "", fmt.Errorf("desktop runtime unavailable")
	}
	if strings.TrimSpace(title) == "" {
		title = "Save file"
	}
	dlg := w.Dialog.SaveFile().SetMessage(title)
	if strings.TrimSpace(defaultFilename) != "" {
		dlg.SetFilename(strings.TrimSpace(defaultFilename))
	}
	if strings.TrimSpace(pattern) != "" {
		dlg.AddFilter(filterName, pattern)
	}
	if win != nil {
		dlg.AttachToWindow(win)
	}
	chosen, err := dlg.PromptForSingleSelection()
	if err != nil || strings.TrimSpace(chosen) == "" {
		return "", err
	}
	clean := filepath.Clean(chosen)
	if err := fsutil.WriteAtomicTemp(filepath.Dir(clean), "dev0-save-*.tmp", clean, []byte(content), 0o600); err != nil {
		return "", err
	}
	return clean, nil
}

// SaveLastView persists the last active rail view identifier.
func (a *App) SaveLastView(view string) error {
	clean := strings.TrimSpace(strings.ToLower(view))
	if clean == "" {
		return nil
	}
	return a.db.SetKV("last_view", clean)
}

func probeSecretsHealth(s store.SecretStore) string {
	if s == nil {
		return "Keyring unavailable: secret store not initialized"
	}
	if _, err := s.Get("dev0_health_probe"); err != nil && !store.IsSecretNotFound(err) {
		return fmt.Sprintf("Keyring error: %v", err)
	}
	if runtime.GOOS == "windows" {
		return "Windows Credential Manager ready"
	}
	return "OS keyring ready"
}

// GetSecretsHealth probes the active OS keyring and reports its status.
func (a *App) GetSecretsHealth() string {
	return probeSecretsHealth(a.secrets)
}

// OpenPath opens one of the well-known dev0 data directories in Windows Explorer.
func (a *App) OpenPath(target string) error {
	allowed := map[string]string{
		"base":     a.paths.BaseDir,
		"services": a.paths.ServicesDir,
		"logs":     a.paths.LogsDir,
		"backups":  a.paths.BackupsDir,
		"runtimes": a.paths.RuntimesDir,
		"certs":    a.paths.CertsDir,
	}
	dir, ok := allowed[target]
	if !ok {
		return fmt.Errorf("unknown directory key %q", target)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if runtime.GOOS == "windows" {
		cmd := exec.Command("explorer.exe", filepath.Clean(dir))
		if err := cmd.Start(); err != nil {
			return err
		}
		return cmd.Process.Release()
	}
	return nil
}

// OpenAbsoluteDir opens any configured folder path (e.g., a project root) in Windows Explorer.
func (a *App) OpenAbsoluteDir(dir string) error {
	clean, err := validateDirInRoots(dir, a.allowedDirRoots(a.getConfig()))
	if err != nil {
		return err
	}
	if runtime.GOOS == "windows" {
		cmd := exec.Command("explorer.exe", clean)
		if err := cmd.Start(); err != nil {
			return err
		}
		return cmd.Process.Release()
	}
	return nil
}

// PickDirectory opens the native Windows folder chooser dialog and returns "" if cancelled.
func (a *App) PickDirectory(title, defaultDir string) (string, error) {
	w, win := a.getWails()
	if w == nil {
		return "", fmt.Errorf("desktop runtime unavailable")
	}
	if strings.TrimSpace(title) == "" {
		title = "Select folder"
	}
	dlg := w.Dialog.OpenFile().
		SetTitle(title).
		CanChooseDirectories(true).
		CanChooseFiles(false)
	if dir := strings.TrimSpace(defaultDir); dir != "" {
		dlg.SetDirectory(dir)
	}
	if win != nil {
		dlg.AttachToWindow(win)
	}
	return dlg.PromptForSingleSelection()
}

// PickFile opens the native Windows file chooser dialog (for SSH keys, SQLite DBs, etc.).
func (a *App) PickFile(title, filterName, pattern string) (string, error) {
	w, win := a.getWails()
	if w == nil {
		return "", fmt.Errorf("desktop runtime unavailable")
	}
	if strings.TrimSpace(title) == "" {
		title = "Select file"
	}
	dlg := w.Dialog.OpenFile().
		SetTitle(title).
		CanChooseFiles(true).
		CanChooseDirectories(false)
	if strings.TrimSpace(pattern) != "" {
		dlg.AddFilter(filterName, pattern)
	}
	if win != nil {
		dlg.AttachToWindow(win)
	}
	return dlg.PromptForSingleSelection()
}

// OpenURL opens a validated http/https local .test or external URL in the user's default browser.
func (a *App) OpenURL(rawURL string) {
	w, _ := a.getWails()
	if w == nil || strings.TrimSpace(rawURL) == "" {
		return
	}
	safeURL, err := validateHTTPURL(rawURL)
	if err != nil {
		a.logBuf.Append("app", "warn", fmt.Sprintf("blocked unsafe URL launch: %v", err))
		return
	}
	_ = w.Browser.OpenURL(safeURL)
}
