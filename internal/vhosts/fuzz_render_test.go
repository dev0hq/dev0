package vhosts

import (
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
)

func FuzzNginxVhostRender(f *testing.F) {
	f.Add("app.test", "www.app.test", "127.0.0.1", "/var/www/app/public", "php", 0, 9000, true)
	f.Add("api.test", "v1.api.test", "::1", `C:\laragon\www\api`, "node", 3000, 9000, false)
	f.Add("static.test", "", "", "/srv/static", "static", 0, 9000, true)
	f.Add("bad;inject.test", "", "0.0.0.0", "/tmp", "php", 0, 9000, false)
	f.Add("app.test", "", "127.0.0.1", `/tmp/"bad";{}$`, "php", 0, 9000, false)
	f.Add("app.test", "", "127.0.0.1", "/tmp/ok", "node", 70000, 0, false)

	f.Fuzz(func(t *testing.T, domain, alias, bindAddr, docRoot, runtime string, proxyPort, phpPort int, tlsEnabled bool) {
		if len(domain) > 300 || len(alias) > 300 || len(bindAddr) > 128 || len(docRoot) > 512 || len(runtime) > 64 {
			return
		}
		var aliases []string
		if alias != "" {
			aliases = []string{alias}
		}
		site := Site{
			Domain:     domain,
			Aliases:    aliases,
			DocRoot:    docRoot,
			Runtime:    runtime,
			ProxyPort:  proxyPort,
			TLSEnabled: tlsEnabled,
		}
		_ = formatListenAddr(bindAddr)
		_ = renderNginxDefaultServer(bindAddr, tlsEnabled)

		out, err := RenderNginxVhost(site, bindAddr, "/etc/dev0/certs", phpPort)
		if err != nil {
			return
		}
		if dErr := ValidateDomain(site.Domain); dErr != nil {
			t.Fatalf("RenderNginxVhost accepted invalid domain %q: %v", site.Domain, dErr)
		}
		if strings.TrimSpace(bindAddr) != "" {
			if _, bErr := config.ValidateLoopbackBindAddress(bindAddr); bErr != nil {
				t.Fatalf("RenderNginxVhost accepted non-loopback bind %q: %v", bindAddr, bErr)
			}
		}
		if phpPort < 1 || phpPort > 65535 {
			t.Fatalf("RenderNginxVhost accepted invalid phpPort %d", phpPort)
		}
		if proxyPort != 0 && (proxyPort < 1 || proxyPort > 65535) {
			t.Fatalf("RenderNginxVhost accepted invalid proxyPort %d", proxyPort)
		}
		if !strings.Contains(out, "server {") || !strings.Contains(out, "listen ") {
			t.Fatalf("RenderNginxVhost produced incomplete config:\n%s", out)
		}
	})
}
