package app

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/redisx"
	"github.com/dev0hq/dev0/internal/store"
)

type parityDPExecutor struct {
	sqlMgr   *db.Manager
	redisCli *redisx.Client
	conns    map[string]store.DBConnection
	rconns   map[string]store.DBConnection
	mu       sync.Mutex
	sqlCalls int
	redCalls int
}

func (e *parityDPExecutor) ExecSQL(ctx context.Context, req daemon.DataPlaneSQLQueryRequest) (daemon.DataPlaneSQLQueryResult, daemon.DataPlanePoolMeta, error) {
	e.mu.Lock()
	e.sqlCalls++
	e.mu.Unlock()
	c, ok := e.conns[req.ConnID]
	if !ok {
		return daemon.DataPlaneSQLQueryResult{}, daemon.DataPlanePoolMeta{}, fmt.Errorf("database connection %q not found", req.ConnID)
	}
	sm := req.SafeMode == nil || *req.SafeMode
	res, err := e.sqlMgr.RunQueryWithTimeout(req.StreamID, c, "", req.SQL, sm, req.Limit, req.Offset, req.TimeoutSec)
	meta := daemon.DataPlanePoolMeta{ID: c.ID, ConnID: c.ID, Driver: c.Engine, Label: c.Label}
	if err != nil {
		return daemon.DataPlaneSQLQueryResult{}, meta, err
	}
	sets := make([]daemon.DataPlaneSQLResultSet, 0, len(res.ResultSets))
	for _, rs := range res.ResultSets {
		sets = append(sets, daemon.DataPlaneSQLResultSet{Columns: rs.Columns, Rows: rs.Rows, RowCount: rs.RowCount, Truncated: rs.Truncated, Warning: rs.Warning})
	}
	return daemon.DataPlaneSQLQueryResult{
		PoolID: c.ID, ConnID: c.ID, Engine: c.Engine, Columns: res.Columns, Rows: res.Rows,
		RowCount: res.RowCount, AffectedRows: res.AffectedRows, DurationMs: res.DurationMs,
		Truncated: res.Truncated, Warning: res.Warning, ResultSets: sets,
	}, meta, nil
}

func (e *parityDPExecutor) StreamSQL(context.Context, string, daemon.DataPlaneSQLQueryRequest, func(daemon.DataPlaneSQLStreamChunk) error) (daemon.DataPlanePoolMeta, uint64, int64, error) {
	return daemon.DataPlanePoolMeta{}, 0, 0, nil
}

func (e *parityDPExecutor) ExecRedis(_ context.Context, req daemon.DataPlaneRedisExecRequest) (daemon.DataPlaneRedisExecResult, daemon.DataPlanePoolMeta, error) {
	e.mu.Lock()
	e.redCalls++
	e.mu.Unlock()
	c, ok := e.rconns[req.ConnID]
	if !ok {
		return daemon.DataPlaneRedisExecResult{}, daemon.DataPlanePoolMeta{}, fmt.Errorf("redis connection %q not found", req.ConnID)
	}
	sm := req.SafeMode == nil || *req.SafeMode
	out, err := e.redisCli.Exec(c, "", req.Command, sm)
	meta := daemon.DataPlanePoolMeta{ID: c.ID, ConnID: c.ID, Driver: "redis", Label: c.Label}
	if err != nil {
		return daemon.DataPlaneRedisExecResult{}, meta, err
	}
	return daemon.DataPlaneRedisExecResult{PoolID: c.ID, ConnID: c.ID, Output: out}, meta, nil
}

func (e *parityDPExecutor) StreamRedisMonitor(ctx context.Context, streamID string, req daemon.DataPlaneRedisMonitorRequest, send func(daemon.DataPlaneStreamEvent) error) (daemon.DataPlanePoolMeta, uint64, int64, error) {
	c, ok := e.rconns[req.ConnID]
	if !ok {
		return daemon.DataPlanePoolMeta{}, 0, 0, fmt.Errorf("redis connection %q not found", req.ConnID)
	}
	meta := daemon.DataPlanePoolMeta{ID: c.ID, ConnID: c.ID, Driver: "redis", Label: c.Label}
	if err := send(daemon.DataPlaneStreamEvent{StreamID: streamID, Kind: daemon.DataPlaneStreamMonitor, Line: `1700000000.1 [0 127.0.0.1:1] "AUTH" "[REDACTED]"`, Timestamp: time.Now().UTC().Format(time.RFC3339Nano)}); err != nil {
		return meta, 0, 0, err
	}
	<-ctx.Done()
	return meta, 1, 1, nil
}

func (e *parityDPExecutor) StreamRedisPubSub(ctx context.Context, streamID string, req daemon.DataPlaneRedisPubSubRequest, send func(daemon.DataPlaneStreamEvent) error) (daemon.DataPlanePoolMeta, uint64, int64, error) {
	c, ok := e.rconns[req.ConnID]
	if !ok {
		return daemon.DataPlanePoolMeta{}, 0, 0, fmt.Errorf("redis connection %q not found", req.ConnID)
	}
	meta := daemon.DataPlanePoolMeta{ID: c.ID, ConnID: c.ID, Driver: "redis", Label: c.Label}
	_ = send(daemon.DataPlaneStreamEvent{StreamID: streamID, Kind: "ready", Timestamp: time.Now().UTC().Format(time.RFC3339Nano)})
	_ = send(daemon.DataPlaneStreamEvent{StreamID: streamID, Kind: "message", Channel: req.Channels[0], Payload: "hello-dp", Timestamp: time.Now().UTC().Format(time.RFC3339Nano)})
	<-ctx.Done()
	return meta, 2, 8, nil
}

func (e *parityDPExecutor) EvictPool(poolID, connID, engineKind string) {
	if engineKind != "redis" {
		db.EvictPool(poolID)
	}
	if engineKind != "sql" {
		redisx.EvictPool(poolID)
	}
}

func (e *parityDPExecutor) CancelStream(string) {}

func startParityRESPServer(t *testing.T) (string, int, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var (
		mu    sync.Mutex
		kv    = map[string]string{"greeting": "hello"}
		conns = map[net.Conn]struct{}{}
		done  sync.WaitGroup
	)
	done.Add(1)
	go func() {
		defer done.Done()
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			conns[c] = struct{}{}
			mu.Unlock()
			done.Add(1)
			go func(conn net.Conn) {
				defer done.Done()
				defer func() {
					mu.Lock()
					delete(conns, conn)
					mu.Unlock()
					_ = conn.Close()
				}()
				r := bufio.NewReader(conn)
				for {
					line, err := r.ReadString('\n')
					if err != nil {
						return
					}
					line = strings.TrimRight(line, "\r\n")
					if !strings.HasPrefix(line, "*") {
						continue
					}
					var n int
					_, _ = fmt.Sscanf(line[1:], "%d", &n)
					args := make([]string, 0, n)
					for range n {
						hdr, err := r.ReadString('\n')
						if err != nil {
							return
						}
						var l int
						_, _ = fmt.Sscanf(strings.TrimRight(hdr, "\r\n")[1:], "%d", &l)
						buf := make([]byte, l+2)
						for off := 0; off < len(buf); {
							rd, err := r.Read(buf[off:])
							if err != nil {
								return
							}
							off += rd
						}
						args = append(args, string(buf[:l]))
					}
					if len(args) == 0 {
						continue
					}
					switch strings.ToUpper(args[0]) {
					case "HELLO":
						_, _ = fmt.Fprint(conn, "-ERR unknown command HELLO\r\n")
					case "PING":
						_, _ = fmt.Fprint(conn, "+PONG\r\n")
					case "CLIENT":
						_, _ = fmt.Fprint(conn, "+OK\r\n")
					case "GET":
						mu.Lock()
						val, ok := kv[args[1]]
						mu.Unlock()
						if !ok {
							_, _ = fmt.Fprint(conn, "$-1\r\n")
						} else {
							_, _ = fmt.Fprintf(conn, "$%d\r\n%s\r\n", len(val), val)
						}
					case "SET":
						mu.Lock()
						kv[args[1]] = args[2]
						mu.Unlock()
						_, _ = fmt.Fprint(conn, "+OK\r\n")
					case "BADCMD":
						_, _ = fmt.Fprint(conn, "-ERR unknown command BADCMD\r\n")
					case "MONITOR":
						_, _ = fmt.Fprint(conn, "+OK\r\n")
						_, _ = fmt.Fprint(conn, "+1700000000.1 [0 127.0.0.1:1] \"AUTH\" \"s3cr3t\"\r\n")
						time.Sleep(500 * time.Millisecond)
						return
					default:
						_, _ = fmt.Fprint(conn, "+OK\r\n")
					}
				}
			}(c)
		}
	}()
	host, portStr, _ := net.SplitHostPort(ln.Addr().String())
	var port int
	_, _ = fmt.Sscanf(portStr, "%d", &port)
	return host, port, func() {
		_ = ln.Close()
		mu.Lock()
		for c := range conns {
			_ = c.Close()
		}
		mu.Unlock()
		done.Wait()
	}
}

func normalizeSQLResultJSON(t *testing.T, r db.QueryResult) string {
	t.Helper()
	r.DurationMs = 0
	for i := range r.ResultSets {
		r.ResultSets[i].Warning = strings.TrimSpace(r.ResultSets[i].Warning)
	}
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestDataPlaneParitySQLRedisAndFallback(t *testing.T) {
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "dev0.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	sqlitePath := filepath.Join(tmp, "parity.sqlite")
	if err := os.WriteFile(sqlitePath, []byte{}, 0o600); err != nil {
		t.Fatal(err)
	}
	sqlRW := store.DBConnection{ID: "p-sql-rw", Label: "Parity RW", Engine: "sqlite", FilePath: sqlitePath, Env: "local"}
	sqlRO := store.DBConnection{ID: "p-sql-ro", Label: "Parity RO", Engine: "sqlite", FilePath: sqlitePath, Env: "local", ReadOnly: true}
	seedMgr := db.NewManager(nil)
	t.Cleanup(seedMgr.ClosePools)
	if _, err := seedMgr.RunQuery("seed", sqlRW, "", "CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT); INSERT INTO users (name) VALUES ('alice'),('bob'),('carol'),('dave')", false, 0, 0); err != nil {
		t.Fatal(err)
	}

	rHost, rPort, closeRESP := startParityRESPServer(t)
	defer closeRESP()
	rLocal := store.RedisConnection{ID: "p-red-local", Label: "Parity Redis", Host: rHost, Port: rPort, Env: "local"}
	rRO := store.RedisConnection{ID: "p-red-ro", Label: "Parity Redis RO", Host: rHost, Port: rPort, Env: "local", ReadOnly: true}
	rProd := store.RedisConnection{ID: "p-red-prod", Label: "Parity Redis Prod", Host: rHost, Port: rPort, Env: "production"}
	for _, rc := range []store.RedisConnection{rLocal, rRO, rProd} {
		if err := st.SaveRedisConnection(rc); err != nil {
			t.Fatal(err)
		}
	}

	// Start real daemon IPC server with DataPlaneBroker.
	ep := testTopEndpoint(t)
	ln, err := daemon.Listen(ep)
	if err != nil {
		t.Fatal(err)
	}
	srv := daemon.NewServer(daemon.ServerConfig{Version: "10.1.0-test", Endpoint: ep})
	broker := daemon.NewDBPoolBroker()
	dp := daemon.NewDataPlaneBroker(broker, true)
	dpRedisCli := redisx.NewClient(nil)
	t.Cleanup(dpRedisCli.ClosePools)
	dpExec := &parityDPExecutor{
		sqlMgr:   seedMgr,
		redisCli: dpRedisCli,
		conns:    map[string]store.DBConnection{sqlRW.ID: sqlRW, sqlRO.ID: sqlRO},
		rconns:   map[string]store.DBConnection{rLocal.ID: rLocal.ToDBConnection(), rRO.ID: rRO.ToDBConnection(), rProd.ID: rProd.ToDBConnection()},
	}
	dp.SetExecutor(dpExec)
	if err := daemon.RegisterIPCv8Handlers(srv, daemon.IPCv8Deps{Broker: broker, DataPlane: dp}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	serveDone := make(chan error, 1)
	go func() { serveDone <- srv.Serve(ctx, ln) }()
	defer func() { cancel(); <-serveDone }() //nolint:errcheck

	p, err := config.ResolvePaths(filepath.Join(t.TempDir(), "dev0"))
	if err != nil {
		t.Fatal(err)
	}
	_ = p.EnsureDirs()

	newPair := func(ownDP, enabled bool, endpoint string) (*DBModule, *RedisModule) {
		cfg := config.Defaults(p)
		cfg.SafeModeDefault = true
		cfg.Daemon.Enabled = enabled
		cfg.Daemon.OwnDataPlane = ownDP
		deps := Deps{
			Paths:  p,
			DB:     st,
			Config: func() config.Config { return cfg },
			ResolveConn: func(id string) (store.DBConnection, string, error) {
				if c, ok := dpExec.conns[id]; ok {
					return c, "", nil
				}
				if c, ok := dpExec.rconns[id]; ok {
					return c, "", nil
				}
				return store.DBConnection{}, "", fmt.Errorf("connection %q not found", id)
			},
			StopCtx: ctx,
		}
		dbm := NewDBModule()
		if err := dbm.Init(deps); err != nil {
			t.Fatal(err)
		}
		dbm.daemonEndpoint = endpoint
		rm := NewRedisModule()
		if err := rm.Init(deps); err != nil {
			t.Fatal(err)
		}
		rm.daemonEndpoint = endpoint
		t.Cleanup(func() { _ = dbm.Close(); _ = rm.Close() })
		return dbm, rm
	}

	dpDB, dpRedis := newPair(true, true, ep)
	inDB, inRedis := newPair(false, false, ep)

	// 1. SQL parity cases (results + guards + errors).
	sqlCases := []struct {
		name      string
		connID    string
		sql       string
		limit     int
		offset    int
		errSubstr string
	}{
		{name: "select_ordered", connID: sqlRW.ID, sql: "SELECT id, name FROM users ORDER BY id", limit: 10},
		{name: "select_paginated", connID: sqlRW.ID, sql: "SELECT id, name FROM users ORDER BY id", limit: 2, offset: 1},
		{name: "readonly_blocks_delete", connID: sqlRO.ID, sql: "DELETE FROM users WHERE id = 1", errSubstr: "read-only"},
		{name: "safemode_blocks_drop", connID: sqlRW.ID, sql: "DROP TABLE users", errSubstr: "Safe Mode"},
		{name: "safemode_blocks_unscoped_delete", connID: sqlRW.ID, sql: "DELETE FROM users", errSubstr: "WHERE"},
		{name: "syntax_error", connID: sqlRW.ID, sql: "SELEC * FROM users", errSubstr: "syntax"},
		{name: "missing_conn", connID: "missing-id", sql: "SELECT 1", errSubstr: "not found"},
	}
	for _, tc := range sqlCases {
		t.Run("SQL/"+tc.name, func(t *testing.T) {
			gotDP, errDP := dpDB.api.RunDBQuery("dp-"+tc.name, tc.connID, tc.sql, tc.limit, tc.offset)
			gotIn, errIn := inDB.api.RunDBQuery("in-"+tc.name, tc.connID, tc.sql, tc.limit, tc.offset)
			if tc.errSubstr != "" {
				if errDP == nil || errIn == nil {
					t.Fatalf("expected error containing %q: dpErr=%v inErr=%v", tc.errSubstr, errDP, errIn)
				}
				if !strings.Contains(strings.ToLower(errDP.Error()), strings.ToLower(tc.errSubstr)) ||
					!strings.Contains(strings.ToLower(errIn.Error()), strings.ToLower(tc.errSubstr)) {
					t.Fatalf("error mismatch want %q: dpErr=%v inErr=%v", tc.errSubstr, errDP, errIn)
				}
				return
			}
			if errDP != nil || errIn != nil {
				t.Fatalf("unexpected error: dpErr=%v inErr=%v", errDP, errIn)
			}
			if jDP, jIn := normalizeSQLResultJSON(t, gotDP), normalizeSQLResultJSON(t, gotIn); jDP != jIn {
				t.Fatalf("SQL parity mismatch:\ndp=%s\nin=%s", jDP, jIn)
			}
		})
	}

	// Verify dev0d actually executed SQL queries (not accidentally fallen back).
	dpExec.mu.Lock()
	sqlCalls := dpExec.sqlCalls
	dpExec.mu.Unlock()
	if sqlCalls < 4 {
		t.Fatalf("expected dev0d SQL executor to handle live queries & guards, got %d calls", sqlCalls)
	}

	// Verify RunDBQueryWithTimeout also routes via dev0d.
	if _, err := dpDB.api.RunDBQueryWithTimeout("dp-timeout", sqlRW.ID, "SELECT id FROM users ORDER BY id", 2, 0, 10); err != nil {
		t.Fatalf("RunDBQueryWithTimeout via dev0d: %v", err)
	}
	dpExec.mu.Lock()
	sqlCallsAfterTimeout := dpExec.sqlCalls
	dpExec.mu.Unlock()
	if sqlCallsAfterTimeout != sqlCalls+1 {
		t.Fatalf("expected RunDBQueryWithTimeout to route through dev0d: before=%d after=%d", sqlCalls, sqlCallsAfterTimeout)
	}

	// Verify active in-process pinned transaction bypasses dev0d.
	if _, err := dpDB.api.BeginDBTx(sqlRW.ID); err != nil {
		t.Fatalf("BeginDBTx: %v", err)
	}
	if _, err := dpDB.api.RunDBQuery("dp-tx", sqlRW.ID, "SELECT id FROM users ORDER BY id", 2, 0); err != nil {
		t.Fatalf("RunDBQuery during tx: %v", err)
	}
	_ = dpDB.api.RollbackDBTx(sqlRW.ID)
	dpExec.mu.Lock()
	sqlCallsAfterTx := dpExec.sqlCalls
	dpExec.mu.Unlock()
	if sqlCallsAfterTx != sqlCallsAfterTimeout {
		t.Fatalf("expected pinned tx query to stay in-process: before=%d after=%d", sqlCallsAfterTimeout, sqlCallsAfterTx)
	}

	// 2. Redis parity cases (exec + guards + errors).
	redisCases := []struct {
		name        string
		connID      string
		cmd         string
		confirmProd bool
		errSubstr   string
	}{
		{name: "ping", connID: rLocal.ID, cmd: "PING"},
		{name: "get", connID: rLocal.ID, cmd: "GET greeting"},
		{name: "safemode_blocks_keys", connID: rLocal.ID, cmd: "KEYS *", errSubstr: "Safe Mode"},
		{name: "readonly_blocks_set", connID: rRO.ID, cmd: "SET k v", errSubstr: "read-only"},
		{name: "prod_enforces_safemode", connID: rProd.ID, cmd: "FLUSHDB", confirmProd: false, errSubstr: "Safe Mode"},
		{name: "app_error", connID: rLocal.ID, cmd: "BADCMD", errSubstr: "unknown command"},
	}
	for _, tc := range redisCases {
		t.Run("Redis/"+tc.name, func(t *testing.T) {
			gotDP, errDP := dpRedis.api.RedisExecConfirmed(tc.connID, tc.cmd, tc.confirmProd)
			gotIn, errIn := inRedis.api.RedisExecConfirmed(tc.connID, tc.cmd, tc.confirmProd)
			if tc.errSubstr != "" {
				if errDP == nil || errIn == nil {
					t.Fatalf("expected error containing %q: dpErr=%v inErr=%v", tc.errSubstr, errDP, errIn)
				}
				if !strings.Contains(strings.ToLower(errDP.Error()), strings.ToLower(tc.errSubstr)) ||
					!strings.Contains(strings.ToLower(errIn.Error()), strings.ToLower(tc.errSubstr)) {
					t.Fatalf("redis error mismatch want %q: dpErr=%v inErr=%v", tc.errSubstr, errDP, errIn)
				}
				return
			}
			if errDP != nil || errIn != nil {
				t.Fatalf("unexpected redis error: dpErr=%v inErr=%v", errDP, errIn)
			}
			if gotDP != gotIn {
				t.Fatalf("Redis parity mismatch: dp=%q in=%q", gotDP, gotIn)
			}
		})
	}
	dpExec.mu.Lock()
	redCalls := dpExec.redCalls
	dpExec.mu.Unlock()
	if redCalls < 4 {
		t.Fatalf("expected dev0d Redis executor to handle commands & guards, got %d calls", redCalls)
	}

	// 3. Redis MONITOR & Pub/Sub over dev0d data plane.
	var (
		monMu    sync.Mutex
		monLines []string
	)
	dpRedis.mu.Lock()
	dpRedis.deps.EventsEmit = func(name string, payload ...any) {
		if name == "redis:monitor-line" && len(payload) > 0 {
			if ev, ok := payload[0].(RedisMonitorEvent); ok {
				monMu.Lock()
				monLines = append(monLines, ev.Line)
				monMu.Unlock()
			}
		}
	}
	dpRedis.mu.Unlock()
	if err := dpRedis.api.RedisStartMonitor(rLocal.ID, false); err != nil {
		t.Fatalf("RedisStartMonitor via dev0d: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		monMu.Lock()
		n := len(monLines)
		monMu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	_ = dpRedis.api.RedisStopMonitor(rLocal.ID)
	monMu.Lock()
	if len(monLines) == 0 || !strings.Contains(monLines[0], "[REDACTED]") {
		monMu.Unlock()
		t.Fatalf("expected redacted MONITOR event via dev0d, got %v", monLines)
	}
	monMu.Unlock()

	psCtx, psCancel := context.WithTimeout(ctx, 2*time.Second)
	defer psCancel()
	var (
		gotReady bool
		gotMsg   redisx.PubSubMessage
	)
	handled, err := dpRedis.runDaemonRedisPubSub(psCtx, dpRedis.deps, rLocal.ID, []string{"events"}, nil,
		func(ch, _ []string) { gotReady = len(ch) == 1 },
		func(msg redisx.PubSubMessage) { gotMsg = msg; psCancel() },
	)
	if !handled || err != nil && psCtx.Err() == nil {
		t.Fatalf("runDaemonRedisPubSub got handled=%v err=%v", handled, err)
	}
	if !gotReady || gotMsg.Channel != "events" || gotMsg.Payload != "hello-dp" {
		t.Fatalf("unexpected Pub/Sub over dev0d: ready=%v msg=%+v", gotReady, gotMsg)
	}

	// 4. Clean fallback when daemon is unreachable OR when dev0d reports ErrDataPlaneNotOwned.
	unreachDB, unreachRedis := newPair(true, true, testTopEndpoint(t))
	if res, err := unreachDB.api.RunDBQuery("fb-sql", sqlRW.ID, "SELECT id, name FROM users ORDER BY id", 2, 0); err != nil || res.RowCount != 2 {
		t.Fatalf("expected SQL fallback when daemon unreachable, got res=%+v err=%v", res, err)
	}
	if out, err := unreachRedis.api.RedisExecConfirmed(rLocal.ID, "PING", false); err != nil || !strings.Contains(out, "PONG") {
		t.Fatalf("expected Redis fallback when daemon unreachable, got out=%q err=%v", out, err)
	}

	dp.SetOwned(false)
	defer dp.SetOwned(true)
	notOwnedDB, notOwnedRedis := newPair(true, true, ep)
	if res, err := notOwnedDB.api.RunDBQuery("no-sql", sqlRW.ID, "SELECT id FROM users ORDER BY id", 1, 0); err != nil || res.RowCount != 1 {
		t.Fatalf("expected SQL fallback when dev0d ownDataPlane=false, got res=%+v err=%v", res, err)
	}
	if out, err := notOwnedRedis.api.RedisExecConfirmed(rLocal.ID, "PING", false); err != nil || !strings.Contains(out, "PONG") {
		t.Fatalf("expected Redis fallback when dev0d ownDataPlane=false, got out=%q err=%v", out, err)
	}
}
