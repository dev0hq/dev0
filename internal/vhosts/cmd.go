package vhosts

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/winproc"
)

const (
	maxNginxOutBytes    = 256 << 10 // 256 KiB
	maxCertutilOutBytes = 256 << 10 // 256 KiB
	cmdWaitDelay        = 2 * time.Second
)

func runCmd(ctx context.Context, timeout time.Duration, env []string, dir string, maxBytes int, name string, args ...string) ([]byte, bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	if maxBytes <= 0 {
		maxBytes = maxNginxOutBytes
	}
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = cmdWaitDelay
	winproc.ConfigureHiddenWindow(cmd)
	if dir != "" {
		cmd.Dir = dir
	}
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	out := winproc.NewCappedBuffer(maxBytes)
	cmd.Stdout = out
	cmd.Stderr = out
	err := cmd.Run()
	return out.Bytes(), out.Truncated(), err
}

func formatCmdOutput(out []byte, truncated bool, notice string) string {
	s := string(out)
	if truncated {
		if notice == "" {
			notice = "[output truncated]"
		}
		if s != "" && !strings.HasSuffix(s, "\n") {
			s += "\n"
		}
		s += notice
	}
	return s
}
