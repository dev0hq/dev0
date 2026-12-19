package app

import (
	"fmt"
	"strings"

	"github.com/dev0hq/dev0/internal/config"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// syncKeyBindings registers focus-scoped Wails v3 keybindings from config.json so they work across all windows.
func (a *App) syncKeyBindings(w *application.App, prev, next config.Config) {
	if w == nil || w.KeyBinding == nil {
		return
	}
	for _, accel := range prev.Keybindings {
		if clean := strings.TrimSpace(accel); clean != "" {
			w.KeyBinding.Remove(clean)
		}
	}
	bind := func(keyName, eventName string) {
		accel := strings.TrimSpace(next.Keybindings[keyName])
		if accel == "" {
			return
		}
		w.KeyBinding.Add(accel, func(_ application.Window) {
			a.emitEvent(eventName)
		})
	}
	bind("palette", "shell:open-palette")
	bind("logs", "shell:toggle-logs")
	bind("refresh", "shell:refresh")
}

// syncGlobalHotkey updates the system-wide hotkey that restores dev0 and opens the command palette.
func (a *App) syncGlobalHotkey(w *application.App, prevAccel, nextAccel string) {
	if w == nil || w.GlobalShortcut == nil {
		return
	}
	prev := strings.TrimSpace(prevAccel)
	next := strings.TrimSpace(nextAccel)
	if prev != "" && !strings.EqualFold(prev, next) {
		_ = w.GlobalShortcut.Unregister(prev)
	}
	if next == "" {
		a.ctxMu.Lock()
		a.activeGlobalHotkey = ""
		a.ctxMu.Unlock()
		return
	}
	if w.GlobalShortcut.IsRegistered(next) {
		return
	}
	if err := w.GlobalShortcut.Register(next, func() {
		a.RestoreWindow()
		a.emitEvent("shell:open-palette")
	}); err != nil {
		a.log("hotkeys", "warn", fmt.Sprintf("global hotkey %q unavailable: %v", next, err))
		return
	}
	a.ctxMu.Lock()
	a.activeGlobalHotkey = next
	a.ctxMu.Unlock()
	a.log("hotkeys", "ok", fmt.Sprintf("registered global hotkey %s", next))
}

// registerContextMenus installs native OS right-click menus via Wails v3 ContextMenuManager.
func (a *App) registerContextMenus(w *application.App) {
	if w == nil || w.ContextMenu == nil {
		return
	}
	sshMenu := application.NewContextMenu("ssh-host")
	connectItem := sshMenu.Add("Connect (SSH PTY)")
	connectItem.OnClick(func(ctx *application.Context) {
		a.emitEvent("ssh:ctx-action", map[string]string{
			"action": "connect",
			"hostId": strings.TrimSpace(ctx.ContextMenuData()),
		})
	})
	popoutItem := sshMenu.Add("Open in new window")
	popoutItem.OnClick(func(ctx *application.Context) {
		hostID := strings.TrimSpace(ctx.ContextMenuData())
		if hostID != "" {
			_ = a.OpenModuleWindow("ssh", hostID)
		}
	})
	copyItem := sshMenu.Add("Copy ssh command")
	copyItem.OnClick(func(ctx *application.Context) {
		a.emitEvent("ssh:ctx-action", map[string]string{
			"action": "copy",
			"hostId": strings.TrimSpace(ctx.ContextMenuData()),
		})
	})
	sshMenu.AddSeparator()
	editItem := sshMenu.Add("Edit host")
	editItem.OnClick(func(ctx *application.Context) {
		a.emitEvent("ssh:ctx-action", map[string]string{
			"action": "edit",
			"hostId": strings.TrimSpace(ctx.ContextMenuData()),
		})
	})
	delItem := sshMenu.Add("Delete host")
	delItem.OnClick(func(ctx *application.Context) {
		a.emitEvent("ssh:ctx-action", map[string]string{
			"action": "delete",
			"hostId": strings.TrimSpace(ctx.ContextMenuData()),
		})
	})
	w.ContextMenu.Add("ssh-host", sshMenu)
}

// OpenSSHHostContextMenu displays the native OS context menu for an SSH host at cursor coordinates.
func (a *App) OpenSSHHostContextMenu(hostID string, x, y int) error {
	_, win := a.getWails()
	if win == nil {
		return fmt.Errorf("desktop runtime unavailable")
	}
	clean := strings.TrimSpace(hostID)
	if clean == "" {
		return fmt.Errorf("host id required")
	}
	win.OpenContextMenu(&application.ContextMenuData{
		Id:   "ssh-host",
		Data: clean,
		X:    x,
		Y:    y,
	})
	return nil
}

// SetClipboardText writes text using the native Wails v3 clipboard manager (fallback when browser Clipboard API is blocked).
func (a *App) SetClipboardText(text string) bool {
	w, _ := a.getWails()
	if w == nil || w.Clipboard == nil {
		return false
	}
	return w.Clipboard.SetText(text)
}

// GetClipboardText reads plain text from the native Wails v3 clipboard manager.
func (a *App) GetClipboardText() string {
	w, _ := a.getWails()
	if w == nil || w.Clipboard == nil {
		return ""
	}
	text, _ := w.Clipboard.Text()
	return text
}
