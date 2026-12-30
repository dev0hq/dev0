package vhosts

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/fsutil"
)

func validateApachePath(p, label string) error {
	if strings.TrimSpace(p) == "" {
		return fmt.Errorf("invalid %s path: empty", label)
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f || strings.ContainsRune(`"';{}$<>`+"`#", r) {
			return fmt.Errorf("invalid %s path %q: contains forbidden character", label, p)
		}
	}
	return nil
}

// RenderApacheVhost generates loopback-bound Apache <VirtualHost> blocks supporting aliases, TLS, PHP FastCGI, static files, and reverse proxy.
func RenderApacheVhost(site Site, bindAddr, certsDir string, phpPort int) (string, error) {
	return RenderApacheVhostWithPorts(site, bindAddr, certsDir, phpPort, 80, 443)
}

// RenderApacheVhostWithPorts generates Apache <VirtualHost> blocks using explicit HTTP and HTTPS ports.
func RenderApacheVhostWithPorts(site Site, bindAddr, certsDir string, phpPort, httpPort, httpsPort int) (string, error) {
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
	if httpPort < 1 || httpPort > 65535 {
		return "", fmt.Errorf("invalid HTTP port %d", httpPort)
	}
	if httpsPort < 1 || httpsPort > 65535 {
		return "", fmt.Errorf("invalid HTTPS port %d", httpsPort)
	}
	certFile := filepath.ToSlash(filepath.Join(certsDir, site.Domain+".crt"))
	keyFile := filepath.ToSlash(filepath.Join(certsDir, site.Domain+".key"))
	docRoot := filepath.ToSlash(site.DocRoot)
	if site.TLSEnabled {
		if err := validateApachePath(certFile, "certFile"); err != nil {
			return "", err
		}
		if err := validateApachePath(keyFile, "keyFile"); err != nil {
			return "", err
		}
	}
	if site.Runtime == "php" || site.ProxyPort == 0 {
		if err := validateApachePath(docRoot, "docRoot"); err != nil {
			return "", err
		}
	}

	host := formatListenAddr(validatedBind)
	aliasLine := ""
	filteredAliases := make([]string, 0, len(aliases))
	for _, a := range aliases {
		if a != site.Domain {
			filteredAliases = append(filteredAliases, a)
		}
	}
	if len(filteredAliases) > 0 {
		aliasLine = "    ServerAlias " + strings.Join(filteredAliases, " ") + "\n"
	}

	writeBody := func(b *strings.Builder) {
		b.WriteString("    <IfModule mod_rewrite.c>\n")
		b.WriteString("        RewriteEngine On\n")
		b.WriteString("        RewriteCond %{REQUEST_URI} !^/\\.well-known/ [NC]\n")
		b.WriteString("        RewriteRule (^|/)\\.(?:env|git(?:/|$)|ht) - [F,L,NC]\n")
		b.WriteString("    </IfModule>\n")
		b.WriteString("    <FilesMatch \"^\\.(?:env|git|ht)\">\n")
		b.WriteString("        Require all denied\n")
		b.WriteString("    </FilesMatch>\n")
		switch {
		case site.Runtime == "php":
			fmt.Fprintf(b, "    DocumentRoot \"%s\"\n", docRoot)
			fmt.Fprintf(b, "    <Directory \"%s\">\n", docRoot)
			b.WriteString("        AllowOverride All\n")
			b.WriteString("        Require all granted\n")
			b.WriteString("    </Directory>\n")
			b.WriteString("    <FilesMatch \\.php$>\n")
			fmt.Fprintf(b, "        SetHandler \"proxy:fcgi://%s:%d/\"\n", host, phpPort)
			b.WriteString("    </FilesMatch>\n")
		case site.ProxyPort > 0:
			b.WriteString("    ProxyPreserveHost On\n")
			fmt.Fprintf(b, "    ProxyPass / \"http://%s:%d/\"\n", host, site.ProxyPort)
			fmt.Fprintf(b, "    ProxyPassReverse / \"http://%s:%d/\"\n", host, site.ProxyPort)
		default:
			fmt.Fprintf(b, "    DocumentRoot \"%s\"\n", docRoot)
			fmt.Fprintf(b, "    <Directory \"%s\">\n", docRoot)
			b.WriteString("        AllowOverride All\n")
			b.WriteString("        Require all granted\n")
			b.WriteString("    </Directory>\n")
		}
	}

	var b strings.Builder
	if site.TLSEnabled {
		fmt.Fprintf(&b, "<VirtualHost %s:%d>\n", host, httpPort)
		fmt.Fprintf(&b, "    ServerName %s\n", site.Domain)
		b.WriteString(aliasLine)
		fmt.Fprintf(&b, "    Redirect permanent / https://%s/\n", site.Domain)
		b.WriteString("</VirtualHost>\n\n")

		fmt.Fprintf(&b, "<VirtualHost %s:%d>\n", host, httpsPort)
		fmt.Fprintf(&b, "    ServerName %s\n", site.Domain)
		b.WriteString(aliasLine)
		b.WriteString("    SSLEngine on\n")
		fmt.Fprintf(&b, "    SSLCertificateFile \"%s\"\n", certFile)
		fmt.Fprintf(&b, "    SSLCertificateKeyFile \"%s\"\n", keyFile)
		writeBody(&b)
		b.WriteString("</VirtualHost>\n")
		return b.String(), nil
	}

	fmt.Fprintf(&b, "<VirtualHost %s:%d>\n", host, httpPort)
	fmt.Fprintf(&b, "    ServerName %s\n", site.Domain)
	b.WriteString(aliasLine)
	writeBody(&b)
	b.WriteString("</VirtualHost>\n")
	return b.String(), nil
}

// RenderApacheVhosts renders a combined httpd-vhosts.conf file for all valid sites.
func RenderApacheVhosts(bindAddr, certsDir string, sites []Site, resolvePHPPort func(Site) int) (string, int, error) {
	if strings.TrimSpace(bindAddr) == "" {
		bindAddr = "127.0.0.1"
	}
	validatedBind, err := config.ValidateLoopbackBindAddress(bindAddr)
	if err != nil {
		return "", 0, err
	}
	var b strings.Builder
	count := 0
	for _, s := range sites {
		if ValidateDomain(s.Domain) != nil {
			continue
		}
		phpPort := 9000
		if resolvePHPPort != nil {
			phpPort = resolvePHPPort(s)
		}
		block, err := RenderApacheVhost(s, validatedBind, certsDir, phpPort)
		if err != nil {
			return "", 0, err
		}
		b.WriteString(block)
		b.WriteByte('\n')
		count++
	}
	return b.String(), count, nil
}

// SyncApacheVhosts writes conf/apache/httpd-vhosts.conf atomically for the provided sites.
func SyncApacheVhosts(baseDir, certsDir, bindAddr string, sites []Site, resolvePHPPort func(Site) int) (string, int, error) {
	apacheDir := filepath.Join(baseDir, "conf", "apache")
	if err := os.MkdirAll(apacheDir, 0o755); err != nil {
		return "", 0, fmt.Errorf("create apache conf dir: %w", err)
	}
	content, count, err := RenderApacheVhosts(bindAddr, certsDir, sites, resolvePHPPort)
	if err != nil {
		return "", 0, err
	}
	apacheFile := filepath.Join(apacheDir, "httpd-vhosts.conf")
	if err := fsutil.WriteAtomicTemp(apacheDir, "httpd-vhosts.conf.tmp-*", apacheFile, []byte(content), 0o644); err != nil {
		return "", 0, fmt.Errorf("write apache vhosts: %w", err)
	}
	return apacheFile, count, nil
}
