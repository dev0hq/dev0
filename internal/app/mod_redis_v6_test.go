package app

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/redisx"
	"github.com/dev0hq/dev0/internal/store"
)

func startFakeV6Redis(t *testing.T, supportEvalRO bool, expectedAuth string) (int, *[]string, *sync.Mutex, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	var mu sync.Mutex
	var seen []string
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
			go func(c net.Conn) {
				defer func() { _ = c.Close() }()
				r := bufio.NewReader(c)
				w := bufio.NewWriter(c)
				for {
					args, err := readMiniRESP(r)
					if err != nil || len(args) == 0 {
						return
					}
					op := strings.ToUpper(args[0])
					mu.Lock()
					seen = append(seen, strings.Join(args, " "))
					mu.Unlock()
					switch op {
					case "HELLO":
						fmt.Fprint(w, "-ERR unknown command 'HELLO'\r\n")
					case "AUTH":
						if expectedAuth != "" && (len(args) < 2 || args[len(args)-1] != expectedAuth) {
							fmt.Fprint(w, "-WRONGPASS invalid username-password pair\r\n")
						} else {
							fmt.Fprint(w, "+OK\r\n")
						}
					case "CLIENT":
						fmt.Fprint(w, "+OK\r\n")
					case "PING":
						fmt.Fprint(w, "+PONG\r\n")
					case "INFO":
						payload := "# Server\r\nredis_version:7.2.4\r\n"
						writeStr(w, payload)
					case "DBSIZE":
						fmt.Fprint(w, ":42\r\n")
					case "EVAL_RO":
						if !supportEvalRO {
							fmt.Fprint(w, "-ERR unknown command 'EVAL_RO'\r\n")
						} else {
							writeStr(w, "ro-ok")
						}
					case "EVAL":
						writeStr(w, "rw-ok")
					case "GET":
						writeStr(w, "val")
					case "SET":
						fmt.Fprint(w, "+OK\r\n")
					case "SCAN":
						fmt.Fprint(w, "*2\r\n$1\r\n0\r\n*3\r\n")
						writeStr(w, "session:1")
						writeStr(w, "session:2")
						writeStr(w, "cache:item:9")
					case "MEMORY":
						if len(args) >= 3 && strings.EqualFold(args[1], "USAGE") {
							switch args[2] {
							case "session:1":
								fmt.Fprint(w, ":300\r\n")
							case "session:2":
								fmt.Fprint(w, ":200\r\n")
							default:
								fmt.Fprint(w, ":1024\r\n")
							}
						} else {
							fmt.Fprint(w, "-ERR bad MEMORY\r\n")
						}
					case "MONITOR":
						fmt.Fprint(w, "+OK\r\n")
						_ = w.Flush()
						fmt.Fprint(w, "+1700000000.123456 [0 127.0.0.1:5000] \"AUTH\" \"super_secret_pw\"\r\n")
						fmt.Fprint(w, "+1700000000.223456 [0 127.0.0.1:5000] \"GET\" \"user:42\"\r\n")
						_ = w.Flush()
						buf := make([]byte, 1)
						_, _ = c.Read(buf)
						return
					default:
						fmt.Fprint(w, "+OK\r\n")
					}
					if w.Flush() != nil {
						return
					}
				}
			}(nc)
		}
	}()
	_, portStr, _ := net.SplitHostPort(ln.Addr().String())
	port, _ := strconv.Atoi(portStr)
	return port, &seen, &mu, func() {
		_ = ln.Close()
		<-done
	}
}

func TestRedisV6FoldersAndDetailedTestAndDraftSecretReuse(t *testing.T) {
	port, _, _, stop := startFakeV6Redis(t, true, "saved-pw-123")
	defer stop()

	st, err := store.Open(filepath.Join(t.TempDir(), "redis_v6.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer func() { _ = st.Close() }()

	secrets := newMemSecretStore()
	rm := NewRedisModule()
	if err := rm.Init(Deps{
		StopCtx: context.Background(),
		DB:      st,
		Secrets: secrets,
		Config:  func() config.Config { return config.Config{SafeModeDefault: true} },
	}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	defer func() { _ = rm.Close() }()

	saved, err := rm.api.SaveRedisConnection(store.RedisConnection{
		Label:   "Primary",
		Host:    "127.0.0.1",
		Port:    port,
		Env:     "local",
		TLSMode: "disable",
	}, "saved-pw-123")
	if err != nil {
		t.Fatalf("SaveRedisConnection: %v", err)
	}

	// Folder CRUD + idempotency.
	if err := rm.api.SetRedisConnectionFolder(saved.ID, "Core/Cache"); err != nil {
		t.Fatalf("SetRedisConnectionFolder: %v", err)
	}
	folders, err := rm.api.ListRedisConnectionFolders()
	if err != nil || folders[saved.ID] != "Core/Cache" {
		t.Fatalf("ListRedisConnectionFolders: got=%+v err=%v", folders, err)
	}
	if err := rm.api.SetRedisConnectionFolder("missing-id", "X"); err == nil {
		t.Fatal("expected error for missing connection id")
	}

	// Detailed test.
	res, err := rm.api.RedisTestConnectionDetailed(saved.ID)
	if err != nil || !res.OK || res.ServerVersion != "7.2.4" || res.DBSize != 42 || res.Topology != "standalone" {
		t.Fatalf("RedisTestConnectionDetailed: res=%+v err=%v", res, err)
	}

	// Draft test reuses saved keyring secret when password == "" and ID matches.
	draftRes, err := rm.api.RedisTestConnectionDraft(store.RedisConnection{
		ID:      saved.ID,
		Label:   "Draft",
		Host:    "127.0.0.1",
		Port:    port,
		TLSMode: "disable",
	}, "")
	if err != nil || !draftRes.OK {
		t.Fatalf("RedisTestConnectionDraft secret reuse failed: res=%+v err=%v", draftRes, err)
	}
	if _, err := rm.api.RedisTestConnectionDraft(store.RedisConnection{Host: "bad host", Port: port}, ""); err == nil {
		t.Fatal("expected error for invalid host")
	}
}

func TestRedisV6LuaPipelinePrefixMemAndMonitor(t *testing.T) {
	port, seen, mu, stop := startFakeV6Redis(t, true, "")
	defer stop()
	noROPort, _, _, stopNoRO := startFakeV6Redis(t, false, "")
	defer stopNoRO()

	conns := map[string]store.DBConnection{
		"local-rw":   {ID: "local-rw", Label: "Local", Engine: "redis", Host: "127.0.0.1", Port: port, Env: "local", TLSMode: "disable"},
		"prod-rw":    {ID: "prod-rw", Label: "Prod", Engine: "redis", Host: "127.0.0.1", Port: port, Env: "production", TLSMode: "disable"},
		"prod-short": {ID: "prod-short", Label: "ProdShort", Engine: "redis", Host: "127.0.0.1", Port: port, Env: "prod-us", TLSMode: "disable"},
		"prod-ro":    {ID: "prod-ro", Label: "ProdRO", Engine: "redis", Host: "127.0.0.1", Port: port, Env: "production", ReadOnly: true, TLSMode: "disable"},
		"old-ro":     {ID: "old-ro", Label: "OldRO", Engine: "redis", Host: "127.0.0.1", Port: noROPort, Env: "local", ReadOnly: true, TLSMode: "disable"},
	}

	bus := NewEventBus()
	monCh := make(chan RedisMonitorEvent, 8)
	unsub := Subscribe(bus, "redis:monitor-line", func(ev RedisMonitorEvent) {
		select {
		case monCh <- ev:
		default:
		}
	})
	defer unsub()

	rm := NewRedisModule()
	if err := rm.Init(Deps{
		StopCtx: context.Background(),
		Bus:     bus,
		Config:  func() config.Config { return config.Config{SafeModeDefault: true} },
		ResolveConn: func(id string) (store.DBConnection, string, error) {
			c, ok := conns[id]
			if !ok {
				return store.DBConnection{}, "", fmt.Errorf("missing %s", id)
			}
			return c, "", nil
		},
	}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	defer func() {
		_ = rm.Close()
		for id := range conns {
			redisx.EvictPool(id)
		}
	}()

	// Lua guards.
	if _, err := rm.api.RedisEvalLua("prod-rw", "return 1", nil, nil, false); err == nil {
		t.Fatal("expected confirmProd rejection for prod-rw RedisEvalLua")
	}
	val, err := rm.api.RedisEvalLua("prod-ro", "return 'x'", nil, nil, false)
	if err != nil || fmt.Sprint(val) != "ro-ok" {
		t.Fatalf("expected EVAL_RO on prod-ro, got val=%v err=%v", val, err)
	}
	if _, err := rm.api.RedisEvalLua("old-ro", "return 1", nil, nil, false); err == nil {
		t.Fatal("expected rejection when server lacks EVAL_RO")
	}

	// Pipeline guards & cap.
	if _, err := rm.api.RedisRunPipeline("prod-ro", []string{"GET a", "SET b 1"}, true); err == nil {
		t.Fatal("expected read-only pipeline rejection for SET")
	}
	if _, err := rm.api.RedisRunPipeline("prod-rw", []string{"SET api_key secret_xyz"}, false); err == nil {
		t.Fatal("expected confirmProd rejection for prod-rw mutating pipeline")
	} else if strings.Contains(err.Error(), "secret_xyz") {
		t.Fatalf("pipeline error leaked secret: %v", err)
	}
	if _, err := rm.api.RedisRunPipeline("prod-short", []string{"SET foo bar"}, false); err == nil {
		t.Fatal("expected confirmProd rejection for prod-us mutating pipeline")
	}
	tooMany := make([]string, 101)
	for i := range tooMany {
		tooMany[i] = "PING"
	}
	if _, err := rm.api.RedisRunPipeline("local-rw", tooMany, false); err == nil {
		t.Fatal("expected error for >100 pipeline commands")
	}
	pipeRes, err := rm.api.RedisRunPipeline("local-rw", []string{"PING", "GET foo"}, false)
	if err != nil || len(pipeRes) != 2 || !pipeRes[0].OK || !pipeRes[1].OK {
		t.Fatalf("unexpected pipeline results: %+v err=%v", pipeRes, err)
	}

	// Prefix memory tree.
	tree, err := rm.api.RedisAnalyzePrefixMemory("local-rw", ":", 100)
	if err != nil || len(tree) != 2 {
		t.Fatalf("unexpected prefix tree: %+v err=%v", tree, err)
	}
	if tree[0].Prefix != "cache" || tree[0].MemoryBytes != 1024 || tree[1].Prefix != "session" || tree[1].MemoryBytes != 500 || tree[1].KeyCount != 2 {
		t.Fatalf("unexpected prefix tree aggregates: %+v", tree)
	}

	// Monitor guards, redaction, and single-active-per-conn enforcement.
	if err := rm.api.RedisStartMonitor("prod-rw", false); err == nil {
		t.Fatal("expected confirmProd rejection for prod-rw MONITOR")
	}
	if err := rm.api.RedisStartMonitor("local-rw", false); err != nil {
		t.Fatalf("RedisStartMonitor: %v", err)
	}
	if err := rm.api.RedisStartMonitor("local-rw", false); err == nil {
		t.Fatal("expected duplicate monitor error for same connID")
	}
	var gotLines []string
	deadline := time.After(3 * time.Second)
	for len(gotLines) < 2 {
		select {
		case ev := <-monCh:
			gotLines = append(gotLines, ev.Line)
		case <-deadline:
			t.Fatalf("timed out waiting for monitor lines, got %v", gotLines)
		}
	}
	for _, line := range gotLines {
		if strings.Contains(line, "super_secret_pw") {
			t.Fatalf("monitor line leaked secret: %q", line)
		}
	}
	if err := rm.api.RedisStopMonitor("local-rw"); err != nil {
		t.Fatalf("RedisStopMonitor: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	for _, cmd := range *seen {
		if strings.HasPrefix(strings.ToUpper(cmd), "KEYS ") {
			t.Fatalf("forbidden KEYS command executed: %s", cmd)
		}
	}
}
