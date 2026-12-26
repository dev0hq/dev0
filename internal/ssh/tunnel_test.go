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
