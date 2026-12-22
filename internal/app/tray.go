package app

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/mailpit"
	"github.com/dev0hq/dev0/internal/phpmgr"
	"github.com/dev0hq/dev0/internal/services"
	"github.com/dev0hq/dev0/internal/share"
	"github.com/dev0hq/dev0/internal/vhosts"
	"github.com/wailsapp/wails/v3/pkg/application"
)

const (
	maxTraySites      = 15
	trayDebounceDelay = 180 * time.Millisecond
	traySlowCacheTTL  = 30 * time.Second
	trayMenuStaleTTL  = 2 * time.Second
)

// startNativeTray creates the cross-platform Wails v3 system tray, menu, and optional popover binding.
// Calling this before wailsApp.Run() guarantees icon bytes (light + dark) and menu are registered
// before SystemTray.Run() executes, preventing fallback to the default Wails "W" icon.
// When popover is nil, the popover WebView2 window is created lazily on first left-click.
func (a *App) startNativeTray(w *application.App, mainWin *application.WebviewWindow, popover *application.WebviewWindow) {
	if w == nil {
		return
	}
	t := w.SystemTray.New()
	if len(a.iconBytes) > 0 {
		t.SetIcon(a.iconBytes)
		t.SetDarkModeIcon(a.iconBytes)
	}
	t.SetTooltip("dev0 — Local Stack, SSH & DB")

	menu := application.NewMenu()
	a.populateTrayMenu(menu, nil, nil, nil, nil, 0)
	t.SetMenu(menu)

	if popover != nil {
		t.AttachWindow(popover).WindowOffset(8).WindowDebounce(150 * time.Millisecond)
	}
	t.OnClick(func() {
		if p, busy := a.ensureTrayPopover(w, t); p != nil {
			t.ToggleWindow()
		} else if !busy {
			a.RestoreWindow()
		}
	})
	t.OnDoubleClick(func() {
		a.RestoreWindow()
	})
	t.OnRightClick(func() {
		a.trayCacheMu.Lock()
		stale := !a.traySlowLoaded || time.Since(a.trayLastRefreshAt) > trayMenuStaleTTL
		a.trayCacheMu.Unlock()
		if stale {
			a.scheduleTrayRefresh(false)
		}
		t.OpenMenu()
	})

	a.ctxMu.Lock()
	a.sysTray = t
	a.trayMenu = menu
	a.ctxMu.Unlock()
	a.startTrayWorker()

	_ = mainWin
}

// renderStatusTrayIcon composites a crisp teal/amber/red status dot over the embedded d0 PNG frame.
// Returns nil on unexpected input so callers can safely keep the raw embedded ICO bytes.
func renderStatusTrayIcon(baseIcon []byte, dot color.RGBA) []byte {
	if len(baseIcon) < 22 {
		return nil
	}
	var pngData []byte
	if bytes.HasPrefix(baseIcon, []byte("\x89PNG")) {
		pngData = baseIcon
	} else if bytes.HasPrefix(baseIcon, []byte("\x00\x00\x01\x00")) {
		count := int(binary.LittleEndian.Uint16(baseIcon[4:6]))
		if count <= 0 || 6+count*16 > len(baseIcon) {
			return nil
		}
		// Pick the 32x32 or 48x48 PNG entry (sharp at 100%-150% DPI without oversized buffers).
		bestOff, bestSize, bestDist := 0, 0, math.MaxInt
		for i := 0; i < count; i++ {
			offEntry := 6 + i*16
			w := int(baseIcon[offEntry])
			if w == 0 {
				w = 256
			}
			sz := int(binary.LittleEndian.Uint32(baseIcon[offEntry+8 : offEntry+12]))
			off := int(binary.LittleEndian.Uint32(baseIcon[offEntry+12 : offEntry+16]))
			if sz <= 0 || off < 6+count*16 || off+sz > len(baseIcon) {
				continue
			}
			if !bytes.HasPrefix(baseIcon[off:off+sz], []byte("\x89PNG")) {
				continue
			}
			dist := int(math.Abs(float64(w - 32)))
			if dist < bestDist {
				bestDist = dist
				bestOff = off
				bestSize = sz
			}
		}
		if bestSize > 0 {
			pngData = baseIcon[bestOff : bestOff+bestSize]
		}
	}
	if len(pngData) == 0 {
		return nil
	}
	src, err := png.Decode(bytes.NewReader(pngData))
	if err != nil {
		return nil
	}
	b := src.Bounds()
	dst := image.NewRGBA(b)
	draw.Draw(dst, b, src, b.Min, draw.Src)

	// Draw high-contrast status badge in top-right corner with a subtle dark border ring.
	w := float64(b.Dx())
	h := float64(b.Dy())
	cx := float64(b.Min.X) + w*0.79
	cy := float64(b.Min.Y) + h*0.21
	rOuter := math.Max(3.2, w*0.18)
	rInner := math.Max(2.2, w*0.13)
	ring := color.RGBA{R: 17, G: 16, B: 14, A: 255}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			dx := float64(x) + 0.5 - cx
			dy := float64(y) + 0.5 - cy
			d := math.Hypot(dx, dy)
			if d <= rInner {
				dst.SetRGBA(x, y, dot)
			} else if d <= rOuter {
				dst.SetRGBA(x, y, ring)
			}
		}
	}
	var out bytes.Buffer
	if err := png.Encode(&out, dst); err != nil {
		return nil
	}
	return out.Bytes()
}

func (a *App) populateTrayMenu(
	menu *application.Menu,
	statuses []services.ServiceStatus,
	sites []vhosts.Site,
	tunnels []share.TunnelInfo,
	phpVersions []phpmgr.PHPVersion,
	mailpitUnread int,
) {
	menu.Clear()

	running := 0
	conflicts := 0
	mailpitRunning := false
	portLines := make([]string, 0, len(statuses))
	for _, st := range statuses {
		if st.Status == "running" {
			running++
			if st.ActivePort > 0 {
				portLines = append(portLines, fmt.Sprintf("%s:%d", st.ID, st.ActivePort))
			}
			if st.ID == "mailpit" {
				mailpitRunning = true
			}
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
		word := "issue"
		if conflicts != 1 {
			word = "issues"
		}
		summary += fmt.Sprintf(" · %d %s", conflicts, word)
	}
	summaryItem := menu.Add(summary)
	summaryItem.SetEnabled(false)
	menu.AddSeparator()

	openItem := menu.Add("Open dev0")
	openItem.OnClick(func(_ *application.Context) {
		a.RestoreWindow()
	})

	if mailpitRunning || mailpitUnread > 0 {
		label := "Mailpit Inbox"
		if mailpitUnread > 0 {
			label = fmt.Sprintf("Mailpit Inbox (%d unread)", mailpitUnread)
		}
		mpItem := menu.Add(label)
		mpItem.OnClick(func(_ *application.Context) {
			_ = a.OpenModuleWindow("mailpit", "")
		})
	}

	// Dynamic Services submenu.
	if len(statuses) > 0 {
		svcSub := menu.AddSubmenu(fmt.Sprintf("Services (%d/%d)", running, len(statuses)))
		for _, st := range statuses {
			svc := st
			portSuffix := ""
			if svc.ActivePort > 0 {
				portSuffix = fmt.Sprintf("  :%d", svc.ActivePort)
			}
			switch svc.Status {
			case "running":
				itemSub := svcSub.AddSubmenu(fmt.Sprintf("[ON] %s%s", svc.Name, portSuffix))
				restartIt := itemSub.Add("Restart")
				restartIt.OnClick(func(_ *application.Context) {
					a.runServicesAction(func(sm *ServicesModule) { _ = sm.RestartService(svc.ID) })
				})
				stopIt := itemSub.Add("Stop")
				stopIt.OnClick(func(_ *application.Context) {
					a.runServicesAction(func(sm *ServicesModule) { _ = sm.StopService(svc.ID) })
				})
				if svc.ID == "mailpit" {
					itemSub.AddSeparator()
					openMP := itemSub.Add("Open Mailpit inbox")
					openMP.OnClick(func(_ *application.Context) {
						_ = a.OpenModuleWindow("mailpit", "")
					})
				}
			case "conflict", "error":
				item := svcSub.Add(fmt.Sprintf("[!] %s%s (%s)", svc.Name, portSuffix, svc.Status))
				item.OnClick(func(_ *application.Context) {
					a.RestoreWindow()
					a.emitEvent("shell:navigate", "services")
				})
			case "missing":
				item := svcSub.Add(fmt.Sprintf("[—] %s (not installed)", svc.Name))
				item.SetEnabled(false)
			default:
				item := svcSub.Add(fmt.Sprintf("[ ] Start %s%s", svc.Name, portSuffix))
				item.OnClick(func(_ *application.Context) {
					a.runServicesAction(func(sm *ServicesModule) { _ = sm.StartService(svc.ID) })
				})
			}
		}
		svcSub.AddSeparator()
		startAll := svcSub.Add("Start all services")
		startAll.SetEnabled(running < len(statuses))
		startAll.OnClick(func(_ *application.Context) {
			a.runServicesAction(func(sm *ServicesModule) { sm.StartAll() })
		})
		restartAll := svcSub.Add("Restart running")
		restartAll.SetEnabled(running > 0)
		restartAll.OnClick(func(_ *application.Context) {
			a.runServicesAction(func(sm *ServicesModule) { sm.RestartRunning() })
		})
		stopAll := svcSub.Add("Stop all services")
		stopAll.SetEnabled(running > 0)
		stopAll.OnClick(func(_ *application.Context) {
			a.runServicesAction(func(sm *ServicesModule) { sm.StopAll() })
		})
	} else {
		startAllItem := menu.Add("Start all services")
		startAllItem.OnClick(func(_ *application.Context) {
			a.runServicesAction(func(sm *ServicesModule) { sm.StartAll() })
		})
		stopAllItem := menu.Add("Stop all services")
		stopAllItem.OnClick(func(_ *application.Context) {
			a.runServicesAction(func(sm *ServicesModule) { sm.StopAll() })
		})
	}

	// Dynamic Sites submenu.
	if len(sites) > 0 {
		sitesSub := menu.AddSubmenu(fmt.Sprintf("Sites (%d)", len(sites)))
		shown := sites
		if len(shown) > maxTraySites {
			shown = sites[:maxTraySites]
		}
		for _, s := range shown {
			site := s
			scheme := "http"
			if site.TLSEnabled {
				scheme = "https"
			}
			urlStr := fmt.Sprintf("%s://%s", scheme, site.Domain)
			ss := sitesSub.AddSubmenu(site.Domain)
			openBrowser := ss.Add("Open in browser")
			openBrowser.OnClick(func(_ *application.Context) { a.OpenURL(urlStr) })
			copyURL := ss.Add("Copy URL")
			copyURL.OnClick(func(_ *application.Context) {
				if a.SetClipboardText(urlStr) {
					a.Notify("dev0-alert", "Copied URL", urlStr)
				}
			})
			if a.runtimeAPI != nil {
				openEd := ss.Add("Open in editor")
				openEd.OnClick(func(_ *application.Context) {
					go func() {
						if err := a.runtimeAPI.OpenInEditor(site.Path, ""); err != nil {
							a.log("editor", "err", err.Error())
						}
					}()
				})
			}
			openFolder := ss.Add("Open folder")
			openFolder.OnClick(func(_ *application.Context) {
				_ = a.OpenAbsoluteDir(site.Path)
			})
		}
		if len(sites) > maxTraySites {
			sitesSub.AddSeparator()
			more := sitesSub.Add(fmt.Sprintf("View all %d sites in dev0", len(sites)))
			more.OnClick(func(_ *application.Context) {
				a.RestoreWindow()
				a.emitEvent("shell:navigate", "sites")
			})
		}
	}

	// Dynamic PHP version switcher submenu.
	if a.runtimeAPI != nil && len(phpVersions) > 1 {
		activePHP := strings.TrimSpace(a.getConfig().ActivePHP)
		phpSub := menu.AddSubmenu("PHP version")
		for _, pv := range phpVersions {
			ver := pv.Version
			radio := phpSub.AddRadio("PHP "+ver, activePHP == ver)
			radio.OnClick(func(_ *application.Context) {
				go func() {
					if _, err := a.runtimeAPI.SetActivePHP(ver); err != nil {
						a.Notify("dev0-alert", "PHP switch failed", err.Error())
					} else {
						a.Notify("dev0-alert", "Active PHP updated", "Switched to PHP "+ver)
					}
					a.scheduleTrayRefresh(true)
				}()
			})
		}
	}

	// Active Share Tunnels submenu.
	if len(tunnels) > 0 {
		tunSub := menu.AddSubmenu(fmt.Sprintf("Share tunnels (%d)", len(tunnels)))
		for _, tn := range tunnels {
			info := tn
			ts := tunSub.AddSubmenu(info.Site)
			if info.PublicURL != "" {
				cp := ts.Add("Copy " + info.PublicURL)
				cp.OnClick(func(_ *application.Context) {
					if a.SetClipboardText(info.PublicURL) {
						a.Notify("dev0-alert", "Copied tunnel URL", info.PublicURL)
					}
				})
				op := ts.Add("Open tunnel URL")
				op.OnClick(func(_ *application.Context) { a.OpenURL(info.PublicURL) })
			}
			stopTn := ts.Add("Stop tunnel")
			stopTn.OnClick(func(_ *application.Context) {
				if a.host != nil {
					if m, ok := a.host.Get("sites"); ok {
						if sm, ok := m.(*SitesModule); ok {
							go func() {
								_ = sm.StopShareTunnel(info.Site)
								a.UpdateTrayStatus()
							}()
						}
					}
				}
			})
		}
	}

	menu.AddSeparator()

	// Quick actions submenu.
	quickSub := menu.AddSubmenu("Quick actions")
	openLogs := quickSub.Add("Open Live Logs")
	openLogs.OnClick(func(_ *application.Context) { _ = a.OpenModuleWindow("logs", "") })
	openTerm := quickSub.Add("New Terminal window")
	openTerm.OnClick(func(_ *application.Context) { _ = a.OpenModuleWindow("terminal", "") })
	syncHosts := quickSub.Add("Sync hosts (UAC)")
	syncHosts.OnClick(func(_ *application.Context) {
		if a.host != nil {
			if m, ok := a.host.Get("sites"); ok {
				if sm, ok := m.(*SitesModule); ok {
					go func() {
						if err := sm.SyncHostsElevated(); err != nil {
							a.Notify("dev0-alert", "Hosts sync failed", err.Error())
						} else {
							a.Notify("dev0-alert", "Hosts synced", "Updated Windows hosts file for local sites.")
						}
					}()
				}
			}
		}
	})
	if len(portLines) > 0 {
		copyPorts := quickSub.Add("Copy running ports")
		portsSummary := strings.Join(portLines, ", ")
		copyPorts.OnClick(func(_ *application.Context) {
			if a.SetClipboardText(portsSummary) {
				a.Notify("dev0-alert", "Copied running ports", portsSummary)
			}
		})
	}
	runDoc := quickSub.Add("Run Doctor diagnostics")
	runDoc.OnClick(func(_ *application.Context) {
		a.RestoreWindow()
		a.emitEvent("shell:open-modal", "doctor")
	})

	// Open folders submenu.
	foldersSub := menu.AddSubmenu("Open folder")
	for _, entry := range []struct{ label, key string }{
		{"Config folder", "base"},
		{"Logs folder", "logs"},
		{"services.d manifests", "services"},
		{"Backups folder", "backups"},
		{"Runtimes folder", "runtimes"},
		{"Certs folder", "certs"},
	} {
		e := entry
		item := foldersSub.Add(e.label)
		item.OnClick(func(_ *application.Context) { _ = a.OpenPath(e.key) })
	}

	checkUpdatesItem := menu.Add("Check for updates")
	checkUpdatesItem.OnClick(func(_ *application.Context) {
		go func() {
			st, err := a.CheckForUpdates()
			if err != nil {
				a.Notify("dev0-alert", "Update check failed", err.Error())
				return
			}
			if st.Available {
				a.Notify("dev0-alert", "dev0 update available", fmt.Sprintf("Version %s is ready to install.", st.LatestVersion))
				return
			}
			a.Notify("dev0-alert", "dev0 is up to date", fmt.Sprintf("Running version %s.", st.CurrentVersion))
		}()
	})

	menu.AddSeparator()
	if a.IsDaemonModeActive() {
		quitGUIItem := menu.Add("Quit GUI only (keep stack running)")
		quitGUIItem.OnClick(func(_ *application.Context) {
			a.QuitGUIOnly()
		})
	}
	quitStopLabel := "Quit & stop stack"
	if running > 0 {
		word := "service"
		if running != 1 {
			word = "services"
		}
		quitStopLabel = fmt.Sprintf("Quit & stop stack (stops %d %s)", running, word)
	}
	exitItem := menu.Add(quitStopLabel)
	exitItem.OnClick(func(_ *application.Context) {
		a.QuitAndStopStack()
	})
}

func (a *App) runServicesAction(fn func(sm *ServicesModule)) {
	if a.host == nil {
		return
	}
	if m, ok := a.host.Get("services"); ok {
		if sm, ok := m.(*ServicesModule); ok {
			go func() {
				fn(sm)
				a.UpdateTrayStatus()
			}()
		}
	}
}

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
