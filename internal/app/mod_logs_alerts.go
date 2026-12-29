package app

import (
	"container/list"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dev0hq/dev0/internal/logs"
	"github.com/dev0hq/dev0/internal/store"
)

const (
	maxLogAlertRules       = 50
	maxLogAlertNameLen     = 80
	maxLogAlertPatternLen  = 256
	defaultAlertCooldown   = 60
	maxAlertRegexCacheSize = 128
	logAlertQueueCap       = 128
	logAlertIdleTimeout    = 5 * time.Second
	logAlertRulesDDL       = `CREATE TABLE IF NOT EXISTS log_alert_rules (
		id TEXT PRIMARY KEY,
		name TEXT NOT NULL,
		source TEXT NOT NULL DEFAULT 'all',
		min_level TEXT NOT NULL DEFAULT 'warn',
		pattern TEXT NOT NULL,
		enabled INTEGER NOT NULL DEFAULT 1,
		cooldown_sec INTEGER NOT NULL DEFAULT 60,
		created_at TEXT NOT NULL
	);`
)

// LogAlertRule persists a regex log alert rule that emits shell notifications on match.
type LogAlertRule struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Source      string `json:"source"`
	MinLevel    string `json:"minLevel"`
	Pattern     string `json:"pattern"`
	Enabled     bool   `json:"enabled"`
	CooldownSec int    `json:"cooldownSec"`
	CreatedAt   string `json:"createdAt"`
}

// LogAlertMatch describes a log entry matching a saved LogAlertRule.
type LogAlertMatch struct {
	RuleID   string `json:"ruleId"`
	RuleName string `json:"ruleName"`
	Source   string `json:"source"`
	Level    string `json:"level"`
	Message  string `json:"message"`
	TS       string `json:"ts"`
}

type alertRegexLRUEntry struct {
	pattern string
	re      *regexp.Regexp
}

type alertRegexLRU struct {
	mu      sync.Mutex
	maxSize int
	entries map[string]*list.Element
	order   *list.List // front = most recently used
}

func newAlertRegexLRU(maxSize int) *alertRegexLRU {
	if maxSize <= 0 {
		maxSize = maxAlertRegexCacheSize
	}
	return &alertRegexLRU{
		maxSize: maxSize,
		entries: make(map[string]*list.Element, min(maxSize, 32)),
		order:   list.New(),
	}
}

func (c *alertRegexLRU) get(pattern string) (*regexp.Regexp, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.entries[pattern]
	if !ok {
		return nil, false
	}
	c.order.MoveToFront(el)
	return el.Value.(*alertRegexLRUEntry).re, true
}

func (c *alertRegexLRU) put(pattern string, re *regexp.Regexp) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.entries[pattern]; ok {
		el.Value.(*alertRegexLRUEntry).re = re
		c.order.MoveToFront(el)
		return
	}
	el := c.order.PushFront(&alertRegexLRUEntry{pattern: pattern, re: re})
	c.entries[pattern] = el
	for c.order.Len() > c.maxSize {
		tail := c.order.Back()
		if tail == nil {
			break
		}
		c.order.Remove(tail)
		delete(c.entries, tail.Value.(*alertRegexLRUEntry).pattern)
	}
}

func (c *alertRegexLRU) replaceAll(items []alertRegexLRUEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = make(map[string]*list.Element, min(len(items), c.maxSize))
	c.order.Init()
	for i := range items {
		if c.order.Len() >= c.maxSize {
			break
		}
		entry := items[i]
		if _, dup := c.entries[entry.pattern]; dup {
			continue
		}
		el := c.order.PushBack(&entry)
		c.entries[entry.pattern] = el
	}
}

func (c *alertRegexLRU) len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}

type logAlertJob struct {
	entry logs.Entry
	rules []LogAlertRule
	deps  Deps
}

type logAlertWorker struct {
	mu      sync.Mutex
	ch      chan logAlertJob
	running bool
	dropped atomic.Uint64
}

func (w *logAlertWorker) enqueue(m *LogsModule, job logAlertJob) bool {
	w.mu.Lock()
	if w.ch == nil {
		w.ch = make(chan logAlertJob, logAlertQueueCap)
	}
	if !w.running {
		w.running = true
		ch := w.ch
		go w.run(m, ch)
	}
	ch := w.ch
	w.mu.Unlock()

	select {
	case ch <- job:
		return true
	default:
		w.dropped.Add(1)
		return false
	}
}

func (w *logAlertWorker) run(m *LogsModule, ch chan logAlertJob) {
	timer := time.NewTimer(logAlertIdleTimeout)
	defer timer.Stop()
	for {
		select {
		case job := <-ch:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(logAlertIdleTimeout)
			processLiveAlertJob(job)
		case <-timer.C:
			w.mu.Lock()
			if len(ch) == 0 {
				w.running = false
				w.mu.Unlock()
				return
			}
			w.mu.Unlock()
			timer.Reset(logAlertIdleTimeout)
		}
		m.mu.RLock()
		active := m.active
		m.mu.RUnlock()
		if !active {
			w.mu.Lock()
			if len(ch) == 0 {
				w.running = false
				w.mu.Unlock()
				return
			}
			w.mu.Unlock()
		}
	}
}

func processLiveAlertJob(job logAlertJob) {
	matches := matchLogAlertRules(job.rules, []logs.Entry{job.entry}, time.Now())
	for _, match := range matches {
		if job.deps.Notify != nil {
			job.deps.Notify("dev0-alert", "Log alert: "+match.RuleName, fmt.Sprintf("[%s] %s", match.Source, store.Redact(match.Message)))
		}
		Publish(job.deps.Bus, "logs:alert-triggered", match)
		if job.deps.EventsEmit != nil {
			job.deps.EventsEmit("logs:alert-triggered", match)
		}
	}
}

var (
	logAlertCooldownMu sync.Mutex
	logAlertLastFired  = make(map[string]time.Time)

	logAlertRegexGen   atomic.Uint64
	logAlertRegexCache = newAlertRegexLRU(maxAlertRegexCacheSize)
	logAlertWorkers    sync.Map // map[*LogsModule]*logAlertWorker
)

func getLogAlertWorker(m *LogsModule) *logAlertWorker {
	if v, ok := logAlertWorkers.Load(m); ok {
		return v.(*logAlertWorker)
	}
	w := &logAlertWorker{}
	actual, _ := logAlertWorkers.LoadOrStore(m, w)
	return actual.(*logAlertWorker)
}

func compiledAlertRegex(pattern string) (*regexp.Regexp, error) {
	if re, ok := logAlertRegexCache.get(pattern); ok {
		return re, nil
	}
	re, err := regexp.Compile("(?i)" + pattern)
	if err != nil {
		return nil, err
	}
	logAlertRegexCache.put(pattern, re)
	return re, nil
}

func precompileAlertRules(gen uint64, rules []LogAlertRule) {
	next := make([]alertRegexLRUEntry, 0, min(len(rules), maxAlertRegexCacheSize))
	for _, r := range rules {
		if len(next) >= maxAlertRegexCacheSize {
			break
		}
		if !r.Enabled || r.Pattern == "" {
			continue
		}
		if re, err := regexp.Compile("(?i)" + r.Pattern); err == nil {
			next = append(next, alertRegexLRUEntry{pattern: r.Pattern, re: re})
		}
	}
	if gen >= logAlertRegexGen.Load() {
		logAlertRegexCache.replaceAll(next)
	}
}

func ensureLogAlertRulesTable(db *store.DB) error {
	if db == nil || db.SQL() == nil {
		return nil
	}
	return db.ApplyModuleMigrations("logs_alerts", []store.Migration{
		{
			Version: 1,
			DDL:     logAlertRulesDDL,
		},
	})
}

func alertLevelRank(level string) int {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "debug", "trace":
		return 0
	case "info", "ok", "success":
		return 1
	case "warn", "warning", "notice":
		return 2
	case "err", "error", "crit", "critical", "alert", "emerg", "fatal":
		return 3
	default:
		return 1
	}
}

// ListLogAlertRules returns all saved log regex alert rules ordered by name.
func (api *LogsAPI) ListLogAlertRules() ([]LogAlertRule, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	if deps.DB == nil || deps.DB.SQL() == nil {
		return []LogAlertRule{}, nil
	}
	if err := ensureLogAlertRulesTable(deps.DB); err != nil {
		return nil, err
	}
	rows, err := deps.DB.SQL().QueryContext(context.Background(),
		`SELECT id, name, source, min_level, pattern, enabled, cooldown_sec, created_at
		 FROM log_alert_rules ORDER BY name ASC, id ASC`,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]LogAlertRule, 0)
	for rows.Next() {
		var r LogAlertRule
		var enabledInt int
		if err := rows.Scan(&r.ID, &r.Name, &r.Source, &r.MinLevel, &r.Pattern, &enabledInt, &r.CooldownSec, &r.CreatedAt); err != nil {
			return nil, err
		}
		r.Enabled = enabledInt != 0
		out = append(out, r)
	}
	return out, rows.Err()
}

// SaveLogAlertRule validates regex syntax and persists a log alert rule in SQLite.
func (api *LogsAPI) SaveLogAlertRule(rule LogAlertRule) (LogAlertRule, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return LogAlertRule{}, err
	}
	if deps.DB == nil || deps.DB.SQL() == nil {
		return LogAlertRule{}, fmt.Errorf("database unavailable")
	}
	if err := ensureLogAlertRulesTable(deps.DB); err != nil {
		return LogAlertRule{}, err
	}
	rule.Name = strings.TrimSpace(rule.Name)
	if rule.Name == "" {
		return LogAlertRule{}, fmt.Errorf("alert rule name is required")
	}
	if len(rule.Name) > maxLogAlertNameLen {
		rule.Name = rule.Name[:maxLogAlertNameLen]
	}
	rule.Pattern = strings.TrimSpace(rule.Pattern)
	if rule.Pattern == "" {
		return LogAlertRule{}, fmt.Errorf("alert regex pattern is required")
	}
	if len(rule.Pattern) > maxLogAlertPatternLen {
		return LogAlertRule{}, fmt.Errorf("alert regex pattern exceeds %d bytes", maxLogAlertPatternLen)
	}
	if _, err := regexp.Compile("(?i)" + rule.Pattern); err != nil {
		return LogAlertRule{}, fmt.Errorf("invalid alert regex: %w", err)
	}
	rule.Source = strings.TrimSpace(rule.Source)
	if rule.Source == "" {
		rule.Source = "all"
	}
	rule.MinLevel = strings.ToLower(strings.TrimSpace(rule.MinLevel))
	if rule.MinLevel == "" {
		rule.MinLevel = "warn"
	}
	if rule.CooldownSec < 0 {
		rule.CooldownSec = 0
	}
	if rule.CooldownSec == 0 {
		rule.CooldownSec = defaultAlertCooldown
	}
	rule.ID = strings.TrimSpace(rule.ID)
	if rule.ID == "" {
		var count int
		_ = deps.DB.SQL().QueryRowContext(context.Background(), `SELECT COUNT(*) FROM log_alert_rules`).Scan(&count)
		if count >= maxLogAlertRules {
			return LogAlertRule{}, fmt.Errorf("maximum of %d log alert rules reached", maxLogAlertRules)
		}
		var b [8]byte
		if _, err := rand.Read(b[:]); err != nil {
			return LogAlertRule{}, fmt.Errorf("generate alert rule id: %w", err)
		}
		rule.ID = "alert-" + hex.EncodeToString(b[:])
	}
	enabledInt := 0
	if rule.Enabled {
		enabledInt = 1
	}
	rule.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	_, err = deps.DB.SQL().ExecContext(context.Background(),
		`INSERT INTO log_alert_rules (id, name, source, min_level, pattern, enabled, cooldown_sec, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET
		   name = excluded.name,
		   source = excluded.source,
		   min_level = excluded.min_level,
		   pattern = excluded.pattern,
		   enabled = excluded.enabled,
		   cooldown_sec = excluded.cooldown_sec`,
		rule.ID, rule.Name, rule.Source, rule.MinLevel, rule.Pattern, enabledInt, rule.CooldownSec, rule.CreatedAt,
	)
	if err != nil {
		return LogAlertRule{}, err
	}
	api.m.reloadAlertRules(deps.DB)
	return rule, nil
}

// DeleteLogAlertRule deletes a saved log alert rule by ID.
func (api *LogsAPI) DeleteLogAlertRule(id string) error {
	_, deps, err := api.m.state()
	if err != nil {
		return err
	}
	if deps.DB == nil || deps.DB.SQL() == nil {
		return nil
	}
	if err := ensureLogAlertRulesTable(deps.DB); err != nil {
		return err
	}
	clean := strings.TrimSpace(id)
	_, err = deps.DB.SQL().ExecContext(context.Background(), `DELETE FROM log_alert_rules WHERE id = ?`, clean)
	logAlertCooldownMu.Lock()
	delete(logAlertLastFired, clean)
	logAlertCooldownMu.Unlock()
	api.m.reloadAlertRules(deps.DB)
	return err
}

func (m *LogsModule) reloadAlertRules(db *store.DB) {
	if db == nil || db.SQL() == nil {
		return
	}
	if err := ensureLogAlertRulesTable(db); err != nil {
		return
	}
	rows, err := db.SQL().QueryContext(context.Background(),
		`SELECT id, name, source, min_level, pattern, enabled, cooldown_sec, created_at
		 FROM log_alert_rules WHERE enabled = 1 ORDER BY name ASC, id ASC`,
	)
	if err != nil {
		return
	}
	defer func() { _ = rows.Close() }()
	rules := make([]LogAlertRule, 0)
	for rows.Next() {
		var r LogAlertRule
		var enabledInt int
		if err := rows.Scan(&r.ID, &r.Name, &r.Source, &r.MinLevel, &r.Pattern, &enabledInt, &r.CooldownSec, &r.CreatedAt); err != nil {
			continue
		}
		r.Enabled = enabledInt != 0
		rules = append(rules, r)
	}
	if err := rows.Err(); err != nil {
		return
	}
	m.mu.Lock()
	m.alertRules = rules
	m.mu.Unlock()
	gen := logAlertRegexGen.Add(1)
	go precompileAlertRules(gen, rules)
}

func (m *LogsModule) evalLiveAlert(entry logs.Entry) {
	m.mu.RLock()
	active := m.active
	rules := m.alertRules
	deps := m.deps
	m.mu.RUnlock()
	if !active || len(rules) == 0 {
		return
	}
	getLogAlertWorker(m).enqueue(m, logAlertJob{
		entry: entry,
		rules: rules,
		deps:  deps,
	})
}

// EvaluateLogAlerts checks entries against enabled saved regex rules, emitting shell
// notifications (with per-rule cooldown) and "logs:alert-triggered" events on matches.
func (api *LogsAPI) EvaluateLogAlerts(entries []logs.Entry) ([]LogAlertMatch, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	rules, err := api.ListLogAlertRules()
	if err != nil {
		return nil, err
	}
	matches := matchLogAlertRules(rules, entries, time.Now())
	for _, match := range matches {
		if deps.Notify != nil {
			deps.Notify("dev0-alert", "Log alert: "+match.RuleName, fmt.Sprintf("[%s] %s", match.Source, store.Redact(match.Message)))
		}
		Publish(deps.Bus, "logs:alert-triggered", match)
		if deps.EventsEmit != nil {
			deps.EventsEmit("logs:alert-triggered", match)
		}
	}
	return matches, nil
}

func matchLogAlertRules(rules []LogAlertRule, entries []logs.Entry, now time.Time) []LogAlertMatch {
	out := make([]LogAlertMatch, 0)
	for _, rule := range rules {
		if !rule.Enabled {
			continue
		}
		re, err := compiledAlertRegex(rule.Pattern)
		if err != nil {
			continue
		}
		minRank := alertLevelRank(rule.MinLevel)
		srcFilter := strings.ToLower(strings.TrimSpace(rule.Source))
		cooldown := time.Duration(rule.CooldownSec) * time.Second
		if cooldown <= 0 {
			cooldown = defaultAlertCooldown * time.Second
		}
		for _, e := range entries {
			if srcFilter != "" && srcFilter != "all" && !strings.EqualFold(e.Source, srcFilter) {
				continue
			}
			if alertLevelRank(e.Level) < minRank {
				continue
			}
			if !re.MatchString(e.Message) && !re.MatchString(e.Raw) && (e.Details == "" || !re.MatchString(e.Details)) {
				continue
			}
			logAlertCooldownMu.Lock()
			last := logAlertLastFired[rule.ID]
			if !last.IsZero() && now.Sub(last) < cooldown {
				logAlertCooldownMu.Unlock()
				break
			}
			logAlertLastFired[rule.ID] = now
			logAlertCooldownMu.Unlock()
			out = append(out, LogAlertMatch{
				RuleID:   rule.ID,
				RuleName: rule.Name,
				Source:   e.Source,
				Level:    e.Level,
				Message:  store.Redact(e.Message),
				TS:       e.TS,
			})
			break
		}
	}
	return out
}

// ExportLogs filters the session log index (falling back to the ring buffer) BEFORE applying
// limits, enforces byte caps, and serializes matches as redacted JSONL, formula-neutralized CSV, or plain log text.
func (api *LogsAPI) ExportLogs(opts logs.QueryV2Options, format string) (string, error) {
	buf, _, err := api.m.state()
	if err != nil {
		return "", err
	}
	filterOpts := opts
	if filterOpts.Limit <= 0 {
		filterOpts.Limit = 5000
	}
	var entries []logs.Entry
	api.m.mu.RLock()
	idx := api.m.idx
	api.m.mu.RUnlock()
	if idx != nil {
		// QueryV2 filters every record in SessionIndex before truncating to Limit.
		entries, err = idx.QueryV2(filterOpts)
		if err != nil {
			return "", err
		}
	} else if buf != nil {
		entries = buf.Query("all", "all", "", 2000)
	}
	data, _, err := logs.ExportFiltered(entries, filterOpts, format)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// ExportFileLogs tails one or more confined log files, applies QueryV2 filtering before limiting,
// and serializes matches as redacted JSONL, formula-neutralized CSV, or plain log text.
func (api *LogsAPI) ExportFileLogs(paths []string, parserName string, maxLines int, opts logs.QueryV2Options, format string) (string, error) {
	if len(paths) == 0 {
		return "", fmt.Errorf("at least one log file path is required")
	}
	var entries []logs.Entry
	var err error
	if len(paths) == 1 {
		entries, err = api.TailLogFile(paths[0], parserName, maxLines)
	} else {
		entries, err = api.TailMergedLogFiles(paths, maxLines)
	}
	if err != nil {
		return "", err
	}
	data, _, err := logs.ExportFiltered(entries, opts, format)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// ListLogWatchSet returns persisted tail-watch targets for workspaceKey.
func (api *LogsAPI) ListLogWatchSet(workspaceKey string) ([]store.LogWatchItem, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	if deps.DB == nil || deps.DB.SQL() == nil {
		return []store.LogWatchItem{}, nil
	}
	return deps.DB.ListLogWatchSets(workspaceKey)
}

// SaveLogWatchSet validates every path against allowed log roots and persists the workspace watch set.
func (api *LogsAPI) SaveLogWatchSet(workspaceKey string, items []store.LogWatchItem) error {
	_, deps, err := api.m.state()
	if err != nil {
		return err
	}
	if deps.DB == nil || deps.DB.SQL() == nil {
		return fmt.Errorf("database unavailable")
	}
	wwwRoots := deps.Config().WWWRoots
	cleanItems := make([]store.LogWatchItem, 0, len(items))
	for _, item := range items {
		p := strings.TrimSpace(item.Path)
		if p == "" {
			continue
		}
		clean, verr := validateTailLogPath(p, deps.Paths.LogsDir, wwwRoots)
		if verr != nil {
			return verr
		}
		cleanItems = append(cleanItems, store.LogWatchItem{
			Path:   clean,
			Parser: item.Parser,
		})
	}
	return deps.DB.SaveLogWatchSet(workspaceKey, cleanItems)
}
