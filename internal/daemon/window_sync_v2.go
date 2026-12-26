package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	maxDetachedPanes   = 64
	maxConnectionLocks = 64
)

// DetachedPaneState tracks a popped-out module pane synchronized across dev0 windows.
type DetachedPaneState struct {
	PaneID   string `json:"paneId"`
	WindowID string `json:"windowId,omitempty"`
	ModuleID string `json:"moduleId"`
	TargetID string `json:"targetId,omitempty"`
	Title    string `json:"title,omitempty"`
}

// ConnectionLockEntry records active presence/ownership of a DB, Redis, or SSH connection by a window.
type ConnectionLockEntry struct {
	ConnID   string `json:"connId"`
	Kind     string `json:"kind"` // db | redis | ssh
	WindowID string `json:"windowId"`
	LockedAt string `json:"lockedAt,omitempty"`
	ReadOnly bool   `json:"readOnly,omitempty"`
}

// WindowState is the synchronized multi-window presence snapshot held by WindowSyncHub v2.
type WindowState struct {
	ActiveWorkspace string                `json:"activeWorkspace,omitempty"`
	ActiveOverlay   string                `json:"activeOverlay,omitempty"`
	DetachedPanes   []DetachedPaneState   `json:"detachedPanes,omitempty"`
	ConnectionLocks []ConnectionLockEntry `json:"connectionLocks,omitempty"`
	Version         uint64                `json:"version"`
	UpdatedAt       string                `json:"updatedAt,omitempty"`
	UpdatedBy       string                `json:"updatedBy,omitempty"`
}

// WindowStatePatch applies partial updates to WindowSyncHub v2 state.
type WindowStatePatch struct {
	ActiveWorkspace *string                `json:"activeWorkspace,omitempty"`
	ActiveOverlay   *string                `json:"activeOverlay,omitempty"`
	DetachedPanes   *[]DetachedPaneState   `json:"detachedPanes,omitempty"`
	ConnectionLocks *[]ConnectionLockEntry `json:"connectionLocks,omitempty"`
	UpdatedBy       string                 `json:"updatedBy,omitempty"`
}

type windowStateStore struct {
	mu    sync.RWMutex
	state WindowState
}

func (h *WindowSyncHub) stateStore() *windowStateStore {
	h.stateInit.Do(func() {
		h.state = &windowStateStore{}
	})
	return h.state
}

func validateDetachedPanes(panes []DetachedPaneState) ([]DetachedPaneState, error) {
	if len(panes) > maxDetachedPanes {
		return nil, fmt.Errorf("too many detached panes (max %d)", maxDetachedPanes)
	}
	out := make([]DetachedPaneState, 0, len(panes))
	for _, p := range panes {
		pid := strings.TrimSpace(p.PaneID)
		mid := strings.TrimSpace(p.ModuleID)
		if !validSyncWindowIDRe.MatchString(pid) {
			return nil, fmt.Errorf("invalid paneId %q", p.PaneID)
		}
		if mid == "" || hasControlChars(mid) || hasControlChars(p.TargetID) || hasControlChars(p.Title) || hasControlChars(p.WindowID) {
			return nil, fmt.Errorf("invalid detached pane metadata for %q", pid)
		}
		out = append(out, DetachedPaneState{
			PaneID:   pid,
			WindowID: strings.TrimSpace(p.WindowID),
			ModuleID: mid,
			TargetID: strings.TrimSpace(p.TargetID),
			Title:    strings.TrimSpace(p.Title),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PaneID < out[j].PaneID })
	return out, nil
}

func validateConnectionLocks(locks []ConnectionLockEntry) ([]ConnectionLockEntry, error) {
	if len(locks) > maxConnectionLocks {
		return nil, fmt.Errorf("too many connection locks (max %d)", maxConnectionLocks)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	out := make([]ConnectionLockEntry, 0, len(locks))
	for _, l := range locks {
		cid := strings.TrimSpace(l.ConnID)
		wid := strings.TrimSpace(l.WindowID)
		kind := strings.ToLower(strings.TrimSpace(l.Kind))
		if cid == "" || hasControlChars(cid) || !validSyncWindowIDRe.MatchString(wid) {
			return nil, fmt.Errorf("invalid connection lock entry for connId=%q windowId=%q", l.ConnID, l.WindowID)
		}
		switch kind {
		case "db", "redis", "ssh":
		default:
			return nil, fmt.Errorf("invalid connection lock kind %q (use db, redis, or ssh)", l.Kind)
		}
		ts := strings.TrimSpace(l.LockedAt)
		if ts == "" {
			ts = now
		}
		out = append(out, ConnectionLockEntry{
			ConnID:   cid,
			Kind:     kind,
			WindowID: wid,
			LockedAt: ts,
			ReadOnly: l.ReadOnly,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ConnID != out[j].ConnID {
			return out[i].ConnID < out[j].ConnID
		}
		return out[i].WindowID < out[j].WindowID
	})
	return out, nil
}

func cloneWindowState(s WindowState) WindowState {
	out := s
	out.DetachedPanes = slices.Clone(s.DetachedPanes)
	out.ConnectionLocks = slices.Clone(s.ConnectionLocks)
	return out
}

// GetState returns a cloned snapshot of the WindowSyncHub v2 synchronized state.
func (h *WindowSyncHub) GetState() WindowState {
	st := h.stateStore()
	st.mu.RLock()
	defer st.mu.RUnlock()
	return cloneWindowState(st.state)
}

// SetState validates and applies a partial update to WindowSyncHub v2 state.
func (h *WindowSyncHub) SetState(patch WindowStatePatch) (WindowState, error) {
	if hasControlChars(patch.UpdatedBy) {
		return WindowState{}, errors.New("window state updatedBy contains control characters")
	}
	var (
		panes []DetachedPaneState
		locks []ConnectionLockEntry
		err   error
	)
	if patch.ActiveWorkspace != nil && hasControlChars(*patch.ActiveWorkspace) {
		return WindowState{}, errors.New("activeWorkspace contains control characters")
	}
	if patch.ActiveOverlay != nil && hasControlChars(*patch.ActiveOverlay) {
		return WindowState{}, errors.New("activeOverlay contains control characters")
	}
	if patch.DetachedPanes != nil {
		panes, err = validateDetachedPanes(*patch.DetachedPanes)
		if err != nil {
			return WindowState{}, err
		}
	}
	if patch.ConnectionLocks != nil {
		locks, err = validateConnectionLocks(*patch.ConnectionLocks)
		if err != nil {
			return WindowState{}, err
		}
	}

	st := h.stateStore()
	st.mu.Lock()
	if patch.ActiveWorkspace != nil {
		st.state.ActiveWorkspace = strings.TrimSpace(*patch.ActiveWorkspace)
	}
	if patch.ActiveOverlay != nil {
		st.state.ActiveOverlay = strings.TrimSpace(*patch.ActiveOverlay)
	}
	if patch.DetachedPanes != nil {
		st.state.DetachedPanes = panes
	}
	if patch.ConnectionLocks != nil {
		st.state.ConnectionLocks = locks
	}
	st.state.Version++
	st.state.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	st.state.UpdatedBy = strings.TrimSpace(patch.UpdatedBy)
	out := cloneWindowState(st.state)
	st.mu.Unlock()
	return out, nil
}

// AcquireConnectionLock records connection presence for windowID, returning an error if another
// window already holds an exclusive (non-read-only) lock on the same connID.
func (h *WindowSyncHub) AcquireConnectionLock(entry ConnectionLockEntry) error {
	validated, err := validateConnectionLocks([]ConnectionLockEntry{entry})
	if err != nil {
		return err
	}
	rec := validated[0]
	st := h.stateStore()
	st.mu.Lock()
	defer st.mu.Unlock()

	for i, existing := range st.state.ConnectionLocks {
		if existing.ConnID == rec.ConnID {
			if existing.WindowID == rec.WindowID {
				st.state.ConnectionLocks[i] = rec
				st.state.Version++
				st.state.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
				st.state.UpdatedBy = rec.WindowID
				return nil
			}
			if !existing.ReadOnly && !rec.ReadOnly {
				return fmt.Errorf("connection %q is already locked by window %q", rec.ConnID, existing.WindowID)
			}
		}
	}
	if len(st.state.ConnectionLocks) >= maxConnectionLocks {
		return fmt.Errorf("too many connection locks (max %d)", maxConnectionLocks)
	}
	st.state.ConnectionLocks = append(st.state.ConnectionLocks, rec)
	sort.Slice(st.state.ConnectionLocks, func(i, j int) bool {
		if st.state.ConnectionLocks[i].ConnID != st.state.ConnectionLocks[j].ConnID {
			return st.state.ConnectionLocks[i].ConnID < st.state.ConnectionLocks[j].ConnID
		}
		return st.state.ConnectionLocks[i].WindowID < st.state.ConnectionLocks[j].WindowID
	})
	st.state.Version++
	st.state.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	st.state.UpdatedBy = rec.WindowID
	return nil
}

// ReleaseConnectionLock removes a window's lock entry for connID.
func (h *WindowSyncHub) ReleaseConnectionLock(connID, windowID string) bool {
	cid := strings.TrimSpace(connID)
	wid := strings.TrimSpace(windowID)
	st := h.stateStore()
	st.mu.Lock()
	defer st.mu.Unlock()

	for i, existing := range st.state.ConnectionLocks {
		if existing.ConnID == cid && existing.WindowID == wid {
			st.state.ConnectionLocks = append(st.state.ConnectionLocks[:i], st.state.ConnectionLocks[i+1:]...)
			st.state.Version++
			st.state.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
			st.state.UpdatedBy = wid
			return true
		}
	}
	return false
}

// RegisterWindowLockHandlers registers window.lock.acquire and window.lock.release on s so
// cross-window DB/Redis/SSH connection presence locks are coordinated by dev0d.
func RegisterWindowLockHandlers(s *Server, hub *WindowSyncHub) error {
	if s == nil {
		return errors.New("daemon server cannot be nil")
	}
	if hub == nil {
		return nil
	}
	if err := s.Register("window.lock.acquire", func(_ context.Context, params json.RawMessage) (any, error) {
		var entry ConnectionLockEntry
		if len(params) == 0 || json.Unmarshal(params, &entry) != nil {
			return nil, errors.New("invalid window.lock.acquire params")
		}
		if err := hub.AcquireConnectionLock(entry); err != nil {
			return nil, err
		}
		_ = s.Publish("window.state", hub.GetState())
		return map[string]any{
			"locked":   true,
			"connId":   strings.TrimSpace(entry.ConnID),
			"windowId": strings.TrimSpace(entry.WindowID),
		}, nil
	}); err != nil {
		return err
	}
	return s.Register("window.lock.release", func(_ context.Context, params json.RawMessage) (any, error) {
		var req struct {
			ConnID   string `json:"connId"`
			WindowID string `json:"windowId"`
		}
		if len(params) == 0 || json.Unmarshal(params, &req) != nil || strings.TrimSpace(req.ConnID) == "" || strings.TrimSpace(req.WindowID) == "" {
			return nil, errors.New("connId and windowId are required")
		}
		released := hub.ReleaseConnectionLock(req.ConnID, req.WindowID)
		if released {
			_ = s.Publish("window.state", hub.GetState())
		}
		return map[string]any{
			"released": released,
			"connId":   strings.TrimSpace(req.ConnID),
			"windowId": strings.TrimSpace(req.WindowID),
		}, nil
	})
}
