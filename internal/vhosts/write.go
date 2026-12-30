package vhosts

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"text/template"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/fsutil"
)

const nginxCmdTimeout = 10 * time.Second

// VhostSyncResult summarizes generated Nginx, Caddy, and Apache config files.
type VhostSyncResult struct {
	WebServer   string `json:"webServer,omitempty"`
	NginxDir    string `json:"nginxDir"`
	CaddyFile   string `json:"caddyFile,omitempty"`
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
    map $http_upgrade $connection_upgrade {
        default upgrade;
        '' close;
    }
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
    application/json                      json;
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

const defaultFastCGIParams = `fastcgi_param  QUERY_STRING       $query_string;
fastcgi_param  REQUEST_METHOD     $request_method;
fastcgi_param  CONTENT_TYPE       $content_type;
fastcgi_param  CONTENT_LENGTH     $content_length;

fastcgi_param  SCRIPT_NAME        $fastcgi_script_name;
fastcgi_param  REQUEST_URI        $request_uri;
fastcgi_param  DOCUMENT_URI       $document_uri;
fastcgi_param  DOCUMENT_ROOT      $document_root;
fastcgi_param  SERVER_PROTOCOL    $server_protocol;
fastcgi_param  REQUEST_SCHEME     $scheme;
fastcgi_param  HTTPS              $https if_not_empty;

fastcgi_param  GATEWAY_INTERFACE  CGI/1.1;
fastcgi_param  SERVER_SOFTWARE    nginx/$nginx_version;

fastcgi_param  REMOTE_ADDR        $remote_addr;
fastcgi_param  REMOTE_PORT        $remote_port;
fastcgi_param  SERVER_ADDR        $server_addr;
fastcgi_param  SERVER_PORT        $server_port;
fastcgi_param  SERVER_NAME        $server_name;

# PHP only, required if PHP was built with --enable-force-cgi-redirect
fastcgi_param  REDIRECT_STATUS    200;
`

var (
	reNginxHTTPOpen    = regexp.MustCompile(`(?m)^([ \t]*)http[ \t]*\{[^\r\n]*(\r?\n)`)
	reNginxMimeInclude = regexp.MustCompile(`(?m)^[^#\r\n]*\binclude\s+['"]?(?:[^'"\s#;]+/)?mime\.types['"]?\s*;`)
	reNginxTypesBlock  = regexp.MustCompile(`(?m)^[^#\r\n]*\btypes\s*\{`)
	reNginxUpgradeMap  = regexp.MustCompile(`(?m)^[^#\r\n]*\bmap\s+\$http_upgrade\s+\$connection_upgrade\b`)
)

func ensureNginxMimeInclude(raw string) (string, bool) {
	if reNginxMimeInclude.MatchString(raw) || reNginxTypesBlock.MatchString(raw) {
		return raw, false
	}
	sub := reNginxHTTPOpen.FindStringSubmatchIndex(raw)
	if sub == nil {
		return raw, false
	}
	indent := raw[sub[2]:sub[3]]
	newline := raw[sub[4]:sub[5]]
	insertAt := sub[1]
	updated := raw[:insertAt] + indent + "    include mime.types;" + newline + raw[insertAt:]
	return updated, true
}

func ensureNginxUpgradeMap(raw string) (string, bool) {
	if reNginxUpgradeMap.MatchString(raw) {
		return raw, false
	}
	sub := reNginxHTTPOpen.FindStringSubmatchIndex(raw)
	if sub == nil {
		return raw, false
	}
	indent := raw[sub[2]:sub[3]]
	newline := raw[sub[4]:sub[5]]
	insertAt := sub[1]
	block := indent + "    map $http_upgrade $connection_upgrade {" + newline +
		indent + "        default upgrade;" + newline +
		indent + "        '' close;" + newline +
		indent + "    }" + newline
	updated := raw[:insertAt] + block + raw[insertAt:]
	return updated, true
}

func writeFileIfMissing(dir, tmpPattern, targetPath string, content []byte) error {
	if _, err := os.Stat(targetPath); os.IsNotExist(err) {
		return fsutil.WriteAtomicTemp(dir, tmpPattern, targetPath, content, 0o644)
	} else if err != nil {
		return err
	}
	return nil
}

// EnsureNginxBaseFiles creates conf/nginx runtime directories and default config files
// (mime.types, fastcgi_params, nginx.conf) and upgrades legacy nginx.conf files missing
// `include mime.types;` inside their http block.
func EnsureNginxBaseFiles(baseDir string) (string, string, error) {
	nginxDir := filepath.Join(baseDir, "conf", "nginx")
	sitesDir := filepath.Join(nginxDir, "sites-enabled")
	for _, dir := range []string{sitesDir, filepath.Join(nginxDir, "logs"), filepath.Join(nginxDir, "temp")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", "", fmt.Errorf("create nginx dir %s: %w", dir, err)
		}
	}
	if err := writeFileIfMissing(nginxDir, "mime.types.tmp-*", filepath.Join(nginxDir, "mime.types"), []byte(defaultMimeTypes)); err != nil {
		return "", "", err
	}
	if err := writeFileIfMissing(nginxDir, "fastcgi_params.tmp-*", filepath.Join(nginxDir, "fastcgi_params"), []byte(defaultFastCGIParams)); err != nil {
		return "", "", err
	}
	rootConf := filepath.Join(nginxDir, "nginx.conf")
	info, err := os.Lstat(rootConf)
	if os.IsNotExist(err) {
		if err := fsutil.WriteAtomicTemp(nginxDir, "nginx.conf.tmp-*", rootConf, []byte(baseNginxConf), 0o644); err != nil {
			return "", "", err
		}
	} else if err != nil {
		return "", "", fmt.Errorf("stat nginx.conf: %w", err)
	} else if info.Mode()&os.ModeSymlink == 0 && info.Mode().IsRegular() {
		raw, rerr := fsutil.ReadFileCapped(rootConf, 64<<10)
		if rerr != nil {
			return "", "", fmt.Errorf("read nginx.conf: %w", rerr)
		}
		cur := string(raw)
		changed := false
		if updated, c := ensureNginxUpgradeMap(cur); c {
			cur = updated
			changed = true
		}
		if updated, c := ensureNginxMimeInclude(cur); c {
			cur = updated
			changed = true
		}
		if changed {
			if err := fsutil.WriteAtomicTemp(nginxDir, "nginx.conf.tmp-*", rootConf, []byte(cur), 0o644); err != nil {
				return "", "", err
			}
		}
	}
	return nginxDir, sitesDir, nil
}

// SyncVhosts dispatches vhost generation for the selected web server ("nginx", "caddy", "apache", or "native").
func SyncVhosts(webServer, baseDir, certsDir, bindAddr string, sites []Site, resolvePHPPort func(Site) int) (VhostSyncResult, error) {
	ws := strings.ToLower(strings.TrimSpace(webServer))
	if ws == "" {
		ws = "nginx"
	}
	switch ws {
	case "nginx":
		res, err := SyncNginxVhosts(baseDir, certsDir, bindAddr, sites, resolvePHPPort)
		res.WebServer = "nginx"
		return res, err
	case "caddy":
		caddyFile, count, err := SyncCaddyfile(baseDir, certsDir, bindAddr, sites, resolvePHPPort)
		if err != nil {
			return VhostSyncResult{}, err
		}
		return VhostSyncResult{
			WebServer:  "caddy",
			CaddyFile:  caddyFile,
			SitesCount: count,
		}, nil
	case "apache":
		apacheFile, count, err := SyncApacheVhosts(baseDir, certsDir, bindAddr, sites, resolvePHPPort)
		if err != nil {
			return VhostSyncResult{}, err
		}
		return VhostSyncResult{
			WebServer:  "apache",
			ApacheFile: apacheFile,
			SitesCount: count,
		}, nil
	case "native":
		count := 0
		for _, s := range sites {
			if ValidateDomain(s.Domain) == nil {
				count++
			}
		}
		return VhostSyncResult{
			WebServer:  "native",
			SitesCount: count,
			Validated:  true,
		}, nil
	default:
		return VhostSyncResult{}, fmt.Errorf("unsupported web server %q (use nginx, caddy, apache, or native)", webServer)
	}
}

const defaultNginxServerConf = "_00-default.conf"

func renderNginxDefaultServer(bindAddr string, includeTLS bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "server {\n    listen %s:80 default_server;\n    server_name _;\n    return 404 \"dev0: unknown local site $host\\n\";\n}\n", bindAddr)
	if includeTLS {
		fmt.Fprintf(&b, "server {\n    listen %s:443 ssl default_server;\n    server_name _;\n    ssl_reject_handshake on;\n}\n", bindAddr)
	}
	return b.String()
}

// SyncNginxVhosts writes conf/nginx/nginx.conf (if missing) and one sites-enabled/<domain>.conf per site.
func SyncNginxVhosts(baseDir, certsDir, bindAddr string, sites []Site, resolvePHPPort func(Site) int) (VhostSyncResult, error) {
	if strings.TrimSpace(bindAddr) == "" {
		bindAddr = "127.0.0.1"
	}
	validatedBind, err := config.ValidateLoopbackBindAddress(bindAddr)
	if err != nil {
		return VhostSyncResult{}, err
	}
	nginxDir, sitesDir, err := EnsureNginxBaseFiles(baseDir)
	if err != nil {
		return VhostSyncResult{}, err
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
	keep := make(map[string]bool, len(sites)+1)
	siteCount := 0
	anyTLS := false
	for _, s := range sites {
		if err := ValidateDomain(s.Domain); err != nil {
			continue
		}
		if s.TLSEnabled {
			anyTLS = true
		}
		phpPort := 9000
		if resolvePHPPort != nil {
			phpPort = resolvePHPPort(s)
		}
		var rendered string
		if customTpl != nil {
			serverNames, serr := nginxServerNames(s)
			if serr != nil {
				return VhostSyncResult{}, serr
			}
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
				"BindAddr":    formatListenAddr(validatedBind),
				"Domain":      s.Domain,
				"ServerNames": serverNames,
				"TLSEnabled":  s.TLSEnabled,
				"CertFile":    certFile,
				"KeyFile":     keyFile,
				"DocRoot":     docRoot,
				"Runtime":     s.Runtime,
				"ProxyPort":   s.ProxyPort,
				"PHPPort":     phpPort,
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
		siteCount++
		if err := fsutil.WriteAtomicTemp(sitesDir, fileName+".tmp-*", filepath.Join(sitesDir, fileName), []byte(rendered), 0o644); err != nil {
			return VhostSyncResult{}, err
		}
	}
	defaultConf := renderNginxDefaultServer(formatListenAddr(validatedBind), anyTLS)
	keep[strings.ToLower(defaultNginxServerConf)] = true
	if err := fsutil.WriteAtomicTemp(sitesDir, defaultNginxServerConf+".tmp-*", filepath.Join(sitesDir, defaultNginxServerConf), []byte(defaultConf), 0o644); err != nil {
		return VhostSyncResult{}, err
	}
	if entries, err := os.ReadDir(sitesDir); err == nil {
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(strings.ToLower(e.Name()), ".conf") && !keep[strings.ToLower(e.Name())] {
				_ = os.Remove(filepath.Join(sitesDir, e.Name()))
			}
		}
	}

	// Generate companion Apache legacy vhosts into a separate file so full httpd-vhosts.conf is never overwritten.
	apacheDir := filepath.Join(baseDir, "conf", "apache")
	apacheFile := filepath.Join(apacheDir, "httpd-vhosts-legacy.conf")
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
			aliasLine := ""
			if validAliases, aerr := ValidateAliases(s.Aliases); aerr == nil && len(validAliases) > 0 {
				aliasLine = "    ServerAlias " + strings.Join(validAliases, " ") + "\n"
			}
			fmt.Fprintf(&ab, "<VirtualHost %s:8080>\n    ServerName %s\n%s    DocumentRoot \"%s\"\n    <Directory \"%s\">\n        AllowOverride All\n        Require all granted\n    </Directory>\n    <IfModule mod_rewrite.c>\n        RewriteEngine On\n        RewriteCond %%{REQUEST_URI} !^/\\.well-known/ [NC]\n        RewriteRule (^|/)\\.(?:env|git(?:/|$)|ht) - [F,L,NC]\n    </IfModule>\n    <FilesMatch \"^\\.(?:env|git|ht)\">\n        Require all denied\n    </FilesMatch>\n</VirtualHost>\n\n",
				apacheHost, s.Domain, aliasLine, docRoot, docRoot)
		}
		if err := fsutil.WriteAtomicTemp(apacheDir, "httpd-vhosts-legacy.conf.tmp-*", apacheFile, []byte(ab.String()), 0o644); err != nil {
			apacheErr = fmt.Sprintf("write apache legacy vhosts: %v", err)
		}
	}

	return VhostSyncResult{
		NginxDir:    nginxDir,
		ApacheFile:  apacheFile,
		ApacheError: apacheErr,
		SitesCount:  siteCount,
	}, nil
}

// ValidateAndReloadNginx runs `nginx -t` and, if valid and running, `nginx -s reload`.
func ValidateAndReloadNginx(nginxExe, nginxDir string, reload bool) (bool, bool, string) {
	if strings.TrimSpace(nginxExe) == "" {
		return false, false, "nginx binary not detected"
	}
	confFile := filepath.Join(nginxDir, "nginx.conf")
	if _, err := os.Stat(confFile); err == nil {
		_ = os.MkdirAll(filepath.Join(nginxDir, "logs"), 0o755)
		_ = os.MkdirAll(filepath.Join(nginxDir, "temp"), 0o755)
	}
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
