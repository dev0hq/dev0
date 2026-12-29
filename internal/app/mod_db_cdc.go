package app

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/db"
)

const maxActiveCDCSessions = 16

// DBCDCStartRequest configures an opt-in local CDC polling session over an existing DB connection
// or an injected Redis stream hook (when StreamKey is set).
type DBCDCStartRequest struct {
	SessionID      string `json:"sessionId,omitempty"`
	ConnID         string `json:"connId"`
	Table          string `json:"table"`
	StreamKey      string `json:"streamKey,omitempty"`
	PKColumn       string `json:"pkColumn,omitempty"`
	CursorColumn   string `json:"cursorColumn,omitempty"`
	PollIntervalMs int    `json:"pollIntervalMs,omitempty"`
	MaxBatch       int    `json:"maxBatch,omitempty"`
	RedactSecrets  *bool  `json:"redactSecrets,omitempty"` // nil defaults to true
}

// DBCDCPollResult bundles newly observed CDC events and the latest feed status.
type DBCDCPollResult struct {
	Events []db.CDCEvent `json:"events"`
	Status db.CDCStatus  `json:"status"`
}

type cdcSessionEntry struct {
	feed    *db.CDCFeed
	release func()
}

type cdcSessionRegistry struct {
	mu        sync.Mutex
	sessions  map[string]*cdcSessionEntry
	redisHook db.CDCRedisHook
}

var dbCDCSessions sync.Map // map[*DBModule]*cdcSessionRegistry

func (m *DBModule) cdcRegistry() *cdcSessionRegistry {
	if v, ok := dbCDCSessions.Load(m); ok {
		return v.(*cdcSessionRegistry)
	}
	fresh := &cdcSessionRegistry{sessions: make(map[string]*cdcSessionEntry)}
	actual, _ := dbCDCSessions.LoadOrStore(m, fresh)
	return actual.(*cdcSessionRegistry)
}

// RegisterDBCDCRedisHook installs an optional Redis stream adapter for CDC sessions on m.
func RegisterDBCDCRedisHook(m *DBModule, hook db.CDCRedisHook) {
	reg := m.cdcRegistry()
	reg.mu.Lock()
	reg.redisHook = hook
	reg.mu.Unlock()
}

// CleanupDBCDCSessions stops and releases all active CDC polling sessions for m.
// Called by DBModule.Close().
func CleanupDBCDCSessions(m *DBModule) {
	v, ok := dbCDCSessions.LoadAndDelete(m)
	if !ok {
		return
	}
	reg := v.(*cdcSessionRegistry)
	reg.mu.Lock()
	entries := make([]*cdcSessionEntry, 0, len(reg.sessions))
	for k, entry := range reg.sessions {
		if entry != nil {
			entries = append(entries, entry)
		}
		delete(reg.sessions, k)
	}
	reg.redisHook = nil
	reg.mu.Unlock()
	for _, entry := range entries {
		entry.feed.Stop()
		if entry.release != nil {
			entry.release()
		}
	}
}

func stopCDCEntry(entry *cdcSessionEntry) {
	if entry == nil {
		return
	}
	entry.feed.Stop()
	if entry.release != nil {
		entry.release()
	}
}

// StartDBCDCSession starts an opt-in pure-Go local CDC watcher (SQLite PRAGMA data_version delta,
// safe RO SQL polling fallback, or injected Redis stream hook) against connID or streamKey.
func (api *DBAPI) StartDBCDCSession(req DBCDCStartRequest) (db.CDCStatus, error) {
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return db.CDCStatus{}, err
	}
	reg := api.m.cdcRegistry()
	redact := true
	if req.RedactSecrets != nil {
		redact = *req.RedactSecrets
	}
	streamKey := strings.TrimSpace(req.StreamKey)
	var (
		handle  *sql.DB
		release func()
		engine  string
		hook    db.CDCRedisHook
		sid     = strings.TrimSpace(req.SessionID)
	)
	if streamKey != "" {
		reg.mu.Lock()
		hook = reg.redisHook
		reg.mu.Unlock()
		if hook == nil {
			return db.CDCStatus{}, fmt.Errorf("redis CDC hook is not configured")
		}
		engine = "redis"
		if sid == "" {
			sid = fmt.Sprintf("cdc-redis-%d", time.Now().UnixMilli())
		}
	} else {
		cid := strings.TrimSpace(req.ConnID)
		if cid == "" {
			return db.CDCStatus{}, fmt.Errorf("connection id is required")
		}
		conn, pw, err := deps.ResolveConn(cid)
		if err != nil {
			return db.CDCStatus{}, err
		}
		handle, release, err = sqlMgr.AcquireHandle(conn, pw)
		if err != nil {
			return db.CDCStatus{}, err
		}
		engine = conn.Engine
		if sid == "" {
			sid = fmt.Sprintf("cdc-%s-%d", cid, time.Now().UnixMilli())
		}
	}
	spec := db.CDCSourceSpec{
		SessionID:      sid,
		Engine:         engine,
		Table:          req.Table,
		StreamKey:      streamKey,
		PKColumn:       req.PKColumn,
		CursorColumn:   req.CursorColumn,
		PollIntervalMs: req.PollIntervalMs,
		MaxBatch:       req.MaxBatch,
		RedactSecrets:  &redact,
	}
	feed, err := db.NewCDCFeed(spec, handle, hook)
	if err != nil {
		if release != nil {
			release()
		}
		return db.CDCStatus{}, err
	}
	reg.mu.Lock()
	old, replacing := reg.sessions[sid]
	if !replacing && len(reg.sessions) >= maxActiveCDCSessions {
		reg.mu.Unlock()
		if release != nil {
			release()
		}
		return db.CDCStatus{}, fmt.Errorf("maximum active CDC sessions reached (%d)", maxActiveCDCSessions)
	}
	entry := &cdcSessionEntry{feed: feed, release: release}
	reg.sessions[sid] = entry
	reg.mu.Unlock()

	if old != nil {
		stopCDCEntry(old)
	}
	parentCtx := deps.StopCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	if err := feed.Start(parentCtx); err != nil {
		reg.mu.Lock()
		if reg.sessions[sid] == entry {
			delete(reg.sessions, sid)
		}
		reg.mu.Unlock()
		if release != nil {
			release()
		}
		return db.CDCStatus{}, err
	}
	return feed.Status(), nil
}

// StopDBCDCSession stops and releases an active CDC polling session.
func (api *DBAPI) StopDBCDCSession(sessionID string) error {
	if _, _, err := api.m.state(); err != nil {
		return err
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return fmt.Errorf("session id is required")
	}
	reg := api.m.cdcRegistry()
	reg.mu.Lock()
	entry, ok := reg.sessions[sid]
	if ok {
		delete(reg.sessions, sid)
	}
	reg.mu.Unlock()
	if !ok {
		return fmt.Errorf("CDC session %q not found", sid)
	}
	stopCDCEntry(entry)
	return nil
}

// PollDBCDCSession runs an immediate poll cycle for sessionID and returns new events plus status.
func (api *DBAPI) PollDBCDCSession(sessionID string) (DBCDCPollResult, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return DBCDCPollResult{}, err
	}
	sid := strings.TrimSpace(sessionID)
	reg := api.m.cdcRegistry()
	reg.mu.Lock()
	entry, ok := reg.sessions[sid]
	reg.mu.Unlock()
	if !ok {
		return DBCDCPollResult{}, fmt.Errorf("CDC session %q not found", sessionID)
	}
	parentCtx := deps.StopCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(parentCtx, 10*time.Second)
	defer cancel()
	evs, err := entry.feed.PollOnce(ctx)
	return DBCDCPollResult{Events: evs, Status: entry.feed.Status()}, err
}

// ListDBCDCEvents returns buffered CDC events with Seq > sinceSeq for sessionID.
func (api *DBAPI) ListDBCDCEvents(sessionID string, sinceSeq uint64, limit int) ([]db.CDCEvent, error) {
	if _, _, err := api.m.state(); err != nil {
		return nil, err
	}
	sid := strings.TrimSpace(sessionID)
	reg := api.m.cdcRegistry()
	reg.mu.Lock()
	entry, ok := reg.sessions[sid]
	reg.mu.Unlock()
	if !ok {
		return nil, fmt.Errorf("CDC session %q not found", sessionID)
	}
	return entry.feed.EventsSince(sinceSeq, limit), nil
}

// ListDBCDCSessions returns status snapshots for all active CDC sessions.
func (api *DBAPI) ListDBCDCSessions() []db.CDCStatus {
	if _, _, err := api.m.state(); err != nil {
		return []db.CDCStatus{}
	}
	reg := api.m.cdcRegistry()
	reg.mu.Lock()
	entries := make([]*cdcSessionEntry, 0, len(reg.sessions))
	for _, entry := range reg.sessions {
		if entry != nil {
			entries = append(entries, entry)
		}
	}
	reg.mu.Unlock()
	out := make([]db.CDCStatus, 0, len(entries))
	for _, entry := range entries {
		out = append(out, entry.feed.Status())
	}
	return out
}
