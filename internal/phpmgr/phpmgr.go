package phpmgr

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/fsutil"
)

const (
	maxPHPIniBytes       = 4 << 20 // 4 MiB
	maxPHPIniBackups     = 5
	scanVersionsCacheTTL = 15 * time.Second
)

type scanCacheEntry struct {
	versions  []PHPVersion
	expiresAt time.Time
}

var (
	scanCacheMu sync.Mutex
	scanCache   = make(map[string]scanCacheEntry)
)

// PHPVersion describes a detected local PHP runtime directory.
type PHPVersion struct {
	Version string `json:"version"`
	Dir     string `json:"dir"`
	PHPExe  string `json:"phpExe"`
	CGIExe  string `json:"cgiExe"`
	IniPath string `json:"iniPath"`
	Source  string `json:"source"`
	Port    int    `json:"port"`
}

// PHPExtension describes a toggleable PHP extension line inside php.ini.
type PHPExtension struct {
	Name     string `json:"name"`
	Enabled  bool   `json:"enabled"`
	LineKind string `json:"lineKind"` // extension or zend_extension
	Present  bool   `json:"present"`
}

// PHPIniSettings summarizes common php.ini extensions and directives.
type PHPIniSettings struct {
	IniPath    string            `json:"iniPath"`
	Extensions []PHPExtension    `json:"extensions"`
	Directives map[string]string `json:"directives"`
}

// PHPIniPatch applies selective toggles and directive updates to php.ini.
type PHPIniPatch struct {
	Extensions map[string]bool   `json:"extensions"`
	Directives map[string]string `json:"directives"`
}

var ManagedExtensions = []string{
	"bcmath", "curl", "exif", "fileinfo", "gd", "intl", "mbstring",
	"mysqli", "openssl", "pdo_mysql", "pdo_pgsql", "pgsql", "redis",
	"soap", "xdebug", "zip",
}

var ManagedDirectives = []string{
	"memory_limit",
	"upload_max_filesize",
	"post_max_size",
	"max_execution_time",
	"display_errors",
	"date.timezone",
}

var (
	extLineRe  = regexp.MustCompile(`^(\s*)(;?)\s*(zend_extension|extension)\s*=\s*["']?([^"';\r\n]+?)["']?\s*$`)
	dirLineRe  = regexp.MustCompile(`^(\s*)(;?)\s*([a-zA-Z0-9_.-]+)\s*=\s*(.*?)\s*$`)
	verFromStr = regexp.MustCompile(`(\d+\.\d+(?:\.\d+)?)`)
	safeValRe  = regexp.MustCompile(`^[A-Za-z0-9_./+\- :]+$`)
	extNameRe  = regexp.MustCompile(`^[a-z0-9_]+$`)
)

func scanCacheKey(runtimesDir string, extraDirs []string) string {
	var b strings.Builder
	if strings.TrimSpace(runtimesDir) != "" {
		b.WriteString(filepath.Clean(runtimesDir))
	}
	for _, d := range extraDirs {
		if strings.TrimSpace(d) == "" {
			continue
		}
		b.WriteByte(0)
		b.WriteString(filepath.Clean(d))
	}
	return b.String()
}

// ScanVersions locates local PHP installs from dev0 runtimes, Laragon, XAMPP, Scoop/Choco, and PATH.
func ScanVersions(runtimesDir string, extraDirs []string) []PHPVersion {
	cacheKey := scanCacheKey(runtimesDir, extraDirs)
	now := time.Now()
	scanCacheMu.Lock()
	if entry, ok := scanCache[cacheKey]; ok && now.Before(entry.expiresAt) {
		cloned := append([]PHPVersion(nil), entry.versions...)
		scanCacheMu.Unlock()
		return cloned
	}
	scanCacheMu.Unlock()

	type cand struct {
		dir    string
		source string
	}
	var cands []cand
	if runtimesDir != "" {
		if matches, err := filepath.Glob(filepath.Join(runtimesDir, "php", "*")); err == nil {
			for _, m := range matches {
				cands = append(cands, cand{dir: m, source: "managed"})
			}
		}
		cands = append(cands, cand{dir: filepath.Join(runtimesDir, "php"), source: "managed"})
	}
	globs := []struct {
		pattern string
		source  string
	}{
		{`C:\laragon\bin\php\*`, "laragon"},
		{`D:\laragon\bin\php\*`, "laragon"},
		{`C:\xampp\php`, "xampp"},
		{`D:\xampp\php`, "xampp"},
	}
	for _, root := range homebrewOptRoots() {
		globs = append(globs,
			struct {
				pattern string
				source  string
			}{pattern: filepath.Join(root, "php*", "bin"), source: "homebrew"},
			struct {
				pattern string
				source  string
			}{pattern: filepath.Join(root, "php*"), source: "homebrew"},
		)
	}
	for _, g := range globs {
		if matches, err := filepath.Glob(g.pattern); err == nil {
			for _, m := range matches {
				cands = append(cands, cand{dir: m, source: g.source})
			}
		}
	}
	if p, err := exec.LookPath("php.exe"); err == nil {
		cands = append(cands, cand{dir: filepath.Dir(p), source: "path"})
	} else if p, err := exec.LookPath("php"); err == nil {
		cands = append(cands, cand{dir: filepath.Dir(p), source: "path"})
	}
	for _, d := range extraDirs {
		if strings.TrimSpace(d) != "" {
			cands = append(cands, cand{dir: d, source: "custom"})
		}
	}

	seen := make(map[string]struct{})
	out := make([]PHPVersion, 0, len(cands))
	for _, c := range cands {
		clean := filepath.Clean(c.dir)
		key := strings.ToLower(clean)
		if _, dup := seen[key]; dup {
			continue
		}
		phpExe := firstExisting(filepath.Join(clean, "php.exe"), filepath.Join(clean, "php"))
		if phpExe == "" {
			continue
		}
		seen[key] = struct{}{}
		cgiExe := firstExisting(
			filepath.Join(clean, "php-cgi.exe"),
			filepath.Join(clean, "php-cgi"),
			filepath.Join(clean, "php-fpm"),
			filepath.Join(filepath.Dir(clean), "sbin", "php-fpm"),
		)
		iniPath := filepath.Join(clean, "php.ini")
		if _, err := os.Stat(iniPath); err != nil {
			if _, err2 := os.Stat(filepath.Join(clean, "php.ini-development")); err2 == nil {
				iniPath = filepath.Join(clean, "php.ini-development")
			} else {
				iniPath = ""
			}
		}
		ver := detectVersionLabel(clean)
		out = append(out, PHPVersion{
			Version: ver,
			Dir:     clean,
			PHPExe:  phpExe,
			CGIExe:  cgiExe,
			IniPath: iniPath,
			Source:  c.source,
		})
	}

	sort.Slice(out, func(i, j int) bool {
		return compareVersionsDesc(out[i].Version, out[j].Version)
	})
	for i := range out {
		out[i].Port = 9000 + i
	}

	scanCacheMu.Lock()
	if len(scanCache) > 32 {
		for k, v := range scanCache {
			if now.After(v.expiresAt) {
				delete(scanCache, k)
			}
		}
	}
	scanCache[cacheKey] = scanCacheEntry{
		versions:  append([]PHPVersion(nil), out...),
		expiresAt: now.Add(scanVersionsCacheTTL),
	}
	scanCacheMu.Unlock()
	return out
}

// ResolvePort returns the FastCGI port matching a site override or active global PHP version.
func ResolvePort(versions []PHPVersion, activeVer, siteVer string, fallback int) int {
	if fallback <= 0 {
		fallback = 9000
	}
	target := strings.TrimSpace(siteVer)
	if target == "" {
		target = strings.TrimSpace(activeVer)
	}
	if target == "" {
		if len(versions) > 0 && versions[0].Port > 0 {
			return versions[0].Port
		}
		return fallback
	}
	for _, v := range versions {
		if v.Version == target || strings.HasPrefix(v.Version, target) {
			if v.Port > 0 {
				return v.Port
			}
		}
	}
	return fallback
}

// NormalizeExtensionName maps php_gd.dll / php_pdo_mysql / gd.so / xdebug -> lowercase base name.
func NormalizeExtensionName(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = filepath.Base(strings.ReplaceAll(s, `\`, `/`))
	s = strings.TrimPrefix(s, "php_")
	s = strings.TrimSuffix(s, ".dll")
	s = strings.TrimSuffix(s, ".so")
	return s
}

// ParsePHPIni extracts toggle states for common extensions and directive values.
func ParsePHPIni(content string, iniPath string) PHPIniSettings {
	extState := make(map[string]PHPExtension, len(ManagedExtensions))
	for _, name := range ManagedExtensions {
		kind := "extension"
		if name == "xdebug" {
			kind = "zend_extension"
		}
		extState[name] = PHPExtension{Name: name, Enabled: false, LineKind: kind, Present: false}
	}
	wantedDirs := make(map[string]struct{}, len(ManagedDirectives))
	directives := make(map[string]string, len(ManagedDirectives))
	for _, d := range ManagedDirectives {
		wantedDirs[strings.ToLower(d)] = struct{}{}
	}

	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	for _, line := range lines {
		if m := extLineRe.FindStringSubmatch(line); m != nil {
			commented := m[2] == ";"
			kind := strings.ToLower(m[3])
			norm := NormalizeExtensionName(m[4])
			if _, tracked := extState[norm]; tracked {
				prev := extState[norm]
				extState[norm] = PHPExtension{
					Name:     norm,
					Enabled:  prev.Enabled || !commented,
					LineKind: kind,
					Present:  true,
				}
			}
			continue
		}
		if m := dirLineRe.FindStringSubmatch(line); m != nil {
			if m[2] == ";" {
				continue
			}
			key := strings.ToLower(m[3])
			if _, ok := wantedDirs[key]; ok {
				val := strings.TrimSpace(m[4])
				if idx := strings.Index(val, ";"); idx >= 0 {
					val = strings.TrimSpace(val[:idx])
				}
				directives[key] = strings.Trim(val, `"`)
			}
		}
	}

	exts := make([]PHPExtension, 0, len(ManagedExtensions))
	for _, name := range ManagedExtensions {
		exts = append(exts, extState[name])
	}
	return PHPIniSettings{
		IniPath:    iniPath,
		Extensions: exts,
		Directives: directives,
	}
}

// ApplyPHPIniPatch toggles extensions and sets directive values safely, preserving unrelated lines.
func ApplyPHPIniPatch(content string, patch PHPIniPatch) (string, error) {
	normExts := make(map[string]bool, len(patch.Extensions))
	for k, want := range patch.Extensions {
		if strings.ContainsAny(k, "/\\\r\n\t ") || strings.Contains(k, "..") {
			return "", fmt.Errorf("unsupported extension %q", k)
		}
		norm := NormalizeExtensionName(k)
		if !extNameRe.MatchString(norm) || !isAllowedExtension(norm) {
			return "", fmt.Errorf("unsupported extension %q", k)
		}
		normExts[norm] = want
	}
	for k, v := range patch.Directives {
		if !isAllowedDirective(k) {
			return "", fmt.Errorf("unsupported directive %q", k)
		}
		clean := strings.TrimSpace(v)
		if clean == "" {
			continue
		}
		if !safeValRe.MatchString(clean) {
			return "", fmt.Errorf("invalid value for %s", k)
		}
	}

	eol := "\n"
	if strings.Contains(content, "\r\n") {
		eol = "\r\n"
	}
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	extHandled := make(map[string]bool)
	dirHandled := make(map[string]bool)
	activeDirs := make(map[string]bool)
	for _, line := range lines {
		if m := dirLineRe.FindStringSubmatch(line); m != nil && m[2] == "" {
			activeDirs[strings.ToLower(m[3])] = true
		}
	}

	for i, line := range lines {
		if m := extLineRe.FindStringSubmatch(line); m != nil {
			norm := NormalizeExtensionName(m[4])
			if want, ok := normExts[norm]; ok {
				extHandled[norm] = true
				prefix := ""
				if !want {
					prefix = ";"
				}
				lines[i] = fmt.Sprintf("%s%s%s=%s", m[1], prefix, m[3], m[4])
			}
			continue
		}
		if m := dirLineRe.FindStringSubmatch(line); m != nil {
			key := strings.ToLower(m[3])
			if newVal, ok := patch.Directives[key]; ok {
				clean := strings.TrimSpace(newVal)
				if clean == "" {
					continue
				}
				if m[2] == "" || (!activeDirs[key] && !dirHandled[key]) {
					dirHandled[key] = true
					lines[i] = fmt.Sprintf("%s%s = %s", m[1], key, clean)
				}
			}
		}
	}

	var additions []string
	var extKeys []string
	for k, want := range normExts {
		if want && !extHandled[k] {
			extKeys = append(extKeys, k)
		}
	}
	sort.Strings(extKeys)
	for _, k := range extKeys {
		kind := "extension"
		if k == "xdebug" {
			kind = "zend_extension"
		}
		additions = append(additions, fmt.Sprintf("%s=%s", kind, k))
	}

	var dirKeys []string
	for k, v := range patch.Directives {
		if strings.TrimSpace(v) != "" && !dirHandled[strings.ToLower(k)] {
			dirKeys = append(dirKeys, strings.ToLower(k))
		}
	}
	sort.Strings(dirKeys)
	for _, k := range dirKeys {
		additions = append(additions, fmt.Sprintf("%s = %s", k, strings.TrimSpace(patch.Directives[k])))
	}

	if len(additions) > 0 {
		lines = append(lines, "", "; Added by dev0")
		lines = append(lines, additions...)
	}
	return strings.Join(lines, eol), nil
}

// ValidateIniPath verifies that iniPath canonically matches a discovered PHP version's IniPath.
func ValidateIniPath(iniPath string, versions []PHPVersion) error {
	clean := strings.TrimSpace(iniPath)
	if clean == "" {
		return errors.New("php.ini path is required")
	}
	target, err := canonicalPath(clean)
	if err != nil {
		return fmt.Errorf("resolve php.ini path: %w", err)
	}
	for _, v := range versions {
		if strings.TrimSpace(v.IniPath) == "" {
			continue
		}
		cand, err := canonicalPath(v.IniPath)
		if err != nil {
			continue
		}
		if runtime.GOOS == "windows" {
			if strings.EqualFold(target, cand) {
				return nil
			}
		} else if target == cand {
			return nil
		}
	}
	return fmt.Errorf("php.ini path %q does not match any discovered PHP version", iniPath)
}

func canonicalPath(path string) (string, error) {
	abs, err := filepath.Abs(filepath.Clean(path))
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", err
	}
	return filepath.Clean(resolved), nil
}

// ReadPHPIni reads and parses iniPath.
func ReadPHPIni(iniPath string) (PHPIniSettings, error) {
	data, err := fsutil.ReadFileCapped(iniPath, maxPHPIniBytes)
	if err != nil {
		return PHPIniSettings{}, err
	}
	return ParsePHPIni(string(data), iniPath), nil
}

// WritePHPIni backs up iniPath, applies patch, and writes atomically.
func WritePHPIni(iniPath string, patch PHPIniPatch) (string, error) {
	data, err := fsutil.ReadFileCapped(iniPath, maxPHPIniBytes)
	if err != nil {
		return "", err
	}
	updated, err := ApplyPHPIniPatch(string(data), patch)
	if err != nil {
		return "", err
	}
	target := iniPath
	if strings.EqualFold(filepath.Base(iniPath), "php.ini-development") {
		target = filepath.Join(filepath.Dir(iniPath), "php.ini")
	}
	targetDir := filepath.Dir(target)
	backup := ""
	backupCreated := false
	if target == iniPath {
		backup = fsutil.UniqueBackupPath(target)
		if err := fsutil.WriteAtomicTemp(targetDir, "php.ini.bak.tmp-*", backup, data, 0o644); err != nil {
			return "", fmt.Errorf("backup php.ini: %w", err)
		}
		backupCreated = true
	}
	if err := fsutil.WriteAtomicTemp(targetDir, "php.ini.tmp-*", target, []byte(updated), 0o644); err != nil {
		if backupCreated {
			_ = os.Remove(backup)
		}
		return "", fmt.Errorf("commit php.ini: %w", err)
	}
	if backupCreated {
		fsutil.PruneBackups(targetDir, filepath.Base(target)+".bak-", maxPHPIniBackups)
	}
	return backup, nil
}

func isAllowedExtension(name string) bool {
	for _, ext := range ManagedExtensions {
		if ext == name {
			return true
		}
	}
	return false
}

func isAllowedDirective(key string) bool {
	lower := strings.ToLower(strings.TrimSpace(key))
	for _, d := range ManagedDirectives {
		if strings.ToLower(d) == lower {
			return true
		}
	}
	return false
}

func detectVersionLabel(dir string) string {
	base := filepath.Base(dir)
	if m := verFromStr.FindString(base); m != "" {
		return m
	}
	if strings.EqualFold(base, "bin") || strings.EqualFold(base, "sbin") {
		if m := verFromStr.FindString(filepath.Base(filepath.Dir(dir))); m != "" {
			return m
		}
	}
	return "auto"
}

func homebrewOptRoots() []string {
	roots := []string{
		"/opt/homebrew/opt",
		"/usr/local/opt",
		"/home/linuxbrew/.linuxbrew/opt",
	}
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		roots = append(roots, filepath.Join(home, ".linuxbrew", "opt"))
	}
	return roots
}

func compareVersionsDesc(a, b string) bool {
	pa := parseSemverParts(a)
	pb := parseSemverParts(b)
	for i := 0; i < 3; i++ {
		if pa[i] != pb[i] {
			return pa[i] > pb[i]
		}
	}
	return a > b
}

func parseSemverParts(v string) [3]int {
	var parts [3]int
	for i, s := range strings.Split(v, ".") {
		if i >= 3 {
			break
		}
		n, err := strconv.Atoi(s)
		if err == nil {
			// #nosec G602 -- Guarded by i >= 3 break above (parts is [3]int).
			parts[i] = n
		}
	}
	return parts
}

func firstExisting(paths ...string) string {
	for _, p := range paths {
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p
		}
	}
	return ""
}
