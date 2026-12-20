package redisx

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/store"
)

func TestValidateCommandPowerToolAllowlist(t *testing.T) {
	for _, ro := range []string{
		"XRANGE s - + COUNT 10",
		"XREVRANGE s + - COUNT 10",
		"XLEN s",
		"XINFO STREAM s",
		"PFCOUNT hll",
		"BITCOUNT bm",
		"GETBIT bm 5",
	} {
		if err := ValidateCommand(ro, true, true); err != nil {
			t.Fatalf("expected read-only command %q allowed, got %v", ro, err)
		}
	}
	for _, rw := range []string{
		"XADD s * k v",
		"XDEL s 1-0",
		"PFADD hll a",
		"SETBIT bm 5 1",
	} {
		if err := ValidateCommand(rw, true, true); err == nil {
			t.Fatalf("expected write command %q blocked under read-only lock", rw)
		}
		if err := ValidateCommand(rw, false, true); err != nil {
			t.Fatalf("expected write command %q allowed when writable under Safe Mode, got %v", rw, err)
		}
	}
}

func TestStreamsHLLBitmapGuards(t *testing.T) {
	c := NewClient(nil)
	roConn := store.DBConnection{Engine: "redis", Host: "127.0.0.1", ReadOnly: true}
	rwConn := store.DBConnection{Engine: "redis", Host: "127.0.0.1", ReadOnly: false}

	if _, err := c.StreamAdd(roConn, "", "s", "*", map[string]string{"a": "1"}, true); err == nil {
		t.Fatal("expected StreamAdd blocked on read-only connection")
	}
	if _, err := c.StreamAdd(rwConn, "", "s", "*", map[string]string{}, true); err == nil {
		t.Fatal("expected StreamAdd error for empty fields")
	}
	if _, err := c.StreamDel(roConn, "", "s", []string{"1-0"}, true); err == nil {
		t.Fatal("expected StreamDel blocked on read-only connection")
	}
	if _, err := c.StreamDel(rwConn, "", "s", nil, true); err == nil {
		t.Fatal("expected StreamDel error for empty ids")
	}
	if _, err := c.PFCount(rwConn, "", nil); err == nil {
		t.Fatal("expected PFCount error for empty keys")
	}
	if _, err := c.PFAdd(roConn, "", "hll", []string{"a"}, true); err == nil {
		t.Fatal("expected PFAdd blocked on read-only connection")
	}
	if _, err := c.GetBit(rwConn, "", "bm", MaxBitmapOffset+1); err == nil {
		t.Fatal("expected GetBit error for out-of-range offset")
	}
	if _, err := c.SetBit(roConn, "", "bm", 1, 1, true); err == nil {
		t.Fatal("expected SetBit blocked on read-only connection")
	}
	if _, err := c.SetBit(rwConn, "", "bm", -1, 1, true); err == nil {
		t.Fatal("expected SetBit error for negative offset")
	}
	if _, err := c.SetBit(rwConn, "", "bm", MaxBitmapOffset+1, 1, true); err == nil {
		t.Fatal("expected SetBit error for oversized offset")
	}
	if _, err := c.SetBit(rwConn, "", "bm", 1, 2, true); err == nil {
		t.Fatal("expected SetBit error for invalid bit value")
	}
}

func TestPubSubNormalizeAndRingDropOldest(t *testing.T) {
	if _, _, err := NormalizePubSubTargets(nil, nil); err == nil {
		t.Fatal("expected error for empty targets")
	}
	tooMany := make([]string, MaxPubSubPatterns+1)
	for i := range tooMany {
		tooMany[i] = fmt.Sprintf("ch:%d", i)
	}
	if _, _, err := NormalizePubSubTargets(tooMany, nil); err == nil {
		t.Fatal("expected error for >32 targets")
	}
	ch, pat, err := NormalizePubSubTargets([]string{" events ", "events", ""}, []string{"job:*"})
	if err != nil {
		t.Fatalf("NormalizePubSubTargets: %v", err)
	}
	if len(ch) != 1 || ch[0] != "events" || len(pat) != 1 || pat[0] != "job:*" {
		t.Fatalf("unexpected normalized targets: ch=%v pat=%v", ch, pat)
	}

	ring := NewPubSubRing(3)
	for i := 1; i <= 5; i++ {
		ring.Push(PubSubMessage{Channel: "c", Payload: strconv.Itoa(i)})
	}
	msgs, dropped := ring.Drain(10)
	if dropped != 2 {
		t.Fatalf("expected 2 dropped messages, got %d", dropped)
	}
	if len(msgs) != 3 || msgs[0].Payload != "3" || msgs[2].Payload != "5" {
		t.Fatalf("expected drop-oldest FIFO [3,4,5], got %+v", msgs)
	}
}

func TestStoreTopologyRoundTrip(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "redis-topo.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	want := store.DBConnection{
		ID:            "r1",
		Label:         "Sentinel Prod",
		Engine:        "redis",
		Host:          "10.0.0.1",
		Port:          26379,
		Mode:          "sentinel",
		MasterName:    "cache-primary",
		SentinelAddrs: []string{"10.0.0.1:26379", "10.0.0.2:26379"},
		ClusterAddrs:  []string{"10.0.1.1:6379"},
		TLSMode:       "verify-ca",
	}
	if err := db.SaveDBConnection(want); err != nil {
		t.Fatalf("SaveDBConnection: %v", err)
	}
	got, ok, err := db.GetDBConnection("r1")
	if err != nil || !ok {
		t.Fatalf("GetDBConnection: ok=%v err=%v", ok, err)
	}
	if got.Mode != want.Mode || got.MasterName != want.MasterName || len(got.SentinelAddrs) != 2 || len(got.ClusterAddrs) != 1 {
		t.Fatalf("round-trip mismatch: got=%+v want=%+v", got, want)
	}
}

// Mini in-process RESP2 server for exercising real go-redis Streams, HLL, Bitmap, and Pub/Sub calls.
func readRESPCommand(r *bufio.Reader) ([]string, error) {
	line, err := r.ReadString('\n')
	if err != nil {
		return nil, err
	}
	line = strings.TrimRight(line, "\r\n")
	if !strings.HasPrefix(line, "*") {
		return strings.Fields(line), nil
	}
	n, err := strconv.Atoi(line[1:])
	if err != nil {
		return nil, err
	}
	args := make([]string, 0, n)
	for i := 0; i < n; i++ {
		hlen, err := r.ReadString('\n')
		if err != nil {
			return nil, err
		}
		size, err := strconv.Atoi(strings.TrimSpace(hlen[1:]))
		if err != nil {
			return nil, err
		}
		buf := make([]byte, size+2)
		if _, err := io.ReadFull(r, buf); err != nil {
			return nil, err
		}
		args = append(args, string(buf[:size]))
	}
	return args, nil
}

func startFakeRESPServer(t *testing.T) (addr string, closeFn func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	streams := make(map[string][]StreamEntry)
	hlls := make(map[string]map[string]bool)
	bits := make(map[string]map[int64]int)

	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			wg.Add(1)
			go func(c net.Conn) {
				defer wg.Done()
				defer func() { _ = c.Close() }()
				r := bufio.NewReader(c)
				for {
					args, err := readRESPCommand(r)
					if err != nil || len(args) == 0 {
						return
					}
					op := strings.ToUpper(args[0])
					switch op {
					case "HELLO":
						_, _ = fmt.Fprintf(c, "-ERR unknown command 'HELLO'\r\n")
					case "CLIENT", "PING":
						_, _ = fmt.Fprintf(c, "+OK\r\n")
					case "XADD":
						key, id := args[1], args[2]
						if id == "*" {
							id = "1700000000000-0"
						}
						vals := make(map[string]string)
						for i := 3; i+1 < len(args); i += 2 {
							vals[args[i]] = args[i+1]
						}
						mu.Lock()
						streams[key] = append(streams[key], StreamEntry{ID: id, Values: vals})
						mu.Unlock()
						_, _ = fmt.Fprintf(c, "$%d\r\n%s\r\n", len(id), id)
					case "XLEN":
						mu.Lock()
						n := len(streams[args[1]])
						mu.Unlock()
						_, _ = fmt.Fprintf(c, ":%d\r\n", n)
					case "XRANGE":
						mu.Lock()
						entries := append([]StreamEntry(nil), streams[args[1]]...)
						mu.Unlock()
						_, _ = fmt.Fprintf(c, "*%d\r\n", len(entries))
						for _, e := range entries {
							_, _ = fmt.Fprintf(c, "*2\r\n$%d\r\n%s\r\n*%d\r\n", len(e.ID), e.ID, len(e.Values)*2)
							for k, v := range e.Values {
								_, _ = fmt.Fprintf(c, "$%d\r\n%s\r\n$%d\r\n%s\r\n", len(k), k, len(v), v)
							}
						}
					case "XDEL":
						mu.Lock()
						list := streams[args[1]]
						var kept []StreamEntry
						var deleted int
						delSet := make(map[string]bool)
						for _, id := range args[2:] {
							delSet[id] = true
						}
						for _, e := range list {
							if delSet[e.ID] {
								deleted++
							} else {
								kept = append(kept, e)
							}
						}
						streams[args[1]] = kept
						mu.Unlock()
						_, _ = fmt.Fprintf(c, ":%d\r\n", deleted)
					case "PFADD":
						mu.Lock()
						if hlls[args[1]] == nil {
							hlls[args[1]] = make(map[string]bool)
						}
						changed := 0
						for _, el := range args[2:] {
							if !hlls[args[1]][el] {
								hlls[args[1]][el] = true
								changed = 1
							}
						}
						mu.Unlock()
						_, _ = fmt.Fprintf(c, ":%d\r\n", changed)
					case "PFCOUNT":
						mu.Lock()
						union := make(map[string]bool)
						for _, k := range args[1:] {
							for el := range hlls[k] {
								union[el] = true
							}
						}
						mu.Unlock()
						_, _ = fmt.Fprintf(c, ":%d\r\n", len(union))
					case "SETBIT":
						off, _ := strconv.ParseInt(args[2], 10, 64)
						val, _ := strconv.Atoi(args[3])
						mu.Lock()
						if bits[args[1]] == nil {
							bits[args[1]] = make(map[int64]int)
						}
						prev := bits[args[1]][off]
						bits[args[1]][off] = val
						mu.Unlock()
						_, _ = fmt.Fprintf(c, ":%d\r\n", prev)
					case "GETBIT":
						off, _ := strconv.ParseInt(args[2], 10, 64)
						mu.Lock()
						val := bits[args[1]][off]
						mu.Unlock()
						_, _ = fmt.Fprintf(c, ":%d\r\n", val)
					case "BITCOUNT":
						mu.Lock()
						cnt := 0
						for _, v := range bits[args[1]] {
							if v == 1 {
								cnt++
							}
						}
						mu.Unlock()
						_, _ = fmt.Fprintf(c, ":%d\r\n", cnt)
					case "SUBSCRIBE":
						ch := args[1]
						_, _ = fmt.Fprintf(c, "*3\r\n$9\r\nsubscribe\r\n$%d\r\n%s\r\n:1\r\n", len(ch), ch)
						_, _ = fmt.Fprintf(c, "*3\r\n$7\r\nmessage\r\n$%d\r\n%s\r\n$5\r\nhello\r\n", len(ch), ch)
					case "UNSUBSCRIBE":
						ch := args[1]
						_, _ = fmt.Fprintf(c, "*3\r\n$11\r\nunsubscribe\r\n$%d\r\n%s\r\n:0\r\n", len(ch), ch)
						return
					default:
						_, _ = fmt.Fprintf(c, "-ERR unsupported %s\r\n", op)
					}
				}
			}(conn)
		}
	}()

	return ln.Addr().String(), func() {
		_ = ln.Close()
		wg.Wait()
	}
}

func TestPowerToolsAgainstFakeRESP(t *testing.T) {
	addr, closeSrv := startFakeRESPServer(t)
	defer closeSrv()
	host, portStr, _ := net.SplitHostPort(addr)
	port, _ := strconv.Atoi(portStr)

	c := NewClient(nil)
	defer c.ClosePools()
	conn := store.DBConnection{ID: "fake-1", Engine: "redis", Host: host, Port: port, TLSMode: "disable"}

	// Streams
	id, err := c.StreamAdd(conn, "", "events", "*", map[string]string{"type": "signup"}, true)
	if err != nil || id == "" {
		t.Fatalf("StreamAdd: id=%q err=%v", id, err)
	}
	res, err := c.StreamRange(conn, "", "events", "-", "+", 10)
	if err != nil || res.Length != 1 || len(res.Entries) != 1 || res.Entries[0].Values["type"] != "signup" {
		t.Fatalf("StreamRange: res=%+v err=%v", res, err)
	}
	deleted, err := c.StreamDel(conn, "", "events", []string{id}, true)
	if err != nil || deleted != 1 {
		t.Fatalf("StreamDel: deleted=%d err=%v", deleted, err)
	}

	// HyperLogLog
	if changed, err := c.PFAdd(conn, "", "uv:day1", []string{"u1", "u2"}, true); err != nil || changed != 1 {
		t.Fatalf("PFAdd: changed=%d err=%v", changed, err)
	}
	if cnt, err := c.PFCount(conn, "", []string{"uv:day1"}); err != nil || cnt != 2 {
		t.Fatalf("PFCount: cnt=%d err=%v", cnt, err)
	}

	// Bitmap
	if prev, err := c.SetBit(conn, "", "flags", 7, 1, true); err != nil || prev != 0 {
		t.Fatalf("SetBit: prev=%d err=%v", prev, err)
	}
	if bit, err := c.GetBit(conn, "", "flags", 7); err != nil || bit != 1 {
		t.Fatalf("GetBit: bit=%d err=%v", bit, err)
	}
	if cnt, err := c.BitCount(conn, "", "flags", 0, -1, false); err != nil || cnt != 1 {
		t.Fatalf("BitCount: cnt=%d err=%v", cnt, err)
	}

	// Pub/Sub
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	gotMsg := make(chan PubSubMessage, 1)
	done := make(chan error, 1)
	go func() {
		done <- c.Subscribe(ctx, conn, "", []string{"news"}, nil, nil, func(msg PubSubMessage) {
			select {
			case gotMsg <- msg:
			default:
			}
			cancel()
		})
	}()
	select {
	case msg := <-gotMsg:
		if msg.Channel != "news" || msg.Payload != "hello" || msg.Kind != "message" {
			t.Fatalf("unexpected pubsub message: %+v", msg)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for fake pubsub message")
	}
	if err := <-done; err != nil {
		t.Fatalf("Subscribe returned err: %v", err)
	}
}
