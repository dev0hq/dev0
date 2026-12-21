package doctor

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/fsutil"
	"github.com/dev0hq/dev0/internal/phpmgr"
	"github.com/dev0hq/dev0/internal/ports"
	"github.com/dev0hq/dev0/internal/services"
	"github.com/dev0hq/dev0/internal/vhosts"
	"github.com/dev0hq/dev0/internal/winproc"
)

const (
	certutilTimeout     = 5 * time.Second
	certutilWaitDelay   = 2 * time.Second
	maxCertutilOutBytes = 256 << 10 // 256 KiB
	maxHostsBytes       = 16 << 20  // 16 MiB
	maxDoctorFileBytes  = 2 << 20   // 2 MiB
	dirSizeTimeout      = 3 * time.Second
	dirSizeMaxEntries   = 20000
)

// Check represents one diagnostic result shown in dev0 doctor.
type Check struct {
	ID            string `json:"id"`
	Title         string `json:"title"`
	Status        string `json:"status"` // ok | warn | err
	Summary       string `json:"summary"`
	Detail        string `json:"detail,omitempty"`
	ActionView    string `json:"actionView,omitempty"`
	ActionSection string `json:"actionSection,omitempty"`
	ActionLabel   string `json:"actionLabel,omitempty"`
}

// Options supplies runtime context for extended diagnostics.
type Options struct {
	Services        []services.ServiceStatus
	PHPVersions     []phpmgr.PHPVersion
	NginxExe        string
	SecretsHealth   string
	DaemonStatus    *DaemonProbeResult
	NativeProxy     *NativeProxyProbe
	PortOwners      map[int]ports.PortOwner
	PluginApprovals map[string]PluginApprovalRecord
	RemotesTrust    []RemoteTrustRecord
}

// Report bundles all diagnostic checks plus disk usage numbers.
type Report struct {
	Checks         []Check `json:"checks"`
	LogsBytes      int64   `json:"logsBytes"`
	BackupsBytes   int64   `json:"backupsBytes"`
	RuntimesBytes  int64   `json:"runtimesBytes"`
	CertExpiry     string  `json:"certExpiry,omitempty"`
	CertThumbprint string  `json:"certThumbprint,omitempty"`
}

// Run evaluates Root CA trust, hosts sync drift, wwwRoots, missing composer extensions, and disk usage.
func Run(cfg config.Config, paths config.Paths, sites []vhosts.Site, phpIniPath string) Report {
	return RunWithOptions(cfg, paths, sites, phpIniPath, Options{})
}

// RunWithOptions runs baseline plus extended environment diagnostics (nginx -t, ports, tools, keyring, cert expiry, runtimes).
func RunWithOptions(cfg config.Config, paths config.Paths, sites []vhosts.Site, phpIniPath string, opts Options) Report {
	checks := make([]Check, 0, 12)

	// 1. Project roots exist
	missingRoots := 0
	for _, r := range cfg.WWWRoots {
		if info, err := os.Stat(r); err != nil || !info.IsDir() {
			missingRoots++
		}
	}
	if len(cfg.WWWRoots) == 0 {
		checks = append(checks, Check{ID: "roots", Title: "Project roots", Status: "warn", Summary: "No project root configured", ActionView: "settings", ActionSection: "stack", ActionLabel: "Open Stack & Network"})
	} else if missingRoots > 0 {
		checks = append(checks, Check{ID: "roots", Title: "Project roots", Status: "warn", Summary: fmt.Sprintf("%d configured root missing", missingRoots), ActionView: "settings", ActionSection: "stack", ActionLabel: "Open Stack & Network"})
	} else {
		checks = append(checks, Check{ID: "roots", Title: "Project roots", Status: "ok", Summary: fmt.Sprintf("%d roots accessible", len(cfg.WWWRoots)), ActionView: "settings", ActionSection: "stack", ActionLabel: "Open Stack & Network"})
	}

	// 2. Local Root CA cert, expiry, thumbprint & trust
	caPath := filepath.Join(paths.CertsDir, "dev0-root-ca.crt")
	certExpiry := ""
	certThumbprint := ""
	if rawCA, err := os.ReadFile(caPath); err != nil {
		checks = append(checks, Check{ID: "ca", Title: "Local HTTPS Root CA", Status: "warn", Summary: "Not generated yet", Detail: "Enable TLS on any site or click Trust Root CA in Sites.", ActionView: "sites", ActionLabel: "Open Sites"})
	} else {
		expiryNote := ""
		expiryWarn := false
		if blk, _ := pem.Decode(rawCA); blk != nil {
			if cert, perr := x509.ParseCertificate(blk.Bytes); perr == nil {
				certExpiry = cert.NotAfter.UTC().Format("2006-01-02")
				sum := sha256.Sum256(cert.Raw)
				certThumbprint = strings.ToUpper(hex.EncodeToString(sum[:8]))
				daysLeft := int(time.Until(cert.NotAfter).Hours() / 24)
				expiryNote = fmt.Sprintf("expires %s (%dd) · SHA-256 %s…", certExpiry, daysLeft, certThumbprint)
				if daysLeft < 30 {
					expiryWarn = true
				}
			}
		}
		trusted, checkErr := isRootCATrusted("dev0 Local Development CA")
		if checkErr != nil && runtime.GOOS == "windows" {
			ctx, cancel := context.WithTimeout(context.Background(), certutilTimeout)
			defer cancel()
			out := winproc.NewCappedBuffer(maxCertutilOutBytes)
			cmd := exec.CommandContext(ctx, systemCertutilExe(), "-user", "-store", "Root", "dev0 Local Development CA")
			cmd.WaitDelay = certutilWaitDelay
			winproc.ConfigureHiddenWindow(cmd)
			cmd.Stdout = out
			cmd.Stderr = out
			err := cmd.Run()
			trusted = err == nil && strings.Contains(out.String(), "dev0 Local Development CA")
		}
		if trusted {
			status := "ok"
			if expiryWarn {
				status = "warn"
			}
			summary := "Trusted in system certificate store"
			switch runtime.GOOS {
			case "windows":
				summary = "Trusted in Windows User Root store"
			case "darwin":
				summary = "Trusted in macOS Keychain"
			case "linux":
				summary = "Trusted in system/NSS certificate store"
			}
			checks = append(checks, Check{ID: "ca", Title: "Local HTTPS Root CA", Status: status, Summary: summary, Detail: expiryNote, ActionView: "sites", ActionLabel: "Open Sites"})
		} else {
			checks = append(checks, Check{ID: "ca", Title: "Local HTTPS Root CA", Status: "warn", Summary: "Generated, not yet trusted", Detail: strings.TrimSpace("Click Trust Root CA in Sites. " + expiryNote), ActionView: "sites", ActionLabel: "Open Sites"})
		}
	}

	// 3. Hosts sync drift
	hostsRaw, _ := fsutil.ReadFileCapped(vhosts.DefaultWindowsHostsPath(), maxHostsBytes)
	hostSet := parseHostsSet(string(hostsRaw))
	var missingDomains []string
	for _, s := range sites {
		if _, ok := hostSet[strings.ToLower(strings.TrimSpace(s.Domain))]; !ok {
			missingDomains = append(missingDomains, s.Domain)
		}
	}
	if len(sites) == 0 {
		checks = append(checks, Check{ID: "hosts", Title: "System hosts file", Status: "ok", Summary: "No discovered sites to sync", ActionView: "sites", ActionLabel: "Open Sites"})
	} else if len(missingDomains) == 0 {
		checks = append(checks, Check{ID: "hosts", Title: "System hosts file", Status: "ok", Summary: fmt.Sprintf("All %d site domains present", len(sites)), ActionView: "sites", ActionLabel: "Open Sites"})
	} else {
		checks = append(checks, Check{
			ID:          "hosts",
			Title:       "System hosts file",
			Status:      "warn",
			Summary:     fmt.Sprintf("%d domains missing from hosts", len(missingDomains)),
			Detail:      strings.Join(missingDomains[:min(len(missingDomains), 8)], ", "),
			ActionView:  "sites",
			ActionLabel: "Open Sites",
		})
	}

	// 4. Composer ext-* requirements vs active php.ini
	missingExts := CheckComposerExtensions(sites, phpIniPath)
	if phpIniPath == "" {
		checks = append(checks, Check{ID: "php-ext", Title: "Composer PHP extensions", Status: "warn", Summary: "No active php.ini found to inspect", ActionView: "services", ActionLabel: "Open Services"})
	} else if len(missingExts) == 0 {
		checks = append(checks, Check{ID: "php-ext", Title: "Composer PHP extensions", Status: "ok", Summary: "No disabled required ext-* found", ActionView: "services", ActionLabel: "Open Services"})
	} else {
		checks = append(checks, Check{
			ID:          "php-ext",
			Title:       "Composer PHP extensions",
			Status:      "warn",
			Summary:     fmt.Sprintf("%d required extensions disabled", len(missingExts)),
			Detail:      strings.Join(missingExts, ", "),
			ActionView:  "services",
			ActionLabel: "Open Services",
		})
	}

	// 5. Nginx config validation (when nginx binary & nginx.conf exist)
	nginxDir := filepath.Join(paths.BaseDir, "conf", "nginx")
	if _, err := os.Stat(filepath.Join(nginxDir, "nginx.conf")); err == nil && strings.TrimSpace(opts.NginxExe) != "" {
		ok, _, msg := vhosts.ValidateAndReloadNginx(opts.NginxExe, nginxDir, false)
		if ok {
			checks = append(checks, Check{ID: "nginx", Title: "Nginx configuration", Status: "ok", Summary: "nginx -t passed", ActionView: "services", ActionLabel: "Open Services"})
		} else {
			checks = append(checks, Check{ID: "nginx", Title: "Nginx configuration", Status: "err", Summary: "nginx -t failed", Detail: msg, ActionView: "services", ActionLabel: "Open Services"})
		}
	}

	// 6. Service port conflicts
	if len(opts.Services) > 0 {
		var conflicts []string
		for _, st := range opts.Services {
			if st.Status == "conflict" {
				conflicts = append(conflicts, fmt.Sprintf("%s (:%d)", st.Name, st.ActivePort))
			}
		}
		if len(conflicts) > 0 {
			checks = append(checks, Check{ID: "ports", Title: "Service ports", Status: "warn", Summary: fmt.Sprintf("%d port conflict(s)", len(conflicts)), Detail: strings.Join(conflicts, ", "), ActionView: "services", ActionLabel: "Open Services"})
		} else {
			checks = append(checks, Check{ID: "ports", Title: "Service ports", Status: "ok", Summary: "No service port conflicts detected", ActionView: "services", ActionLabel: "Open Services"})
		}
	}

	// 7. Developer CLI tools availability
	tools := []string{"git", "composer", "node", "mysqldump", "pg_dump"}
	var foundTools, missingTools []string
	for _, t := range tools {
		if _, err := exec.LookPath(t); err == nil {
			foundTools = append(foundTools, t)
		} else {
			missingTools = append(missingTools, t)
		}
	}
	toolStatus := "ok"
	if len(missingTools) == len(tools) {
		toolStatus = "warn"
	}
	toolDetail := ""
	if len(missingTools) > 0 {
		toolDetail = "Missing on PATH: " + strings.Join(missingTools, ", ")
	}
	checks = append(checks, Check{ID: "tools", Title: "CLI tools", Status: toolStatus, Summary: fmt.Sprintf("%d/%d tools found on PATH", len(foundTools), len(tools)), Detail: toolDetail, ActionView: "settings", ActionSection: "stack", ActionLabel: "Open Stack & Network"})

	// 8. Credential Manager / OS keyring health
	if strings.TrimSpace(opts.SecretsHealth) != "" {
		st := "ok"
		if strings.Contains(strings.ToLower(opts.SecretsHealth), "error") || strings.Contains(strings.ToLower(opts.SecretsHealth), "unavailable") {
			st = "err"
		}
		checks = append(checks, Check{ID: "keyring", Title: "Credential store", Status: st, Summary: opts.SecretsHealth, ActionView: "settings", ActionSection: "security", ActionLabel: "Open Security & Vault"})
	}

	// 9. Per-site pinned PHP versions
	if len(opts.PHPVersions) > 0 && len(sites) > 0 {
		installed := make(map[string]bool, len(opts.PHPVersions))
		for _, v := range opts.PHPVersions {
			installed[strings.TrimSpace(v.Version)] = true
		}
		var badPins []string
		for _, s := range sites {
			if s.Manifest != nil && strings.TrimSpace(s.Manifest.PHPVersion) != "" && !installed[strings.TrimSpace(s.Manifest.PHPVersion)] {
				badPins = append(badPins, fmt.Sprintf("%s (wants %s)", s.Domain, s.Manifest.PHPVersion))
			}
		}
		if len(badPins) > 0 {
			checks = append(checks, Check{ID: "site-php", Title: "Per-site PHP versions", Status: "warn", Summary: fmt.Sprintf("%d site(s) pin missing PHP", len(badPins)), Detail: strings.Join(badPins, ", "), ActionView: "sites", ActionLabel: "Open Sites"})
		} else {
			checks = append(checks, Check{ID: "site-php", Title: "Per-site PHP versions", Status: "ok", Summary: "All pinned PHP versions installed", ActionView: "sites", ActionLabel: "Open Sites"})
		}
	}

	// 10. Extended Wave 3 checks: dev0d daemon, native proxy, plugins.d SHA-256 drift, trusted_remotes SHA-256 drift.
	checks = append(checks, runExtendedChecks(cfg, paths, opts)...)

	// 11. Disk usage for logs/, backups/, and runtimes/
	logsBytes := dirSize(paths.LogsDir)
	backupsBytes := dirSize(cfg.BackupDir)
	runtimesBytes := dirSize(cfg.RuntimeDir)
	diskStatus := "ok"
	if logsBytes+backupsBytes > 1<<30 {
		diskStatus = "warn"
	}
	checks = append(checks, Check{
		ID:            "disk",
		Title:         "Storage usage",
		Status:        diskStatus,
		Summary:       fmt.Sprintf("Logs: %s · Backups: %s · Runtimes: %s", formatBytes(logsBytes), formatBytes(backupsBytes), formatBytes(runtimesBytes)),
		ActionView:    "settings",
		ActionSection: "stack",
		ActionLabel:   "Open Stack & Network",
	})

	return Report{
		Checks:         checks,
		LogsBytes:      logsBytes,
		BackupsBytes:   backupsBytes,
		RuntimesBytes:  runtimesBytes,
		CertExpiry:     certExpiry,
		CertThumbprint: certThumbprint,
	}
}

func parseHostsSet(content string) map[string]struct{} {
	hosts := make(map[string]struct{})
	for _, line := range strings.Split(content, "\n") {
		if idx := strings.IndexByte(line, '#'); idx >= 0 {
			line = line[:idx]
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		for _, host := range fields[1:] {
			hosts[strings.ToLower(host)] = struct{}{}
		}
	}
	return hosts
}

// CheckComposerExtensions compares composer.json require["ext-*"] against enabled extensions in phpIniPath.
func CheckComposerExtensions(sites []vhosts.Site, phpIniPath string) []string {
	if phpIniPath == "" {
		return nil
	}
	data, err := fsutil.ReadFileCapped(phpIniPath, maxDoctorFileBytes)
	if err != nil {
		return nil
	}
	parsed := phpmgr.ParsePHPIni(string(data), phpIniPath)
	enabled := make(map[string]bool)
	for _, e := range parsed.Extensions {
		if e.Enabled {
			enabled[e.Name] = true
		}
	}

	missingSet := make(map[string]struct{})
	for _, s := range sites {
		compPath := filepath.Join(s.Path, "composer.json")
		raw, err := fsutil.ReadFileCapped(compPath, maxDoctorFileBytes)
		if err != nil {
			continue
		}
		var doc struct {
			Require map[string]string `json:"require"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			continue
		}
		for pkg := range doc.Require {
			if !strings.HasPrefix(strings.ToLower(pkg), "ext-") {
				continue
			}
			ext := phpmgr.NormalizeExtensionName(strings.TrimPrefix(strings.ToLower(pkg), "ext-"))
			if isTracked(parsed.Extensions, ext) && !enabled[ext] {
				missingSet[ext] = struct{}{}
			}
		}
	}
	out := make([]string, 0, len(missingSet))
	for k := range missingSet {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func isTracked(exts []phpmgr.PHPExtension, name string) bool {
	for _, e := range exts {
		if e.Name == name {
			return true
		}
	}
	return false
}

func dirSize(root string) int64 {
	var total int64
	seen := 0
	deadline := time.Now().Add(dirSizeTimeout)
	_ = filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
		seen++
		if seen > dirSizeMaxEntries || time.Now().After(deadline) {
			return fs.SkipAll
		}
		if err != nil || d.IsDir() {
			return nil
		}
		if info, err := d.Info(); err == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}

func formatBytes(b int64) string {
	switch {
	case b >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(b)/(1<<30))
	case b >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(b)/(1<<20))
	case b >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(b)/(1<<10))
	default:
		return fmt.Sprintf("%d B", b)
	}
}
