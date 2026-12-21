//go:build !windows

package vhosts

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/winproc"
)

const (
	trustCATimeout        = 60 * time.Second
	elevatedHelperTimeout = 60 * time.Second
)

func defaultWindowsHostsPath() string {
	return "/etc/hosts"
}

func posixShellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func escapeAppleScriptString(s string) string {
	r := strings.ReplaceAll(s, `\`, `\\`)
	return strings.ReplaceAll(r, `"`, `\"`)
}

// RunElevatedHelper invokes the current dev0 binary with the single-purpose --sync-hosts flag
// using osascript administrator privileges on macOS or pkexec on Linux.
func RunElevatedHelper(flag, arg string) error {
	trimmedFlag := strings.TrimSpace(flag)
	switch trimmedFlag {
	case "--sync-hosts":
	default:
		return fmt.Errorf("unsupported elevated helper flag %q", flag)
	}
	if strings.TrimSpace(arg) == "" {
		return fmt.Errorf("elevated helper flag %s requires an argument", trimmedFlag)
	}

	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("locate executable: %w", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), elevatedHelperTimeout)
	defer cancel()

	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		shellCmd := posixShellQuote(exe) + " " + trimmedFlag + " " + posixShellQuote(arg)
		script := `do shell script "` + escapeAppleScriptString(shellCmd) + `" with administrator privileges`
		cmd = exec.CommandContext(ctx, "osascript", "-e", script)
	case "linux":
		pkexecPath, err := exec.LookPath("pkexec")
		if err != nil {
			return fmt.Errorf("pkexec not found; install policykit or sync /etc/hosts manually with sudo: %w", err)
		}
		cmd = exec.CommandContext(ctx, pkexecPath, exe, trimmedFlag, arg)
	default:
		return fmt.Errorf("elevated helper is not supported on %s", runtime.GOOS)
	}

	cmd.WaitDelay = cmdWaitDelay
	out := winproc.NewCappedBuffer(maxCertutilOutBytes)
	cmd.Stdout = out
	cmd.Stderr = out
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(formatCmdOutput(out.Bytes(), out.Truncated(), "[output truncated]"))
		if msg != "" {
			return fmt.Errorf("elevated helper %s failed: %s (%w)", trimmedFlag, msg, err)
		}
		return fmt.Errorf("elevated helper %s failed: %w", trimmedFlag, err)
	}
	return nil
}

// TrustLocalCA installs the generated Root CA into the macOS login keychain or Linux NSS DB.
func TrustLocalCA(caCertPath string) error {
	cleanPath := strings.TrimSpace(caCertPath)
	if cleanPath == "" {
		return fmt.Errorf("CA certificate path is required")
	}
	cleanPath = filepath.Clean(cleanPath)
	if info, err := os.Stat(cleanPath); err != nil || info.IsDir() {
		return fmt.Errorf("CA certificate file not accessible: %s", caCertPath)
	}

	ctx, cancel := context.WithTimeout(context.Background(), trustCATimeout)
	defer cancel()

	switch runtime.GOOS {
	case "darwin":
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return fmt.Errorf("resolve user home directory for macOS keychain: %w", err)
		}
		keychain := filepath.Join(home, "Library", "Keychains", "login.keychain-db")
		cmd := exec.CommandContext(ctx, "security", "add-trusted-cert", "-d", "-r", "trustRoot", "-k", keychain, cleanPath)
		cmd.WaitDelay = cmdWaitDelay
		out := winproc.NewCappedBuffer(maxCertutilOutBytes)
		cmd.Stdout = out
		cmd.Stderr = out
		if err := cmd.Run(); err != nil {
			msg := strings.TrimSpace(formatCmdOutput(out.Bytes(), out.Truncated(), "[output truncated]"))
			return fmt.Errorf("security add-trusted-cert failed: %s (%w)", msg, err)
		}
		return nil

	case "linux":
		home, _ := os.UserHomeDir()
		nssDB := filepath.Join(home, ".pki", "nssdb")
		if home != "" {
			if certutilPath, err := exec.LookPath("certutil"); err == nil {
				if st, err := os.Stat(nssDB); err == nil && st.IsDir() {
					cmd := exec.CommandContext(ctx, certutilPath, "-d", "sql:"+nssDB, "-A", "-t", "C,,", "-n", "dev0 Local Development CA", "-i", cleanPath)
					cmd.WaitDelay = cmdWaitDelay
					out := winproc.NewCappedBuffer(maxCertutilOutBytes)
					cmd.Stdout = out
					cmd.Stderr = out
					if err := cmd.Run(); err == nil {
						return nil
					}
					msg := strings.TrimSpace(formatCmdOutput(out.Bytes(), out.Truncated(), "[output truncated]"))
					return fmt.Errorf("certutil NSS trust failed: %s", msg)
				}
			}
		}
		return fmt.Errorf(
			"automatic CA trust on Linux requires either NSS certutil with ~/.pki/nssdb or system trust update: "+
				"sudo cp %s /usr/local/share/ca-certificates/dev0-ca.crt && sudo update-ca-certificates",
			posixShellQuote(cleanPath),
		)

	default:
		return fmt.Errorf("certificate trust store helper is not supported on %s", runtime.GOOS)
	}
}
