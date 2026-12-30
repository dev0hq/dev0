package app

import (
	"context"
	"strings"

	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/store"
)

type daemonQueryCancel struct {
	ep     string
	cancel context.CancelFunc
}

func (m *DBModule) daemonDataPlaneEndpoint(deps Deps) (string, bool) {
	if deps.InProcess || deps.Config == nil || !DaemonOwnDataPlane(deps.Config().Daemon) {
		return "", false
	}
	return m.brokerEndpoint(), true
}

func (m *DBModule) trackDaemonCancel(queryID, ep string, cancel context.CancelFunc) {
	id := strings.TrimSpace(queryID)
	if id == "" || cancel == nil {
		return
	}
	m.mu.Lock()
	if m.daemonCancels == nil {
		m.daemonCancels = make(map[string]daemonQueryCancel)
	}
	prev := m.daemonCancels[id]
	m.daemonCancels[id] = daemonQueryCancel{ep: ep, cancel: cancel}
	m.mu.Unlock()
	if prev.cancel != nil {
		prev.cancel()
	}
}

func (m *DBModule) untrackDaemonCancel(queryID string) {
	id := strings.TrimSpace(queryID)
	if id == "" {
		return
	}
	m.mu.Lock()
	delete(m.daemonCancels, id)
	m.mu.Unlock()
}

func (m *DBModule) cancelDaemonQuery(queryID string) {
	id := strings.TrimSpace(queryID)
	if id == "" {
		return
	}
	m.mu.Lock()
	entry, ok := m.daemonCancels[id]
	delete(m.daemonCancels, id)
	m.mu.Unlock()
	if ok && entry.cancel != nil {
		entry.cancel()
		go func(ep, qid string) {
			ctx, cancel := context.WithTimeout(context.Background(), daemon.DefaultDialTimeout)
			defer cancel()
			_, _ = CancelDaemonDataPlaneStream(ctx, ep, qid)
		}(entry.ep, id)
	}
}

func convertDataPlaneSQLResult(r daemon.DataPlaneSQLQueryResult, executedSQL string) db.QueryResult {
	out := db.QueryResult{
		Columns:      r.Columns,
		Rows:         r.Rows,
		RowCount:     r.RowCount,
		AffectedRows: r.AffectedRows,
		DurationMs:   r.DurationMs,
		ExecutedSQL:  executedSQL,
		Truncated:    r.Truncated,
		Warning:      r.Warning,
	}
	if len(r.ResultSets) > 0 {
		out.ResultSets = make([]db.QueryResultSet, 0, len(r.ResultSets))
		for _, rs := range r.ResultSets {
			out.ResultSets = append(out.ResultSets, db.QueryResultSet{
				Columns:   rs.Columns,
				Rows:      rs.Rows,
				RowCount:  rs.RowCount,
				Truncated: rs.Truncated,
				Warning:   rs.Warning,
			})
		}
	}
	return out
}

// runDBQuery executes a SQL query via dev0d's shared DBPoolBroker v3 when daemon.ownDataPlane
// is enabled and reachable (and no in-process pinned transaction is active on connID),
// otherwise falling back cleanly to the in-process db.Manager.
// It returns viaDaemon=true when dev0d executed the query so callers avoid duplicate remote telemetry.
func (m *DBModule) runDBQuery(
	deps Deps,
	sqlMgr *db.Manager,
	queryID string,
	conn store.DBConnection,
	password string,
	sqlText string,
	limit, offset, timeoutSec int,
) (res db.QueryResult, viaDaemon bool, err error) {
	safeMode := false
	if deps.Config != nil {
		safeMode = deps.Config().SafeModeDefault
	}
	if ep, ok := m.daemonDataPlaneEndpoint(deps); ok && !sqlMgr.GetTxStatus(conn.ID).Active {
		parentCtx := nonNilContext(deps.StopCtx)
		qCtx, qCancel := context.WithTimeout(parentCtx, db.NormalizeQueryTimeout(timeoutSec))
		if strings.TrimSpace(queryID) != "" {
			m.trackDaemonCancel(queryID, ep, qCancel)
			defer m.untrackDaemonCancel(queryID)
		}
		defer qCancel()

		sm := safeMode
		req := daemon.DataPlaneSQLQueryRequest{
			ConnID:     conn.ID,
			Database:   conn.DatabaseName,
			SQL:        sqlText,
			SafeMode:   &sm,
			Limit:      limit,
			Offset:     offset,
			TimeoutSec: timeoutSec,
			ConsumerID: "gui",
			StreamID:   strings.TrimSpace(queryID),
		}
		dpRes, dpErr := ExecDaemonSQLQuery(qCtx, ep, req)
		if dpErr == nil {
			execSQL := db.InjectPaginationForEngine(conn.Engine, sqlText, limit, offset)
			return convertDataPlaneSQLResult(dpRes, execSQL), true, nil
		}
		if !shouldFallbackDataPlaneErr(dpErr) {
			return db.QueryResult{}, true, dpErr
		}
	}
	if timeoutSec > 0 {
		res, err = sqlMgr.RunQueryWithTimeout(queryID, conn, password, sqlText, safeMode, limit, offset, timeoutSec)
	} else {
		res, err = sqlMgr.RunQuery(queryID, conn, password, sqlText, safeMode, limit, offset)
	}
	return res, false, err
}

func (m *DBModule) closeDaemonCancels() {
	m.mu.Lock()
	cancels := make([]daemonQueryCancel, 0, len(m.daemonCancels))
	for _, c := range m.daemonCancels {
		cancels = append(cancels, c)
	}
	clear(m.daemonCancels)
	m.mu.Unlock()
	for _, c := range cancels {
		if c.cancel != nil {
			c.cancel()
		}
	}
}
