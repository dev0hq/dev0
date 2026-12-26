package redisx

import (
	"bufio"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/dev0hq/dev0/internal/store"
)

func startFakeStreamsV2RESPServer(t *testing.T) (store.DBConnection, *[]string, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		seenCmds []string
	)

	writeBulk := func(w *bufio.Writer, s string) {
		_, _ = fmt.Fprintf(w, "$%d\r\n%s\r\n", len(s), s)
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			nc, err := ln.Accept()
			if err != nil {
				return
			}
			wg.Add(1)
			go func(c net.Conn) {
				defer wg.Done()
				defer func() { _ = c.Close() }()
				r := bufio.NewReader(c)
				w := bufio.NewWriter(c)
				for {
					args, err := readRESPCommand(r)
					if err != nil || len(args) == 0 {
						return
					}
					cmd := strings.ToUpper(args[0])
					mu.Lock()
					seenCmds = append(seenCmds, strings.Join(args, " "))
					mu.Unlock()
					switch cmd {
					case "HELLO":
						_, _ = fmt.Fprint(w, "-ERR unknown command 'HELLO'\r\n")
					case "CLIENT":
						_, _ = fmt.Fprint(w, "+OK\r\n")
					case "PING":
						_, _ = fmt.Fprint(w, "+PONG\r\n")
					case "XLEN":
						_, _ = fmt.Fprint(w, ":3\r\n")
					case "XREVRANGE":
						_, _ = fmt.Fprint(w, "*2\r\n")
						_, _ = fmt.Fprint(w, "*2\r\n")
						writeBulk(w, "1700000002-0")
						_, _ = fmt.Fprint(w, "*2\r\n")
						writeBulk(w, "event")
						writeBulk(w, "second")
						_, _ = fmt.Fprint(w, "*2\r\n")
						writeBulk(w, "1700000001-0")
						_, _ = fmt.Fprint(w, "*2\r\n")
						writeBulk(w, "event")
						writeBulk(w, "first")
					case "XTRIM":
						_, _ = fmt.Fprint(w, ":2\r\n")
					case "XINFO":
						// 1 group with 6 key-value pairs
						_, _ = fmt.Fprint(w, "*1\r\n*12\r\n")
						writeBulk(w, "name")
						writeBulk(w, "workers")
						writeBulk(w, "consumers")
						_, _ = fmt.Fprint(w, ":2\r\n")
						writeBulk(w, "pending")
						_, _ = fmt.Fprint(w, ":1\r\n")
						writeBulk(w, "last-delivered-id")
						writeBulk(w, "1700000002-0")
						writeBulk(w, "entries-read")
						_, _ = fmt.Fprint(w, ":5\r\n")
						writeBulk(w, "lag")
						_, _ = fmt.Fprint(w, ":0\r\n")
					case "XPENDING":
						// 1 pending item: [id, consumer, idleMs, deliveryCount]
						_, _ = fmt.Fprint(w, "*1\r\n*4\r\n")
						writeBulk(w, "1700000002-0")
						writeBulk(w, "worker-1")
						_, _ = fmt.Fprint(w, ":4200\r\n")
						_, _ = fmt.Fprint(w, ":3\r\n")
					case "XACK":
						_, _ = fmt.Fprint(w, ":1\r\n")
					case "PUBLISH":
						_, _ = fmt.Fprint(w, ":4\r\n")
					case "XGROUP":
						if len(args) >= 2 && strings.EqualFold(args[1], "DESTROY") {
							_, _ = fmt.Fprint(w, ":1\r\n")
						} else {
							_, _ = fmt.Fprint(w, "+OK\r\n")
						}
					case "XCLAIM":
						_, _ = fmt.Fprint(w, "*1\r\n*2\r\n")
						writeBulk(w, "1700000002-0")
						_, _ = fmt.Fprint(w, "*2\r\n")
						writeBulk(w, "job")
						writeBulk(w, "claimed")
					case "XAUTOCLAIM":
						_, _ = fmt.Fprint(w, "*3\r\n")
						writeBulk(w, "0-0")
						_, _ = fmt.Fprint(w, "*1\r\n*2\r\n")
						writeBulk(w, "1700000003-0")
						_, _ = fmt.Fprint(w, "*2\r\n")
						writeBulk(w, "job")
						writeBulk(w, "auto")
						_, _ = fmt.Fprint(w, "*1\r\n")
						writeBulk(w, "1700000000-0")
					default:
						_, _ = fmt.Fprint(w, "+OK\r\n")
					}
					if err := w.Flush(); err != nil {
						return
					}
				}
			}(nc)
		}
	}()

	_, portStr, _ := net.SplitHostPort(ln.Addr().String())
	port, _ := strconv.Atoi(portStr)
	conn := store.DBConnection{
		ID:     "stream-v2-test",
		Label:  "local-redis",
		Engine: "redis",
		Host:   "127.0.0.1",
		Port:   port,
		Env:    "local",
	}
	return conn, &seenCmds, func() {
		_ = ln.Close()
		wg.Wait()
	}
}

func TestStreamsV2OperationsAndGuards(t *testing.T) {
	conn, seenCmds, cleanup := startFakeStreamsV2RESPServer(t)
	defer cleanup()

	c := NewClient(nil)
	defer c.ClosePools()

	// 1. XREVRANGE newest-first
	rev, err := c.StreamRevRange(conn, "", "orders", "+", "-", 20)
	if err != nil {
		t.Fatalf("StreamRevRange failed: %v", err)
	}
	if rev.Length != 3 || len(rev.Entries) != 2 || rev.Entries[0].ID != "1700000002-0" || rev.Entries[0].Values["event"] != "second" {
		t.Fatalf("unexpected rev range result: %+v", rev)
	}

	// 2. XTRIM MAXLEN ~
	trimmed, err := c.StreamTrim(conn, "", "orders", 100, true, true)
	if err != nil || trimmed != 2 {
		t.Fatalf("StreamTrim failed: trimmed=%d err=%v", trimmed, err)
	}

	// 3. XINFO GROUPS
	groups, err := c.StreamInfoGroups(conn, "", "orders")
	if err != nil || len(groups) != 1 {
		t.Fatalf("StreamInfoGroups failed: groups=%+v err=%v", groups, err)
	}
	if groups[0].Name != "workers" || groups[0].Consumers != 2 || groups[0].Pending != 1 || groups[0].LastDeliveredID != "1700000002-0" {
		t.Fatalf("unexpected group info: %+v", groups[0])
	}

	// 4. XPENDING
	pending, err := c.StreamPending(conn, "", "orders", "workers", 20)
	if err != nil || len(pending) != 1 {
		t.Fatalf("StreamPending failed: pending=%+v err=%v", pending, err)
	}
	if pending[0].ID != "1700000002-0" || pending[0].Consumer != "worker-1" || pending[0].IdleMs != 4200 || pending[0].RetryCount != 3 {
		t.Fatalf("unexpected pending entry: %+v", pending[0])
	}

	// 5. XACK
	acked, err := c.StreamAck(conn, "", "orders", "workers", []string{"1700000002-0"}, true)
	if err != nil || acked != 1 {
		t.Fatalf("StreamAck failed: acked=%d err=%v", acked, err)
	}

	// 6. PUBLISH
	receivers, err := c.Publish(conn, "", "events:orders", `{"id":1}`, true)
	if err != nil || receivers != 4 {
		t.Fatalf("Publish failed: receivers=%d err=%v", receivers, err)
	}

	// Verify XTRIM sent approx (~) flag
	foundApproxTrim := false
	for _, cmd := range *seenCmds {
		up := strings.ToUpper(cmd)
		if strings.Contains(up, "XTRIM") && strings.Contains(up, "MAXLEN") && strings.Contains(up, "~") {
			foundApproxTrim = true
			break
		}
	}
	if !foundApproxTrim {
		t.Fatalf("expected approximate XTRIM MAXLEN ~ command, saw: %v", *seenCmds)
	}

	// Read-only guards
	roConn := conn
	roConn.ReadOnly = true
	if _, err := c.StreamTrim(roConn, "", "orders", 10, true, true); err == nil {
		t.Fatal("expected StreamTrim blocked on read-only connection")
	}
	if _, err := c.StreamAck(roConn, "", "orders", "workers", []string{"1700000002-0"}, true); err == nil {
		t.Fatal("expected StreamAck blocked on read-only connection")
	}
	if _, err := c.Publish(roConn, "", "events:orders", "hi", true); err == nil {
		t.Fatal("expected Publish blocked on read-only connection")
	}
	// Read-only inspection commands MUST still succeed on read-only connections.
	if _, err := c.StreamInfoGroups(roConn, "", "orders"); err != nil {
		t.Fatalf("expected StreamInfoGroups allowed on read-only connection, got %v", err)
	}
	if _, err := c.StreamPending(roConn, "", "orders", "workers", 10); err != nil {
		t.Fatalf("expected StreamPending allowed on read-only connection, got %v", err)
	}

	// Wave 2 consumer group mutations: XGROUP CREATE/DESTROY, XCLAIM, XAUTOCLAIM
	if err := c.StreamGroupCreate(conn, "", "orders", "g-new", "0-0", true, true); err != nil {
		t.Fatalf("StreamGroupCreate failed: %v", err)
	}
	destroyed, err := c.StreamGroupDestroy(conn, "", "orders", "g-new", true)
	if err != nil || destroyed != 1 {
		t.Fatalf("StreamGroupDestroy failed: destroyed=%d err=%v", destroyed, err)
	}
	claimed, err := c.StreamClaim(conn, "", "orders", "workers", "worker-2", 1000, []string{"1700000002-0"}, true)
	if err != nil || len(claimed) != 1 || claimed[0].Values["job"] != "claimed" {
		t.Fatalf("StreamClaim failed: claimed=%+v err=%v", claimed, err)
	}
	autoRes, err := c.StreamAutoClaim(conn, "", "orders", "workers", "worker-2", 5000, "0-0", 10, true)
	if err != nil || autoRes.NextStart != "0-0" || len(autoRes.Entries) != 1 || autoRes.Entries[0].Values["job"] != "auto" || len(autoRes.DeletedIDs) != 1 || autoRes.DeletedIDs[0] != "1700000000-0" {
		t.Fatalf("StreamAutoClaim failed: res=%+v err=%v", autoRes, err)
	}

	// Read-only guards on new consumer group mutating ops
	if err := c.StreamGroupCreate(roConn, "", "orders", "g-new", "$", false, true); err == nil {
		t.Fatal("expected StreamGroupCreate blocked on read-only connection")
	}
	if _, err := c.StreamGroupDestroy(roConn, "", "orders", "g-new", true); err == nil {
		t.Fatal("expected StreamGroupDestroy blocked on read-only connection")
	}
	if _, err := c.StreamClaim(roConn, "", "orders", "workers", "w2", 0, []string{"1-0"}, true); err == nil {
		t.Fatal("expected StreamClaim blocked on read-only connection")
	}
	if _, err := c.StreamAutoClaim(roConn, "", "orders", "workers", "w2", 0, "0-0", 10, true); err == nil {
		t.Fatal("expected StreamAutoClaim blocked on read-only connection")
	}

	// Lag alerts evaluation
	alerts := EvaluateStreamLagAlerts([]StreamGroupInfo{
		{Name: "ok", Lag: 5, Pending: 1},
		{Name: "slow", Lag: 150, Pending: 10},
		{Name: "stuck", Lag: 600, Pending: 50},
	}, 100)
	if len(alerts) != 2 || alerts[0].Group != "slow" || alerts[0].Severity != "warn" || alerts[1].Group != "stuck" || alerts[1].Severity != "err" {
		t.Fatalf("unexpected lag alerts: %+v", alerts)
	}
}
