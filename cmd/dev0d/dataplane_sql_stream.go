package main

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/db"
)

const (
	dpMaxStreamRows      = 5000
	dpMaxStreamBytes     = 16 << 20 // 16 MiB total result bytes
	dpMaxStreamCellBytes = 64 << 10 // 64 KiB per cell
)

// dpReturnsResultRows reports whether sqlText should run via QueryContext (returning rows)
// rather than ExecContext, matching internal/db/query.go semantics without buffering.
func dpReturnsResultRows(sqlText string) bool {
	var (
		depth     int
		firstVerb string
		cur       strings.Builder
	)
	flush := func() bool {
		if cur.Len() == 0 {
			return false
		}
		tok := strings.ToUpper(cur.String())
		cur.Reset()
		if firstVerb == "" {
			firstVerb = tok
			switch firstVerb {
			case "SELECT", "WITH", "SHOW", "PRAGMA", "EXPLAIN", "VALUES", "TABLE", "DESCRIBE", "DESC":
				return true
			}
		}
		return depth == 0 && tok == "RETURNING"
	}
	for i := 0; i < len(sqlText); i++ {
		ch := sqlText[i]
		// Whitespace
		if ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' {
			if flush() {
				return true
			}
			continue
		}
		// Line comments: -- or #
		if (ch == '-' && i+1 < len(sqlText) && sqlText[i+1] == '-') || ch == '#' {
			if flush() {
				return true
			}
			if nl := strings.IndexByte(sqlText[i:], '\n'); nl >= 0 {
				i += nl
			} else {
				break
			}
			continue
		}
		// Block comments: /* ... */
		if ch == '/' && i+1 < len(sqlText) && sqlText[i+1] == '*' {
			if flush() {
				return true
			}
			if end := strings.Index(sqlText[i+2:], "*/"); end >= 0 {
				i += end + 3
			} else {
				break
			}
			continue
		}
		// Single/double/backtick quoted literals & identifiers
		if ch == '\'' || ch == '"' || ch == '`' {
			if flush() {
				return true
			}
			q := ch
			i++
			for i < len(sqlText) {
				if sqlText[i] == '\\' && q == '\'' && i+1 < len(sqlText) {
					i += 2
					continue
				}
				if sqlText[i] == q {
					if i+1 < len(sqlText) && sqlText[i+1] == q {
						i += 2
						continue
					}
					break
				}
				i++
			}
			continue
		}
		if ch == '(' {
			if flush() {
				return true
			}
			depth++
			continue
		}
		if ch == ')' {
			if flush() {
				return true
			}
			if depth > 0 {
				depth--
			}
			continue
		}
		if ch == ';' {
			if flush() {
				return true
			}
			continue
		}
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '_' {
			cur.WriteByte(ch)
			continue
		}
		if flush() {
			return true
		}
	}
	return flush()
}

func dpNormalizeRow(raw []any, colCount int) ([]any, int) {
	norm := make([]any, colCount)
	rowBytes := 0
	for i := range colCount {
		switch val := raw[i].(type) {
		case []byte:
			if len(val) > dpMaxStreamCellBytes {
				s := string(val[:dpMaxStreamCellBytes]) + "... [truncated]"
				norm[i] = s
				rowBytes += len(s)
			} else {
				s := string(val)
				norm[i] = s
				rowBytes += len(s)
			}
		case string:
			if len(val) > dpMaxStreamCellBytes {
				s := val[:dpMaxStreamCellBytes] + "... [truncated]"
				norm[i] = s
				rowBytes += len(s)
			} else {
				norm[i] = val
				rowBytes += len(val)
			}
		default:
			norm[i] = val
			rowBytes += 16
		}
	}
	return norm, rowBytes
}

// StreamSQL streams query results directly from a sql.Rows cursor in bounded batches,
// pausing rows.Next() whenever send blocks on IPC stream credits and closing the
// cursor immediately on cancellation.
func (e *dev0DataPlaneExecutor) StreamSQL(
	ctx context.Context,
	streamID string,
	req daemon.DataPlaneSQLQueryRequest,
	send func(daemon.DataPlaneSQLStreamChunk) error,
) (daemon.DataPlanePoolMeta, uint64, int64, error) {
	conn, pw, err := e.resolveSQLConn(req.ConnID, req.Database)
	if err != nil {
		return daemon.DataPlanePoolMeta{}, 0, 0, scrubDPErr(err, "")
	}
	meta := dpPoolMeta(conn, "")
	if err := db.ValidateQuery(req.SQL, conn.ReadOnly, safeModeDefault(req.SafeMode)); err != nil {
		return meta, 0, 0, scrubDPErr(err, pw)
	}
	execSQL := db.InjectPaginationForEngine(conn.Engine, req.SQL, req.Limit, req.Offset)

	handle, release, err := e.sqlMgr.AcquireHandle(conn, pw)
	if err != nil {
		return meta, 0, 0, scrubDPErr(err, pw)
	}
	defer release()

	sCtx, cancel := context.WithCancel(ctx)
	e.trackCancel(streamID, cancel)
	defer func() { cancel(); e.untrackCancel(streamID) }()

	qCtx, qCancel := context.WithTimeout(sCtx, db.NormalizeQueryTimeout(req.TimeoutSec))
	defer qCancel()

	start := time.Now()
	if !dpReturnsResultRows(execSQL) {
		res, execErr := handle.ExecContext(qCtx, execSQL)
		if execErr != nil {
			if sCtx.Err() != nil {
				return meta, 0, 0, sCtx.Err()
			}
			return meta, 0, 0, scrubDPErr(execErr, pw)
		}
		affected, _ := res.RowsAffected()
		ch := daemon.DataPlaneSQLStreamChunk{
			StreamID:     streamID,
			Columns:      []string{"affected_rows"},
			Rows:         [][]any{{affected}},
			RowIndex:     0,
			TotalRows:    1,
			AffectedRows: affected,
			DurationMs:   time.Since(start).Milliseconds(),
			Done:         true,
		}
		if err := send(ch); err != nil {
			return meta, 0, 0, err
		}
		return meta, 1, 1, nil
	}

	rows, err := handle.QueryContext(qCtx, execSQL)
	if err != nil {
		if sCtx.Err() != nil {
			return meta, 0, 0, sCtx.Err()
		}
		return meta, 0, 0, scrubDPErr(err, pw)
	}
	defer func() { _ = rows.Close() }()

	cols, err := rows.Columns()
	if err != nil {
		return meta, 0, 0, scrubDPErr(err, pw)
	}
	return streamSQLRows(sCtx, streamID, meta, cols, rows, req.BatchSize, start, pw, send)
}

func streamSQLRows(
	ctx context.Context,
	streamID string,
	meta daemon.DataPlanePoolMeta,
	cols []string,
	rows *sql.Rows,
	requestedBatch int,
	start time.Time,
	secret string,
	send func(daemon.DataPlaneSQLStreamChunk) error,
) (daemon.DataPlanePoolMeta, uint64, int64, error) {
	batch := min(max(requestedBatch, 0), maxSQLStreamBatchSize)
	if batch == 0 {
		batch = defaultSQLStreamBatchSize
	}
	raw := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range raw {
		ptrs[i] = &raw[i]
	}

	var (
		batchRows  = make([][]any, 0, batch)
		rowIndex   int
		totalRows  int
		totalBytes int
		truncated  bool
		warning    string
		sentCols   bool
		events     uint64
		nbytes     int64
	)

	sendBatch := func(done bool) error {
		ch := daemon.DataPlaneSQLStreamChunk{
			StreamID: streamID,
			Rows:     batchRows,
			RowIndex: rowIndex,
			Done:     done,
		}
		if !sentCols {
			ch.Columns = cols
			sentCols = true
		}
		if done {
			ch.TotalRows = totalRows
			ch.DurationMs = time.Since(start).Milliseconds()
			ch.Truncated = truncated
			ch.Warning = warning
		}
		if err := send(ch); err != nil {
			return err
		}
		events++
		nbytes += int64(len(batchRows))
		rowIndex += len(batchRows)
		batchRows = make([][]any, 0, batch)
		return nil
	}

	// Maintain at most 1 lookahead row so we can mark Done=true on the final non-empty batch
	// without emitting an extra empty trailer chunk or buffering the full result set.
	var (
		hasPending bool
		pendingRow []any
	)
	for {
		if ctx.Err() != nil {
			return meta, events, nbytes, ctx.Err()
		}
		if len(batchRows) >= batch && hasPending {
			// Full batch ready and at least one more row exists: block on credit flow control
			// before calling rows.Next() again.
			if err := sendBatch(false); err != nil {
				return meta, events, nbytes, err
			}
		}
		if hasPending {
			batchRows = append(batchRows, pendingRow)
			pendingRow = nil
			hasPending = false
			continue
		}
		if !rows.Next() {
			break
		}
		if totalRows >= dpMaxStreamRows {
			truncated = true
			warning = fmt.Sprintf("result truncated at %d rows", dpMaxStreamRows)
			break
		}
		for i := range raw {
			raw[i] = nil
		}
		if err := rows.Scan(ptrs...); err != nil {
			return meta, events, nbytes, scrubDPErr(err, secret)
		}
		norm, rb := dpNormalizeRow(raw, len(cols))
		totalRows++
		totalBytes += rb
		if len(batchRows) < batch {
			batchRows = append(batchRows, norm)
		} else {
			pendingRow = norm
			hasPending = true
		}
		if totalBytes >= dpMaxStreamBytes {
			truncated = true
			warning = fmt.Sprintf("result truncated at %d MiB", dpMaxStreamBytes>>20)
			if hasPending {
				// Current batch + pending row exceed cap; drop lookahead once cap reached? Keep within cap.
				pendingRow = nil
				hasPending = false
			}
			break
		}
	}
	if err := rows.Err(); err != nil {
		if ctx.Err() != nil {
			return meta, events, nbytes, ctx.Err()
		}
		return meta, events, nbytes, scrubDPErr(err, secret)
	}
	if ctx.Err() != nil {
		return meta, events, nbytes, ctx.Err()
	}
	if err := sendBatch(true); err != nil {
		return meta, events, nbytes, err
	}
	return meta, events, nbytes, nil
}
