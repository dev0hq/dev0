package vhosts

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/fsutil"
)

func validateCaddyPath(p, label string) error {
	if strings.TrimSpace(p) == "" {
		return fmt.Errorf("invalid %s path: empty", label)
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f || strings.ContainsRune(`"';{}$`+"`#", r) {
			return fmt.Errorf("invalid %s path %q: contains forbidden character", label, p)
		}
	}
	return nil
}

// RenderCaddySite generates a loopback-bound Caddyfile site block supporting aliases, TLS, PHP FastCGI, static files, and reverse proxy.
func RenderCaddySite(site Site, bindAddr, certsDir string, phpPort int) (string, error) {
	if err := ValidateDomain(site.Domain); err != nil {
		return "", err
	}
	aliases, err := ValidateAliases(site.Aliases)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(bindAddr) == "" {
		bindAddr = "127.0.0.1"
	}
	validatedBind, err := config.ValidateLoopbackBindAddress(bindAddr)
	if err != nil {
		return "", err
	}
	if site.ProxyPort != 0 && (site.ProxyPort < 1 || site.ProxyPort > 65535) {
		return "", fmt.Errorf("invalid proxy port %d", site.ProxyPort)
	}
	if phpPort < 1 || phpPort > 65535 {
		return "", fmt.Errorf("invalid PHP port %d", phpPort)
	}
	certFile := filepath.ToSlash(filepath.Join(certsDir, site.Domain+".crt"))
	keyFile := filepath.ToSlash(filepath.Join(certsDir, site.Domain+".key"))
	docRoot := filepath.ToSlash(site.DocRoot)
	if site.TLSEnabled {
		if err := validateCaddyPath(certFile, "certFile"); err != nil {
			return "", err
		}
		if err := validateCaddyPath(keyFile, "keyFile"); err != nil {
			return "", err
		}
	}
	if site.Runtime == "php" || site.ProxyPort == 0 {
		if err := validateCaddyPath(docRoot, "docRoot"); err != nil {
			return "", err
		}
	}

	hosts := make([]string, 0, 1+len(aliases))
	seen := map[string]struct{}{}
	addHost := func(h string) {
		if _, dup := seen[h]; dup {
			return
		}
		seen[h] = struct{}{}
		if site.TLSEnabled {
			hosts = append(hosts, h)
		} else {
			hosts = append(hosts, "http://"+h)
		}
	}
	addHost(site.Domain)
	for _, a := range aliases {
		addHost(a)
	}

	listenAddr := formatListenAddr(validatedBind)
	var b strings.Builder
	fmt.Fprintf(&b, "%s {\n", strings.Join(hosts, ", "))
	fmt.Fprintf(&b, "    bind %s\n", validatedBind)
	if site.TLSEnabled {
		fmt.Fprintf(&b, "    tls \"%s\" \"%s\"\n", certFile, keyFile)
	}
	b.WriteString("    @blocked_dotfiles {\n")
	b.WriteString("        not path /.well-known/*\n")
	b.WriteString("        path_regexp blocked_dotfiles (?i)/\\.(?:env|git(?:/|$)|ht)\n")
	b.WriteString("    }\n")
	b.WriteString("    respond @blocked_dotfiles 404\n")
	switch {
	case site.Runtime == "php":
		fmt.Fprintf(&b, "    root * \"%s\"\n", docRoot)
		fmt.Fprintf(&b, "    php_fastcgi %s:%d\n", listenAddr, phpPort)
		b.WriteString("    file_server\n")
	case site.ProxyPort > 0:
		fmt.Fprintf(&b, "    reverse_proxy %s:%d\n", listenAddr, site.ProxyPort)
	default:
		fmt.Fprintf(&b, "    root * \"%s\"\n", docRoot)
		b.WriteString("    file_server\n")
	}
	b.WriteString("}\n")
	return b.String(), nil
}

// RenderCaddyfile renders a complete Caddyfile for all valid sites bound to loopback.
func RenderCaddyfile(bindAddr, certsDir string, sites []Site, resolvePHPPort func(Site) int) (string, error) {
	if strings.TrimSpace(bindAddr) == "" {
		bindAddr = "127.0.0.1"
	}
	validatedBind, err := config.ValidateLoopbackBindAddress(bindAddr)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("{\n    auto_https off\n    admin off\n}\n\n")
	for _, s := range sites {
		if ValidateDomain(s.Domain) != nil {
			continue
		}
		phpPort := 9000
		if resolvePHPPort != nil {
			phpPort = resolvePHPPort(s)
		}
		block, err := RenderCaddySite(s, validatedBind, certsDir, phpPort)
		if err != nil {
			return "", err
		}
		b.WriteString(block)
		b.WriteByte('\n')
	}
	return b.String(), nil
}

// SyncCaddyfile writes conf/caddy/Caddyfile atomically for the provided sites.
func SyncCaddyfile(baseDir, certsDir, bindAddr string, sites []Site, resolvePHPPort func(Site) int) (string, int, error) {
	caddyDir := filepath.Join(baseDir, "conf", "caddy")
	if err := os.MkdirAll(caddyDir, 0o755); err != nil {
		return "", 0, fmt.Errorf("create caddy conf dir: %w", err)
	}
	count := 0
	for _, s := range sites {
		if ValidateDomain(s.Domain) == nil {
			count++
		}
	}
	content, err := RenderCaddyfile(bindAddr, certsDir, sites, resolvePHPPort)
	if err != nil {
		return "", 0, err
	}
	caddyFile := filepath.Join(caddyDir, "Caddyfile")
	if err := fsutil.WriteAtomicTemp(caddyDir, "Caddyfile.tmp-*", caddyFile, []byte(content), 0o644); err != nil {
		return "", 0, fmt.Errorf("write Caddyfile: %w", err)
	}
	return caddyFile, count, nil
}
