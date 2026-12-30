package vhosts

import (
	"bytes"
	"fmt"
	"path/filepath"
	"strings"
	"text/template"

	"github.com/dev0hq/dev0/internal/config"
)

var nginxTpl = template.Must(template.New("nginx").Parse(nginxTemplate))

const nginxTemplate = `{{- if .TLSEnabled}}
server {
    listen {{.BindAddr}}:80;
    server_name {{.ServerNames}};
    return 301 https://$host$request_uri;
}
server {
    listen {{.BindAddr}}:443 ssl;
    http2 on;
    server_name {{.ServerNames}};
    ssl_certificate     "{{.CertFile}}";
    ssl_certificate_key "{{.KeyFile}}";
{{- else}}
server {
    listen {{.BindAddr}}:80;
    server_name {{.ServerNames}};
{{- end}}
    client_max_body_size 100m;
    location ^~ /.well-known/ {
        allow all;
    }
    location ~* /\.(?:env|git(?:/|$)|ht) {
        deny all;
        return 404;
    }
{{- if eq .Runtime "php"}}
    root "{{.DocRoot}}";
    index index.php index.html;
    location / {
        try_files $uri $uri/ /index.php?$query_string;
    }
    location ~ \.php$ {
        fastcgi_pass {{.BindAddr}}:{{.PHPPort}};
        fastcgi_param SCRIPT_FILENAME $document_root$fastcgi_script_name;
        include fastcgi_params;
    }
{{- else if .ProxyPort}}
    location / {
        proxy_pass http://{{.BindAddr}}:{{.ProxyPort}};
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-For $remote_addr;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection $connection_upgrade;
    }
{{- else}}
    root "{{.DocRoot}}";
    index index.html;
{{- end}}
}
`

func formatListenAddr(bindAddr string) string {
	if strings.Contains(bindAddr, ":") {
		return "[" + bindAddr + "]"
	}
	return bindAddr
}

func nginxServerNames(site Site) (string, error) {
	validatedAliases, err := ValidateAliases(site.Aliases)
	if err != nil {
		return "", err
	}
	serverNames := make([]string, 0, 1+len(validatedAliases))
	serverNames = append(serverNames, site.Domain)
	seen := map[string]struct{}{strings.ToLower(site.Domain): {}}
	for _, a := range validatedAliases {
		low := strings.ToLower(a)
		if _, dup := seen[low]; dup {
			continue
		}
		seen[low] = struct{}{}
		serverNames = append(serverNames, a)
	}
	return strings.Join(serverNames, " "), nil
}

// RenderNginxVhost generates a loopback-bound Nginx virtual host config.
func RenderNginxVhost(site Site, bindAddr, certsDir string, phpPort int) (string, error) {
	if err := ValidateDomain(site.Domain); err != nil {
		return "", err
	}
	serverNames, err := nginxServerNames(site)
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
	if err := validateConfPath(certFile, "certFile"); err != nil {
		return "", err
	}
	if err := validateConfPath(keyFile, "keyFile"); err != nil {
		return "", err
	}
	if err := validateConfPath(docRoot, "docRoot"); err != nil {
		return "", err
	}
	data := map[string]any{
		"BindAddr":    formatListenAddr(validatedBind),
		"Domain":      site.Domain,
		"ServerNames": serverNames,
		"TLSEnabled":  site.TLSEnabled,
		"CertFile":    certFile,
		"KeyFile":     keyFile,
		"DocRoot":     docRoot,
		"Runtime":     site.Runtime,
		"ProxyPort":   site.ProxyPort,
		"PHPPort":     phpPort,
	}
	var buf bytes.Buffer
	if err := nginxTpl.Execute(&buf, data); err != nil {
		return "", err
	}
	return buf.String(), nil
}
