package app

import (
	"context"
	"fmt"
	"image/color"
	"time"

	"github.com/dev0hq/dev0/internal/mailpit"
	"github.com/dev0hq/dev0/internal/services"
	"github.com/dev0hq/dev0/internal/share"
)

func (a *App) startTrayWorker() {
	if a.trayDirtyCh == nil {
		return
	}
	a.trayWorkerOnce.Do(func() {
		ctx := a.stopCtx
		if ctx == nil {
			ctx = context.Background()
		}
		go func() {
			var timer *time.Timer
			var timerC <-chan time.Time
			stopTimer := func() {
				if timer == nil {
					return
				}
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				timerC = nil
			}
			defer stopTimer()
			for {
				select {
				case <-ctx.Done():
					return
				case <-a.trayDirtyCh:
					if timer == nil {
						timer = time.NewTimer(trayDebounceDelay)
					} else {
						stopTimer()
						timer.Reset(trayDebounceDelay)
					}
					timerC = timer.C
				case <-timerC:
					timerC = nil
					forceSlow := a.trayFullDirty.Swap(false)
					a.refreshTrayNow(forceSlow)
				}
			}
		}()
	})
}

func (a *App) scheduleTrayRefresh(includeSlow bool) {
	if a.trayDirtyCh == nil || a.quitting.Load() || (a.stopCtx != nil && a.stopCtx.Err() != nil) {
		return
	}
	a.startTrayWorker()
	if includeSlow {
		a.trayFullDirty.Store(true)
	}
	select {
	case a.trayDirtyCh <- struct{}{}:
	default:
	}
}

// UpdateTrayStatus queues an async, debounced refresh of the native tray tooltip, status-dot icon,
// and dynamic context menu without blocking callers or the Windows UI thread.
func (a *App) UpdateTrayStatus() {
	a.scheduleTrayRefresh(false)
}

func (a *App) refreshTrayNow(forceSlow bool) {
	if a.quitting.Load() || (a.stopCtx != nil && a.stopCtx.Err() != nil) {
		return
	}
	a.ctxMu.RLock()
	t := a.sysTray
	a.ctxMu.RUnlock()
	if t == nil {
		return
	}

	var statuses []services.ServiceStatus
	var tunnels []share.TunnelInfo
	var sitesMod *SitesModule
	mailpitUnread := 0
	if a.host != nil {
		if m, ok := a.host.Get("services"); ok {
			if sm, ok := m.(*ServicesModule); ok {
				statuses = sm.ListStatuses()
				for _, st := range statuses {
					if st.ID == "mailpit" && st.Status == "running" {
						mailpitUnread = mailpit.UnreadCountForAddr(a.getConfig().BindAddress, st.ActivePort)
						break
					}
				}
			}
		}
		if m, ok := a.host.Get("sites"); ok {
			if sm, ok := m.(*SitesModule); ok {
				sitesMod = sm
				tunnels = sm.ListShareTunnels()
			}
		}
	}

	now := time.Now()
	a.trayCacheMu.Lock()
	needSites := sitesMod != nil && (forceSlow || !a.traySlowLoaded || now.Sub(a.traySitesAt) > traySlowCacheTTL)
	needPHP := a.runtimeAPI != nil && (forceSlow || !a.traySlowLoaded || now.Sub(a.trayPHPAt) > traySlowCacheTTL)
	sites := a.trayCachedSites
	phpVersions := a.trayCachedPHP
	a.trayCacheMu.Unlock()

	if needSites {
		sites = sitesMod.ListSites()
	}
	if needPHP {
		phpVersions = a.runtimeAPI.ListPHPVersions()
	}

	a.trayCacheMu.Lock()
	if needSites {
		a.trayCachedSites = sites
		a.traySitesAt = now
	}
	if needPHP {
		a.trayCachedPHP = phpVersions
		a.trayPHPAt = now
	}
	a.traySlowLoaded = true
	a.trayLastRefreshAt = now
	a.trayCacheMu.Unlock()

	if a.quitting.Load() || (a.stopCtx != nil && a.stopCtx.Err() != nil) {
		return
	}

	a.trayMu.Lock()
	defer a.trayMu.Unlock()

	a.ctxMu.RLock()
	t = a.sysTray
	menu := a.trayMenu
	iconBytes := a.iconBytes
	prevState := a.trayIconState
	a.ctxMu.RUnlock()
	if t == nil {
		return
	}

	running := 0
	conflicts := 0
	installed := 0
	for _, st := range statuses {
		if st.Status != "missing" {
			installed++
		}
		if st.Status == "running" {
			running++
		}
		if st.Status == "conflict" || st.Status == "error" {
			conflicts++
		}
	}

	var summary string
	if len(statuses) == 0 {
		summary = "Services: none detected"
	} else {
		summary = fmt.Sprintf("Services: %d/%d running", running, len(statuses))
	}
	if conflicts > 0 {
		summary += fmt.Sprintf(" (%d conflict/error)", conflicts)
	}
	if mailpitUnread > 0 {
		summary += fmt.Sprintf(" · %d unread mail", mailpitUnread)
	}
	t.SetTooltip("dev0 — " + summary)

	var nextState string
	var dot color.RGBA
	switch {
	case conflicts > 0:
		nextState = "err"
		dot = color.RGBA{R: 240, G: 115, B: 111, A: 255} // --red
	case installed > 0 && running >= installed:
		nextState = "ok"
		dot = color.RGBA{R: 87, G: 184, B: 168, A: 255} // --teal
	default:
		nextState = "partial"
		dot = color.RGBA{R: 229, G: 169, B: 59, A: 255} // --accent
	}
	if nextState != prevState && len(iconBytes) > 0 {
		if badged := renderStatusTrayIcon(iconBytes, dot); len(badged) > 0 {
			t.SetIcon(badged)
			t.SetDarkModeIcon(badged)
		} else {
			t.SetIcon(iconBytes)
			t.SetDarkModeIcon(iconBytes)
		}
		a.ctxMu.Lock()
		a.trayIconState = nextState
		a.ctxMu.Unlock()
	}

	if menu != nil {
		a.populateTrayMenu(menu, statuses, sites, tunnels, phpVersions, mailpitUnread)
		menu.Update()
	}
}
