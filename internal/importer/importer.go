package importer

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/fsutil"
)

const maxStackDirEntries = 1000

// DetectedStack summarizes an existing Laragon, XAMPP, or custom local web stack.
type DetectedStack struct {
	Kind        string            `json:"kind"` // laragon | xampp | custom
	RootDir     string            `json:"rootDir"`
	WWWRoots    []string          `json:"wwwRoots"`
	Services    map[string]string `json:"services"`
	PHPVersions []string          `json:"phpVersions"`
	SiteCount   int               `json:"siteCount"`
}

// ApachePresetManifest builds a services.d/apache.json manifest for legacy .htaccess projects.
func ApachePresetManifest(binaryPath string, port int) config.ServiceManifest {
	if port <= 0 {
		port = 8080
	}
	return config.ServiceManifest{
		ID:           "apache",
		Name:         "Apache HTTPD",
		Category:     "web",
		BinaryNames:  []string{"httpd.exe"},
		DetectGlobs:  []string{`C:\laragon\bin\apache\*\bin\httpd.exe`, `D:\laragon\bin\apache\*\bin\httpd.exe`, `C:\xampp\apache\bin\httpd.exe`},
		DefaultPorts: []int{port},
		ArgsTemplate: []string{"-f", "{{.ConfigFile}}"},
		LogPaths:     []string{"{{.LogsDir}}/apache-error.log", "{{.LogsDir}}/apache-access.log"},
		HealthProbe:  fmt.Sprintf("tcp:%d", port),
		Version:      "2.4",
		Enabled:      true,
		BuiltIn:      false,
	}
}

// InstallApachePreset writes services.d/apache.json atomically and returns its path.
func InstallApachePreset(servicesDir, _ string, port int) (string, error) {
	if err := os.MkdirAll(servicesDir, 0o755); err != nil {
		return "", err
	}
	mf := ApachePresetManifest("", port)
	if err := mf.Validate(); err != nil {
		return "", err
	}
	data, err := json.MarshalIndent(mf, "", "  ")
	if err != nil {
		return "", err
	}
	dest := filepath.Join(servicesDir, "apache.json")
	tmp, err := os.CreateTemp(servicesDir, "apache.json.tmp-*")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return "", err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return "", err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(tmpName, dest); err != nil {
		return "", err
	}
	cleanup = false
	return dest, nil
}

// ScanExternalStacks checks standard Laragon/XAMPP locations (plus optional extra root folders).
func ScanExternalStacks(extraRoots []string) []DetectedStack {
	type probe struct {
		dir  string
		kind string
	}
	probes := []probe{
		{`C:\laragon`, "laragon"},
		{`D:\laragon`, "laragon"},
		{`C:\xampp`, "xampp"},
		{`D:\xampp`, "xampp"},
	}
	for _, r := range extraRoots {
		if strings.TrimSpace(r) != "" {
			probes = append(probes, probe{filepath.Clean(r), "custom"})
		}
	}

	seen := make(map[string]struct{})
	out := make([]DetectedStack, 0, 4)
	for _, p := range probes {
		key := strings.ToLower(filepath.Clean(p.dir))
		if _, dup := seen[key]; dup {
			continue
		}
		if info, err := os.Stat(p.dir); err != nil || !info.IsDir() {
			continue
		}
		seen[key] = struct{}{}
		stack := inspectStackDir(p.dir, p.kind)
		if len(stack.WWWRoots) > 0 || len(stack.Services) > 0 {
			out = append(out, stack)
		}
	}
	return out
}

func inspectStackDir(root, kind string) DetectedStack {
	st := DetectedStack{
		Kind:     kind,
		RootDir:  root,
		Services: make(map[string]string),
	}
	for _, sub := range []string{"www", "htdocs"} {
		cand := filepath.Join(root, sub)
		if info, err := os.Stat(cand); err == nil && info.IsDir() {
			st.WWWRoots = append(st.WWWRoots, cand)
			if entries, err := fsutil.ReadDirCapped(cand, maxStackDirEntries); err == nil {
				for _, e := range entries {
					if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
						st.SiteCount++
					}
				}
			}
		}
	}

	globFirst := func(patterns ...string) string {
		for _, pat := range patterns {
			if matches, err := filepath.Glob(filepath.Join(root, pat)); err == nil && len(matches) > 0 {
				return matches[len(matches)-1]
			}
		}
		return ""
	}
	if p := globFirst(filepath.FromSlash("bin/nginx/*/nginx.exe")); p != "" {
		st.Services["nginx"] = p
	}
	if p := globFirst(filepath.FromSlash("bin/apache/*/bin/httpd.exe"), filepath.FromSlash("apache/bin/httpd.exe")); p != "" {
		st.Services["apache"] = p
	}
	if p := globFirst(filepath.FromSlash("bin/mysql/*/bin/mysqld.exe"), filepath.FromSlash("mysql/bin/mysqld.exe")); p != "" {
		st.Services["mysql"] = p
	}
	if p := globFirst(filepath.FromSlash("bin/redis/*/redis-server.exe")); p != "" {
		st.Services["redis"] = p
	}
	if matches, err := filepath.Glob(filepath.Join(root, filepath.FromSlash("bin/php/*/php-cgi.exe"))); err == nil {
		for _, m := range matches {
			st.PHPVersions = append(st.PHPVersions, filepath.Base(filepath.Dir(m)))
			st.Services["php"] = m
		}
	}
	if p := globFirst(filepath.FromSlash("php/php-cgi.exe")); p != "" && st.Services["php"] == "" {
		st.PHPVersions = append(st.PHPVersions, "xampp-php")
		st.Services["php"] = p
	}
	return st
}

// ApplyImport merges detected www/htdocs folders into cfg and optionally installs services.d/apache.json.
func ApplyImport(cfg config.Config, servicesDir string, stack DetectedStack, addWWW, installApache bool, apachePort int) (config.Config, bool, error) {
	if addWWW {
		existing := make(map[string]struct{}, len(cfg.WWWRoots))
		for _, r := range cfg.WWWRoots {
			existing[strings.ToLower(filepath.Clean(r))] = struct{}{}
		}
		for _, r := range stack.WWWRoots {
			key := strings.ToLower(filepath.Clean(r))
			if _, ok := existing[key]; !ok {
				cfg.WWWRoots = append(cfg.WWWRoots, filepath.Clean(r))
				existing[key] = struct{}{}
			}
		}
	}
	apacheInstalled := false
	if installApache {
		if _, err := InstallApachePreset(servicesDir, stack.Services["apache"], apachePort); err != nil {
			return cfg, false, err
		}
		apacheInstalled = true
	}
	return cfg, apacheInstalled, nil
}
