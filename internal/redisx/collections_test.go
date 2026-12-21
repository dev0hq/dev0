package redisx

import (
	"bufio"
	"fmt"
	"math"
	"net"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/dev0hq/dev0/internal/store"
)

type zsetEntry struct {
	member string
	score  float64
}

func startFakeCollectionsRESPServer(t *testing.T) (store.DBConnection, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	var (
		wg     sync.WaitGroup
		mu     sync.Mutex
		hashes = make(map[string]map[string]string)
		lists  = make(map[string][]string)
		sets   = make(map[string]map[string]bool)
		zsets  = make(map[string]map[string]float64)
	)

	writeBulk := func(w *bufio.Writer, s string) {
		_, _ = fmt.Fprintf(w, "$%d\r\n%s\r\n", len(s), s)
	}

	parseScanArgs := func(args []string) (cursor int, match string, count int) {
		match = "*"
		count = 10
		if len(args) > 2 {
			cursor, _ = strconv.Atoi(args[2])
		}
		for i := 3; i+1 < len(args); i += 2 {
			switch strings.ToUpper(args[i]) {
			case "MATCH":
				match = args[i+1]
			case "COUNT":
				if n, err := strconv.Atoi(args[i+1]); err == nil && n > 0 {
					count = n
				}
			}
		}
		return cursor, match, count
	}

	matchesGlob := func(pattern, s string) bool {
		if pattern == "" || pattern == "*" {
			return true
		}
		ok, err := path.Match(pattern, s)
		if err != nil {
			return strings.Contains(s, pattern)
		}
		return ok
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
					op := strings.ToUpper(args[0])
					switch op {
					case "HELLO":
						_, _ = fmt.Fprint(w, "-ERR unknown command 'HELLO'\r\n")
					case "CLIENT", "PING":
						if op == "PING" {
							_, _ = fmt.Fprint(w, "+PONG\r\n")
						} else {
							_, _ = fmt.Fprint(w, "+OK\r\n")
						}
					case "HLEN":
						mu.Lock()
						n := len(hashes[args[1]])
						mu.Unlock()
						_, _ = fmt.Fprintf(w, ":%d\r\n", n)
					case "HSET":
						key := args[1]
						added := 0
						mu.Lock()
						if hashes[key] == nil {
							hashes[key] = make(map[string]string)
						}
						for i := 2; i+1 < len(args); i += 2 {
							if _, exists := hashes[key][args[i]]; !exists {
								added++
							}
							hashes[key][args[i]] = args[i+1]
						}
						mu.Unlock()
						_, _ = fmt.Fprintf(w, ":%d\r\n", added)
					case "HDEL":
						key := args[1]
						removed := 0
						mu.Lock()
						for _, f := range args[2:] {
							if _, exists := hashes[key][f]; exists {
								delete(hashes[key], f)
								removed++
							}
						}
						mu.Unlock()
						_, _ = fmt.Fprintf(w, ":%d\r\n", removed)
					case "HSCAN":
						key := args[1]
						cursor, match, count := parseScanArgs(args)
						mu.Lock()
						keys := make([]string, 0, len(hashes[key]))
						for f := range hashes[key] {
							if matchesGlob(match, f) {
								keys = append(keys, f)
							}
						}
						sort.Strings(keys)
						var page []string
						nextCur := 0
						if cursor < len(keys) {
							end := cursor + count
							if end >= len(keys) {
								end = len(keys)
								nextCur = 0
							} else {
								nextCur = end
							}
							for _, f := range keys[cursor:end] {
								page = append(page, f, hashes[key][f])
							}
						}
						mu.Unlock()
						_, _ = fmt.Fprint(w, "*2\r\n")
						writeBulk(w, strconv.Itoa(nextCur))
						_, _ = fmt.Fprintf(w, "*%d\r\n", len(page))
						for _, item := range page {
							writeBulk(w, item)
						}
					case "LLEN":
						mu.Lock()
						n := len(lists[args[1]])
						mu.Unlock()
						_, _ = fmt.Fprintf(w, ":%d\r\n", n)
					case "LPUSH":
						key := args[1]
						mu.Lock()
						for _, v := range args[2:] {
							lists[key] = append([]string{v}, lists[key]...)
						}
						n := len(lists[key])
						mu.Unlock()
						_, _ = fmt.Fprintf(w, ":%d\r\n", n)
					case "RPUSH":
						key := args[1]
						mu.Lock()
						lists[key] = append(lists[key], args[2:]...)
						n := len(lists[key])
						mu.Unlock()
						_, _ = fmt.Fprintf(w, ":%d\r\n", n)
					case "LRANGE":
						key := args[1]
						start, _ := strconv.Atoi(args[2])
						stop, _ := strconv.Atoi(args[3])
						mu.Lock()
						src := lists[key]
						if start < 0 {
							start = len(src) + start
						}
						if stop < 0 {
							stop = len(src) + stop
						}
						if start < 0 {
							start = 0
						}
						var out []string
						if start < len(src) && stop >= start {
							if stop >= len(src) {
								stop = len(src) - 1
							}
							out = append(out, src[start:stop+1]...)
						}
						mu.Unlock()
						_, _ = fmt.Fprintf(w, "*%d\r\n", len(out))
						for _, v := range out {
							writeBulk(w, v)
						}
					case "LSET":
						key := args[1]
						idx, _ := strconv.Atoi(args[2])
						val := args[3]
						mu.Lock()
						src := lists[key]
						if idx < 0 || idx >= len(src) {
							mu.Unlock()
							_, _ = fmt.Fprint(w, "-ERR index out of range\r\n")
						} else {
							src[idx] = val
							mu.Unlock()
							_, _ = fmt.Fprint(w, "+OK\r\n")
						}
					case "LREM":
						key := args[1]
						cnt, _ := strconv.Atoi(args[2])
						target := args[3]
						removed := 0
						mu.Lock()
						src := lists[key]
						var kept []string
						if cnt >= 0 {
							for _, v := range src {
								if v == target && (cnt == 0 || removed < cnt) {
									removed++
									continue
								}
								kept = append(kept, v)
							}
						} else {
							limit := -cnt
							kept = make([]string, 0, len(src))
							for i := len(src) - 1; i >= 0; i-- {
								if src[i] == target && removed < limit {
									removed++
									continue
								}
								kept = append([]string{src[i]}, kept...)
							}
						}
						lists[key] = kept
						mu.Unlock()
						_, _ = fmt.Fprintf(w, ":%d\r\n", removed)
					case "SCARD":
						mu.Lock()
						n := len(sets[args[1]])
						mu.Unlock()
						_, _ = fmt.Fprintf(w, ":%d\r\n", n)
					case "SADD":
						key := args[1]
						added := 0
						mu.Lock()
						if sets[key] == nil {
							sets[key] = make(map[string]bool)
						}
						for _, m := range args[2:] {
							if !sets[key][m] {
								sets[key][m] = true
								added++
							}
						}
						mu.Unlock()
						_, _ = fmt.Fprintf(w, ":%d\r\n", added)
					case "SREM":
						key := args[1]
						removed := 0
						mu.Lock()
						for _, m := range args[2:] {
							if sets[key][m] {
								delete(sets[key], m)
								removed++
							}
						}
						mu.Unlock()
						_, _ = fmt.Fprintf(w, ":%d\r\n", removed)
					case "SSCAN":
						key := args[1]
						cursor, match, count := parseScanArgs(args)
						mu.Lock()
						members := make([]string, 0, len(sets[key]))
						for m := range sets[key] {
							if matchesGlob(match, m) {
								members = append(members, m)
							}
						}
						sort.Strings(members)
						var page []string
						nextCur := 0
						if cursor < len(members) {
							end := cursor + count
							if end >= len(members) {
								end = len(members)
								nextCur = 0
							} else {
								nextCur = end
							}
							page = append(page, members[cursor:end]...)
						}
						mu.Unlock()
						_, _ = fmt.Fprint(w, "*2\r\n")
						writeBulk(w, strconv.Itoa(nextCur))
						_, _ = fmt.Fprintf(w, "*%d\r\n", len(page))
						for _, item := range page {
							writeBulk(w, item)
						}
					case "ZCARD":
						mu.Lock()
						n := len(zsets[args[1]])
						mu.Unlock()
						_, _ = fmt.Fprintf(w, ":%d\r\n", n)
					case "ZADD":
						key := args[1]
						added := 0
						mu.Lock()
						if zsets[key] == nil {
							zsets[key] = make(map[string]float64)
						}
						for i := 2; i+1 < len(args); i += 2 {
							score, _ := strconv.ParseFloat(args[i], 64)
							member := args[i+1]
							if _, exists := zsets[key][member]; !exists {
								added++
							}
							zsets[key][member] = score
						}
						mu.Unlock()
						_, _ = fmt.Fprintf(w, ":%d\r\n", added)
					case "ZREM":
						key := args[1]
						removed := 0
						mu.Lock()
						for _, m := range args[2:] {
							if _, exists := zsets[key][m]; exists {
								delete(zsets[key], m)
								removed++
							}
						}
						mu.Unlock()
						_, _ = fmt.Fprintf(w, ":%d\r\n", removed)
					case "ZRANGE":
						key := args[1]
						start, _ := strconv.Atoi(args[2])
						stop, _ := strconv.Atoi(args[3])
						withScores := len(args) > 4 && strings.EqualFold(args[4], "WITHSCORES")
						mu.Lock()
						all := make([]zsetEntry, 0, len(zsets[key]))
						for m, s := range zsets[key] {
							all = append(all, zsetEntry{member: m, score: s})
						}
						sort.Slice(all, func(i, j int) bool {
							if all[i].score != all[j].score {
								return all[i].score < all[j].score
							}
							return all[i].member < all[j].member
						})
						var out []zsetEntry
						if start < 0 {
							start = 0
						}
						if start < len(all) && stop >= start {
							if stop >= len(all) {
								stop = len(all) - 1
							}
							out = all[start : stop+1]
						}
						mu.Unlock()
						if withScores {
							_, _ = fmt.Fprintf(w, "*%d\r\n", len(out)*2)
							for _, e := range out {
								writeBulk(w, e.member)
								writeBulk(w, strconv.FormatFloat(e.score, 'g', -1, 64))
							}
						} else {
							_, _ = fmt.Fprintf(w, "*%d\r\n", len(out))
							for _, e := range out {
								writeBulk(w, e.member)
							}
						}
					default:
						_, _ = fmt.Fprintf(w, "-ERR unsupported %s\r\n", op)
					}
					if err := w.Flush(); err != nil {
						return
					}
				}
			}(nc)
		}
	}()

	host, portStr, _ := net.SplitHostPort(ln.Addr().String())
	port, _ := strconv.Atoi(portStr)
	conn := store.DBConnection{
		ID:      "fake-col-" + portStr,
		Label:   "Fake Collections",
		Engine:  "redis",
		Host:    host,
		Port:    port,
		TLSMode: "disable",
	}
	return conn, func() {
		EvictPool(conn.ID)
		_ = ln.Close()
		wg.Wait()
	}
}

func TestCollectionsHashPaginationAndCRUD(t *testing.T) {
	conn, closeSrv := startFakeCollectionsRESPServer(t)
	defer closeSrv()

	c := NewClient(nil)
	defer c.ClosePools()

	for _, kv := range [][2]string{
		{"alpha", "1"},
		{"beta", "2"},
		{"gamma", "3"},
		{"user:a", "alice"},
		{"user:b", "bob"},
	} {
		if added, err := c.HashSet(conn, "", "h:profile", kv[0], kv[1], true); err != nil || added != 1 {
			t.Fatalf("HashSet(%s): added=%d err=%v", kv[0], added, err)
		}
	}
	// Update existing field returns added=0.
	if added, err := c.HashSet(conn, "", "h:profile", "alpha", "100", true); err != nil || added != 0 {
		t.Fatalf("HashSet update: added=%d err=%v", added, err)
	}

	// Paginated HSCAN across pages of size 2.
	var seen []HashField
	var cur uint64
	pages := 0
	for {
		res, err := c.HashScan(conn, "", "h:profile", cur, "*", 2)
		if err != nil {
			t.Fatalf("HashScan(cur=%d): %v", cur, err)
		}
		if res.Length != 5 {
			t.Fatalf("expected HLEN=5, got %d", res.Length)
		}
		seen = append(seen, res.Fields...)
		pages++
		if res.Cursor == 0 {
			break
		}
		cur = res.Cursor
	}
	if pages < 3 || len(seen) != 5 {
		t.Fatalf("expected >=3 pages and 5 fields, got pages=%d len=%d (%+v)", pages, len(seen), seen)
	}
	if seen[0].Field != "alpha" || seen[0].Value != "100" {
		t.Fatalf("expected updated alpha=100, got %+v", seen[0])
	}

	// Pattern match filter.
	filtered, err := c.HashScan(conn, "", "h:profile", 0, "user:*", 10)
	if err != nil || len(filtered.Fields) != 2 {
		t.Fatalf("HashScan match user:*: res=%+v err=%v", filtered, err)
	}

	// Delete field.
	if removed, err := c.HashDel(conn, "", "h:profile", []string{"beta", "missing"}, true); err != nil || removed != 1 {
		t.Fatalf("HashDel: removed=%d err=%v", removed, err)
	}
	after, err := c.HashScan(conn, "", "h:profile", 0, "*", 10)
	if err != nil || after.Length != 4 || len(after.Fields) != 4 {
		t.Fatalf("HashScan after del: res=%+v err=%v", after, err)
	}
}

func TestCollectionsListPaginationAndCRUD(t *testing.T) {
	conn, closeSrv := startFakeCollectionsRESPServer(t)
	defer closeSrv()

	c := NewClient(nil)
	defer c.ClosePools()

	if n, err := c.ListPush(conn, "", "q:jobs", []string{"job-b", "job-c", "job-d"}, false, true); err != nil || n != 3 {
		t.Fatalf("ListPush right: n=%d err=%v", n, err)
	}
	if n, err := c.ListPush(conn, "", "q:jobs", []string{"job-a"}, true, true); err != nil || n != 4 {
		t.Fatalf("ListPush left: n=%d err=%v", n, err)
	}

	p1, err := c.ListRange(conn, "", "q:jobs", 0, 1)
	if err != nil || p1.Length != 4 || len(p1.Items) != 2 || p1.Items[0].Index != 0 || p1.Items[0].Value != "job-a" {
		t.Fatalf("ListRange page 1: res=%+v err=%v", p1, err)
	}
	p2, err := c.ListRange(conn, "", "q:jobs", 2, 3)
	if err != nil || len(p2.Items) != 2 || p2.Items[0].Index != 2 || p2.Items[0].Value != "job-c" {
		t.Fatalf("ListRange page 2: res=%+v err=%v", p2, err)
	}

	if err := c.ListSet(conn, "", "q:jobs", 1, "job-b-edited", true); err != nil {
		t.Fatalf("ListSet: %v", err)
	}
	if removed, err := c.ListRem(conn, "", "q:jobs", 1, "job-c", true); err != nil || removed != 1 {
		t.Fatalf("ListRem: removed=%d err=%v", removed, err)
	}
	final, err := c.ListRange(conn, "", "q:jobs", 0, 10)
	if err != nil || final.Length != 3 || final.Items[1].Value != "job-b-edited" || final.Items[2].Value != "job-d" {
		t.Fatalf("ListRange final: res=%+v err=%v", final, err)
	}
}

func TestCollectionsSetAndZSetPaginationAndCRUD(t *testing.T) {
	conn, closeSrv := startFakeCollectionsRESPServer(t)
	defer closeSrv()

	c := NewClient(nil)
	defer c.ClosePools()

	// Set CRUD + paginated SSCAN.
	if added, err := c.SetAdd(conn, "", "s:tags", []string{"go", "svelte", "redis", "sqlite"}, true); err != nil || added != 4 {
		t.Fatalf("SetAdd: added=%d err=%v", added, err)
	}
	var allMembers []string
	var cur uint64
	for {
		res, err := c.SetScan(conn, "", "s:tags", cur, "*", 2)
		if err != nil {
			t.Fatalf("SetScan(cur=%d): %v", cur, err)
		}
		if res.Length != 4 {
			t.Fatalf("expected SCARD=4, got %d", res.Length)
		}
		allMembers = append(allMembers, res.Members...)
		if res.Cursor == 0 {
			break
		}
		cur = res.Cursor
	}
	if len(allMembers) != 4 {
		t.Fatalf("expected 4 set members across pages, got %+v", allMembers)
	}
	if removed, err := c.SetRem(conn, "", "s:tags", []string{"sqlite"}, true); err != nil || removed != 1 {
		t.Fatalf("SetRem: removed=%d err=%v", removed, err)
	}

	// ZSet CRUD + paginated ZRANGE WITHSCORES.
	for _, entry := range []zsetEntry{
		{"charlie", 30.5},
		{"alice", 10},
		{"bob", 20},
		{"dave", 40},
	} {
		if added, err := c.ZSetAdd(conn, "", "z:board", entry.score, entry.member, true); err != nil || added != 1 {
			t.Fatalf("ZSetAdd(%s): added=%d err=%v", entry.member, added, err)
		}
	}
	// Update existing score.
	if added, err := c.ZSetAdd(conn, "", "z:board", 5, "charlie", true); err != nil || added != 0 {
		t.Fatalf("ZSetAdd update: added=%d err=%v", added, err)
	}
	zp1, err := c.ZSetRange(conn, "", "z:board", 0, 1)
	if err != nil || zp1.Length != 4 || len(zp1.Members) != 2 || zp1.Members[0].Member != "charlie" || zp1.Members[0].Score != 5 || zp1.Members[0].Rank != 0 {
		t.Fatalf("ZSetRange page 1: res=%+v err=%v", zp1, err)
	}
	zp2, err := c.ZSetRange(conn, "", "z:board", 2, 3)
	if err != nil || len(zp2.Members) != 2 || zp2.Members[0].Rank != 2 || zp2.Members[0].Member != "bob" {
		t.Fatalf("ZSetRange page 2: res=%+v err=%v", zp2, err)
	}
	if removed, err := c.ZSetRem(conn, "", "z:board", []string{"dave"}, true); err != nil || removed != 1 {
		t.Fatalf("ZSetRem: removed=%d err=%v", removed, err)
	}
}

func TestCollectionsReadOnlyAndValidationGuards(t *testing.T) {
	conn, closeSrv := startFakeCollectionsRESPServer(t)
	defer closeSrv()

	c := NewClient(nil)
	defer c.ClosePools()

	// Seed one item of each type using writable connection.
	_, _ = c.HashSet(conn, "", "h:ro", "f1", "v1", true)
	_, _ = c.ListPush(conn, "", "l:ro", []string{"item1"}, false, true)
	_, _ = c.SetAdd(conn, "", "s:ro", []string{"m1"}, true)
	_, _ = c.ZSetAdd(conn, "", "z:ro", 1, "zm1", true)

	ro := conn
	ro.ID = conn.ID + "-ro"
	ro.ReadOnly = true
	defer EvictPool(ro.ID)

	// Read methods MUST succeed on ReadOnly connections.
	if res, err := c.HashScan(ro, "", "h:ro", 0, "*", 10); err != nil || len(res.Fields) != 1 {
		t.Fatalf("ReadOnly HashScan failed: res=%+v err=%v", res, err)
	}
	if res, err := c.ListRange(ro, "", "l:ro", 0, 10); err != nil || len(res.Items) != 1 {
		t.Fatalf("ReadOnly ListRange failed: res=%+v err=%v", res, err)
	}
	if res, err := c.SetScan(ro, "", "s:ro", 0, "*", 10); err != nil || len(res.Members) != 1 {
		t.Fatalf("ReadOnly SetScan failed: res=%+v err=%v", res, err)
	}
	if res, err := c.ZSetRange(ro, "", "z:ro", 0, 10); err != nil || len(res.Members) != 1 {
		t.Fatalf("ReadOnly ZSetRange failed: res=%+v err=%v", res, err)
	}

	// All 9 mutating methods MUST be blocked on ReadOnly connections.
	if _, err := c.HashSet(ro, "", "h:ro", "f2", "v2", true); err == nil {
		t.Fatal("expected HashSet blocked on read-only")
	}
	if _, err := c.HashDel(ro, "", "h:ro", []string{"f1"}, true); err == nil {
		t.Fatal("expected HashDel blocked on read-only")
	}
	if _, err := c.ListPush(ro, "", "l:ro", []string{"x"}, false, true); err == nil {
		t.Fatal("expected ListPush blocked on read-only")
	}
	if err := c.ListSet(ro, "", "l:ro", 0, "x", true); err == nil {
		t.Fatal("expected ListSet blocked on read-only")
	}
	if _, err := c.ListRem(ro, "", "l:ro", 1, "item1", true); err == nil {
		t.Fatal("expected ListRem blocked on read-only")
	}
	if _, err := c.SetAdd(ro, "", "s:ro", []string{"m2"}, true); err == nil {
		t.Fatal("expected SetAdd blocked on read-only")
	}
	if _, err := c.SetRem(ro, "", "s:ro", []string{"m1"}, true); err == nil {
		t.Fatal("expected SetRem blocked on read-only")
	}
	if _, err := c.ZSetAdd(ro, "", "z:ro", 2, "zm2", true); err == nil {
		t.Fatal("expected ZSetAdd blocked on read-only")
	}
	if _, err := c.ZSetRem(ro, "", "z:ro", []string{"zm1"}, true); err == nil {
		t.Fatal("expected ZSetRem blocked on read-only")
	}

	// Input validation guards.
	if _, err := c.HashSet(conn, "", "h:ro", "", "v", true); err == nil {
		t.Fatal("expected error for empty hash field")
	}
	if _, err := c.HashDel(conn, "", "h:ro", nil, true); err == nil {
		t.Fatal("expected error for empty hash del fields")
	}
	if _, err := c.ListPush(conn, "", "l:ro", nil, true, true); err == nil {
		t.Fatal("expected error for empty list push values")
	}
	if _, err := c.SetAdd(conn, "", "s:ro", nil, true); err == nil {
		t.Fatal("expected error for empty set add members")
	}
	if _, err := c.SetRem(conn, "", "s:ro", nil, true); err == nil {
		t.Fatal("expected error for empty set rem members")
	}
	if _, err := c.ZSetAdd(conn, "", "z:ro", math.NaN(), "m", true); err == nil {
		t.Fatal("expected error for NaN score")
	}
	if _, err := c.ZSetAdd(conn, "", "z:ro", math.Inf(1), "m", true); err == nil {
		t.Fatal("expected error for Inf score")
	}
	if _, err := c.ZSetRem(conn, "", "z:ro", nil, true); err == nil {
		t.Fatal("expected error for empty zset rem members")
	}
}
