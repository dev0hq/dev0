package app

import (
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/updater"
	"github.com/wailsapp/wails/v3/pkg/updater/providers/endpoint"
	"github.com/wailsapp/wails/v3/pkg/updater/providers/github"
)

const (
	updaterCheckInterval    = 6 * time.Hour
	updaterManifestURL      = "https://github.com/dev0hq/dev0/releases/latest/download/manifest.json"
	updaterReleasesPageURL  = "https://github.com/dev0hq/dev0/releases"
	UpdateChannelStable     = "stable"
	UpdateChannelPrerelease = "prerelease"
)

// UpdaterPublicKeyBase64 can be injected at release build time via:
// -ldflags "-X github.com/dev0hq/dev0/internal/app.UpdaterPublicKeyBase64=<base64>"
// When set, Wails v3 enforces fail-closed signature verification on all updates.
var UpdaterPublicKeyBase64 = ""

type updaterRuntimeState struct {
	channel         string
	lastErr         string
	signatureFailed bool
	recoveryHint    string
}

var (
	updaterStateMu  sync.Mutex
	updaterStateMap = make(map[*App]*updaterRuntimeState)
)

func (a *App) updaterRuntime() *updaterRuntimeState {
	updaterStateMu.Lock()
	defer updaterStateMu.Unlock()
	if a == nil {
		return &updaterRuntimeState{channel: UpdateChannelStable}
	}
	st, ok := updaterStateMap[a]
	if !ok {
		st = &updaterRuntimeState{channel: UpdateChannelStable}
		updaterStateMap[a] = st
	}
	return st
}

func (a *App) updaterChannel() string {
	updaterStateMu.Lock()
	defer updaterStateMu.Unlock()
	if a == nil {
		return UpdateChannelStable
	}
	if st, ok := updaterStateMap[a]; ok && st.channel != "" {
		return st.channel
	}
	return UpdateChannelStable
}

func (a *App) setUpdaterError(msg string, sigFailed bool, hint string) {
	st := a.updaterRuntime()
	updaterStateMu.Lock()
	st.lastErr = strings.TrimSpace(msg)
	st.signatureFailed = sigFailed
	st.recoveryHint = strings.TrimSpace(hint)
	updaterStateMu.Unlock()
}

func (a *App) clearUpdaterError() {
	st := a.updaterRuntime()
	updaterStateMu.Lock()
	st.lastErr = ""
	st.signatureFailed = false
	st.recoveryHint = ""
	updaterStateMu.Unlock()
}

func (a *App) getUpdaterError() (string, bool, string) {
	updaterStateMu.Lock()
	defer updaterStateMu.Unlock()
	if a == nil {
		return "", false, ""
	}
	st, ok := updaterStateMap[a]
	if !ok {
		return "", false, ""
	}
	return st.lastErr, st.signatureFailed, st.recoveryHint
}

// normalizeUpdateChannel validates and normalizes the requested release channel.
func normalizeUpdateChannel(channel string) (string, error) {
	clean := strings.ToLower(strings.TrimSpace(channel))
	if clean == "" || clean == UpdateChannelStable {
		return UpdateChannelStable, nil
	}
	if clean == UpdateChannelPrerelease {
		return UpdateChannelPrerelease, nil
	}
	return "", fmt.Errorf("unsupported update channel %q (expected %q or %q)", channel, UpdateChannelStable, UpdateChannelPrerelease)
}

// classifyUpdateError detects signature/checksum/key verification failures and returns actionable
// fail-closed recovery guidance telling users not to install unverified artifacts.
func classifyUpdateError(msg string) (bool, string) {
	low := strings.ToLower(strings.TrimSpace(msg))
	if low == "" {
		return false, ""
	}
	for _, needle := range []string{
		"signature", "verify", "verification", "ed25519",
		"checksum", "digest", "tamper", "public key", "sha-256", "sha-512", "sha256", "sha512",
	} {
		if strings.Contains(low, needle) {
			return true, "Do not install this unverified update. Verify the SHA-256/SHA-512 checksum against the official release page, or download manually from " + updaterReleasesPageURL
		}
	}
	return false, ""
}

// UpdateStatus reports the current Wails v3 updater state to the frontend.
type UpdateStatus struct {
	State           string `json:"state"`
	CurrentVersion  string `json:"currentVersion"`
	LatestVersion   string `json:"latestVersion,omitempty"`
	Notes           string `json:"notes,omitempty"`
	Channel         string `json:"channel"`
	Available       bool   `json:"available"`
	Signed          bool   `json:"signed"`
	SignatureFailed bool   `json:"signatureFailed,omitempty"`
	RecoveryHint    string `json:"recoveryHint,omitempty"`
	Error           string `json:"error,omitempty"`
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

func normalizeUpdateProgressEvent(data any) map[string]any {
	var p updater.Progress
	switch v := data.(type) {
	case updater.Progress:
		p = v
	case *updater.Progress:
		if v != nil {
			p = *v
		}
	default:
		if raw, err := json.Marshal(data); err == nil {
			_ = json.Unmarshal(raw, &p)
		}
	}
	pct := 0.0
	if p.Total > 0 && p.Written >= 0 {
		pct = float64(p.Written) * 100.0 / float64(p.Total)
		if pct > 100 {
			pct = 100
		}
	}
	return map[string]any{
		"written":  p.Written,
		"total":    p.Total,
		"rate":     p.Rate,
		"percent":  pct,
		"provider": p.Provider,
	}
}

func extractUpdaterErrorMessage(data any) string {
	switch v := data.(type) {
	case updater.ErrorInfo:
		if v.Stage != "" {
			return fmt.Sprintf("%s: %s", v.Stage, v.Message)
		}
		return v.Message
	case *updater.ErrorInfo:
		if v == nil {
			return ""
		}
		if v.Stage != "" {
			return fmt.Sprintf("%s: %s", v.Stage, v.Message)
		}
		return v.Message
	case error:
		return v.Error()
	default:
		return fmt.Sprintf("%v", data)
	}
}

// decodeUpdaterPublicKey validates a base64-encoded Ed25519 public key (raw
// 32-byte key or PKIX DER/PEM). Empty input returns (nil, nil), indicating an
// unsigned checksum-only build. Any non-empty invalid input returns an error so
// callers fail closed instead of downgrading to unsigned updates.
func decodeUpdaterPublicKey(keyB64 string) ([]byte, error) {
	trimmed := strings.TrimSpace(keyB64)
	if trimmed == "" {
		return nil, nil
	}
	raw, err := base64.StdEncoding.DecodeString(trimmed)
	if err != nil {
		return nil, fmt.Errorf("invalid base64: %w", err)
	}
	if len(raw) == ed25519.PublicKeySize {
		return raw, nil
	}
	der := raw
	if block, _ := pem.Decode(raw); block != nil {
		der = block.Bytes
	}
	pubAny, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return nil, fmt.Errorf("expected 32-byte Ed25519 key or PKIX DER/PEM: %w", err)
	}
	pub, ok := pubAny.(ed25519.PublicKey)
	if !ok {
		return nil, fmt.Errorf("expected Ed25519 public key, got %T", pubAny)
	}
	return []byte(pub), nil
}

func buildUpdaterConfig(currentVersion string, autoCheck bool, keyB64 string) (updater.Config, error) {
	return buildUpdaterConfigWithChannel(currentVersion, autoCheck, keyB64, UpdateChannelStable)
}

func buildUpdaterConfigWithChannel(currentVersion string, autoCheck bool, keyB64, channel string) (updater.Config, error) {
	normChannel, err := normalizeUpdateChannel(channel)
	if err != nil {
		return updater.Config{}, err
	}
	pubKey, err := decodeUpdaterPublicKey(keyB64)
	if err != nil {
		return updater.Config{}, fmt.Errorf("invalid embedded updater public key: %w", err)
	}
	if len(pubKey) == 0 && strings.TrimSpace(keyB64) != "" {
		return updater.Config{}, errors.New("embedded updater public key decoded to empty bytes")
	}

	var provider updater.Provider
	if len(pubKey) > 0 {
		// Use Wails v3.1.0's Update Manifest endpoint provider when a public key
		// is pinned: providers/github only parses SHA256SUMS.txt and never populates
		// Verification.Signature, which fails closed when Config.PublicKey is set.
		provider, err = endpoint.New(endpoint.Config{
			URL:     updaterManifestURL,
			Channel: normChannel,
		})
		if err != nil {
			return updater.Config{}, fmt.Errorf("endpoint updater init failed: %w", err)
		}
	} else {
		provider, err = github.New(github.Config{
			Repository:    "dev0hq/dev0",
			ChecksumAsset: "SHA256SUMS.txt",
			Prerelease:    normChannel == UpdateChannelPrerelease,
		})
		if err != nil {
			return updater.Config{}, fmt.Errorf("github updater init failed: %w", err)
		}
	}

	cfg := updater.Config{
		CurrentVersion: strings.TrimPrefix(currentVersion, "v"),
		Providers:      []updater.Provider{provider},
		PublicKey:      pubKey,
		Channel:        normChannel,
		Window:         updater.WindowNone,
	}
	if autoCheck {
		cfg.CheckInterval = updaterCheckInterval
	}
	return cfg, nil
}

func (a *App) initUpdater(w *application.App) {
	if w == nil || w.Updater == nil {
		return
	}
	autoCheck := a.getConfig().AutoCheckUpdates
	cfg, err := buildUpdaterConfigWithChannel(AppVersion, autoCheck, UpdaterPublicKeyBase64, a.updaterChannel())
	if err != nil {
		sigFailed, hint := classifyUpdateError(err.Error())
		a.setUpdaterError(err.Error(), sigFailed, hint)
		if a.logBuf != nil {
			a.log("updater", "warn", err.Error())
		}
		return
	}
	if err := w.Updater.Init(cfg); err != nil {
		sigFailed, hint := classifyUpdateError(err.Error())
		a.setUpdaterError(fmt.Sprintf("updater init failed: %v", err), sigFailed, hint)
		if a.logBuf != nil {
			a.log("updater", "warn", fmt.Sprintf("updater init failed: %v", err))
		}
		return
	}

	w.Event.On(updater.EventUpdateAvailable, func(e *application.CustomEvent) {
		if rel, ok := decodeReleaseEvent(e); ok {
			a.clearUpdaterError()
			a.setCachedUpdateRelease(rel.Version, rel.Notes)
			a.log("updater", "info", fmt.Sprintf("update available: %s", rel.Version))
			a.emitEvent("shell:update-available", map[string]any{
				"version": rel.Version,
				"notes":   rel.Notes,
				"channel": a.updaterChannel(),
			})
			a.Notify("dev0-alert", "dev0 update available", fmt.Sprintf("Version %s is available.", rel.Version))
		}
	})
	w.Event.On(updater.EventNoUpdate, func(_ *application.CustomEvent) {
		a.clearUpdaterError()
		a.setCachedUpdateRelease("", "")
	})
	w.Event.On(updater.EventDownloadProgress, func(e *application.CustomEvent) {
		a.emitEvent("shell:update-progress", normalizeUpdateProgressEvent(e.Data))
	})
	w.Event.On(updater.EventUpdateReady, func(e *application.CustomEvent) {
		a.clearUpdaterError()
		a.emitEvent("shell:update-ready", e.Data)
		a.Notify("dev0-alert", "dev0 update ready", "Restart dev0 to finish installing the update.")
	})
	w.Event.On(updater.EventError, func(e *application.CustomEvent) {
		msg := extractUpdaterErrorMessage(e.Data)
		sigFailed, hint := classifyUpdateError(msg)
		a.setUpdaterError(msg, sigFailed, hint)
		a.emitEvent("shell:update-error", map[string]any{
			"error":           msg,
			"signatureFailed": sigFailed,
			"recoveryHint":    hint,
		})
		a.log("updater", "warn", fmt.Sprintf("updater error: %s", msg))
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
	lastErr, sigFailed, hint := a.getUpdaterError()
	pubKey, keyErr := decodeUpdaterPublicKey(UpdaterPublicKeyBase64)
	st := UpdateStatus{
		State:           string(updater.StateUnconfigured),
		CurrentVersion:  strings.TrimPrefix(AppVersion, "v"),
		LatestVersion:   latestVer,
		Notes:           notes,
		Channel:         a.updaterChannel(),
		Signed:          keyErr == nil && len(pubKey) > 0,
		Error:           lastErr,
		SignatureFailed: sigFailed,
		RecoveryHint:    hint,
	}
	if keyErr != nil {
		st.Error = fmt.Sprintf("invalid embedded updater public key: %v", keyErr)
		st.SignatureFailed, st.RecoveryHint = classifyUpdateError(st.Error)
	}
	if w == nil || w.Updater == nil {
		return st
	}
	st.State = string(w.Updater.State())
	st.Available = w.Updater.State() == updater.StateAvailable
	return st
}

// SetUpdateChannel switches the active update channel ("stable" or "prerelease").
func (a *App) SetUpdateChannel(channel string) (UpdateStatus, error) {
	normChannel, err := normalizeUpdateChannel(channel)
	if err != nil {
		return a.GetUpdateStatus(), err
	}
	rt := a.updaterRuntime()
	updaterStateMu.Lock()
	rt.channel = normChannel
	updaterStateMu.Unlock()
	a.setCachedUpdateRelease("", "")
	a.clearUpdaterError()
	if w, _ := a.getWails(); w != nil && w.Updater != nil {
		cfg, cfgErr := buildUpdaterConfigWithChannel(AppVersion, a.getConfig().AutoCheckUpdates, UpdaterPublicKeyBase64, normChannel)
		if cfgErr != nil {
			sigFailed, hint := classifyUpdateError(cfgErr.Error())
			a.setUpdaterError(cfgErr.Error(), sigFailed, hint)
			return a.GetUpdateStatus(), cfgErr
		}
		if initErr := w.Updater.Init(cfg); initErr != nil && !errors.Is(initErr, updater.ErrAlreadyConfigured) {
			sigFailed, hint := classifyUpdateError(initErr.Error())
			a.setUpdaterError(initErr.Error(), sigFailed, hint)
			return a.GetUpdateStatus(), initErr
		}
	}
	if a.logBuf != nil {
		a.log("updater", "info", fmt.Sprintf("switched update channel to %s", normChannel))
	}
	return a.GetUpdateStatus(), nil
}

// CheckForUpdates checks GitHub Releases for a newer dev0 version on the selected channel.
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
		sigFailed, hint := classifyUpdateError(err.Error())
		a.setUpdaterError(err.Error(), sigFailed, hint)
		st.State = string(w.Updater.State())
		st.Error = err.Error()
		st.SignatureFailed = sigFailed
		st.RecoveryHint = hint
		return st, err
	}
	a.clearUpdaterError()
	st.State = string(w.Updater.State())
	st.Error = ""
	st.SignatureFailed = false
	st.RecoveryHint = ""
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
		sigFailed, hint := classifyUpdateError(err.Error())
		a.setUpdaterError(err.Error(), sigFailed, hint)
		a.emitEvent("shell:update-error", map[string]any{
			"error":           err.Error(),
			"signatureFailed": sigFailed,
			"recoveryHint":    hint,
		})
		a.log("updater", "err", fmt.Sprintf("update install failed: %v", err))
		return err
	}
	a.clearUpdaterError()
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

// SetUpdateChannel switches the active update channel (exposed on ShellAPI).
func (s *ShellAPI) SetUpdateChannel(channel string) (UpdateStatus, error) {
	return s.a.SetUpdateChannel(channel)
}
