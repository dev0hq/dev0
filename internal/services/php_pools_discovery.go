package services

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"github.com/dev0hq/dev0/internal/fsutil"
	"github.com/dev0hq/dev0/internal/winproc"
)

var homebrewPHPRoots = []string{
	"/opt/homebrew/opt",
	"/usr/local/opt",
	"/home/linuxbrew/.linuxbrew/opt",
}

func isPHPFPMBinary(p string) bool {
	return strings.HasPrefix(strings.ToLower(filepath.Base(strings.TrimSpace(p))), "php-fpm")
}

// DiscoverHomebrewPHPBins returns existing Homebrew and Linuxbrew PHP bin/sbin directories (newest first).
func DiscoverHomebrewPHPBins() []string {
	roots := append([]string(nil), homebrewPHPRoots...)
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		roots = append(roots, filepath.Join(home, ".linuxbrew", "opt"))
	}
	return discoverHomebrewPHPBinsInRoots(roots)
}

func discoverHomebrewPHPBinsInRoots(roots []string) []string {
	seen := make(map[string]struct{})
	var dirs []string
	for _, root := range roots {
		for _, d := range discoverHomebrewPHPBinsIn(root) {
			if _, dup := seen[d]; dup {
				continue
			}
			seen[d] = struct{}{}
			dirs = append(dirs, d)
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(dirs)))
	return dirs
}

func discoverHomebrewPHPBinsIn(root string) []string {
	var dirs []string
	for _, sub := range []string{"bin", "sbin"} {
		matches, _ := filepath.Glob(filepath.Join(root, "php*", sub))
		for _, m := range matches {
			if st, err := os.Stat(m); err == nil && st.IsDir() {
				dirs = append(dirs, filepath.Clean(m))
			}
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(dirs)))
	return dirs
}

// ResolvePHPPoolBinary resolves candidate on POSIX to php-fpm when php-cgi is unavailable.
func ResolvePHPPoolBinary(candidate string) string {
	raw := strings.TrimSpace(candidate)
	if raw != "" {
		if isUNCOrDevicePath(raw) {
			return raw
		}
		if st, err := os.Stat(raw); err == nil && !st.IsDir() {
			return raw
		}
	}
	if runtime.GOOS == "windows" {
		return raw
	}
	if raw != "" {
		if strings.EqualFold(filepath.Base(raw), "php-cgi") {
			dir := filepath.Dir(raw)
			for _, cand := range []string{filepath.Join(dir, "php-fpm"), filepath.Join(filepath.Dir(dir), "sbin", "php-fpm")} {
				if st, err := os.Stat(cand); err == nil && !st.IsDir() {
					return cand
				}
			}
		}
		return raw
	}
	for _, name := range []string{"php-cgi", "php-fpm"} {
		for _, d := range DiscoverHomebrewPHPBins() {
			if p := filepath.Join(d, name); fileIsRegular(p) {
				return p
			}
		}
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	return raw
}

func fileIsRegular(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir() && st.Mode().IsRegular()
}

func phpPoolWorkerArgs(key, cleanExe, bindAddr string, workerPort, maxChildren int, logsDir string) ([]string, error) {
	addr := net.JoinHostPort(bindAddr, strconv.Itoa(workerPort))
	if !isPHPFPMBinary(cleanExe) {
		return []string{"-b", addr}, nil
	}
	_ = os.MkdirAll(logsDir, 0o750)
	base := fmt.Sprintf("php-fpm-%s-%d.conf", strings.TrimSuffix(safePHPPoolLogName(key), ".log"), workerPort)
	confPath := filepath.Join(logsDir, base)
	conf := fmt.Sprintf("[global]\ndaemonize = no\nerror_log = /dev/stderr\n\n[www]\nlisten = %s\npm = ondemand\npm.max_children = %d\npm.process_idle_timeout = 10s\nclear_env = no\n", addr, ClampPHPPoolWorkers(maxChildren))
	if err := fsutil.WriteAtomicTemp(logsDir, "php-fpm-*.conf.tmp", confPath, []byte(conf), 0o600); err != nil {
		return nil, fmt.Errorf("write php-fpm config: %w", err)
	}
	return []string{"-F", "-y", confPath}, nil
}

func (m *Manager) startPoolWorkerCompat(key, cleanExe, bindAddr string, wPort int, maxBytes int64, keep int, job *winproc.JobObject) (*exec.Cmd, error) {
	if !isPHPFPMBinary(cleanExe) {
		return m.startPoolWorkerCmd(key, cleanExe, bindAddr, wPort, maxBytes, keep, job)
	}
	args, err := phpPoolWorkerArgs(key, cleanExe, bindAddr, wPort, 1, m.paths.LogsDir)
	if err != nil {
		return nil, err
	}
	var lf *os.File
	if f, lerr := openServiceLogWithRotation(filepath.Join(m.paths.LogsDir, safePHPPoolLogName(key)), maxBytes, keep); lerr == nil {
		lf = f
		defer func() { _ = lf.Close() }()
	}
	// #nosec G204 -- cleanExe is validated as a local regular file and args are generated internally.
	c := exec.CommandContext(context.Background(), cleanExe, args...)
	winproc.ConfigureHiddenProcessGroup(c)
	c.Dir, c.Env = filepath.Dir(cleanExe), phpPoolEnvWithWorkers(os.Environ(), 1)
	if lf != nil {
		c.Stdout, c.Stderr = lf, lf
	}
	if err := c.Start(); err != nil {
		return nil, err
	}
	if job != nil {
		_ = job.Assign(c)
	}
	return c, nil
}
