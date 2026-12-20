package app

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/dev0hq/dev0/internal/logs"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// LogsModule exposes the unified ring buffer and confined file tailer.
type LogsModule struct {
	mu      sync.RWMutex
	active  bool
	deps    Deps
	buf     *logs.RingBuffer
	api     *LogsAPI
	watches map[string]context.CancelFunc
}

// LogQueryResult returns matched entries alongside any regex compilation error.
type LogQueryResult struct {
	Entries []logs.Entry `json:"entries"`
	Error   string       `json:"error,omitempty"`
}

// NewLogsModule constructs the Logs module sharing the shell ring buffer.
func NewLogsModule(buf *logs.RingBuffer) *LogsModule {
	m := &LogsModule{buf: buf, watches: make(map[string]context.CancelFunc)}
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
	if m.watches == nil {
		m.watches = make(map[string]context.CancelFunc)
	}
	m.mu.Unlock()
	return nil
}

func (m *LogsModule) Close() error {
	m.mu.Lock()
	m.active = false
	for p, cancel := range m.watches {
		cancel()
		delete(m.watches, p)
	}
	m.mu.Unlock()
	return nil
}

func (m *LogsModule) CLICommands() []CLICommand {
	return []CLICommand{
		{
			Name:    "logs",
			Summary: "Query recent log entries: logs [source] [limit]",
			Run: func(args []string) (any, error) {
				source := "all"
				limit := 100
				if len(args) > 0 && strings.TrimSpace(args[0]) != "" {
					source = args[0]
				}
				if len(args) > 1 {
					if n, err := strconv.Atoi(args[1]); err == nil && n > 0 {
						limit = n
					}
				}
				return m.api.QueryLogs(source, "all", "", limit), nil
			},
		},
	}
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

// QueryLogsChecked supports minimum-level filtering and surfaces invalid regex errors.
func (api *LogsAPI) QueryLogsChecked(source, level, minLevel, search string, limit int) LogQueryResult {
	buf, _, err := api.m.state()
	if err != nil || buf == nil {
		return LogQueryResult{Entries: []logs.Entry{}}
	}
	entries, qerr := buf.QueryWithOptions(source, level, minLevel, search, limit)
	if qerr != nil {
		return LogQueryResult{Entries: []logs.Entry{}, Error: qerr.Error()}
	}
	if entries == nil {
		entries = []logs.Entry{}
	}
	return LogQueryResult{Entries: entries}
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
	seen := make(map[string]struct{})
	out := make([]string, 0, 16)
	add := func(p string) {
		key := strings.ToLower(filepath.Clean(p))
		if _, dup := seen[key]; dup {
			return
		}
		seen[key] = struct{}{}
		out = append(out, p)
	}
	if entries, err := os.ReadDir(deps.Paths.LogsDir); err == nil {
		for _, e := range entries {
			if !e.IsDir() {
				add(filepath.Join(deps.Paths.LogsDir, e.Name()))
			}
		}
	}
	if deps.ListSites != nil {
		wwwRoots := deps.Config().WWWRoots
		for _, s := range deps.ListSites() {
			// Discover Laravel / PHP storage/logs/*.log files.
			storageLogs := filepath.Join(s.Path, "storage", "logs")
			if entries, err := os.ReadDir(storageLogs); err == nil {
				for _, e := range entries {
					if !e.IsDir() && strings.HasSuffix(strings.ToLower(e.Name()), ".log") {
						cand := filepath.Join(storageLogs, e.Name())
						if clean, verr := validateTailLogPath(cand, deps.Paths.LogsDir, wwwRoots); verr == nil {
							add(clean)
						}
					}
				}
			}
			// Discover .dev0.json manifest logFiles entries.
			if s.Manifest != nil {
				for _, rel := range s.Manifest.LogFiles {
					cand := strings.TrimSpace(rel)
					if cand == "" {
						continue
					}
					if !filepath.IsAbs(cand) {
						cand = filepath.Join(s.Path, cand)
					}
					if clean, verr := validateTailLogPath(cand, deps.Paths.LogsDir, wwwRoots); verr == nil {
						add(clean)
					}
				}
			}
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

func normalizeLogWatchKey(p string) string {
	cleaned := filepath.Clean(strings.TrimSpace(p))
	if resolved, err := canonicalPath(cleaned); err == nil {
		cleaned = resolved
	}
	if strings.EqualFold(filepath.VolumeName(cleaned), cleaned) || strings.Contains(cleaned, `\`) {
		return strings.ToLower(cleaned)
	}
	return strings.ToLower(cleaned)
}

// WatchLogFile begins streaming newly appended lines from path into the unified log buffer.
func (api *LogsAPI) WatchLogFile(path, parserName string) error {
	buf, deps, err := api.m.state()
	if err != nil {
		return err
	}
	clean, err := validateTailLogPath(path, deps.Paths.LogsDir, deps.Config().WWWRoots)
	if err != nil {
		return err
	}
	key := normalizeLogWatchKey(clean)
	baseCtx := deps.StopCtx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	api.m.mu.Lock()
	if prev, ok := api.m.watches[key]; ok {
		prev()
	}
	ctx, cancel := context.WithCancel(baseCtx)
	api.m.watches[key] = cancel
	api.m.mu.Unlock()

	go func() {
		_ = logs.WatchFile(ctx, clean, parserName, func(e logs.Entry) {
			if buf != nil {
				buf.Append(e.Source, e.Level, e.Raw)
			}
		})
	}()
	return nil
}

// StopLogFileWatch stops live polling for path.
func (api *LogsAPI) StopLogFileWatch(path string) {
	key := normalizeLogWatchKey(path)
	api.m.mu.Lock()
	if cancel, ok := api.m.watches[key]; ok {
		cancel()
		delete(api.m.watches, key)
	}
	api.m.mu.Unlock()
}

func (api *LogsAPI) ListLogParsers() []string {
	if _, _, err := api.m.state(); err != nil {
		return []string{}
	}
	return logs.RegisteredParsers()
}
