package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/store"
)

func testDataPlaneEndpoint(t *testing.T, name string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		return fmt.Sprintf(`\\.\pipe\dev0-dp-test-%s-%d`, name, time.Now().UnixNano())
	}
	dir, err := os.MkdirTemp("", "d0-*")
	if err != nil {
		t.Fatalf("mkdtemp: %v", err)
	}
	sock := filepath.Join(dir, name+".sock")
	if len(sock) > 95 {
		_ = os.RemoveAll(dir)
		dir, err = os.MkdirTemp("/tmp", "d0-*")
		if err != nil {
			t.Fatalf("mkdtemp /tmp: %v", err)
		}
		sock = filepath.Join(dir, "d.sock")
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return sock
}

func startFakeRESPServer(t *testing.T, expectedPassword string) (store.RedisConnection, func(string), func(string, string), func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var (
		mu       sync.Mutex
		monitors []net.Conn
		subs     map[string][]net.Conn
		wg       sync.WaitGroup
		closed   bool
	)
	subs = make(map[string][]net.Conn)
	readRESP := func(r *bufio.Reader) ([]string, error) {
		line, err := r.ReadString('\n')
		if err != nil {
			return nil, err
		}
		line = strings.TrimRight(line, "\r\n")
		if !strings.HasPrefix(line, "*") {
			return strings.Fields(line), nil
		}
		var count int
		_, _ = fmt.Sscanf(line[1:], "%d", &count)
		args := make([]string, 0, count)
		for range count {
			hdr, err := r.ReadString('\n')
			if err != nil {
				return nil, err
			}
			var n int
			_, _ = fmt.Sscanf(strings.TrimRight(hdr, "\r\n")[1:], "%d", &n)
			buf := make([]byte, n+2)
			for off := 0; off < len(buf); {
				rd, err := r.Read(buf[off:])
				if err != nil {
					return nil, err
				}
				off += rd
			}
			args = append(args, string(buf[:n]))
		}
		return args, nil
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			wg.Add(1)
			go func(conn net.Conn) {
				defer wg.Done()
				defer func() {
					mu.Lock()
					for i, m := range monitors {
						if m == conn {
							monitors = append(monitors[:i], monitors[i+1:]...)
							break
						}
					}
					for ch, list := range subs {
						for i, sc := range list {
							if sc == conn {
								subs[ch] = append(list[:i], list[i+1:]...)
								break
							}
						}
					}
					mu.Unlock()
					_ = conn.Close()
				}()
				r := bufio.NewReader(conn)
				authed := expectedPassword == ""
				for {
					args, err := readRESP(r)
					if err != nil || len(args) == 0 {
						return
					}
					cmd := strings.ToUpper(args[0])
					switch cmd {
					case "HELLO":
						_, _ = fmt.Fprint(conn, "-ERR unknown command HELLO\r\n")
					case "AUTH":
						pw := args[len(args)-1]
						if pw == expectedPassword {
							authed = true
							_, _ = fmt.Fprint(conn, "+OK\r\n")
						} else {
							_, _ = fmt.Fprintf(conn, "-WRONGPASS bad password %s\r\n", pw)
						}
					case "PING":
						if !authed {
							_, _ = fmt.Fprint(conn, "-NOAUTH Authentication required\r\n")
							continue
						}
						_, _ = fmt.Fprint(conn, "+PONG\r\n")
					case "CLIENT":
						_, _ = fmt.Fprint(conn, "+OK\r\n")
					case "GET":
						if !authed {
							_, _ = fmt.Fprint(conn, "-NOAUTH Authentication required\r\n")
							continue
						}
						val := "dev0-live"
						_, _ = fmt.Fprintf(conn, "$%d\r\n%s\r\n", len(val), val)
					case "MONITOR":
						if !authed {
							_, _ = fmt.Fprint(conn, "-NOAUTH Authentication required\r\n")
							continue
						}
						_, _ = fmt.Fprint(conn, "+OK\r\n")
						mu.Lock()
						monitors = append(monitors, conn)
						mu.Unlock()
					case "SUBSCRIBE":
						if !authed {
							_, _ = fmt.Fprint(conn, "-NOAUTH Authentication required\r\n")
							continue
						}
						for i, ch := range args[1:] {
							mu.Lock()
							subs[ch] = append(subs[ch], conn)
							mu.Unlock()
							_, _ = fmt.Fprintf(conn, "*3\r\n$9\r\nsubscribe\r\n$%d\r\n%s\r\n:%d\r\n", len(ch), ch, i+1)
						}
					case "UNSUBSCRIBE":
						ch := ""
						if len(args) > 1 {
							ch = args[1]
						}
						_, _ = fmt.Fprintf(conn, "*3\r\n$11\r\nunsubscribe\r\n$%d\r\n%s\r\n:0\r\n", len(ch), ch)
					case "QUIT":
						_, _ = fmt.Fprint(conn, "+OK\r\n")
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
	rconn := store.RedisConnection{
		ID:        "redis-live-1",
		Label:     "Fake Redis",
		Host:      host,
		Port:      port,
		Env:       "local",
		SecretRef: "redis_secret_1",
	}
	emitMon := func(line string) {
		mu.Lock()
		list := append([]net.Conn(nil), monitors...)
		mu.Unlock()
		for _, c := range list {
			_, _ = fmt.Fprintf(c, "+%s\r\n", line)
		}
	}
	emitPubSub := func(channel, payload string) {
		mu.Lock()
		list := append([]net.Conn(nil), subs[channel]...)
		mu.Unlock()
		for _, c := range list {
			_, _ = fmt.Fprintf(c, "*3\r\n$7\r\nmessage\r\n$%d\r\n%s\r\n$%d\r\n%s\r\n", len(channel), channel, len(payload), payload)
		}
	}
	cleanup := func() {
		mu.Lock()
		if closed {
			mu.Unlock()
			return
		}
		closed = true
		for _, c := range monitors {
			_ = c.Close()
		}
		for _, list := range subs {
			for _, c := range list {
				_ = c.Close()
			}
		}
		mu.Unlock()
		_ = ln.Close()
		wg.Wait()
	}
	return rconn, emitMon, emitPubSub, cleanup
}

func TestDev0dLiveDataPlaneSQLRedisCreditsAndTeardown(t *testing.T) {
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "dev0.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	// Create a live SQLite target DB with 6 rows.
	sqlitePath := filepath.Join(tmp, "live.sqlite")
	if err := os.WriteFile(sqlitePath, []byte{}, 0o600); err != nil {
		t.Fatal(err)
	}
	sqlMgr := db.NewManager(nil)
	t.Cleanup(sqlMgr.ClosePools)
	sqlConn := store.DBConnection{ID: "sql-live-1", Label: "Live SQLite", Engine: "sqlite", FilePath: sqlitePath, Env: "local"}
	sqlRO := store.DBConnection{ID: "sql-ro-1", Label: "RO SQLite", Engine: "sqlite", FilePath: sqlitePath, Env: "local", ReadOnly: true}
	if err := st.SaveDBConnection(sqlConn); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveDBConnection(sqlRO); err != nil {
		t.Fatal(err)
	}
	if _, err := sqlMgr.RunQuery("seed", sqlConn, "", "CREATE TABLE items (id INTEGER PRIMARY KEY, name TEXT); INSERT INTO items (name) VALUES ('a'),('b'),('c'),('d'),('e'),('f')", false, 0, 0); err != nil {
		t.Fatal(err)
	}

	const redisSecret = "super-secret-redis-pw-999"
	rconn, emitMon, emitPubSub, closeRESP := startFakeRESPServer(t, redisSecret)
	defer closeRESP()
	rRO := rconn
	rRO.ID = "redis-ro-1"
	rRO.ReadOnly = true
	rProd := rconn
	rProd.ID = "redis-prod-1"
	rProd.Env = "production"
	if err := st.SaveRedisConnection(rconn); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveRedisConnection(rRO); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveRedisConnection(rProd); err != nil {
		t.Fatal(err)
	}

	secrets := &fakeSecretStore{values: map[string]string{
		"redis_secret_1": redisSecret,
	}}
	ep := testDataPlaneEndpoint(t, "livedp")
	ln, err := daemon.Listen(ep)
	if err != nil {
		t.Fatal(err)
	}
	srv := daemon.NewServer(daemon.ServerConfig{Version: "9.2.0-test", Endpoint: ep})
	broker := daemon.NewDBPoolBroker()
	dataPlane := daemon.NewDataPlaneBroker(broker, true)
	host := &daemonRuntimeHost{db: st, secret: secrets, sqlMgr: sqlMgr}
	dpExec := wireDev0DataPlane(srv, broker, dataPlane, host)
	t.Cleanup(func() {
		dataPlane.CloseAllStreams()
		dpExec.Close()
	})
	if err := daemon.RegisterIPCv8Handlers(srv, daemon.IPCv8Deps{Broker: broker, DataPlane: dataPlane}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	serveDone := make(chan error, 1)
	go func() { serveDone <- srv.Serve(ctx, ln) }()
	defer func() { cancel(); <-serveDone }() //nolint:errcheck

	client := daemon.NewClient(ep, 2*time.Second)

	// 1. Live SQL query + ReadOnly guard + pool stats without secret leakage.
	var qRes daemon.DataPlaneSQLQueryResult
	if err := client.Call(ctx, "dataplane.sql.query", daemon.DataPlaneSQLQueryRequest{ConnID: sqlConn.ID, SQL: "SELECT id, name FROM items ORDER BY id"}, &qRes); err != nil {
		t.Fatalf("dataplane.sql.query: %v", err)
	}
	if qRes.RowCount != 6 {
		t.Fatalf("expected 6 rows, got %+v", qRes)
	}
	if err := client.Call(ctx, "dataplane.sql.query", daemon.DataPlaneSQLQueryRequest{ConnID: sqlRO.ID, SQL: "DELETE FROM items"}, &qRes); err == nil {
		t.Fatal("expected read-only SQLite connection to block DELETE")
	}

	// 2. Credit-bounded live SQL stream: batchSize=2 => 3 chunks; initialCredits=1 pauses after 1.
	sqlMC, sqlMS, err := client.OpenCreditStream(ctx, "dataplane.sql.stream", daemon.DataPlaneSQLQueryRequest{
		ConnID:    sqlConn.ID,
		SQL:       "SELECT id, name FROM items ORDER BY id",
		BatchSize: 2,
		StreamID:  "live-sql-s1",
	}, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { sqlMS.Close(); _ = sqlMC.Close() }()
	fr1 := <-sqlMS.Chunks()
	var ch1 daemon.DataPlaneSQLStreamChunk
	if err := json.Unmarshal(fr1.Params, &ch1); err != nil || len(ch1.Rows) != 2 || ch1.RowIndex != 0 || ch1.Done || ch1.TotalRows != 0 || len(ch1.Columns) != 2 {
		t.Fatalf("unexpected first cursor SQL stream chunk: %+v err=%v", ch1, err)
	}
	select {
	case <-sqlMS.Chunks():
		t.Fatal("expected SQL stream paused at 1 credit")
	case <-time.After(50 * time.Millisecond):
	}
	if _, err := sqlMS.GrantCredits(ctx, 2); err != nil {
		t.Fatalf("GrantCredits SQL: %v", err)
	}
	totalRows := len(ch1.Rows)
	var finalChunk daemon.DataPlaneSQLStreamChunk
	for fr := range sqlMS.Chunks() {
		if fr.EOF {
			continue
		}
		var ch daemon.DataPlaneSQLStreamChunk
		if err := json.Unmarshal(fr.Params, &ch); err != nil {
			t.Fatal(err)
		}
		totalRows += len(ch.Rows)
		if ch.Done {
			finalChunk = ch
		}
	}
	if totalRows != 6 || !finalChunk.Done || finalChunk.TotalRows != 6 {
		t.Fatalf("expected 6 streamed rows total with done=true/totalRows=6, got rows=%d final=%+v", totalRows, finalChunk)
	}

	// 3. Live Redis exec honors KeyringStore auth, Safe Mode, ReadOnly, and scrubs secrets.
	var rRes daemon.DataPlaneRedisExecResult
	if err := client.Call(ctx, "dataplane.redis.exec", daemon.DataPlaneRedisExecRequest{ConnID: rconn.ID, Command: "GET sample"}, &rRes); err != nil || !strings.Contains(rRes.Output, "dev0-live") {
		t.Fatalf("dataplane.redis.exec GET got=%+v err=%v", rRes, err)
	}
	if err := client.Call(ctx, "dataplane.redis.exec", daemon.DataPlaneRedisExecRequest{ConnID: rconn.ID, Command: "KEYS *"}, &rRes); err == nil {
		t.Fatal("expected Safe Mode to block KEYS *")
	}
	if err := client.Call(ctx, "dataplane.redis.exec", daemon.DataPlaneRedisExecRequest{ConnID: rRO.ID, Command: "SET a b"}, &rRes); err == nil {
		t.Fatal("expected ReadOnly Redis to block SET")
	}
	// Wrong password error must be scrubbed (never contain plaintext secret).
	secrets.values["redis_secret_1"] = "leak-me-secret-token"
	dpExec.EvictPool(rconn.ID, rconn.ID, "redis")
	err = client.Call(ctx, "dataplane.redis.exec", daemon.DataPlaneRedisExecRequest{ConnID: rconn.ID, Command: "PING"}, &rRes)
	if err == nil || strings.Contains(err.Error(), "leak-me-secret-token") {
		t.Fatalf("expected scrubbed auth error, got %v", err)
	}
	secrets.values["redis_secret_1"] = redisSecret

	// 4. Redis MONITOR guards (RO + prod confirm) + redacted credit stream + clean cancel.
	roMC, roMS, err := client.OpenCreditStream(ctx, "dataplane.redis.monitor", daemon.DataPlaneRedisMonitorRequest{ConnID: rRO.ID}, 4)
	if err != nil {
		t.Fatal(err)
	}
	sawErr := false
	for fr := range roMS.Chunks() {
		if strings.Contains(strings.ToLower(string(fr.Params)), "read-only") {
			sawErr = true
		}
	}
	roMS.Close()
	_ = roMC.Close()
	if !sawErr {
		t.Fatal("expected read-only error on MONITOR stream")
	}

	prodMC, prodMS, err := client.OpenCreditStream(ctx, "dataplane.redis.monitor", daemon.DataPlaneRedisMonitorRequest{ConnID: rProd.ID, ConfirmProd: false}, 4)
	if err != nil {
		t.Fatal(err)
	}
	sawProdErr := false
	for fr := range prodMS.Chunks() {
		if strings.Contains(strings.ToLower(string(fr.Params)), "production") {
			sawProdErr = true
		}
	}
	prodMS.Close()
	_ = prodMC.Close()
	if !sawProdErr {
		t.Fatal("expected production confirm guard on MONITOR stream")
	}

	baseG := runtime.NumGoroutine()
	monMC, monMS, err := client.OpenCreditStream(ctx, "dataplane.redis.monitor", daemon.DataPlaneRedisMonitorRequest{ConnID: rconn.ID, StreamID: "live-mon-1"}, 2)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		emitMon(`1700000000.1 [0 127.0.0.1:1] "AUTH" "topsecretvalue"`)
		select {
		case fr := <-monMS.Chunks():
			var ev daemon.DataPlaneStreamEvent
			if err := json.Unmarshal(fr.Params, &ev); err != nil {
				t.Fatal(err)
			}
			// go-redis forwards MONITOR's initial "+OK" reply before command lines.
			if ev.Line == "OK" {
				continue
			}
			if strings.Contains(ev.Line, "topsecretvalue") || !strings.Contains(ev.Line, "[REDACTED]") {
				t.Fatalf("expected redacted MONITOR line, got %q", ev.Line)
			}
			goto monDone
		default:
			time.Sleep(25 * time.Millisecond)
		}
	}
	t.Fatal("timed out waiting for redacted MONITOR event")
monDone:
	monMS.Close()
	_ = monMC.Close()

	// 5. Redis PubSub stream receives published message and cancels cleanly.
	psMC, psMS, err := client.OpenCreditStream(ctx, "dataplane.redis.pubsub", daemon.DataPlaneRedisPubSubRequest{ConnID: rconn.ID, Channels: []string{"news"}, StreamID: "live-ps-1"}, 4)
	if err != nil {
		t.Fatal(err)
	}
	// Wait for ready event before publishing.
	select {
	case fr := <-psMS.Chunks():
		if !strings.Contains(string(fr.Params), `"kind":"ready"`) {
			t.Fatalf("expected ready event first, got %s", string(fr.Params))
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Pub/Sub ready event")
	}
	emitPubSub("news", "breaking-1")
	select {
	case fr := <-psMS.Chunks():
		var ev daemon.DataPlaneStreamEvent
		if err := json.Unmarshal(fr.Params, &ev); err != nil || ev.Channel != "news" || ev.Payload != "breaking-1" {
			t.Fatalf("unexpected Pub/Sub message: %+v err=%v", ev, err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Pub/Sub message")
	}
	if err := client.Call(ctx, "dataplane.stream.cancel", map[string]string{"streamId": "live-ps-1"}, nil); err != nil {
		t.Fatalf("cancel pubsub: %v", err)
	}
	psMS.Close()
	_ = psMC.Close()

	// 6. Pool eviction closes live pool cleanly and status never exposes secrets.
	var dpStatus daemon.DataPlaneStatus
	if err := client.Call(ctx, "dataplane.status", nil, &dpStatus); err != nil {
		t.Fatal(err)
	}
	rawStatus, _ := json.Marshal(dpStatus)
	if strings.Contains(string(rawStatus), redisSecret) {
		t.Fatalf("dataplane status leaked secret: %s", string(rawStatus))
	}
	if dpStatus.ActivePools < 2 || dpStatus.TotalQueries < 3 {
		t.Fatalf("expected live pool stats populated, got %+v", dpStatus)
	}
	var evAck struct {
		Evicted bool `json:"evicted"`
	}
	if err := client.Call(ctx, "dataplane.pool.evict", map[string]any{"poolId": sqlConn.ID, "force": true}, &evAck); err != nil || !evAck.Evicted {
		t.Fatalf("dataplane.pool.evict got=%+v err=%v", evAck, err)
	}
	// Wait for stream teardowns (fast <1ms close with pure-stdlib RESP2 client) and check goroutine count.
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(dataPlane.ListStreams("")) == 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if active := dataPlane.ListStreams(""); len(active) != 0 {
		t.Fatalf("expected 0 active streams after teardown, got %+v", active)
	}
	time.Sleep(100 * time.Millisecond)
	if after := runtime.NumGoroutine(); after > baseG+4 {
		t.Fatalf("possible goroutine leak after stream teardown: before=%d after=%d", baseG, after)
	}
}

func TestRESP2LineCapAppErrorPreservesConnAndHonorsContext(t *testing.T) {
	// 1. Line cap rejects oversized RESP simple strings without unbounded allocation.
	oversized := "+" + strings.Repeat("A", maxRESPLineBytes+64) + "\r\n"
	if _, err := readRESPValue(bufio.NewReader(strings.NewReader(oversized)), 0); err == nil || !strings.Contains(err.Error(), "maximum length") {
		t.Fatalf("expected line-length cap error, got %v", err)
	}
	// Top-level error returns *respReplyError; nested array error does not.
	var replyErr *respReplyError
	if _, err := readRESPValue(bufio.NewReader(strings.NewReader("-WRONGTYPE bad\r\n")), 0); err == nil {
		t.Fatal("expected error for -WRONGTYPE")
	} else if !errors.As(err, &replyErr) {
		t.Fatalf("expected *respReplyError at depth 0, got %T", err)
	}
	replyErr = nil
	if _, err := readRESPValue(bufio.NewReader(strings.NewReader("*2\r\n-ERR boom\r\n+OK\r\n")), 0); err == nil {
		t.Fatal("expected error for array containing error")
	} else if errors.As(err, &replyErr) {
		t.Fatalf("expected non-*respReplyError for nested array error, got %T", err)
	}

	// 2. Fake server counting accepted connections to prove -ERR/-WRONGTYPE preserve pooled conn
	// and SLOW sleeps to prove caller ctx deadline is honored.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	var accepts atomic.Int32
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			accepts.Add(1)
			go func(conn net.Conn) {
				defer func() { _ = conn.Close() }()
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
					switch strings.ToUpper(args[0]) {
					case "BAD":
						_, _ = fmt.Fprint(conn, "-ERR unknown command BAD\r\n")
					case "WRONG":
						_, _ = fmt.Fprint(conn, "-WRONGTYPE Operation against a key holding the wrong kind of value\r\n")
					case "SLOW":
						time.Sleep(400 * time.Millisecond)
						_, _ = fmt.Fprint(conn, "+DONE\r\n")
					default:
						_, _ = fmt.Fprint(conn, "+PONG\r\n")
					}
				}
			}(c)
		}
	}()

	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "dev0.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	host, portStr, _ := net.SplitHostPort(ln.Addr().String())
	var port int
	_, _ = fmt.Sscanf(portStr, "%d", &port)
	if err := st.SaveRedisConnection(store.RedisConnection{ID: "r-pool", Label: "Pool Test", Host: host, Port: port, Env: "local"}); err != nil {
		t.Fatal(err)
	}

	exec := newDev0DataPlaneExecutor(st, nil, nil, nil)
	defer exec.Close()
	ctx := context.Background()

	if _, _, err := exec.ExecRedis(ctx, daemon.DataPlaneRedisExecRequest{ConnID: "r-pool", Command: "PING"}); err != nil {
		t.Fatalf("PING 1: %v", err)
	}
	if _, _, err := exec.ExecRedis(ctx, daemon.DataPlaneRedisExecRequest{ConnID: "r-pool", Command: "BAD"}); err == nil || !strings.Contains(err.Error(), "unknown command") {
		t.Fatalf("expected -ERR, got %v", err)
	}
	if _, _, err := exec.ExecRedis(ctx, daemon.DataPlaneRedisExecRequest{ConnID: "r-pool", Command: "WRONG"}); err == nil || !strings.Contains(err.Error(), "WRONGTYPE") {
		t.Fatalf("expected -WRONGTYPE, got %v", err)
	}
	if _, _, err := exec.ExecRedis(ctx, daemon.DataPlaneRedisExecRequest{ConnID: "r-pool", Command: "PING"}); err != nil {
		t.Fatalf("PING 2: %v", err)
	}
	if got := accepts.Load(); got != 1 {
		t.Fatalf("expected 1 pooled TCP connection preserved across -ERR/-WRONGTYPE, got %d accepts", got)
	}

	// Concurrent PINGs exercise pooledRESPConn.lastUsed under -race.
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 5 {
				_, _, _ = exec.ExecRedis(ctx, daemon.DataPlaneRedisExecRequest{ConnID: "r-pool", Command: "PING"})
			}
		}()
	}
	wg.Wait()

	// Caller ctx deadline (80ms) must abort SLOW (400ms) well before the 8s default.
	shortCtx, cancel := context.WithTimeout(ctx, 80*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, _, err := exec.ExecRedis(shortCtx, daemon.DataPlaneRedisExecRequest{ConnID: "r-pool", Command: "SLOW"}); err == nil {
		t.Fatal("expected short caller ctx deadline to abort SLOW command")
	}
	if elapsed := time.Since(start); elapsed > 300*time.Millisecond {
		t.Fatalf("expected SLOW aborted near 80ms caller deadline, took %v", elapsed)
	}
}

func TestStreamSQLCursorEdgeCasesAndCancel(t *testing.T) {
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "dev0.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	sqlitePath := filepath.Join(tmp, "cursor.sqlite")
	if err := os.WriteFile(sqlitePath, []byte{}, 0o600); err != nil {
		t.Fatal(err)
	}
	sqlMgr := db.NewManager(nil)
	t.Cleanup(sqlMgr.ClosePools)
	conn := store.DBConnection{ID: "sql-cur", Label: "Cursor DB", Engine: "sqlite", FilePath: sqlitePath, Env: "local"}
	roConn := store.DBConnection{ID: "sql-cur-ro", Label: "Cursor RO", Engine: "sqlite", FilePath: sqlitePath, Env: "local", ReadOnly: true}
	if err := st.SaveDBConnection(conn); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveDBConnection(roConn); err != nil {
		t.Fatal(err)
	}
	if _, err := sqlMgr.RunQuery("seed", conn, "", "CREATE TABLE nums (n INTEGER PRIMARY KEY)", false, 0, 0); err != nil {
		t.Fatal(err)
	}
	exec := newDev0DataPlaneExecutor(st, nil, sqlMgr, nil)
	defer exec.Close()
	ctx := context.Background()

	// 1. 0 rows emits single done chunk with columns.
	var emptyChunks []daemon.DataPlaneSQLStreamChunk
	_, _, _, err = exec.StreamSQL(ctx, "s-empty", daemon.DataPlaneSQLQueryRequest{ConnID: conn.ID, SQL: "SELECT n FROM nums", BatchSize: 5}, func(ch daemon.DataPlaneSQLStreamChunk) error {
		emptyChunks = append(emptyChunks, ch)
		return nil
	})
	if err != nil || len(emptyChunks) != 1 || !emptyChunks[0].Done || emptyChunks[0].TotalRows != 0 || len(emptyChunks[0].Columns) != 1 {
		t.Fatalf("unexpected empty cursor stream: chunks=%+v err=%v", emptyChunks, err)
	}

	// 2. Write statement uses ExecContext and returns affected_rows chunk.
	var writeChunks []daemon.DataPlaneSQLStreamChunk
	_, _, _, err = exec.StreamSQL(ctx, "s-write", daemon.DataPlaneSQLQueryRequest{ConnID: conn.ID, SQL: "INSERT INTO nums (n) VALUES (1),(2),(3)"}, func(ch daemon.DataPlaneSQLStreamChunk) error {
		writeChunks = append(writeChunks, ch)
		return nil
	})
	if err != nil || len(writeChunks) != 1 || !writeChunks[0].Done || writeChunks[0].AffectedRows != 3 {
		t.Fatalf("unexpected write cursor stream: chunks=%+v err=%v", writeChunks, err)
	}

	// 3. ReadOnly and SafeMode guards enforced before query execution.
	if _, _, _, err := exec.StreamSQL(ctx, "s-ro", daemon.DataPlaneSQLQueryRequest{ConnID: roConn.ID, SQL: "DELETE FROM nums WHERE n = 1"}, func(daemon.DataPlaneSQLStreamChunk) error { return nil }); err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Fatalf("expected read-only guard error, got %v", err)
	}
	safeOn := true
	if _, _, _, err := exec.StreamSQL(ctx, "s-safe", daemon.DataPlaneSQLQueryRequest{ConnID: conn.ID, SQL: "DROP TABLE nums", SafeMode: &safeOn}, func(daemon.DataPlaneSQLStreamChunk) error { return nil }); err == nil || !strings.Contains(err.Error(), "Safe Mode") {
		t.Fatalf("expected Safe Mode guard error, got %v", err)
	}

	// 4. Mid-stream cancellation on a 200-row recursive CTE stops cursor after batch 1.
	sCtx, cancel := context.WithCancel(ctx)
	var seen int
	_, _, _, err = exec.StreamSQL(sCtx, "s-cancel", daemon.DataPlaneSQLQueryRequest{
		ConnID:    conn.ID,
		SQL:       "WITH RECURSIVE cnt(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM cnt WHERE x < 200) SELECT x FROM cnt",
		BatchSize: 5,
		Limit:     200,
	}, func(ch daemon.DataPlaneSQLStreamChunk) error {
		seen++
		if ch.Done || ch.TotalRows != 0 || len(ch.Rows) != 5 {
			t.Fatalf("expected unbuffered first batch of 5 rows with Done=false TotalRows=0, got %+v", ch)
		}
		cancel()
		return sCtx.Err()
	})
	if err == nil || seen != 1 {
		t.Fatalf("expected cancel after 1 batch, got seen=%d err=%v", seen, err)
	}

	// 5. dpReturnsResultRows matches query vs exec statements (comments, literals, RETURNING).
	if !dpReturnsResultRows("-- comment\nSELECT 1") || !dpReturnsResultRows("/* block */ WITH x AS (SELECT 1) SELECT * FROM x") || !dpReturnsResultRows("INSERT INTO t VALUES (1) RETURNING id") {
		t.Fatal("expected query statements and RETURNING to return rows")
	}
	if dpReturnsResultRows("INSERT INTO t VALUES ('SELECT 1')") || dpReturnsResultRows("UPDATE t SET v = 'RETURNING'") {
		t.Fatal("expected plain DML with keywords inside string literals not to return rows")
	}
}
