package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/fsutil"
	"github.com/dev0hq/dev0/internal/logs"
	"github.com/dev0hq/dev0/internal/phpmgr"
	"github.com/dev0hq/dev0/internal/services"
	"github.com/dev0hq/dev0/internal/share"
	"github.com/dev0hq/dev0/internal/store"
	"github.com/dev0hq/dev0/internal/vhosts"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"
)

var AppVersion = "2.0.0"

// BootstrapPayload is returned once on app boot to hydrate the Svelte shell.
type BootstrapPayload struct {
	Version       string                   `json:"version"`
	Platform      string                   `json:"platform"`
	GoVer         string                   `json:"goVersion"`
	Paths         config.Paths             `json:"paths"`
	Config        config.Config            `json:"config"`
	Modules       []ModuleManifest         `json:"modules"`
	ModuleData    map[string]any           `json:"moduleData"`
	Services      []services.ServiceStatus `json:"services"`
	Sites         []vhosts.Site            `json:"sites"`
	Watchers      []services.WatcherStatus `json:"watchers"`
	ShareTunnels  []share.TunnelInfo       `json:"shareTunnels"`
	MailpitUnread int                      `json:"mailpitUnread"`
	LastView      string                   `json:"lastView"`
	Logs          []logs.Entry             `json:"logs"`
}

// App is the slim Wails v3 shell facade owning config, lifecycle, window controls, and ModuleHost.
type App struct {
	wailsApp            *application.App
	mainWin             *application.WebviewWindow
	popoverWin          *application.WebviewWindow
	popoverCreating     atomic.Bool
	sysTray             *application.SystemTray
	trayMenu            *application.Menu
	trayMu              sync.Mutex
	trayIconState       string
	trayDirtyCh         chan struct{}
	trayFullDirty       atomic.Bool
	trayWorkerOnce      sync.Once
	trayCacheMu         sync.Mutex
	traySlowLoaded      bool
	trayCachedSites     []vhosts.Site
	trayCachedPHP       []phpmgr.PHPVersion
	traySitesAt         time.Time
	trayPHPAt           time.Time
	trayLastRefreshAt   time.Time
	notifier            *notifications.NotificationService
	iconBytes           []byte
	activeGlobalHotkey  string
	ctxMu               sync.RWMutex
	paths               config.Paths
	cfgMu               sync.RWMutex
	cfg                 config.Config
	db                  *store.DB
	secrets             store.SecretStore
	logBuf              *logs.RingBuffer
	host                *ModuleHost
	shellAPI            *ShellAPI
	runtimeAPI          *RuntimeAPI
	knownHostsFallback  sync.RWMutex
	updaterMu           sync.RWMutex
	latestUpdateVersion string
	latestUpdateNotes   string
	stopCtx             context.Context
	stopCancel          context.CancelFunc
	stopOnce            sync.Once
	quitting            atomic.Bool
}

// SetIconBytes stores embedded application icon bytes used for the Wails v3 native system tray.
func (a *App) SetIconBytes(icon []byte) {
	a.ctxMu.Lock()
	a.iconBytes = icon
	a.ctxMu.Unlock()
}

// AttachNotifier registers the Wails v3 native notifications service for Toast alerts.
func (a *App) AttachNotifier(svc *notifications.NotificationService) {
	a.initNotifications(svc)
}

// AttachWails connects the created Wails v3 App and primary WebviewWindow to the shell facade.
func (a *App) AttachWails(w *application.App, win *application.WebviewWindow) {
	a.ctxMu.Lock()
	a.wailsApp = w
	a.mainWin = win
	a.ctxMu.Unlock()
}

func (a *App) getWails() (*application.App, *application.WebviewWindow) {
	a.ctxMu.RLock()
	defer a.ctxMu.RUnlock()
	return a.wailsApp, a.mainWin
}

func (a *App) getCtx() context.Context {
	return a.stopCtx
}

func (a *App) getConfig() config.Config {
	a.cfgMu.RLock()
	defer a.cfgMu.RUnlock()
	return a.cfg.Clone()
}

func (a *App) setConfig(cfg config.Config) {
	a.cfgMu.Lock()
	a.cfg = cfg.Clone()
	a.cfgMu.Unlock()
}

func (a *App) log(source, level, message string) {
	a.logBuf.Append(source, level, message)
}

// LogSystem appends a Wails framework warning/error to the unified dev0 ring buffer.
func (a *App) LogSystem(level, message string) {
	if a.logBuf != nil {
		a.logBuf.Append("wails", level, message)
	}
}

func (a *App) emitEvent(event string, data ...any) {
	if w, _ := a.getWails(); w != nil {
		w.Event.Emit(event, data...)
	}
}

func (a *App) resolveConn(id string) (store.DBConnection, string, error) {
	c, ok, err := a.db.GetDBConnection(id)
	if err != nil {
		return store.DBConnection{}, "", err
	}
	if !ok {
		return store.DBConnection{}, "", fmt.Errorf("connection %q not found", id)
	}
	pw := ""
	if c.SecretRef != "" {
		pw, err = a.secrets.Get(c.SecretRef)
		if err != nil {
			return store.DBConnection{}, "", fmt.Errorf("read password for %q from Credential Manager: %w", c.Label, err)
		}
	}
	return c, pw, nil
}

func (a *App) buildDeps() Deps {
	svcMod := func() *ServicesModule {
		if m, ok := a.host.Get("services"); ok {
			if sm, ok := m.(*ServicesModule); ok {
				return sm
			}
		}
		return nil
	}
	sitesMod := func() *SitesModule {
		if m, ok := a.host.Get("sites"); ok {
			if sm, ok := m.(*SitesModule); ok {
				return sm
			}
		}
		return nil
	}
	sshMod := func() *SSHModule {
		if m, ok := a.host.Get("ssh"); ok {
			if sm, ok := m.(*SSHModule); ok {
				return sm
			}
		}
		return nil
	}
	dbMod := func() *DBModule {
		if m, ok := a.host.Get("database"); ok {
			if dm, ok := m.(*DBModule); ok {
				return dm
			}
		}
		return nil
	}
	return Deps{
		Ctx:                   a.getCtx,
		StopCtx:               a.stopCtx,
		Paths:                 a.paths,
		Config:                a.getConfig,
		SaveConfig:            a.SaveConfig,
		DB:                    a.db,
		Secrets:               a.secrets,
		Log:                   a.log,
		EventsEmit:            a.emitEvent,
		Notify:                a.Notify,
		OnServiceStateChanged: a.UpdateTrayStatus,
		ResolveConn:           a.resolveConn,
		DialSSH: func(ctx context.Context, hostID, network, addr string) (net.Conn, error) {
			if sm := sshMod(); sm != nil {
				return sm.Dial(ctx, hostID, network, addr)
			}
			return nil, moduleDisabledError("ssh")
		},
		ListSites: func() []vhosts.Site {
			if sm := sitesMod(); sm != nil {
				return sm.ListSites()
			}
			return []vhosts.Site{}
		},
		ListPHPVersions: a.runtimeAPI.ListPHPVersions,
		ListServiceStatuses: func() []services.ServiceStatus {
			if sm := svcMod(); sm != nil {
				return sm.ListStatuses()
			}
			return []services.ServiceStatus{}
		},
		RuntimeBinDirs: a.runtimeAPI.collectRuntimeBinDirs,
		RuntimeBinPaths: func() []string {
			if sm := svcMod(); sm != nil {
				return sm.BinaryPaths()
			}
			return nil
		},
		SetServiceBinary: func(id, binPath string) error {
			if sm := svcMod(); sm != nil {
				return sm.SetBinaryOverride(id, binPath)
			}
			return moduleDisabledError("services")
		},
		SetServicePort: func(id string, port int) error {
			if sm := svcMod(); sm != nil {
				return sm.SetPortOverride(id, port)
			}
			return moduleDisabledError("services")
		},
		ReloadManifests: func() error {
			if sm := svcMod(); sm != nil {
				return sm.ReloadManifests()
			}
			return moduleDisabledError("services")
		},
		ScanRuntimes: func() {
			if sm := svcMod(); sm != nil {
				sm.Scan()
			}
		},
		CreateDatabase: func(conn store.DBConnection, password, dbName string) error {
			if dm := dbMod(); dm != nil {
				return dm.CreateDatabase(conn, password, dbName)
			}
			return moduleDisabledError("database")
		},
		SaveDBConnection: func(conn store.DBConnection, password string) (store.DBConnection, error) {
			if dm := dbMod(); dm != nil {
				return dm.api.SaveDBConnection(conn, password)
			}
			return store.DBConnection{}, moduleDisabledError("database")
		},
		SwitchActivePHP: a.runtimeAPI.switchActivePHP,
	}
}

func newAppWithDeps(paths config.Paths, cfg config.Config, metaDB *store.DB, secrets store.SecretStore, modules []Module) (*App, error) {
	logBuf := logs.NewRingBuffer(2000)
	stopCtx, stopCancel := context.WithCancel(context.Background())
	a := &App{
		paths:       paths,
		cfg:         cfg.Clone(),
		db:          metaDB,
		secrets:     secrets,
		logBuf:      logBuf,
		stopCtx:     stopCtx,
		stopCancel:  stopCancel,
		trayDirtyCh: make(chan struct{}, 1),
	}
	a.host = NewModuleHost(Deps{})
	a.shellAPI = &ShellAPI{a: a}
	a.runtimeAPI = &RuntimeAPI{deps: func() Deps { return a.host.deps }}
	a.host.SetDeps(a.buildDeps())

	if modules == nil {
		modules = builtinModules(logBuf)
	}
	for _, m := range modules {
		if err := a.host.Register(m); err != nil {
			stopCancel()
			return nil, err
		}
	}
	if err := a.host.InitEnabledConfig(cfg); err != nil {
		stopCancel()
		return nil, err
	}
	return a, nil
}

// New constructs the App shell and initializes only enabled Go modules.
func New() (*App, error) {
	paths, err := config.ResolvePaths("")
	if err != nil {
		return nil, err
	}
	cfg, err := config.Load(paths)
	if err != nil {
		return nil, err
	}
	metaDB, err := store.Open(paths.Database)
	if err != nil {
		return nil, err
	}
	secrets := store.NewKeyringStore("dev0")
	a, err := newAppWithDeps(paths, cfg, metaDB, secrets, nil)
	if err != nil {
		_ = metaDB.Close()
		return nil, err
	}
	a.logBuf.Append("app", "ok", fmt.Sprintf("initialized dev0 %s (%s/%s)", AppVersion, runtime.GOOS, runtime.GOARCH))
	return a, nil
}

// Services returns the slim shell RPC API, core runtime tools, and every registered module Wails v3 service.
func (a *App) Services() []application.Service {
	out := []application.Service{
		application.NewService(a.shellAPI),
		application.NewService(a.runtimeAPI),
	}
	return append(out, a.host.Services()...)
}

// StartMinimized reports whether the initial window should be created hidden.
func (a *App) StartMinimized() bool { return a.getConfig().StartMinimized }

// CLICommands returns all `--cli` subcommands contributed by registered modules and top-level helpers.
func (a *App) CLICommands() []CLICommand {
	return append(a.host.CLICommands(), a.coreCLICommands()...)
}

// RunCLI executes the named CLI subcommand if registered by core or a module.
func (a *App) RunCLI(name string, args []string) (any, bool, error) {
	if res, ok, err := a.runCoreCLI(name, args); ok {
		return res, true, err
	}
	return a.host.RunCLI(name, args)
}

// IsMCPEnabled reports whether the opt-in local MCP bridge is enabled in config.json.
func (a *App) IsMCPEnabled() bool {
	return a.getConfig().MCPEnabled
}

// PrepareTray creates the native system tray before wailsApp.Run() so Wails v3 sees custom
// icon bytes (light + dark) and menu before SystemTray.Run(). The tray popover WebView2 window
// is created lazily on first left-click to keep startup fast and memory low.
func (a *App) PrepareTray() {
	w, win := a.getWails()
	if w == nil {
		return
	}
	a.startNativeTray(w, win, nil)
}

// Startup fits window inside the primary display, configures hotkeys/updater, and starts enabled modules.
func (a *App) Startup() {
	w, win := a.getWails()
	if w != nil && win != nil {
		width, height := a.fitWindowBounds(w, 1220, 740, 860, 520)
		if scr := w.Screen.GetPrimary(); scr != nil && scr.Size.Width > 0 && scr.Size.Height > 0 {
			prefW := int(float64(scr.Size.Width) * 0.80)
			prefH := int(float64(scr.Size.Height) * 0.78)
			width, height = a.fitWindowBounds(w, min(prefW, 1220), min(prefH, 740), 860, 520)
		}
		restoredMax := false
		if a.db != nil {
			if raw, ok, _ := a.db.GetKV("window_bounds"); ok {
				var wb struct {
					Width     int  `json:"width"`
					Height    int  `json:"height"`
					Maximized bool `json:"maximized"`
				}
				if json.Unmarshal([]byte(raw), &wb) == nil && wb.Width >= 860 && wb.Height >= 520 {
					width, height = a.fitWindowBounds(w, wb.Width, wb.Height, 860, 520)
					restoredMax = wb.Maximized
				}
			}
		}
		win.SetSize(width, height)
		win.Center()
		if restoredMax {
			win.Maximise()
		}
		a.attachFileDropHandler(win)
	}

	cfg := a.getConfig()
	if w != nil {
		a.registerContextMenus(w)
		a.syncKeyBindings(w, config.Config{}, cfg)
		a.syncGlobalHotkey(w, "", cfg.GlobalHotkey)
		a.ctxMu.RLock()
		hasTray := a.sysTray != nil
		a.ctxMu.RUnlock()
		if !hasTray {
			a.startNativeTray(w, win, nil)
		}
		a.initUpdater(w)
	}

	a.host.StartEnabled(a.stopCtx)
	if cfg.StartMinimized && win != nil {
		win.Hide()
	}
	a.UpdateTrayStatus()
}

func (a *App) persistWindowBounds() {
	_, win := a.getWails()
	if win == nil || a.db == nil {
		return
	}
	w, h := win.Size()
	if w < 860 || h < 520 {
		return
	}
	raw, err := json.Marshal(map[string]any{
		"width":     w,
		"height":    h,
		"maximized": win.IsMaximised(),
	})
	if err == nil {
		_ = a.db.SetKV("window_bounds", string(raw))
	}
}

// BeforeClose hides the window to the system tray when MinimizeToTray is enabled.
func (a *App) BeforeClose() bool {
	a.persistWindowBounds()
	if a.quitting.Load() || !a.getConfig().MinimizeToTray {
		return false
	}
	if _, win := a.getWails(); win != nil {
		win.Hide()
	}
	return true
}

// Shutdown cleanly stops global hotkeys, tray, active modules in reverse order, and SQLite.
func (a *App) Shutdown() {
	a.persistWindowBounds()
	a.stopOnce.Do(func() {
		if a.stopCancel != nil {
			a.stopCancel()
		}
	})
	// Match tray.go lock order (trayMu -> ctxMu) so in-flight tray updates finish before Destroy.
	a.trayMu.Lock()
	a.ctxMu.Lock()
	t := a.sysTray
	a.sysTray = nil
	a.trayMenu = nil
	w := a.wailsApp
	a.ctxMu.Unlock()
	if t != nil {
		t.Destroy()
	}
	a.trayMu.Unlock()
	if w != nil && w.GlobalShortcut != nil {
		_ = w.GlobalShortcut.UnregisterAll()
	}
	if w != nil && w.Updater != nil {
		w.Updater.StopPeriodicCheck()
	}
	if a.host != nil {
		a.host.CloseAll()
	}
	if a.db != nil {
		_ = a.db.Close()
	}
}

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

// QuitApp signals shutdown and exits the Wails v3 application.
func (a *App) QuitApp() {
	a.quitting.Store(true)
	if w, _ := a.getWails(); w != nil {
		w.Quit()
	}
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
	if err := config.Validate(next); err != nil {
		return config.Config{}, err
	}
	prev := a.getConfig()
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
