package doctor

import (
	"context"
	"encoding/json"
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
	ID      string `json:"id"`
	Title   string `json:"title"`
	Status  string `json:"status"` // ok | warn | err
	Summary string `json:"summary"`
	Detail  string `json:"detail,omitempty"`
}

// Report bundles all diagnostic checks plus disk usage numbers.
type Report struct {
	Checks       []Check `json:"checks"`
	LogsBytes    int64   `json:"logsBytes"`
	BackupsBytes int64   `json:"backupsBytes"`
}

// Run evaluates Root CA trust, hosts sync drift, wwwRoots, missing composer extensions, and disk usage.
func Run(cfg config.Config, paths config.Paths, sites []vhosts.Site, phpIniPath string) Report {
	checks := make([]Check, 0, 6)

	// 1. Project roots exist
	missingRoots := 0
	for _, r := range cfg.WWWRoots {
		if info, err := os.Stat(r); err != nil || !info.IsDir() {
			missingRoots++
		}
	}
	if len(cfg.WWWRoots) == 0 {
		checks = append(checks, Check{ID: "roots", Title: "Project roots", Status: "warn", Summary: "No project root configured"})
	} else if missingRoots > 0 {
		checks = append(checks, Check{ID: "roots", Title: "Project roots", Status: "warn", Summary: fmt.Sprintf("%d configured root missing", missingRoots)})
	} else {
		checks = append(checks, Check{ID: "roots", Title: "Project roots", Status: "ok", Summary: fmt.Sprintf("%d roots accessible", len(cfg.WWWRoots))})
	}

	// 2. Local Root CA cert & trust
	caPath := filepath.Join(paths.CertsDir, "dev0-root-ca.crt")
	if _, err := os.Stat(caPath); err != nil {
		checks = append(checks, Check{ID: "ca", Title: "Local HTTPS Root CA", Status: "warn", Summary: "Not generated yet", Detail: "Enable TLS on any site or click Trust Root CA in Sites."})
	} else if runtime.GOOS == "windows" {
		trusted, checkErr := isRootCATrusted("dev0 Local Development CA")
		if checkErr != nil {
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
			checks = append(checks, Check{ID: "ca", Title: "Local HTTPS Root CA", Status: "ok", Summary: "Trusted in Windows User Root store"})
		} else {
			checks = append(checks, Check{ID: "ca", Title: "Local HTTPS Root CA", Status: "warn", Summary: "Generated, not yet trusted", Detail: "Click Trust Root CA in Sites."})
		}
	} else {
		checks = append(checks, Check{ID: "ca", Title: "Local HTTPS Root CA", Status: "ok", Summary: "Certificate present"})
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
		checks = append(checks, Check{ID: "hosts", Title: "Windows hosts file", Status: "ok", Summary: "No discovered sites to sync"})
	} else if len(missingDomains) == 0 {
		checks = append(checks, Check{ID: "hosts", Title: "Windows hosts file", Status: "ok", Summary: fmt.Sprintf("All %d site domains present", len(sites))})
	} else {
		checks = append(checks, Check{
			ID:      "hosts",
			Title:   "Windows hosts file",
			Status:  "warn",
			Summary: fmt.Sprintf("%d domains missing from hosts", len(missingDomains)),
			Detail:  strings.Join(missingDomains[:min(len(missingDomains), 8)], ", "),
		})
	}

	// 4. Composer ext-* requirements vs active php.ini
	missingExts := CheckComposerExtensions(sites, phpIniPath)
	if phpIniPath == "" {
		checks = append(checks, Check{ID: "php-ext", Title: "Composer PHP extensions", Status: "warn", Summary: "No active php.ini found to inspect"})
	} else if len(missingExts) == 0 {
		checks = append(checks, Check{ID: "php-ext", Title: "Composer PHP extensions", Status: "ok", Summary: "No disabled required ext-* found"})
	} else {
		checks = append(checks, Check{
			ID:      "php-ext",
			Title:   "Composer PHP extensions",
			Status:  "warn",
			Summary: fmt.Sprintf("%d required extensions disabled", len(missingExts)),
			Detail:  strings.Join(missingExts, ", "),
		})
	}

	// 5. Disk usage for logs/ and backups/
	logsBytes := dirSize(paths.LogsDir)
	backupsBytes := dirSize(cfg.BackupDir)
	diskStatus := "ok"
	if logsBytes+backupsBytes > 1<<30 {
		diskStatus = "warn"
	}
	checks = append(checks, Check{
		ID:      "disk",
		Title:   "Storage usage",
		Status:  diskStatus,
		Summary: fmt.Sprintf("Logs: %s · Backups: %s", formatBytes(logsBytes), formatBytes(backupsBytes)),
	})

	return Report{Checks: checks, LogsBytes: logsBytes, BackupsBytes: backupsBytes}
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
