package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
)

const (
	// DefaultWindowLockTTL is the default lease duration for WindowSyncHub v3 connection locks.
	DefaultWindowLockTTL = 30 * time.Second
	// MinWindowLockTTL is the shortest permitted lock lease duration.
	MinWindowLockTTL = 5 * time.Second
	// MaxWindowLockTTL is the longest permitted lock lease duration.
	MaxWindowLockTTL = 5 * time.Minute
)

// ErrWindowLockNotFound is returned when heartbeating a missing or expired connection lock lease.
var ErrWindowLockNotFound = errors.New("connection lock not found or lease expired")

func clampWindowLockTTL(ttl time.Duration) time.Duration {
	if ttl <= 0 {
		return DefaultWindowLockTTL
	}
	if ttl < MinWindowLockTTL {
		return MinWindowLockTTL
	}
	if ttl > MaxWindowLockTTL {
		return MaxWindowLockTTL
	}
	return ttl
}

func isConnectionLockExpired(lock ConnectionLockEntry, now time.Time) bool {
	raw := strings.TrimSpace(lock.ExpiresAt)
	if raw == "" {
		return false
	}
	exp, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		exp, err = time.Parse(time.RFC3339, raw)
		if err != nil {
			// Unparseable expiry fails safe as expired so stale locks cannot deadlock.
			return true
		}
	}
	return !now.Before(exp)
}

func (h *WindowSyncHub) pruneExpiredLocksLocked(st *windowStateStore, now time.Time) int {
	if len(st.state.ConnectionLocks) == 0 {
		return 0
	}
	kept := st.state.ConnectionLocks[:0]
	removed := 0
	for _, lock := range st.state.ConnectionLocks {
		if isConnectionLockExpired(lock, now) {
			removed++
			continue
		}
		kept = append(kept, lock)
	}
	if removed > 0 {
		// Zero trailing slots to avoid retaining references.
		for i := len(kept); i < len(st.state.ConnectionLocks); i++ {
			st.state.ConnectionLocks[i] = ConnectionLockEntry{}
		}
		st.state.ConnectionLocks = kept
		st.state.Version++
		st.state.UpdatedAt = now.UTC().Format(time.RFC3339Nano)
	}
	return removed
}

// PruneExpiredLocks removes all connection locks whose lease TTL has elapsed as of now.
func (h *WindowSyncHub) PruneExpiredLocks(now time.Time) int {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	st := h.stateStore()
	st.mu.Lock()
	defer st.mu.Unlock()
	return h.pruneExpiredLocksLocked(st, now.UTC())
}

// ListConnectionLocks prunes expired leases and returns a sorted snapshot of live connection locks.
func (h *WindowSyncHub) ListConnectionLocks(now time.Time) []ConnectionLockEntry {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	st := h.stateStore()
	st.mu.Lock()
	h.pruneExpiredLocksLocked(st, now.UTC())
	out := slices.Clone(st.state.ConnectionLocks)
	st.mu.Unlock()
	return out
}

// AcquireConnectionLockWithLease acquires (or renews for the same window) a connection lock
// with a bounded TTL lease, automatically pruning expired locks first.
func (h *WindowSyncHub) AcquireConnectionLockWithLease(entry ConnectionLockEntry, ttl time.Duration) (ConnectionLockEntry, error) {
	_, rec, _, err := h.acquireConnectionLockWithLeaseAndPrev(entry, ttl)
	return rec, err
}

func (h *WindowSyncHub) acquireConnectionLockWithLeaseAndPrev(entry ConnectionLockEntry, ttl time.Duration) (WindowState, ConnectionLockEntry, WindowState, error) {
	validated, err := validateConnectionLocks([]ConnectionLockEntry{entry})
	if err != nil {
		return WindowState{}, ConnectionLockEntry{}, WindowState{}, err
	}
	rec := validated[0]
	lease := clampWindowLockTTL(ttl)
	now := time.Now().UTC()
	rec.LockedAt = now.Format(time.RFC3339Nano)
	rec.ExpiresAt = now.Add(lease).Format(time.RFC3339Nano)
	rec.LeaseTTLSeconds = int(lease / time.Second)

	st := h.stateStore()
	st.mu.Lock()
	defer st.mu.Unlock()
	h.pruneExpiredLocksLocked(st, now)
	prev := cloneWindowState(st.state)

	for i, existing := range st.state.ConnectionLocks {
		if existing.ConnID == rec.ConnID {
			if existing.WindowID == rec.WindowID {
				st.state.ConnectionLocks[i] = rec
				st.state.Version++
				st.state.UpdatedAt = now.Format(time.RFC3339Nano)
				st.state.UpdatedBy = rec.WindowID
				return prev, rec, cloneWindowState(st.state), nil
			}
			if !existing.ReadOnly && !rec.ReadOnly {
				return WindowState{}, ConnectionLockEntry{}, WindowState{}, fmt.Errorf("connection %q is already locked by window %q (expires %s)", rec.ConnID, existing.WindowID, existing.ExpiresAt)
			}
		}
	}
	if len(st.state.ConnectionLocks) >= maxConnectionLocks {
		return WindowState{}, ConnectionLockEntry{}, WindowState{}, fmt.Errorf("too many connection locks (max %d)", maxConnectionLocks)
	}
	st.state.ConnectionLocks = append(st.state.ConnectionLocks, rec)
	sort.Slice(st.state.ConnectionLocks, func(i, j int) bool {
		if st.state.ConnectionLocks[i].ConnID != st.state.ConnectionLocks[j].ConnID {
			return st.state.ConnectionLocks[i].ConnID < st.state.ConnectionLocks[j].ConnID
		}
		return st.state.ConnectionLocks[i].WindowID < st.state.ConnectionLocks[j].WindowID
	})
	st.state.Version++
	st.state.UpdatedAt = now.Format(time.RFC3339Nano)
	st.state.UpdatedBy = rec.WindowID
	return prev, rec, cloneWindowState(st.state), nil
}

// HeartbeatConnectionLock extends the lease TTL of an existing live lock owned by windowID.
// Returns ErrWindowLockNotFound if the lock does not exist or has already expired.
func (h *WindowSyncHub) HeartbeatConnectionLock(connID, windowID string, ttl time.Duration) (ConnectionLockEntry, error) {
	_, entry, _, err := h.heartbeatConnectionLockWithPrev(connID, windowID, ttl)
	return entry, err
}

func (h *WindowSyncHub) heartbeatConnectionLockWithPrev(connID, windowID string, ttl time.Duration) (WindowState, ConnectionLockEntry, WindowState, error) {
	cid := strings.TrimSpace(connID)
	wid := strings.TrimSpace(windowID)
	if cid == "" || wid == "" {
		return WindowState{}, ConnectionLockEntry{}, WindowState{}, errors.New("connId and windowId are required")
	}
	lease := clampWindowLockTTL(ttl)
	now := time.Now().UTC()

	st := h.stateStore()
	st.mu.Lock()
	defer st.mu.Unlock()
	h.pruneExpiredLocksLocked(st, now)
	prev := cloneWindowState(st.state)

	for i, existing := range st.state.ConnectionLocks {
		if existing.ConnID == cid && existing.WindowID == wid {
			existing.ExpiresAt = now.Add(lease).Format(time.RFC3339Nano)
			existing.LeaseTTLSeconds = int(lease / time.Second)
			st.state.ConnectionLocks[i] = existing
			st.state.Version++
			st.state.UpdatedAt = now.Format(time.RFC3339Nano)
			st.state.UpdatedBy = wid
			return prev, existing, cloneWindowState(st.state), nil
		}
	}
	return WindowState{}, ConnectionLockEntry{}, WindowState{}, fmt.Errorf("%w: connId=%q windowId=%q", ErrWindowLockNotFound, cid, wid)
}

func (h *WindowSyncHub) rollbackState(prev WindowState, expectedVersion uint64) {
	st := h.stateStore()
	st.mu.Lock()
	if st.state.Version == expectedVersion {
		st.state = cloneWindowState(prev)
	}
	st.mu.Unlock()
}

// PushState applies patch to WindowSyncHub v3 state and publishes it strictly to all
// IPC subscribers via Server.PublishStrict, rolling back state on delivery/drop error
// (if no newer concurrent update has superseded it).
func (h *WindowSyncHub) PushState(s *Server, patch WindowStatePatch) (WindowState, int, error) {
	prev, state, err := h.setStateWithPrev(patch)
	if err != nil {
		return WindowState{}, 0, err
	}
	if s == nil {
		return state, 0, nil
	}
	delivered, pubErr := s.PublishStrict("window.state", state)
	if pubErr != nil {
		h.rollbackState(prev, prev.Version+1)
		return WindowState{}, delivered, pubErr
	}
	return state, delivered, nil
}

// RegisterWindowSyncV3Handlers registers WindowSyncHub v3 lease-heartbeat and strict
// state-push RPCs (`window.lock.heartbeat`, `window.lock.list`, `window.state.push`).
func RegisterWindowSyncV3Handlers(s *Server, hub *WindowSyncHub) error {
	if s == nil {
		return errors.New("daemon server cannot be nil")
	}
	if hub == nil {
		return nil
	}
	if err := s.Register("window.lock.heartbeat", func(_ context.Context, params json.RawMessage) (any, error) {
		var req struct {
			ConnID          string `json:"connId"`
			WindowID        string `json:"windowId"`
			LeaseTTLSeconds int    `json:"leaseTtlSeconds,omitempty"`
		}
		if len(params) == 0 || json.Unmarshal(params, &req) != nil {
			return nil, errors.New("invalid window.lock.heartbeat params")
		}
		var ttl time.Duration
		if req.LeaseTTLSeconds > 0 {
			ttl = time.Duration(req.LeaseTTLSeconds) * time.Second
		}
		prev, entry, cur, err := hub.heartbeatConnectionLockWithPrev(req.ConnID, req.WindowID, ttl)
		if err != nil {
			return nil, err
		}
		if _, pubErr := s.PublishStrict("window.state", cur); pubErr != nil {
			hub.rollbackState(prev, prev.Version+1)
			return nil, pubErr
		}
		return entry, nil
	}); err != nil {
		return err
	}
	if err := s.Register("window.lock.list", func(_ context.Context, _ json.RawMessage) (any, error) {
		return hub.ListConnectionLocks(time.Now().UTC()), nil
	}); err != nil {
		return err
	}
	return s.Register("window.state.push", func(_ context.Context, params json.RawMessage) (any, error) {
		var patch WindowStatePatch
		if len(params) == 0 || json.Unmarshal(params, &patch) != nil {
			return nil, errors.New("invalid window.state.push params")
		}
		state, delivered, err := hub.PushState(s, patch)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"state":     state,
			"delivered": delivered,
		}, nil
	})
}
