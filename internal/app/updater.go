package app

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/updater"
	"github.com/wailsapp/wails/v3/pkg/updater/providers/github"
)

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
	cfg := updater.Config{
		CurrentVersion: strings.TrimPrefix(AppVersion, "v"),
		Providers:      []updater.Provider{provider},
		Window:         updater.WindowNone,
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

	w.Event.On(updater.EventDownloadProgress, func(e *application.CustomEvent) {
		a.emitEvent("shell:update-progress", e.Data)
	})
	w.Event.On(updater.EventUpdateReady, func(e *application.CustomEvent) {
		a.emitEvent("shell:update-ready", e.Data)
		a.Notify("dev0-alert", "dev0 update ready", "Restart dev0 to finish installing the update.")
	})
	w.Event.On(updater.EventError, func(e *application.CustomEvent) {
		a.emitEvent("shell:update-error", e.Data)
	})

	if a.getConfig().AutoCheckUpdates {
		go func() {
			time.Sleep(8 * time.Second)
			if st, cerr := a.CheckForUpdates(); cerr == nil && st.Available {
				a.Notify("dev0-alert", "dev0 update available", fmt.Sprintf("Version %s is available.", st.LatestVersion))
			}
		}()
	}
}

// GetUpdateStatus returns a snapshot of the built-in Wails v3 updater state.
func (a *App) GetUpdateStatus() UpdateStatus {
	w, _ := a.getWails()
	st := UpdateStatus{
		State:          string(updater.StateUnconfigured),
		CurrentVersion: strings.TrimPrefix(AppVersion, "v"),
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
		st.Available = true
		st.LatestVersion = rel.Version
		st.Notes = rel.Notes
		a.log("updater", "info", fmt.Sprintf("update available: %s", rel.Version))
	} else {
		st.Available = false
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
