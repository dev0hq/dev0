//go:build !windows

package pty

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	creackpty "github.com/creack/pty"
)

const (
	ptyGraceWait    = 250 * time.Millisecond
	defaultTermType = "xterm-256color"
	minPTYCols      = 20
	maxPTYCols      = 500
	minPTYRows      = 5
	maxPTYRows      = 200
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

func clampPTYDimensions(cols, rows int) (int, int) {
	if cols <= 0 {
		cols = 100
	} else if cols < minPTYCols {
		cols = minPTYCols
	} else if cols > maxPTYCols {
		cols = maxPTYCols
	}
	if rows <= 0 {
		rows = 28
	} else if rows < minPTYRows {
		rows = minPTYRows
	} else if rows > maxPTYRows {
		rows = maxPTYRows
	}
	return cols, rows
}

func ensureTermEnv(env []string) []string {
	var out []string
	if len(env) == 0 {
		out = os.Environ()
	} else {
		out = slices.Clone(env)
	}
	for i, kv := range out {
		if strings.HasPrefix(kv, "TERM=") {
			val := strings.TrimSpace(strings.TrimPrefix(kv, "TERM="))
			if val == "" || val == "dumb" {
				out[i] = "TERM=" + defaultTermType
			}
			return out
		}
	}
	return append(out, "TERM="+defaultTermType)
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
			st, err := os.Stat(clean) // #nosec G703 -- clean is normalized from $SHELL or hardcoded system shell paths to check existence.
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

// DefaultShellID returns the OS-native default shell identifier ($SHELL / bash / sh) on POSIX.
func DefaultShellID() string {
	initPOSIXShellCache()
	if envShell := strings.TrimSpace(os.Getenv("SHELL")); envShell != "" && filepath.IsAbs(envShell) {
		if st, err := os.Stat(filepath.Clean(envShell)); err == nil && !st.IsDir() { // #nosec G703 -- $SHELL is validated absolute and cleaned to match cached POSIX shells.
			base := strings.ToLower(filepath.Base(envShell))
			for _, opt := range cachedPosixShell {
				if strings.EqualFold(opt.Path, filepath.Clean(envShell)) || strings.EqualFold(opt.ID, base) {
					return opt.ID
				}
			}
		}
	}
	for _, preferred := range []string{"bash", "sh"} {
		for _, opt := range cachedPosixShell {
			if strings.EqualFold(opt.ID, preferred) {
				return opt.ID
			}
		}
	}
	if len(cachedPosixShell) > 0 {
		return cachedPosixShell[0].ID
	}
	return "sh"
}

// AvailableShells returns installed POSIX shell options for interactive sessions.
func AvailableShells() []ShellOption {
	initPOSIXShellCache()
	return slices.Clone(cachedPosixShell)
}

type ptySession struct {
	cmd       *exec.Cmd
	ptmx      *os.File
	pgid      int
	cmdDone   chan struct{}
	waitDone  chan struct{}
	closeOnce sync.Once
	opMu      sync.Mutex
	closed    bool
	closing   atomic.Bool
}

func (ps *ptySession) signalGroup(sig syscall.Signal) {
	if ps.pgid > 0 {
		_ = syscall.Kill(-ps.pgid, sig)
		return
	}
	if ps.cmd != nil && ps.cmd.Process != nil {
		_ = ps.cmd.Process.Signal(sig)
	}
}

func (ps *ptySession) closeMaster() {
	ps.closing.Store(true)
	ps.closeOnce.Do(func() {
		ps.opMu.Lock()
		ps.closed = true
		if ps.ptmx != nil {
			_ = ps.ptmx.Close()
		}
		ps.opMu.Unlock()
	})
}

func (ps *ptySession) closeExternal() {
	ps.closing.Store(true)
	ps.signalGroup(syscall.SIGTERM)
	select {
	case <-ps.cmdDone:
	case <-time.After(ptyGraceWait):
		ps.signalGroup(syscall.SIGKILL)
		<-ps.cmdDone
	}
	ps.closeMaster()
	// Ensure any lingering grandchildren holding the slave PTY open are terminated so waitDone completes.
	select {
	case <-ps.waitDone:
	case <-time.After(ptyGraceWait):
		ps.signalGroup(syscall.SIGKILL)
		<-ps.waitDone
	}
}

func (ps *ptySession) write(p []byte) (int, error) {
	if ps.closing.Load() {
		return 0, fmt.Errorf("terminal session closed")
	}
	ps.opMu.Lock()
	defer ps.opMu.Unlock()
	if ps.closed || ps.ptmx == nil {
		return 0, fmt.Errorf("terminal session closed")
	}
	return ps.ptmx.Write(p)
}

func (ps *ptySession) resize(cols, rows int) error {
	if ps.closing.Load() {
		return nil
	}
	ps.opMu.Lock()
	defer ps.opMu.Unlock()
	if ps.closed || ps.ptmx == nil {
		return nil
	}
	return creackpty.Setsize(ps.ptmx, &creackpty.Winsize{
		Cols: uint16(cols),
		Rows: uint16(rows),
	})
}

// StreamManager owns live POSIX controlling PTY sessions backed by github.com/creack/pty.
type StreamManager struct {
	mu       sync.Mutex
	sessions map[string]*ptySession
}

// NewStreamManager constructs a POSIX PTY session manager.
func NewStreamManager() *StreamManager {
	return &StreamManager{sessions: make(map[string]*ptySession)}
}

// Start opens the default POSIX shell in a PTY rooted at workDir and streams output via onData.
func (s *StreamManager) Start(id, workDir string, env []string, cols, rows int, onData func(string), onExit func(uint32, error)) error {
	return s.StartWithShell(id, workDir, "", env, cols, rows, onData, onExit)
}

// StartBytes opens the default POSIX shell in a PTY and delivers transient read slices to onData.
func (s *StreamManager) StartBytes(id, workDir string, env []string, cols, rows int, onData func([]byte), onExit func(uint32, error)) error {
	return s.StartWithShellBytes(id, workDir, "", env, cols, rows, onData, onExit)
}

// StartWithShell opens a PTY session for the selected POSIX shellID.
func (s *StreamManager) StartWithShell(id, workDir, shellID string, env []string, cols, rows int, onData func(string), onExit func(uint32, error)) error {
	var onBytes func([]byte)
	if onData != nil {
		onBytes = func(b []byte) { onData(string(b)) }
	}
	return s.StartWithShellBytes(id, workDir, shellID, env, cols, rows, onBytes, onExit)
}

// StartWithShellBytes opens a controlling PTY session for shellID and streams combined I/O slices to onData.
// The slice passed to onData is reused after onData returns.
func (s *StreamManager) StartWithShellBytes(id, workDir, shellID string, env []string, cols, rows int, onData func([]byte), onExit func(uint32, error)) error {
	cols, rows = clampPTYDimensions(cols, rows)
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
	if !replacing && len(s.sessions) >= MaxSessions {
		s.mu.Unlock()
		return fmt.Errorf("maximum active terminal sessions (%d) reached", MaxSessions)
	}
	s.mu.Unlock()

	shellExe := resolvePOSIXShell(shellID)
	// Background context: PTY session lifetime is managed explicitly by session close/kill.
	cmd := exec.CommandContext(context.Background(), shellExe)
	cmd.Dir = dir
	cmd.Env = ensureTermEnv(env)

	ws := &creackpty.Winsize{
		Cols: uint16(cols),
		Rows: uint16(rows),
	}
	ptmx, err := creackpty.StartWithSize(cmd, ws)
	if err != nil {
		return fmt.Errorf("start posix pty: %w", err)
	}

	pgid := 0
	if cmd.Process != nil {
		if g, gerr := syscall.Getpgid(cmd.Process.Pid); gerr == nil && g > 0 && g != syscall.Getpgrp() {
			pgid = g
		}
	}

	sess := &ptySession{
		cmd:      cmd,
		ptmx:     ptmx,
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
		buf := make([]byte, 4096)
		for {
			n, rerr := ptmx.Read(buf)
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
		// Drain remaining PTY output briefly; close master if detached descendants keep the slave open.
		select {
		case <-readDone:
		case <-time.After(ptyGraceWait):
			sess.closeMaster()
			<-readDone
		}
		sess.closeMaster()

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

// Write forwards raw terminal input bytes to the active PTY session.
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

// Resize updates PTY window dimensions via TIOCSWINSZ to match xterm.js FitAddon.
func (s *StreamManager) Resize(id string, cols, rows int) error {
	s.mu.Lock()
	sess := s.sessions[id]
	s.mu.Unlock()
	if sess == nil {
		return nil
	}
	if cols <= 0 {
		cols = 80
	}
	if rows <= 0 {
		rows = 24
	}
	cols, rows = clampPTYDimensions(cols, rows)
	return sess.resize(cols, rows)
}

// Close shuts down one PTY session.
func (s *StreamManager) Close(id string) {
	s.mu.Lock()
	sess := s.sessions[id]
	delete(s.sessions, id)
	s.mu.Unlock()
	if sess != nil {
		sess.closeExternal()
	}
}

// CloseAll terminates every active PTY session concurrently on shutdown.
func (s *StreamManager) CloseAll() {
	s.mu.Lock()
	list := make([]*ptySession, 0, len(s.sessions))
	for k, v := range s.sessions {
		list = append(list, v)
		delete(s.sessions, k)
	}
	s.mu.Unlock()
	var wg sync.WaitGroup
	for _, sess := range list {
		wg.Add(1)
		go func(ps *ptySession) {
			defer wg.Done()
			ps.closeExternal()
		}(sess)
	}
	wg.Wait()
}
