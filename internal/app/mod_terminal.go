package app

import (
	"os"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/editors"
	"github.com/dev0hq/dev0/internal/pty"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// ptyBatchEmitter coalesces high-frequency PTY output chunks (~16 ms window) to prevent Wails IPC floods.
type ptyBatchEmitter struct {
	mu     sync.Mutex
	buf    strings.Builder
	timer  *time.Timer
	closed bool
	emit   func(string)
}

func newPTYBatchEmitter(emit func(string)) *ptyBatchEmitter {
	return &ptyBatchEmitter{emit: emit}
}

func (b *ptyBatchEmitter) Push(chunk string) {
	if chunk == "" {
		return
	}
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	b.buf.WriteString(chunk)
	b.afterWriteLocked()
}

func (b *ptyBatchEmitter) PushBytes(chunk []byte) {
	if len(chunk) == 0 {
		return
	}
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	b.buf.Write(chunk)
	b.afterWriteLocked()
}

func (b *ptyBatchEmitter) afterWriteLocked() {
	if b.buf.Len() >= 32*1024 {
		data := b.buf.String()
		b.buf.Reset()
		if b.timer != nil {
			b.timer.Stop()
			b.timer = nil
		}
		b.mu.Unlock()
		b.emit(data)
		return
	}
	if b.timer == nil {
		b.timer = time.AfterFunc(16*time.Millisecond, b.Flush)
	}
	b.mu.Unlock()
}

func (b *ptyBatchEmitter) Flush() {
	b.mu.Lock()
	if b.timer != nil {
		b.timer.Stop()
		b.timer = nil
	}
	if b.buf.Len() == 0 {
		b.mu.Unlock()
		return
	}
	data := b.buf.String()
	b.buf.Reset()
	b.mu.Unlock()
	b.emit(data)
}

func (b *ptyBatchEmitter) Close() {
	b.mu.Lock()
	b.closed = true
	if b.timer != nil {
		b.timer.Stop()
		b.timer = nil
	}
	data := b.buf.String()
	b.buf.Reset()
	b.mu.Unlock()
	if data != "" {
		b.emit(data)
	}
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// TerminalModule owns local Windows ConPTY sessions and one-shot local command history.
type TerminalModule struct {
	mu     sync.RWMutex
	deps   Deps
	shell  *pty.LocalShell
	stream *pty.StreamManager
	api    *TerminalAPI
}

// NewTerminalModule constructs the local terminal module.
func NewTerminalModule() *TerminalModule {
	m := &TerminalModule{}
	m.api = &TerminalAPI{m: m}
	return m
}

func (m *TerminalModule) Manifest() ModuleManifest {
	return ModuleManifest{
		ID:             "terminal",
		Label:          "Terminal",
		Description:    "Local Windows ConPTY tabs rooted at any project directory",
		Icon:           "terminal",
		Order:          90,
		DefaultEnabled: true,
		KeepAlive:      true,
	}
}

func (m *TerminalModule) Init(deps Deps) error {
	m.mu.Lock()
	m.deps = deps
	m.shell = pty.NewLocalShell()
	if deps.RuntimeBinDirs != nil {
		m.shell.SetRuntimeBinDirs(deps.RuntimeBinDirs)
	}
	m.stream = pty.NewStreamManager()
	m.mu.Unlock()
	return nil
}

func (m *TerminalModule) Close() error {
	m.mu.Lock()
	stream := m.stream
	m.stream = nil
	m.shell = nil
	m.mu.Unlock()
	if stream != nil {
		stream.CloseAll()
	}
	return nil
}

func (m *TerminalModule) Service() application.Service { return application.NewService(m.api) }

func (m *TerminalModule) state() (*pty.LocalShell, *pty.StreamManager, Deps, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.shell == nil || m.stream == nil {
		return nil, nil, Deps{}, moduleDisabledError("terminal")
	}
	return m.shell, m.stream, m.deps, nil
}

// TerminalAPI exposes local command and ConPTY RPC methods to Wails.
type TerminalAPI struct {
	m *TerminalModule
}

func (api *TerminalAPI) RunLocalCommand(workDir, command string) (pty.ExecResult, error) {
	sh, _, _, err := api.m.state()
	if err != nil {
		return pty.ExecResult{}, err
	}
	return sh.Run(workDir, command)
}

func (api *TerminalAPI) LocalCommandHistory() []pty.ExecResult {
	sh, _, _, err := api.m.state()
	if err != nil {
		return []pty.ExecResult{}
	}
	return sh.HistorySummaries()
}

func (api *TerminalAPI) ListShells() []pty.ShellOption {
	return pty.AvailableShells()
}

func (api *TerminalAPI) StartLocalPTY(sessionID, workDir string, cols, rows int) error {
	return api.StartLocalPTYWithShell(sessionID, workDir, pty.DefaultShellID(), cols, rows)
}

func (api *TerminalAPI) StartLocalPTYWithShell(sessionID, workDir, shell string, cols, rows int) error {
	_, stream, deps, err := api.m.state()
	if err != nil {
		return err
	}
	var binDirs []string
	if deps.RuntimeBinDirs != nil {
		binDirs = deps.RuntimeBinDirs()
	}
	env := editors.MergePathEnv(os.Environ(), binDirs)
	batch := newPTYBatchEmitter(func(chunk string) {
		if deps.EventsEmit != nil {
			deps.EventsEmit("pty:data:"+sessionID, chunk)
		}
	})
	err = stream.StartWithShellBytes(
		sessionID,
		workDir,
		shell,
		env,
		cols,
		rows,
		batch.PushBytes,
		func(code uint32, exitErr error) {
			batch.Close()
			if deps.EventsEmit != nil {
				deps.EventsEmit("pty:exit:"+sessionID, map[string]any{"code": code, "err": errString(exitErr)})
			}
		},
	)
	if err != nil {
		batch.Close()
	}
	return err
}

func (api *TerminalAPI) WriteLocalPTY(sessionID, data string) error {
	_, stream, _, err := api.m.state()
	if err != nil {
		return err
	}
	return stream.Write(sessionID, data)
}

func (api *TerminalAPI) ResizeLocalPTY(sessionID string, cols, rows int) error {
	_, stream, _, err := api.m.state()
	if err != nil {
		return err
	}
	return stream.Resize(sessionID, cols, rows)
}

func (api *TerminalAPI) CloseLocalPTY(sessionID string) {
	if _, stream, _, err := api.m.state(); err == nil {
		stream.Close(sessionID)
	}
}
