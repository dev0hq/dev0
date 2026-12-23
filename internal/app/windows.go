package app

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/daemon"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

var safeWindowTargetRe = regexp.MustCompile(`^[a-zA-Z0-9._-]{1,64}$`)

type droppedFileInfo struct {
	Path string `json:"path"`
	Name string `json:"name"`
	Kind string `json:"kind"` // sql | dir | key | file
}

// fitWindowBounds clamps requested dimensions to the primary display (or fallback display).
func (a *App) fitWindowBounds(w *application.App, reqW, reqH, minW, minH int) (int, int) {
	width, height := reqW, reqH
	if w != nil {
		scr := w.Screen.GetPrimary()
		if scr == nil {
			if screens := w.Screen.GetAll(); len(screens) > 0 {
				scr = screens[0]
			}
		}
		if scr != nil && scr.Size.Width > 0 && scr.Size.Height > 0 {
			maxW := int(float64(scr.Size.Width) * 0.85)
			maxH := int(float64(scr.Size.Height) * 0.85)
			if width > maxW {
				width = maxW
			}
			if height > maxH {
				height = maxH
			}
		}
	}
	if width < minW {
		width = minW
	}
	if height < minH {
		height = minH
	}
	return width, height
}

func (a *App) windowBackgroundColour() application.RGBA {
	cfg := a.getConfig()
	if strings.EqualFold(string(cfg.Theme), "light") {
		return application.NewRGB(243, 240, 234)
	}
	return application.NewRGB(20, 19, 17)
}

func (a *App) windowAppearanceOptions() (application.BackgroundType, application.WindowsWindow) {
	cfg := a.getConfig()
	bg := application.BackgroundTypeSolid
	winOpts := application.WindowsWindow{
		Theme:                  application.SystemDefault,
		NonClientRegionSupport: true,
	}
	if cfg.TranslucentBackdrop {
		bg = application.BackgroundTypeTranslucent
		winOpts.BackdropType = application.Mica
	}
	return bg, winOpts
}

// ensureTrayPopover lazily creates and attaches the tray popover WebView2 window on first open.
// Uses an atomic guard instead of a mutex to avoid reentrant deadlocks if WebView2 init pumps UI events.
func (a *App) ensureTrayPopover(w *application.App, t *application.SystemTray) (*application.WebviewWindow, bool) {
	if w == nil || a.quitting.Load() || (a.stopCtx != nil && a.stopCtx.Err() != nil) {
		return nil, false
	}
	a.ctxMu.RLock()
	existing := a.popoverWin
	a.ctxMu.RUnlock()
	if existing != nil {
		return existing, false
	}
	if !a.popoverCreating.CompareAndSwap(false, true) {
		return nil, true
	}
	defer a.popoverCreating.Store(false)

	a.ctxMu.RLock()
	existing = a.popoverWin
	a.ctxMu.RUnlock()
	if existing != nil {
		return existing, false
	}

	popover := a.setupTrayPopover(w)
	if popover != nil && t != nil {
		t.AttachWindow(popover).WindowOffset(8).WindowDebounce(150 * time.Millisecond)
	}
	return popover, false
}

// setupTrayPopover creates a hidden, frameless, taskbar-free quick-control window anchored to the tray.
func (a *App) setupTrayPopover(w *application.App) *application.WebviewWindow {
	if w == nil {
		return nil
	}
	bg, winOpts := a.windowAppearanceOptions()
	winOpts.HiddenOnTaskbar = true
	popover := w.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:             "tray-popover",
		Title:            "dev0 Quick Controls",
		URL:              "/?window=popover",
		Width:            340,
		Height:           440,
		MinWidth:         300,
		MinHeight:        320,
		Frameless:        true,
		Hidden:           true,
		AlwaysOnTop:      true,
		BackgroundType:   bg,
		BackgroundColour: a.windowBackgroundColour(),
		Windows:          winOpts,
	})
	popover.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if !a.quitting.Load() {
			popover.Hide()
			e.Cancel()
		}
	})
	popover.OnWindowEvent(events.Common.WindowLostFocus, func(_ *application.WindowEvent) {
		if !a.quitting.Load() {
			popover.Hide()
		}
	})
	a.ctxMu.Lock()
	a.popoverWin = popover
	a.ctxMu.Unlock()
	return popover
}

func (a *App) resolveWindow(windowName string) application.Window {
	w, mainWin := a.getWails()
	if w == nil {
		return nil
	}
	clean := strings.TrimSpace(windowName)
	if clean == "" || clean == "main" {
		if mainWin == nil {
			return nil
		}
		return mainWin
	}
	if !strings.HasPrefix(clean, "module-") && clean != "tray-popover" {
		return nil
	}
	if win, ok := w.Window.GetByName(clean); ok && win != nil {
		return win
	}
	return nil
}

// WindowControl routes minimize, maximize-toggle, and close actions to a specific named window
// without falling back to the primary window for pop-out targets.
func (a *App) WindowControl(windowName, action string) error {
	cleanName := strings.TrimSpace(windowName)
	cleanAction := strings.ToLower(strings.TrimSpace(action))
	if cleanName == "" || cleanName == "main" {
		switch cleanAction {
		case "minimize":
			a.WindowMinimize()
			return nil
		case "toggle-maximize":
			a.WindowToggleMaximize()
			return nil
		case "close":
			a.WindowClose()
			return nil
		default:
			return fmt.Errorf("unsupported window action %q", cleanAction)
		}
	}
	win := a.resolveWindow(cleanName)
	if win == nil {
		return fmt.Errorf("window %q unavailable", cleanName)
	}
	switch cleanAction {
	case "minimize":
		win.Minimise()
	case "toggle-maximize":
		win.ToggleMaximise()
	case "close":
		win.Close()
	default:
		return fmt.Errorf("unsupported window action %q", cleanAction)
	}
	return nil
}

// OpenModuleWindow pops out a supported dev0 module into an independent Wails v3 window.
func (a *App) OpenModuleWindow(moduleID, targetID string) error {
	w, _ := a.getWails()
	if w == nil {
		return fmt.Errorf("desktop runtime unavailable")
	}

	mod := strings.ToLower(strings.TrimSpace(moduleID))
	target := strings.TrimSpace(targetID)
	if target != "" && !safeWindowTargetRe.MatchString(target) {
		return fmt.Errorf("invalid window target identifier")
	}

	var (
		title     string
		winName   string
		reqW      int
		reqH      int
		minW      int
		minH      int
		singleton bool
	)
	switch mod {
	case "logs":
		title, winName, reqW, reqH, minW, minH, singleton = "dev0 — Live Logs", "module-logs", 980, 620, 640, 400, true
	case "mailpit":
		title, winName, reqW, reqH, minW, minH, singleton = "dev0 — Mailpit Inbox", "module-mailpit", 920, 640, 620, 420, true
	case "terminal":
		title, reqW, reqH, minW, minH = "dev0 — Terminal", 940, 600, 620, 380
		if target == "" {
			target = "default"
		}
		if target != "default" {
			title = "dev0 — Terminal · " + target
		}
		winName = "module-terminal-" + target
	case "ssh":
		title, reqW, reqH, minW, minH = "dev0 — SSH", 1040, 640, 680, 420
		if target == "" {
			target = "default"
		}
		if target != "default" && a.db != nil {
			if h, ok, _ := a.db.GetSSHHost(target); ok && strings.TrimSpace(h.Label) != "" {
				title = "dev0 — SSH · " + strings.TrimSpace(h.Label)
			}
		}
		winName = "module-ssh-" + target
	case "database":
		title, reqW, reqH, minW, minH = "dev0 — Database", 1080, 680, 720, 460
		if target == "" {
			target = "default"
		}
		if target != "default" && a.db != nil {
			if c, ok, _ := a.db.GetDBConnection(target); ok && strings.TrimSpace(c.Label) != "" {
				title = "dev0 — Database · " + strings.TrimSpace(c.Label)
			}
		}
		winName = "module-database-" + target
	case "redis":
		title, winName, reqW, reqH, minW, minH, singleton = "dev0 — Redis", "module-redis", 1020, 660, 680, 420, true
	case "http":
		title, winName, reqW, reqH, minW, minH, singleton = "dev0 — HTTP & Webhooks", "module-http", 1040, 680, 700, 440, true
	case "reviews":
		title, winName, reqW, reqH, minW, minH, singleton = "dev0 — Reviews", "module-reviews", 1020, 660, 680, 420, true
	case "sites":
		title, winName, reqW, reqH, minW, minH, singleton = "dev0 — Sites", "module-sites", 1060, 680, 720, 440, true
	case "services":
		title, winName, reqW, reqH, minW, minH, singleton = "dev0 — Services", "module-services", 980, 640, 680, 420, true
	default:
		return fmt.Errorf("module %q does not support pop-out windows", mod)
	}

	if existing, ok := w.Window.GetByName(winName); ok && existing != nil {
		existing.Show()
		existing.UnMinimise()
		existing.Focus()
		return nil
	}

	q := url.Values{}
	q.Set("window", "module")
	q.Set("id", mod)
	q.Set("win", winName)
	if target != "" && !singleton {
		q.Set("target", target)
	}
	width, height := a.fitWindowBounds(w, reqW, reqH, minW, minH)
	bg, winOpts := a.windowAppearanceOptions()

	win := w.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:             winName,
		Title:            title,
		URL:              "/?" + q.Encode(),
		Width:            width,
		Height:           height,
		MinWidth:         minW,
		MinHeight:        minH,
		Frameless:        true,
		EnableFileDrop:   true,
		BackgroundType:   bg,
		BackgroundColour: a.windowBackgroundColour(),
		Windows:          winOpts,
	})
	a.attachFileDropHandler(win)
	a.registerOpenWindow(daemon.WindowRecord{
		WindowID: winName,
		ModuleID: mod,
		TargetID: target,
		Title:    title,
		Focused:  true,
	})
	win.Center()
	win.Show()
	win.Focus()
	return nil
}

// attachFileDropHandler validates dropped OS paths via Lstat (rejecting symlinks) before emitting them to UI.
func (a *App) attachFileDropHandler(win *application.WebviewWindow) {
	if win == nil {
		return
	}
	win.OnWindowEvent(events.Common.WindowFilesDropped, func(e *application.WindowEvent) {
		raw := e.Context().DroppedFiles()
		if len(raw) == 0 {
			return
		}
		items := make([]droppedFileInfo, 0, min(len(raw), 16))
		for _, p := range raw {
			if len(items) >= 16 {
				break
			}
			clean := filepath.Clean(strings.TrimSpace(p))
			if clean == "" || !filepath.IsAbs(clean) {
				continue
			}
			info, err := os.Lstat(clean)
			if err != nil || info.Mode()&os.ModeSymlink != 0 {
				continue
			}
			kind := "file"
			ext := strings.ToLower(filepath.Ext(clean))
			switch {
			case info.IsDir():
				kind = "dir"
			case ext == ".sql":
				kind = "sql"
			case ext == ".pem" || ext == ".key" || strings.HasPrefix(strings.ToLower(filepath.Base(clean)), "id_"):
				kind = "key"
			}
			items = append(items, droppedFileInfo{
				Path: clean,
				Name: filepath.Base(clean),
				Kind: kind,
			})
		}
		if len(items) == 0 {
			return
		}
		a.emitEvent("shell:files-dropped", map[string]any{
			"window": win.Name(),
			"files":  items,
		})
	})
}

// BroadcastConfigChanged notifies all open windows (main, popover, pop-outs) of updated config.
func (a *App) BroadcastConfigChanged(cfg config.Config) {
	a.emitEvent("shell:config-changed", cfg)
}
