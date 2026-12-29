package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/httpclient"
	"github.com/dev0hq/dev0/internal/redisx"
	"github.com/dev0hq/dev0/internal/remote"
	"github.com/dev0hq/dev0/internal/store"
)

func TestStreamDBQueryViaPluginEnforcesReadOnly(t *testing.T) {
	dm := NewDBModule()
	roConn := store.DBConnection{
		ID:       "ro-local",
		Label:    "Local RO",
		Engine:   "sqlite",
		Env:      "local",
		ReadOnly: true,
	}
	if err := dm.Init(Deps{
		StopCtx: context.Background(),
		Config:  func() config.Config { return config.Config{SafeModeDefault: false} },
		ResolveConn: func(id string) (store.DBConnection, string, error) {
			if id == roConn.ID {
				return roConn, "", nil
			}
			return store.DBConnection{}, "", os.ErrNotExist
		},
	}); err != nil {
		t.Fatalf("Init DBModule: %v", err)
	}
	_, err := dm.api.StreamDBQueryViaPlugin("any", roConn.ID, "INSERT INTO users (id) VALUES (1)", 10, 10, true)
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "read-only") {
		t.Fatalf("expected read-only rejection on StreamDBQueryViaPlugin, got: %v", err)
	}
}

func TestDBRowImportRestoreRejectProdConnections(t *testing.T) {
	tmp := t.TempDir()
	dumpFile := filepath.Join(tmp, "dump.sql")
	if err := os.WriteFile(dumpFile, []byte("SELECT 1;"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, env := range []string{"production", "prod-us", "live"} {
		dm := NewDBModule()
		c := store.DBConnection{
			ID:       "c-" + env,
			Label:    "Conn " + env,
			Engine:   "sqlite",
			FilePath: filepath.Join(tmp, "a.sqlite"),
			Env:      env,
		}
		if err := dm.Init(Deps{
			StopCtx: context.Background(),
			Config:  func() config.Config { return config.Config{SafeModeDefault: true, BackupDir: tmp} },
			ResolveConn: func(string) (store.DBConnection, string, error) {
				return c, "", nil
			},
		}); err != nil {
			t.Fatal(err)
		}
		cases := map[string]error{
			"UpdateDBRowByKey":           dm.api.UpdateDBRowByKey(c.ID, "t", map[string]any{"id": 1}, "a", 2),
			"DeleteDBRowByKey":           dm.api.DeleteDBRowByKey(c.ID, "t", map[string]any{"id": 1}),
			"InsertDBRow":                dm.api.InsertDBRow(c.ID, "t", map[string]any{"id": 1}),
			"ImportSQLDump":              func() error { _, e := dm.api.ImportSQLDump(c.ID, dumpFile); return e }(),
			"ImportSQLText":              func() error { _, e := dm.api.ImportSQLText(c.ID, "a.sql", "SELECT 1;"); return e }(),
			"RestoreDB":                  dm.api.RestoreDB(c.ID, dumpFile),
			"InsertDBRowInDatabase":      dm.api.InsertDBRowInDatabase(c.ID, "db1", "t", map[string]any{"id": 1}),
			"UpdateDBRowByKeyInDatabase": dm.api.UpdateDBRowByKeyInDatabase(c.ID, "db1", "t", map[string]any{"id": 1}, "a", 2),
			"DeleteDBRowByKeyInDatabase": dm.api.DeleteDBRowByKeyInDatabase(c.ID, "db1", "t", map[string]any{"id": 1}),
		}
		for name, err := range cases {
			if err == nil || !strings.Contains(strings.ToLower(err.Error()), "production") {
				t.Errorf("env=%q %s: expected production confirmation error, got %v", env, name, err)
			}
		}
	}
}

func TestSFTPWritesRejectProdHosts(t *testing.T) {
	tmp := t.TempDir()
	localFile := filepath.Join(tmp, "upload.txt")
	if err := os.WriteFile(localFile, []byte("hi"), 0o600); err != nil {
		t.Fatal(err)
	}
	sdb, err := store.Open(filepath.Join(tmp, "dev0.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sdb.Close() }()

	host := store.SSHHost{
		ID:       "h-live",
		Label:    "Live Box",
		Host:     "127.0.0.1",
		Port:     22,
		Username: "deploy",
		Env:      "live",
	}
	if err := sdb.SaveSSHHost(host); err != nil {
		t.Fatal(err)
	}
	sm := NewSSHModule()
	if err := sm.Init(Deps{
		StopCtx: context.Background(),
		DB:      sdb,
	}); err != nil {
		t.Fatal(err)
	}
	cases := map[string]error{
		"SFTPWriteFile":        sm.api.SFTPWriteFile(host.ID, "/tmp/x", "hi", false),
		"SFTPMkdir":            sm.api.SFTPMkdir(host.ID, "/tmp/d", false),
		"SFTPRename":           sm.api.SFTPRename(host.ID, "/tmp/a", "/tmp/b", false),
		"SFTPDelete":           sm.api.SFTPDelete(host.ID, "/tmp/a", false, false),
		"SFTPChmod":            sm.api.SFTPChmod(host.ID, "/tmp/a", 0o644, false),
		"SFTPUploadFile":       sm.api.SFTPUploadFile(host.ID, localFile, "/tmp/u"),
		"SFTPUploadFileWithID": sm.api.SFTPUploadFileWithID("tx-1", host.ID, localFile, "/tmp/u", false),
	}
	for name, err := range cases {
		if err == nil || !strings.Contains(strings.ToLower(err.Error()), "production") {
			t.Errorf("%s: expected production confirmation error, got %v", name, err)
		}
	}
	// With confirmProd=true, the guard must allow proceeding (failing later on unconnected SSH host, not prod guard).
	confirmed := map[string]error{
		"SFTPWriteFile":        sm.api.SFTPWriteFile(host.ID, "/tmp/x", "hi", true),
		"SFTPMkdir":            sm.api.SFTPMkdir(host.ID, "/tmp/d", true),
		"SFTPRename":           sm.api.SFTPRename(host.ID, "/tmp/a", "/tmp/b", true),
		"SFTPDelete":           sm.api.SFTPDelete(host.ID, "/tmp/a", false, true),
		"SFTPChmod":            sm.api.SFTPChmod(host.ID, "/tmp/a", 0o644, true),
		"SFTPUploadFileWithID": sm.api.SFTPUploadFileWithID("tx-2", host.ID, localFile, "/tmp/u", true),
	}
	for name, err := range confirmed {
		if err != nil && strings.Contains(strings.ToLower(err.Error()), "production") {
			t.Errorf("%s(confirmProd=true): must bypass prod guard, got %v", name, err)
		}
	}
}

func TestRedisEvalLuaHonorsSafeModeDefault(t *testing.T) {
	port, _, _, stop := startFakeV6Redis(t, true, "")
	defer stop()
	conn := store.DBConnection{
		ID:      "local-safe-lua",
		Label:   "Local Safe",
		Engine:  "redis",
		Host:    "127.0.0.1",
		Port:    port,
		Env:     "local",
		TLSMode: "disable",
	}
	defer redisx.EvictPool(conn.ID)

	safeMode := true
	rm := NewRedisModule()
	if err := rm.Init(Deps{
		StopCtx: context.Background(),
		Config:  func() config.Config { return config.Config{SafeModeDefault: safeMode} },
		ResolveConn: func(id string) (store.DBConnection, string, error) {
			return conn, "", nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rm.Close() }()

	// With SafeModeDefault=true and confirmProd=false, RedisEvalLua must use EVAL_RO ("ro-ok").
	val, err := rm.api.RedisEvalLua(conn.ID, "return 1", nil, nil, false)
	if err != nil || val != "ro-ok" {
		t.Fatalf("expected EVAL_RO under SafeModeDefault=true, got val=%v err=%v", val, err)
	}
	// With confirmProd=true, mutating EVAL is permitted ("rw-ok").
	val2, err := rm.api.RedisEvalLua(conn.ID, "return 1", nil, nil, true)
	if err != nil || val2 != "rw-ok" {
		t.Fatalf("expected EVAL with confirmProd=true, got val=%v err=%v", val2, err)
	}
}

func TestRedactRedisCommandAndWebhookEvent(t *testing.T) {
	cmds := []struct {
		in     string
		secret string
	}{
		{"CONFIG SET requirepass superreqpass", "superreqpass"},
		{"AUTH myredispass", "myredispass"},
		{"ACL SETUSER app >aclpass123", "aclpass123"},
		{"SET api_pass secretval", "secretval"},
		{"MSET pwd msetsecret other ok", "msetsecret"},
	}
	for _, tc := range cmds {
		got := redactRedisCommand(tc.in)
		if strings.Contains(got, tc.secret) {
			t.Errorf("redactRedisCommand(%q) leaked %q: %q", tc.in, tc.secret, got)
		}
	}

	ev := redactWebhookEvent(httpclient.WebhookEvent{
		ID:     "wh-1",
		Method: "POST",
		Path:   "/hook?token=urltoksecret",
		Headers: map[string]string{
			"Authorization": "Token hdrtoksecret",
			"Cookie":        "sid=cooksecret",
			"Content-Type":  "application/json",
		},
		Body: `{"password":"bodypwsecret"}`,
	})
	if strings.Contains(ev.Path, "urltoksecret") || strings.Contains(ev.Body, "bodypwsecret") {
		t.Fatalf("expected webhook path/body redacted, got %+v", ev)
	}
	if ev.Headers["Authorization"] != "[REDACTED]" || ev.Headers["Cookie"] != "[REDACTED]" || ev.Headers["Content-Type"] != "application/json" {
		t.Fatalf("unexpected redacted webhook headers: %+v", ev.Headers)
	}
}

func TestRemoteIsProdEnvParity(t *testing.T) {
	for _, env := range []string{"prod", "production", "live", "PROD", "prod-eu", "prod_main", "production-1", "live-us", "live_main"} {
		if !remote.IsProdEnv(env) {
			t.Errorf("expected remote.IsProdEnv(%q) == true", env)
		}
	}
	for _, env := range []string{"", "local", "staging", "dev", "liveness"} {
		if remote.IsProdEnv(env) {
			t.Errorf("expected remote.IsProdEnv(%q) == false", env)
		}
	}
}
