package ssh

import (
	"context"
	"io"
	"net"
	"strconv"
	"sync"
	"time"
)

type activeTunnel struct {
	status TunnelStatus
	ln     net.Listener
	ctx    context.Context
	cancel context.CancelFunc
	mu     sync.Mutex
	conns  map[net.Conn]struct{}
}

func (at *activeTunnel) addConn(c net.Conn) bool {
	at.mu.Lock()
	defer at.mu.Unlock()
	if at.ctx.Err() != nil {
		return false
	}
	at.conns[c] = struct{}{}
	return true
}

func (at *activeTunnel) removeConn(c net.Conn) {
	at.mu.Lock()
	delete(at.conns, c)
	at.mu.Unlock()
}

func (at *activeTunnel) closeAll() error {
	at.cancel()
	lnErr := at.ln.Close()
	at.mu.Lock()
	conns := make([]net.Conn, 0, len(at.conns))
	for c := range at.conns {
		conns = append(conns, c)
	}
	at.conns = make(map[net.Conn]struct{})
	at.mu.Unlock()
	for _, c := range conns {
		_ = c.Close()
	}
	return lnErr
}

// StartTunnel binds a local loopback listener and forwards connections to remoteAddr through hostID.
func (m *Manager) StartTunnel(id, hostID string, localPort int, remoteAddr string) (TunnelStatus, error) {
	if _, err := m.Connect(hostID); err != nil {
		return TunnelStatus{}, err
	}
	_ = m.StopTunnel(id)

	localAddr := net.JoinHostPort("127.0.0.1", strconv.Itoa(localPort))
	ln, err := net.Listen("tcp", localAddr)
	if err != nil {
		return TunnelStatus{}, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	at := &activeTunnel{
		status: TunnelStatus{
			ID:         id,
			HostID:     hostID,
			LocalAddr:  ln.Addr().String(),
			RemoteAddr: remoteAddr,
			Active:     true,
			StartedAt:  time.Now().UTC().Format(time.RFC3339),
		},
		ln:     ln,
		ctx:    ctx,
		cancel: cancel,
		conns:  make(map[net.Conn]struct{}),
	}
	m.mu.Lock()
	prev := m.tunnels[id]
	m.tunnels[id] = at
	m.mu.Unlock()
	if prev != nil {
		_ = prev.closeAll()
	}

	go func() {
		defer func() { _ = ln.Close() }()
		for {
			localConn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(lc net.Conn) {
				if !at.addConn(lc) {
					_ = lc.Close()
					return
				}
				defer func() {
					at.removeConn(lc)
					_ = lc.Close()
				}()
				rc, err := m.Dial(at.ctx, hostID, "tcp", remoteAddr)
				if err != nil {
					return
				}
				if !at.addConn(rc) {
					_ = rc.Close()
					return
				}
				defer func() {
					at.removeConn(rc)
					_ = rc.Close()
				}()
				done := make(chan struct{}, 2)
				go func() { _, _ = io.Copy(rc, lc); done <- struct{}{} }()
				go func() { _, _ = io.Copy(lc, rc); done <- struct{}{} }()
				select {
				case <-done:
				case <-at.ctx.Done():
				}
			}(localConn)
		}
	}()
	return at.status, nil
}

// StopTunnel closes an active port-forward tunnel and all active forwarded connections.
func (m *Manager) StopTunnel(id string) error {
	m.mu.Lock()
	at := m.tunnels[id]
	delete(m.tunnels, id)
	m.mu.Unlock()
	if at == nil {
		return nil
	}
	return at.closeAll()
}

// ListTunnels returns active port forwards.
func (m *Manager) ListTunnels() []TunnelStatus {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]TunnelStatus, 0, len(m.tunnels))
	for _, t := range m.tunnels {
		out = append(out, t.status)
	}
	return out
}
