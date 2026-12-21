//go:build windows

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

	"github.com/UserExistsError/conpty"
	"golang.org/x/sys/windows"
)

const (
	maxConPTYSessions = 16
	minPTYCols        = 20
	maxPTYCols        = 500
	minPTYRows        = 5
	maxPTYRows        = 200
)

var (
	sysWinDirOnce sync.Once
	sysWinDir     string
	shellOnce     sync.Once
	cachedShells  []ShellOption
	cachedExec    map[string]shellExecSpec
)

type shellExecSpec struct {
	exe  string
	args string
}

func systemWindowsDirectory() string {
	sysWinDirOnce.Do(func() {
		winDir, err := windows.GetSystemWindowsDirectory()
		if err != nil || strings.TrimSpace(winDir) == "" {
			if env := strings.TrimSpace(os.Getenv("SystemRoot")); env != "" {
				winDir = env
			} else {
				winDir = `C:\Windows`
			}
		}
		sysWinDir = winDir
	})
	return sysWinDir
}

func resolvePowerShellPath() string {
	return filepath.Join(systemWindowsDirectory(), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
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

type ptySession struct {
	cpty      *conpty.ConPty
	cancel    context.CancelFunc
	waitDone  chan struct{}
	closeOnce sync.Once
	opMu      sync.RWMutex
	closed    bool
	closing   atomic.Bool
}

func (ps *ptySession) closeHandles() {
	ps.closing.Store(true)
	ps.closeOnce.Do(func() {
		ps.opMu.Lock()
		ps.closed = true
		_ = ps.cpty.Close()
		ps.opMu.Unlock()
	})
}

func (ps *ptySession) closeExternal() {
	ps.closing.Store(true)
	ps.cancel()
	<-ps.waitDone
	ps.closeHandles()
}

func (ps *ptySession) write(p []byte) (int, error) {
	if ps.closing.Load() {
		return 0, fmt.Errorf("terminal session closed")
	}
	ps.opMu.Lock()
	defer ps.opMu.Unlock()
	if ps.closed {
		return 0, fmt.Errorf("terminal session closed")
	}
	return ps.cpty.Write(p)
}

func (ps *ptySession) resize(cols, rows int) error {
	if ps.closing.Load() {
		return nil
	}
	ps.opMu.Lock()
	defer ps.opMu.Unlock()
	if ps.closed {
		return nil
	}
	return ps.cpty.Resize(cols, rows)
}

// StreamManager owns live Windows ConPTY sessions bridged to xterm.js via Wails events.
type StreamManager struct {
	mu       sync.Mutex
	sessions map[string]*ptySession
}

// NewStreamManager constructs a ConPTY session manager.
func NewStreamManager() *StreamManager {
	return &StreamManager{sessions: make(map[string]*ptySession)}
}

// ShellOption describes a selectable local shell executable for Windows ConPTY tabs.
type ShellOption struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Path  string `json:"path"`
}

func initShellCache() {
	shellOnce.Do(func() {
		psExe := resolvePowerShellPath()
		execMap := map[string]shellExecSpec{
			"powershell": {exe: psExe, args: "-NoLogo"},
		}
		out := []ShellOption{
			{ID: "powershell", Label: "PowerShell 5.1", Path: psExe},
		}
		home, _ := os.UserHomeDir()
		pwshCands := []string{
			`C:\Program Files\PowerShell\7\pwsh.exe`,
			`C:\Program Files (x86)\PowerShell\7\pwsh.exe`,
		}
		if home != "" {
			pwshCands = append(pwshCands, filepath.Join(home, "scoop", "apps", "pwsh", "current", "pwsh.exe"))
		}
		for _, cand := range pwshCands {
			if st, err := os.Stat(cand); err == nil && !st.IsDir() {
				out = append(out, ShellOption{ID: "pwsh", Label: "PowerShell 7", Path: cand})
				execMap["pwsh"] = shellExecSpec{exe: cand, args: "-NoLogo"}
				break
			}
		}
		cmdExe := filepath.Join(systemWindowsDirectory(), "System32", "cmd.exe")
		if st, err := os.Stat(cmdExe); err == nil && !st.IsDir() {
			out = append(out, ShellOption{ID: "cmd", Label: "Command Prompt", Path: cmdExe})
			execMap["cmd"] = shellExecSpec{exe: cmdExe, args: ""}
		}
		gitBashCands := []string{
			`C:\Program Files\Git\bin\bash.exe`,
			`C:\Program Files (x86)\Git\bin\bash.exe`,
		}
		if home != "" {
			gitBashCands = append(gitBashCands, filepath.Join(home, "scoop", "apps", "git", "current", "bin", "bash.exe"))
		}
		for _, cand := range gitBashCands {
			if st, err := os.Stat(cand); err == nil && !st.IsDir() {
				out = append(out, ShellOption{ID: "gitbash", Label: "Git Bash", Path: cand})
				execMap["gitbash"] = shellExecSpec{exe: cand, args: "--login -i"}
				break
			}
		}
		wslExe := filepath.Join(systemWindowsDirectory(), "System32", "wsl.exe")
		if st, err := os.Stat(wslExe); err == nil && !st.IsDir() {
			out = append(out, ShellOption{ID: "wsl", Label: "WSL", Path: wslExe})
			execMap["wsl"] = shellExecSpec{exe: wslExe, args: ""}
		}
		msysExe := `C:\msys64\usr\bin\bash.exe`
		if st, err := os.Stat(msysExe); err == nil && !st.IsDir() {
			out = append(out, ShellOption{ID: "msys2", Label: "MSYS2 Bash", Path: msysExe})
			execMap["msys2"] = shellExecSpec{exe: msysExe, args: "--login -i"}
		}
		if nuExe, err := exec.LookPath("nu.exe"); err == nil {
			out = append(out, ShellOption{ID: "nu", Label: "Nushell", Path: nuExe})
			execMap["nu"] = shellExecSpec{exe: nuExe, args: ""}
		}
		cachedShells = out
		cachedExec = execMap
	})
}

func resolveShellExecutable(shellID string) (string, string) {
	initShellCache()
	if spec, ok := cachedExec[strings.ToLower(strings.TrimSpace(shellID))]; ok {
		return spec.exe, spec.args
	}
	spec := cachedExec["powershell"]
	return spec.exe, spec.args
}

// DefaultShellID returns the OS-native default shell identifier on Windows.
func DefaultShellID() string {
	return "powershell"
}

// AvailableShells returns installed local shell options for interactive ConPTY sessions.
func AvailableShells() []ShellOption {
	initShellCache()
	return slices.Clone(cachedShells)
}

// Start opens a PowerShell ConPTY rooted at workDir with custom PATH/env and streams bytes via onData.
func (s *StreamManager) Start(id, workDir string, env []string, cols, rows int, onData func(string), onExit func(uint32, error)) error {
	return s.StartWithShell(id, workDir, "powershell", env, cols, rows, onData, onExit)
}

// StartBytes opens a PowerShell ConPTY and delivers transient read slices without an intermediate string copy.
// The slice passed to onData is reused after onData returns.
func (s *StreamManager) StartBytes(id, workDir string, env []string, cols, rows int, onData func([]byte), onExit func(uint32, error)) error {
	return s.StartWithShellBytes(id, workDir, "powershell", env, cols, rows, onData, onExit)
}

// StartWithShell opens a ConPTY for the selected shellID (powershell, pwsh, cmd, gitbash).
func (s *StreamManager) StartWithShell(id, workDir, shellID string, env []string, cols, rows int, onData func(string), onExit func(uint32, error)) error {
	var onBytes func([]byte)
	if onData != nil {
		onBytes = func(b []byte) { onData(string(b)) }
	}
	return s.StartWithShellBytes(id, workDir, shellID, env, cols, rows, onBytes, onExit)
}

// StartWithShellBytes opens a ConPTY for shellID and passes read buffer slices directly to onData.
// The slice passed to onData is only valid during the callback.
func (s *StreamManager) StartWithShellBytes(id, workDir, shellID string, env []string, cols, rows int, onData func([]byte), onExit func(uint32, error)) error {
	if !conpty.IsConPtyAvailable() {
		return conpty.ErrConPtyUnsupported
	}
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
	if !replacing && len(s.sessions) >= maxConPTYSessions {
		s.mu.Unlock()
		return fmt.Errorf("maximum active ConPTY sessions (%d) reached", maxConPTYSessions)
	}
	s.mu.Unlock()

	if len(env) == 0 {
		env = os.Environ()
	}
	shellExe, shellArgs := resolveShellExecutable(shellID)
	cmdLine := shellExe
	if strings.ContainsAny(shellExe, " \t") {
		cmdLine = `"` + shellExe + `"`
	}
	if shellArgs != "" {
		cmdLine += " " + shellArgs
	}

	cpty, err := conpty.Start(
		cmdLine,
		conpty.ConPtyDimensions(cols, rows),
		conpty.ConPtyWorkDir(dir),
		conpty.ConPtyEnv(env),
	)
	if err != nil {
		return err
	}

	waitCtx, cancel := context.WithCancel(context.Background())
	sess := &ptySession{
		cpty:     cpty,
		cancel:   cancel,
		waitDone: make(chan struct{}),
	}

	s.mu.Lock()
	old := s.sessions[id]
	s.sessions[id] = sess
	s.mu.Unlock()
	if old != nil {
		old.closeExternal()
	}

	go func() {
		buf := make([]byte, 4096)
		for {
			n, rerr := cpty.Read(buf)
			if n > 0 && onData != nil {
				onData(buf[:n])
			}
			if rerr != nil {
				break
			}
		}
	}()

	go func() {
		code, werr := cpty.Wait(waitCtx)
		s.mu.Lock()
		if s.sessions[id] == sess {
			delete(s.sessions, id)
		}
		s.mu.Unlock()
		sess.closeHandles()
		close(sess.waitDone)
		if onExit != nil {
			onExit(code, werr)
		}
	}()
	return nil
}

// Write forwards raw terminal input bytes into the active ConPTY.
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

// Resize updates ConPTY dimensions to match xterm.js FitAddon.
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

// Close shuts down one ConPTY session.
func (s *StreamManager) Close(id string) {
	s.mu.Lock()
	sess := s.sessions[id]
	delete(s.sessions, id)
	s.mu.Unlock()
	if sess != nil {
		sess.closeExternal()
	}
}

// CloseAll terminates every open ConPTY session on shutdown.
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
