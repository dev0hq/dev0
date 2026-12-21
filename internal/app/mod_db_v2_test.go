package app

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/store"
)

func openTestDBModule(t *testing.T, resolve func(id string) (store.DBConnection, string, error)) (*DBModule, *store.DB) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "dev0-test.sqlite"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	mod := NewDBModule()
	migs := append(mod.Migrations(), savedQueriesMigration())
	if err := st.ApplyModuleMigrations("database", migs); err != nil {
		t.Fatalf("ApplyModuleMigrations: %v", err)
	}
	// Re-apply to verify idempotency.
	if err := st.ApplyModuleMigrations("database", migs); err != nil {
		t.Fatalf("ApplyModuleMigrations idempotent: %v", err)
	}
	if err := mod.Init(Deps{
		StopCtx:     context.Background(),
		DB:          st,
		ResolveConn: resolve,
	}); err != nil {
		t.Fatalf("DBModule.Init: %v", err)
	}
	t.Cleanup(func() { _ = mod.Close() })
	return mod, st
}

func TestSavedQueriesCRUD(t *testing.T) {
	mod, _ := openTestDBModule(t, nil)
	api := mod.api

	// Empty list returns non-nil empty slice.
	initial, err := api.ListSavedQueries("")
	if err != nil || initial == nil || len(initial) != 0 {
		t.Fatalf("expected empty non-nil list, got len=%d nil=%v err=%v", len(initial), initial == nil, err)
	}

	// Validation rejects blank title or SQL.
	if _, err := api.SaveQuery(SavedQuery{Title: " ", SQLText: "SELECT 1"}); err == nil {
		t.Fatal("expected error for blank title")
	}
	if _, err := api.SaveQuery(SavedQuery{Title: "Empty", SQLText: ""}); err == nil {
		t.Fatal("expected error for blank SQL")
	}
	if err := api.DeleteSavedQuery("  "); err == nil {
		t.Fatal("expected error for blank id delete")
	}

	globalQ, err := api.SaveQuery(SavedQuery{Folder: "Reports", Title: "Ping", SQLText: "SELECT 1"})
	if err != nil || globalQ.ID == "" || globalQ.UpdatedAt == "" {
		t.Fatalf("SaveQuery global: %+v err=%v", globalQ, err)
	}
	c1Q, err := api.SaveQuery(SavedQuery{Folder: "Users", Title: "Active", ConnID: "c1", SQLText: "SELECT * FROM users WHERE active = 1"})
	if err != nil {
		t.Fatalf("SaveQuery c1: %v", err)
	}
	c2Q, err := api.SaveQuery(SavedQuery{Folder: "Orders", Title: "Recent", ConnID: "c2", SQLText: "SELECT * FROM orders"})
	if err != nil {
		t.Fatalf("SaveQuery c2: %v", err)
	}

	// Scoping: c1 sees c1 + global, not c2.
	scoped, err := api.ListSavedQueries("c1")
	if err != nil || len(scoped) != 2 {
		t.Fatalf("expected 2 queries for c1, got %+v err=%v", scoped, err)
	}
	all, err := api.ListSavedQueries("")
	if err != nil || len(all) != 3 {
		t.Fatalf("expected 3 total queries, got %+v err=%v", all, err)
	}

	// Update existing saved query.
	c1Q.Title = "Active Users"
	c1Q.Folder = "Reports"
	updated, err := api.SaveQuery(c1Q)
	if err != nil || updated.ID != c1Q.ID || updated.Title != "Active Users" || updated.Folder != "Reports" {
		t.Fatalf("SaveQuery update: %+v err=%v", updated, err)
	}

	// Delete removes only the targeted entry.
	if err := api.DeleteSavedQuery(c2Q.ID); err != nil {
		t.Fatalf("DeleteSavedQuery: %v", err)
	}
	afterDel, err := api.ListSavedQueries("")
	if err != nil || len(afterDel) != 2 {
		t.Fatalf("expected 2 queries after delete, got %+v err=%v", afterDel, err)
	}
}

func TestDBTableDDL(t *testing.T) {
	dbFile := filepath.Join(t.TempDir(), "widgets.sqlite")
	conn := store.DBConnection{ID: "c-ddl", Label: "SQLite", Engine: "sqlite", FilePath: dbFile}
	mgr := db.NewManager(nil)
	defer mgr.ClosePools()
	if _, err := mgr.ImportSQLText(conn, "", "init.sql", `
		CREATE TABLE widgets (id INTEGER PRIMARY KEY, slug TEXT NOT NULL UNIQUE, title TEXT);
		CREATE INDEX idx_widgets_title ON widgets(title);
	`); err != nil {
		t.Fatalf("seed sqlite: %v", err)
	}

	mod, _ := openTestDBModule(t, func(id string) (store.DBConnection, string, error) {
		if id == conn.ID {
			return conn, "", nil
		}
		return store.DBConnection{}, "", fmt.Errorf("unknown conn %q", id)
	})

	ddl, err := mod.api.GetDBTableDDL(conn.ID, "widgets")
	if err != nil {
		t.Fatalf("GetDBTableDDL: %v", err)
	}
	if ddl.Engine != "sqlite" || ddl.Table != "widgets" || !strings.Contains(ddl.CreateSQL, "CREATE TABLE widgets") {
		t.Fatalf("unexpected DDL: %+v", ddl)
	}
	if len(ddl.Indexes) == 0 {
		t.Fatalf("expected indexes for widgets, got %+v", ddl)
	}
	if _, err := mod.api.GetDBTableDDL(conn.ID, "bad;name"); err == nil {
		t.Fatal("expected error for unsafe table identifier")
	}
}

func readMiniRESP(r *bufio.Reader) ([]string, error) {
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
	for range n {
		hdr, err := r.ReadString('\n')
		if err != nil {
			return nil, err
		}
		hdr = strings.TrimRight(hdr, "\r\n")
		if !strings.HasPrefix(hdr, "$") {
			return nil, fmt.Errorf("unexpected resp header %q", hdr)
		}
		sz, err := strconv.Atoi(hdr[1:])
		if err != nil {
			return nil, err
		}
		buf := make([]byte, sz+2)
		read := 0
		for read < len(buf) {
			k, rerr := r.Read(buf[read:])
			if rerr != nil {
				return nil, rerr
			}
			read += k
		}
		args = append(args, string(buf[:sz]))
	}
	return args, nil
}

func TestRedisStats(t *testing.T) {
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
					args, err := readMiniRESP(r)
					if err != nil || len(args) == 0 {
						return
					}
					switch strings.ToUpper(args[0]) {
					case "HELLO":
						fmt.Fprint(w, "-ERR unknown command 'HELLO'\r\n")
					case "CLIENT":
						fmt.Fprint(w, "+OK\r\n")
					case "SCAN":
						fmt.Fprint(w, "*2\r\n$1\r\n0\r\n*1\r\n$4\r\nkey1\r\n")
					case "MEMORY":
						fmt.Fprint(w, ":256\r\n")
					case "TYPE":
						fmt.Fprint(w, "+string\r\n")
					case "SLOWLOG":
						ts := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC).Unix()
						fmt.Fprintf(w, "*1\r\n*4\r\n:7\r\n:%d\r\n:900\r\n*2\r\n$3\r\nGET\r\n$4\r\nkey1\r\n", ts)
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
	defer func() {
		_ = ln.Close()
		<-done
	}()

	_, portStr, _ := net.SplitHostPort(ln.Addr().String())
	port, _ := strconv.Atoi(portStr)
	conn := store.DBConnection{
		ID:       "r-mod-stats",
		Label:    "Redis Test",
		Engine:   "redis",
		Host:     "127.0.0.1",
		Port:     port,
		ReadOnly: true,
		TLSMode:  "disable",
	}

	rm := NewRedisModule()
	if err := rm.Init(Deps{
		StopCtx: context.Background(),
		ResolveConn: func(id string) (store.DBConnection, string, error) {
			if id == conn.ID {
				return conn, "", nil
			}
			return store.DBConnection{}, "", fmt.Errorf("unknown conn %q", id)
		},
	}); err != nil {
		t.Fatalf("RedisModule.Init: %v", err)
	}
	defer func() { _ = rm.Close() }()

	stats, err := rm.api.RedisMemoryStats(conn.ID, 50)
	if err != nil {
		t.Fatalf("RedisMemoryStats: %v", err)
	}
	if stats.SampledKeys != 1 || stats.TotalBytes != 256 || len(stats.TopKeys) != 1 || stats.TopKeys[0].Key != "key1" {
		t.Fatalf("unexpected memory stats: %+v", stats)
	}

	slow, err := rm.api.RedisSlowlog(conn.ID, 10)
	if err != nil {
		t.Fatalf("RedisSlowlog: %v", err)
	}
	if len(slow) != 1 || slow[0].ID != 7 || slow[0].DurationUs != 900 {
		t.Fatalf("unexpected slowlog: %+v", slow)
	}
}
