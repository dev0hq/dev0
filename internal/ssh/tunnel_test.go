package ssh

import (
	"testing"
)

func TestStartRemoteTunnelRejectsNonLoopbackLocalAddr(t *testing.T) {
	mgr := NewManager(t.TempDir(), nil)
	for _, badAddr := range []string{
		"",
		"192.168.1.10:3000",
		"10.0.0.5:8080",
		"0.0.0.0:3000",
		"[::]:3000",
		"127.0.0.1:0",
		"example.com:80",
	} {
		if _, err := mgr.StartRemoteTunnel("t1", "nonexistent-host", 8080, badAddr); err == nil {
			t.Errorf("StartRemoteTunnel accepted non-loopback localAddr %q", badAddr)
		}
	}
}

func TestParseLoopbackAddrPortPreservesIPv6(t *testing.T) {
	host, port, err := parseLoopbackAddrPort("[::1]:5432")
	if err != nil || host != "::1" || port != 5432 {
		t.Fatalf("expected (::1, 5432, nil), got (%q, %d, %v)", host, port, err)
	}
	host, port, err = parseLoopbackAddrPort("127.0.0.1:8080")
	if err != nil || host != "127.0.0.1" || port != 8080 {
		t.Fatalf("expected (127.0.0.1, 8080, nil), got (%q, %d, %v)", host, port, err)
	}
	host, port, err = parseLoopbackAddrPort("[::ffff:127.0.0.1]:9000")
	if err != nil || host != "127.0.0.1" || port != 9000 {
		t.Fatalf("expected unmapped (127.0.0.1, 9000, nil), got (%q, %d, %v)", host, port, err)
	}
	for _, bad := range []string{"[::1]:0", "[fe80::1%eth0]:22", "0.0.0.0:80"} {
		if _, _, err := parseLoopbackAddrPort(bad); err == nil {
			t.Errorf("expected rejection for %q", bad)
		}
	}
}
