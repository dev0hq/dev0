package redisx

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/store"
)

func startFakeStatsRedis(t *testing.T) (store.DBConnection, *[]string, *sync.Mutex, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	var mu sync.Mutex
	var seenCmds []string
	memSizes := map[string]int64{
		"session:1": 512,
		"session:2": 128,
		"cache:big": 4096,
		"gone:key":  0,
	}
	keyTypes := map[string]string{
		"session:1": "hash",
		"session:2": "string",
		"cache:big": "string",
		"gone:key":  "none",
	}

	writeStr := func(w *bufio.Writer, s string) {
		fmt.Fprintf(w, "$%d\r\n%s\r\n", len(s), s)
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			nc, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer func() { _ = conn.Close() }()
				r := bufio.NewReader(conn)
				w := bufio.NewWriter(conn)
				for {
					args, err := readRESPCommand(r)
					if err != nil || len(args) == 0 {
						return
					}
					op := strings.ToUpper(args[0])
					mu.Lock()
					seenCmds = append(seenCmds, strings.Join(args, " "))
					mu.Unlock()

					switch op {
					case "HELLO":
						fmt.Fprint(w, "-ERR unknown command 'HELLO'\r\n")
					case "CLIENT", "PING":
						if op == "PING" {
							fmt.Fprint(w, "+PONG\r\n")
						} else {
							fmt.Fprint(w, "+OK\r\n")
						}
					case "SCAN":
						cursor := "0"
						if len(args) > 1 {
							cursor = args[1]
						}
						if cursor == "0" {
							// Intentionally duplicate session:1 across batches to test dedup.
							fmt.Fprint(w, "*2\r\n$1\r\n1\r\n*2\r\n")
							writeStr(w, "session:1")
							writeStr(w, "session:2")
						} else {
							fmt.Fprint(w, "*2\r\n$1\r\n0\r\n*3\r\n")
							writeStr(w, "session:1")
							writeStr(w, "cache:big")
							writeStr(w, "gone:key")
						}
					case "MEMORY":
						if len(args) >= 3 && strings.EqualFold(args[1], "USAGE") {
							k := args[2]
							if k == "gone:key" {
								fmt.Fprint(w, "$-1\r\n")
							} else {
								fmt.Fprintf(w, ":%d\r\n", memSizes[k])
							}
						} else {
							fmt.Fprint(w, "-ERR bad MEMORY subcommand\r\n")
						}
					case "TYPE":
						typ := "none"
						if len(args) >= 2 {
							if v, ok := keyTypes[args[1]]; ok {
								typ = v
							}
						}
						fmt.Fprintf(w, "+%s\r\n", typ)
					case "SLOWLOG":
						if len(args) >= 3 && strings.EqualFold(args[1], "GET") {
							ts := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC).Unix()
							// Return 2 entries to verify shape and read-only safety.
							fmt.Fprintf(w, "*2\r\n")
							fmt.Fprintf(w, "*4\r\n:42\r\n:%d\r\n:15500\r\n*2\r\n", ts)
							writeStr(w, "HGETALL")
							writeStr(w, "session:1")
							fmt.Fprintf(w, "*4\r\n:41\r\n:%d\r\n:12000\r\n*1\r\n", ts-10)
							writeStr(w, "INFO")
						} else {
							fmt.Fprint(w, "-ERR bad SLOWLOG\r\n")
						}
					default:
						fmt.Fprintf(w, "-ERR unexpected command %s\r\n", op)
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
		ID:       "r-stats",
		Label:    "Fake Redis",
		Engine:   "redis",
		Host:     "127.0.0.1",
		Port:     port,
		ReadOnly: true,
		TLSMode:  "disable",
	}
	cleanup := func() {
		EvictPool(conn.ID)
		_ = ln.Close()
		<-done
	}
	return conn, &seenCmds, &mu, cleanup
}

func TestSampleMemoryUsageAndSlowlog(t *testing.T) {
	conn, seenCmds, mu, cleanup := startFakeStatsRedis(t)
	defer cleanup()

	stats, err := SampleMemoryUsage(context.Background(), conn, "", 10)
	if err != nil {
		t.Fatalf("SampleMemoryUsage: %v", err)
	}
	if stats.SampledKeys != 3 {
		t.Fatalf("expected 3 sampled keys (deduped, nil skipped), got %+v", stats)
	}
	if stats.TotalBytes != 4096+512+128 {
		t.Fatalf("expected total 4736 bytes, got %+v", stats)
	}
	if len(stats.TopKeys) != 3 || stats.TopKeys[0].Key != "cache:big" || stats.TopKeys[0].Bytes != 4096 || stats.TopKeys[1].Type != "hash" {
		t.Fatalf("unexpected TopKeys ordering/metadata: %+v", stats.TopKeys)
	}

	// Verify maxKeys cap works cleanly.
	capped, err := SampleMemoryUsage(context.Background(), conn, "", 2)
	if err != nil {
		t.Fatalf("SampleMemoryUsage capped: %v", err)
	}
	if capped.SampledKeys != 2 {
		t.Fatalf("expected capped sample of 2 keys, got %+v", capped)
	}

	// Verify Slowlog parsing and count cap.
	entries, err := GetSlowlog(context.Background(), conn, "", 999)
	if err != nil {
		t.Fatalf("GetSlowlog: %v", err)
	}
	if len(entries) != 2 || entries[0].ID != 42 || entries[0].DurationUs != 15500 || entries[0].Timestamp != "2026-12-20T12:00:00Z" {
		t.Fatalf("unexpected slowlog entries: %+v", entries)
	}
	if len(entries[0].Args) != 2 || entries[0].Args[0] != "HGETALL" || entries[0].Args[1] != "session:1" {
		t.Fatalf("unexpected slowlog args: %+v", entries[0].Args)
	}

	// Ensure SLOWLOG GET was capped at 128 and no dangerous commands were issued.
	mu.Lock()
	cmds := append([]string(nil), (*seenCmds)...)
	mu.Unlock()
	foundCappedSlowlog := false
	for _, cmd := range cmds {
		upper := strings.ToUpper(cmd)
		if strings.HasPrefix(upper, "KEYS ") {
			t.Fatalf("forbidden KEYS command executed: %s", cmd)
		}
		if upper == "SLOWLOG GET 128" {
			foundCappedSlowlog = true
		}
	}
	if !foundCappedSlowlog {
		t.Fatalf("expected SLOWLOG GET 128 cap, got commands: %v", cmds)
	}
}

func TestSampleMemoryUsageSurfacesCommandErrors(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			nc, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer func() { _ = conn.Close() }()
				r := bufio.NewReader(conn)
				w := bufio.NewWriter(conn)
				for {
					args, err := readRESPCommand(r)
					if err != nil || len(args) == 0 {
						return
					}
					switch strings.ToUpper(args[0]) {
					case "HELLO":
						fmt.Fprint(w, "-ERR unknown command 'HELLO'\r\n")
					case "CLIENT":
						fmt.Fprint(w, "+OK\r\n")
					case "SCAN":
						fmt.Fprint(w, "*2\r\n$1\r\n0\r\n*1\r\n$3\r\nfoo\r\n")
					case "MEMORY":
						fmt.Fprint(w, "-ERR unknown command 'MEMORY'\r\n")
					case "TYPE":
						fmt.Fprint(w, "+string\r\n")
					default:
						fmt.Fprint(w, "+OK\r\n")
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
		ID:       "r-stats-err",
		Label:    "Old Redis",
		Engine:   "redis",
		Host:     "127.0.0.1",
		Port:     port,
		ReadOnly: true,
		TLSMode:  "disable",
	}
	defer func() {
		EvictPool(conn.ID)
		_ = ln.Close()
		<-done
	}()

	if _, err := SampleMemoryUsage(context.Background(), conn, "", 10); err == nil {
		t.Fatal("expected MEMORY USAGE command error to be surfaced")
	} else if !strings.Contains(err.Error(), "MEMORY") {
		t.Fatalf("expected MEMORY error message, got %v", err)
	}
}

func TestGetSlowlogRedactsSecrets(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	writeStr := func(w *bufio.Writer, s string) {
		fmt.Fprintf(w, "$%d\r\n%s\r\n", len(s), s)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			nc, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer func() { _ = conn.Close() }()
				r := bufio.NewReader(conn)
				w := bufio.NewWriter(conn)
				for {
					args, err := readRESPCommand(r)
					if err != nil || len(args) == 0 {
						return
					}
					switch strings.ToUpper(args[0]) {
					case "HELLO":
						fmt.Fprint(w, "-ERR unknown command 'HELLO'\r\n")
					case "CLIENT":
						fmt.Fprint(w, "+OK\r\n")
					case "SLOWLOG":
						ts := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC).Unix()
						fmt.Fprintf(w, "*4\r\n")
						fmt.Fprintf(w, "*4\r\n:4\r\n:%d\r\n:100\r\n*2\r\n", ts)
						writeStr(w, "AUTH")
						writeStr(w, "superauthsecret")
						fmt.Fprintf(w, "*4\r\n:3\r\n:%d\r\n:100\r\n*4\r\n", ts)
						writeStr(w, "CONFIG")
						writeStr(w, "SET")
						writeStr(w, "requirepass")
						writeStr(w, "reqpasssecret")
						fmt.Fprintf(w, "*4\r\n:2\r\n:%d\r\n:100\r\n*4\r\n", ts)
						writeStr(w, "ACL")
						writeStr(w, "SETUSER")
						writeStr(w, "alice")
						writeStr(w, ">aclsecret")
						fmt.Fprintf(w, "*4\r\n:1\r\n:%d\r\n:100\r\n*3\r\n", ts)
						writeStr(w, "SET")
						writeStr(w, "db_pass")
						writeStr(w, "dbpasssecret")
					default:
						fmt.Fprint(w, "+OK\r\n")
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
		ID:       "r-slowlog-redact",
		Label:    "Slowlog Redact",
		Engine:   "redis",
		Host:     "127.0.0.1",
		Port:     port,
		ReadOnly: true,
		TLSMode:  "disable",
	}
	defer func() {
		EvictPool(conn.ID)
		_ = ln.Close()
		<-done
	}()

	entries, err := GetSlowlog(context.Background(), conn, "", 10)
	if err != nil {
		t.Fatalf("GetSlowlog: %v", err)
	}
	joined := fmt.Sprintf("%+v", entries)
	for _, secret := range []string{"superauthsecret", "reqpasssecret", "aclsecret", "dbpasssecret"} {
		if strings.Contains(joined, secret) {
			t.Fatalf("expected slowlog secret %q redacted, got %s", secret, joined)
		}
	}
}
