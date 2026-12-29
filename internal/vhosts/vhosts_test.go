package vhosts

import (
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestMergeHostsBlockIsIdempotent(t *testing.T) {
	orig := "127.0.0.1 localhost\n"
	first, err := MergeHostsBlock(orig, []string{"shop-api.test", "billing.test"}, "127.0.0.1")
	if err != nil {
		t.Fatalf("first merge: %v", err)
	}
	second, err := MergeHostsBlock(first, []string{"billing.test", "shop-api.test"}, "127.0.0.1")
	if err != nil {
		t.Fatalf("second merge: %v", err)
	}
	if first != second {
		t.Fatalf("hosts merge not idempotent:\n---1---\n%s\n---2---\n%s", first, second)
	}
	if !strings.Contains(first, "127.0.0.1 localhost") {
		t.Fatalf("lost existing localhost entry")
	}
	if !strings.Contains(first, HostsBeginMarker) || !strings.Contains(first, HostsEndMarker) {
		t.Fatalf("missing managed block markers")
	}
}

func TestValidateDomainRejectsInjection(t *testing.T) {
	bad := []string{"../evil.test", "bad domain.test", "a.test\n127.0.0.1 evil.com", ""}
	for _, d := range bad {
		if err := ValidateDomain(d); err == nil {
			t.Fatalf("expected error for invalid domain %q", d)
		}
	}
	if err := ValidateDomain("shop-api.test"); err != nil {
		t.Fatalf("unexpected error for valid domain: %v", err)
	}
}

func TestGenerateSiteCertAndRenderNginx(t *testing.T) {
	certsDir := t.TempDir()
	crt, key, err := GenerateSiteCert(certsDir, "shop-api.test")
	if err != nil {
		t.Fatalf("GenerateSiteCert: %v", err)
	}
	if _, err := os.Stat(crt); err != nil {
		t.Fatalf("missing cert: %v", err)
	}
	if _, err := os.Stat(key); err != nil {
		t.Fatalf("missing key: %v", err)
	}
	conf, err := RenderNginxVhost(Site{
		Domain:     "shop-api.test",
		DocRoot:    filepath.Join(certsDir, "public"),
		Runtime:    "php",
		TLSEnabled: true,
	}, "127.0.0.1", certsDir, 9000)
	if err != nil {
		t.Fatalf("RenderNginxVhost: %v", err)
	}
	if !strings.Contains(conf, "listen 127.0.0.1:443 ssl;") || !strings.Contains(conf, "http2 on;") || !strings.Contains(conf, "return 301 https://$host$request_uri;") || !strings.Contains(conf, "client_max_body_size 100m;") || !strings.Contains(conf, "fastcgi_pass 127.0.0.1:9000;") {
		t.Fatalf("unexpected nginx config:\n%s", conf)
	}
}

func TestWriteEnvCreatesBackup(t *testing.T) {
	dir := t.TempDir()
	if _, err := WriteEnv(dir, "A=1\n"); err != nil {
		t.Fatalf("initial WriteEnv: %v", err)
	}
	bak, err := WriteEnv(dir, "A=2\n")
	if err != nil || bak == "" {
		t.Fatalf("expected backup on overwrite, bak=%q err=%v", bak, err)
	}
	got, _ := ReadEnv(dir)
	if got != "A=2\n" {
		t.Fatalf("unexpected .env content %q", got)
	}
}

func TestWriteEnvPrunesBackupsAndCleansTemp(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 8; i++ {
		if _, err := WriteEnv(dir, "V="+string(rune('0'+i))+"\n"); err != nil {
			t.Fatalf("WriteEnv %d: %v", i, err)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	backups := 0
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".env.bak-") {
			backups++
		}
		if strings.Contains(e.Name(), ".tmp") {
			t.Fatalf("leftover temp file: %s", e.Name())
		}
	}
	if backups > maxEnvBackups {
		t.Fatalf("expected at most %d backups, got %d", maxEnvBackups, backups)
	}
	if got, _ := ReadEnv(dir); got != "V=7\n" {
		t.Fatalf("unexpected final .env content %q", got)
	}
}

func TestGenerateSiteCertRejectsCorruptCAPEM(t *testing.T) {
	certsDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(certsDir, "dev0-root-ca.crt"), []byte("not-a-pem"), 0o644)
	_ = os.WriteFile(filepath.Join(certsDir, "dev0-root-ca.key"), []byte("not-a-key"), 0o600)
	if _, _, err := GenerateSiteCert(certsDir, "shop.test"); err == nil {
		t.Fatal("expected error for corrupt CA PEM")
	}
}

func TestSyncHostsFileAtomic(t *testing.T) {
	dir := t.TempDir()
	hostsPath := filepath.Join(dir, "hosts")
	_ = os.WriteFile(hostsPath, []byte("127.0.0.1 localhost\n"), 0o644)
	if err := SyncHostsFile(hostsPath, []string{"demo.test"}, "127.0.0.1"); err != nil {
		t.Fatalf("SyncHostsFile: %v", err)
	}
	data, err := os.ReadFile(hostsPath)
	if err != nil || !strings.Contains(string(data), "demo.test") {
		t.Fatalf("unexpected hosts content: %q (%v)", string(data), err)
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.Contains(e.Name(), ".tmp") {
			t.Fatalf("leftover temp file: %s", e.Name())
		}
	}
}

func TestMergeHostsBlockRejectsNonLoopbackAndAnchorsLines(t *testing.T) {
	if _, err := MergeHostsBlock("", []string{"app.test"}, "0.0.0.0"); err == nil {
		t.Fatal("expected non-loopback bind address rejection")
	}
	if _, err := MergeHostsBlock("", []string{"app.test"}, "127.0.0.1\n1.2.3.4"); err == nil {
		t.Fatal("expected newline injection rejection")
	}
	existing := "# comment referencing # BEGIN DEV0 marker\n127.0.0.1 localhost\n# comment # END DEV0\n"
	merged, err := MergeHostsBlock(existing, []string{"app.test"}, "::1")
	if err != nil {
		t.Fatalf("MergeHostsBlock IPv6: %v", err)
	}
	if !strings.Contains(merged, "# comment referencing # BEGIN DEV0 marker") {
		t.Fatalf("comment line was corrupted:\n%s", merged)
	}
	if !strings.Contains(merged, "::1  app.test") {
		t.Fatalf("missing IPv6 loopback entry:\n%s", merged)
	}
}

func TestLocalDomainAndConstrainedCA(t *testing.T) {
	if err := ValidateLocalDomain("app.test", "test"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if err := ValidateLocalDomain("google.com", "test"); err == nil {
		t.Fatal("expected public domain rejection")
	}

	root := t.TempDir()
	proj := filepath.Join(root, "evil")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proj, ".dev0.json"), []byte(`{"domain":"google.com","runtime":"static","docRoot":"../../outside"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	sites := DiscoverSites([]string{root}, "test", t.TempDir())
	if len(sites) != 1 {
		t.Fatalf("expected 1 site, got %d", len(sites))
	}
	if sites[0].Domain != "evil.test" {
		t.Fatalf("expected .dev0.json domain override outside TLD to be ignored, got %q", sites[0].Domain)
	}
	if sites[0].DocRoot != proj {
		t.Fatalf("expected traversing docRoot to fall back to %q, got %q", proj, sites[0].DocRoot)
	}

	certsDir := t.TempDir()
	caPath, _, err := EnsureLocalCA(certsDir)
	if err != nil {
		t.Fatalf("EnsureLocalCA: %v", err)
	}
	caPEM, _ := os.ReadFile(caPath)
	blk, _ := pem.Decode(caPEM)
	caCert, err := x509.ParseCertificate(blk.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if !caCert.PermittedDNSDomainsCritical || len(caCert.PermittedDNSDomains) != 1 || caCert.PermittedDNSDomains[0] != ".test" {
		t.Fatalf("unexpected CA name constraints: critical=%v domains=%v", caCert.PermittedDNSDomainsCritical, caCert.PermittedDNSDomains)
	}
	if _, _, err := GenerateSiteCert(certsDir, "example.com"); err == nil {
		t.Fatal("expected GenerateSiteCert to reject domain outside allowed TLD")
	}
}

func TestRenderNginxVhostValidatesInputs(t *testing.T) {
	certsDir := t.TempDir()
	base := Site{Domain: "app.test", Runtime: "php", DocRoot: filepath.Join(certsDir, "public")}
	if _, err := RenderNginxVhost(base, "0.0.0.0", certsDir, 9000); err == nil {
		t.Fatal("expected non-loopback bind rejection")
	}
	if _, err := RenderNginxVhost(base, "127.0.0.1", certsDir, 0); err == nil {
		t.Fatal("expected invalid PHP port rejection")
	}
	proxy := Site{Domain: "app.test", Runtime: "node", ProxyPort: 70000}
	if _, err := RenderNginxVhost(proxy, "127.0.0.1", certsDir, 9000); err == nil {
		t.Fatal("expected invalid proxy port rejection")
	}
	inj := Site{Domain: "app.test", Runtime: "php", DocRoot: certsDir + `"; include /etc/evil; #`}
	if _, err := RenderNginxVhost(inj, "127.0.0.1", certsDir, 9000); err == nil {
		t.Fatal("expected docRoot injection rejection")
	}
	conf, err := RenderNginxVhost(base, "::1", certsDir, 9000)
	if err != nil {
		t.Fatalf("RenderNginxVhost IPv6: %v", err)
	}
	if !strings.Contains(conf, "listen [::1]:80;") || !strings.Contains(conf, "fastcgi_pass [::1]:9000;") {
		t.Fatalf("expected bracketed IPv6 listen and fastcgi_pass directives:\n%s", conf)
	}
	wsConf, err := RenderNginxVhost(Site{Domain: "vite.test", Runtime: "node", ProxyPort: 5173}, "::1", certsDir, 9000)
	if err != nil {
		t.Fatalf("RenderNginxVhost proxy IPv6: %v", err)
	}
	for _, want := range []string{"proxy_pass http://[::1]:5173;", "proxy_http_version 1.1;", "proxy_set_header Upgrade $http_upgrade;", "proxy_set_header Connection $connection_upgrade;"} {
		if !strings.Contains(wsConf, want) {
			t.Fatalf("expected %q in proxy nginx config:\n%s", want, wsConf)
		}
	}
}

func TestRunElevatedHelperRejectsDisallowedFlags(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("windows-only helper validation test")
	}
	if err := RunElevatedHelper("--evil", "arg"); err == nil {
		t.Fatal("expected disallowed elevated flag rejection")
	}
	if err := RunElevatedHelper("--sync-hosts", ""); err == nil {
		t.Fatal("expected empty elevated arg rejection")
	}
}

func TestDetectProjectRuntimePHPPublicFallbackWithManifest(t *testing.T) {
	dir := t.TempDir()
	pubDir := filepath.Join(dir, "public")
	if err := os.MkdirAll(pubDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pubDir, "index.php"), []byte("<?php echo 'ok';"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Empty docRoot with runtime=php should still select public/ when public/index.php exists.
	if err := os.WriteFile(filepath.Join(dir, ".dev0.json"), []byte(`{"schemaVersion":8,"name":"leap","runtime":"php","phpVersion":"8.4.27"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	s := BuildSiteFromPath("", "", dir, "", 0, false, "test", t.TempDir(), false)
	if s.Runtime != "php" || s.DocRoot != pubDir {
		t.Fatalf("expected php docRoot=%q, got runtime=%q docRoot=%q", pubDir, s.Runtime, s.DocRoot)
	}

	// Explicit docRoot="." must be respected even when public/index.php exists.
	if err := os.WriteFile(filepath.Join(dir, ".dev0.json"), []byte(`{"schemaVersion":8,"name":"leap","runtime":"php","docRoot":"."}`), 0o644); err != nil {
		t.Fatal(err)
	}
	wantDir := dir
	if resolved, rerr := filepath.EvalSymlinks(dir); rerr == nil {
		wantDir = resolved
	}
	s = BuildSiteFromPath("", "", dir, "", 0, false, "test", t.TempDir(), false)
	if s.Runtime != "php" || filepath.Clean(s.DocRoot) != filepath.Clean(wantDir) {
		t.Fatalf("expected explicit docRoot=%q, got runtime=%q docRoot=%q", wantDir, s.Runtime, s.DocRoot)
	}
}
