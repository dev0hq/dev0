package ssh

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestParseSSHConfigText(t *testing.T) {
	raw := `
# global defaults
Host *
  User global

Host web-?.prod
  HostName ignored.example.com

Host app-1 app-2 *.ignored
  HostName=10.0.0.10
  User deploy # inline comment
  Port 2222
  IdentityFile "~/.ssh/id_ed25519"
  ProxyJump bastion.example.com

Match host *.internal
  User matchignored

Host db-box
  HostName db.internal
`
	hosts := ParseSSHConfigText(raw)
	if len(hosts) != 3 {
		t.Fatalf("expected 3 hosts, got %d: %+v", len(hosts), hosts)
	}
	if hosts[0].Alias != "app-1" || hosts[0].HostName != "10.0.0.10" || hosts[0].User != "deploy" || hosts[0].Port != 2222 || hosts[0].ProxyJump != "bastion.example.com" {
		t.Fatalf("unexpected host[0]: %+v", hosts[0])
	}
	if !strings.HasSuffix(hosts[0].IdentityFile, filepath.Join(".ssh", "id_ed25519")) {
		t.Fatalf("expected expanded IdentityFile, got %q", hosts[0].IdentityFile)
	}
	if hosts[1].Alias != "app-2" || hosts[1].HostName != "10.0.0.10" {
		t.Fatalf("unexpected host[1]: %+v", hosts[1])
	}
	if hosts[2].Alias != "db-box" || hosts[2].HostName != "db.internal" || hosts[2].Port != 22 {
		t.Fatalf("unexpected host[2]: %+v", hosts[2])
	}
}

func TestLoadUserSSHConfig(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	t.Setenv("USERPROFILE", tmp)

	sshDir := filepath.Join(tmp, ".ssh")
	if err := os.MkdirAll(sshDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(sshDir, "config")
	content := "Host staging\n  HostName 192.0.2.5\n  User ops\n  Port 2200\n  ProxyJump jump.example.com\n"
	if err := os.WriteFile(cfgPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	hosts, err := LoadUserSSHConfig()
	if err != nil {
		t.Fatalf("LoadUserSSHConfig: %v", err)
	}
	if len(hosts) != 1 {
		t.Fatalf("expected 1 host, got %d", len(hosts))
	}
	if hosts[0].Alias != "staging" || hosts[0].HostName != "192.0.2.5" || hosts[0].User != "ops" || hosts[0].Port != 2200 || hosts[0].ProxyJump != "jump.example.com" {
		t.Fatalf("unexpected host: %+v", hosts[0])
	}

	// Oversized file should fail the 1 MiB cap.
	big := make([]byte, MaxSSHConfigBytes+10)
	for i := range big {
		big[i] = '#'
	}
	if err := os.WriteFile(cfgPath, big, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadUserSSHConfig(); err == nil {
		t.Fatal("expected error for oversized ~/.ssh/config")
	}
}

func TestParseSSHConfigIncludeCycleTraversalAndDepth(t *testing.T) {
	root := t.TempDir()
	sshDir := filepath.Join(root, ".ssh")
	confD := filepath.Join(sshDir, "conf.d")
	nestedD := filepath.Join(confD, "nested")
	if err := os.MkdirAll(nestedD, 0o700); err != nil {
		t.Fatal(err)
	}

	// Outside file that must NEVER be included via path traversal or absolute path.
	outsideFile := filepath.Join(root, "secret.conf")
	if err := os.WriteFile(outsideFile, []byte("Host leaked\n  HostName 1.2.3.4\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Depth 1 include with cycle back to root config + valid depth 2 include.
	depth1 := filepath.Join(confD, "01-prod.conf")
	depth1Content := strings.Join([]string{
		"Include ../config",
		"Include nested/02-deep.conf",
		"Host prod-app",
		"  HostName 10.1.0.5",
		"  User deploy",
		"  ProxyJump ops@bastion:2222",
	}, "\n")
	if err := os.WriteFile(depth1, []byte(depth1Content), 0o600); err != nil {
		t.Fatal(err)
	}

	// Depth 2 include (allowed) that attempts depth 3 include (must be ignored by depth cap <= 2).
	depth3 := filepath.Join(nestedD, "03-too-deep.conf")
	if err := os.WriteFile(depth3, []byte("Host too-deep\n  HostName 10.9.9.9\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	depth2 := filepath.Join(nestedD, "02-deep.conf")
	depth2Content := "Include 03-too-deep.conf\nHost db-replica\n  HostName 10.2.0.9\n"
	if err := os.WriteFile(depth2, []byte(depth2Content), 0o600); err != nil {
		t.Fatal(err)
	}

	// Direct cycle file referencing itself.
	cycleFile := filepath.Join(confD, "02-cycle.conf")
	if err := os.WriteFile(cycleFile, []byte("Include 02-cycle.conf\nHost cycle-ok\n  HostName 10.3.0.1\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	mainCfg := filepath.Join(sshDir, "config")
	mainContent := strings.Join([]string{
		"Include ../secret.conf",
		"Include " + outsideFile,
		"Include conf.d/*.conf",
		"Host bastion",
		"  HostName bastion.example.com",
		"  User ops",
	}, "\n")
	if err := os.WriteFile(mainCfg, []byte(mainContent), 0o600); err != nil {
		t.Fatal(err)
	}

	hosts, err := ParseSSHConfigFile(mainCfg)
	if err != nil {
		t.Fatalf("ParseSSHConfigFile: %v", err)
	}

	byAlias := make(map[string]SSHConfigHost, len(hosts))
	for _, h := range hosts {
		byAlias[h.Alias] = h
	}
	if _, leaked := byAlias["leaked"]; leaked {
		t.Fatalf("path traversal/outside Include must be rejected, got: %+v", hosts)
	}
	if _, deep := byAlias["too-deep"]; deep {
		t.Fatalf("include depth > 2 must be ignored, got: %+v", hosts)
	}
	for _, expected := range []string{"bastion", "prod-app", "db-replica", "cycle-ok"} {
		if _, ok := byAlias[expected]; !ok {
			t.Fatalf("expected host %q in parsed hosts, got: %+v", expected, hosts)
		}
	}
	if byAlias["prod-app"].ProxyJump != "ops@bastion:2222" {
		t.Fatalf("expected ProxyJump preserved, got %q", byAlias["prod-app"].ProxyJump)
	}
}

func TestResolveProxyJump(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"none", ""},
		{"bastion", "bastion"},
		{"ops@bastion:2222", "bastion"},
		{"ops@bastion.internal:22,hop2.internal", "bastion.internal"},
		{"[::1]:2222", "::1"},
	}
	for _, tc := range cases {
		if got := ResolveProxyJumpTarget(tc.in); got != tc.want {
			t.Errorf("ResolveProxyJumpTarget(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	labelMap := map[string]string{
		"bastion": "ssh-bastion-1",
	}
	if id := ResolveProxyJumpHostID("ops@Bastion:2222", labelMap); id != "ssh-bastion-1" {
		t.Fatalf("expected ssh-bastion-1, got %q", id)
	}
	if id := ResolveProxyJumpHostID("unknown", labelMap); id != "" {
		t.Fatalf("expected empty id for unknown jump host, got %q", id)
	}
}

func TestEvictClientClosesTunnelsAndNotifies(t *testing.T) {
	mgr := NewManager(filepath.Join(t.TempDir(), "known_hosts"), nil)
	defer mgr.Close()

	var notified atomic.Int32
	mgr.SetOnTunnelsChanged(func() {
		notified.Add(1)
	})

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	_, entryCancel := context.WithCancel(context.Background())
	entry := &clientEntry{cancel: entryCancel}

	mgr.mu.Lock()
	mgr.clients["host-a"] = entry
	mgr.tunnels["tun-remote-1"] = &activeTunnel{
		status: TunnelStatus{
			ID:         "tun-remote-1",
			HostID:     "host-a",
			Kind:       "remote",
			LocalAddr:  "127.0.0.1:8000",
			RemoteAddr: ln.Addr().String(),
			Active:     true,
			StartedAt:  time.Now().UTC().Format(time.RFC3339),
		},
		ln:     ln,
		ctx:    ctx,
		cancel: cancel,
		conns:  make(map[net.Conn]struct{}),
	}
	mgr.mu.Unlock()

	// Evicting with nil ssh.Client should still evict the tunnel cleanly; guard entry.close for nil client.
	mgr.evictClient("host-a", entry)

	if len(mgr.ListTunnels()) != 0 {
		t.Fatalf("expected 0 active tunnels after evictClient, got %d", len(mgr.ListTunnels()))
	}
	if notified.Load() != 1 {
		t.Fatalf("expected onTunnelsChanged to fire once, got %d", notified.Load())
	}
}
