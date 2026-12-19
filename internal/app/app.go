package app

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/fsutil"
	"github.com/dev0hq/dev0/internal/logs"
	"github.com/dev0hq/dev0/internal/services"
	"github.com/dev0hq/dev0/internal/share"
	"github.com/dev0hq/dev0/internal/store"
	"github.com/dev0hq/dev0/internal/tray"
	"github.com/dev0hq/dev0/internal/vhosts"

	wruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

const AppVersion = "1.0.0"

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

// App is the slim Wails shell facade owning config, lifecycle, window controls, and ModuleHost.
type App struct {
	ctx        context.Context
	ctxMu      sync.RWMutex
	paths      config.Paths
	cfgMu      sync.RWMutex
	cfg        config.Config
	db         *store.DB
	secrets    store.SecretStore
	logBuf     *logs.RingBuffer
	host       *ModuleHost
	runtimeAPI *RuntimeAPI
	stopCtx    context.Context
	stopCancel context.CancelFunc
	stopOnce   sync.Once
	tray       *tray.Tray
	quitting   atomic.Bool
}

func (a *App) getCtx() context.Context {
	a.ctxMu.RLock()
	defer a.ctxMu.RUnlock()
	return a.ctx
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

func (a *App) emitEvent(event string, data ...any) {
	if ctx := a.getCtx(); ctx != nil {
		wruntime.EventsEmit(ctx, event, data...)
	}
}

func (a *App) resolveConn(id string) (store.DBConnection, string, error) {
	list, err := a.db.ListDBConnections()
	if err != nil {
		return store.DBConnection{}, "", err
	}
	for _, c := range list {
		if c.ID == id {
			pw := ""
			if c.SecretRef != "" {
				pw, _ = a.secrets.Get(c.SecretRef)
			}
			return c, pw, nil
		}
	}
	return store.DBConnection{}, "", fmt.Errorf("connection %q not found", id)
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
		Ctx:         a.getCtx,
		StopCtx:     a.stopCtx,
		Paths:       a.paths,
		Config:      a.getConfig,
		SaveConfig:  a.SaveConfig,
		DB:          a.db,
		Secrets:     a.secrets,
		Log:         a.log,
		EventsEmit:  a.emitEvent,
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
	}
}

func newAppWithDeps(paths config.Paths, cfg config.Config, metaDB *store.DB, secrets store.SecretStore, modules []Module) (*App, error) {
	logBuf := logs.NewRingBuffer(2000)
	stopCtx, stopCancel := context.WithCancel(context.Background())
	a := &App{
		paths:      paths,
		cfg:        cfg.Clone(),
		db:         metaDB,
		secrets:    secrets,
		logBuf:     logBuf,
		stopCtx:    stopCtx,
		stopCancel: stopCancel,
	}
	a.host = NewModuleHost(Deps{})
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
	if err := a.host.InitEnabled(cfg.EnabledModules); err != nil {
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

// Bindings returns the shell facade, core runtime tools, and every registered module RPC struct.
func (a *App) Bindings() []any {
	out := []any{a, a.runtimeAPI}
	return append(out, a.host.Bindings()...)
}

// CLICommands returns all `--cli` subcommands contributed by registered modules.
func (a *App) CLICommands() []CLICommand { return a.host.CLICommands() }

// RunCLI executes the named CLI subcommand if registered by a module.
func (a *App) RunCLI(name string, args []string) (any, bool, error) {
	return a.host.RunCLI(name, args)
}

// Startup stores Wails runtime context, fits window inside the display, starts the tray, and starts enabled modules.
func (a *App) Startup(ctx context.Context) {
	a.ctxMu.Lock()
	a.ctx = ctx
	a.ctxMu.Unlock()

	if screens, err := wruntime.ScreenGetAll(ctx); err == nil && len(screens) > 0 {
		scr := screens[0]
		for _, s := range screens {
			if s.IsPrimary {
				scr = s
				break
			}
		}
		if scr.Size.Width > 0 && scr.Size.Height > 0 {
			w := int(float64(scr.Size.Width) * 0.80)
			h := int(float64(scr.Size.Height) * 0.78)
			if w > 1220 {
				w = 1220
			}
			if h > 740 {
				h = 740
			}
			if w < 860 {
				w = 860
			}
			if h < 520 {
				h = 520
			}
			wruntime.WindowSetSize(ctx, w, h)
		}
	}
	wruntime.WindowCenter(ctx)

	a.tray = tray.Start("dev0 — Local Stack, SSH & DB", tray.Callbacks{
		OnShow: func() {
			if c := a.getCtx(); c != nil {
				wruntime.WindowShow(c)
				wruntime.WindowUnminimise(c)
			}
		},
		OnStartAll: func() {
			if m, ok := a.host.Get("services"); ok {
				if sm, ok := m.(*ServicesModule); ok {
					sm.StartAll()
				}
			}
		},
		OnStopAll: func() {
			if m, ok := a.host.Get("services"); ok {
				if sm, ok := m.(*ServicesModule); ok {
					sm.StopAll()
				}
			}
		},
		OnOpenDir: func() { _ = a.OpenPath("base") },
		OnExit:    func() { a.QuitApp() },
	})

	a.host.StartEnabled(a.stopCtx)
	if a.getConfig().StartMinimized {
		wruntime.WindowHide(ctx)
	}
}

// BeforeClose hides the window to the system tray when MinimizeToTray is enabled.
func (a *App) BeforeClose(ctx context.Context) bool {
	if a.quitting.Load() || !a.getConfig().MinimizeToTray {
		return false
	}
	wruntime.WindowHide(ctx)
	return true
}

// Shutdown cleanly stops tray, active modules in reverse order, and SQLite.
func (a *App) Shutdown(_ context.Context) {
	a.stopOnce.Do(func() {
		if a.stopCancel != nil {
			a.stopCancel()
		}
	})
	if a.tray != nil {
		a.tray.Stop()
	}
	if a.host != nil {
		a.host.CloseAll()
	}
	if a.db != nil {
		_ = a.db.Close()
	}
}

// WindowMinimize minimizes the main window.
func (a *App) WindowMinimize() { wruntime.WindowMinimise(a.getCtx()) }

// WindowToggleMaximize toggles maximized state of the main window.
func (a *App) WindowToggleMaximize() { wruntime.WindowToggleMaximise(a.getCtx()) }

// WindowHideToTray hides the main window to the system tray.
func (a *App) WindowHideToTray() { wruntime.WindowHide(a.getCtx()) }

// WindowClose hides to tray when MinimizeToTray is enabled, otherwise quits.
func (a *App) WindowClose() {
	if a.getConfig().MinimizeToTray {
		wruntime.WindowHide(a.getCtx())
		return
	}
	a.QuitApp()
}

// QuitApp signals shutdown and exits the Wails runtime.
func (a *App) QuitApp() {
	a.quitting.Store(true)
	wruntime.Quit(a.getCtx())
}

// ReadKnownHosts returns trusted SSH fingerprints for inspection in Settings.
func (a *App) ReadKnownHosts() string {
	data, err := fsutil.ReadFileCapped(filepath.Join(a.paths.BaseDir, "known_hosts"), 2<<20)
	if err != nil {
		return ""
	}
	return string(data)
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
	normalized := config.Normalize(next, a.paths)
	if err := validateSafeBackupDir(normalized.BackupDir, a.paths.BackupsDir); err != nil {
		return config.Config{}, err
	}
	if _, err := config.ValidateLoopbackBindAddress(normalized.BindAddress); err != nil {
		return config.Config{}, err
	}
	if err := config.Save(a.paths, normalized); err != nil {
		return config.Config{}, err
	}
	if normalized.LaunchAtStartup != prev.LaunchAtStartup {
		if err := SetLaunchAtStartup(normalized.LaunchAtStartup); err != nil {
			a.logBuf.Append("config", "warn", fmt.Sprintf("startup entry update failed: %v", err))
		}
	}
	a.setConfig(normalized)
	if err := a.host.Reconcile(normalized.EnabledModules); err != nil {
		a.logBuf.Append("config", "warn", fmt.Sprintf("module reconcile warning: %v", err))
	}
	a.host.NotifyConfigChanged(prev, normalized)
	a.logBuf.Append("config", "ok", "saved config.json")
	return normalized.Clone(), nil
}

// SaveLastView persists the last active rail view identifier.
func (a *App) SaveLastView(view string) error {
	clean := strings.TrimSpace(strings.ToLower(view))
	if clean == "" {
		return nil
	}
	return a.db.SetKV("last_view", clean)
}

// GetSecretsHealth reports the active secret store backend status.
func (a *App) GetSecretsHealth() string { return "Windows Credential Manager ready" }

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
	if strings.TrimSpace(title) == "" {
		title = "Select folder"
	}
	return wruntime.OpenDirectoryDialog(a.getCtx(), wruntime.OpenDialogOptions{
		Title:            title,
		DefaultDirectory: strings.TrimSpace(defaultDir),
	})
}

// PickFile opens the native Windows file chooser dialog (for SSH keys, SQLite DBs, etc.).
func (a *App) PickFile(title, filterName, pattern string) (string, error) {
	if strings.TrimSpace(title) == "" {
		title = "Select file"
	}
	opts := wruntime.OpenDialogOptions{Title: title}
	if strings.TrimSpace(pattern) != "" {
		opts.Filters = []wruntime.FileFilter{{DisplayName: filterName, Pattern: pattern}}
	}
	return wruntime.OpenFileDialog(a.getCtx(), opts)
}

// OpenURL opens a validated http/https local .test or external URL in the user's default browser.
func (a *App) OpenURL(rawURL string) {
	ctx := a.getCtx()
	if ctx == nil || strings.TrimSpace(rawURL) == "" {
		return
	}
	safeURL, err := validateHTTPURL(rawURL)
	if err != nil {
		a.logBuf.Append("app", "warn", fmt.Sprintf("blocked unsafe URL launch: %v", err))
		return
	}
	wruntime.BrowserOpenURL(ctx, safeURL)
}
