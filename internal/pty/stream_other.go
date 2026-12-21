//go:build !windows

package pty

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

const (
	maxPipeSessions = 16
	pipeGraceWait   = 250 * time.Millisecond
)

var (
	posixShellOnce   sync.Once
	cachedPosixShell []ShellOption
)

func resolvePowerShellPath() string {
	if st, err := os.Stat("/bin/sh"); err == nil && !st.IsDir() {
		return "/bin/sh"
	}
	return "sh"
}

// ShellOption describes a selectable local shell executable.
type ShellOption struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Path  string `json:"path"`
}

func initPOSIXShellCache() {
	posixShellOnce.Do(func() {
		var out []ShellOption
		seenPath := make(map[string]struct{})
		seenID := make(map[string]struct{})

		addShell := func(id, label, p string) {
			p = strings.TrimSpace(p)
			if p == "" {
				return
			}
			clean := filepath.Clean(p)
			if _, dup := seenPath[clean]; dup {
				return
			}
			st, err := os.Stat(clean)
			if err != nil || st.IsDir() {
				return
			}
			if _, dupID := seenID[id]; dupID {
				id = id + "-" + filepath.Base(clean)
			}
			seenPath[clean] = struct{}{}
			seenID[id] = struct{}{}
			out = append(out, ShellOption{ID: id, Label: label, Path: clean})
		}

		if envShell := strings.TrimSpace(os.Getenv("SHELL")); envShell != "" && filepath.IsAbs(envShell) {
			base := strings.ToLower(filepath.Base(envShell))
			label := posixShellLabel(base)
			addShell(base, label, envShell)
		}
		addShell("zsh", "Zsh", "/bin/zsh")
		addShell("bash", "Bash", "/bin/bash")
		addShell("sh", "POSIX sh", "/bin/sh")

		if len(out) == 0 {
			out = []ShellOption{{ID: "sh", Label: "POSIX sh", Path: "sh"}}
		}
		cachedPosixShell = out
	})
}

func posixShellLabel(base string) string {
	switch base {
	case "zsh":
		return "Zsh"
	case "bash":
		return "Bash"
	case "sh":
		return "POSIX sh"
	case "fish":
		return "Fish"
	default:
		return base
	}
}

func resolvePOSIXShell(shellID string) string {
	initPOSIXShellCache()
	target := strings.ToLower(strings.TrimSpace(shellID))
	if target != "" {
		for _, opt := range cachedPosixShell {
			if strings.EqualFold(opt.ID, target) || strings.EqualFold(filepath.Base(opt.Path), target) {
				return opt.Path
			}
		}
	}
	return cachedPosixShell[0].Path
}

// AvailableShells returns installed POSIX shell options for interactive sessions.
func AvailableShells() []ShellOption {
	initPOSIXShellCache()
	return slices.Clone(cachedPosixShell)
}

type pipeSession struct {
	cmd      *exec.Cmd
	stdin    io.WriteCloser
	pgid     int
	cmdDone  chan struct{}
	waitDone chan struct{}
	opMu     sync.Mutex
	closed   bool
	closing  atomic.Bool
}

func (ps *pipeSession) signalGroup(sig syscall.Signal) {
	if ps.pgid > 0 {
		_ = syscall.Kill(-ps.pgid, sig)
		return
	}
	if ps.cmd != nil && ps.cmd.Process != nil {
		_ = ps.cmd.Process.Signal(sig)
	}
}

func (ps *pipeSession) closeExternal() {
	ps.closing.Store(true)
	ps.opMu.Lock()
	ps.closed = true
	if ps.stdin != nil {
		_ = ps.stdin.Close()
	}
	ps.opMu.Unlock()

	ps.signalGroup(syscall.SIGTERM)
	select {
	case <-ps.cmdDone:
	case <-time.After(pipeGraceWait):
		ps.signalGroup(syscall.SIGKILL)
		<-ps.cmdDone
	}
	// Ensure any lingering grandchildren holding stdout/stderr open are also terminated so readDone completes.
	select {
	case <-ps.waitDone:
	case <-time.After(pipeGraceWait):
		ps.signalGroup(syscall.SIGKILL)
		<-ps.waitDone
	}
}

func (ps *pipeSession) write(p []byte) (int, error) {
	if ps.closing.Load() {
		return 0, fmt.Errorf("terminal session closed")
	}
	ps.opMu.Lock()
	defer ps.opMu.Unlock()
	if ps.closed || ps.stdin == nil {
		return 0, fmt.Errorf("terminal session closed")
	}
	return ps.stdin.Write(p)
}

// StreamManager owns live pipe-backed POSIX shell sessions (pure Go stdlib beta;
// full openpty/TIOCSWINSZ PTY support is planned for v2.1).
type StreamManager struct {
	mu       sync.Mutex
	sessions map[string]*pipeSession
}

// NewStreamManager constructs a pipe-backed POSIX shell session manager.
func NewStreamManager() *StreamManager {
	return &StreamManager{sessions: make(map[string]*pipeSession)}
}

// Start opens the default POSIX shell rooted at workDir and streams output via onData.
func (s *StreamManager) Start(id, workDir string, env []string, cols, rows int, onData func(string), onExit func(uint32, error)) error {
	return s.StartWithShell(id, workDir, "", env, cols, rows, onData, onExit)
}

// StartBytes opens the default POSIX shell and delivers transient read slices to onData.
func (s *StreamManager) StartBytes(id, workDir string, env []string, cols, rows int, onData func([]byte), onExit func(uint32, error)) error {
	return s.StartWithShellBytes(id, workDir, "", env, cols, rows, onData, onExit)
}

// StartWithShell opens a pipe-backed session for the selected POSIX shellID.
func (s *StreamManager) StartWithShell(id, workDir, shellID string, env []string, cols, rows int, onData func(string), onExit func(uint32, error)) error {
	var onBytes func([]byte)
	if onData != nil {
		onBytes = func(b []byte) { onData(string(b)) }
	}
	return s.StartWithShellBytes(id, workDir, shellID, env, cols, rows, onBytes, onExit)
}

// StartWithShellBytes opens a pipe-backed session for shellID and streams combined stdout/stderr slices to onData.
// The slice passed to onData is reused after onData returns.
func (s *StreamManager) StartWithShellBytes(id, workDir, shellID string, env []string, _, _ int, onData func([]byte), onExit func(uint32, error)) error {
	dir := ""
	if strings.TrimSpace(workDir) == "" {
		dir, _ = os.Getwd()
	} else {
		var err error
		dir, err = validateWorkDir(workDir)
		if err != nil {
			return err
		}
	}

	s.mu.Lock()
	_, replacing := s.sessions[id]
	if !replacing && len(s.sessions) >= maxPipeSessions {
		s.mu.Unlock()
		return fmt.Errorf("maximum active terminal sessions (%d) reached", maxPipeSessions)
	}
	s.mu.Unlock()

	if len(env) == 0 {
		env = os.Environ()
	}

	shellExe := resolvePOSIXShell(shellID)
	cmd := exec.Command(shellExe)
	cmd.Dir = dir
	cmd.Env = env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return fmt.Errorf("create stdin pipe: %w", err)
	}
	pr, pw, err := os.Pipe()
	if err != nil {
		_ = stdin.Close()
		return fmt.Errorf("create output pipe: %w", err)
	}
	cmd.Stdout = pw
	cmd.Stderr = pw

	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = pr.Close()
		_ = pw.Close()
		return err
	}
	// Close write end in parent so reader receives EOF when the child (and its descendants) exit.
	_ = pw.Close()

	pgid := 0
	if cmd.Process != nil {
		if g, err := syscall.Getpgid(cmd.Process.Pid); err == nil && g > 0 && g != syscall.Getpgrp() {
			pgid = g
		}
	}

	sess := &pipeSession{
		cmd:      cmd,
		stdin:    stdin,
		pgid:     pgid,
		cmdDone:  make(chan struct{}),
		waitDone: make(chan struct{}),
	}

	s.mu.Lock()
	old := s.sessions[id]
	s.sessions[id] = sess
	s.mu.Unlock()
	if old != nil {
		old.closeExternal()
	}

	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		defer func() { _ = pr.Close() }()
		buf := make([]byte, 4096)
		for {
			n, rerr := pr.Read(buf)
			if n > 0 && onData != nil {
				onData(buf[:n])
			}
			if rerr != nil {
				break
			}
		}
	}()

	go func() {
		werr := cmd.Wait()
		close(sess.cmdDone)
		// Close stdin once the process exits, then drain remaining buffered pipe output before onExit.
		sess.opMu.Lock()
		sess.closed = true
		if sess.stdin != nil {
			_ = sess.stdin.Close()
		}
		sess.opMu.Unlock()

		<-readDone

		var code uint32
		if werr != nil {
			if cmd.ProcessState != nil && cmd.ProcessState.ExitCode() >= 0 {
				code = uint32(cmd.ProcessState.ExitCode())
			} else {
				code = 1
			}
		}

		s.mu.Lock()
		if s.sessions[id] == sess {
			delete(s.sessions, id)
		}
		s.mu.Unlock()
		close(sess.waitDone)
		if onExit != nil {
			onExit(code, werr)
		}
	}()

	return nil
}

// Write forwards raw terminal input bytes to the active shell session's stdin pipe.
func (s *StreamManager) Write(id, data string) error {
	s.mu.Lock()
	sess := s.sessions[id]
	s.mu.Unlock()
	if sess == nil {
		return fmt.Errorf("terminal session %q not active", id)
	}
	_, err := sess.write([]byte(data))
	return err
}

// Resize is a no-op for the pipe-backed POSIX beta backend (no controlling PTY yet).
func (s *StreamManager) Resize(_ string, _, _ int) error { return nil }

// Close shuts down one shell session.
func (s *StreamManager) Close(id string) {
	s.mu.Lock()
	sess := s.sessions[id]
	delete(s.sessions, id)
	s.mu.Unlock()
	if sess != nil {
		sess.closeExternal()
	}
}

// CloseAll terminates every active shell session concurrently on shutdown.
func (s *StreamManager) CloseAll() {
	s.mu.Lock()
	list := make([]*pipeSession, 0, len(s.sessions))
	for k, v := range s.sessions {
		list = append(list, v)
		delete(s.sessions, k)
	}
	s.mu.Unlock()
	var wg sync.WaitGroup
	for _, sess := range list {
		wg.Add(1)
		go func(ps *pipeSession) {
			defer wg.Done()
			ps.closeExternal()
		}(sess)
	}
	wg.Wait()
}
