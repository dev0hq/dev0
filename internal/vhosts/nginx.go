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

const nginxTemplate = `server {
    listen {{.BindAddr}}:80;
    server_name {{.Domain}};
{{- if .TLSEnabled}}
    listen {{.BindAddr}}:443 ssl;
    ssl_certificate     "{{.CertFile}}";
    ssl_certificate_key "{{.KeyFile}}";
{{- end}}
{{- if eq .Runtime "php"}}
    root "{{.DocRoot}}";
    index index.php index.html;
    location / {
        try_files $uri $uri/ /index.php?$query_string;
    }
    location ~ \.php$ {
        fastcgi_pass 127.0.0.1:{{.PHPPort}};
        fastcgi_param SCRIPT_FILENAME $document_root$fastcgi_script_name;
        include fastcgi_params;
    }
{{- else if .ProxyPort}}
    location / {
        proxy_pass http://127.0.0.1:{{.ProxyPort}};
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-For $remote_addr;
        proxy_set_header X-Forwarded-Proto $scheme;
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

// RenderNginxVhost generates a loopback-bound Nginx virtual host config.
func RenderNginxVhost(site Site, bindAddr, certsDir string, phpPort int) (string, error) {
	if err := ValidateDomain(site.Domain); err != nil {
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
		"BindAddr":   formatListenAddr(validatedBind),
		"Domain":     site.Domain,
		"TLSEnabled": site.TLSEnabled,
		"CertFile":   certFile,
		"KeyFile":    keyFile,
		"DocRoot":    docRoot,
		"Runtime":    site.Runtime,
		"ProxyPort":  site.ProxyPort,
		"PHPPort":    phpPort,
	}
	var buf bytes.Buffer
	if err := nginxTpl.Execute(&buf, data); err != nil {
		return "", err
	}
	return buf.String(), nil
}
