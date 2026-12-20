package vhosts

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"text/template"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/fsutil"
)

const nginxCmdTimeout = 10 * time.Second

// VhostSyncResult summarizes generated Nginx and Apache config files.
type VhostSyncResult struct {
	NginxDir    string `json:"nginxDir"`
	ApacheFile  string `json:"apacheFile"`
	ApacheError string `json:"apacheError,omitempty"`
	SitesCount  int    `json:"sitesCount"`
	Validated   bool   `json:"validated"`
	Reloaded    bool   `json:"reloaded"`
	TestOutput  string `json:"testOutput,omitempty"`
}

const baseNginxConf = `worker_processes 1;
events {
    worker_connections 1024;
}
http {
    include mime.types;
    default_type application/octet-stream;
    sendfile on;
    keepalive_timeout 65;
    server_names_hash_bucket_size 64;
    include sites-enabled/*.conf;
}
`

const defaultMimeTypes = `types {
    text/html                             html htm shtml;
    text/css                              css;
    text/xml                              xml;
    text/plain                            txt;
    text/javascript                       js mjs;
    application/javascript                js;
    application/json                      json;
    application/xml                       xml;
    application/pdf                       pdf;
    application/wasm                      wasm;
    application/zip                       zip;
    application/octet-stream              bin exe dll;
    image/gif                             gif;
    image/jpeg                            jpeg jpg;
    image/png                             png;
    image/svg+xml                         svg svgz;
    image/webp                            webp;
    image/avif                            avif;
    image/x-icon                          ico;
    font/woff                             woff;
    font/woff2                            woff2;
    font/ttf                              ttf;
    font/otf                              otf;
    audio/mpeg                            mp3;
    audio/ogg                             ogg;
    video/mp4                             mp4;
    video/webm                            webm;
}
`

// SyncNginxVhosts writes conf/nginx/nginx.conf (if missing) and one sites-enabled/<domain>.conf per site.
func SyncNginxVhosts(baseDir, certsDir, bindAddr string, sites []Site, resolvePHPPort func(Site) int) (VhostSyncResult, error) {
	if strings.TrimSpace(bindAddr) == "" {
		bindAddr = "127.0.0.1"
	}
	validatedBind, err := config.ValidateLoopbackBindAddress(bindAddr)
	if err != nil {
		return VhostSyncResult{}, err
	}
	nginxDir := filepath.Join(baseDir, "conf", "nginx")
	sitesDir := filepath.Join(nginxDir, "sites-enabled")
	if err := os.MkdirAll(sitesDir, 0o755); err != nil {
		return VhostSyncResult{}, fmt.Errorf("create nginx sites-enabled: %w", err)
	}
	mimeTypesFile := filepath.Join(nginxDir, "mime.types")
	if _, err := os.Stat(mimeTypesFile); os.IsNotExist(err) {
		if err := fsutil.WriteAtomicTemp(nginxDir, "mime.types.tmp-*", mimeTypesFile, []byte(defaultMimeTypes), 0o644); err != nil {
			return VhostSyncResult{}, err
		}
	}
	rootConf := filepath.Join(nginxDir, "nginx.conf")
	if _, err := os.Stat(rootConf); os.IsNotExist(err) {
		if err := fsutil.WriteAtomicTemp(nginxDir, "nginx.conf.tmp-*", rootConf, []byte(baseNginxConf), 0o644); err != nil {
			return VhostSyncResult{}, err
		}
	}

	// Remove stale generated configs whose domains disappeared.
	var customTpl *template.Template
	customTplPath := filepath.Join(nginxDir, "vhost.tmpl")
	if tplInfo, lerr := os.Lstat(customTplPath); lerr == nil {
		if tplInfo.Mode()&os.ModeSymlink != 0 || !tplInfo.Mode().IsRegular() {
			return VhostSyncResult{}, fmt.Errorf("custom nginx template %s must be a regular non-symlink file", customTplPath)
		}
		rawTpl, terr := fsutil.ReadFileCapped(customTplPath, 64<<10)
		if terr != nil {
			return VhostSyncResult{}, fmt.Errorf("read custom nginx template %s: %w", customTplPath, terr)
		}
		if len(rawTpl) > 0 {
			parsed, perr := template.New("custom-vhost").Parse(string(rawTpl))
			if perr != nil {
				return VhostSyncResult{}, fmt.Errorf("parse custom nginx template %s: %w", customTplPath, perr)
			}
			customTpl = parsed
		}
	} else if !os.IsNotExist(lerr) {
		return VhostSyncResult{}, fmt.Errorf("stat custom nginx template %s: %w", customTplPath, lerr)
	}
	keep := make(map[string]bool, len(sites))
	for _, s := range sites {
		if err := ValidateDomain(s.Domain); err != nil {
			continue
		}
		phpPort := 9000
		if resolvePHPPort != nil {
			phpPort = resolvePHPPort(s)
		}
		var rendered string
		if customTpl != nil {
			certFile := filepath.ToSlash(filepath.Join(certsDir, s.Domain+".crt"))
			keyFile := filepath.ToSlash(filepath.Join(certsDir, s.Domain+".key"))
			docRoot := filepath.ToSlash(s.DocRoot)
			if err := validateConfPath(certFile, "certFile"); err != nil {
				return VhostSyncResult{}, err
			}
			if err := validateConfPath(keyFile, "keyFile"); err != nil {
				return VhostSyncResult{}, err
			}
			if err := validateConfPath(docRoot, "docRoot"); err != nil {
				return VhostSyncResult{}, err
			}
			var buf bytes.Buffer
			if err := customTpl.Execute(&buf, map[string]any{
				"BindAddr":   formatListenAddr(validatedBind),
				"Domain":     s.Domain,
				"TLSEnabled": s.TLSEnabled,
				"CertFile":   certFile,
				"KeyFile":    keyFile,
				"DocRoot":    docRoot,
				"Runtime":    s.Runtime,
				"ProxyPort":  s.ProxyPort,
				"PHPPort":    phpPort,
			}); err != nil {
				return VhostSyncResult{}, fmt.Errorf("render custom nginx template for %s: %w", s.Domain, err)
			}
			rendered = buf.String()
		} else {
			rendered, err = RenderNginxVhost(s, validatedBind, certsDir, phpPort)
			if err != nil {
				return VhostSyncResult{}, err
			}
		}
		fileName := s.Domain + ".conf"
		keep[strings.ToLower(fileName)] = true
		if err := fsutil.WriteAtomicTemp(sitesDir, fileName+".tmp-*", filepath.Join(sitesDir, fileName), []byte(rendered), 0o644); err != nil {
			return VhostSyncResult{}, err
		}
	}
	if entries, err := os.ReadDir(sitesDir); err == nil {
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(strings.ToLower(e.Name()), ".conf") && !keep[strings.ToLower(e.Name())] {
				_ = os.Remove(filepath.Join(sitesDir, e.Name()))
			}
		}
	}

	// Also generate Apache vhosts file for .htaccess legacy mode.
	apacheDir := filepath.Join(baseDir, "conf", "apache")
	apacheFile := filepath.Join(apacheDir, "httpd-vhosts.conf")
	apacheErr := ""
	if err := os.MkdirAll(apacheDir, 0o755); err != nil {
		apacheErr = fmt.Sprintf("create apache conf dir: %v", err)
	} else {
		var ab strings.Builder
		apacheHost := formatListenAddr(validatedBind)
		for _, s := range sites {
			if ValidateDomain(s.Domain) != nil {
				continue
			}
			docRoot := filepath.ToSlash(s.DocRoot)
			if strings.TrimSpace(docRoot) == "" || validateConfPath(docRoot, "docRoot") != nil {
				continue
			}
			fmt.Fprintf(&ab, "<VirtualHost %s:8080>\n    ServerName %s\n    DocumentRoot \"%s\"\n    <Directory \"%s\">\n        AllowOverride All\n        Require all granted\n    </Directory>\n</VirtualHost>\n\n",
				apacheHost, s.Domain, docRoot, docRoot)
		}
		if err := fsutil.WriteAtomicTemp(apacheDir, "httpd-vhosts.conf.tmp-*", apacheFile, []byte(ab.String()), 0o644); err != nil {
			apacheErr = fmt.Sprintf("write apache vhosts: %v", err)
		}
	}

	return VhostSyncResult{
		NginxDir:    nginxDir,
		ApacheFile:  apacheFile,
		ApacheError: apacheErr,
		SitesCount:  len(keep),
	}, nil
}

// ValidateAndReloadNginx runs `nginx -t` and, if valid and running, `nginx -s reload`.
func ValidateAndReloadNginx(nginxExe, nginxDir string, reload bool) (bool, bool, string) {
	if strings.TrimSpace(nginxExe) == "" {
		return false, false, "nginx binary not detected"
	}
	confFile := filepath.Join(nginxDir, "nginx.conf")
	out, truncated, err := runCmd(context.Background(), nginxCmdTimeout, nil, "", maxNginxOutBytes, nginxExe, "-t", "-p", nginxDir, "-c", confFile)
	msg := strings.TrimSpace(formatCmdOutput(out, truncated, "[output truncated]"))
	if err != nil {
		return false, false, msg
	}
	reloaded := false
	if reload {
		rOut, rTrunc, rErr := runCmd(context.Background(), nginxCmdTimeout, nil, "", maxNginxOutBytes, nginxExe, "-s", "reload", "-p", nginxDir, "-c", confFile)
		if rErr == nil {
			reloaded = true
		} else if len(rOut) > 0 || rTrunc {
			msg = strings.TrimSpace(msg + "\n" + formatCmdOutput(rOut, rTrunc, "[output truncated]"))
		}
	}
	return true, reloaded, msg
}
