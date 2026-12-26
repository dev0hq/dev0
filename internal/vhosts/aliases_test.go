package vhosts

import (
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestValidateAliasesStrict(t *testing.T) {
	ok, err := ValidateAliases([]string{"api.shop.test", "admin.shop.test", "v2-app.test"})
	if err != nil {
		t.Fatalf("expected valid aliases, got %v", err)
	}
	if len(ok) != 3 {
		t.Fatalf("expected 3 aliases, got %d", len(ok))
	}

	badCases := [][]string{
		{"*.shop.test"},
		{"API.shop.test"},
		{"bad alias.test"},
		{"bad.test\n127.0.0.1"},
		{""},
		{"-bad.test"},
		{"bad-.test"},
		{"a.test", "a.test"},
		{strings.Repeat("a", 64) + ".test"},
		{strings.Repeat("a", 250) + ".test"},
	}
	for _, tc := range badCases {
		if _, err := ValidateAliases(tc); err == nil {
			t.Fatalf("expected aliases %v to fail validation", tc)
		}
	}
}

func TestAliasesInHostsAndTLSSANs(t *testing.T) {
	sites := []Site{
		{Domain: "shop.test", Aliases: []string{"api.shop.test", "admin.shop.test"}},
	}
	merged, err := MergeSitesHostsBlock("127.0.0.1 localhost\n", sites, "127.0.0.1")
	if err != nil {
		t.Fatalf("MergeSitesHostsBlock: %v", err)
	}
	for _, want := range []string{"shop.test", "api.shop.test", "admin.shop.test"} {
		if !strings.Contains(merged, "127.0.0.1  "+want) {
			t.Fatalf("expected %s in hosts block:\n%s", want, merged)
		}
	}

	certsDir := t.TempDir()
	crtPath, _, err := GenerateSiteCertWithAliases(certsDir, "shop.test", []string{"api.shop.test", "cdn.shop.test"}, "test")
	if err != nil {
		t.Fatalf("GenerateSiteCertWithAliases: %v", err)
	}
	pemBytes, err := os.ReadFile(crtPath)
	if err != nil {
		t.Fatalf("read cert: %v", err)
	}
	blk, _ := pem.Decode(pemBytes)
	cert, err := x509.ParseCertificate(blk.Bytes)
	if err != nil {
		t.Fatalf("parse cert: %v", err)
	}
	for _, want := range []string{"shop.test", "*.shop.test", "api.shop.test", "cdn.shop.test"} {
		if !slices.Contains(cert.DNSNames, want) {
			t.Fatalf("expected SAN %q in %v", want, cert.DNSNames)
		}
	}
	if _, _, err := GenerateSiteCertWithAliases(certsDir, "shop.test", []string{"evil.com"}, "test"); err == nil {
		t.Fatal("expected alias outside allowed TLD to fail cert generation")
	}
}

func TestRenderCaddyAndApacheAndInjectionRejection(t *testing.T) {
	base := t.TempDir()
	certsDir := filepath.Join(base, "certs")
	phpSite := Site{
		Domain:     "shop.test",
		Aliases:    []string{"api.shop.test"},
		DocRoot:    filepath.Join(base, "shop", "public"),
		Runtime:    "php",
		TLSEnabled: true,
	}
	proxySite := Site{
		Domain:    "vite.test",
		Runtime:   "node",
		ProxyPort: 5173,
	}

	caddyPHP, err := RenderCaddySite(phpSite, "127.0.0.1", certsDir, 9001)
	if err != nil {
		t.Fatalf("RenderCaddySite php: %v", err)
	}
	for _, want := range []string{"shop.test, api.shop.test {", "bind 127.0.0.1", "tls \"", "php_fastcgi 127.0.0.1:9001", "file_server"} {
		if !strings.Contains(caddyPHP, want) {
			t.Fatalf("expected %q in Caddyfile:\n%s", want, caddyPHP)
		}
	}
	caddyProxy, err := RenderCaddySite(proxySite, "127.0.0.1", certsDir, 9000)
	if err != nil {
		t.Fatalf("RenderCaddySite proxy: %v", err)
	}
	if !strings.Contains(caddyProxy, "http://vite.test {") || !strings.Contains(caddyProxy, "reverse_proxy 127.0.0.1:5173") {
		t.Fatalf("unexpected Caddy proxy config:\n%s", caddyProxy)
	}

	apachePHP, err := RenderApacheVhost(phpSite, "127.0.0.1", certsDir, 9002)
	if err != nil {
		t.Fatalf("RenderApacheVhost php: %v", err)
	}
	for _, want := range []string{
		"<VirtualHost 127.0.0.1:443>",
		"ServerName shop.test",
		"ServerAlias api.shop.test",
		"SSLEngine on",
		"SSLCertificateFile \"",
		"SSLCertificateKeyFile \"",
		"SetHandler \"proxy:fcgi://127.0.0.1:9002/\"",
	} {
		if !strings.Contains(apachePHP, want) {
			t.Fatalf("expected %q in Apache config:\n%s", want, apachePHP)
		}
	}

	// Injection rejection
	injCaddy := phpSite
	injCaddy.DocRoot = base + `"; respond "pwn" 200; {`
	if _, err := RenderCaddySite(injCaddy, "127.0.0.1", certsDir, 9000); err == nil {
		t.Fatal("expected Caddy docRoot injection rejected")
	}
	injApache := phpSite
	injApache.DocRoot = base + `"</VirtualHost>\n<VirtualHost *:80>`
	if _, err := RenderApacheVhost(injApache, "127.0.0.1", certsDir, 9000); err == nil {
		t.Fatal("expected Apache docRoot injection rejected")
	}
	injAlias := phpSite
	injAlias.Aliases = []string{"good.test\nrespond evil"}
	if _, err := RenderCaddySite(injAlias, "127.0.0.1", certsDir, 9000); err == nil {
		t.Fatal("expected Caddy alias injection rejected")
	}
	if _, err := RenderApacheVhost(injAlias, "127.0.0.1", certsDir, 9000); err == nil {
		t.Fatal("expected Apache alias injection rejected")
	}
	nginxPHP, err := RenderNginxVhost(phpSite, "127.0.0.1", certsDir, 9001)
	if err != nil {
		t.Fatalf("RenderNginxVhost php: %v", err)
	}
	if strings.Count(nginxPHP, "server_name shop.test api.shop.test;") != 2 {
		t.Fatalf("expected Nginx HTTP+HTTPS blocks to render aliases, got:\n%s", nginxPHP)
	}
	if _, err := RenderNginxVhost(injAlias, "127.0.0.1", certsDir, 9000); err == nil {
		t.Fatal("expected Nginx alias injection rejected")
	}

	// SyncVhosts dispatch
	resCaddy, err := SyncVhosts("caddy", base, certsDir, "127.0.0.1", []Site{phpSite, proxySite}, func(Site) int { return 9000 })
	if err != nil || resCaddy.WebServer != "caddy" || resCaddy.SitesCount != 2 {
		t.Fatalf("SyncVhosts caddy failed: res=%+v err=%v", resCaddy, err)
	}
	resApache, err := SyncVhosts("apache", base, certsDir, "127.0.0.1", []Site{phpSite}, func(Site) int { return 9000 })
	if err != nil || resApache.WebServer != "apache" || resApache.SitesCount != 1 {
		t.Fatalf("SyncVhosts apache failed: res=%+v err=%v", resApache, err)
	}
	if _, err := SyncVhosts("iis", base, certsDir, "127.0.0.1", nil, nil); err == nil {
		t.Fatal("expected unsupported web server error")
	}
}
