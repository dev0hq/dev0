package app

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/ssh"
)

func isUNCOrDevicePath(p string) bool {
	return strings.HasPrefix(p, `\\`) || strings.HasPrefix(p, `//`)
}

func canonicalPath(p string) (string, error) {
	abs, err := filepath.Abs(strings.TrimSpace(p))
	if err != nil {
		return "", err
	}
	abs = filepath.Clean(abs)
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return filepath.Clean(resolved), nil
	}
	// Resolve the nearest existing ancestor so non-existent leaf paths still normalize
	// Windows 8.3 short names and parent symlinks consistently.
	var tail []string
	cur := abs
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return abs, nil
		}
		tail = append([]string{filepath.Base(cur)}, tail...)
		cur = parent
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			parts := append([]string{resolved}, tail...)
			return filepath.Clean(filepath.Join(parts...)), nil
		}
	}
}

func isPathWithin(base, target string) (bool, error) {
	baseC, err := canonicalPath(base)
	if err != nil {
		return false, err
	}
	targetC, err := canonicalPath(target)
	if err != nil {
		return false, err
	}
	if runtime.GOOS == "windows" {
		baseC = strings.ToLower(baseC)
		targetC = strings.ToLower(targetC)
	}
	rel, err := filepath.Rel(baseC, targetC)
	if err != nil {
		return false, err
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return false, nil
	}
	return true, nil
}

func rejectSymlink(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
		return fmt.Errorf("refusing to access symlink or reparse point %q", filepath.Base(path))
	}
	return nil
}

func validateExistingLocalDir(dir string) (string, error) {
	trimmed := strings.TrimSpace(dir)
	if trimmed == "" {
		return "", fmt.Errorf("directory path is empty")
	}
	if strings.ContainsAny(trimmed, "\x00\r\n") || isUNCOrDevicePath(trimmed) {
		return "", fmt.Errorf("invalid or network directory path %q", trimmed)
	}
	clean := filepath.Clean(trimmed)
	if err := rejectSymlink(clean); err != nil {
		return "", err
	}
	info, err := os.Stat(clean)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("path is not a directory")
	}
	return canonicalPath(clean)
}

func validateDirInRoots(dir string, roots []string) (string, error) {
	clean, err := validateExistingLocalDir(dir)
	if err != nil {
		return "", err
	}
	for _, root := range roots {
		if strings.TrimSpace(root) == "" {
			continue
		}
		if ok, err := isPathWithin(root, clean); err == nil && ok {
			return clean, nil
		}
	}
	return "", fmt.Errorf("directory %q is outside configured project roots", filepath.Base(clean))
}

func validateTailLogPath(path string, logsDir string, wwwRoots []string) (string, error) {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" || strings.ContainsAny(trimmed, "\x00\r\n") || isUNCOrDevicePath(trimmed) {
		return "", fmt.Errorf("invalid log file path")
	}
	clean := filepath.Clean(trimmed)
	if err := rejectSymlink(clean); err != nil {
		return "", err
	}
	info, err := os.Stat(clean)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("log target must be a regular file")
	}
	if ok, err := isPathWithin(logsDir, clean); err == nil && ok {
		return canonicalPath(clean)
	}
	for _, root := range wwwRoots {
		if strings.TrimSpace(root) == "" {
			continue
		}
		if ok, err := isPathWithin(root, clean); err == nil && ok {
			return canonicalPath(clean)
		}
	}
	return "", fmt.Errorf("log file is outside allowed logs/project directories")
}

func validateHTTPURL(raw string) (string, error) {
	if strings.ContainsAny(raw, "\x00\r\n") {
		return "", fmt.Errorf("invalid URL")
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", fmt.Errorf("invalid URL")
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("invalid URL: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("URL scheme %q is not allowed (use http or https)", u.Scheme)
	}
	if u.Host == "" || u.Hostname() == "" {
		return "", fmt.Errorf("URL host is required")
	}
	return u.String(), nil
}

func validateRegularFilePath(label, p string) (string, error) {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" || strings.ContainsAny(trimmed, "\x00\r\n") || isUNCOrDevicePath(trimmed) {
		return "", fmt.Errorf("invalid %s path", label)
	}
	clean := filepath.Clean(trimmed)
	if err := rejectSymlink(clean); err != nil {
		return "", err
	}
	info, err := os.Stat(clean)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%s must be a regular file", label)
	}
	return canonicalPath(clean)
}

func validateSafeDir(label, dir string) error {
	trimmed := strings.TrimSpace(dir)
	if trimmed == "" {
		return nil
	}
	if strings.ContainsAny(trimmed, "\x00\r\n") || isUNCOrDevicePath(trimmed) {
		return fmt.Errorf("%s cannot be a network or invalid path", label)
	}
	canon, err := canonicalPath(trimmed)
	if err != nil {
		return fmt.Errorf("invalid %s: %w", label, err)
	}
	if canon == filepath.Dir(canon) {
		return fmt.Errorf("%s cannot be a filesystem root", label)
	}
	if home, herr := os.UserHomeDir(); herr == nil {
		if homeCanon, cerr := canonicalPath(home); cerr == nil && strings.EqualFold(canon, homeCanon) {
			return fmt.Errorf("%s cannot be the user home directory", label)
		}
	}
	if runtime.GOOS == "windows" {
		lower := strings.ToLower(canon)
		for _, env := range []string{"SystemRoot", "ProgramFiles", "ProgramFiles(x86)"} {
			if rawBase := strings.TrimSpace(os.Getenv(env)); rawBase != "" {
				base := strings.ToLower(filepath.Clean(rawBase))
				if baseCanon, cerr := canonicalPath(rawBase); cerr == nil {
					base = strings.ToLower(baseCanon)
				}
				if lower == base || strings.HasPrefix(lower, base+string(filepath.Separator)) {
					return fmt.Errorf("%s cannot be inside %s", label, env)
				}
			}
		}
	}
	return nil
}

func validateSafeBackupDir(backupDir string, defaultDir string) error {
	_ = defaultDir
	return validateSafeDir("backup directory", backupDir)
}

type tofuPayload struct {
	ChallengeID string `json:"challengeId"`
	Host        string `json:"host"`
	KeyType     string `json:"keyType"`
	Fingerprint string `json:"fingerprint"`
	Authorized  string `json:"authorized"`
}

func encodeTOFUError(unk *ssh.ErrHostKeyUnknown) error {
	payload, err := json.Marshal(tofuPayload{
		ChallengeID: unk.ChallengeID,
		Host:        unk.Host,
		KeyType:     unk.KeyType,
		Fingerprint: unk.Fingerprint,
		Authorized:  unk.Authorized,
	})
	if err != nil {
		return unk
	}
	return fmt.Errorf("TOFU_REQUIRED_JSON:%s", string(payload))
}

func (a *App) allowedDirRoots(cfg config.Config) []string {
	roots := append([]string(nil), cfg.WWWRoots...)
	roots = append(roots,
		a.paths.BaseDir,
		a.paths.ServicesDir,
		a.paths.LogsDir,
		a.paths.BackupsDir,
		a.paths.RuntimesDir,
		a.paths.CertsDir,
	)
	if cfg.BackupDir != "" {
		roots = append(roots, cfg.BackupDir)
	}
	if cfg.RuntimeDir != "" {
		roots = append(roots, cfg.RuntimeDir)
	}
	return roots
}
