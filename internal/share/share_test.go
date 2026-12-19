package share

import (
	"fmt"
	"os"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestProvidersRegisteredAndURLRegexMatches(t *testing.T) {
	keys := ListProviders()
	if len(keys) < 2 {
		t.Fatalf("expected cloudflared and ngrok registered, got %v", keys)
	}
	cf, ok := providers.Get("cloudflared")
	if !ok {
		t.Fatalf("cloudflared missing")
	}
	got := cf.URLRegex.FindString("Your quick tunnel is live at https://bright-wolf-42.trycloudflare.com ready")
	if got != "https://bright-wolf-42.trycloudflare.com" {
		t.Fatalf("unexpected regex match %q", got)
	}
	ng, ok := providers.Get("ngrok")
	if !ok {
		t.Fatalf("ngrok missing")
	}
	got2 := ng.URLRegex.FindString("url=https://abc123.ngrok-free.app addr=127.0.0.1:80")
	if got2 != "https://abc123.ngrok-free.app" {
		t.Fatalf("unexpected ngrok match %q", got2)
	}
}

func TestScanPipeHandlesOversizedLines(t *testing.T) {
	re := regexp.MustCompile(`https://[a-z0-9-]+\.trycloudflare\.com`)
	payload := strings.Repeat("x", 128<<10) + " https://long-line-99.trycloudflare.com trailing\n"
	var got string
	scanPipe(strings.NewReader(payload), re, func(m string) {
		got = m
	})
	if got != "https://long-line-99.trycloudflare.com" {
		t.Fatalf("expected URL past 128 KiB line, got %q", got)
	}

	// URL straddling the 64 KiB flush boundary.
	url := "https://boundary-check-7.trycloudflare.com"
	boundaryPayload := strings.Repeat("y", maxTunnelLineBytes-12) + url + "\n"
	got = ""
	scanPipe(strings.NewReader(boundaryPayload), re, func(m string) {
		got = m
	})
	if got != url {
		t.Fatalf("expected URL straddling 64 KiB boundary, got %q", got)
	}
}

func TestManagerRecentListBounded(t *testing.T) {
	m := NewManager()
	m.mu.Lock()
	for i := 0; i < maxRecentTunnels+5; i++ {
		m.recordRecentLocked(TunnelInfo{Site: fmt.Sprintf("site-%d.test", i), Status: "stopped"})
	}
	m.mu.Unlock()
	list := m.List()
	if len(list) != maxRecentTunnels {
		t.Fatalf("expected %d recent tunnels, got %d", maxRecentTunnels, len(list))
	}
	if list[0].Site != fmt.Sprintf("site-%d.test", maxRecentTunnels+4) {
		t.Fatalf("expected newest entry first, got %q", list[0].Site)
	}
}

func TestManagerStartReplacesAndStopsTunnel(t *testing.T) {
	name := fmt.Sprintf("test-proc-%d", os.Getpid())
	var spec ProviderSpec
	if runtime.GOOS == "windows" {
		spec = ProviderSpec{
			Name:       name,
			BinaryName: "cmd.exe",
			BuildArgs: func(localURL string) []string {
				return []string{"/c", "echo https://unit-test-1.trycloudflare.com & ping -n 20 127.0.0.1 >nul"}
			},
			URLRegex: regexp.MustCompile(`https://[a-z0-9-]+\.trycloudflare\.com`),
		}
	} else {
		spec = ProviderSpec{
			Name:       name,
			BinaryName: "sh",
			BuildArgs: func(localURL string) []string {
				return []string{"-c", "echo https://unit-test-1.trycloudflare.com; sleep 20"}
			},
			URLRegex: regexp.MustCompile(`https://[a-z0-9-]+\.trycloudflare\.com`),
		}
	}
	if err := RegisterProvider(spec); err != nil {
		t.Fatalf("RegisterProvider: %v", err)
	}
	m := NewManager()
	defer m.Close()

	first, err := m.Start("demo.test", name, "http://127.0.0.1:80")
	if err != nil {
		t.Fatalf("Start first: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	live := false
	for time.Now().Before(deadline) {
		for _, ti := range m.List() {
			if ti.Site == "demo.test" && ti.Status == "live" && ti.PublicURL == "https://unit-test-1.trycloudflare.com" {
				live = true
				break
			}
		}
		if live {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !live {
		t.Fatalf("tunnel did not become live; list=%#v", m.List())
	}

	second, err := m.Start("demo.test", name, "http://127.0.0.1:81")
	if err != nil {
		t.Fatalf("Start replacement: %v", err)
	}
	if second.PID == first.PID {
		t.Fatalf("expected replacement process with distinct PID, both %d", second.PID)
	}
	if err := m.Stop("demo.test"); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if len(m.List()) != 0 {
		t.Fatalf("expected empty list after Stop, got %#v", m.List())
	}
}

func TestValidateLocalURLAndProviderRegistration(t *testing.T) {
	for _, good := range []string{"http://127.0.0.1:8080", "https://localhost:8443", "http://[::1]:8000", "https://my-app.test"} {
		if err := ValidateLocalURL(good); err != nil {
			t.Errorf("expected valid localURL %q, got %v", good, err)
		}
	}
	if err := ValidateLocalURL("http://my-app.local", "local"); err != nil {
		t.Errorf("expected custom allowedTLD to pass, got %v", err)
	}
	for _, bad := range []string{
		"",
		"-url=http://127.0.0.1",
		"ftp://127.0.0.1",
		"http://user:pass@127.0.0.1:80",
		"https://example.com",
		"http://test",
		"http://-bad.test",
		"http://127.0.0.1:80\nfoo",
	} {
		if err := ValidateLocalURL(bad); err == nil {
			t.Errorf("expected rejection for localURL %q", bad)
		}
	}
	if err := RegisterProvider(ProviderSpec{Name: "bad-nil-args", BinaryName: "x", URLRegex: regexp.MustCompile("https://.*")}); err == nil {
		t.Fatal("expected rejection for nil BuildArgs")
	}
	if err := RegisterProvider(ProviderSpec{Name: "bad-nil-regex", BinaryName: "x", BuildArgs: func(s string) []string { return []string{s} }}); err == nil {
		t.Fatal("expected rejection for nil URLRegex")
	}
	env := filteredTunnelEnv([]string{"PATH=C:\\Windows", "SECRET_TOKEN=nope", "SystemRoot=C:\\Windows", "TEMP=C:\\Temp", "AWS_SECRET_ACCESS_KEY=nope"})
	joined := strings.Join(env, ";")
	if strings.Contains(joined, "SECRET_TOKEN") || strings.Contains(joined, "AWS_SECRET_ACCESS_KEY") {
		t.Fatalf("filteredTunnelEnv leaked secret env vars: %v", env)
	}
	if !strings.Contains(joined, "PATH=") || !strings.Contains(joined, "SystemRoot=") || !strings.Contains(joined, "TEMP=") {
		t.Fatalf("filteredTunnelEnv dropped required env vars: %v", env)
	}
}

func TestManagerRecordsPublicURLOnlyOnce(t *testing.T) {
	name := fmt.Sprintf("test-once-%d", os.Getpid())
	var spec ProviderSpec
	if runtime.GOOS == "windows" {
		spec = ProviderSpec{
			Name:       name,
			BinaryName: "cmd.exe",
			BuildArgs: func(localURL string) []string {
				return []string{"/c", "echo https://first-url-1.trycloudflare.com & echo https://second-url-2.trycloudflare.com & ping -n 20 127.0.0.1 >nul"}
			},
			URLRegex: regexp.MustCompile(`https://[a-z0-9-]+\.trycloudflare\.com`),
		}
	} else {
		spec = ProviderSpec{
			Name:       name,
			BinaryName: "sh",
			BuildArgs: func(localURL string) []string {
				return []string{"-c", "echo https://first-url-1.trycloudflare.com; echo https://second-url-2.trycloudflare.com; sleep 20"}
			},
			URLRegex: regexp.MustCompile(`https://[a-z0-9-]+\.trycloudflare\.com`),
		}
	}
	if err := RegisterProvider(spec); err != nil {
		t.Fatalf("RegisterProvider: %v", err)
	}
	m := NewManager()
	defer m.Close()
	if _, err := m.Start("once.test", name, "http://127.0.0.1:8080"); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if _, err := m.Start("app.local", name, "http://app.local"); err == nil {
		t.Fatal("expected custom TLD rejected without allowedTLDs")
	}
	if _, err := m.Start("app.local", name, "http://app.local", "local"); err != nil {
		t.Fatalf("expected custom TLD accepted with allowedTLDs: %v", err)
	}
	_ = m.Stop("app.local")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		for _, ti := range m.List() {
			if ti.Site == "once.test" && ti.Status == "live" {
				if ti.PublicURL != "https://first-url-1.trycloudflare.com" {
					t.Fatalf("expected first URL to stick, got %q", ti.PublicURL)
				}
				time.Sleep(150 * time.Millisecond)
				for _, ti2 := range m.List() {
					if ti2.Site == "once.test" && ti2.PublicURL != "https://first-url-1.trycloudflare.com" {
						t.Fatalf("expected PublicURL not to be overwritten, got %q", ti2.PublicURL)
					}
				}
				return
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("tunnel did not become live: %#v", m.List())
}
