package app

import (
	"os"
	"path/filepath"
	"sync"

	"github.com/dev0hq/dev0/internal/logs"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// LogsModule exposes the unified ring buffer and confined file tailer.
type LogsModule struct {
	mu     sync.RWMutex
	active bool
	deps   Deps
	buf    *logs.RingBuffer
	api    *LogsAPI
}

// NewLogsModule constructs the Logs module sharing the shell ring buffer.
func NewLogsModule(buf *logs.RingBuffer) *LogsModule {
	m := &LogsModule{buf: buf}
	m.api = &LogsAPI{m: m}
	return m
}

func (m *LogsModule) Manifest() ModuleManifest {
	return ModuleManifest{
		ID:             "logs",
		Label:          "Logs",
		Description:    "Unified live tail with level, regex, JSON pretty-print, and stack folding",
		Icon:           "logs",
		Order:          30,
		DefaultEnabled: true,
	}
}

func (m *LogsModule) Init(deps Deps) error {
	m.mu.Lock()
	m.deps = deps
	m.active = true
	m.mu.Unlock()
	return nil
}

func (m *LogsModule) Close() error {
	m.mu.Lock()
	m.active = false
	m.mu.Unlock()
	return nil
}

func (m *LogsModule) Service() application.Service { return application.NewService(m.api) }

func (m *LogsModule) state() (*logs.RingBuffer, Deps, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if !m.active {
		return nil, Deps{}, moduleDisabledError("logs")
	}
	return m.buf, m.deps, nil
}

// LogsAPI exposes log query and file tailing RPC methods to Wails.
type LogsAPI struct {
	m *LogsModule
}

func (api *LogsAPI) QueryLogs(source, level, search string, limit int) []logs.Entry {
	buf, _, err := api.m.state()
	if err != nil || buf == nil {
		return []logs.Entry{}
	}
	return buf.Query(source, level, search, limit)
}

func (api *LogsAPI) ClearLogs() {
	buf, _, err := api.m.state()
	if err == nil && buf != nil {
		buf.Clear()
	}
}

func (api *LogsAPI) ListLogFiles() []string {
	_, deps, err := api.m.state()
	if err != nil {
		return []string{}
	}
	entries, err := os.ReadDir(deps.Paths.LogsDir)
	if err != nil {
		return []string{}
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			out = append(out, filepath.Join(deps.Paths.LogsDir, e.Name()))
		}
	}
	return out
}

func (api *LogsAPI) TailLogFile(path, parserName string, maxLines int) ([]logs.Entry, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	clean, err := validateTailLogPath(path, deps.Paths.LogsDir, deps.Config().WWWRoots)
	if err != nil {
		return nil, err
	}
	return logs.TailFile(clean, parserName, maxLines)
}

func (api *LogsAPI) ListLogParsers() []string {
	if _, _, err := api.m.state(); err != nil {
		return []string{}
	}
	return logs.RegisteredParsers()
}
