package app

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/redisx"
	"github.com/dev0hq/dev0/internal/store"
)

func startStubRedisForAPI(t *testing.T) (int, func()) {
	t.Helper()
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
			go func(c net.Conn) {
				defer func() { _ = c.Close() }()
				r := bufio.NewReader(c)
				w := bufio.NewWriter(c)
				for {
					line, err := r.ReadString('\n')
					if err != nil {
						return
					}
					line = strings.TrimRight(line, "\r\n")
					var args []string
					if strings.HasPrefix(line, "*") {
						n, _ := strconv.Atoi(line[1:])
						for i := 0; i < n; i++ {
							hlen, err := r.ReadString('\n')
							if err != nil {
								return
							}
							sz, _ := strconv.Atoi(strings.TrimSpace(hlen[1:]))
							buf := make([]byte, sz+2)
							if _, err := io.ReadFull(r, buf); err != nil {
								return
							}
							args = append(args, string(buf[:sz]))
						}
					}
					if len(args) == 0 {
						continue
					}
					switch strings.ToUpper(args[0]) {
					case "HELLO":
						_, _ = fmt.Fprint(w, "-ERR unknown command 'HELLO'\r\n")
					case "CLIENT", "LSET":
						_, _ = fmt.Fprint(w, "+OK\r\n")
					case "PING":
						_, _ = fmt.Fprint(w, "+PONG\r\n")
					case "HSET", "HDEL", "LPUSH", "RPUSH", "LREM", "SADD", "SREM", "ZADD", "ZREM", "HLEN", "LLEN", "SCARD", "ZCARD":
						_, _ = fmt.Fprint(w, ":1\r\n")
					case "HSCAN", "SSCAN":
						_, _ = fmt.Fprint(w, "*2\r\n$1\r\n0\r\n*0\r\n")
					case "LRANGE", "ZRANGE":
						_, _ = fmt.Fprint(w, "*0\r\n")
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
	return port, func() {
		_ = ln.Close()
		<-done
	}
}

func TestRedisAPICollectionsConfirmProdAndReadOnly(t *testing.T) {
	port, stopSrv := startStubRedisForAPI(t)
	defer stopSrv()

	conns := map[string]store.DBConnection{
		"prod-rw": {
			ID:      "prod-rw",
			Label:   "Prod Redis",
			Engine:  "redis",
			Env:     "production",
			Host:    "127.0.0.1",
			Port:    port,
			TLSMode: "disable",
		},
		"prod-ro": {
			ID:       "prod-ro",
			Label:    "Prod Redis RO",
			Engine:   "redis",
			Env:      "production",
			ReadOnly: true,
			Host:     "127.0.0.1",
			Port:     port,
			TLSMode:  "disable",
		},
	}

	mod := NewRedisModule()
	if err := mod.Init(Deps{
		Config: func() config.Config { return config.Config{SafeModeDefault: true} },
		ResolveConn: func(id string) (store.DBConnection, string, error) {
			c, ok := conns[id]
			if !ok {
				return store.DBConnection{}, "", fmt.Errorf("missing conn %s", id)
			}
			return c, "", nil
		},
	}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	defer func() {
		_ = mod.Close()
		redisx.EvictPool("prod-rw")
		redisx.EvictPool("prod-ro")
	}()
	api := mod.api

	// Every mutating RPC must reject production writes when confirmProd=false.
	if _, err := api.RedisHashSet("prod-rw", "h", "f", "v", false); err == nil || !strings.Contains(err.Error(), "confirmation") {
		t.Fatalf("expected confirmProd error for RedisHashSet, got %v", err)
	}
	if _, err := api.RedisHashDel("prod-rw", "h", []string{"f"}, false); err == nil || !strings.Contains(err.Error(), "confirmation") {
		t.Fatalf("expected confirmProd error for RedisHashDel, got %v", err)
	}
	if _, err := api.RedisListPush("prod-rw", "l", []string{"v"}, true, false); err == nil || !strings.Contains(err.Error(), "confirmation") {
		t.Fatalf("expected confirmProd error for RedisListPush, got %v", err)
	}
	if err := api.RedisListSet("prod-rw", "l", 0, "v", false); err == nil || !strings.Contains(err.Error(), "confirmation") {
		t.Fatalf("expected confirmProd error for RedisListSet, got %v", err)
	}
	if _, err := api.RedisListRem("prod-rw", "l", 1, "v", false); err == nil || !strings.Contains(err.Error(), "confirmation") {
		t.Fatalf("expected confirmProd error for RedisListRem, got %v", err)
	}
	if _, err := api.RedisSetAdd("prod-rw", "s", []string{"m"}, false); err == nil || !strings.Contains(err.Error(), "confirmation") {
		t.Fatalf("expected confirmProd error for RedisSetAdd, got %v", err)
	}
	if _, err := api.RedisSetRem("prod-rw", "s", []string{"m"}, false); err == nil || !strings.Contains(err.Error(), "confirmation") {
		t.Fatalf("expected confirmProd error for RedisSetRem, got %v", err)
	}
	if _, err := api.RedisZSetAdd("prod-rw", "z", 1.5, "m", false); err == nil || !strings.Contains(err.Error(), "confirmation") {
		t.Fatalf("expected confirmProd error for RedisZSetAdd, got %v", err)
	}
	if _, err := api.RedisZSetRem("prod-rw", "z", []string{"m"}, false); err == nil || !strings.Contains(err.Error(), "confirmation") {
		t.Fatalf("expected confirmProd error for RedisZSetRem, got %v", err)
	}

	// ReadOnly connections still reject writes even when confirmProd=true.
	if _, err := api.RedisHashSet("prod-ro", "h", "f", "v", true); err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Fatalf("expected read-only error for prod-ro RedisHashSet, got %v", err)
	}
	if _, err := api.RedisZSetAdd("prod-ro", "z", 1, "m", true); err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Fatalf("expected read-only error for prod-ro RedisZSetAdd, got %v", err)
	}

	// Production writes proceed when confirmProd=true on writable connection.
	if _, err := api.RedisHashSet("prod-rw", "h", "f", "v", true); err != nil {
		t.Fatalf("RedisHashSet confirmed: %v", err)
	}
	if _, err := api.RedisHashDel("prod-rw", "h", []string{"f"}, true); err != nil {
		t.Fatalf("RedisHashDel confirmed: %v", err)
	}
	if _, err := api.RedisListPush("prod-rw", "l", []string{"v"}, false, true); err != nil {
		t.Fatalf("RedisListPush confirmed: %v", err)
	}
	if err := api.RedisListSet("prod-rw", "l", 0, "v", true); err != nil {
		t.Fatalf("RedisListSet confirmed: %v", err)
	}
	if _, err := api.RedisListRem("prod-rw", "l", 1, "v", true); err != nil {
		t.Fatalf("RedisListRem confirmed: %v", err)
	}
	if _, err := api.RedisSetAdd("prod-rw", "s", []string{"m"}, true); err != nil {
		t.Fatalf("RedisSetAdd confirmed: %v", err)
	}
	if _, err := api.RedisSetRem("prod-rw", "s", []string{"m"}, true); err != nil {
		t.Fatalf("RedisSetRem confirmed: %v", err)
	}
	if _, err := api.RedisZSetAdd("prod-rw", "z", 1.5, "m", true); err != nil {
		t.Fatalf("RedisZSetAdd confirmed: %v", err)
	}
	if _, err := api.RedisZSetRem("prod-rw", "z", []string{"m"}, true); err != nil {
		t.Fatalf("RedisZSetRem confirmed: %v", err)
	}

	// Read RPCs work on prod-ro without confirmation.
	if _, err := api.RedisHashScan("prod-ro", "h", 0, "*", 25); err != nil {
		t.Fatalf("RedisHashScan prod-ro: %v", err)
	}
	if _, err := api.RedisListRange("prod-ro", "l", 0, 24); err != nil {
		t.Fatalf("RedisListRange prod-ro: %v", err)
	}
	if _, err := api.RedisSetScan("prod-ro", "s", 0, "*", 25); err != nil {
		t.Fatalf("RedisSetScan prod-ro: %v", err)
	}
	if _, err := api.RedisZSetRange("prod-ro", "z", 0, 24); err != nil {
		t.Fatalf("RedisZSetRange prod-ro: %v", err)
	}

	// checkRedisProdConfirm must cover unified db.IsProdEnv variants (prod, prod-*, prod_*, production-*).
	for _, env := range []string{"prod", "PROD", "prod-us", "prod_main", "production-eu"} {
		if err := checkRedisProdConfirm(store.DBConnection{Env: env}, false, "HSET"); err == nil {
			t.Errorf("expected checkRedisProdConfirm to reject env=%q without confirmProd", env)
		}
		if err := checkRedisProdConfirm(store.DBConnection{Env: env}, true, "HSET"); err != nil {
			t.Errorf("expected checkRedisProdConfirm to allow env=%q with confirmProd=true: %v", env, err)
		}
	}
	for _, env := range []string{"", "local", "staging", "product"} {
		if err := checkRedisProdConfirm(store.DBConnection{Env: env}, false, "HSET"); err != nil {
			t.Errorf("expected checkRedisProdConfirm to allow non-prod env=%q: %v", env, err)
		}
	}
}
