package daemon

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

const maxOwnedTunnels = 64

// ErrTunnelAuthLocked indicates that the OS keyring is unavailable or locked while resolving
// SSH credentials inside dev0d. The caller may retry tunnel.up once unlocked.
var ErrTunnelAuthLocked = errors.New("ssh keyring unavailable or locked (retry after unlocking OS keyring)")

var validTunnelIDRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)

// normalizeTunnelKind aligns tunnel kinds across internal/daemon, internal/ssh, and internal/remote.
func normalizeTunnelKind(kind string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "", "local":
		return "local", nil
	case "remote":
		return "remote", nil
	case "socks":
		return "socks", nil
	default:
		return "", fmt.Errorf("invalid tunnel kind %q (use local, remote, or socks)", kind)
	}
}

// TunnelUpRequest requests opening a loopback-only daemon-managed tunnel.
// Zero credentials/keys are carried over IPC; only non-secret identifiers are accepted.
type TunnelUpRequest struct {
	ID          string `json:"id"`
	Name        string `json:"name,omitempty"`
	HostID      string `json:"hostId,omitempty"`
	Kind        string `json:"kind,omitempty"` // local | remote | socks
	LocalAddr   string `json:"localAddr"`
	RemoteAddr  string `json:"remoteAddr"`
	Env         string `json:"env,omitempty"`
	ConfirmProd bool   `json:"confirmProd,omitempty"`
}

// TunnelRecord describes a tunnel tracked by dev0d's TunnelOwner.
type TunnelRecord struct {
	ID         string `json:"id"`
	Name       string `json:"name,omitempty"`
	HostID     string `json:"hostId,omitempty"`
	Kind       string `json:"kind,omitempty"` // local | remote | socks
	LocalAddr  string `json:"localAddr"`
	RemoteAddr string `json:"remoteAddr"`
	Env        string `json:"env,omitempty"`
	State      string `json:"state"` // up | down | auth_locked
	AuthLocked bool   `json:"authLocked,omitempty"`
	Retryable  bool   `json:"retryable,omitempty"`
	LastError  string `json:"lastError,omitempty"`
	StartedAt  string `json:"startedAt,omitempty"`
	UpdatedAt  string `json:"updatedAt,omitempty"`
}

// TunnelOwnerHook delegates actual SSH/tunnel lifecycle operations when wired into dev0d.
type TunnelOwnerHook interface {
	Up(ctx context.Context, req TunnelUpRequest) (TunnelRecord, error)
	Down(ctx context.Context, id string) error
}

// TunnelOwner manages daemon-owned loopback-only tunnel state with fail-closed prod confirmation.
type TunnelOwner struct {
	mu      sync.RWMutex
	owned   bool
	hook    TunnelOwnerHook
	tunnels map[string]TunnelRecord
}

// NewTunnelOwner constructs a TunnelOwner with the given ownership state and optional hook.
func NewTunnelOwner(owned bool, hook TunnelOwnerHook) *TunnelOwner {
	return &TunnelOwner{
		owned:   owned,
		hook:    hook,
		tunnels: make(map[string]TunnelRecord),
	}
}

// SetOwned updates whether dev0d owns tunnel lifecycle management.
func (t *TunnelOwner) SetOwned(owned bool) {
	t.mu.Lock()
	t.owned = owned
	t.mu.Unlock()
}

// IsOwned reports whether dev0d currently owns tunnel lifecycle management.
func (t *TunnelOwner) IsOwned() bool {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.owned
}

// SetHook installs or clears the underlying tunnel lifecycle hook.
func (t *TunnelOwner) SetHook(hook TunnelOwnerHook) {
	t.mu.Lock()
	t.hook = hook
	t.mu.Unlock()
}

func isProdTunnelEnv(env string) bool {
	low := strings.ToLower(strings.TrimSpace(env))
	if low == "" {
		return false
	}
	return low == "prod" ||
		low == "production" ||
		low == "live" ||
		strings.HasPrefix(low, "prod-") ||
		strings.HasPrefix(low, "prod_") ||
		strings.HasPrefix(low, "production-") ||
		strings.HasPrefix(low, "production_") ||
		strings.HasPrefix(low, "live-") ||
		strings.HasPrefix(low, "live_")
}

func validateLoopbackAddrPort(addr string) (string, error) {
	clean := strings.TrimSpace(addr)
	ap, err := netip.ParseAddrPort(clean)
	if err != nil {
		return "", fmt.Errorf("tunnel localAddr %q must be a loopback host:port (127.0.0.1:port or [::1]:port)", addr)
	}
	ip := ap.Addr()
	if !ip.IsLoopback() || ip.Zone() != "" {
		return "", fmt.Errorf("tunnel localAddr %q must bind loopback only", addr)
	}
	if ap.Port() == 0 {
		return "", fmt.Errorf("tunnel localAddr %q requires a non-zero port", addr)
	}
	return ap.String(), nil
}

// Up validates and starts a loopback-only tunnel, enforcing confirmProd on production targets.
func (t *TunnelOwner) Up(ctx context.Context, req TunnelUpRequest) (TunnelRecord, error) {
	t.mu.RLock()
	owned := t.owned
	hook := t.hook
	t.mu.RUnlock()
	if !owned {
		return TunnelRecord{}, errors.New("tunnels are not owned by dev0d (enable daemon.ownTunnels)")
	}
	id := strings.TrimSpace(req.ID)
	if !validTunnelIDRe.MatchString(id) {
		return TunnelRecord{}, fmt.Errorf("invalid tunnel id %q", req.ID)
	}
	if hasControlChars(req.Name) || hasControlChars(req.HostID) || hasControlChars(req.Kind) || hasControlChars(req.LocalAddr) || hasControlChars(req.RemoteAddr) || hasControlChars(req.Env) {
		return TunnelRecord{}, errors.New("tunnel request contains control characters")
	}
	kind, err := normalizeTunnelKind(req.Kind)
	if err != nil {
		return TunnelRecord{}, err
	}
	localAddr := strings.TrimSpace(req.LocalAddr)
	remoteAddr := strings.TrimSpace(req.RemoteAddr)
	switch kind {
	case "local":
		localAddr, err = validateLoopbackAddrPort(localAddr)
		if err != nil {
			return TunnelRecord{}, err
		}
		if remoteAddr == "" {
			return TunnelRecord{}, errors.New("tunnel remoteAddr is required")
		}
	case "socks":
		localAddr, err = validateLoopbackAddrPort(localAddr)
		if err != nil {
			return TunnelRecord{}, err
		}
		if remoteAddr == "" {
			remoteAddr = "SOCKS5"
		}
	case "remote":
		if localAddr == "" {
			return TunnelRecord{}, errors.New("remote tunnel localAddr target is required")
		}
		remoteAddr, err = validateLoopbackAddrPort(remoteAddr)
		if err != nil {
			return TunnelRecord{}, fmt.Errorf("remote %w", err)
		}
	}
	if isProdTunnelEnv(req.Env) && !req.ConfirmProd {
		return TunnelRecord{}, fmt.Errorf("blocked: production tunnel %q requires confirmProd=true", id)
	}
	req.ID = id
	req.Kind = kind
	req.LocalAddr = localAddr
	req.RemoteAddr = remoteAddr
	req.Name = strings.TrimSpace(req.Name)
	req.HostID = strings.TrimSpace(req.HostID)
	req.Env = strings.TrimSpace(req.Env)

	now := time.Now().UTC().Format(time.RFC3339)
	rec := TunnelRecord{
		ID:         req.ID,
		Name:       req.Name,
		HostID:     req.HostID,
		Kind:       req.Kind,
		LocalAddr:  req.LocalAddr,
		RemoteAddr: req.RemoteAddr,
		Env:        req.Env,
		State:      "up",
		StartedAt:  now,
		UpdatedAt:  now,
	}
	t.mu.Lock()
	if _, exists := t.tunnels[req.ID]; !exists && len(t.tunnels) >= maxOwnedTunnels {
		t.mu.Unlock()
		return TunnelRecord{}, fmt.Errorf("tunnel registry full (max %d)", maxOwnedTunnels)
	}
	t.mu.Unlock()

	if hook != nil {
		if ctx == nil {
			ctx = context.Background()
		}
		hRec, hErr := hook.Up(ctx, req)
		if hErr != nil {
			if errors.Is(hErr, ErrTunnelAuthLocked) {
				rec.State = "auth_locked"
				rec.AuthLocked = true
				rec.Retryable = true
				rec.LastError = hErr.Error()
				rec.StartedAt = ""
				t.mu.Lock()
				if _, exists := t.tunnels[rec.ID]; exists || len(t.tunnels) < maxOwnedTunnels {
					t.tunnels[rec.ID] = rec
				}
				t.mu.Unlock()
				return rec, hErr
			}
			return TunnelRecord{}, hErr
		}
		if hRec.ID != "" {
			rec = hRec
		}
		if rec.Kind == "" {
			rec.Kind = req.Kind
		}
		rec.State = "up"
		rec.AuthLocked = false
		rec.Retryable = false
		rec.LastError = ""
		rec.UpdatedAt = now
		if rec.StartedAt == "" {
			rec.StartedAt = now
		}
	}

	t.mu.Lock()
	if _, exists := t.tunnels[rec.ID]; !exists && len(t.tunnels) >= maxOwnedTunnels {
		t.mu.Unlock()
		if hook != nil {
			rbCtx, rbCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			_ = hook.Down(rbCtx, rec.ID)
			rbCancel()
		}
		return TunnelRecord{}, fmt.Errorf("tunnel registry full (max %d)", maxOwnedTunnels)
	}
	t.tunnels[rec.ID] = rec
	t.mu.Unlock()
	return rec, nil
}

// Down stops and marks a managed tunnel as down.
func (t *TunnelOwner) Down(ctx context.Context, id string) (TunnelRecord, error) {
	t.mu.RLock()
	owned := t.owned
	hook := t.hook
	t.mu.RUnlock()
	if !owned {
		return TunnelRecord{}, errors.New("tunnels are not owned by dev0d (enable daemon.ownTunnels)")
	}
	cleanID := strings.TrimSpace(id)
	if !validTunnelIDRe.MatchString(cleanID) {
		return TunnelRecord{}, fmt.Errorf("invalid tunnel id %q", id)
	}
	t.mu.RLock()
	rec, ok := t.tunnels[cleanID]
	t.mu.RUnlock()
	if !ok {
		return TunnelRecord{}, fmt.Errorf("tunnel %q not found", cleanID)
	}
	if hook != nil {
		if ctx == nil {
			ctx = context.Background()
		}
		if err := hook.Down(ctx, cleanID); err != nil {
			return TunnelRecord{}, err
		}
	}
	rec.State = "down"
	rec.AuthLocked = false
	rec.Retryable = false
	rec.LastError = ""
	rec.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	t.mu.Lock()
	t.tunnels[cleanID] = rec
	t.mu.Unlock()
	return rec, nil
}

// List returns a deterministic sorted snapshot of managed tunnels.
func (t *TunnelOwner) List() []TunnelRecord {
	t.mu.RLock()
	out := make([]TunnelRecord, 0, len(t.tunnels))
	for _, rec := range t.tunnels {
		out = append(out, rec)
	}
	t.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
