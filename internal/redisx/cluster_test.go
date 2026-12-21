package redisx

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"

	"github.com/dev0hq/dev0/internal/store"
)

type fakeClusterShard struct {
	ln    net.Listener
	addr  string
	host  string
	port  int
	pages map[string]struct {
		next string
		keys []string
	}
	memBytes map[string]int64
	dbSize   int64
}

func startFakeCluster(t *testing.T) (store.DBConnection, func()) {
	t.Helper()

	ln1, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen shard 1: %v", err)
	}
	ln2, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		_ = ln1.Close()
		t.Fatalf("listen shard 2: %v", err)
	}

	s1Addr := ln1.Addr().(*net.TCPAddr)
	s2Addr := ln2.Addr().(*net.TCPAddr)

	shards := []*fakeClusterShard{
		{
			ln:   ln1,
			addr: s1Addr.String(),
			host: "127.0.0.1",
			port: s1Addr.Port,
			pages: map[string]struct {
				next string
				keys []string
			}{
				"0":  {next: "10", keys: []string{"shard0:a", "shard0:b"}},
				"10": {next: "0", keys: []string{"shard0:c"}},
			},
			memBytes: map[string]int64{"shard0:a": 100, "shard0:b": 200, "shard0:c": 300},
			dbSize:   3,
		},
		{
			ln:   ln2,
			addr: s2Addr.String(),
			host: "127.0.0.1",
			port: s2Addr.Port,
			pages: map[string]struct {
				next string
				keys []string
			}{
				"0": {next: "0", keys: []string{"shard1:x", "shard1:y"}},
			},
			memBytes: map[string]int64{"shard1:x": 1024, "shard1:y": 512},
			dbSize:   2,
		},
	}

	// Sort by addr so shard0 always has lower addr string for deterministic assertions.
	if shards[0].addr > shards[1].addr {
		shards[0], shards[1] = shards[1], shards[0]
		shards[0].pages = map[string]struct {
			next string
			keys []string
		}{
			"0":  {next: "10", keys: []string{"shard0:a", "shard0:b"}},
			"10": {next: "0", keys: []string{"shard0:c"}},
		}
		shards[0].memBytes = map[string]int64{"shard0:a": 100, "shard0:b": 200, "shard0:c": 300}
		shards[0].dbSize = 3
		shards[1].pages = map[string]struct {
			next string
			keys []string
		}{
			"0": {next: "0", keys: []string{"shard1:x", "shard1:y"}},
		}
		shards[1].memBytes = map[string]int64{"shard1:x": 1024, "shard1:y": 512}
		shards[1].dbSize = 2
	}

	allMem := map[string]int64{
		"shard0:a": 100, "shard0:b": 200, "shard0:c": 300,
		"shard1:x": 1024, "shard1:y": 512,
	}

	writeStr := func(w *bufio.Writer, s string) {
		fmt.Fprintf(w, "$%d\r\n%s\r\n", len(s), s)
	}

	var wg sync.WaitGroup
	for idx, sh := range shards {
		wg.Add(1)
		go func(shardIdx int, s *fakeClusterShard) {
			defer wg.Done()
			for {
				nc, err := s.ln.Accept()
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
						switch op {
						case "HELLO":
							fmt.Fprint(w, "-ERR unknown command 'HELLO'\r\n")
						case "PING":
							fmt.Fprint(w, "+PONG\r\n")
						case "CLIENT", "READONLY":
							fmt.Fprint(w, "+OK\r\n")
						case "CLUSTER":
							if len(args) >= 2 && strings.EqualFold(args[1], "SLOTS") {
								// 2 slot ranges covering 0..8191 on shards[0] and 8192..16383 on shards[1]
								fmt.Fprint(w, "*2\r\n")
								fmt.Fprint(w, "*3\r\n:0\r\n:8191\r\n*2\r\n")
								writeStr(w, shards[0].host)
								fmt.Fprintf(w, ":%d\r\n", shards[0].port)
								fmt.Fprint(w, "*3\r\n:8192\r\n:16383\r\n*2\r\n")
								writeStr(w, shards[1].host)
								fmt.Fprintf(w, ":%d\r\n", shards[1].port)
							} else {
								fmt.Fprint(w, "+OK\r\n")
							}
						case "INFO":
							writeStr(w, "# Server\r\nredis_version:7.2.5\r\n")
						case "DBSIZE":
							fmt.Fprintf(w, ":%d\r\n", s.dbSize)
						case "SCAN":
							cur := "0"
							if len(args) > 1 {
								cur = args[1]
							}
							page, ok := s.pages[cur]
							if !ok {
								fmt.Fprint(w, "*2\r\n$1\r\n0\r\n*0\r\n")
							} else {
								fmt.Fprint(w, "*2\r\n")
								writeStr(w, page.next)
								fmt.Fprintf(w, "*%d\r\n", len(page.keys))
								for _, k := range page.keys {
									writeStr(w, k)
								}
							}
						case "TYPE":
							fmt.Fprint(w, "+string\r\n")
						case "PTTL":
							fmt.Fprint(w, ":-1\r\n")
						case "MEMORY":
							if len(args) >= 3 && strings.EqualFold(args[1], "USAGE") {
								fmt.Fprintf(w, ":%d\r\n", allMem[args[2]])
							} else {
								fmt.Fprint(w, ":0\r\n")
							}
						default:
							fmt.Fprint(w, "+OK\r\n")
						}
						if err := w.Flush(); err != nil {
							return
						}
					}
				}(nc)
			}
		}(idx, sh)
	}

	conn := store.DBConnection{
		Engine:       "redis",
		Mode:         "cluster",
		ClusterAddrs: []string{shards[0].addr, shards[1].addr},
		TLSMode:      "disable",
	}
	cleanup := func() {
		_ = ln1.Close()
		_ = ln2.Close()
		wg.Wait()
	}
	return conn, cleanup
}

func TestParseAndFormatClusterCursor(t *testing.T) {
	idx, cur, err := ParseClusterCursor("")
	if err != nil || idx != 0 || cur != 0 {
		t.Fatalf("empty cursor => (%d,%d,%v)", idx, cur, err)
	}
	idx, cur, err = ParseClusterCursor("2:42")
	if err != nil || idx != 2 || cur != 42 {
		t.Fatalf("composite cursor => (%d,%d,%v)", idx, cur, err)
	}
	if got := FormatClusterCursor(2, 42); got != "2:42" {
		t.Fatalf("FormatClusterCursor = %q", got)
	}
	if _, _, err := ParseClusterCursor("-1:5"); err == nil {
		t.Fatal("expected error for negative shard index")
	}
	if _, _, err := ParseClusterCursor("abc"); err == nil {
		t.Fatal("expected error for invalid cursor")
	}
}

func TestParseKeyspaceInfo(t *testing.T) {
	raw := "# Keyspace\r\ndb2:keys=5,expires=1,avg_ttl=1200\r\ndb0:keys=42,expires=10,avg_ttl=0\r\n"
	dbs := ParseKeyspaceInfo(raw)
	if len(dbs) != 2 {
		t.Fatalf("expected 2 dbs, got %+v", dbs)
	}
	if dbs[0].DB != 0 || dbs[0].Keys != 42 || dbs[0].Expires != 10 {
		t.Fatalf("unexpected db0: %+v", dbs[0])
	}
	if dbs[1].DB != 2 || dbs[1].Keys != 5 || dbs[1].AvgTTL != 1200 {
		t.Fatalf("unexpected db2: %+v", dbs[1])
	}
}

func TestClusterScanTestAndMemorySampleAcrossAllMasters(t *testing.T) {
	conn, cleanup := startFakeCluster(t)
	defer cleanup()

	cli := NewClient(nil)

	tr, err := cli.TestConnection(conn, "")
	if err != nil {
		t.Fatalf("TestConnection: %v", err)
	}
	if tr.Mode != "cluster" || tr.Version != "7.2.5" || tr.Shards != 2 || tr.DBSize != 5 {
		t.Fatalf("unexpected TestResult: %+v", tr)
	}

	// Paginate with count=2 so composite cursor traverses shard 0 -> shard 1 -> "0".
	var allKeys []string
	cursor := "0"
	sawComposite := false
	for step := 0; step < 10; step++ {
		res, err := cli.ScanWithToken(conn, "", "*", cursor, 2)
		if err != nil {
			t.Fatalf("ScanWithToken(%q): %v", cursor, err)
		}
		for _, k := range res.Keys {
			allKeys = append(allKeys, k.Key)
		}
		if strings.Contains(res.NextCursor, ":") {
			sawComposite = true
		}
		if res.NextCursor == "0" || res.NextCursor == "" {
			break
		}
		cursor = res.NextCursor
	}
	if !sawComposite {
		t.Fatal("expected composite shardIdx:cursor pagination token during cluster SCAN")
	}
	gotSet := map[string]bool{}
	for _, k := range allKeys {
		gotSet[k] = true
	}
	for _, want := range []string{"shard0:a", "shard0:b", "shard0:c", "shard1:x", "shard1:y"} {
		if !gotSet[want] {
			t.Fatalf("missing cluster key %q from scan results: %v", want, allKeys)
		}
	}

	mem, err := cli.SampleMemoryUsage(context.Background(), conn, "", 100)
	if err != nil {
		t.Fatalf("SampleMemoryUsage: %v", err)
	}
	if mem.SampledKeys != 5 || mem.TotalBytes != 2136 {
		t.Fatalf("expected 5 keys / 2136 bytes across both cluster masters, got %+v", mem)
	}
	if mem.TopKeys[0].Key != "shard1:x" || mem.TopKeys[0].Bytes != 1024 {
		t.Fatalf("expected top key shard1:x (1024B), got %+v", mem.TopKeys[0])
	}
}
