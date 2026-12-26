package daemon

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"
)

// ProxyOwnerStatus describes live reverse-proxy ownership state reported by dev0d IPC v6.
type ProxyOwnerStatus struct {
	Owned            bool   `json:"owned"`
	Running          bool   `json:"running"`
	Engine           string `json:"engine,omitempty"`
	HTTPPort         int    `json:"httpPort,omitempty"`
	HTTPSPort        int    `json:"httpsPort,omitempty"`
	Routes           int    `json:"routes"`
	ReloadCount      uint64 `json:"reloadCount"`
	DroppedTapEvents uint64 `json:"droppedTapEvents"`
	FastCGIKeepAlive bool   `json:"fastCgiKeepAlive"`
	HTTPOnlyFallback bool   `json:"httpOnlyFallback,omitempty"`
	LastReloadAt     string `json:"lastReloadAt,omitempty"`
	LastError        string `json:"lastError,omitempty"`
}

// ProxyOwnerHook delegates proxy status queries and reloads to a hosting engine when wired.
type ProxyOwnerHook interface {
	Status() ProxyOwnerStatus
	Reload(ctx context.Context) (ProxyOwnerStatus, error)
}

// ProxyOwner manages daemon ownership state and safe reload coordination for the local proxy.
type ProxyOwner struct {
	mu           sync.RWMutex
	owned        bool
	hook         ProxyOwnerHook
	status       ProxyOwnerStatus
	reloadCount  uint64
	lastReloadAt time.Time
	lastError    string
}

// NewProxyOwner constructs a ProxyOwner with initial ownership flag and optional hook.
func NewProxyOwner(owned bool, hook ProxyOwnerHook) *ProxyOwner {
	return &ProxyOwner{
		owned: owned,
		hook:  hook,
		status: ProxyOwnerStatus{
			Owned:  owned,
			Engine: "native",
		},
	}
}

// SetOwned updates whether dev0d owns the reverse-proxy lifecycle.
func (p *ProxyOwner) SetOwned(owned bool) {
	p.mu.Lock()
	p.owned = owned
	p.status.Owned = owned
	p.mu.Unlock()
}

// IsOwned reports whether dev0d currently owns the reverse-proxy lifecycle.
func (p *ProxyOwner) IsOwned() bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.owned
}

// SetHook installs or clears the underlying proxy status/reload hook.
func (p *ProxyOwner) SetHook(hook ProxyOwnerHook) {
	p.mu.Lock()
	p.hook = hook
	p.mu.Unlock()
}

// Status returns the current proxy ownership status snapshot.
func (p *ProxyOwner) Status() ProxyOwnerStatus {
	p.mu.RLock()
	owned := p.owned
	hook := p.hook
	base := p.status
	rc := p.reloadCount
	lr := p.lastReloadAt
	le := p.lastError
	p.mu.RUnlock()

	if hook != nil {
		st := hook.Status()
		st.Owned = owned
		if st.ReloadCount < rc {
			st.ReloadCount = rc
		}
		if st.LastReloadAt == "" && !lr.IsZero() {
			st.LastReloadAt = lr.UTC().Format(time.RFC3339)
		}
		if st.LastError == "" && le != "" {
			st.LastError = le
		}
		return st
	}
	base.Owned = owned
	base.ReloadCount = rc
	if !lr.IsZero() {
		base.LastReloadAt = lr.UTC().Format(time.RFC3339)
	}
	base.LastError = le
	return base
}

// Reload requests a proxy route/TLS reload if dev0d owns the proxy.
func (p *ProxyOwner) Reload(ctx context.Context) (ProxyOwnerStatus, error) {
	p.mu.RLock()
	owned := p.owned
	hook := p.hook
	p.mu.RUnlock()

	if !owned {
		return p.Status(), errors.New("proxy is not owned by dev0d (enable daemon.ownProxy)")
	}
	now := time.Now().UTC()
	if hook == nil {
		p.mu.Lock()
		p.reloadCount++
		p.lastReloadAt = now
		p.lastError = ""
		p.status.Running = true
		p.mu.Unlock()
		return p.Status(), nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	st, err := hook.Reload(ctx)
	p.mu.Lock()
	if err != nil {
		p.lastError = strings.TrimSpace(err.Error())
		p.mu.Unlock()
		return p.Status(), err
	}
	p.reloadCount++
	p.lastReloadAt = now
	p.lastError = ""
	st.Owned = p.owned
	st.ReloadCount = p.reloadCount
	st.LastReloadAt = now.Format(time.RFC3339)
	p.status = st
	p.mu.Unlock()
	return st, nil
}
