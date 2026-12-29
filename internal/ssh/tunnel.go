package ssh

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"
)

// NormalizeTunnelKind validates and normalizes an SSH tunnel kind (local, remote, or socks).
// An empty kind defaults to "local".
func NormalizeTunnelKind(kind string) (string, error) {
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

func parseLoopbackAddrPort(addr string) (string, int, error) {
	ap, err := netip.ParseAddrPort(strings.TrimSpace(addr))
	if err != nil {
		return "", 0, fmt.Errorf("loopback address %q must be host:port (127.0.0.1:port or [::1]:port)", addr)
	}
	ip := ap.Addr()
	if !ip.IsLoopback() || ip.Zone() != "" {
		return "", 0, fmt.Errorf("address %q must bind loopback only", addr)
	}
	if ap.Port() == 0 {
		return "", 0, fmt.Errorf("address %q requires a non-zero port", addr)
	}
	if ip.Is4In6() {
		ip = ip.Unmap()
	}
	return ip.String(), int(ap.Port()), nil
}

func parseLoopbackPort(addr string) (int, error) {
	_, port, err := parseLoopbackAddrPort(addr)
	return port, err
}

// StartTunnelByKind launches a local (-L), remote (-R), or SOCKS5 (-D) tunnel using the
// canonical kind field shared with internal/remote and internal/daemon.
// Loopback-only binding is strictly enforced for local and socks listeners (and remote bind port).
func (m *Manager) StartTunnelByKind(id, hostID, kind, localAddr, remoteAddr string) (TunnelStatus, error) {
	normKind, err := NormalizeTunnelKind(kind)
	if err != nil {
		return TunnelStatus{}, err
	}
	switch normKind {
	case "local":
		bindHost, port, err := parseLoopbackAddrPort(localAddr)
		if err != nil {
			return TunnelStatus{}, fmt.Errorf("local tunnel %w", err)
		}
		if strings.TrimSpace(remoteAddr) == "" {
			return TunnelStatus{}, fmt.Errorf("local tunnel remoteAddr is required")
		}
		return m.startTunnel(id, hostID, bindHost, port, strings.TrimSpace(remoteAddr))
	case "socks":
		bindHost, port, err := parseLoopbackAddrPort(localAddr)
		if err != nil {
			return TunnelStatus{}, fmt.Errorf("socks tunnel %w", err)
		}
		return m.startSOCKSTunnel(id, hostID, bindHost, port)
	case "remote":
		bindHost, rport, err := parseLoopbackAddrPort(remoteAddr)
		if err != nil {
			return TunnelStatus{}, fmt.Errorf("remote tunnel %w", err)
		}
		target := strings.TrimSpace(localAddr)
		if target == "" {
			return TunnelStatus{}, fmt.Errorf("remote tunnel localAddr target is required")
		}
		return m.startRemoteTunnel(id, hostID, bindHost, rport, target)
	default:
		return TunnelStatus{}, fmt.Errorf("invalid tunnel kind %q", kind)
	}
}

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
	return m.startTunnel(id, hostID, "127.0.0.1", localPort, remoteAddr)
}

func (m *Manager) startTunnel(id, hostID, bindHost string, localPort int, remoteAddr string) (TunnelStatus, error) {
	if _, err := m.Connect(hostID); err != nil {
		return TunnelStatus{}, err
	}
	_ = m.StopTunnel(id)
	if bindHost == "" {
		bindHost = "127.0.0.1"
	}

	localAddr := net.JoinHostPort(bindHost, strconv.Itoa(localPort))
	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "tcp", localAddr)
	if err != nil {
		return TunnelStatus{}, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	at := &activeTunnel{
		status: TunnelStatus{
			ID:         id,
			HostID:     hostID,
			Kind:       "local",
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
	m.notifyTunnelsChanged()

	go func() {
		defer func() {
			_ = ln.Close()
			m.mu.Lock()
			removed := false
			if m.tunnels[id] == at {
				delete(m.tunnels, id)
				removed = true
			}
			m.mu.Unlock()
			if removed {
				at.cancel()
				m.notifyTunnelsChanged()
			}
		}()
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
				bridgeTunnelConns(at.ctx, lc, rc)
			}(localConn)
		}
	}()
	return at.status, nil
}

// StartRemoteTunnel binds a remote loopback listener (-R) forwarding to localAddr on this machine.
// localAddr must be a loopback host:port (127.0.0.1:port or [::1]:port) to prevent exposing LAN targets.
func (m *Manager) StartRemoteTunnel(id, hostID string, remotePort int, localAddr string) (TunnelStatus, error) {
	return m.startRemoteTunnel(id, hostID, "127.0.0.1", remotePort, localAddr)
}

func (m *Manager) startRemoteTunnel(id, hostID, bindHost string, remotePort int, localAddr string) (TunnelStatus, error) {
	if remotePort < 1 || remotePort > 65535 {
		return TunnelStatus{}, fmt.Errorf("invalid remote port %d", remotePort)
	}
	localAddr = strings.TrimSpace(localAddr)
	if _, err := parseLoopbackPort(localAddr); err != nil {
		return TunnelStatus{}, fmt.Errorf("remote tunnel localAddr %w", err)
	}
	client, err := m.Connect(hostID)
	if err != nil {
		return TunnelStatus{}, err
	}
	_ = m.StopTunnel(id)
	if bindHost == "" {
		bindHost = "127.0.0.1"
	}

	remoteBind := net.JoinHostPort(bindHost, strconv.Itoa(remotePort))
	ln, err := client.Listen("tcp", remoteBind)
	if err != nil {
		return TunnelStatus{}, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	at := &activeTunnel{
		status: TunnelStatus{
			ID:         id,
			HostID:     hostID,
			Kind:       "remote",
			LocalAddr:  localAddr,
			RemoteAddr: ln.Addr().String(),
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
	m.notifyTunnelsChanged()

	go func() {
		defer func() {
			_ = ln.Close()
			m.mu.Lock()
			removed := false
			if m.tunnels[id] == at {
				delete(m.tunnels, id)
				removed = true
			}
			m.mu.Unlock()
			if removed {
				at.cancel()
				m.notifyTunnelsChanged()
			}
		}()
		for {
			remoteConn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(rc net.Conn) {
				if !at.addConn(rc) {
					_ = rc.Close()
					return
				}
				defer func() {
					at.removeConn(rc)
					_ = rc.Close()
				}()
				var d net.Dialer
				lc, err := d.DialContext(at.ctx, "tcp", localAddr)
				if err != nil {
					return
				}
				if !at.addConn(lc) {
					_ = lc.Close()
					return
				}
				defer func() {
					at.removeConn(lc)
					_ = lc.Close()
				}()
				bridgeTunnelConns(at.ctx, rc, lc)
			}(remoteConn)
		}
	}()
	return at.status, nil
}

// StartSOCKSTunnel opens a local SOCKS5 dynamic proxy (-D) forwarding CONNECT traffic over SSH.
func (m *Manager) StartSOCKSTunnel(id, hostID string, localPort int) (TunnelStatus, error) {
	return m.startSOCKSTunnel(id, hostID, "127.0.0.1", localPort)
}

func (m *Manager) startSOCKSTunnel(id, hostID, bindHost string, localPort int) (TunnelStatus, error) {
	if _, err := m.Connect(hostID); err != nil {
		return TunnelStatus{}, err
	}
	_ = m.StopTunnel(id)
	if bindHost == "" {
		bindHost = "127.0.0.1"
	}

	localAddr := net.JoinHostPort(bindHost, strconv.Itoa(localPort))
	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "tcp", localAddr)
	if err != nil {
		return TunnelStatus{}, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	at := &activeTunnel{
		status: TunnelStatus{
			ID:         id,
			HostID:     hostID,
			Kind:       "socks",
			LocalAddr:  ln.Addr().String(),
			RemoteAddr: "SOCKS5",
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
	m.notifyTunnelsChanged()

	go func() {
		defer func() {
			_ = ln.Close()
			m.mu.Lock()
			removed := false
			if m.tunnels[id] == at {
				delete(m.tunnels, id)
				removed = true
			}
			m.mu.Unlock()
			if removed {
				at.cancel()
				m.notifyTunnelsChanged()
			}
		}()
		for {
			lc, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				if !at.addConn(c) {
					_ = c.Close()
					return
				}
				defer func() {
					at.removeConn(c)
					_ = c.Close()
				}()
				target, ok := negotiateSOCKS5(c)
				if !ok {
					return
				}
				rc, err := m.Dial(at.ctx, hostID, "tcp", target)
				if err != nil {
					_, _ = c.Write([]byte{0x05, 0x05, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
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
				if _, err := c.Write([]byte{0x05, 0x00, 0x00, 0x01, 0, 0, 0, 0, 0, 0}); err != nil {
					return
				}
				bridgeTunnelConns(at.ctx, c, rc)
			}(lc)
		}
	}()
	return at.status, nil
}

func bridgeTunnelConns(ctx context.Context, a, b net.Conn) {
	halfClose := func(c net.Conn) {
		if hw, ok := c.(interface{ CloseWrite() error }); ok {
			_ = hw.CloseWrite()
		}
	}
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, _ = io.Copy(b, a)
		halfClose(b)
	}()
	go func() {
		defer wg.Done()
		_, _ = io.Copy(a, b)
		halfClose(a)
	}()
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
		_ = a.Close()
		_ = b.Close()
		<-done
	}
}

func negotiateSOCKS5(c net.Conn) (string, bool) {
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	defer func() { _ = c.SetDeadline(time.Time{}) }()
	var hdr [2]byte
	if _, err := io.ReadFull(c, hdr[:]); err != nil || hdr[0] != 0x05 {
		return "", false
	}
	methods := make([]byte, hdr[1])
	if _, err := io.ReadFull(c, methods); err != nil {
		return "", false
	}
	// Require the client to offer NO AUTH (0x00).
	noAuthOffered := false
	for _, m := range methods {
		if m == 0x00 {
			noAuthOffered = true
			break
		}
	}
	if !noAuthOffered {
		_, _ = c.Write([]byte{0x05, 0xFF})
		return "", false
	}
	if _, err := c.Write([]byte{0x05, 0x00}); err != nil {
		return "", false
	}
	var req [4]byte
	if _, err := io.ReadFull(c, req[:]); err != nil || req[0] != 0x05 || req[1] != 0x01 {
		_, _ = c.Write([]byte{0x05, 0x07, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		return "", false
	}
	var host string
	switch req[3] {
	case 0x01: // IPv4
		var b [4]byte
		if _, err := io.ReadFull(c, b[:]); err != nil {
			return "", false
		}
		host = net.IP(b[:]).String()
	case 0x03: // Domain
		var l [1]byte
		if _, err := io.ReadFull(c, l[:]); err != nil {
			return "", false
		}
		d := make([]byte, l[0])
		if _, err := io.ReadFull(c, d); err != nil {
			return "", false
		}
		host = string(d)
	case 0x04: // IPv6
		var b [16]byte
		if _, err := io.ReadFull(c, b[:]); err != nil {
			return "", false
		}
		host = net.IP(b[:]).String()
	default:
		return "", false
	}
	var portBuf [2]byte
	if _, err := io.ReadFull(c, portBuf[:]); err != nil {
		return "", false
	}
	port := binary.BigEndian.Uint16(portBuf[:])
	return net.JoinHostPort(host, strconv.Itoa(int(port))), true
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
	err := at.closeAll()
	m.notifyTunnelsChanged()
	return err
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
