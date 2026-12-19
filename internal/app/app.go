package app

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/fsutil"
	"github.com/dev0hq/dev0/internal/httpclient"
	"github.com/dev0hq/dev0/internal/logs"
	"github.com/dev0hq/dev0/internal/mailpit"
	"github.com/dev0hq/dev0/internal/pty"
	"github.com/dev0hq/dev0/internal/redisx"
	"github.com/dev0hq/dev0/internal/services"
	"github.com/dev0hq/dev0/internal/share"
	"github.com/dev0hq/dev0/internal/ssh"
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
	Services      []services.ServiceStatus `json:"services"`
	Sites         []vhosts.Site            `json:"sites"`
	Watchers      []services.WatcherStatus `json:"watchers"`
	ShareTunnels  []share.TunnelInfo       `json:"shareTunnels"`
	MailpitUnread int                      `json:"mailpitUnread"`
	LastView      string                   `json:"lastView"`
	Logs          []logs.Entry             `json:"logs"`
}

// App is the thin Wails-bound facade connecting the Svelte frontend to all Go subsystems.
type App struct {
	ctx        context.Context
	paths      config.Paths
	cfgMu      sync.RWMutex
	cfg        config.Config
	db         *store.DB
	secrets    store.SecretStore
	logBuf     *logs.RingBuffer
	svcMgr     *services.Manager
	sshMgr     *ssh.Manager
	shareM     *share.Manager
	sqlMgr     *db.Manager
	redisC     *redisx.Client
	shell      *pty.LocalShell
	ptyStream  *pty.StreamManager
	webhooks   *httpclient.WebhookServer
	stopCh     chan struct{}
	stopCtx    context.Context
	stopCancel context.CancelFunc
	stopOnce   sync.Once
	bgWG       sync.WaitGroup
	tray       *tray.Tray
	quitting   atomic.Bool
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

// New constructs the App facade and initializes all pure-Go subsystems.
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
	manifests, err := config.LoadServiceManifests(paths.ServicesDir)
	if err != nil {
		_ = metaDB.Close()
		return nil, err
	}

	logBuf := logs.NewRingBuffer(2000)
	secrets := store.NewKeyringStore("dev0")
	svcMgr, err := services.NewManager(paths, cfg.BindAddress, manifests, func(src, lvl, msg string) {
		logBuf.Append(src, lvl, msg)
	})
	if err != nil {
		_ = metaDB.Close()
		return nil, err
	}

	sshMgr := ssh.NewManager(filepath.Join(paths.BaseDir, "known_hosts"), func(id string) (store.SSHHost, string, error) {
		h, ok, err := metaDB.GetSSHHost(id)
		if err != nil {
			return store.SSHHost{}, "", err
		}
		if !ok {
			return store.SSHHost{}, "", fmt.Errorf("SSH host %q not found", id)
		}
		sec := ""
		if h.SecretRef != "" {
			sec, _ = secrets.Get(h.SecretRef)
		}
		return h, sec, nil
	})

	stopCtx, stopCancel := context.WithCancel(context.Background())
	a := &App{
		paths:      paths,
		cfg:        cfg.Clone(),
		db:         metaDB,
		secrets:    secrets,
		logBuf:     logBuf,
		svcMgr:     svcMgr,
		sshMgr:     sshMgr,
		shareM:     share.NewManager(),
		sqlMgr:     db.NewManager(sshMgr.Dial),
		redisC:     redisx.NewClient(sshMgr.Dial),
		shell:      pty.NewLocalShell(),
		ptyStream:  pty.NewStreamManager(),
		webhooks:   httpclient.NewWebhookServer(),
		stopCh:     make(chan struct{}),
		stopCtx:    stopCtx,
		stopCancel: stopCancel,
	}
	logBuf.Append("app", "ok", fmt.Sprintf("initialized dev0 %s (%s/%s)", AppVersion, runtime.GOOS, runtime.GOARCH))
	logBuf.Append("config", "info", fmt.Sprintf("loaded %d service manifests from defaults + services.d", len(manifests)))
	return a, nil
}

// Startup stores Wails runtime context, fits window inside the display, starts the tray, and runs startup hooks.
func (a *App) Startup(ctx context.Context) {
	a.ctx = ctx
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
			wruntime.WindowShow(a.ctx)
			wruntime.WindowUnminimise(a.ctx)
		},
		OnStartAll: func() { a.svcMgr.StartAll() },
		OnStopAll:  func() { a.svcMgr.StopAll() },
		OnOpenDir:  func() { _ = a.OpenPath("base") },
		OnExit:     func() { a.QuitApp() },
	})
	cfg := a.getConfig()
	if cfg.AutoStartServices {
		go a.svcMgr.StartAll()
	}
	a.startBackupScheduler()
	if cfg.StartMinimized {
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

// Shutdown cleanly closes tray, services, watchers, share tunnels, SSH clients, and SQLite.
func (a *App) Shutdown(_ context.Context) {
	a.stopOnce.Do(func() {
		if a.stopCancel != nil {
			a.stopCancel()
		}
		if a.stopCh != nil {
			close(a.stopCh)
		}
	})
	if a.ptyStream != nil {
		a.ptyStream.CloseAll()
	}
	if a.webhooks != nil {
		a.webhooks.Stop()
	}
	if a.tray != nil {
		a.tray.Stop()
	}
	if a.shareM != nil {
		a.shareM.Close()
	}
	if a.svcMgr != nil {
		a.svcMgr.Close()
	}
	if a.sshMgr != nil {
		a.sshMgr.Close()
	}
	a.bgWG.Wait()
	if a.db != nil {
		_ = a.db.Close()
	}
}

// WindowMinimize minimizes the main window.
func (a *App) WindowMinimize() { wruntime.WindowMinimise(a.ctx) }

// WindowToggleMaximize toggles maximized state of the main window.
func (a *App) WindowToggleMaximize() { wruntime.WindowToggleMaximise(a.ctx) }

// WindowHideToTray hides the main window to the system tray.
func (a *App) WindowHideToTray() { wruntime.WindowHide(a.ctx) }

// WindowClose hides to tray when MinimizeToTray is enabled, otherwise quits.
func (a *App) WindowClose() {
	if a.getConfig().MinimizeToTray {
		wruntime.WindowHide(a.ctx)
		return
	}
	a.QuitApp()
}

// QuitApp signals shutdown and exits the Wails runtime.
func (a *App) QuitApp() {
	a.quitting.Store(true)
	wruntime.Quit(a.ctx)
}

// ReadKnownHosts returns trusted SSH fingerprints for inspection in Settings.
func (a *App) ReadKnownHosts() string {
	data, err := fsutil.ReadFileCapped(filepath.Join(a.paths.BaseDir, "known_hosts"), 2<<20)
	if err != nil {
		return ""
	}
	return string(data)
}

// Bootstrap returns initial settings, statuses, sites, logs, and persisted UI state.
func (a *App) Bootstrap() BootstrapPayload {
	cfg := a.getConfig()
	lastView, ok, _ := a.db.GetKV("last_view")
	if !ok || strings.TrimSpace(lastView) == "" {
		lastView = "services"
	}
	return BootstrapPayload{
		Version:       AppVersion,
		Platform:      runtime.GOOS + "/" + runtime.GOARCH,
		GoVer:         runtime.Version(),
		Paths:         a.paths,
		Config:        cfg,
		Services:      a.svcMgr.ListStatuses(),
		Sites:         vhosts.DiscoverSites(cfg.WWWRoots, cfg.TLD, a.paths.CertsDir),
		Watchers:      a.svcMgr.ListWatchers(),
		ShareTunnels:  a.shareM.List(),
		MailpitUnread: mailpit.UnreadCount(8025),
		LastView:      lastView,
		Logs:          a.logBuf.Query("all", "all", "", 150),
	}
}

// GetConfig returns a deep copy of the active configuration.
func (a *App) GetConfig() config.Config { return a.getConfig() }

// SaveConfig validates, persists, and applies configuration changes.
func (a *App) SaveConfig(next config.Config) (config.Config, error) {
	prevStartup := a.getConfig().LaunchAtStartup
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
	if normalized.LaunchAtStartup != prevStartup {
		if err := SetLaunchAtStartup(normalized.LaunchAtStartup); err != nil {
			a.logBuf.Append("config", "warn", fmt.Sprintf("startup entry update failed: %v", err))
		}
	}
	a.setConfig(normalized)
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
	return wruntime.OpenDirectoryDialog(a.ctx, wruntime.OpenDialogOptions{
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
	return wruntime.OpenFileDialog(a.ctx, opts)
}

// OpenURL opens a validated http/https local .test or external URL in the user's default browser.
func (a *App) OpenURL(rawURL string) {
	if a.ctx == nil || strings.TrimSpace(rawURL) == "" {
		return
	}
	safeURL, err := validateHTTPURL(rawURL)
	if err != nil {
		a.logBuf.Append("app", "warn", fmt.Sprintf("blocked unsafe URL launch: %v", err))
		return
	}
	wruntime.BrowserOpenURL(a.ctx, safeURL)
}
