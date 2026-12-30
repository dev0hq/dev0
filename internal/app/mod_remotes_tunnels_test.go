package app

import (
	"testing"

	"github.com/dev0hq/dev0/internal/remote"
	"github.com/dev0hq/dev0/internal/ssh"
)

func TestRemoteTunnelEndpointsNormalization(t *testing.T) {
	t.Run("local IPv6 bind", func(t *testing.T) {
		kind, bind, localAddr, remoteAddr, err := remoteTunnelEndpoints(remote.TunnelSpec{
			Kind:       "local",
			BindAddr:   "::1",
			LocalPort:  15432,
			RemoteHost: "127.0.0.1",
			RemotePort: 5432,
		})
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if kind != "local" || bind != "::1" || localAddr != "[::1]:15432" || remoteAddr != "127.0.0.1:5432" {
			t.Fatalf("got kind=%q bind=%q local=%q remote=%q", kind, bind, localAddr, remoteAddr)
		}
	})

	t.Run("remote localhost normalized to 127.0.0.1", func(t *testing.T) {
		kind, bind, localAddr, remoteAddr, err := remoteTunnelEndpoints(remote.TunnelSpec{
			Kind:       "remote",
			BindAddr:   "localhost",
			LocalPort:  3000,
			RemoteHost: "localhost",
			RemotePort: 8080,
		})
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if kind != "remote" || bind != "127.0.0.1" || localAddr != "127.0.0.1:3000" || remoteAddr != "127.0.0.1:8080" {
			t.Fatalf("got kind=%q bind=%q local=%q remote=%q", kind, bind, localAddr, remoteAddr)
		}
	})

	t.Run("socks empty target and IPv6 bind", func(t *testing.T) {
		kind, bind, localAddr, remoteAddr, err := remoteTunnelEndpoints(remote.TunnelSpec{
			Kind:      "socks",
			BindAddr:  "::1",
			LocalPort: 1080,
		})
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if kind != "socks" || bind != "::1" || localAddr != "[::1]:1080" || remoteAddr != "" {
			t.Fatalf("got kind=%q bind=%q local=%q remote=%q", kind, bind, localAddr, remoteAddr)
		}
	})
}

func TestStartRemoteTunnelsNormalizesSocksReverseAndBindAddr(t *testing.T) {
	mod, _ := newTestRemotesModule(t, nil)
	var gotRemoteAddrs []string
	ctrl := &captureRemoteTunnelCtrl{
		fakeRemoteTunnelCtrl: newFakeRemoteTunnelCtrl(),
		onStart: func(_ string, _ string, _ int, remoteAddr string, _ RemoteTunnelMeta) {
			gotRemoteAddrs = append(gotRemoteAddrs, remoteAddr)
		},
	}
	mod.tunnelCtrl = ctrl

	box := remote.Devbox{
		ID:         "norm-box",
		Name:       "Norm Box",
		Host:       "norm.internal",
		Port:       22,
		User:       "dev",
		Env:        "dev",
		Supervisor: remote.SupervisorSystemd,
		SSHHostID:  "ssh_norm",
		Tunnels: []remote.TunnelSpec{
			{Name: "socks", Kind: "socks", BindAddr: "::1", LocalPort: 1080},
			{Name: "rev", Kind: "remote", BindAddr: "localhost", LocalPort: 3000, RemoteHost: "localhost", RemotePort: 8080},
		},
	}
	if _, err := mod.api.SaveRemote(box); err != nil {
		t.Fatal(err)
	}
	if _, err := mod.api.TrustRemote(box.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := mod.api.StartRemoteTunnels(box.ID, false); err != nil {
		t.Fatalf("StartRemoteTunnels: %v", err)
	}
	if len(gotRemoteAddrs) != 2 {
		t.Fatalf("expected 2 tunnels started, got %v", gotRemoteAddrs)
	}
	if gotRemoteAddrs[0] != "" {
		t.Fatalf("expected empty remoteAddr for socks tunnel, got %q", gotRemoteAddrs[0])
	}
	if gotRemoteAddrs[1] != "127.0.0.1:8080" {
		t.Fatalf("expected localhost normalized to 127.0.0.1:8080, got %q", gotRemoteAddrs[1])
	}
	if ctrl.metaLog[0].BindAddr != "::1" || ctrl.metaLog[1].BindAddr != "127.0.0.1" {
		t.Fatalf("expected BindAddr forwarded cleanly, got %+v", ctrl.metaLog)
	}
}

type captureRemoteTunnelCtrl struct {
	*fakeRemoteTunnelCtrl
	onStart func(id, hostID string, localPort int, remoteAddr string, meta RemoteTunnelMeta)
}

func (c *captureRemoteTunnelCtrl) StartTunnelWithMeta(id, hostID string, localPort int, remoteAddr string, meta RemoteTunnelMeta) (ssh.TunnelStatus, error) {
	c.onStart(id, hostID, localPort, remoteAddr, meta)
	return c.fakeRemoteTunnelCtrl.StartTunnelWithMeta(id, hostID, localPort, remoteAddr, meta)
}
