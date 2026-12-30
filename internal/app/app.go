package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/logs"
	"github.com/dev0hq/dev0/internal/phpmgr"
	"github.com/dev0hq/dev0/internal/proxy"
	"github.com/dev0hq/dev0/internal/services"
	"github.com/dev0hq/dev0/internal/share"
	"github.com/dev0hq/dev0/internal/store"
	"github.com/dev0hq/dev0/internal/vhosts"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"
)

var AppVersion = "12.0.0"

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
	winHub              *daemon.WindowSyncHub
	knownHostsFallback  sync.RWMutex
	updaterMu           sync.RWMutex
	latestUpdateVersion string
	latestUpdateNotes   string
	stopCtx             context.Context
	stopCancel          context.CancelFunc
	stopOnce            sync.Once
	quitting            atomic.Bool
	stopStackOnQuit     atomic.Bool
	inProcess           bool
}

// AppOptions controls process runtime behavior at startup.
type AppOptions struct {
	// InProcess bypasses dev0d completely and supervises all services in-process as an emergency fallback.
	InProcess bool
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
		OnMCPToolsChanged: func() {
			a.NotifyMCPToolsListChanged()
		},
		OnMCPResourceUpdated: func(uri string) {
			a.NotifyMCPResourcesUpdated(uri)
		},
		ResolveConn: a.resolveConn,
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
		InProcess:       a.inProcess,
	}
}

func newAppWithDeps(paths config.Paths, cfg config.Config, metaDB *store.DB, secrets store.SecretStore, modules []Module) (*App, error) {
	return newAppWithDepsOptions(paths, cfg, metaDB, secrets, modules, AppOptions{})
}

func newAppWithDepsOptions(paths config.Paths, cfg config.Config, metaDB *store.DB, secrets store.SecretStore, modules []Module, opts AppOptions) (*App, error) {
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
		inProcess:   opts.InProcess,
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
	if sm, ok := a.host.Get("sites"); ok {
		if sitesMod, ok := sm.(*SitesModule); ok {
			sitesMod.SetProxyTap(func(ev proxy.TapEvent) {
				if !a.getConfig().Proxy.TrafficCapture {
					return
				}
				if hm, ok := a.host.Get("http"); ok {
					if httpMod, ok := hm.(*HTTPModule); ok {
						httpMod.RecordProxyTap(ev)
					}
				}
			})
		}
	}
	return a, nil
}

// New constructs the App shell and initializes only enabled Go modules.
func New() (*App, error) {
	return NewWithOptions(AppOptions{})
}

// NewWithOptions constructs the App shell with explicit runtime options such as --in-process fallback.
func NewWithOptions(opts AppOptions) (*App, error) {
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
	metaDB.SetSecretStore(secrets)
	a, err := newAppWithDepsOptions(paths, cfg, metaDB, secrets, nil, opts)
	if err != nil {
		_ = metaDB.Close()
		return nil, err
	}
	modeNote := ""
	if opts.InProcess {
		modeNote = " [in-process fallback]"
	}
	a.logBuf.Append("app", "ok", fmt.Sprintf("initialized dev0 %s (%s/%s)%s", AppVersion, runtime.GOOS, runtime.GOARCH, modeNote))
	return a, nil
}

// IsInProcessMode reports whether dev0 was launched with --in-process to bypass dev0d.
func (a *App) IsInProcessMode() bool {
	return a != nil && a.inProcess
}

// IsDaemonModeActive reports whether dev0d runtime ownership is active (enabled and not bypassed by --in-process).
func (a *App) IsDaemonModeActive() bool {
	if a == nil || a.inProcess {
		return false
	}
	return a.getConfig().Daemon.Enabled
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
	cfg := a.getConfig()
	return cfg.MCP.Enabled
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
	if exe, err := os.Executable(); err == nil {
		if removed, cleanErr := CleanupOrphanedBackupExecutables(filepath.Dir(exe)); cleanErr != nil {
			if a.logBuf != nil {
				a.log("updater", "warn", fmt.Sprintf("cleanup orphaned backup executables: %v", cleanErr))
			}
		} else if removed > 0 && a.logBuf != nil {
			a.log("updater", "info", fmt.Sprintf("removed %d orphaned backup executable(s)", removed))
		}
	}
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
	if a.stopStackOnQuit.Load() && a.IsDaemonModeActive() {
		stopCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = StopDaemonProcess(stopCtx, "")
		cancel()
	}
	if a.host != nil {
		a.host.CloseAll()
	}
	if a.db != nil {
		_ = a.db.Close()
	}
}
