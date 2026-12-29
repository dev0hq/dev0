package vhosts

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSyncNginxVhosts(t *testing.T) {
	base := t.TempDir()
	sites := []Site{
		{Domain: "alpha.test", Runtime: "php", DocRoot: filepath.Join(base, "alpha", "public")},
		{Domain: "beta.test", Runtime: "node", ProxyPort: 5173},
	}
	res, err := SyncNginxVhosts(base, filepath.Join(base, "certs"), "127.0.0.1", sites, func(s Site) int {
		return 9003
	})
	if err != nil {
		t.Fatalf("SyncNginxVhosts failed: %v", err)
	}
	if res.SitesCount != 2 {
		t.Fatalf("expected 2 sites, got %d", res.SitesCount)
	}
	nginxConf, err := os.ReadFile(filepath.Join(res.NginxDir, "nginx.conf"))
	if err != nil || !strings.Contains(string(nginxConf), "include mime.types;") || !strings.Contains(string(nginxConf), "map $http_upgrade $connection_upgrade") {
		t.Fatalf("expected include mime.types; and upgrade map in nginx.conf, got: %s (%v)", string(nginxConf), err)
	}
	mimeFile, err := os.ReadFile(filepath.Join(res.NginxDir, "mime.types"))
	if err != nil || !strings.Contains(string(mimeFile), "text/css") {
		t.Fatalf("expected mime.types with text/css, got: %s (%v)", string(mimeFile), err)
	}
	fastcgiFile, err := os.ReadFile(filepath.Join(res.NginxDir, "fastcgi_params"))
	if err != nil || !strings.Contains(string(fastcgiFile), "fastcgi_param  SCRIPT_NAME") || !strings.Contains(string(fastcgiFile), "REDIRECT_STATUS") {
		t.Fatalf("expected fastcgi_params with standard PHP entries, got: %s (%v)", string(fastcgiFile), err)
	}
	for _, sub := range []string{"logs", "temp"} {
		info, serr := os.Stat(filepath.Join(res.NginxDir, sub))
		if serr != nil || !info.IsDir() {
			t.Fatalf("expected nginx %s dir to exist: %v", sub, serr)
		}
	}
	alphaConf, err := os.ReadFile(filepath.Join(res.NginxDir, "sites-enabled", "alpha.test.conf"))
	if err != nil || !strings.Contains(string(alphaConf), "fastcgi_pass 127.0.0.1:9003;") {
		t.Fatalf("unexpected alpha conf: %s (%v)", string(alphaConf), err)
	}
	apacheConf, err := os.ReadFile(res.ApacheFile)
	if err != nil || !strings.Contains(string(apacheConf), "ServerName alpha.test") {
		t.Fatalf("unexpected apache conf: %s (%v)", string(apacheConf), err)
	}
	if !strings.Contains(string(apacheConf), "<VirtualHost 127.0.0.1:8080>") || strings.Contains(string(apacheConf), "<VirtualHost *:8080>") {
		t.Fatalf("expected loopback-bound Apache VirtualHost, got:\n%s", string(apacheConf))
	}
}

func TestEnsureNginxBaseFilesUpgradesLegacyMimeInclude(t *testing.T) {
	base := t.TempDir()
	nginxDir := filepath.Join(base, "conf", "nginx")
	if err := os.MkdirAll(nginxDir, 0o755); err != nil {
		t.Fatalf("mkdir nginx dir: %v", err)
	}
	legacy := "worker_processes 1;\r\nhttp {\r\n    # include mime.types;\r\n    default_type application/octet-stream;\r\n}\r\n"
	confPath := filepath.Join(nginxDir, "nginx.conf")
	if err := os.WriteFile(confPath, []byte(legacy), 0o644); err != nil {
		t.Fatalf("write legacy nginx.conf: %v", err)
	}
	if _, _, err := EnsureNginxBaseFiles(base); err != nil {
		t.Fatalf("EnsureNginxBaseFiles failed: %v", err)
	}
	gotBytes, err := os.ReadFile(confPath)
	if err != nil {
		t.Fatalf("read upgraded nginx.conf: %v", err)
	}
	got := string(gotBytes)
	want := "worker_processes 1;\r\nhttp {\r\n    include mime.types;\r\n    map $http_upgrade $connection_upgrade {\r\n        default upgrade;\r\n        '' close;\r\n    }\r\n    # include mime.types;\r\n    default_type application/octet-stream;\r\n}\r\n"
	if got != want {
		t.Fatalf("unexpected upgraded nginx.conf:\ngot:  %q\nwant: %q", got, want)
	}
	if _, _, err := EnsureNginxBaseFiles(base); err != nil {
		t.Fatalf("second EnsureNginxBaseFiles failed: %v", err)
	}
	gotAgain, err := os.ReadFile(confPath)
	if err != nil || string(gotAgain) != want {
		t.Fatalf("expected idempotent nginx.conf, got: %q (%v)", string(gotAgain), err)
	}
}

func TestEnsureNginxMimeIncludeRespectsCustomConfigs(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{
			name: "already includes mime.types",
			raw:  "http {\n    include mime.types;\n    default_type application/octet-stream;\n}\n",
		},
		{
			name: "already includes quoted path",
			raw:  "http {\n    include \"conf/mime.types\";\n}\n",
		},
		{
			name: "inline types block",
			raw:  "http {\n    types {\n        text/css css;\n    }\n}\n",
		},
		{
			name: "no http block",
			raw:  "# http {\nworker_processes 1;\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, changed := ensureNginxMimeInclude(tc.raw)
			if changed || got != tc.raw {
				t.Fatalf("expected unchanged config (changed=%v), got: %q", changed, got)
			}
		})
	}
}

func TestSyncVhostsNativeWritesNoExternalFiles(t *testing.T) {
	base := t.TempDir()
	sites := []Site{
		{Domain: "alpha.test", Runtime: "php", DocRoot: filepath.Join(base, "alpha", "public")},
		{Domain: "beta.test", Runtime: "node", ProxyPort: 5173},
	}
	res, err := SyncVhosts("native", base, filepath.Join(base, "certs"), "127.0.0.1", sites, nil)
	if err != nil {
		t.Fatalf("SyncVhosts(native) err = %v", err)
	}
	if res.WebServer != "native" || res.SitesCount != 2 || !res.Validated {
		t.Fatalf("unexpected native SyncVhosts result: %+v", res)
	}
	if res.NginxDir != "" || res.CaddyFile != "" || res.ApacheFile != "" {
		t.Fatalf("native SyncVhosts must not populate external server paths: %+v", res)
	}
	if _, err := os.Stat(filepath.Join(base, "conf")); !os.IsNotExist(err) {
		t.Fatalf("native SyncVhosts should not create conf/ directory, stat err=%v", err)
	}
}

func TestSyncNginxVhostsWritesDefaultServer(t *testing.T) {
	base := t.TempDir()
	sites := []Site{
		{Domain: "alpha.test", Runtime: "php", DocRoot: filepath.Join(base, "alpha", "public")},
	}
	res, err := SyncNginxVhosts(base, filepath.Join(base, "certs"), "127.0.0.1", sites, nil)
	if err != nil {
		t.Fatalf("SyncNginxVhosts(no-tls): %v", err)
	}
	if res.SitesCount != 1 {
		t.Fatalf("SitesCount = %d, want 1 (must not count _00-default.conf)", res.SitesCount)
	}
	defPath := filepath.Join(res.NginxDir, "sites-enabled", defaultNginxServerConf)
	raw, err := os.ReadFile(defPath)
	if err != nil {
		t.Fatalf("read _00-default.conf: %v", err)
	}
	got := string(raw)
	if !strings.Contains(got, "listen 127.0.0.1:80 default_server;") || strings.Contains(got, "443 ssl default_server") {
		t.Fatalf("unexpected non-TLS _00-default.conf:\n%s", got)
	}

	// With at least one TLS site, port 443 catch-all rejects unmatched handshakes.
	sites = append(sites, Site{Domain: "secure.test", Runtime: "php", DocRoot: filepath.Join(base, "secure", "public"), TLSEnabled: true})
	res, err = SyncNginxVhosts(base, filepath.Join(base, "certs"), "127.0.0.1", sites, nil)
	if err != nil {
		t.Fatalf("SyncNginxVhosts(with-tls): %v", err)
	}
	if res.SitesCount != 2 {
		t.Fatalf("SitesCount = %d, want 2", res.SitesCount)
	}
	raw, err = os.ReadFile(defPath)
	if err != nil {
		t.Fatalf("read TLS _00-default.conf: %v", err)
	}
	got = string(raw)
	if !strings.Contains(got, "listen 127.0.0.1:80 default_server;") ||
		!strings.Contains(got, "listen 127.0.0.1:443 ssl default_server;") ||
		!strings.Contains(got, "ssl_reject_handshake on;") {
		t.Fatalf("unexpected TLS _00-default.conf:\n%s", got)
	}
}

func TestVhostSecurityDotfileParityAndLegacyApachePreservation(t *testing.T) {
	base := t.TempDir()
	certsDir := filepath.Join(base, "certs")
	site := Site{
		Domain:     "sec.test",
		Aliases:    []string{"www.sec.test"},
		DocRoot:    filepath.Join(base, "sec", "public"),
		Runtime:    "php",
		TLSEnabled: true,
	}

	nginxConf, err := RenderNginxVhost(site, "127.0.0.1", certsDir, 9001)
	if err != nil {
		t.Fatalf("RenderNginxVhost: %v", err)
	}
	for _, want := range []string{"location ^~ /.well-known/", "allow all;", `location ~* /\.(?:env|git(?:/|$)|ht)`, "deny all;", "return 404;"} {
		if !strings.Contains(nginxConf, want) {
			t.Fatalf("Nginx vhost missing %q:\n%s", want, nginxConf)
		}
	}

	caddyConf, err := RenderCaddySite(site, "127.0.0.1", certsDir, 9001)
	if err != nil {
		t.Fatalf("RenderCaddySite: %v", err)
	}
	for _, want := range []string{"@blocked_dotfiles", "not path /.well-known/*", `path_regexp blocked_dotfiles (?i)/\.(?:env|git(?:/|$)|ht)`, "respond @blocked_dotfiles 404"} {
		if !strings.Contains(caddyConf, want) {
			t.Fatalf("Caddy vhost missing %q:\n%s", want, caddyConf)
		}
	}

	apacheConf, err := RenderApacheVhost(site, "127.0.0.1", certsDir, 9001)
	if err != nil {
		t.Fatalf("RenderApacheVhost: %v", err)
	}
	for _, want := range []string{"RewriteCond %{REQUEST_URI} !^/\\.well-known/ [NC]", `RewriteRule (^|/)\.(?:env|git(?:/|$)|ht) - [F,L,NC]`, `<FilesMatch "^\.(?:env|git|ht)">`, "Require all denied"} {
		if !strings.Contains(apacheConf, want) {
			t.Fatalf("Apache vhost missing %q:\n%s", want, apacheConf)
		}
	}

	// SyncApacheVhosts writes full httpd-vhosts.conf; SyncNginxVhosts must NOT overwrite it.
	fullApache, count, err := SyncApacheVhosts(base, certsDir, "127.0.0.1", []Site{site}, func(Site) int { return 9001 })
	if err != nil || count != 1 {
		t.Fatalf("SyncApacheVhosts: count=%d err=%v", count, err)
	}
	beforeBytes, err := os.ReadFile(fullApache)
	if err != nil {
		t.Fatal(err)
	}
	res, err := SyncNginxVhosts(base, certsDir, "127.0.0.1", []Site{site}, func(Site) int { return 9001 })
	if err != nil {
		t.Fatalf("SyncNginxVhosts: %v", err)
	}
	if filepath.Base(res.ApacheFile) != "httpd-vhosts-legacy.conf" {
		t.Fatalf("expected legacy apache companion file, got %q", res.ApacheFile)
	}
	afterBytes, err := os.ReadFile(fullApache)
	if err != nil || string(afterBytes) != string(beforeBytes) {
		t.Fatalf("SyncNginxVhosts overwrote full httpd-vhosts.conf:\nbefore:\n%s\nafter:\n%s", string(beforeBytes), string(afterBytes))
	}
}

func TestSyncNginxVhostsCustomTemplateReceivesServerNames(t *testing.T) {
	base := t.TempDir()
	nginxDir := filepath.Join(base, "conf", "nginx")
	if err := os.MkdirAll(nginxDir, 0o755); err != nil {
		t.Fatal(err)
	}
	tpl := "server {\n    listen {{.BindAddr}}:80;\n    server_name {{.ServerNames}};\n}\n"
	if err := os.WriteFile(filepath.Join(nginxDir, "vhost.tmpl"), []byte(tpl), 0o644); err != nil {
		t.Fatal(err)
	}
	site := Site{
		Domain:  "alias.test",
		Aliases: []string{"api.alias.test", "ADMIN.alias.test"},
		DocRoot: filepath.Join(base, "alias"),
		Runtime: "php",
	}
	// Note: ValidateAliases requires lowercase; check valid lowercase aliases.
	site.Aliases = []string{"api.alias.test", "admin.alias.test", "alias.test"}
	res, err := SyncNginxVhosts(base, filepath.Join(base, "certs"), "127.0.0.1", []Site{site}, func(Site) int { return 9000 })
	if err != nil {
		t.Fatalf("SyncNginxVhosts custom tpl: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(res.NginxDir, "sites-enabled", "alias.test.conf"))
	if err != nil {
		t.Fatal(err)
	}
	wantLine := "server_name alias.test api.alias.test admin.alias.test;"
	if !strings.Contains(string(got), wantLine) {
		t.Fatalf("expected %q in custom template output:\n%s", wantLine, string(got))
	}
}
