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
	if err != nil || !strings.Contains(string(nginxConf), "include mime.types;") {
		t.Fatalf("expected include mime.types; in nginx.conf, got: %s (%v)", string(nginxConf), err)
	}
	mimeFile, err := os.ReadFile(filepath.Join(res.NginxDir, "mime.types"))
	if err != nil || !strings.Contains(string(mimeFile), "text/css") {
		t.Fatalf("expected mime.types with text/css, got: %s (%v)", string(mimeFile), err)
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
