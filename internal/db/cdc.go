package db

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/store"
)

const (
	maxCDCEvents        = 500
	maxCDCSnapshotRows  = 5000
	defaultCDCPollMs    = 1000
	minCDCPollMs        = 100
	maxCDCPollMs        = 60000
	defaultCDCBatchSize = 200
)

// CDCSourceSpec configures an opt-in pure-Go local change-data-capture poller (zero external CDC deps).
type CDCSourceSpec struct {
	SessionID      string `json:"sessionId"`
	Engine         string `json:"engine"` // sqlite | postgres | mysql | mariadb | mssql | redis
	Table          string `json:"table"`
	PKColumn       string `json:"pkColumn,omitempty"`
	CursorColumn   string `json:"cursorColumn,omitempty"`
	PollIntervalMs int    `json:"pollIntervalMs,omitempty"`
	MaxBatch       int    `json:"maxBatch,omitempty"`
	RedactSecrets  *bool  `json:"redactSecrets,omitempty"` // nil defaults to true
	StreamKey      string `json:"streamKey,omitempty"`     // Redis XREAD stream key
}

// CDCEvent represents one normalized insert, update, delete, snapshot, or stream event.
type CDCEvent struct {
	ID           string         `json:"id"`
	Seq          uint64         `json:"seq"`
	Engine       string         `json:"engine"`
	Table        string         `json:"table"`
	Op           string         `json:"op"` // snapshot | insert | update | delete | stream
	PK           string         `json:"pk,omitempty"`
	Row          map[string]any `json:"row,omitempty"`
	Before       map[string]any `json:"before,omitempty"`
	CapturedAtMs int64          `json:"capturedAtMs"`
	Source       string         `json:"source"` // sqlite_data_version | sql_poll | redis_stream
}

// CDCStatus reports the current state and counters for a CDC feed.
type CDCStatus struct {
	SessionID      string `json:"sessionId"`
	Running        bool   `json:"running"`
	Engine         string `json:"engine"`
	Table          string `json:"table"`
	Source         string `json:"source"`
	Mode           string `json:"mode,omitempty"`
	FallbackReason string `json:"fallbackReason,omitempty"`
	ViaDaemon      bool   `json:"viaDaemon,omitempty"`
	LastVersion    int64  `json:"lastVersion"`
	LastCursor     string `json:"lastCursor,omitempty"`
	EventCount     uint64 `json:"eventCount"`
	Buffered       int    `json:"buffered"`
	DroppedCount   uint64 `json:"droppedCount"`
	Truncated      bool   `json:"truncated,omitempty"`
	LastPollAtMs   int64  `json:"lastPollAtMs,omitempty"`
	LastError      string `json:"lastError,omitempty"`
}

// CDCRedisHook lets redisx stream or keyspace adapters plug into CDCFeed without circular package imports.
type CDCRedisHook interface {
	ReadStream(ctx context.Context, streamKey, lastID string, count int64) (events []CDCEvent, nextID string, err error)
}

type cdcRowSnapshot struct {
	hash string
	row  map[string]any
}

// CDCFeed polls a SQL database table (via SQLite PRAGMA data_version + PK delta or safe RO SQL polling)
// or an injected Redis stream hook, retaining a bounded ring of redacted CDCEvents.
type CDCFeed struct {
	mu            sync.Mutex
	spec          CDCSourceSpec
	handle        *sql.DB
	redisHook     CDCRedisHook
	running       bool
	cancel        context.CancelFunc
	done          chan struct{}
	seq           uint64
	dropped       uint64
	events        []CDCEvent
	initialized   bool
	lastDataVer   int64
	lastCursor    string
	lastCursorVal any
	rowCache      map[string]cdcRowSnapshot
	truncated     bool
	lastPollAtMs  int64
	lastError     string
}

// AcquireHandle exposes pooled *sql.DB acquisition for local CDC feeds.
func (m *Manager) AcquireHandle(conn store.DBConnection, password string) (*sql.DB, func(), error) {
	handle, release, err := m.acquire(conn, password)
	if err != nil {
		return nil, nil, scrubErrSecret(err, password)
	}
	return handle, release, nil
}

// NewCDCFeed creates an opt-in local CDC feed over handle (SQL) or hook (Redis stream adapter).
func NewCDCFeed(spec CDCSourceSpec, handle *sql.DB, hook CDCRedisHook) (*CDCFeed, error) {
	eng := strings.ToLower(strings.TrimSpace(spec.Engine))
	switch eng {
	case "sqlite", "postgres", "mysql", "mariadb", "mssql":
		if handle == nil {
			return nil, fmt.Errorf("database handle is required for %s CDC", eng)
		}
		if _, err := quoteTableIdent(eng, strings.TrimSpace(spec.Table)); err != nil {
			return nil, fmt.Errorf("invalid CDC table %q: %w", spec.Table, err)
		}
		if pk := strings.TrimSpace(spec.PKColumn); pk != "" {
			if _, err := quoteIdent(eng, pk); err != nil {
				return nil, fmt.Errorf("invalid CDC primary key column %q: %w", pk, err)
			}
		}
		if cur := strings.TrimSpace(spec.CursorColumn); cur != "" {
			if _, err := quoteIdent(eng, cur); err != nil {
				return nil, fmt.Errorf("invalid CDC cursor column %q: %w", cur, err)
			}
		}
	case "redis":
		if hook == nil {
			return nil, fmt.Errorf("redis CDC hook is required for redis stream adapter")
		}
		if strings.TrimSpace(spec.StreamKey) == "" && strings.TrimSpace(spec.Table) == "" {
			return nil, fmt.Errorf("redis stream key is required for CDC")
		}
		if strings.TrimSpace(spec.StreamKey) == "" {
			spec.StreamKey = strings.TrimSpace(spec.Table)
		}
	default:
		return nil, fmt.Errorf("unsupported CDC engine %q", spec.Engine)
	}
	spec.Engine = eng
	spec.Table = strings.TrimSpace(spec.Table)
	spec.PKColumn = strings.TrimSpace(spec.PKColumn)
	spec.CursorColumn = strings.TrimSpace(spec.CursorColumn)
	if strings.TrimSpace(spec.SessionID) == "" {
		spec.SessionID = fmt.Sprintf("cdc-%s-%d", eng, time.Now().UnixMilli())
	}
	if spec.PollIntervalMs <= 0 {
		spec.PollIntervalMs = defaultCDCPollMs
	}
	if spec.PollIntervalMs < minCDCPollMs {
		spec.PollIntervalMs = minCDCPollMs
	}
	if spec.PollIntervalMs > maxCDCPollMs {
		spec.PollIntervalMs = maxCDCPollMs
	}
	if spec.MaxBatch <= 0 || spec.MaxBatch > maxCDCSnapshotRows {
		spec.MaxBatch = defaultCDCBatchSize
	}
	return &CDCFeed{
		spec:      spec,
		handle:    handle,
		redisHook: hook,
		rowCache:  make(map[string]cdcRowSnapshot),
	}, nil
}

func (f *CDCFeed) shouldRedact() bool {
	return f.spec.RedactSecrets == nil || *f.spec.RedactSecrets
}

func (f *CDCFeed) sourceName() string {
	switch f.spec.Engine {
	case "sqlite":
		return "sqlite_data_version"
	case "redis":
		return "redis_stream"
	default:
		return "sql_poll"
	}
}

// Start launches background polling until Stop is called or parentCtx is cancelled.
func (f *CDCFeed) Start(parentCtx context.Context) error {
	f.mu.Lock()
	if f.running {
		f.mu.Unlock()
		return nil
	}
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithCancel(parentCtx)
	done := make(chan struct{})
	f.cancel = cancel
	f.done = done
	f.running = true
	interval := time.Duration(f.spec.PollIntervalMs) * time.Millisecond
	f.mu.Unlock()

	go func() {
		defer close(done)
		defer func() {
			f.mu.Lock()
			f.running = false
			f.mu.Unlock()
		}()
		_, _ = f.PollOnce(ctx)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				_, _ = f.PollOnce(ctx)
			}
		}
	}()
	return nil
}

// Stop stops background polling and waits briefly for the worker goroutine to exit.
func (f *CDCFeed) Stop() {
	f.mu.Lock()
	cancel := f.cancel
	done := f.done
	f.cancel = nil
	f.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
	}
}

// Status returns a snapshot of the CDC feed counters and health.
func (f *CDCFeed) Status() CDCStatus {
	f.mu.Lock()
	defer f.mu.Unlock()
	return CDCStatus{
		SessionID:    f.spec.SessionID,
		Running:      f.running,
		Engine:       f.spec.Engine,
		Table:        f.spec.Table,
		Source:       f.sourceName(),
		Mode:         string(CDCModePoll),
		LastVersion:  f.lastDataVer,
		LastCursor:   f.lastCursor,
		EventCount:   f.seq,
		Buffered:     len(f.events),
		DroppedCount: f.dropped,
		Truncated:    f.truncated,
		LastPollAtMs: f.lastPollAtMs,
		LastError:    f.lastError,
	}
}

// EventsSince returns buffered CDC events with Seq > sinceSeq (oldest first), capped at limit.
func (f *CDCFeed) EventsSince(sinceSeq uint64, limit int) []CDCEvent {
	f.mu.Lock()
	defer f.mu.Unlock()
	if limit <= 0 || limit > maxCDCEvents {
		limit = maxCDCEvents
	}
	out := make([]CDCEvent, 0)
	for _, ev := range f.events {
		if ev.Seq > sinceSeq {
			out = append(out, ev)
			if len(out) >= limit {
				break
			}
		}
	}
	return out
}

func (f *CDCFeed) appendLocked(ev CDCEvent) CDCEvent {
	f.seq++
	ev.Seq = f.seq
	if ev.ID == "" {
		ev.ID = fmt.Sprintf("%s-%d", f.spec.SessionID, ev.Seq)
	}
	if ev.CapturedAtMs <= 0 {
		ev.CapturedAtMs = time.Now().UnixMilli()
	}
	if ev.Engine == "" {
		ev.Engine = f.spec.Engine
	}
	if ev.Table == "" {
		ev.Table = f.spec.Table
	}
	if ev.Source == "" {
		ev.Source = f.sourceName()
	}
	f.events = append(f.events, ev)
	if len(f.events) > maxCDCEvents {
		overflow := len(f.events) - maxCDCEvents
		if overflow > 0 {
			f.dropped += uint64(overflow)
		}
		copy(f.events, f.events[overflow:])
		f.events = f.events[:maxCDCEvents]
	}
	return ev
}

// PollOnce executes one bounded read-only CDC poll cycle and returns newly detected events.
func (f *CDCFeed) PollOnce(ctx context.Context) ([]CDCEvent, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	now := time.Now().UnixMilli()
	var (
		newEvents []CDCEvent
		err       error
	)
	switch f.spec.Engine {
	case "redis":
		newEvents, err = f.pollRedisStream(ctx)
	case "sqlite":
		newEvents, err = f.pollSQLiteDelta(ctx, now)
	default:
		newEvents, err = f.pollSQLFallback(ctx, now)
	}
	f.mu.Lock()
	f.lastPollAtMs = now
	if err != nil {
		f.lastError = store.Redact(err.Error())
	} else {
		f.lastError = ""
	}
	f.mu.Unlock()
	return newEvents, err
}

func (f *CDCFeed) pollRedisStream(ctx context.Context) ([]CDCEvent, error) {
	f.mu.Lock()
	cursor := f.lastCursor
	if cursor == "" {
		cursor = "0-0"
	}
	batch := int64(f.spec.MaxBatch)
	streamKey := f.spec.StreamKey
	hook := f.redisHook
	f.mu.Unlock()

	rawEvents, nextID, err := hook.ReadStream(ctx, streamKey, cursor, batch)
	if err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if nextID != "" {
		f.lastCursor = nextID
	}
	out := make([]CDCEvent, 0, len(rawEvents))
	for _, ev := range rawEvents {
		if f.shouldRedact() && ev.Row != nil {
			ev.Row = redactCDCRow(ev.Row)
		}
		if ev.Op == "" {
			ev.Op = "stream"
		}
		out = append(out, f.appendLocked(ev))
	}
	return out, nil
}

func (f *CDCFeed) pollSQLiteDelta(ctx context.Context, now int64) ([]CDCEvent, error) {
	var dataVer int64
	if err := f.handle.QueryRowContext(ctx, `PRAGMA data_version`).Scan(&dataVer); err != nil {
		return nil, fmt.Errorf("read sqlite data_version: %w", err)
	}
	f.mu.Lock()
	prevInit := f.initialized
	prevVer := f.lastDataVer
	f.mu.Unlock()
	if prevInit && dataVer == prevVer {
		return nil, nil
	}

	events, err := f.diffTableSnapshot(ctx, now, !prevInit)
	if err != nil {
		return nil, err
	}
	f.mu.Lock()
	f.lastDataVer = dataVer
	f.mu.Unlock()
	return events, nil
}

func (f *CDCFeed) pollSQLFallback(ctx context.Context, now int64) ([]CDCEvent, error) {
	if f.spec.CursorColumn == "" {
		f.mu.Lock()
		prevInit := f.initialized
		f.mu.Unlock()
		return f.diffTableSnapshot(ctx, now, !prevInit)
	}
	qTbl, err := quoteTableIdent(f.spec.Engine, f.spec.Table)
	if err != nil {
		return nil, err
	}
	qCur, err := quoteIdent(f.spec.Engine, f.spec.CursorColumn)
	if err != nil {
		return nil, err
	}
	f.mu.Lock()
	cursor := f.lastCursor
	cursorVal := f.lastCursorVal
	f.mu.Unlock()
	hasCursor := cursorVal != nil || cursor != ""
	boundCursor := cursorVal
	if boundCursor == nil && cursor != "" {
		boundCursor = cursor
	}

	var query string
	var args []any
	switch {
	case isMSSQL(f.spec.Engine):
		if !hasCursor {
			query = fmt.Sprintf("SELECT TOP %d * FROM %s ORDER BY %s ASC", f.spec.MaxBatch, qTbl, qCur)
		} else {
			query = fmt.Sprintf("SELECT TOP %d * FROM %s WHERE %s > @p1 ORDER BY %s ASC", f.spec.MaxBatch, qTbl, qCur, qCur)
			args = append(args, boundCursor)
		}
	case f.spec.Engine == "postgres":
		if !hasCursor {
			query = fmt.Sprintf("SELECT * FROM %s ORDER BY %s ASC LIMIT %d", qTbl, qCur, f.spec.MaxBatch)
		} else {
			query = fmt.Sprintf("SELECT * FROM %s WHERE %s > $1 ORDER BY %s ASC LIMIT %d", qTbl, qCur, qCur, f.spec.MaxBatch)
			args = append(args, boundCursor)
		}
	default:
		if !hasCursor {
			query = fmt.Sprintf("SELECT * FROM %s ORDER BY %s ASC LIMIT %d", qTbl, qCur, f.spec.MaxBatch)
		} else {
			query = fmt.Sprintf("SELECT * FROM %s WHERE %s > ? ORDER BY %s ASC LIMIT %d", qTbl, qCur, qCur, f.spec.MaxBatch)
			args = append(args, boundCursor)
		}
	}
	if err := ValidateQuery(query, true, true); err != nil {
		return nil, err
	}
	rows, err := f.handle.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]CDCEvent, 0)
	for rows.Next() {
		rowMap, err := scanCDCRowMap(rows, cols)
		if err != nil {
			return out, err
		}
		if v, ok := rowMap[f.spec.CursorColumn]; ok && v != nil {
			f.lastCursorVal = v
			f.lastCursor = fmt.Sprint(v)
		}
		pk := ""
		if f.spec.PKColumn != "" {
			if pv, ok := rowMap[f.spec.PKColumn]; ok && pv != nil {
				pk = fmt.Sprint(pv)
			}
		}
		if f.shouldRedact() {
			rowMap = redactCDCRow(rowMap)
		}
		op := "insert"
		if !f.initialized {
			op = "snapshot"
		}
		out = append(out, f.appendLocked(CDCEvent{
			Op:           op,
			PK:           pk,
			Row:          rowMap,
			CapturedAtMs: now,
		}))
	}
	f.initialized = true
	return out, rows.Err()
}

func (f *CDCFeed) diffTableSnapshot(ctx context.Context, now int64, isInitial bool) ([]CDCEvent, error) {
	qTbl, err := quoteTableIdent(f.spec.Engine, f.spec.Table)
	if err != nil {
		return nil, err
	}
	limit := min(f.spec.MaxBatch, maxCDCSnapshotRows)
	orderClause := ""
	if f.spec.PKColumn != "" {
		qPK, err := quoteIdent(f.spec.Engine, f.spec.PKColumn)
		if err != nil {
			return nil, err
		}
		orderClause = " ORDER BY " + qPK + " ASC"
	}
	var query string
	if isMSSQL(f.spec.Engine) {
		query = fmt.Sprintf("SELECT TOP %d * FROM %s%s", limit+1, qTbl, orderClause)
	} else {
		query = fmt.Sprintf("SELECT * FROM %s%s LIMIT %d", qTbl, orderClause, limit+1)
	}
	if err := ValidateQuery(query, true, true); err != nil {
		return nil, err
	}
	rows, err := f.handle.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	current := make(map[string]cdcRowSnapshot)
	idx := 0
	truncated := false
	for rows.Next() {
		if idx >= limit {
			truncated = true
			break
		}
		rowMap, err := scanCDCRowMap(rows, cols)
		if err != nil {
			return nil, err
		}
		pk := strconv.Itoa(idx)
		if f.spec.PKColumn != "" {
			if pv, ok := rowMap[f.spec.PKColumn]; ok && pv != nil {
				pk = fmt.Sprint(pv)
			}
		} else if len(cols) > 0 {
			if pv, ok := rowMap[cols[0]]; ok && pv != nil {
				pk = fmt.Sprint(pv)
			}
		}
		rawHash := hashCDCRow(rowMap)
		if f.shouldRedact() {
			rowMap = redactCDCRow(rowMap)
		}
		current[pk] = cdcRowSnapshot{hash: rawHash, row: rowMap}
		idx++
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	curPKs := make([]string, 0, len(current))
	for pk := range current {
		curPKs = append(curPKs, pk)
	}
	sort.Strings(curPKs)

	f.mu.Lock()
	defer f.mu.Unlock()
	f.truncated = truncated
	out := make([]CDCEvent, 0)
	if isInitial {
		for _, pk := range curPKs {
			cur := current[pk]
			out = append(out, f.appendLocked(CDCEvent{Op: "snapshot", PK: pk, Row: cur.row, CapturedAtMs: now}))
		}
		f.rowCache = current
		f.initialized = true
		return out, nil
	}
	for _, pk := range curPKs {
		cur := current[pk]
		prev, existed := f.rowCache[pk]
		if !existed {
			out = append(out, f.appendLocked(CDCEvent{Op: "insert", PK: pk, Row: cur.row, CapturedAtMs: now}))
		} else if prev.hash != cur.hash {
			out = append(out, f.appendLocked(CDCEvent{Op: "update", PK: pk, Before: prev.row, Row: cur.row, CapturedAtMs: now}))
		}
	}
	delPKs := make([]string, 0)
	for pk := range f.rowCache {
		if _, exists := current[pk]; !exists {
			delPKs = append(delPKs, pk)
		}
	}
	sort.Strings(delPKs)
	for _, pk := range delPKs {
		prev := f.rowCache[pk]
		out = append(out, f.appendLocked(CDCEvent{Op: "delete", PK: pk, Before: prev.row, CapturedAtMs: now}))
	}
	f.rowCache = current
	return out, nil
}

func scanCDCRowMap(rows *sql.Rows, cols []string) (map[string]any, error) {
	vals := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	if err := rows.Scan(ptrs...); err != nil {
		return nil, err
	}
	m := make(map[string]any, len(cols))
	for i, c := range cols {
		if b, ok := vals[i].([]byte); ok {
			m[c] = string(b)
		} else {
			m[c] = vals[i]
		}
	}
	return m, nil
}

func hashCDCRow(row map[string]any) string {
	b, _ := json.Marshal(row)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:12])
}

var cdcSecretKeyParts = []string{
	"password", "passwd", "pwd", "secret", "token",
	"api_key", "apikey", "access_key", "accesskey",
	"private_key", "privatekey", "client_secret",
	"authorization", "auth_token", "authtoken",
	"bearer", "cookie", "credential", "session_id",
	"sessionid", "jwt", "dsn", "connection_string",
	"ssn", "refresh_token", "id_token",
}

func isCDCSecretKey(key string) bool {
	low := strings.ToLower(key)
	for _, part := range cdcSecretKeyParts {
		if strings.Contains(low, part) {
			return true
		}
	}
	return false
}

func redactCDCRow(row map[string]any) map[string]any {
	out := make(map[string]any, len(row))
	for k, v := range row {
		if isCDCSecretKey(k) {
			out[k] = "[REDACTED]"
			continue
		}
		if s, ok := v.(string); ok {
			out[k] = store.Redact(s)
		} else {
			out[k] = v
		}
	}
	return out
}
