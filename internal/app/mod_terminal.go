package app

import (
	"context"
	"os"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/pty"
	"github.com/dev0hq/dev0/internal/store"

	"github.com/wailsapp/wails/v3/pkg/application"
)

const (
	maxPersistedRunnerHistory = 100
	maxPersistedRunnerOutput  = 4096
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

// TerminalModule owns local Windows ConPTY sessions, optional daemon-attached persistent PTYs, and command history.
type TerminalModule struct {
	mu             sync.RWMutex
	deps           Deps
	shell          *pty.LocalShell
	stream         *pty.StreamManager
	api            *TerminalAPI
	daemonEndpoint string
	daemonPTYForce *bool
	remotePTYs     map[string]*daemonPTYAttach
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

func (m *TerminalModule) Migrations() []store.Migration {
	return []store.Migration{
		{
			Version: 1,
			DDL: `CREATE TABLE IF NOT EXISTS terminal_runner_history (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				work_dir TEXT NOT NULL DEFAULT '.',
				command TEXT NOT NULL,
				output TEXT NOT NULL DEFAULT '',
				exit_code INTEGER NOT NULL DEFAULT 0,
				duration_ms INTEGER NOT NULL DEFAULT 0,
				created_at TEXT NOT NULL
			);
			CREATE INDEX IF NOT EXISTS idx_terminal_runner_history_id ON terminal_runner_history(id DESC);`,
		},
	}
}

func (m *TerminalModule) Init(deps Deps) error {
	m.mu.Lock()
	m.deps = deps
	m.shell = pty.NewLocalShell()
	if deps.RuntimeBinDirs != nil {
		m.shell.SetRuntimeBinDirs(deps.RuntimeBinDirs)
	}
	m.shell.SetEnvResolver(func(workDir string) []string {
		return m.buildEnv(workDir)
	})
	m.stream = pty.NewStreamManager()
	m.remotePTYs = make(map[string]*daemonPTYAttach)
	m.mu.Unlock()
	return nil
}

func (m *TerminalModule) Close() error {
	m.mu.Lock()
	stream := m.stream
	remotes := m.remotePTYs
	m.stream = nil
	m.shell = nil
	m.remotePTYs = nil
	m.mu.Unlock()
	for id, r := range remotes {
		detachDaemonPTYHandle(id, r)
	}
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

func (m *TerminalModule) buildEnv(workDir string) []string {
	_, _, deps, err := m.state()
	if err != nil {
		return os.Environ()
	}
	return buildTerminalEnvForDeps(deps, workDir)
}

// TerminalAPI exposes local command and ConPTY RPC methods to Wails.
type TerminalAPI struct {
	m *TerminalModule
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "\n...[output truncated]"
}

func (m *TerminalModule) persistRunnerHistory(deps Deps, res pty.ExecResult) {
	if deps.DB == nil || deps.DB.SQL() == nil {
		return
	}
	sqlDB := deps.DB.SQL()
	redactedCmd := store.Redact(strings.TrimSpace(res.Command))
	if redactedCmd == "" {
		return
	}
	redactedDir := store.Redact(strings.TrimSpace(res.WorkDir))
	if redactedDir == "" {
		redactedDir = "."
	}
	redactedOut := store.Redact(truncateUTF8Bytes(res.Output, maxPersistedRunnerOutput))
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := sqlDB.ExecContext(context.Background(),
		`INSERT INTO terminal_runner_history (work_dir, command, output, exit_code, duration_ms, created_at)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		redactedDir, redactedCmd, redactedOut, res.ExitCode, res.DurationMs, now,
	)
	if err != nil {
		return
	}
	_, _ = sqlDB.ExecContext(context.Background(),
		`DELETE FROM terminal_runner_history
		 WHERE id NOT IN (SELECT id FROM terminal_runner_history ORDER BY id DESC LIMIT ?)`,
		maxPersistedRunnerHistory,
	)
}

func (m *TerminalModule) loadRunnerHistory(deps Deps, includeOutput bool) ([]pty.ExecResult, bool) {
	if deps.DB == nil || deps.DB.SQL() == nil {
		return nil, false
	}
	query := `SELECT command, work_dir, exit_code, duration_ms
		 FROM terminal_runner_history
		 ORDER BY id DESC
		 LIMIT ?`
	if includeOutput {
		query = `SELECT command, work_dir, exit_code, duration_ms, output
		 FROM terminal_runner_history
		 ORDER BY id DESC
		 LIMIT ?`
	}
	rows, err := deps.DB.SQL().QueryContext(context.Background(), query, maxPersistedRunnerHistory)
	if err != nil {
		return nil, false
	}
	defer func() { _ = rows.Close() }()
	out := make([]pty.ExecResult, 0, 16)
	for rows.Next() {
		var item pty.ExecResult
		if includeOutput {
			var rawOut string
			if scanErr := rows.Scan(&item.Command, &item.WorkDir, &item.ExitCode, &item.DurationMs, &rawOut); scanErr != nil {
				return nil, false
			}
			item.Output = store.Redact(truncateUTF8Bytes(rawOut, maxPersistedRunnerOutput))
		} else {
			if scanErr := rows.Scan(&item.Command, &item.WorkDir, &item.ExitCode, &item.DurationMs); scanErr != nil {
				return nil, false
			}
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, false
	}
	return out, true
}

func (api *TerminalAPI) RunLocalCommand(workDir, command string) (pty.ExecResult, error) {
	sh, _, deps, err := api.m.state()
	if err != nil {
		return pty.ExecResult{}, err
	}
	res, runErr := sh.Run(workDir, command)
	if runErr != nil {
		return res, runErr
	}
	api.m.persistRunnerHistory(deps, res)
	return res, nil
}

func (api *TerminalAPI) LocalCommandHistory() []pty.ExecResult {
	sh, _, deps, err := api.m.state()
	if err != nil {
		return []pty.ExecResult{}
	}
	if persisted, ok := api.m.loadRunnerHistory(deps, false); ok {
		return persisted
	}
	return sh.HistorySummaries()
}

// LocalCommandHistoryWithPreview returns persisted runner history optionally including the
// capped, secret-redacted output preview for each command on demand.
func (api *TerminalAPI) LocalCommandHistoryWithPreview(includeOutput bool) []pty.ExecResult {
	sh, _, deps, err := api.m.state()
	if err != nil {
		return []pty.ExecResult{}
	}
	if persisted, ok := api.m.loadRunnerHistory(deps, includeOutput); ok {
		return persisted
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
	env := api.m.buildEnv(workDir)
	batch := newPTYBatchEmitter(func(chunk string) {
		if deps.EventsEmit != nil {
			deps.EventsEmit("pty:data:"+sessionID, chunk)
		}
	})
	// Prefer persistent daemon-hosted PTY tabs over pty.stream when daemon PTY ownership is enabled.
	if client, ok := api.m.resolveDaemonPTYClient(deps); ok {
		if attachDaemonPTY(api.m, client, deps, sessionID, workDir, shell, env, cols, rows, batch) == nil {
			return nil
		}
	}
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
	return writeLocalOrDaemonPTY(api.m, stream, sessionID, data)
}

func (api *TerminalAPI) ResizeLocalPTY(sessionID string, cols, rows int) error {
	_, stream, _, err := api.m.state()
	if err != nil {
		return err
	}
	return resizeLocalOrDaemonPTY(api.m, stream, sessionID, cols, rows)
}

func (api *TerminalAPI) CloseLocalPTY(sessionID string) {
	closeLocalOrDetachDaemonPTY(api.m, sessionID)
}

// KillLocalPTY terminates a local or daemon-hosted PTY session explicitly.
func (api *TerminalAPI) KillLocalPTY(sessionID string) error {
	return killLocalOrDaemonPTY(api.m, sessionID)
}

// ListDaemonPTYs returns live detachable PTY sessions hosted inside dev0d when enabled.
func (api *TerminalAPI) ListDaemonPTYs() ([]daemon.PTYSessionInfo, error) {
	return listDaemonPTYsForModule(api.m)
}
