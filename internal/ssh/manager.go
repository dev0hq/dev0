package ssh

import (
	"context"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/store"

	"github.com/pkg/sftp"
	xssh "golang.org/x/crypto/ssh"
)

// ErrHostKeyUnknown is returned on first connect with the SHA256 fingerprint so the UI can ask TOFU consent.
type ErrHostKeyUnknown struct {
	Host        string
	Fingerprint string
	KeyType     string
	Authorized  string
	ChallengeID string
}

func (e *ErrHostKeyUnknown) Error() string {
	return fmt.Sprintf("unknown host key for %s (%s %s)", e.Host, e.KeyType, e.Fingerprint)
}

// TunnelStatus describes an active local (-L), remote (-R), or SOCKS (-D) SSH tunnel.
type TunnelStatus struct {
	ID         string `json:"id"`
	HostID     string `json:"hostId"`
	Kind       string `json:"kind,omitempty"` // local | remote | socks
	LocalAddr  string `json:"localAddr"`
	RemoteAddr string `json:"remoteAddr"`
	Active     bool   `json:"active"`
	StartedAt  string `json:"startedAt"`
}

// SFTPEntry describes one file or directory returned over SFTP.
type SFTPEntry struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	IsDir   bool   `json:"isDir"`
	Size    int64  `json:"size"`
	Mode    string `json:"mode"`
	ModTime string `json:"modTime"`
}

// CommandResult captures stdout/stderr and exit status from an SSH command or deploy snippet.
type CommandResult struct {
	HostID     string `json:"hostId"`
	Command    string `json:"command"`
	Output     string `json:"output"`
	ExitCode   int    `json:"exitCode"`
	DurationMs int64  `json:"durationMs"`
}

// HostStateEvent reports SSH connection lifecycle changes (connected, disconnected, evicted).
type HostStateEvent struct {
	HostID       string `json:"hostId"`
	State        string `json:"state"` // connected | disconnected | evicted
	Reason       string `json:"reason,omitempty"`
	ForwardAgent bool   `json:"forwardAgent,omitempty"`
}

type clientEntry struct {
	client       *xssh.Client
	cancel       context.CancelFunc
	forwardAgent bool
	agentConn    net.Conn
	sftpMu       sync.Mutex
	sftp         *sftp.Client
	closed       bool
}

func (e *clientEntry) closeSFTP() {
	e.sftpMu.Lock()
	e.closed = true
	sc := e.sftp
	e.sftp = nil
	e.sftpMu.Unlock()
	if sc != nil {
		_ = sc.Close()
	}
}

func (e *clientEntry) resetSFTP(bad *sftp.Client) {
	if bad == nil {
		return
	}
	e.sftpMu.Lock()
	shouldClose := false
	if e.sftp == bad {
		e.sftp = nil
		shouldClose = true
	}
	e.sftpMu.Unlock()
	if shouldClose {
		_ = bad.Close()
	}
}

func (e *clientEntry) close() error {
	if e.cancel != nil {
		e.cancel()
	}
	if e.agentConn != nil {
		_ = e.agentConn.Close()
	}
	var err error
	if e.client != nil {
		err = e.client.Close()
	}
	e.closeSFTP()
	return err
}

const (
	keepaliveInterval     = 30 * time.Second
	keepaliveTimeout      = 10 * time.Second
	commandTimeout        = 60 * time.Second
	handshakeTimeout      = 15 * time.Second
	maxCommandOutputBytes = 512 * 1024
	maxSSHKeyBytes        = 64 << 10
	maxSFTPWriteBytes     = 16 << 20
	pendingChallengeTTL   = 5 * time.Minute
	maxPendingChallenges  = 64
	maxSSHPtySessions     = 16
)

type pendingChallenge struct {
	line      string
	createdAt time.Time
	expiresAt time.Time
}

// HostLookup resolves saved SSH host metadata and secrets.
type HostLookup func(id string) (store.SSHHost, string, error)

// Manager owns active SSH clients, strict known_hosts TOFU verification, SFTP, PTYs, and port-forward tunnels.
type Manager struct {
	mu                 sync.RWMutex
	knownHostsPath     string
	lookup             HostLookup
	clients            map[string]*clientEntry
	tunnels            map[string]*activeTunnel
	pendingChallenges  map[string]pendingChallenge
	ptyMu              sync.Mutex
	ptySessions        map[string]*ptySession
	onTunnelsChanged   func()
	onHostStateChanged func(HostStateEvent)
	agentDialer        func() (net.Conn, error)
	proxyLookup        ProxyCommandLookup
}

// SetProxyCommandLookup registers a callback resolving optional SHA-pinned allowlisted ProxyCommands.
func (m *Manager) SetProxyCommandLookup(fn ProxyCommandLookup) {
	m.mu.Lock()
	m.proxyLookup = fn
	m.mu.Unlock()
}

func (m *Manager) lookupProxyCommand(hostID string) (ProxyCommandConfig, error) {
	m.mu.RLock()
	fn := m.proxyLookup
	m.mu.RUnlock()
	if fn == nil {
		return ProxyCommandConfig{}, nil
	}
	return fn(hostID)
}

// SetOnHostStateChanged registers a callback invoked on SSH host connect, disconnect,
// and keepalive eviction. Called outside m.mu.
func (m *Manager) SetOnHostStateChanged(fn func(HostStateEvent)) {
	m.mu.Lock()
	m.onHostStateChanged = fn
	m.mu.Unlock()
}

func (m *Manager) notifyHostStateChanged(ev HostStateEvent) {
	m.mu.RLock()
	fn := m.onHostStateChanged
	m.mu.RUnlock()
	if fn != nil {
		fn(ev)
	}
}

func (m *Manager) dialAgent() (net.Conn, error) {
	m.mu.RLock()
	dialer := m.agentDialer
	m.mu.RUnlock()
	if dialer != nil {
		return dialer()
	}
	return dialSSHAgent()
}

// SetOnTunnelsChanged registers a callback invoked whenever active tunnels change
// (start, stop, host disconnect, or keepalive eviction). Called outside m.mu.
func (m *Manager) SetOnTunnelsChanged(fn func()) {
	m.mu.Lock()
	m.onTunnelsChanged = fn
	m.mu.Unlock()
}

func (m *Manager) notifyTunnelsChanged() {
	m.mu.RLock()
	fn := m.onTunnelsChanged
	m.mu.RUnlock()
	if fn != nil {
		fn()
	}
}

// NewManager creates an SSH Manager persisting trusted fingerprints in knownHostsPath.
func NewManager(knownHostsPath string, lookup HostLookup) *Manager {
	return &Manager{
		knownHostsPath:    knownHostsPath,
		lookup:            lookup,
		clients:           make(map[string]*clientEntry),
		tunnels:           make(map[string]*activeTunnel),
		pendingChallenges: make(map[string]pendingChallenge),
		ptySessions:       make(map[string]*ptySession),
	}
}

// Disconnect closes a cached SSH client along with its tunnels and PTY sessions.
func (m *Manager) Disconnect(hostID string) error {
	m.mu.Lock()
	entry := m.clients[hostID]
	delete(m.clients, hostID)
	var tunnels []*activeTunnel
	for id, at := range m.tunnels {
		if at.status.HostID == hostID {
			tunnels = append(tunnels, at)
			delete(m.tunnels, id)
		}
	}
	m.mu.Unlock()

	for _, at := range tunnels {
		_ = at.closeAll()
	}
	if len(tunnels) > 0 {
		m.notifyTunnelsChanged()
	}
	m.closePTYsForHost(hostID)
	if entry != nil {
		err := entry.close()
		m.notifyHostStateChanged(HostStateEvent{
			HostID:       hostID,
			State:        "disconnected",
			Reason:       "disconnected",
			ForwardAgent: entry.forwardAgent,
		})
		return err
	}
	return nil
}

// Close closes all active keepalives, tunnels, PTYs, and SSH clients.
func (m *Manager) Close() {
	m.mu.Lock()
	tunnels := make([]*activeTunnel, 0, len(m.tunnels))
	for id, at := range m.tunnels {
		tunnels = append(tunnels, at)
		delete(m.tunnels, id)
	}
	clients := make([]*clientEntry, 0, len(m.clients))
	for id, entry := range m.clients {
		clients = append(clients, entry)
		delete(m.clients, id)
	}
	m.mu.Unlock()

	for _, at := range tunnels {
		_ = at.closeAll()
	}
	m.closeAllPTYs()
	for _, entry := range clients {
		_ = entry.close()
	}
}
