package app

import (
	"fmt"
	"os"
	"regexp"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/share"
)

func TestResolveShareDialTarget(t *testing.T) {
	cfg := config.Config{
		BindAddress: "127.0.0.1",
		TLD:         "test",
		Proxy: config.ProxyConfig{
			HTTPPort:  8080,
			HTTPSPort: 8443,
		},
	}
	cases := []struct {
		name     string
		cfg      config.Config
		provider string
		localURL string
		wantDial string
		wantHost string
	}{
		{
			name:     "cloudflared https .test uses configured proxy port and host header",
			cfg:      cfg,
			provider: "cloudflared",
			localURL: "https://app.test",
			wantDial: "https://127.0.0.1:8443",
			wantHost: "app.test",
		},
		{
			name:     "ngrok http .test uses configured http port and host header",
			cfg:      cfg,
			provider: "ngrok",
			localURL: "http://shop.test",
			wantDial: "http://127.0.0.1:8080",
			wantHost: "shop.test",
		},
		{
			name:     "cloudflared default ports",
			cfg:      config.Config{BindAddress: "127.0.0.1"},
			provider: "cloudflared",
			localURL: "https://demo.test",
			wantDial: "https://127.0.0.1:443",
			wantHost: "demo.test",
		},
		{
			name:     "zrok preserves hostname with non-default port",
			cfg:      cfg,
			provider: "zrok",
			localURL: "https://app.test",
			wantDial: "https://app.test:8443",
			wantHost: "app.test",
		},
		{
			name:     "localtunnel keeps default port without suffix",
			cfg:      config.Config{BindAddress: "127.0.0.1"},
			provider: "localtunnel",
			localURL: "https://shop.test",
			wantDial: "https://shop.test",
			wantHost: "shop.test",
		},
		{
			name:     "loopback URL untouched with empty host header",
			cfg:      cfg,
			provider: "cloudflared",
			localURL: "http://127.0.0.1:5173",
			wantDial: "http://127.0.0.1:5173",
			wantHost: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dial, host := resolveShareDialTarget(tc.cfg, tc.provider, tc.localURL)
			if dial != tc.wantDial || host != tc.wantHost {
				t.Fatalf("got (%q, %q), want (%q, %q)", dial, host, tc.wantDial, tc.wantHost)
			}
		})
	}
}

func TestStartShareTunnelDelegatesTokenAndEmitsLiveOnlyAfterURL(t *testing.T) {
	providerName := fmt.Sprintf("test-app-share-%d", os.Getpid())
	const secret = "saved-keyring-token-77"
	var spec share.ProviderSpec
	if runtime.GOOS == "windows" {
		spec = share.ProviderSpec{
			Name:       providerName,
			BinaryName: "cmd.exe",
			BuildArgs: func(string) []string {
				return []string{"/c", "echo token=%APP_TEST_TOKEN% & echo https://live-app-77.trycloudflare.com & ping -n 20 127.0.0.1 >nul"}
			},
			BuildEnv: func(tok string) []string {
				return []string{"APP_TEST_TOKEN=" + tok}
			},
			URLRegex: regexp.MustCompile(`https://[a-z0-9-]+\.trycloudflare\.com`),
		}
	} else {
		spec = share.ProviderSpec{
			Name:       providerName,
			BinaryName: "sh",
			BuildArgs: func(string) []string {
				return []string{"-c", "echo token=$APP_TEST_TOKEN; echo https://live-app-77.trycloudflare.com; sleep 20"}
			},
			BuildEnv: func(tok string) []string {
				return []string{"APP_TEST_TOKEN=" + tok}
			},
			URLRegex: regexp.MustCompile(`https://[a-z0-9-]+\.trycloudflare\.com`),
		}
	}
	if err := share.RegisterProvider(spec); err != nil {
		t.Fatalf("RegisterProvider: %v", err)
	}

	secrets := newFakeSecretStore()
	if err := secrets.Set("tunnel_token_"+providerName, secret); err != nil {
		t.Fatalf("seed secret: %v", err)
	}

	var mu sync.Mutex
	var emitted [][]share.TunnelInfo
	var notifs []string
	var logs []string

	m := NewSitesModule()
	err := m.Init(Deps{
		Config: func() config.Config {
			return config.Config{TLD: "test", BindAddress: "127.0.0.1"}
		},
		Secrets: secrets,
		Log: func(src, lvl, msg string) {
			mu.Lock()
			logs = append(logs, src+":"+lvl+":"+msg)
			mu.Unlock()
		},
		Notify: func(_, title, body string) {
			mu.Lock()
			notifs = append(notifs, title+"|"+body)
			mu.Unlock()
		},
		EventsEmit: func(name string, data ...any) {
			if name == "share:tunnels-changed" && len(data) > 0 {
				if list, ok := data[0].([]share.TunnelInfo); ok {
					mu.Lock()
					emitted = append(emitted, list)
					mu.Unlock()
				}
			}
		},
	})
	if err != nil {
		t.Fatalf("Init: %v", err)
	}
	defer func() { _ = m.Close() }()

	info, err := m.api.StartShareTunnel("demo.test", providerName, "https://demo.test")
	if err != nil {
		t.Fatalf("StartShareTunnel: %v", err)
	}
	if info.Status != "starting" {
		t.Fatalf("expected initial status starting, got %q", info.Status)
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(notifs)
		mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(notifs) != 1 || notifs[0] != "Share tunnel live: demo.test|https://live-app-77.trycloudflare.com" {
		t.Fatalf("expected single live notification with public URL, got %#v (logs=%#v)", notifs, logs)
	}
	if len(emitted) < 2 {
		t.Fatalf("expected starting and live share:tunnels-changed events, got %d", len(emitted))
	}
}
