package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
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
	if err := json.Unmarshal(fr1.Params, &ch1); err != nil || len(ch1.Rows) != 2 || ch1.TotalRows != 6 {
		t.Fatalf("unexpected first SQL stream chunk: %+v err=%v", ch1, err)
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
	for fr := range sqlMS.Chunks() {
		if fr.EOF {
			continue
		}
		var ch daemon.DataPlaneSQLStreamChunk
		if err := json.Unmarshal(fr.Params, &ch); err != nil {
			t.Fatal(err)
		}
		totalRows += len(ch.Rows)
	}
	if totalRows != 6 {
		t.Fatalf("expected 6 streamed rows total, got %d", totalRows)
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
