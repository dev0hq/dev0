package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/store"
)

const (
	defaultSQLStreamBatchSize = 50
	maxSQLStreamBatchSize     = 500
	defaultRESPExecTimeout    = 8 * time.Second
)

type dev0DataPlaneExecutor struct {
	storeDB    *store.DB
	secrets    store.SecretStore
	sqlMgr     *db.Manager
	dial       respDialFunc
	mu         sync.Mutex
	cancels    map[string]context.CancelFunc
	redisPools map[string]*pooledRESPConn
}

func newDev0DataPlaneExecutor(storeDB *store.DB, secrets store.SecretStore, sqlMgr *db.Manager, dial respDialFunc) *dev0DataPlaneExecutor {
	return &dev0DataPlaneExecutor{
		storeDB:    storeDB,
		secrets:    secrets,
		sqlMgr:     sqlMgr,
		dial:       dial,
		cancels:    make(map[string]context.CancelFunc),
		redisPools: make(map[string]*pooledRESPConn),
	}
}

func wireDev0DataPlane(srv *daemon.Server, broker *daemon.DBPoolBroker, dataPlane *daemon.DataPlaneBroker, host *daemonRuntimeHost) *dev0DataPlaneExecutor {
	if host == nil || dataPlane == nil {
		return nil
	}
	var dial respDialFunc
	if host.sshMgr != nil {
		dial = host.sshMgr.Dial
	}
	exec := newDev0DataPlaneExecutor(host.db, host.secret, host.sqlMgr, dial)
	dataPlane.SetExecutor(exec)
	dataPlane.SetOnCancelStream(func(streamID string) { exec.CancelStream(streamID) })
	if broker != nil {
		broker.SetOnEvict(func(poolID string) {
			dataPlane.CancelPoolStreams(poolID)
			exec.EvictPool(poolID, "", "")
			if srv != nil {
				_ = srv.Publish("db.pool.evicted", map[string]string{"poolId": poolID})
			}
		})
	}
	return exec
}

func (e *dev0DataPlaneExecutor) trackCancel(id string, cancel context.CancelFunc) {
	e.mu.Lock()
	if prev := e.cancels[id]; prev != nil {
		prev()
	}
	e.cancels[id] = cancel
	e.mu.Unlock()
}

func (e *dev0DataPlaneExecutor) untrackCancel(id string) {
	e.mu.Lock()
	delete(e.cancels, id)
	e.mu.Unlock()
}

func (e *dev0DataPlaneExecutor) CancelStream(streamID string) {
	id := strings.TrimSpace(streamID)
	if id == "" {
		return
	}
	e.mu.Lock()
	fn := e.cancels[id]
	delete(e.cancels, id)
	e.mu.Unlock()
	if fn != nil {
		fn()
	}
	if e.sqlMgr != nil {
		e.sqlMgr.CancelQuery(id)
	}
}

func (e *dev0DataPlaneExecutor) EvictPool(poolID, connID, engineKind string) {
	seen := make(map[string]bool, 2)
	for _, raw := range []string{poolID, connID} {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		if engineKind != "redis" {
			db.EvictPool(id)
		}
		if engineKind != "sql" {
			e.mu.Lock()
			p := e.redisPools[id]
			delete(e.redisPools, id)
			e.mu.Unlock()
			if p != nil {
				p.mu.Lock()
				p.closeLocked()
				p.mu.Unlock()
			}
		}
	}
}

func (e *dev0DataPlaneExecutor) Close() {
	if e == nil {
		return
	}
	e.mu.Lock()
	cancels := make([]context.CancelFunc, 0, len(e.cancels))
	for _, fn := range e.cancels {
		if fn != nil {
			cancels = append(cancels, fn)
		}
	}
	pools := make([]*pooledRESPConn, 0, len(e.redisPools))
	for _, p := range e.redisPools {
		pools = append(pools, p)
	}
	clear(e.cancels)
	clear(e.redisPools)
	e.mu.Unlock()
	for _, fn := range cancels {
		fn()
	}
	for _, p := range pools {
		p.mu.Lock()
		p.closeLocked()
		p.mu.Unlock()
	}
}

func scrubDPErr(err error, secret string) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	if secret != "" {
		msg = strings.ReplaceAll(msg, secret, "[REDACTED]")
	}
	return fmt.Errorf("%s", store.Redact(msg))
}

func (e *dev0DataPlaneExecutor) resolveSecret(ref, label string) (string, error) {
	if strings.TrimSpace(ref) == "" {
		return "", nil
	}
	if e.secrets == nil {
		return "", fmt.Errorf("OS keyring unavailable for connection %q", label)
	}
	pw, err := e.secrets.Get(ref)
	if err != nil {
		return "", fmt.Errorf("read credential for %q from OS keyring: %w", label, err)
	}
	return pw, nil
}

func (e *dev0DataPlaneExecutor) resolveSQLConn(connID, database string) (store.DBConnection, string, error) {
	if e.storeDB == nil || e.sqlMgr == nil {
		return store.DBConnection{}, "", errors.New("SQL data plane unavailable")
	}
	id := strings.TrimSpace(connID)
	conn, ok, err := e.storeDB.GetDBConnection(id)
	if err != nil || !ok {
		if err != nil {
			return store.DBConnection{}, "", err
		}
		return store.DBConnection{}, "", fmt.Errorf("database connection %q not found", id)
	}
	conn = db.WithDatabase(conn, database)
	pw, err := e.resolveSecret(conn.SecretRef, conn.Label)
	return conn, pw, err
}

func (e *dev0DataPlaneExecutor) resolveRedisConn(connID string) (store.DBConnection, string, error) {
	if e.storeDB == nil {
		return store.DBConnection{}, "", errors.New("redis data plane unavailable")
	}
	id := strings.TrimSpace(connID)
	if rconn, ok, err := e.storeDB.GetRedisConnection(id); err != nil {
		return store.DBConnection{}, "", err
	} else if ok {
		conn := rconn.ToDBConnection()
		pw, sErr := e.resolveSecret(conn.SecretRef, conn.Label)
		return conn, pw, sErr
	}
	conn, ok, err := e.storeDB.GetDBConnection(id)
	if err != nil || !ok || !strings.EqualFold(conn.Engine, "redis") {
		if err != nil {
			return store.DBConnection{}, "", err
		}
		return store.DBConnection{}, "", fmt.Errorf("redis connection %q not found", id)
	}
	pw, err := e.resolveSecret(conn.SecretRef, conn.Label)
	return conn, pw, err
}

func safeModeDefault(flag *bool) bool { return flag == nil || *flag }

func dpPoolMeta(conn store.DBConnection, driver string) daemon.DataPlanePoolMeta {
	if driver == "" {
		driver = strings.ToLower(strings.TrimSpace(conn.Engine))
	}
	return daemon.DataPlanePoolMeta{ID: conn.ID, ConnID: conn.ID, Driver: driver, Label: conn.Label}
}

func (e *dev0DataPlaneExecutor) ExecSQL(ctx context.Context, req daemon.DataPlaneSQLQueryRequest) (daemon.DataPlaneSQLQueryResult, daemon.DataPlanePoolMeta, error) {
	conn, pw, err := e.resolveSQLConn(req.ConnID, req.Database)
	if err != nil {
		return daemon.DataPlaneSQLQueryResult{}, daemon.DataPlanePoolMeta{}, scrubDPErr(err, "")
	}
	meta := dpPoolMeta(conn, "")
	qID := strings.TrimSpace(req.StreamID)
	if qID == "" {
		qID = fmt.Sprintf("dp-sql-unary-%d", time.Now().UnixNano())
	}
	stop := context.AfterFunc(ctx, func() { e.sqlMgr.CancelQuery(qID) })
	defer stop()
	res, err := e.sqlMgr.RunQueryWithTimeout(qID, conn, pw, req.SQL, safeModeDefault(req.SafeMode), req.Limit, req.Offset, req.TimeoutSec)
	if err != nil {
		return daemon.DataPlaneSQLQueryResult{}, meta, scrubDPErr(err, pw)
	}
	sets := make([]daemon.DataPlaneSQLResultSet, 0, len(res.ResultSets))
	for _, rs := range res.ResultSets {
		sets = append(sets, daemon.DataPlaneSQLResultSet{Columns: rs.Columns, Rows: rs.Rows, RowCount: rs.RowCount, Truncated: rs.Truncated, Warning: rs.Warning})
	}
	return daemon.DataPlaneSQLQueryResult{
		PoolID: conn.ID, ConnID: conn.ID, Engine: conn.Engine, Columns: res.Columns, Rows: res.Rows,
		RowCount: res.RowCount, AffectedRows: res.AffectedRows, DurationMs: res.DurationMs,
		Truncated: res.Truncated, Warning: res.Warning, ResultSets: sets,
	}, meta, nil
}

func (e *dev0DataPlaneExecutor) StreamSQL(ctx context.Context, streamID string, req daemon.DataPlaneSQLQueryRequest, send func(daemon.DataPlaneSQLStreamChunk) error) (daemon.DataPlanePoolMeta, uint64, int64, error) {
	conn, pw, err := e.resolveSQLConn(req.ConnID, req.Database)
	if err != nil {
		return daemon.DataPlanePoolMeta{}, 0, 0, scrubDPErr(err, "")
	}
	meta := dpPoolMeta(conn, "")
	sCtx, cancel := context.WithCancel(ctx)
	e.trackCancel(streamID, cancel)
	defer func() { cancel(); e.untrackCancel(streamID) }()
	stop := context.AfterFunc(sCtx, func() { e.sqlMgr.CancelQuery(streamID) })
	defer stop()

	type outcomeT struct {
		res db.QueryResult
		err error
	}
	outCh := make(chan outcomeT, 1)
	go func() {
		r, qErr := e.sqlMgr.RunQueryWithTimeout(streamID, conn, pw, req.SQL, safeModeDefault(req.SafeMode), req.Limit, req.Offset, req.TimeoutSec)
		outCh <- outcomeT{res: r, err: qErr}
	}()
	var out outcomeT
	select {
	case <-sCtx.Done():
		e.sqlMgr.CancelQuery(streamID)
		<-outCh
		return meta, 0, 0, sCtx.Err()
	case out = <-outCh:
	}
	if out.err != nil {
		return meta, 0, 0, scrubDPErr(out.err, pw)
	}
	batch := min(max(req.BatchSize, 0), maxSQLStreamBatchSize)
	if batch == 0 {
		batch = defaultSQLStreamBatchSize
	}
	total := len(out.res.Rows)
	if total == 0 {
		return meta, 1, 0, send(daemon.DataPlaneSQLStreamChunk{StreamID: streamID, Columns: out.res.Columns, AffectedRows: out.res.AffectedRows, DurationMs: out.res.DurationMs, Truncated: out.res.Truncated, Warning: out.res.Warning, Done: true})
	}
	var events uint64
	var nbytes int64
	for i := 0; i < total; i += batch {
		if sCtx.Err() != nil {
			return meta, events, nbytes, sCtx.Err()
		}
		end := min(i+batch, total)
		ch := daemon.DataPlaneSQLStreamChunk{StreamID: streamID, Rows: out.res.Rows[i:end], RowIndex: i, TotalRows: total, Done: end == total}
		if i == 0 {
			ch.Columns = out.res.Columns
		}
		if end == total {
			ch.AffectedRows, ch.DurationMs, ch.Truncated, ch.Warning = out.res.AffectedRows, out.res.DurationMs, out.res.Truncated, out.res.Warning
		}
		if err := send(ch); err != nil {
			return meta, events, nbytes, err
		}
		events++
		nbytes += int64(end - i)
	}
	return meta, events, nbytes, nil
}

func (e *dev0DataPlaneExecutor) ExecRedis(ctx context.Context, req daemon.DataPlaneRedisExecRequest) (daemon.DataPlaneRedisExecResult, daemon.DataPlanePoolMeta, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	conn, pw, err := e.resolveRedisConn(req.ConnID)
	if err != nil {
		return daemon.DataPlaneRedisExecResult{}, daemon.DataPlanePoolMeta{}, scrubDPErr(err, "")
	}
	meta := dpPoolMeta(conn, "redis")
	args, err := tokenizeRESPCommand(strings.TrimSpace(req.Command))
	if err != nil {
		return daemon.DataPlaneRedisExecResult{}, meta, err
	}
	if err := validateRedisCmd(args, conn.ReadOnly, safeModeDefault(req.SafeMode)); err != nil {
		return daemon.DataPlaneRedisExecResult{}, meta, err
	}
	if err := ctx.Err(); err != nil {
		return daemon.DataPlaneRedisExecResult{}, meta, err
	}
	p, err := e.acquireRESP(ctx, conn, pw)
	if err != nil {
		return daemon.DataPlaneRedisExecResult{}, meta, err
	}
	start := time.Now()
	p.mu.Lock()
	if err := ctx.Err(); err != nil {
		p.mu.Unlock()
		return daemon.DataPlaneRedisExecResult{}, meta, err
	}
	if p.conn == nil {
		if p.conn, p.r, err = e.openRESPConn(ctx, conn, pw); err != nil {
			p.mu.Unlock()
			return daemon.DataPlaneRedisExecResult{}, meta, err
		}
	}
	c := p.conn
	deadline, hasDeadline := ctx.Deadline()
	if !hasDeadline {
		deadline = time.Now().Add(defaultRESPExecTimeout)
	}
	_ = c.SetDeadline(deadline)
	cancelDone := make(chan struct{})
	stopCancel := context.AfterFunc(ctx, func() {
		_ = c.SetDeadline(time.Now())
		close(cancelDone)
	})
	var val any
	if err = writeRESPCommand(c, args); err == nil {
		val, err = readRESPValue(p.r, 0)
	}
	if !stopCancel() {
		<-cancelDone
	}
	_ = c.SetDeadline(time.Time{})
	if err != nil {
		var appErr *respReplyError
		if errors.As(err, &appErr) && ctx.Err() == nil {
			p.lastUsed.Store(time.Now().UnixNano())
		} else {
			p.closeLocked()
		}
		p.mu.Unlock()
		return daemon.DataPlaneRedisExecResult{}, meta, scrubDPErr(err, pw)
	}
	p.lastUsed.Store(time.Now().UnixNano())
	p.mu.Unlock()
	b, _ := json.Marshal(val)
	return daemon.DataPlaneRedisExecResult{PoolID: conn.ID, ConnID: conn.ID, Output: string(b), DurationMs: time.Since(start).Milliseconds()}, meta, nil
}

func (e *dev0DataPlaneExecutor) StreamRedisMonitor(ctx context.Context, streamID string, req daemon.DataPlaneRedisMonitorRequest, send func(daemon.DataPlaneStreamEvent) error) (daemon.DataPlanePoolMeta, uint64, int64, error) {
	conn, pw, err := e.resolveRedisConn(req.ConnID)
	if err != nil {
		return daemon.DataPlanePoolMeta{}, 0, 0, scrubDPErr(err, "")
	}
	meta := dpPoolMeta(conn, "redis")
	if err := validateRedisCmd([]string{"MONITOR"}, conn.ReadOnly, false); err != nil {
		return meta, 0, 0, err
	}
	if db.IsProdEnv(conn.Env) && !req.ConfirmProd {
		return meta, 0, 0, fmt.Errorf("blocked: Redis MONITOR on production connection %q requires explicit confirmation", conn.Label)
	}
	monCtx, cancel := context.WithTimeout(ctx, monitorAutoStopTTL)
	e.trackCancel(streamID, cancel)
	defer func() { cancel(); e.untrackCancel(streamID) }()

	c, r, err := e.openRESPConn(monCtx, conn, pw)
	if err != nil {
		return meta, 0, 0, err
	}
	if err := respRoundTrip(c, r, []string{"MONITOR"}, pw); err != nil {
		_ = c.Close()
		return meta, 0, 0, err
	}
	return e.pumpRESPStream(monCtx, c, r, send, func(v any) (daemon.DataPlaneStreamEvent, bool) {
		s := sanitizeDPMonitorLine(fmt.Sprint(v))
		if s == "" || s == "OK" {
			return daemon.DataPlaneStreamEvent{}, false
		}
		return daemon.DataPlaneStreamEvent{StreamID: streamID, Kind: daemon.DataPlaneStreamMonitor, Line: s, Timestamp: time.Now().UTC().Format(time.RFC3339Nano)}, true
	}, meta, nil)
}

func (e *dev0DataPlaneExecutor) StreamRedisPubSub(ctx context.Context, streamID string, req daemon.DataPlaneRedisPubSubRequest, send func(daemon.DataPlaneStreamEvent) error) (daemon.DataPlanePoolMeta, uint64, int64, error) {
	conn, pw, err := e.resolveRedisConn(req.ConnID)
	if err != nil {
		return daemon.DataPlanePoolMeta{}, 0, 0, scrubDPErr(err, "")
	}
	meta := dpPoolMeta(conn, "redis")
	var chans, pats []string
	for _, s := range req.Channels {
		if t := strings.TrimSpace(s); t != "" {
			chans = append(chans, t)
		}
	}
	for _, s := range req.Patterns {
		if t := strings.TrimSpace(s); t != "" {
			pats = append(pats, t)
		}
	}
	if len(chans)+len(pats) == 0 || len(chans)+len(pats) > 32 {
		return meta, 0, 0, errors.New("between 1 and 32 channels/patterns are required")
	}
	psCtx, cancel := context.WithCancel(ctx)
	e.trackCancel(streamID, cancel)
	defer func() { cancel(); e.untrackCancel(streamID) }()

	c, r, err := e.openRESPConn(psCtx, conn, pw)
	if err != nil {
		return meta, 0, 0, err
	}
	stopAck := context.AfterFunc(psCtx, func() { _ = c.Close() })
	_ = c.SetDeadline(time.Now().Add(6 * time.Second))
	var early []daemon.DataPlaneStreamEvent
	parsePubSub := func(v any) (daemon.DataPlaneStreamEvent, bool) {
		arr, ok := v.([]any)
		if !ok || len(arr) < 3 {
			return daemon.DataPlaneStreamEvent{}, false
		}
		kind := strings.ToLower(fmt.Sprint(arr[0]))
		if kind != "message" && kind != "pmessage" {
			return daemon.DataPlaneStreamEvent{}, false
		}
		ev := daemon.DataPlaneStreamEvent{StreamID: streamID, Kind: kind, Timestamp: time.Now().UTC().Format(time.RFC3339Nano)}
		if kind == "pmessage" && len(arr) >= 4 {
			ev.Pattern, ev.Channel, ev.Payload = fmt.Sprint(arr[1]), fmt.Sprint(arr[2]), fmt.Sprint(arr[3])
		} else {
			ev.Channel, ev.Payload = fmt.Sprint(arr[1]), fmt.Sprint(arr[2])
		}
		return ev, true
	}
	for _, pair := range []struct {
		cmd  string
		ack  string
		list []string
	}{{"SUBSCRIBE", "subscribe", chans}, {"PSUBSCRIBE", "psubscribe", pats}} {
		if len(pair.list) == 0 {
			continue
		}
		if err := writeRESPCommand(c, append([]string{pair.cmd}, pair.list...)); err != nil {
			stopAck()
			_ = c.Close()
			return meta, 0, 0, scrubDPErr(err, pw)
		}
		remaining := len(pair.list)
		for remaining > 0 {
			v, rErr := readRESPValue(r, 0)
			if rErr != nil {
				stopAck()
				_ = c.Close()
				return meta, 0, 0, scrubDPErr(rErr, pw)
			}
			if arr, ok := v.([]any); ok && len(arr) > 0 && strings.EqualFold(fmt.Sprint(arr[0]), pair.ack) {
				remaining--
				continue
			}
			if ev, ok := parsePubSub(v); ok && len(early) < streamEventQueueCap {
				early = append(early, ev)
			}
		}
	}
	stopAck()
	_ = c.SetDeadline(time.Time{})
	ready := daemon.DataPlaneStreamEvent{StreamID: streamID, Kind: "ready", Payload: fmt.Sprintf("channels=%d patterns=%d", len(chans), len(pats)), Timestamp: time.Now().UTC().Format(time.RFC3339Nano)}
	if err := send(ready); err != nil {
		_ = c.Close()
		return meta, 0, 0, err
	}
	var preEvents uint64 = 1
	var preBytes int64
	for _, ev := range early {
		if err := send(ev); err != nil {
			_ = c.Close()
			return meta, preEvents, preBytes, err
		}
		preEvents++
		preBytes += int64(len(ev.Line) + len(ev.Payload))
	}
	meta, evCount, byteCount, err := e.pumpRESPStream(psCtx, c, r, send, parsePubSub, meta, nil)
	return meta, preEvents + evCount, preBytes + byteCount, err
}
