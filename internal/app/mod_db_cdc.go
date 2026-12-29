package app

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/db"
)

// DBCDCStartRequest configures an opt-in local CDC polling session over an existing DB connection.
type DBCDCStartRequest struct {
	SessionID      string `json:"sessionId,omitempty"`
	ConnID         string `json:"connId"`
	Table          string `json:"table"`
	PKColumn       string `json:"pkColumn,omitempty"`
	CursorColumn   string `json:"cursorColumn,omitempty"`
	PollIntervalMs int    `json:"pollIntervalMs,omitempty"`
	MaxBatch       int    `json:"maxBatch,omitempty"`
	RedactSecrets  bool   `json:"redactSecrets"`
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

var dbCDCSessions sync.Map // map[*DBModule]*sync.Map[sessionID]*cdcSessionEntry

func (m *DBModule) cdcMap() *sync.Map {
	if v, ok := dbCDCSessions.Load(m); ok {
		return v.(*sync.Map)
	}
	fresh := &sync.Map{}
	actual, _ := dbCDCSessions.LoadOrStore(m, fresh)
	return actual.(*sync.Map)
}

// CleanupDBCDCSessions stops and releases all active CDC polling sessions for m.
// Called by DBModule.Close() (wiring note provided for integrator).
func CleanupDBCDCSessions(m *DBModule) {
	if v, ok := dbCDCSessions.LoadAndDelete(m); ok {
		sm := v.(*sync.Map)
		sm.Range(func(k, val any) bool {
			if entry, ok := val.(*cdcSessionEntry); ok && entry != nil {
				entry.feed.Stop()
				if entry.release != nil {
					entry.release()
				}
			}
			sm.Delete(k)
			return true
		})
	}
}

// StartDBCDCSession starts an opt-in pure-Go local CDC watcher (SQLite PRAGMA data_version delta
// or safe RO SQL polling fallback) against connID.
func (api *DBAPI) StartDBCDCSession(req DBCDCStartRequest) (db.CDCStatus, error) {
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return db.CDCStatus{}, err
	}
	cid := strings.TrimSpace(req.ConnID)
	if cid == "" {
		return db.CDCStatus{}, fmt.Errorf("connection id is required")
	}
	conn, pw, err := deps.ResolveConn(cid)
	if err != nil {
		return db.CDCStatus{}, err
	}
	handle, release, err := sqlMgr.AcquireHandle(conn, pw)
	if err != nil {
		return db.CDCStatus{}, err
	}
	sid := strings.TrimSpace(req.SessionID)
	if sid == "" {
		sid = fmt.Sprintf("cdc-%s-%d", cid, time.Now().UnixMilli())
	}
	spec := db.CDCSourceSpec{
		SessionID:      sid,
		Engine:         conn.Engine,
		Table:          req.Table,
		PKColumn:       req.PKColumn,
		CursorColumn:   req.CursorColumn,
		PollIntervalMs: req.PollIntervalMs,
		MaxBatch:       req.MaxBatch,
		RedactSecrets:  req.RedactSecrets,
	}
	feed, err := db.NewCDCFeed(spec, handle, nil)
	if err != nil {
		release()
		return db.CDCStatus{}, err
	}
	sm := api.m.cdcMap()
	if oldVal, loaded := sm.LoadAndDelete(sid); loaded {
		if old, ok := oldVal.(*cdcSessionEntry); ok && old != nil {
			old.feed.Stop()
			if old.release != nil {
				old.release()
			}
		}
	}
	sm.Store(sid, &cdcSessionEntry{feed: feed, release: release})
	parentCtx := deps.StopCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	if err := feed.Start(parentCtx); err != nil {
		sm.Delete(sid)
		release()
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
	sm := api.m.cdcMap()
	v, ok := sm.LoadAndDelete(sid)
	if !ok {
		return fmt.Errorf("CDC session %q not found", sid)
	}
	if entry, ok := v.(*cdcSessionEntry); ok && entry != nil {
		entry.feed.Stop()
		if entry.release != nil {
			entry.release()
		}
	}
	return nil
}

// PollDBCDCSession runs an immediate poll cycle for sessionID and returns new events plus status.
func (api *DBAPI) PollDBCDCSession(sessionID string) (DBCDCPollResult, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return DBCDCPollResult{}, err
	}
	v, ok := api.m.cdcMap().Load(strings.TrimSpace(sessionID))
	if !ok {
		return DBCDCPollResult{}, fmt.Errorf("CDC session %q not found", sessionID)
	}
	entry := v.(*cdcSessionEntry)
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
	v, ok := api.m.cdcMap().Load(strings.TrimSpace(sessionID))
	if !ok {
		return nil, fmt.Errorf("CDC session %q not found", sessionID)
	}
	entry := v.(*cdcSessionEntry)
	return entry.feed.EventsSince(sinceSeq, limit), nil
}

// ListDBCDCSessions returns status snapshots for all active CDC sessions.
func (api *DBAPI) ListDBCDCSessions() []db.CDCStatus {
	if _, _, err := api.m.state(); err != nil {
		return []db.CDCStatus{}
	}
	out := make([]db.CDCStatus, 0)
	api.m.cdcMap().Range(func(_, val any) bool {
		if entry, ok := val.(*cdcSessionEntry); ok && entry != nil {
			out = append(out, entry.feed.Status())
		}
		return true
	})
	return out
}
