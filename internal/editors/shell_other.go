//go:build !windows

package editors

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// OpenStackShell launches a visible terminal window rooted at folderPath with extraPathDirs prepended to PATH.
func OpenStackShell(folderPath string, extraPathDirs []string, extraEnv map[string]string) error {
	raw := strings.TrimSpace(folderPath)
	if raw == "" {
		return fmt.Errorf("folder path cannot be empty")
	}
	if strings.HasPrefix(raw, `\\`) || strings.HasPrefix(raw, "//") {
		return fmt.Errorf("UNC folder paths are not allowed: %s", folderPath)
	}
	clean := filepath.Clean(raw)
	if strings.HasPrefix(clean, `\\`) || strings.HasPrefix(clean, "//") {
		return fmt.Errorf("UNC folder paths are not allowed: %s", folderPath)
	}
	if info, err := os.Stat(clean); err != nil || !info.IsDir() {
		return fmt.Errorf("folder not accessible: %s", folderPath)
	}

	env := MergePathEnv(os.Environ(), extraPathDirs)
	for k, v := range extraEnv {
		if k != "" {
			env = append(env, k+"="+v)
		}
	}

	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.CommandContext(context.Background(), "open", "-a", "Terminal", clean)
	case "linux":
		candidates := []struct {
			bin  string
			args []string
		}{
			{bin: "x-terminal-emulator"},
			{bin: "gnome-terminal", args: []string{"--working-directory=" + clean}},
			{bin: "konsole", args: []string{"--workdir", clean}},
			{bin: "xterm"},
		}
		for _, c := range candidates {
			if p, err := exec.LookPath(c.bin); err == nil {
				cmd = exec.CommandContext(context.Background(), p, c.args...)
				break
			}
		}
		if cmd == nil {
			return fmt.Errorf("no supported terminal emulator found (tried x-terminal-emulator, gnome-terminal, konsole, xterm)")
		}
	default:
		return fmt.Errorf("stack shell launcher is not supported on %s", runtime.GOOS)
	}

	cmd.Dir = clean
	cmd.Env = env
	if err := cmd.Start(); err != nil {
		return err
	}
	_ = cmd.Process.Release()
	return nil
}
