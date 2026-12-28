package ssh

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/store"
	"github.com/dev0hq/dev0/internal/winproc"

	xssh "golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

func readBoundedSSHKey(keyPath string) ([]byte, error) {
	f, err := os.Open(keyPath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("SSH key path %s is not a regular file", keyPath)
	}
	if info.Size() > maxSSHKeyBytes {
		return nil, fmt.Errorf("SSH key file %s exceeds %d KiB limit", keyPath, maxSSHKeyBytes>>10)
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxSSHKeyBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxSSHKeyBytes {
		return nil, fmt.Errorf("SSH key file %s exceeds %d KiB limit", keyPath, maxSSHKeyBytes>>10)
	}
	return raw, nil
}

func buildClientConfig(h store.SSHHost, secret string, cb xssh.HostKeyCallback) (*xssh.ClientConfig, func(), error) {
	cleanup := func() {}
	var auths []xssh.AuthMethod
	switch strings.ToLower(h.AuthType) {
	case "password":
		auths = append(auths, xssh.Password(secret))
		auths = append(auths, xssh.KeyboardInteractive(func(_, _ string, questions []string, _ []bool) ([]string, error) {
			answers := make([]string, len(questions))
			for i := range questions {
				answers[i] = secret
			}
			return answers, nil
		}))
	case "agent":
		agentConn, err := dialSSHAgent()
		if err != nil {
			cleanup()
			return nil, func() {}, err
		}
		ag := agent.NewClient(agentConn)
		signers, serr := ag.Signers()
		if serr != nil {
			_ = agentConn.Close()
			return nil, cleanup, fmt.Errorf("list SSH agent keys: %w", serr)
		}
		if len(signers) == 0 {
			_ = agentConn.Close()
			return nil, cleanup, errors.New("SSH agent has no loaded keys")
		}
		cleanup = func() { _ = agentConn.Close() }
		auths = append(auths, xssh.PublicKeysCallback(ag.Signers))
	case AuthTypeFIDO2:
		agentConn, err := dialSSHAgent()
		if err != nil {
			cleanup()
			return nil, func() {}, fmt.Errorf("FIDO2 security key requires an active SSH agent: %w", err)
		}
		ag := agent.NewClient(agentConn)
		signers, serr := ag.Signers()
		if serr != nil {
			_ = agentConn.Close()
			return nil, cleanup, fmt.Errorf("list SSH agent FIDO2 keys: %w", serr)
		}
		var fidoSigners []xssh.Signer
		for _, s := range signers {
			if s != nil && s.PublicKey() != nil && IsFIDO2KeyType(s.PublicKey().Type()) {
				fidoSigners = append(fidoSigners, s)
			}
		}
		if len(fidoSigners) == 0 {
			_ = agentConn.Close()
			return nil, cleanup, errors.New("no FIDO2 (sk-*) security key loaded in SSH agent; run ssh-add with your hardware token")
		}
		cleanup = func() { _ = agentConn.Close() }
		auths = append(auths, xssh.PublicKeys(fidoSigners...))
	case "key":
		keyPath := h.KeyPath
		if keyPath == "" {
			home, _ := os.UserHomeDir()
			keyPath = filepath.Join(home, ".ssh", "id_ed25519")
		}
		raw, err := readBoundedSSHKey(keyPath)
		if err != nil {
			cleanup()
			return nil, func() {}, fmt.Errorf("read SSH key %s: %w", keyPath, err)
		}
		var signer xssh.Signer
		if secret != "" {
			signer, err = xssh.ParsePrivateKeyWithPassphrase(raw, []byte(secret))
		} else {
			signer, err = xssh.ParsePrivateKey(raw)
		}
		if err != nil {
			if info, ierr := InspectPrivateKeyBytes(raw); ierr == nil && info.IsFIDO2 {
				agentConn, aerr := dialSSHAgent()
				if aerr == nil {
					ag := agent.NewClient(agentConn)
					if signers, serr := ag.Signers(); serr == nil {
						for _, s := range signers {
							if s != nil && s.PublicKey() != nil && xssh.FingerprintSHA256(s.PublicKey()) == info.Fingerprint {
								cleanup = func() { _ = agentConn.Close() }
								auths = append(auths, xssh.PublicKeys(s))
								signer = s
								err = nil
								break
							}
						}
					}
					if err != nil {
						_ = agentConn.Close()
					}
				}
				if err != nil {
					cleanup()
					return nil, func() {}, fmt.Errorf("FIDO2 key %s (%s) requires SSH agent; load it via ssh-add or switch Auth method to FIDO2", keyPath, info.KeyType)
				}
			} else {
				cleanup()
				return nil, func() {}, fmt.Errorf("parse SSH key: %w", err)
			}
		}
		if len(auths) == 0 && signer != nil {
			// Automatically attach sibling OpenSSH certificate (<key>-cert.pub) when present.
			certPath := strings.TrimSuffix(keyPath, filepath.Ext(keyPath)) + "-cert.pub"
			if certRaw, cerr := readBoundedSSHKey(certPath); cerr == nil {
				if pub, _, _, _, perr := xssh.ParseAuthorizedKey(certRaw); perr == nil {
					if cert, ok := pub.(*xssh.Certificate); ok {
						if cs, serr := xssh.NewCertSigner(cert, signer); serr == nil {
							signer = cs
						}
					}
				}
			} else if certRaw, cerr := readBoundedSSHKey(keyPath + "-cert.pub"); cerr == nil {
				if pub, _, _, _, perr := xssh.ParseAuthorizedKey(certRaw); perr == nil {
					if cert, ok := pub.(*xssh.Certificate); ok {
						if cs, serr := xssh.NewCertSigner(cert, signer); serr == nil {
							signer = cs
						}
					}
				}
			}
			auths = append(auths, xssh.PublicKeys(signer))
		}
	default:
		if secret != "" {
			auths = append(auths, xssh.Password(secret))
		}
	}
	if len(auths) == 0 {
		cleanup()
		return nil, func() {}, errors.New("no SSH auth method configured")
	}
	return &xssh.ClientConfig{
		User:            h.Username,
		Auth:            auths,
		HostKeyCallback: cb,
		Timeout:         12 * time.Second,
	}, cleanup, nil
}

// Connect returns an existing healthy SSH client or dials a new one (supporting jump hosts).
func (m *Manager) Connect(hostID string) (*xssh.Client, error) {
	entry, err := m.connectEntry(hostID, make(map[string]bool))
	if err != nil {
		return nil, err
	}
	return entry.client, nil
}

func (m *Manager) connectEntry(hostID string, visited map[string]bool) (*clientEntry, error) {
	if visited[hostID] {
		return nil, fmt.Errorf("SSH jump host cycle detected at %q", hostID)
	}
	m.mu.RLock()
	existing := m.clients[hostID]
	m.mu.RUnlock()
	if existing != nil {
		return existing, nil
	}
	visited[hostID] = true
	defer delete(visited, hostID)

	h, secret, err := m.lookup(hostID)
	if err != nil {
		return nil, err
	}
	cfg, cleanupAuth, err := buildClientConfig(h, secret, m.hostKeyCallback())
	if err != nil {
		return nil, err
	}
	defer cleanupAuth()
	addr := net.JoinHostPort(h.Host, strconv.Itoa(h.Port))
	var client *xssh.Client
	proxyCfg, perr := m.lookupProxyCommand(hostID)
	if perr != nil {
		return nil, fmt.Errorf("resolve SSH proxy command: %w", perr)
	}
	if strings.TrimSpace(proxyCfg.Command) != "" {
		dialCtx, dialCancel := context.WithTimeout(context.Background(), handshakeTimeout)
		defer dialCancel()
		conn, derr := DialProxyCommand(dialCtx, proxyCfg.Command, proxyCfg.SHA256, h.Host, h.Port, h.Username)
		if derr != nil {
			return nil, fmt.Errorf("dial via proxy command: %w", derr)
		}
		ncc, chans, reqs, nerr := xssh.NewClientConn(conn, addr, cfg)
		if nerr != nil {
			_ = conn.Close()
			return nil, nerr
		}
		client = xssh.NewClient(ncc, chans, reqs)
	} else if h.JumpHostID != "" {
		jumpEntry, err := m.connectEntry(h.JumpHostID, visited)
		if err != nil {
			return nil, fmt.Errorf("connect jump host %s: %w", h.JumpHostID, err)
		}
		conn, err := jumpEntry.client.Dial("tcp", addr)
		if err != nil {
			return nil, fmt.Errorf("dial through jump host to %s: %w", addr, err)
		}
		_ = conn.SetDeadline(time.Now().Add(handshakeTimeout))
		ncc, chans, reqs, err := xssh.NewClientConn(conn, addr, cfg)
		if err != nil {
			_ = conn.Close()
			return nil, err
		}
		_ = conn.SetDeadline(time.Time{})
		client = xssh.NewClient(ncc, chans, reqs)
	} else {
		client, err = xssh.Dial("tcp", addr, cfg)
		if err != nil {
			return nil, err
		}
	}
	var agentConn net.Conn
	if h.ForwardAgent {
		ac, aerr := m.dialAgent()
		if aerr != nil {
			_ = client.Close()
			return nil, fmt.Errorf("SSH agent forwarding enabled, but local SSH agent is unavailable: %w", aerr)
		}
		ag := agent.NewClient(ac)
		if ferr := agent.ForwardToAgent(client, ag); ferr != nil {
			_ = ac.Close()
			_ = client.Close()
			return nil, fmt.Errorf("enable SSH agent forwarding: %w", ferr)
		}
		agentConn = ac
	}
	m.mu.Lock()
	if winner := m.clients[hostID]; winner != nil {
		m.mu.Unlock()
		if agentConn != nil {
			_ = agentConn.Close()
		}
		_ = client.Close()
		return winner, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	entry := &clientEntry{
		client:       client,
		cancel:       cancel,
		forwardAgent: h.ForwardAgent,
		agentConn:    agentConn,
	}
	m.clients[hostID] = entry
	m.mu.Unlock()
	m.notifyHostStateChanged(HostStateEvent{
		HostID:       hostID,
		State:        "connected",
		ForwardAgent: h.ForwardAgent,
	})
	go m.runKeepalive(ctx, hostID, entry)
	return entry, nil
}

func (m *Manager) runKeepalive(ctx context.Context, hostID string, entry *clientEntry) {
	ticker := time.NewTicker(keepaliveInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			done := make(chan error, 1)
			go func() {
				_, _, err := entry.client.SendRequest("keepalive@openssh.com", true, nil)
				done <- err
			}()
			select {
			case err := <-done:
				if err != nil {
					m.evictClientWithReason(hostID, entry, "keepalive failed")
					return
				}
			case <-ctx.Done():
				return
			case <-time.After(keepaliveTimeout):
				m.evictClientWithReason(hostID, entry, "keepalive timeout")
				return
			}
		}
	}
}

func (m *Manager) evictClient(hostID string, entry *clientEntry) {
	m.evictClientWithReason(hostID, entry, "connection lost")
}

func (m *Manager) evictClientWithReason(hostID string, entry *clientEntry, reason string) {
	m.mu.Lock()
	if m.clients[hostID] != entry {
		m.mu.Unlock()
		return
	}
	delete(m.clients, hostID)
	var evictedTunnels []*activeTunnel
	for id, at := range m.tunnels {
		if at.status.HostID == hostID {
			evictedTunnels = append(evictedTunnels, at)
			delete(m.tunnels, id)
		}
	}
	m.mu.Unlock()
	for _, at := range evictedTunnels {
		_ = at.closeAll()
	}
	m.closePTYsForHost(hostID)
	_ = entry.close()
	if len(evictedTunnels) > 0 {
		m.notifyTunnelsChanged()
	}
	m.notifyHostStateChanged(HostStateEvent{
		HostID:       hostID,
		State:        "evicted",
		Reason:       reason,
		ForwardAgent: entry.forwardAgent,
	})
}

// Dial opens a TCP connection through an active (or newly established) SSH client.
func (m *Manager) Dial(ctx context.Context, hostID, network, addr string) (net.Conn, error) {
	client, err := m.Connect(hostID)
	if err != nil {
		return nil, err
	}
	type res struct {
		c   net.Conn
		err error
	}
	ch := make(chan res)
	go func() {
		c, e := client.Dial(network, addr)
		select {
		case ch <- res{c, e}:
		case <-ctx.Done():
			if c != nil {
				_ = c.Close()
			}
		}
	}()
	select {
	case r := <-ch:
		return r.c, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// RunCommand executes a shell command or deploy snippet over SSH with secret redaction.
func (m *Manager) RunCommand(hostID, command string) (CommandResult, error) {
	entry, err := m.connectEntry(hostID, make(map[string]bool))
	if err != nil {
		return CommandResult{}, err
	}
	session, err := entry.client.NewSession()
	if err != nil {
		return CommandResult{}, err
	}
	defer func() { _ = session.Close() }()
	if entry.forwardAgent {
		if ferr := agent.RequestAgentForwarding(session); ferr != nil {
			return CommandResult{}, fmt.Errorf("request SSH agent forwarding: %w", ferr)
		}
	}

	buf := winproc.NewCappedBuffer(maxCommandOutputBytes)
	session.Stdout = buf
	session.Stderr = buf

	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			_ = session.Close()
		case <-done:
		}
	}()

	start := time.Now()
	runErr := session.Run(command)
	code := 0
	if runErr != nil {
		var exitErr *xssh.ExitError
		if errors.As(runErr, &exitErr) {
			code = exitErr.ExitStatus()
		} else {
			code = -1
		}
	}
	output := buf.String()
	if buf.Truncated() {
		output += "\n... [output truncated at 512 KiB]"
	}
	res := CommandResult{
		HostID:     hostID,
		Command:    store.Redact(command),
		Output:     store.Redact(output),
		ExitCode:   code,
		DurationMs: time.Since(start).Milliseconds(),
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return res, fmt.Errorf("SSH command timed out after %s", commandTimeout)
	}
	return res, nil
}
