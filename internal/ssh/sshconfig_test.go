package ssh

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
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
