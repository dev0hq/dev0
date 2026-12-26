package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/store"
)

func redactWindowStatePatch(patch daemon.WindowStatePatch) daemon.WindowStatePatch {
	out := patch
	if patch.ActiveWorkspace != nil {
		v := store.Redact(strings.TrimSpace(*patch.ActiveWorkspace))
		out.ActiveWorkspace = &v
	}
	if patch.ActiveOverlay != nil {
		v := store.Redact(strings.TrimSpace(*patch.ActiveOverlay))
		out.ActiveOverlay = &v
	}
	if patch.DetachedPanes != nil {
		cp := make([]daemon.DetachedPaneState, len(*patch.DetachedPanes))
		for i, p := range *patch.DetachedPanes {
			p.Title = store.Redact(p.Title)
			cp[i] = p
		}
		out.DetachedPanes = &cp
	}
	if strings.TrimSpace(out.UpdatedBy) == "" {
		out.UpdatedBy = "main"
	}
	return out
}

// SetWindowSyncState updates WindowSyncHub v2 state (active workspace, overlay, detached panes,
// connection locks) with secret redaction and forwards to dev0d IPC v6 when active.
func (s *ShellAPI) SetWindowSyncState(patch daemon.WindowStatePatch) (daemon.WindowState, error) {
	if s == nil || s.a == nil {
		return daemon.WindowState{}, errors.New("shell unavailable")
	}
	return s.a.SetWindowSyncState(patch)
}

// SetWindowSyncState applies a redacted WindowSyncHub v3 state patch locally and pushes it
// strictly to dev0d IPC v7 (`window.state.push`) when daemon mode is active (zero silent drops).
func (a *App) SetWindowSyncState(patch daemon.WindowStatePatch) (daemon.WindowState, error) {
	clean := redactWindowStatePatch(patch)
	hub := a.ensureWindowHub()
	state, err := hub.SetState(clean)
	if err != nil {
		return daemon.WindowState{}, err
	}
	a.emitEvent("shell:window-state-v2", state)

	if a.IsDaemonModeActive() {
		ctx, cancel := context.WithTimeout(context.Background(), daemon.DefaultDialTimeout)
		defer cancel()
		daemonState, _, callErr := PushDaemonWindowState(ctx, "", clean)
		if callErr != nil {
			a.log("window-sync", "err", fmt.Sprintf("dev0d window.state.push failed: %v", callErr))
			return daemon.WindowState{}, callErr
		}
		return daemonState, nil
	}
	return state, nil
}

// GetWindowSyncState returns the synchronized WindowSyncHub v2 state snapshot.
func (s *ShellAPI) GetWindowSyncState() daemon.WindowState {
	if s == nil || s.a == nil {
		return daemon.WindowState{}
	}
	return s.a.GetWindowSyncState()
}

// GetWindowSyncState queries dev0d IPC v6 when active, falling back to the local WindowSyncHub v2.
func (a *App) GetWindowSyncState() daemon.WindowState {
	if a.IsDaemonModeActive() {
		ctx, cancel := context.WithTimeout(context.Background(), daemon.DefaultDialTimeout)
		defer cancel()
		c := daemon.NewClient("", daemon.DefaultDialTimeout)
		var daemonState daemon.WindowState
		if err := c.Call(ctx, "window.state.get", nil, &daemonState); err == nil {
			return daemonState
		}
	}
	return a.ensureWindowHub().GetState()
}

// AcquireWindowConnectionLock registers active window presence/ownership for a DB, Redis, or SSH connection.
func (s *ShellAPI) AcquireWindowConnectionLock(connID, kind, windowID string, readOnly bool) error {
	if s == nil || s.a == nil {
		return errors.New("shell unavailable")
	}
	return s.a.AcquireWindowConnectionLock(connID, kind, windowID, readOnly)
}

// AcquireWindowConnectionLock coordinates a connection lock through dev0d (`window.lock.acquire`)
// when daemon mode is active, failing closed on any daemon error or conflict.
func (a *App) AcquireWindowConnectionLock(connID, kind, windowID string, readOnly bool) error {
	entry := daemon.ConnectionLockEntry{
		ConnID:   connID,
		Kind:     kind,
		WindowID: windowID,
		ReadOnly: readOnly,
	}
	if a.IsDaemonModeActive() {
		ctx, cancel := context.WithTimeout(context.Background(), daemon.DefaultDialTimeout)
		err := AcquireDaemonWindowLock(ctx, "", entry)
		cancel()
		if err != nil {
			a.log("window-sync", "err", fmt.Sprintf("dev0d window.lock.acquire failed: %v", err))
			return err
		}
	}
	hub := a.ensureWindowHub()
	if err := hub.AcquireConnectionLock(entry); err != nil {
		return err
	}
	a.emitEvent("shell:window-state-v2", hub.GetState())
	return nil
}

// ReleaseWindowConnectionLock releases window presence/ownership for connID.
func (s *ShellAPI) ReleaseWindowConnectionLock(connID, windowID string) bool {
	if s == nil || s.a == nil {
		return false
	}
	return s.a.ReleaseWindowConnectionLock(connID, windowID)
}

// ReleaseWindowConnectionLock releases a connection lock locally and via dev0d (`window.lock.release`) when active.
func (a *App) ReleaseWindowConnectionLock(connID, windowID string) bool {
	released, err := a.ReleaseWindowConnectionLockErr(connID, windowID)
	if err != nil {
		a.log("window-sync", "err", fmt.Sprintf("dev0d window.lock.release failed: %v", err))
	}
	return released
}

// ReleaseWindowConnectionLockErr releases a connection lock locally and via dev0d, propagating any IPC error explicitly.
func (a *App) ReleaseWindowConnectionLockErr(connID, windowID string) (bool, error) {
	hub := a.ensureWindowHub()
	released := hub.ReleaseConnectionLock(connID, windowID)
	var daemonErr error
	if a.IsDaemonModeActive() {
		ctx, cancel := context.WithTimeout(context.Background(), daemon.DefaultDialTimeout)
		daemonReleased, err := ReleaseDaemonWindowLock(ctx, "", connID, windowID)
		cancel()
		if err != nil {
			daemonErr = err
		} else if daemonReleased {
			released = true
		}
	}
	if released {
		a.emitEvent("shell:window-state-v2", hub.GetState())
	}
	return released, daemonErr
}

// HeartbeatWindowConnectionLock extends a WindowSyncHub v3 connection lock lease locally and via dev0d.
func (s *ShellAPI) HeartbeatWindowConnectionLock(connID, windowID string, leaseTTLSeconds int) (daemon.ConnectionLockEntry, error) {
	if s == nil || s.a == nil {
		return daemon.ConnectionLockEntry{}, errors.New("shell unavailable")
	}
	return s.a.HeartbeatWindowConnectionLock(connID, windowID, leaseTTLSeconds)
}

// HeartbeatWindowConnectionLock extends a connection lock lease locally and via dev0d IPC v7 (`window.lock.heartbeat`).
func (a *App) HeartbeatWindowConnectionLock(connID, windowID string, leaseTTLSeconds int) (daemon.ConnectionLockEntry, error) {
	var ttl time.Duration
	if leaseTTLSeconds > 0 {
		ttl = time.Duration(leaseTTLSeconds) * time.Second
	}
	if a.IsDaemonModeActive() {
		ctx, cancel := context.WithTimeout(context.Background(), daemon.DefaultDialTimeout)
		entry, err := HeartbeatDaemonWindowLock(ctx, "", connID, windowID, leaseTTLSeconds)
		cancel()
		if err != nil {
			return daemon.ConnectionLockEntry{}, err
		}
		_, _ = a.ensureWindowHub().HeartbeatConnectionLock(connID, windowID, ttl)
		a.emitEvent("shell:window-state-v2", a.ensureWindowHub().GetState())
		return entry, nil
	}
	hub := a.ensureWindowHub()
	entry, err := hub.HeartbeatConnectionLock(connID, windowID, ttl)
	if err != nil {
		return daemon.ConnectionLockEntry{}, err
	}
	a.emitEvent("shell:window-state-v2", hub.GetState())
	return entry, nil
}

// ListWindowConnectionLocks returns live non-expired connection locks from dev0d or the local hub.
func (s *ShellAPI) ListWindowConnectionLocks() ([]daemon.ConnectionLockEntry, error) {
	if s == nil || s.a == nil {
		return nil, errors.New("shell unavailable")
	}
	return s.a.ListWindowConnectionLocks()
}

// ListWindowConnectionLocks returns live non-expired connection locks, failing explicitly on daemon error.
func (a *App) ListWindowConnectionLocks() ([]daemon.ConnectionLockEntry, error) {
	if a.IsDaemonModeActive() {
		ctx, cancel := context.WithTimeout(context.Background(), daemon.DefaultDialTimeout)
		defer cancel()
		return ListDaemonWindowLocks(ctx, "")
	}
	return a.ensureWindowHub().ListConnectionLocks(time.Now().UTC()), nil
}
