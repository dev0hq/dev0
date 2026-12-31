//go:build !windows

package doctor

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/winproc"
)

const (
	caCheckTimeout   = 5 * time.Second
	maxCACheckBytes  = 64 << 10
	maxCertReadBytes = 128 << 10
)

func systemCertutilExe() string {
	return "certutil"
}

func isRootCATrusted(commonName string) (bool, error) {
	cn := strings.TrimSpace(commonName)
	if cn == "" {
		return false, nil
	}

	switch runtime.GOOS {
	case "darwin":
		return isDarwinCATrusted(cn)
	case "linux":
		return isLinuxCATrusted(cn)
	default:
		return false, nil
	}
}

func isDarwinCATrusted(commonName string) (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), caCheckTimeout)
	defer cancel()
	out := winproc.NewCappedBuffer(maxCACheckBytes)
	cmd := exec.CommandContext(ctx, "security", "find-certificate", "-c", commonName, "-a")
	cmd.WaitDelay = certutilWaitDelay
	cmd.Stdout = out
	cmd.Stderr = out
	if err := cmd.Run(); err != nil {
		// Exit non-zero (e.g. errSecItemNotFound) simply means not installed.
		return false, nil
	}
	return strings.Contains(strings.ToLower(out.String()), strings.ToLower(commonName)), nil
}

func isLinuxCATrusted(commonName string) (bool, error) {
	anchorDirs := []string{
		"/usr/local/share/ca-certificates",
		"/etc/pki/ca-trust/source/anchors",
	}
	for _, dir := range anchorDirs {
		if found := dirContainsTrustedCACert(dir, commonName); found {
			return true, nil
		}
	}

	home, _ := os.UserHomeDir()
	if home == "" {
		return false, nil
	}
	nssDB := filepath.Join(home, ".pki", "nssdb")
	st, err := os.Stat(nssDB)
	if err != nil || !st.IsDir() {
		return false, nil
	}
	certutilPath, err := exec.LookPath("certutil")
	if err != nil {
		return false, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), caCheckTimeout)
	defer cancel()
	out := winproc.NewCappedBuffer(maxCACheckBytes)
	cmd := exec.CommandContext(ctx, certutilPath, "-d", "sql:"+nssDB, "-L")
	cmd.WaitDelay = certutilWaitDelay
	cmd.Stdout = out
	cmd.Stderr = out
	if err := cmd.Run(); err != nil {
		return false, nil
	}
	lowerCN := strings.ToLower(commonName)
	for _, line := range strings.Split(out.String(), "\n") {
		if strings.Contains(strings.ToLower(line), lowerCN) && strings.Contains(line, "C") {
			return true, nil
		}
	}
	return false, nil
}

func dirContainsTrustedCACert(dir, commonName string) bool {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return false
	}
	defer func() { _ = root.Close() }()
	found := false
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || found {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(path))
		if ext != ".crt" && ext != ".pem" {
			return nil
		}
		info, err := d.Info()
		if err != nil || info.Size() > maxCertReadBytes {
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return nil
		}
		raw, err := root.ReadFile(rel)
		if err != nil {
			return nil
		}
		rest := raw
		for {
			var block *pem.Block
			block, rest = pem.Decode(rest)
			if block == nil {
				break
			}
			if block.Type != "CERTIFICATE" {
				continue
			}
			cert, err := x509.ParseCertificate(block.Bytes)
			if err != nil {
				continue
			}
			if strings.EqualFold(cert.Subject.CommonName, commonName) {
				found = true
				return fs.SkipAll
			}
		}
		return nil
	})
	return found
}
