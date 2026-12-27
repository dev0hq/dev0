package share

import (
	"encoding/json"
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
	env := filteredTunnelEnv([]string{
		"PATH=C:\\Windows",
		"PATHEXT=.COM;.EXE;.CMD",
		"COMSPEC=C:\\Windows\\System32\\cmd.exe",
		"HOMEDRIVE=C:",
		"HOMEPATH=\\Users\\dev",
		"SECRET_TOKEN=nope",
		"SystemRoot=C:\\Windows",
		"TEMP=C:\\Temp",
		"AWS_SECRET_ACCESS_KEY=nope",
	})
	joined := strings.Join(env, ";")
	if strings.Contains(joined, "SECRET_TOKEN") || strings.Contains(joined, "AWS_SECRET_ACCESS_KEY") {
		t.Fatalf("filteredTunnelEnv leaked secret env vars: %v", env)
	}
	for _, want := range []string{"PATH=", "PATHEXT=", "COMSPEC=", "HOMEDRIVE=", "HOMEPATH=", "SystemRoot=", "TEMP="} {
		if !strings.Contains(joined, want) {
			t.Fatalf("filteredTunnelEnv dropped required env var %q: %v", want, env)
		}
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

func TestZrokAndLocaltunnelRegisteredAndRegexes(t *testing.T) {
	keys := ListProviders()
	found := make(map[string]bool, len(keys))
	for _, k := range keys {
		found[k] = true
	}
	for _, want := range []string{"cloudflared", "ngrok", "zrok", "localtunnel"} {
		if !found[want] {
			t.Fatalf("provider %q not registered; got %v", want, keys)
		}
	}
	zr, _ := providers.Get("zrok")
	if got := zr.URLRegex.FindString("created share at https://abc123.share.zrok.io ready"); got != "https://abc123.share.zrok.io" {
		t.Fatalf("unexpected zrok match %q", got)
	}
	lt, _ := providers.Get("localtunnel")
	if got := lt.URLRegex.FindString("your url is: https://brave-cat-7.loca.lt"); got != "https://brave-cat-7.loca.lt" {
		t.Fatalf("unexpected localtunnel match %q", got)
	}
}

func TestBuildProviderCommandKeepsTokensOutOfArgv(t *testing.T) {
	const secret = "super-secret-tunnel-token-999"
	baseEnv := []string{
		"PATH=C:\\Windows\\System32",
		"UNRELATED_SECRET=must-not-leak",
	}

	cases := []struct {
		name      string
		provider  string
		localURL  string
		opts      StartOptions
		wantBin   string
		wantEnv   string
		wantArgs  []string
		wantMatch string
	}{
		{
			name:      "cloudflared with token and host header",
			provider:  "cloudflared",
			localURL:  "https://127.0.0.1:443",
			opts:      StartOptions{Domain: "demo.example.com", HostHeader: "shop.test", AuthToken: secret},
			wantBin:   "cloudflared",
			wantEnv:   "TUNNEL_TOKEN=" + secret,
			wantArgs:  []string{"tunnel", "run", "--url", "https://127.0.0.1:443", "--http-host-header", "shop.test", "--origin-server-name", "shop.test", "--no-tls-verify"},
			wantMatch: "https://demo.example.com",
		},
		{
			name:      "cloudflared quick tunnel with .test host",
			provider:  "cloudflared",
			localURL:  "https://app.test",
			opts:      StartOptions{},
			wantBin:   "cloudflared",
			wantEnv:   "PATH=",
			wantArgs:  []string{"tunnel", "--url", "https://app.test", "--http-host-header", "app.test", "--origin-server-name", "app.test", "--no-tls-verify"},
			wantMatch: "https://demo-quick.trycloudflare.com",
		},
		{
			name:      "ngrok with domain host header and token",
			provider:  "ngrok",
			localURL:  "https://127.0.0.1:443",
			opts:      StartOptions{Domain: "app.ngrok-free.app", HostHeader: "app.test", AuthToken: secret},
			wantBin:   "ngrok",
			wantEnv:   "NGROK_AUTHTOKEN=" + secret,
			wantArgs:  []string{"http", "https://127.0.0.1:443", "--log=stdout", "--log-format=logfmt", "--host-header=app.test", "--domain=app.ngrok-free.app"},
			wantMatch: "https://app.ngrok-free.app",
		},
		{
			name:      "zrok reserved with token",
			provider:  "zrok",
			localURL:  "http://127.0.0.1:3000",
			opts:      StartOptions{Subdomain: "my-demo", AuthToken: secret},
			wantBin:   "zrok",
			wantEnv:   "ZROK_ENABLE_TOKEN=" + secret,
			wantArgs:  []string{"share", "reserved", "--headless", "my-demo"},
			wantMatch: "https://my-demo.share.zrok.io",
		},
		{
			name:      "zrok public https adds insecure",
			provider:  "zrok",
			localURL:  "https://app.test",
			opts:      StartOptions{},
			wantBin:   "zrok",
			wantEnv:   "PATH=",
			wantArgs:  []string{"share", "public", "--headless", "--insecure", "https://app.test"},
			wantMatch: "https://my-demo.share.zrok.io",
		},
		{
			name:      "localtunnel test host https subdomain and token",
			provider:  "localtunnel",
			localURL:  "https://shop.test",
			opts:      StartOptions{Subdomain: "my-shop", AuthToken: secret},
			wantBin:   "lt",
			wantEnv:   "LOCALTUNNEL_AUTH_TOKEN=" + secret,
			wantArgs:  []string{"--port", "443", "--local-host", "shop.test", "--local-https", "--allow-invalid-cert", "--subdomain", "my-shop"},
			wantMatch: "https://my-shop.loca.lt",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bin, args, env, urlRe, err := BuildProviderCommand(tc.provider, tc.localURL, tc.opts, baseEnv)
			if err != nil {
				t.Fatalf("BuildProviderCommand failed: %v", err)
			}
			if bin != tc.wantBin {
				t.Fatalf("got bin %q, want %q", bin, tc.wantBin)
			}
			joinedArgs := strings.Join(args, " ")
			if strings.Contains(joinedArgs, secret) {
				t.Fatalf("SECRET LEAKED IN ARGV for %s: %v", tc.provider, args)
			}
			if joinedArgs != strings.Join(tc.wantArgs, " ") {
				t.Fatalf("got args %v, want %v", args, tc.wantArgs)
			}
			joinedEnv := strings.Join(env, "\n")
			if !strings.Contains(joinedEnv, tc.wantEnv) {
				t.Fatalf("expected env var %q in %v", tc.wantEnv, env)
			}
			if strings.Contains(joinedEnv, "UNRELATED_SECRET") {
				t.Fatalf("unrelated secret leaked in env: %v", env)
			}
			if got := urlRe.FindString(tc.wantMatch); got != tc.wantMatch {
				t.Fatalf("urlRe %q did not match %q", urlRe.String(), tc.wantMatch)
			}
		})
	}
}

func TestValidateTunnelOptionsAndJSONRedaction(t *testing.T) {
	if got, err := ValidateSubdomain("My-App"); err != nil || got != "my-app" {
		t.Fatalf("expected normalized subdomain, got %q err=%v", got, err)
	}
	for _, bad := range []string{"-lead", "trail-", "has.dot", "has space", "a/b", "a\nb"} {
		if _, err := ValidateSubdomain(bad); err == nil {
			t.Errorf("expected subdomain rejection for %q", bad)
		}
	}
	if got, err := ValidateDomain("Demo.Example.COM"); err != nil || got != "demo.example.com" {
		t.Fatalf("expected normalized domain, got %q err=%v", got, err)
	}
	for _, bad := range []string{"-bad.com", "https://a.com", "localhost", "a.com/", "a..com", "bad domain.com", "a.com."} {
		if _, err := ValidateDomain(bad); err == nil {
			t.Errorf("expected domain rejection for %q", bad)
		}
	}
	if _, err := ValidateAuthToken("bad\ntoken"); err == nil {
		t.Fatal("expected newline auth token rejection")
	}
	rawJSON, err := json.Marshal(StartOptions{Subdomain: "s", Domain: "a.example.com", AuthToken: "TOP_SECRET"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawJSON), "TOP_SECRET") {
		t.Fatalf("StartOptions leaked AuthToken in JSON: %s", string(rawJSON))
	}
	if _, err := ValidateHostHeader("bad host"); err == nil {
		t.Fatal("expected invalid host header rejection")
	}
	if got, err := ValidateHostHeader("Shop.TEST"); err != nil || got != "shop.test" {
		t.Fatalf("expected normalized host header, got %q err=%v", got, err)
	}
}

func TestListProviderStatusesIncludesHints(t *testing.T) {
	statuses := ListProviderStatuses()
	found := make(map[string]ProviderStatus, len(statuses))
	for _, s := range statuses {
		found[s.Name] = s
	}
	for _, name := range []string{"cloudflared", "ngrok", "zrok", "localtunnel"} {
		st, ok := found[name]
		if !ok {
			t.Fatalf("missing provider status for %q; got %+v", name, statuses)
		}
		if st.InstallHint == "" {
			t.Fatalf("expected non-empty InstallHint for %q", name)
		}
		if st.BinaryName == "" {
			t.Fatalf("expected non-empty BinaryName for %q", name)
		}
	}
}

func TestManagerOnChangeReadyAndRedactedDiagnosticError(t *testing.T) {
	const secret = "tok_secret_value_12345"
	readyName := fmt.Sprintf("test-ready-%d", os.Getpid())
	failName := fmt.Sprintf("test-fail-%d", os.Getpid())

	if runtime.GOOS == "windows" {
		_ = RegisterProvider(ProviderSpec{
			Name:       readyName,
			BinaryName: "cmd.exe",
			BuildArgs: func(string) []string {
				return []string{"/c", "echo INF Registered tunnel connection connIndex=0 & ping -n 20 127.0.0.1 >nul"}
			},
			URLRegex:   regexp.MustCompile(`https://[a-z0-9-]+\.trycloudflare\.com`),
			ReadyRegex: regexp.MustCompile(`(?i)registered tunnel connection`),
		})
		_ = RegisterProvider(ProviderSpec{
			Name:       failName,
			BinaryName: "cmd.exe",
			BuildArgs: func(string) []string {
				return []string{"/c", "echo ERR_NGROK_105 invalid token " + secret + " 1>&2 & exit /b 1"}
			},
			URLRegex: regexp.MustCompile(`https://[a-z0-9-]+\.trycloudflare\.com`),
		})
	} else {
		_ = RegisterProvider(ProviderSpec{
			Name:       readyName,
			BinaryName: "sh",
			BuildArgs: func(string) []string {
				return []string{"-c", "echo 'INF Registered tunnel connection connIndex=0'; sleep 20"}
			},
			URLRegex:   regexp.MustCompile(`https://[a-z0-9-]+\.trycloudflare\.com`),
			ReadyRegex: regexp.MustCompile(`(?i)registered tunnel connection`),
		})
		_ = RegisterProvider(ProviderSpec{
			Name:       failName,
			BinaryName: "sh",
			BuildArgs: func(string) []string {
				return []string{"-c", "echo 'ERR_NGROK_105 invalid token " + secret + "' >&2; exit 1"}
			},
			URLRegex: regexp.MustCompile(`https://[a-z0-9-]+\.trycloudflare\.com`),
		})
	}

	m := NewManager()
	defer m.Close()
	events := make(chan TunnelInfo, 16)
	m.SetOnChange(func(changed TunnelInfo, _ []TunnelInfo) {
		events <- changed
	})

	if _, err := m.StartWithOptions("named.test", readyName, "https://127.0.0.1:443", StartOptions{
		Domain:    "named.example.com",
		AuthToken: secret,
	}); err != nil {
		t.Fatalf("StartWithOptions ready: %v", err)
	}
	sawLive := false
	timeout := time.After(3 * time.Second)
	for !sawLive {
		select {
		case ev := <-events:
			if ev.Site == "named.test" && ev.Status == "live" && ev.PublicURL == "https://named.example.com" {
				sawLive = true
			}
		case <-timeout:
			t.Fatalf("timed out waiting for named tunnel live event; list=%#v", m.List())
		}
	}
	_ = m.Stop("named.test")

	if _, err := m.StartWithOptions("broken.test", failName, "http://127.0.0.1:80", StartOptions{
		AuthToken: secret,
	}); err != nil {
		t.Fatalf("StartWithOptions fail: %v", err)
	}
	sawErr := false
	timeout = time.After(3 * time.Second)
	for !sawErr {
		select {
		case ev := <-events:
			if ev.Site == "broken.test" && ev.Status == "error" {
				if strings.Contains(ev.LastError, secret) {
					t.Fatalf("secret leaked in LastError: %q", ev.LastError)
				}
				if !strings.Contains(ev.LastError, "ERR_NGROK_105") || !strings.Contains(ev.LastError, "[REDACTED]") {
					t.Fatalf("expected redacted ERR_NGROK_105 diagnostic, got %q", ev.LastError)
				}
				sawErr = true
			}
		case <-timeout:
			t.Fatalf("timed out waiting for error diagnostic event; list=%#v", m.List())
		}
	}
}
