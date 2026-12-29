package remote

import (
	"errors"
	"strings"
	"testing"
)

func sampleDevbox() Devbox {
	return Devbox{
		ID:         "devbox-1",
		Name:       "Staging API",
		Host:       "devbox.example.internal",
		Port:       22,
		User:       "deploy",
		Env:        "staging",
		Supervisor: SupervisorSystemd,
		SSHHostID:  "ssh_abc123",
		Services:   []string{"php8.3-fpm.service", "nginx.service"},
		Tunnels: []TunnelSpec{
			{Name: "web", BindAddr: "127.0.0.1", LocalPort: 8080, RemoteHost: "127.0.0.1", RemotePort: 80},
			{Name: "db", LocalPort: 13306, RemotePort: 3306},
		},
	}
}

func TestValidationRejectsInjectionAndControlChars(t *testing.T) {
	badUnits := []string{
		"",
		"   ",
		"nginx;id",
		"nginx && whoami",
		"nginx|cat /etc/passwd",
		"$(id).service",
		"`id`.service",
		"nginx'unit",
		`nginx"unit`,
		"nginx\nreboot",
		"nginx\x00.service",
		"--root=/tmp",
		"-u",
		"../etc/nginx",
		"dir/nginx.service",
		"foo..bar.service",
		"unit with space",
	}
	for _, u := range badUnits {
		if _, err := ValidateServiceName(u); err == nil {
			t.Errorf("ValidateServiceName(%q) unexpectedly succeeded", u)
		}
		if _, err := BuildServiceCommand(SupervisorSystemd, ActionRestart, u); err == nil {
			t.Errorf("BuildServiceCommand unexpectedly accepted %q", u)
		}
		if _, err := BuildLogsCommand(SupervisorSystemd, u, 50); err == nil {
			t.Errorf("BuildLogsCommand unexpectedly accepted %q", u)
		}
	}

	goodUnits := []string{
		"nginx.service",
		"php8.3-fpm.service",
		"worker@1.service",
		"workers:laravel_00",
		"redis-server",
	}
	for _, u := range goodUnits {
		if _, err := ValidateServiceName(u); err != nil {
			t.Errorf("ValidateServiceName(%q) failed: %v", u, err)
		}
	}

	badHosts := []string{
		"",
		"-oProxyCommand=id",
		"host;id",
		"host\nid",
		"host\x00.local",
		"user@host",
		"host:22",
		"host/path",
		"bad host",
	}
	for _, h := range badHosts {
		if _, err := ValidateHost(h); err == nil {
			t.Errorf("ValidateHost(%q) unexpectedly succeeded", h)
		}
	}

	for _, badPort := range []int{-1, 0, 65536, 99999} {
		if err := ValidatePort(badPort); err == nil {
			t.Errorf("ValidatePort(%d) unexpectedly succeeded", badPort)
		}
	}

	for _, badUser := range []string{"", "-root", "root;id", "root\n", "user name", "a@b"} {
		if _, err := ValidateUser(badUser); err == nil {
			t.Errorf("ValidateUser(%q) unexpectedly succeeded", badUser)
		}
	}

	badBox := sampleDevbox()
	badBox.Name = "bad\x1bname"
	if err := ValidateDevbox(badBox); err == nil {
		t.Error("expected control chars in devbox name to be rejected")
	}

	badBox = sampleDevbox()
	badBox.ID = "../evil"
	if err := ValidateDevbox(badBox); err == nil {
		t.Error("expected invalid devbox id to be rejected")
	}

	badBox = sampleDevbox()
	badBox.Supervisor = "launchd"
	if err := ValidateDevbox(badBox); err == nil {
		t.Error("expected unsupported supervisor to be rejected")
	}
}

func TestTrustStorePinningOrderingAndDriftInvalidation(t *testing.T) {
	box := sampleDevbox()
	store := NewTrustStore(NewMemoryTrustBackend())

	// Nil backend fails closed.
	nilStore := NewTrustStore(nil)
	if _, err := nilStore.RequireTrusted(box); err == nil {
		t.Fatal("expected nil backend TrustStore to fail closed")
	}

	// Untrusted initially.
	if _, err := store.RequireTrusted(box); err == nil {
		t.Fatal("expected untrusted devbox to fail closed")
	}

	rec, err := store.Trust(box)
	if err != nil {
		t.Fatalf("Trust: %v", err)
	}
	if len(rec.SpecSHA256) != 64 {
		t.Fatalf("expected 64-char sha256 hex digest, got %q", rec.SpecSHA256)
	}

	status, err := store.RequireTrusted(box)
	if err != nil || !status.Trusted || status.ApprovedSHA256 != rec.SpecSHA256 {
		t.Fatalf("expected trusted status, got status=%+v err=%v", status, err)
	}

	// Reordering services/tunnels and case differences on host/supervisor preserve canonical hash.
	reordered := sampleDevbox()
	reordered.Host = "DEVBOX.EXAMPLE.INTERNAL"
	reordered.Supervisor = "SYSTEMD"
	reordered.Services = []string{"nginx.service", "php8.3-fpm.service", "nginx.service"}
	reordered.Tunnels = []TunnelSpec{box.Tunnels[1], box.Tunnels[0]}
	status, err = store.RequireTrusted(reordered)
	if err != nil || !status.Trusted {
		t.Fatalf("expected canonical spec match after reorder, got status=%+v err=%v", status, err)
	}

	// Every mutable spec field MUST invalidate pinned trust.
	mutations := []struct {
		name   string
		mutate func(*Devbox)
	}{
		{"host", func(d *Devbox) { d.Host = "other.example.internal" }},
		{"port", func(d *Devbox) { d.Port = 2222 }},
		{"user", func(d *Devbox) { d.User = "root" }},
		{"env", func(d *Devbox) { d.Env = "prod" }},
		{"supervisor", func(d *Devbox) { d.Supervisor = SupervisorSupervisord }},
		{"services", func(d *Devbox) { d.Services = append(d.Services, "redis.service") }},
		{"tunnels", func(d *Devbox) { d.Tunnels = append(d.Tunnels, TunnelSpec{LocalPort: 16379, RemotePort: 6379}) }},
	}
	for _, m := range mutations {
		t.Run("drift_"+m.name, func(t *testing.T) {
			drifted := sampleDevbox()
			drifted.Services = append([]string(nil), box.Services...)
			drifted.Tunnels = append([]TunnelSpec(nil), box.Tunnels...)
			m.mutate(&drifted)

			st, rerr := store.RequireTrusted(drifted)
			if rerr == nil || st.Trusted {
				t.Fatalf("expected drift on %s to invalidate trust, got status=%+v err=%v", m.name, st, rerr)
			}
		})
	}

	// Revoke removes trust.
	if err := store.Revoke(box.ID); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	if _, err := store.RequireTrusted(box); err == nil {
		t.Fatal("expected revoked devbox to fail closed")
	}

	// Backend read error fails closed.
	errStore := NewTrustStore(failingTrustBackend{err: errors.New("db offline")})
	st, err := errStore.RequireTrusted(box)
	if err == nil || st.Trusted {
		t.Fatalf("expected backend error to fail closed, got status=%+v err=%v", st, err)
	}
}

type failingTrustBackend struct {
	err error
}

func (f failingTrustBackend) Get(string) (TrustRecord, bool, error) {
	return TrustRecord{}, false, f.err
}
func (f failingTrustBackend) Put(TrustRecord) error { return f.err }
func (f failingTrustBackend) Delete(string) error   { return f.err }

func TestServiceCommandsAndParsers(t *testing.T) {
	cmd, err := BuildServiceCommand(SupervisorSystemd, ActionRestart, "php8.3-fpm.service")
	if err != nil {
		t.Fatalf("BuildServiceCommand systemd: %v", err)
	}
	if cmd != "systemctl --user restart -- 'php8.3-fpm.service'" {
		t.Fatalf("unexpected systemd command: %q", cmd)
	}

	cmd, err = BuildServiceCommand(SupervisorSystemd, ActionStatus, "nginx.service")
	if err != nil {
		t.Fatalf("BuildServiceCommand systemd status: %v", err)
	}
	if cmd != "systemctl --user status --no-pager -- 'nginx.service'" {
		t.Fatalf("unexpected systemd status command: %q", cmd)
	}

	cmd, err = BuildServiceCommand(SupervisorSupervisord, ActionStop, "workers:queue_01")
	if err != nil {
		t.Fatalf("BuildServiceCommand supervisord: %v", err)
	}
	if cmd != "supervisorctl stop 'workers:queue_01'" {
		t.Fatalf("unexpected supervisord command: %q", cmd)
	}

	if _, err := BuildServiceCommand(SupervisorSystemd, "reload-daemon", "nginx.service"); err == nil {
		t.Fatal("expected invalid action to be rejected")
	}

	listCmd, err := BuildListServicesCommand(SupervisorSystemd)
	if err != nil || !strings.Contains(listCmd, "systemctl --user list-units") {
		t.Fatalf("unexpected systemd list command: %q err=%v", listCmd, err)
	}
	listCmd, err = BuildListServicesCommand(SupervisorSupervisord)
	if err != nil || listCmd != "supervisorctl status" {
		t.Fatalf("unexpected supervisord list command: %q err=%v", listCmd, err)
	}

	systemdOut := strings.Join([]string{
		"nginx.service            loaded active   running A high performance web server",
		"● worker@1.service       loaded failed   failed  Queue worker 1",
		"cron.service             loaded inactive dead    Regular background program",
		"bad;unit.service         loaded active   running should be skipped",
	}, "\r\n")
	units := ParseSystemdUnits(systemdOut)
	if len(units) != 3 {
		t.Fatalf("expected 3 parsed systemd units, got %d: %+v", len(units), units)
	}
	if units[0].Name != "nginx.service" || units[0].State != "running" {
		t.Fatalf("unexpected unit[0]: %+v", units[0])
	}
	if units[1].Name != "worker@1.service" || units[1].State != "failed" {
		t.Fatalf("unexpected unit[1]: %+v", units[1])
	}
	if units[2].Name != "cron.service" || units[2].State != "stopped" {
		t.Fatalf("unexpected unit[2]: %+v", units[2])
	}

	supOut := strings.Join([]string{
		"workers:laravel_00   RUNNING   pid 4321, uptime 1 day, 0:12:03",
		"scheduler            STOPPED   Not started",
		"broken_proc          FATAL     Exited too quickly (process log may have details)",
		"inject;name          RUNNING   pid 99",
	}, "\n")
	supUnits := ParseSupervisorStatus(supOut)
	if len(supUnits) != 3 {
		t.Fatalf("expected 3 parsed supervisor units, got %d: %+v", len(supUnits), supUnits)
	}
	if supUnits[0].Name != "workers:laravel_00" || supUnits[0].State != "running" || supUnits[0].PID != 4321 {
		t.Fatalf("unexpected supUnits[0]: %+v", supUnits[0])
	}
	if supUnits[1].State != "stopped" {
		t.Fatalf("unexpected supUnits[1]: %+v", supUnits[1])
	}
	if supUnits[2].State != "failed" {
		t.Fatalf("unexpected supUnits[2]: %+v", supUnits[2])
	}
}

func TestLogsCommandAndBoundedRedaction(t *testing.T) {
	cmd, err := BuildLogsCommand(SupervisorSystemd, "nginx.service", 0)
	if err != nil {
		t.Fatalf("BuildLogsCommand systemd: %v", err)
	}
	if cmd != "journalctl --user -u 'nginx.service' -n 200 --no-pager --output=short-iso" {
		t.Fatalf("unexpected journalctl command: %q", cmd)
	}

	cmd, err = BuildLogsCommand(SupervisorSystemd, "nginx.service", 999999)
	if err != nil || !strings.Contains(cmd, "-n 2000") {
		t.Fatalf("expected clamped max lines 2000, got %q err=%v", cmd, err)
	}

	if _, err := BuildLogsCommand(SupervisorSystemd, "nginx.service", -5); err == nil {
		t.Fatal("expected negative line count to be rejected")
	}

	cmd, err = BuildLogsCommand(SupervisorSupervisord, "workers:web_01", 20)
	if err != nil || cmd != "supervisorctl tail -5120 'workers:web_01'" {
		t.Fatalf("unexpected supervisorctl tail command: %q err=%v", cmd, err)
	}

	raw := "line1\nline2 secret=abc\nline3\x07\nline4\n"
	lines, truncated := ParseLogLines(raw, 2, func(s string) string {
		return strings.ReplaceAll(s, "abc", "[REDACTED]")
	})
	if !truncated {
		t.Fatal("expected truncated=true when raw exceeds maxLines")
	}
	if len(lines) != 2 || lines[0] != "line3" || lines[1] != "line4" {
		t.Fatalf("expected last 2 sanitized lines, got %+v", lines)
	}

	lines, truncated = ParseLogLines("token=abc\n", 10, func(s string) string {
		return strings.ReplaceAll(s, "abc", "[REDACTED]")
	})
	if truncated || len(lines) != 1 || lines[0] != "token=[REDACTED]" {
		t.Fatalf("expected redaction hook to run, got lines=%+v truncated=%v", lines, truncated)
	}
}

func TestTunnelMatrixValidationAndProdGuard(t *testing.T) {
	// Reject non-loopback binds.
	for _, badBind := range []string{"0.0.0.0", "::", "192.168.1.10", "10.0.0.1", "example.com"} {
		res := ValidateTunnels([]TunnelSpec{{BindAddr: badBind, LocalPort: 8080, RemotePort: 80}}, "dev", false)
		if res.Valid || len(res.Errors) == 0 {
			t.Errorf("expected bind %q to be rejected, got %+v", badBind, res)
		}
	}

	// Accept loopback binds.
	okRes := ValidateTunnels([]TunnelSpec{
		{BindAddr: "127.0.0.1", LocalPort: 8080, RemotePort: 80},
		{BindAddr: "::1", LocalPort: 8081, RemotePort: 81},
		{BindAddr: "localhost", LocalPort: 8082, RemotePort: 82},
	}, "dev", false)
	if !okRes.Valid || len(okRes.Errors) != 0 {
		t.Fatalf("expected valid loopback matrix, got %+v", okRes)
	}

	// Detect local port conflict across localhost and 127.0.0.1.
	dupRes := ValidateTunnels([]TunnelSpec{
		{BindAddr: "127.0.0.1", LocalPort: 8080, RemotePort: 80},
		{BindAddr: "localhost", LocalPort: 8080, RemotePort: 8080},
	}, "dev", false)
	if dupRes.Valid || len(dupRes.Conflicts) != 1 {
		t.Fatalf("expected 1 port conflict, got %+v", dupRes)
	}

	// Production environments fail closed unless confirmProd=true.
	for _, prodEnv := range []string{"prod", "production", "PROD"} {
		prodRes := ValidateTunnels([]TunnelSpec{{LocalPort: 5432, RemotePort: 5432}}, prodEnv, false)
		if prodRes.Valid || !prodRes.RequiresProdConfirm {
			t.Errorf("expected prod env %q to fail closed without confirmProd, got %+v", prodEnv, prodRes)
		}
		prodOK := ValidateTunnels([]TunnelSpec{{LocalPort: 5432, RemotePort: 5432}}, prodEnv, true)
		if !prodOK.Valid || prodOK.RequiresProdConfirm {
			t.Errorf("expected prod env %q with confirmProd=true to pass, got %+v", prodEnv, prodOK)
		}
	}

	// Remote (-R) tunnels key on RemoteHost:RemotePort, not LocalPort.
	remoteSameLocal := ValidateTunnels([]TunnelSpec{
		{Kind: "remote", BindAddr: "127.0.0.1", LocalPort: 3000, RemoteHost: "127.0.0.1", RemotePort: 8081},
		{Kind: "remote", BindAddr: "127.0.0.1", LocalPort: 3000, RemoteHost: "127.0.0.1", RemotePort: 8082},
		{Kind: "local", BindAddr: "127.0.0.1", LocalPort: 3000, RemoteHost: "127.0.0.1", RemotePort: 5432},
	}, "dev", false)
	if !remoteSameLocal.Valid || len(remoteSameLocal.Conflicts) != 0 {
		t.Fatalf("expected distinct -R remote ports sharing LocalPort to validate, got %+v", remoteSameLocal)
	}
	remoteDup := ValidateTunnels([]TunnelSpec{
		{Kind: "remote", BindAddr: "127.0.0.1", LocalPort: 3000, RemoteHost: "127.0.0.1", RemotePort: 8081},
		{Kind: "remote", BindAddr: "localhost", LocalPort: 3001, RemoteHost: "localhost", RemotePort: 8081},
	}, "dev", false)
	if remoteDup.Valid || len(remoteDup.Conflicts) != 1 {
		t.Fatalf("expected duplicate -R remote endpoint conflict, got %+v", remoteDup)
	}
	if TunnelEndpointKey(TunnelSpec{Kind: "remote", LocalPort: 3000, RemotePort: 8081}) != "remote:127.0.0.1:8081" {
		t.Fatalf("unexpected remote TunnelEndpointKey")
	}
	if TunnelEndpointKey(TunnelSpec{Kind: "local", LocalPort: 3000, RemotePort: 8081}) != "127.0.0.1:3000" {
		t.Fatalf("unexpected local TunnelEndpointKey")
	}
}
