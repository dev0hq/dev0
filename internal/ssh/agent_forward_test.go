package ssh

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/store"

	xssh "golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

type testSSHServer struct {
	addr         string
	hostKeyLine  string
	agentFwdReqs atomic.Int32
	closeFn      func()
}

func startTestSSHServer(t *testing.T, password string) *testSSHServer {
	t.Helper()
	_, hostPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate host key: %v", err)
	}
	hostSigner, err := xssh.NewSignerFromKey(hostPriv)
	if err != nil {
		t.Fatalf("new host signer: %v", err)
	}

	cfg := &xssh.ServerConfig{
		PasswordCallback: func(_ xssh.ConnMetadata, pass []byte) (*xssh.Permissions, error) {
			if string(pass) == password {
				return &xssh.Permissions{}, nil
			}
			return nil, errors.New("bad password")
		},
	}
	cfg.AddHostKey(hostSigner)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	srv := &testSSHServer{
		addr:    ln.Addr().String(),
		closeFn: func() { _ = ln.Close() },
	}
	host, portStr, _ := net.SplitHostPort(srv.addr)
	srv.hostKeyLine = "[" + host + "]:" + portStr + " " + strings.TrimSpace(string(xssh.MarshalAuthorizedKey(hostSigner.PublicKey())))

	go func() {
		for {
			conn, aerr := ln.Accept()
			if aerr != nil {
				return
			}
			go srv.handleConn(conn, cfg)
		}
	}()
	t.Cleanup(srv.closeFn)
	return srv
}

func (s *testSSHServer) handleConn(conn net.Conn, cfg *xssh.ServerConfig) {
	defer func() { _ = conn.Close() }()
	_, chans, reqs, err := xssh.NewServerConn(conn, cfg)
	if err != nil {
		return
	}
	go xssh.DiscardRequests(reqs)
	for nc := range chans {
		if nc.ChannelType() != "session" {
			_ = nc.Reject(xssh.UnknownChannelType, "unsupported")
			continue
		}
		ch, requests, err := nc.Accept()
		if err != nil {
			continue
		}
		go func() {
			defer func() { _ = ch.Close() }()
			for req := range requests {
				switch req.Type {
				case "auth-agent-req@openssh.com":
					s.agentFwdReqs.Add(1)
					_ = req.Reply(true, nil)
				case "exec":
					_ = req.Reply(true, nil)
					_, _ = ch.Write([]byte("ok\n"))
					_, _ = ch.SendRequest("exit-status", false, xssh.Marshal(struct{ Status uint32 }{0}))
					return
				default:
					_ = req.Reply(false, nil)
				}
			}
		}()
	}
}

func splitHostPortInt(t *testing.T, addr string) (string, int) {
	t.Helper()
	h, pStr, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatalf("split host port: %v", err)
	}
	p, err := strconv.Atoi(pStr)
	if err != nil {
		t.Fatalf("atoi port: %v", err)
	}
	return h, p
}

func TestAgentForwardingOptInAndHostStateEvents(t *testing.T) {
	srv := startTestSSHServer(t, "secret-pass")
	host, port := splitHostPortInt(t, srv.addr)

	knownHosts := filepath.Join(t.TempDir(), "known_hosts")
	var currentHost store.SSHHost
	mgr := NewManager(knownHosts, func(_ string) (store.SSHHost, string, error) {
		return currentHost, "secret-pass", nil
	})
	defer mgr.Close()

	if err := os.WriteFile(knownHosts, []byte(srv.hostKeyLine+"\n"), 0o600); err != nil {
		t.Fatalf("seed known_hosts: %v", err)
	}

	var mu sync.Mutex
	var events []HostStateEvent
	mgr.SetOnHostStateChanged(func(ev HostStateEvent) {
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
	})

	var agentDials atomic.Int32
	mgr.agentDialer = func() (net.Conn, error) {
		agentDials.Add(1)
		c1, c2 := net.Pipe()
		kr := agent.NewKeyring()
		go func() {
			_ = agent.ServeAgent(kr, c2)
			_ = c2.Close()
		}()
		return c1, nil
	}

	// 1. Default ForwardAgent=false must not dial agent or send auth-agent-req.
	currentHost = store.SSHHost{
		ID:           "h-no-fwd",
		Label:        "No Forward",
		Host:         host,
		Port:         port,
		Username:     "dev",
		AuthType:     "password",
		ForwardAgent: false,
	}
	res, err := mgr.RunCommand(currentHost.ID, "echo hi")
	if err != nil {
		t.Fatalf("RunCommand (no fwd) failed: %v", err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("expected exit 0, got %d", res.ExitCode)
	}
	if agentDials.Load() != 0 {
		t.Fatalf("expected 0 agent dials when ForwardAgent=false, got %d", agentDials.Load())
	}
	if srv.agentFwdReqs.Load() != 0 {
		t.Fatalf("expected 0 auth-agent-req when ForwardAgent=false, got %d", srv.agentFwdReqs.Load())
	}
	if err := mgr.Disconnect(currentHost.ID); err != nil {
		t.Fatalf("Disconnect failed: %v", err)
	}

	// 2. Opt-in ForwardAgent=true dials agent and forwards on command session.
	currentHost = store.SSHHost{
		ID:           "h-fwd",
		Label:        "With Forward",
		Host:         host,
		Port:         port,
		Username:     "dev",
		AuthType:     "password",
		ForwardAgent: true,
	}
	res, err = mgr.RunCommand(currentHost.ID, "echo hi")
	if err != nil {
		t.Fatalf("RunCommand (fwd) failed: %v", err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("expected exit 0, got %d", res.ExitCode)
	}
	if agentDials.Load() != 1 {
		t.Fatalf("expected 1 agent dial when ForwardAgent=true, got %d", agentDials.Load())
	}
	if srv.agentFwdReqs.Load() != 1 {
		t.Fatalf("expected 1 auth-agent-req when ForwardAgent=true, got %d", srv.agentFwdReqs.Load())
	}

	// Simulate keepalive eviction and confirm evicted state event fires.
	mgr.mu.RLock()
	entry := mgr.clients[currentHost.ID]
	mgr.mu.RUnlock()
	if entry == nil {
		t.Fatalf("expected cached client entry")
	}
	mgr.evictClientWithReason(currentHost.ID, entry, "keepalive timeout")

	// 3. Fail-closed if ForwardAgent=true and local SSH agent is unavailable.
	mgr.agentDialer = func() (net.Conn, error) {
		return nil, errors.New("agent not running")
	}
	if _, err := mgr.RunCommand("h-fwd-fail", "echo hi"); err == nil || !strings.Contains(err.Error(), "local SSH agent is unavailable") {
		t.Fatalf("expected agent unavailable error, got %v", err)
	}

	// Verify host state events.
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(events)
		mu.Unlock()
		if n >= 4 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	var sawConnected, sawDisconnected, sawEvicted bool
	for _, ev := range events {
		if ev.State == "connected" && ev.HostID == "h-fwd" && ev.ForwardAgent {
			sawConnected = true
		}
		if ev.State == "disconnected" && ev.HostID == "h-no-fwd" {
			sawDisconnected = true
		}
		if ev.State == "evicted" && ev.HostID == "h-fwd" && ev.Reason == "keepalive timeout" {
			sawEvicted = true
		}
	}
	if !sawConnected || !sawDisconnected || !sawEvicted {
		t.Fatalf("missing expected host state events: connected=%v disconnected=%v evicted=%v events=%+v", sawConnected, sawDisconnected, sawEvicted, events)
	}
}

func TestStoreSSHHostForwardAgentPersistence(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "dev0.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer func() { _ = db.Close() }()

	if err := db.SaveSSHHost(store.SSHHost{
		ID:           "ssh-1",
		Label:        "Default Off",
		Host:         "10.0.0.1",
		Port:         22,
		Username:     "dev",
		AuthType:     "key",
		Env:          "staging",
		ForwardAgent: false,
	}); err != nil {
		t.Fatalf("save ssh-1: %v", err)
	}
	if err := db.SaveSSHHost(store.SSHHost{
		ID:           "ssh-2",
		Label:        "Opt In",
		Host:         "10.0.0.2",
		Port:         22,
		Username:     "dev",
		AuthType:     "key",
		Env:          "production",
		ForwardAgent: true,
	}); err != nil {
		t.Fatalf("save ssh-2: %v", err)
	}

	h1, ok, err := db.GetSSHHost("ssh-1")
	if err != nil || !ok || h1.ForwardAgent {
		t.Fatalf("expected ssh-1 ForwardAgent=false, got ok=%v err=%v fa=%v", ok, err, h1.ForwardAgent)
	}
	h2, ok, err := db.GetSSHHost("ssh-2")
	if err != nil || !ok || !h2.ForwardAgent {
		t.Fatalf("expected ssh-2 ForwardAgent=true, got ok=%v err=%v fa=%v", ok, err, h2.ForwardAgent)
	}
	list, err := db.ListSSHHosts()
	if err != nil || len(list) != 2 {
		t.Fatalf("list ssh hosts: len=%d err=%v", len(list), err)
	}
}
