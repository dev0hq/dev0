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
	"os"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/updater"
	"github.com/wailsapp/wails/v3/pkg/updater/providers/endpoint"
	"github.com/wailsapp/wails/v3/pkg/updater/providers/github"
)

const (
	updaterCheckInterval      = 6 * time.Hour
	updaterManifestURL        = "https://github.com/dev0hq/dev0/releases/latest/download/manifest.json"
	updaterReleasesAPIURL     = "https://api.github.com/repos/dev0hq/dev0/releases?per_page=10"
	updaterReleasesPageURL    = "https://github.com/dev0hq/dev0/releases"
	UpdateChannelStable       = config.UpdateChannelStable
	UpdateChannelPrerelease   = config.UpdateChannelPrerelease
	updaterMetadataChannelKey = "dev0.channel"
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
	provider        *dynamicUpdaterProvider
	pendingRelease  *updater.Release
	stagedCoUpdate  *stagedCoUpdateState
	coUpdateFailed  bool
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

func buildSingleUpdaterProvider(channel string, signed bool) (updater.Provider, error) {
	if signed {
		if channel == UpdateChannelPrerelease {
			return newPrereleaseManifestProvider(updaterReleasesAPIURL, nil), nil
		}
		return endpoint.New(endpoint.Config{
			URL:     updaterManifestURL,
			Channel: UpdateChannelStable,
		})
	}
	return github.New(github.Config{
		Repository:    "dev0hq/dev0",
		ChecksumAsset: "SHA256SUMS.txt",
		Prerelease:    channel == UpdateChannelPrerelease,
	})
}

func buildUpdaterConfig(currentVersion string, autoCheck bool, keyB64 string) (updater.Config, error) {
	return buildUpdaterConfigWithChannel(currentVersion, autoCheck, keyB64, UpdateChannelStable)
}

func buildUpdaterConfigWithChannel(currentVersion string, autoCheck bool, keyB64, channel string) (updater.Config, error) {
	cfg, _, err := buildUpdaterConfigAndProvider(currentVersion, autoCheck, keyB64, channel)
	return cfg, err
}

func buildUpdaterConfigAndProvider(currentVersion string, autoCheck bool, keyB64, channel string) (updater.Config, *dynamicUpdaterProvider, error) {
	normChannel, err := normalizeUpdateChannel(channel)
	if err != nil {
		return updater.Config{}, nil, err
	}
	pubKey, err := decodeUpdaterPublicKey(keyB64)
	if err != nil {
		return updater.Config{}, nil, fmt.Errorf("invalid embedded updater public key: %w", err)
	}
	if len(pubKey) == 0 && strings.TrimSpace(keyB64) != "" {
		return updater.Config{}, nil, errors.New("embedded updater public key decoded to empty bytes")
	}

	signed := len(pubKey) > 0
	providerName := "github"
	if signed {
		providerName = "endpoint"
	}
	dyn, err := newDynamicUpdaterProvider(providerName, normChannel, func(ch string) (updater.Provider, error) {
		return buildSingleUpdaterProvider(ch, signed)
	})
	if err != nil {
		return updater.Config{}, nil, fmt.Errorf("updater provider init failed: %w", err)
	}

	cfg := updater.Config{
		CurrentVersion: strings.TrimPrefix(currentVersion, "v"),
		Providers:      []updater.Provider{dyn},
		PublicKey:      pubKey,
		Channel:        normChannel,
		Window:         updater.WindowNone,
	}
	if autoCheck {
		cfg.CheckInterval = updaterCheckInterval
	}
	return cfg, dyn, nil
}

func (a *App) initUpdater(w *application.App) {
	if w == nil || w.Updater == nil {
		return
	}
	appCfg := a.getConfig()
	normCh, chErr := normalizeUpdateChannel(appCfg.UpdateChannel)
	if chErr != nil {
		normCh = UpdateChannelStable
	}
	rt := a.updaterRuntime()
	updaterStateMu.Lock()
	rt.channel = normCh
	updaterStateMu.Unlock()

	cfg, dyn, err := buildUpdaterConfigAndProvider(AppVersion, appCfg.AutoCheckUpdates, UpdaterPublicKeyBase64, normCh)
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
	updaterStateMu.Lock()
	rt.provider = dyn
	updaterStateMu.Unlock()

	w.Event.On(updater.EventUpdateAvailable, func(e *application.CustomEvent) {
		if rel, ok := decodeReleaseEvent(e); ok {
			a.clearUpdaterError()
			a.setPendingUpdateRelease(&rel)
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
		a.setPendingUpdateRelease(nil)
		a.setCachedUpdateRelease("", "")
	})
	w.Event.On(updater.EventDownloadProgress, func(e *application.CustomEvent) {
		a.emitEvent("shell:update-progress", normalizeUpdateProgressEvent(e.Data))
	})
	w.Event.On(updater.EventUpdateReady, func(e *application.CustomEvent) {
		a.clearUpdaterError()
		if rel, ok := decodeReleaseEvent(e); ok {
			a.setPendingUpdateRelease(&rel)
		}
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

	if appCfg.AutoCheckUpdates {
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

// SetUpdateChannel hot-switches the active update channel ("stable" or "prerelease")
// and persists desktop.updateChannel in config.json.
func (a *App) SetUpdateChannel(channel string) (UpdateStatus, error) {
	normChannel, err := normalizeUpdateChannel(channel)
	if err != nil {
		return a.GetUpdateStatus(), err
	}
	rt := a.updaterRuntime()
	updaterStateMu.Lock()
	dyn := rt.provider
	updaterStateMu.Unlock()

	if dyn != nil {
		if err := dyn.SetChannel(normChannel); err != nil {
			sigFailed, hint := classifyUpdateError(err.Error())
			a.setUpdaterError(err.Error(), sigFailed, hint)
			return a.GetUpdateStatus(), err
		}
	} else if w, _ := a.getWails(); w != nil && w.Updater != nil {
		cfg, newDyn, cfgErr := buildUpdaterConfigAndProvider(AppVersion, a.getConfig().AutoCheckUpdates, UpdaterPublicKeyBase64, normChannel)
		if cfgErr != nil {
			sigFailed, hint := classifyUpdateError(cfgErr.Error())
			a.setUpdaterError(cfgErr.Error(), sigFailed, hint)
			return a.GetUpdateStatus(), cfgErr
		}
		if initErr := w.Updater.Init(cfg); initErr != nil {
			sigFailed, hint := classifyUpdateError(initErr.Error())
			a.setUpdaterError(initErr.Error(), sigFailed, hint)
			return a.GetUpdateStatus(), initErr
		}
		updaterStateMu.Lock()
		rt.provider = newDyn
		updaterStateMu.Unlock()
	}

	updaterStateMu.Lock()
	rt.channel = normChannel
	updaterStateMu.Unlock()
	a.setPendingUpdateRelease(nil)
	a.setCachedUpdateRelease("", "")
	a.clearUpdaterError()

	if a.paths.ConfigFile != "" {
		cfg := a.getConfig()
		cfg.UpdateChannel = normChannel
		if err := config.Save(a.paths, cfg); err != nil {
			if a.logBuf != nil {
				a.log("updater", "warn", fmt.Sprintf("failed to persist update channel: %v", err))
			}
			return a.GetUpdateStatus(), err
		}
		a.setConfig(cfg)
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
		a.setPendingUpdateRelease(rel)
		a.setCachedUpdateRelease(rel.Version, rel.Notes)
		st.Available = true
		st.LatestVersion = rel.Version
		st.Notes = rel.Notes
		a.log("updater", "info", fmt.Sprintf("update available: %s", rel.Version))
	} else {
		a.setPendingUpdateRelease(nil)
		a.setCachedUpdateRelease("", "")
		st.Available = false
		st.LatestVersion = ""
		st.Notes = ""
		a.log("updater", "ok", "dev0 is up to date")
	}
	return st, nil
}

// InstallUpdate downloads, verifies, and stages the pending update release,
// including the paired dev0d binary when manifest.json advertises metadata.coUpdate.
func (a *App) InstallUpdate() error {
	w, _ := a.getWails()
	if w == nil || w.Updater == nil {
		return fmt.Errorf("updater unavailable")
	}
	baseCtx := a.stopCtx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(baseCtx, 5*time.Minute)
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
	if err := a.stageCoUpdateForPending(ctx, w.Updater.DownloadedPath(), nil, false); err != nil {
		a.clearStagedCoUpdate()
		a.setCoUpdateFailed(true)
		sigFailed, hint := classifyUpdateError(err.Error())
		a.setUpdaterError(err.Error(), sigFailed, hint)
		a.emitEvent("shell:update-error", map[string]any{
			"error":           err.Error(),
			"signatureFailed": sigFailed,
			"recoveryHint":    hint,
		})
		a.log("updater", "err", fmt.Sprintf("co-update staging failed: %v", err))
		return err
	}
	a.setCoUpdateFailed(false)
	a.clearUpdaterError()
	a.log("updater", "ok", "update staged; restart dev0 to apply")
	return nil
}

// RestartToUpdate gracefully stops dev0d when active, runs ApplyCoUpdate for paired
// signed dev0 + dev0d updates (falling back to app-only restart when no coUpdate
// entry is staged), and restarts dev0.
func (a *App) RestartToUpdate() error {
	w, _ := a.getWails()
	if w == nil || w.Updater == nil {
		return fmt.Errorf("updater unavailable")
	}
	if a.isCoUpdateFailed() {
		return errors.New("refusing restart: paired dev0d co-update verification failed; check for updates again")
	}
	baseCtx := a.stopCtx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	daemonEnabled := a.getConfig().Daemon.Enabled
	fallbackRestart := func() error {
		a.quitting.Store(true)
		if err := w.Updater.Restart(baseCtx); err != nil {
			a.quitting.Store(false)
			return err
		}
		return nil
	}
	if staged := a.getStagedCoUpdate(); staged != nil {
		exePath, err := os.Executable()
		if err != nil {
			return fmt.Errorf("resolve executable for co-update: %w", err)
		}
		var ops CoUpdateOps
		if daemonEnabled {
			ops = DefaultCoUpdateOps("")
		} else {
			ops = CoUpdateOps{
				ShutdownDaemon: func(ctx context.Context) error {
					return stopDaemonGracefully(ctx, "", defaultCoUpdateShutdown)
				},
			}
		}
		return a.applyStagedCoUpdateOrFallback(baseCtx, exePath, w.Updater.DownloadedPath(), ops, fallbackRestart)
	}
	if daemonEnabled {
		if err := stopDaemonGracefully(baseCtx, "", defaultCoUpdateShutdown); err != nil && a.logBuf != nil {
			a.log("updater", "warn", fmt.Sprintf("dev0d stop before update warning: %v", err))
		}
	}
	// Never opportunistically swap an unverified sibling dev0d binary from the download directory.
	return fallbackRestart()
}

// SetUpdateChannel switches the active update channel (exposed on ShellAPI).
func (s *ShellAPI) SetUpdateChannel(channel string) (UpdateStatus, error) {
	return s.a.SetUpdateChannel(channel)
}
