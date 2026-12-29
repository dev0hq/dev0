package pty

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/dev0hq/dev0/internal/editors"
	"github.com/dev0hq/dev0/internal/store"
	"github.com/dev0hq/dev0/internal/winproc"
)

const (
	// MaxSessions is the shared maximum number of concurrent interactive PTY sessions
	// across StreamManager and daemon.PTYMux.
	MaxSessions = 32

	defaultExecTimeout    = 60 * time.Second
	execWaitDelay         = 3 * time.Second
	maxExecOutputBytes    = 256 * 1024
	maxHistoryOutputBytes = 16 * 1024
	maxHistoryEntries     = 50
	truncationNotice      = "\n...[output truncated]"
)

type limitedBuffer struct {
	mu        sync.Mutex
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	origLen := len(p)
	if b.buf.Len() >= b.limit {
		b.truncated = true
		return origLen, nil
	}
	remain := b.limit - b.buf.Len()
	if len(p) > remain {
		b.buf.Write(p[:remain])
		b.truncated = true
		return origLen, nil
	}
	b.buf.Write(p)
	return origLen, nil
}

func (b *limitedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.truncated {
		return b.buf.String() + truncationNotice
	}
	return b.buf.String()
}

func truncateOutput(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + truncationNotice
}

// ExecResult captures output from a bounded command run inside a local project directory.
type ExecResult struct {
	Command    string `json:"command"`
	WorkDir    string `json:"workDir"`
	Output     string `json:"output"`
	ExitCode   int    `json:"exitCode"`
	DurationMs int64  `json:"durationMs"`
}

// LocalShell executes interactive-style quick commands rooted in a chosen project directory
// without blocking the Wails UI thread. Full ConPTY streaming hooks can plug in over the same IDs.
type LocalShell struct {
	mu             sync.RWMutex
	history        []ExecResult
	runtimeBinDirs func() []string
	envResolver    func(workDir string) []string
	execTimeout    time.Duration
}

// NewLocalShell returns an initialized LocalShell runner.
func NewLocalShell() *LocalShell {
	return &LocalShell{}
}

// SetRuntimeBinDirs registers a callback supplying managed runtime binary directories for Runner PATH.
func (l *LocalShell) SetRuntimeBinDirs(fn func() []string) {
	l.mu.Lock()
	l.runtimeBinDirs = fn
	l.mu.Unlock()
}

// SetEnvResolver registers a callback returning the full environment slice for a command rooted in workDir.
func (l *LocalShell) SetEnvResolver(fn func(workDir string) []string) {
	l.mu.Lock()
	l.envResolver = fn
	l.mu.Unlock()
}

func (l *LocalShell) resolveEnv(workDir string) []string {
	l.mu.RLock()
	resolver := l.envResolver
	binFn := l.runtimeBinDirs
	l.mu.RUnlock()
	if resolver != nil {
		if env := resolver(workDir); len(env) > 0 {
			return env
		}
	}
	if binFn != nil {
		if dirs := binFn(); len(dirs) > 0 {
			return editors.MergePathEnv(os.Environ(), dirs)
		}
	}
	return nil
}

func (l *LocalShell) timeoutDuration() time.Duration {
	l.mu.RLock()
	d := l.execTimeout
	l.mu.RUnlock()
	if d > 0 {
		return d
	}
	return defaultExecTimeout
}

func validateWorkDir(workDir string) (string, error) {
	raw := strings.TrimSpace(workDir)
	if raw == "" {
		return ".", nil
	}
	if strings.HasPrefix(raw, `\\`) || strings.HasPrefix(raw, "//") {
		return "", fmt.Errorf("UNC or device workDir %q is not allowed", workDir)
	}
	dir := filepath.Clean(raw)
	if strings.HasPrefix(dir, `\\`) || strings.HasPrefix(dir, "//") {
		return "", fmt.Errorf("UNC or device workDir %q is not allowed", workDir)
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return "", fmt.Errorf("workDir %q is not an accessible directory", workDir)
	}
	return dir, nil
}

// Run executes a single command in workDir (defaults to current working directory) and records history.
func (l *LocalShell) Run(workDir, command string) (ExecResult, error) {
	cmdStr := strings.TrimSpace(command)
	if cmdStr == "" {
		return ExecResult{}, fmt.Errorf("command cannot be empty")
	}
	dir, err := validateWorkDir(workDir)
	if err != nil {
		return ExecResult{}, err
	}
	start := time.Now()
	timeout := l.timeoutDuration()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, resolvePowerShellPath(), "-NoProfile", "-Command", cmdStr)
	} else {
		cmd = exec.CommandContext(ctx, "sh", "-c", cmdStr)
	}
	winproc.ConfigureHiddenProcessGroup(cmd)
	if env := l.resolveEnv(dir); len(env) > 0 {
		cmd.Env = env
	}
	cmd.Dir = dir
	cmd.WaitDelay = execWaitDelay
	outBuf := &limitedBuffer{limit: maxExecOutputBytes}
	cmd.Stdout = outBuf
	cmd.Stderr = outBuf

	jobObj, _ := winproc.NewJobObject()
	err = cmd.Start()
	if err == nil {
		if jobObj != nil {
			_ = jobObj.Assign(cmd)
		}
		waitDone := make(chan struct{})
		go func() {
			select {
			case <-ctx.Done():
				if jobObj != nil {
					_ = jobObj.Close()
				} else if cmd.Process != nil {
					_ = cmd.Process.Kill()
				}
			case <-waitDone:
			}
		}()
		err = cmd.Wait()
		close(waitDone)
	}
	if jobObj != nil {
		_ = jobObj.Close()
	}

	exitCode := 0
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			exitCode = ee.ExitCode()
		} else {
			exitCode = -1
		}
	}
	output := outBuf.String()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		if exitCode == 0 {
			exitCode = -1
		}
		output += fmt.Sprintf("\n...[command timed out after %s]", timeout)
	}
	res := ExecResult{
		Command:    cmdStr,
		WorkDir:    dir,
		Output:     output,
		ExitCode:   exitCode,
		DurationMs: time.Since(start).Milliseconds(),
	}
	histRes := res
	histRes.Command = store.Redact(res.Command)
	histRes.Output = store.Redact(truncateOutput(res.Output, maxHistoryOutputBytes))
	l.mu.Lock()
	if len(l.history) >= maxHistoryEntries {
		copy(l.history[1:], l.history[:maxHistoryEntries-1])
		l.history[0] = histRes
	} else {
		l.history = append([]ExecResult{histRes}, l.history...)
	}
	l.mu.Unlock()
	return res, nil
}

// HistorySummaries returns recent command executions without stored output bodies.
func (l *LocalShell) HistorySummaries() []ExecResult {
	l.mu.RLock()
	defer l.mu.RUnlock()
	out := make([]ExecResult, len(l.history))
	for i, item := range l.history {
		item.Output = ""
		out[i] = item
	}
	return out
}
