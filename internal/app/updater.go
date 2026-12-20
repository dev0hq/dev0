package app

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/updater"
	"github.com/wailsapp/wails/v3/pkg/updater/providers/github"
)

const updaterCheckInterval = 6 * time.Hour

// UpdaterPublicKeyBase64 can be injected at release build time via:
// -ldflags "-X github.com/dev0hq/dev0/internal/app.UpdaterPublicKeyBase64=<base64>"
// When set, Wails v3 enforces fail-closed signature verification on all updates.
var UpdaterPublicKeyBase64 = ""

// UpdateStatus reports the current Wails v3 updater state to the frontend.
type UpdateStatus struct {
	State          string `json:"state"`
	CurrentVersion string `json:"currentVersion"`
	LatestVersion  string `json:"latestVersion,omitempty"`
	Notes          string `json:"notes,omitempty"`
	Available      bool   `json:"available"`
	Signed         bool   `json:"signed"`
	Error          string `json:"error,omitempty"`
}

func (a *App) setCachedUpdateRelease(version, notes string) {
	a.updaterMu.Lock()
	a.latestUpdateVersion = strings.TrimSpace(version)
	a.latestUpdateNotes = notes
	a.updaterMu.Unlock()
}

func (a *App) cachedUpdateRelease() (string, string) {
	a.updaterMu.RLock()
	defer a.updaterMu.RUnlock()
	return a.latestUpdateVersion, a.latestUpdateNotes
}

func decodeReleaseEvent(e *application.CustomEvent) (updater.Release, bool) {
	if e == nil || e.Data == nil {
		return updater.Release{}, false
	}
	if rel, ok := e.Data.(*updater.Release); ok && rel != nil {
		return *rel, true
	}
	if rel, ok := e.Data.(updater.Release); ok {
		return rel, true
	}
	var rel updater.Release
	if raw, err := json.Marshal(e.Data); err == nil {
		if err := json.Unmarshal(raw, &rel); err == nil && rel.Version != "" {
			return rel, true
		}
	}
	return updater.Release{}, false
}

func (a *App) initUpdater(w *application.App) {
	if w == nil || w.Updater == nil {
		return
	}
	provider, err := github.New(github.Config{
		Repository:    "dev0hq/dev0",
		ChecksumAsset: "SHA256SUMS.txt",
	})
	if err != nil {
		a.log("updater", "warn", fmt.Sprintf("github updater init failed: %v", err))
		return
	}
	autoCheck := a.getConfig().AutoCheckUpdates
	cfg := updater.Config{
		CurrentVersion: strings.TrimPrefix(AppVersion, "v"),
		Providers:      []updater.Provider{provider},
		Window:         updater.WindowNone,
	}
	if autoCheck {
		cfg.CheckInterval = updaterCheckInterval
	}
	if keyB64 := strings.TrimSpace(UpdaterPublicKeyBase64); keyB64 != "" {
		rawKey, derr := base64.StdEncoding.DecodeString(keyB64)
		if derr != nil {
			a.log("updater", "warn", fmt.Sprintf("invalid embedded updater public key: %v", derr))
			return
		}
		cfg.PublicKey = rawKey
	}
	if err := w.Updater.Init(cfg); err != nil {
		a.log("updater", "warn", fmt.Sprintf("updater init failed: %v", err))
		return
	}

	w.Event.On(updater.EventUpdateAvailable, func(e *application.CustomEvent) {
		if rel, ok := decodeReleaseEvent(e); ok {
			a.setCachedUpdateRelease(rel.Version, rel.Notes)
			a.log("updater", "info", fmt.Sprintf("update available: %s", rel.Version))
			a.emitEvent("shell:update-available", map[string]any{
				"version": rel.Version,
				"notes":   rel.Notes,
			})
			a.Notify("dev0-alert", "dev0 update available", fmt.Sprintf("Version %s is available.", rel.Version))
		}
	})
	w.Event.On(updater.EventNoUpdate, func(_ *application.CustomEvent) {
		a.setCachedUpdateRelease("", "")
	})
	w.Event.On(updater.EventDownloadProgress, func(e *application.CustomEvent) {
		a.emitEvent("shell:update-progress", e.Data)
	})
	w.Event.On(updater.EventUpdateReady, func(e *application.CustomEvent) {
		a.emitEvent("shell:update-ready", e.Data)
		a.Notify("dev0-alert", "dev0 update ready", "Restart dev0 to finish installing the update.")
	})
	w.Event.On(updater.EventError, func(e *application.CustomEvent) {
		a.emitEvent("shell:update-error", e.Data)
		a.log("updater", "warn", fmt.Sprintf("updater error: %v", e.Data))
	})

	if autoCheck {
		go func() {
			timer := time.NewTimer(8 * time.Second)
			defer timer.Stop()
			select {
			case <-timer.C:
			case <-a.stopCtx.Done():
				return
			}
			_, _ = a.CheckForUpdates()
		}()
	}
}

// GetUpdateStatus returns a snapshot of the built-in Wails v3 updater state.
func (a *App) GetUpdateStatus() UpdateStatus {
	w, _ := a.getWails()
	latestVer, notes := a.cachedUpdateRelease()
	st := UpdateStatus{
		State:          string(updater.StateUnconfigured),
		CurrentVersion: strings.TrimPrefix(AppVersion, "v"),
		LatestVersion:  latestVer,
		Notes:          notes,
		Signed:         strings.TrimSpace(UpdaterPublicKeyBase64) != "",
	}
	if w == nil || w.Updater == nil {
		return st
	}
	st.State = string(w.Updater.State())
	st.Available = w.Updater.State() == updater.StateAvailable
	return st
}

// CheckForUpdates checks GitHub Releases for a newer dev0 version.
func (a *App) CheckForUpdates() (UpdateStatus, error) {
	w, _ := a.getWails()
	st := a.GetUpdateStatus()
	if w == nil || w.Updater == nil {
		return st, fmt.Errorf("updater unavailable")
	}
	ctx, cancel := context.WithTimeout(a.stopCtx, 25*time.Second)
	defer cancel()
	rel, err := w.Updater.Check(ctx)
	if err != nil {
		st.State = string(w.Updater.State())
		st.Error = err.Error()
		return st, err
	}
	st.State = string(w.Updater.State())
	if rel != nil {
		a.setCachedUpdateRelease(rel.Version, rel.Notes)
		st.Available = true
		st.LatestVersion = rel.Version
		st.Notes = rel.Notes
		a.log("updater", "info", fmt.Sprintf("update available: %s", rel.Version))
	} else {
		a.setCachedUpdateRelease("", "")
		st.Available = false
		st.LatestVersion = ""
		st.Notes = ""
		a.log("updater", "ok", "dev0 is up to date")
	}
	return st, nil
}

// InstallUpdate downloads, verifies, and stages the pending update release.
func (a *App) InstallUpdate() error {
	w, _ := a.getWails()
	if w == nil || w.Updater == nil {
		return fmt.Errorf("updater unavailable")
	}
	ctx, cancel := context.WithTimeout(a.stopCtx, 5*time.Minute)
	defer cancel()
	if err := w.Updater.DownloadAndInstall(ctx); err != nil {
		a.log("updater", "err", fmt.Sprintf("update install failed: %v", err))
		return err
	}
	a.log("updater", "ok", "update staged; restart dev0 to apply")
	return nil
}

// RestartToUpdate swaps the staged binary into place and restarts dev0.
func (a *App) RestartToUpdate() error {
	w, _ := a.getWails()
	if w == nil || w.Updater == nil {
		return fmt.Errorf("updater unavailable")
	}
	a.quitting.Store(true)
	return w.Updater.Restart(a.stopCtx)
}
