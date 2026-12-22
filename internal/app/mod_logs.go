package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/logs"
	"github.com/dev0hq/dev0/internal/store"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// LogFilterPreset persists a reusable log filter configuration in SQLite.
type LogFilterPreset struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Source    string `json:"source"`
	Level     string `json:"level"`
	MinLevel  string `json:"minLevel"`
	Search    string `json:"search"`
	CreatedAt string `json:"createdAt"`
}

type logWatchEntry struct {
	cancel context.CancelFunc
}

// LogsModule exposes the unified ring buffer, 25 MiB rotating session index, and confined file tailer.
type LogsModule struct {
	mu      sync.RWMutex
	active  bool
	deps    Deps
	buf     *logs.RingBuffer
	idx     *logs.SessionIndex
	unsub   func()
	api     *LogsAPI
	watches map[string]*logWatchEntry
}

// LogQueryResult returns matched entries alongside any regex or predicate parse error.
type LogQueryResult struct {
	Entries []logs.Entry `json:"entries"`
	Error   string       `json:"error,omitempty"`
}

// NewLogsModule constructs the Logs module sharing the shell ring buffer and a 25 MiB session index.
func NewLogsModule(buf *logs.RingBuffer) *LogsModule {
	idx := logs.NewSessionIndex(logs.DefaultSessionIndexMaxBytes)
	m := &LogsModule{buf: buf, idx: idx, watches: make(map[string]*logWatchEntry)}
	if buf != nil {
		for _, e := range buf.Query("all", "all", "", 2000) {
			idx.Add(e)
		}
		m.unsub = buf.Subscribe(idx.Add)
	}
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

func (m *LogsModule) Migrations() []store.Migration {
	return []store.Migration{
		{
			Version: 1,
			DDL: `CREATE TABLE IF NOT EXISTS log_filter_presets (
				id TEXT PRIMARY KEY,
				name TEXT NOT NULL,
				source TEXT NOT NULL DEFAULT 'all',
				level TEXT NOT NULL DEFAULT 'all',
				min_level TEXT NOT NULL DEFAULT '',
				search TEXT NOT NULL DEFAULT '',
				created_at TEXT NOT NULL
			);`,
		},
	}
}

func (m *LogsModule) Init(deps Deps) error {
	m.mu.Lock()
	m.deps = deps
	m.active = true
	if m.watches == nil {
		m.watches = make(map[string]*logWatchEntry)
	}
	m.mu.Unlock()
	return nil
}

func (m *LogsModule) Close() error {
	m.mu.Lock()
	m.active = false
	unsub := m.unsub
	m.unsub = nil
	for p, entry := range m.watches {
		entry.cancel()
		delete(m.watches, p)
	}
	m.mu.Unlock()
	if unsub != nil {
		unsub()
	}
	return nil
}

func (m *LogsModule) CLICommands() []CLICommand {
	return []CLICommand{
		{
			Name:    "logs",
			Summary: "Query session log index: logs [source] [limit] [--query \"since:15m level:>=warn source:nginx\"]",
			Run: func(args []string) (any, error) {
				opts := logs.QueryV2Options{Limit: 100}
				positional := make([]string, 0, len(args))
				for i := 0; i < len(args); i++ {
					arg := strings.TrimSpace(args[i])
					switch {
					case (arg == "--query" || arg == "-q") && i+1 < len(args):
						i++
						opts.Query = args[i]
					case arg == "--since" && i+1 < len(args):
						i++
						opts.Since = args[i]
					case arg == "--level" && i+1 < len(args):
						i++
						opts.Level = args[i]
					case arg == "--min-level" && i+1 < len(args):
						i++
						opts.MinLevel = args[i]
					case arg == "--source" && i+1 < len(args):
						i++
						opts.Source = args[i]
					case arg == "--limit" && i+1 < len(args):
						i++
						if n, err := strconv.Atoi(args[i]); err == nil && n > 0 {
							opts.Limit = n
						}
					default:
						if arg != "" {
							positional = append(positional, arg)
						}
					}
				}
				if len(positional) > 0 && opts.Source == "" {
					opts.Source = positional[0]
				}
				if len(positional) > 1 {
					if n, err := strconv.Atoi(positional[1]); err == nil && n > 0 {
						opts.Limit = n
					}
				}
				res := m.api.QueryLogsV2(opts)
				if res.Error != "" {
					return nil, fmt.Errorf("%s", res.Error)
				}
				return res.Entries, nil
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

// QueryLogsV2 queries the 25 MiB rotating session log index with time-range (`since:15m`)
// and structured predicate filters (`level:>=warn source:nginx status:500`).
func (api *LogsAPI) QueryLogsV2(opts logs.QueryV2Options) LogQueryResult {
	_, _, err := api.m.state()
	if err != nil {
		return LogQueryResult{Entries: []logs.Entry{}}
	}
	api.m.mu.RLock()
	idx := api.m.idx
	api.m.mu.RUnlock()
	if idx == nil {
		return LogQueryResult{Entries: []logs.Entry{}}
	}
	entries, qerr := idx.QueryV2(opts)
	if qerr != nil {
		return LogQueryResult{Entries: []logs.Entry{}, Error: qerr.Error()}
	}
	if entries == nil {
		entries = []logs.Entry{}
	}
	return LogQueryResult{Entries: entries}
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
	api.m.mu.RLock()
	idx := api.m.idx
	api.m.mu.RUnlock()
	if idx != nil {
		idx.Clear()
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

func normalizeLogWatchKeyForOS(goos, p string) string {
	cleaned := filepath.Clean(strings.TrimSpace(p))
	if resolved, err := canonicalPath(cleaned); err == nil {
		cleaned = resolved
	}
	if goos == "windows" {
		return strings.ToLower(cleaned)
	}
	return cleaned
}

func normalizeLogWatchKey(p string) string {
	return normalizeLogWatchKeyForOS(runtime.GOOS, p)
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
	info, err := os.Lstat(clean)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("log path %q is not a regular file", filepath.Base(clean))
	}
	key := normalizeLogWatchKey(clean)
	baseCtx := deps.StopCtx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	api.m.mu.Lock()
	if prev, ok := api.m.watches[key]; ok {
		prev.cancel()
	}
	ctx, cancel := context.WithCancel(baseCtx)
	entry := &logWatchEntry{cancel: cancel}
	api.m.watches[key] = entry
	api.m.mu.Unlock()

	go func() {
		werr := logs.WatchFileFrom(ctx, clean, parserName, info, func(e logs.Entry) {
			if buf != nil {
				buf.AppendEntry(e)
			}
		})
		api.m.mu.Lock()
		if api.m.watches[key] == entry {
			delete(api.m.watches, key)
		}
		api.m.mu.Unlock()
		if werr != nil && ctx.Err() == nil && buf != nil {
			buf.Append("logs", "err", fmt.Sprintf("log watch stopped for %s: %v", filepath.Base(clean), werr))
		}
	}()
	return nil
}

// StopLogFileWatch stops live polling for path.
func (api *LogsAPI) StopLogFileWatch(path string) {
	key := normalizeLogWatchKey(path)
	api.m.mu.Lock()
	if entry, ok := api.m.watches[key]; ok {
		entry.cancel()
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

// ListLogFilterPresets returns all saved log filter presets ordered by name.
func (api *LogsAPI) ListLogFilterPresets() ([]LogFilterPreset, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	if deps.DB == nil || deps.DB.SQL() == nil {
		return []LogFilterPreset{}, nil
	}
	rows, err := deps.DB.SQL().Query(`SELECT id, name, source, level, min_level, search, created_at FROM log_filter_presets ORDER BY name ASC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]LogFilterPreset, 0)
	for rows.Next() {
		var p LogFilterPreset
		if err := rows.Scan(&p.ID, &p.Name, &p.Source, &p.Level, &p.MinLevel, &p.Search, &p.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// SaveLogFilterPreset inserts or updates a saved log filter preset.
func (api *LogsAPI) SaveLogFilterPreset(p LogFilterPreset) (LogFilterPreset, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return LogFilterPreset{}, err
	}
	if deps.DB == nil || deps.DB.SQL() == nil {
		return LogFilterPreset{}, fmt.Errorf("database unavailable")
	}
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" {
		return LogFilterPreset{}, fmt.Errorf("preset name is required")
	}
	if len(p.Name) > 80 {
		p.Name = p.Name[:80]
	}
	if strings.TrimSpace(p.ID) == "" {
		var b [8]byte
		_, _ = rand.Read(b[:])
		p.ID = hex.EncodeToString(b[:])
	}
	if strings.TrimSpace(p.Source) == "" {
		p.Source = "all"
	}
	if strings.TrimSpace(p.Level) == "" {
		p.Level = "all"
	}
	p.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	_, err = deps.DB.SQL().Exec(
		`INSERT INTO log_filter_presets (id, name, source, level, min_level, search, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET name=excluded.name, source=excluded.source, level=excluded.level, min_level=excluded.min_level, search=excluded.search`,
		p.ID, p.Name, p.Source, p.Level, p.MinLevel, p.Search, p.CreatedAt,
	)
	if err != nil {
		return LogFilterPreset{}, err
	}
	return p, nil
}

// DeleteLogFilterPreset removes a saved log filter preset by ID.
func (api *LogsAPI) DeleteLogFilterPreset(id string) error {
	_, deps, err := api.m.state()
	if err != nil {
		return err
	}
	if deps.DB == nil || deps.DB.SQL() == nil {
		return nil
	}
	_, err = deps.DB.SQL().Exec(`DELETE FROM log_filter_presets WHERE id = ?`, strings.TrimSpace(id))
	return err
}

// GroupLogEntries collapses matching warn/err log entries from the ring buffer into ErrorGroups.
func (api *LogsAPI) GroupLogEntries(source, minLevel, search string, limit int) []logs.ErrorGroup {
	buf, _, err := api.m.state()
	if err != nil || buf == nil {
		return []logs.ErrorGroup{}
	}
	entries, qerr := buf.QueryWithOptions(source, "all", minLevel, search, limit)
	if qerr != nil {
		return []logs.ErrorGroup{}
	}
	return logs.GroupErrors(entries)
}

// TailMergedLogFiles tails and merges up to 8 validated log files sorted by timestamp.
func (api *LogsAPI) TailMergedLogFiles(paths []string, limit int) ([]logs.Entry, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	wwwRoots := deps.Config().WWWRoots
	seen := make(map[string]struct{}, len(paths))
	cleanPaths := make([]string, 0, min(len(paths), 8))
	for _, p := range paths {
		if strings.TrimSpace(p) == "" {
			continue
		}
		clean, verr := validateTailLogPath(p, deps.Paths.LogsDir, wwwRoots)
		if verr != nil {
			return nil, verr
		}
		key := normalizeLogWatchKey(clean)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		cleanPaths = append(cleanPaths, clean)
		if len(cleanPaths) >= 8 {
			break
		}
	}
	return logs.TailMergedFiles(cleanPaths, limit)
}
