package db

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/store"
)

func newTestSQLiteAdminConn(t *testing.T, readOnly bool) (*Manager, store.DBConnection) {
	t.Helper()
	dir := t.TempDir()
	dbFile := filepath.Join(dir, "admin.db")
	rwConn := store.DBConnection{ID: "adm-rw", Label: "Admin", Engine: "sqlite", FilePath: dbFile}
	mgr := NewManager(nil)
	t.Cleanup(mgr.ClosePools)

	handle, release, err := mgr.acquire(rwConn, "")
	if err != nil {
		t.Fatalf("acquire sqlite: %v", err)
	}
	defer release()

	stmts := []string{
		`CREATE TABLE users (id INTEGER PRIMARY KEY, email TEXT UNIQUE NOT NULL)`,
		`CREATE VIEW active_users AS SELECT id, email FROM users`,
		`INSERT INTO users (email) VALUES ('a@example.com')`,
	}
	for _, s := range stmts {
		if _, err := handle.Exec(s); err != nil {
			t.Fatalf("seed %q: %v", s, err)
		}
	}

	if readOnly {
		return mgr, store.DBConnection{ID: "adm-ro", Label: "AdminRO", Engine: "sqlite", FilePath: dbFile, ReadOnly: true}
	}
	return mgr, rwConn
}

func TestServerSummarySQLite(t *testing.T) {
	mgr, conn := newTestSQLiteAdminConn(t, true)
	summary, err := mgr.GetServerSummary(context.Background(), conn, "")
	if err != nil {
		t.Fatalf("GetServerSummary: %v", err)
	}
	if summary.Engine != "sqlite" {
		t.Fatalf("expected engine sqlite, got %q", summary.Engine)
	}
	if summary.Version == "" || !strings.Contains(summary.Version, "journal_mode=") || !strings.Contains(summary.Version, "page_size=") || !strings.Contains(summary.Version, "page_count=") {
		t.Fatalf("expected version with sqlite pragma details, got %q", summary.Version)
	}
	if !summary.ReadOnly {
		t.Fatalf("expected ReadOnly=true")
	}
	if summary.CurrentDatabase != "admin.db" {
		t.Fatalf("expected CurrentDatabase admin.db, got %q", summary.CurrentDatabase)
	}
	if summary.ActiveConns != 1 {
		t.Fatalf("expected ActiveConns=1, got %d", summary.ActiveConns)
	}
}

func TestServerProcessesAndUsersSQLite(t *testing.T) {
	mgr, conn := newTestSQLiteAdminConn(t, false)
	procs, err := mgr.ListServerProcesses(context.Background(), conn, "")
	if err != nil {
		t.Fatalf("ListServerProcesses: %v", err)
	}
	if procs == nil || len(procs) != 0 {
		t.Fatalf("expected empty non-nil slice for SQLite processes, got %#v", procs)
	}

	users, err := mgr.ListServerUsers(context.Background(), conn, "")
	if err != nil {
		t.Fatalf("ListServerUsers: %v", err)
	}
	if users == nil || len(users) != 0 {
		t.Fatalf("expected empty non-nil slice for SQLite users, got %#v", users)
	}
}

func TestKillServerProcessValidation(t *testing.T) {
	mgr, roConn := newTestSQLiteAdminConn(t, true)
	rwConn := roConn
	rwConn.ReadOnly = false

	// Must refuse on read-only connection before doing anything else.
	if err := mgr.KillServerProcess(context.Background(), roConn, "", "42"); err == nil || !strings.Contains(strings.ToLower(err.Error()), "read-only") {
		t.Fatalf("expected read-only error, got %v", err)
	}

	// Must reject non-positive / malformed PIDs.
	for _, bad := range []string{"", "0", "-5", "+5", "abc", "1; DROP TABLE users", "12.3"} {
		if err := mgr.KillServerProcess(context.Background(), rwConn, "", bad); err == nil || !strings.Contains(strings.ToLower(err.Error()), "invalid process id") {
			t.Fatalf("expected invalid process ID error for %q, got %v", bad, err)
		}
	}

	// Must return unsupported error on SQLite.
	if err := mgr.KillServerProcess(context.Background(), rwConn, "", "123"); err == nil || !strings.Contains(strings.ToLower(err.Error()), "not supported") {
		t.Fatalf("expected unsupported SQLite error, got %v", err)
	}

	// Unsupported engine error check.
	badEngine := store.DBConnection{ID: "bad-eng", Engine: "oracle"}
	if err := mgr.KillServerProcess(context.Background(), badEngine, "", "1"); err == nil || !strings.Contains(strings.ToLower(err.Error()), "unsupported") {
		t.Fatalf("expected unsupported engine error, got %v", err)
	}
}

func TestServerVariablesAndStatusSQLite(t *testing.T) {
	mgr, conn := newTestSQLiteAdminConn(t, false)

	allVars, err := mgr.ListServerVariables(context.Background(), conn, "", "")
	if err != nil {
		t.Fatalf("ListServerVariables: %v", err)
	}
	if len(allVars) < 5 {
		t.Fatalf("expected multiple SQLite variables, got %d", len(allVars))
	}

	filteredVars, err := mgr.ListServerVariables(context.Background(), conn, "", "PAGE_")
	if err != nil {
		t.Fatalf("ListServerVariables filtered: %v", err)
	}
	if len(filteredVars) == 0 {
		t.Fatalf("expected variables matching PAGE_")
	}
	for _, kv := range filteredVars {
		if !matchServerKVFilter(kv, "page_") {
			t.Fatalf("unexpected non-matching variable: %+v", kv)
		}
	}

	noMatch, err := mgr.ListServerVariables(context.Background(), conn, "", "definitely_no_such_pragma_xyz")
	if err != nil {
		t.Fatalf("ListServerVariables no match: %v", err)
	}
	if len(noMatch) != 0 {
		t.Fatalf("expected 0 vars, got %d", len(noMatch))
	}

	allStats, err := mgr.ListServerStatus(context.Background(), conn, "", "")
	if err != nil {
		t.Fatalf("ListServerStatus: %v", err)
	}
	foundTableCount := false
	foundBytes := false
	for _, kv := range allStats {
		if kv.Name == "table_count" && kv.Value == "1" {
			foundTableCount = true
		}
		if kv.Name == "database_bytes" && kv.Value != "0" {
			foundBytes = true
		}
	}
	if !foundTableCount || !foundBytes {
		t.Fatalf("expected table_count=1 and non-zero database_bytes in stats: %+v", allStats)
	}

	filteredStats, err := mgr.ListServerStatus(context.Background(), conn, "", "COUNT")
	if err != nil {
		t.Fatalf("ListServerStatus filtered: %v", err)
	}
	if len(filteredStats) == 0 {
		t.Fatalf("expected stats matching COUNT")
	}
}

func TestServerAdminUnsupportedEngineAndSecretScrub(t *testing.T) {
	mgr := NewManager(nil)
	t.Cleanup(mgr.ClosePools)

	conn := store.DBConnection{ID: "unsup-1", Engine: "oracle"}
	if _, err := mgr.GetServerSummary(context.Background(), conn, "s3cr3t"); err == nil || !strings.Contains(err.Error(), "unsupported") {
		t.Fatalf("expected unsupported error from GetServerSummary, got %v", err)
	}
	if _, err := mgr.ListServerProcesses(context.Background(), conn, "s3cr3t"); err == nil {
		t.Fatalf("expected error from ListServerProcesses")
	}
	if _, err := mgr.ListServerVariables(context.Background(), conn, "s3cr3t", ""); err == nil {
		t.Fatalf("expected error from ListServerVariables")
	}
	if _, err := mgr.ListServerStatus(context.Background(), conn, "s3cr3t", ""); err == nil {
		t.Fatalf("expected error from ListServerStatus")
	}
	if _, err := mgr.ListServerUsers(context.Background(), conn, "s3cr3t"); err == nil {
		t.Fatalf("expected error from ListServerUsers")
	}

	if !isPermissionDeniedError(errString("ERROR 1142 (42000): SELECT command denied to user 'dev'@'%' for table 'user'")) {
		t.Fatalf("expected MySQL 1142 to be treated as permission denied")
	}
	if !isPermissionDeniedError(errString("pq: permission denied for view pg_stat_activity")) {
		t.Fatalf("expected Postgres permission denied error detection")
	}
	if isPermissionDeniedError(errString("connection refused")) {
		t.Fatalf("did not expect connection refused to be permission denied")
	}

	// Verify MSSQL config sets Protocols:["tcp"] so unreachable/empty-host dials return an error instead of panicking in go-mssqldb.
	mssqlCfg, err := buildMSSQLConfig(store.DBConnection{Engine: "mssql"}, "")
	if err != nil || len(mssqlCfg.Protocols) != 1 || mssqlCfg.Protocols[0] != "tcp" {
		t.Fatalf("expected mssql tcp protocol configured, got cfg=%+v err=%v", mssqlCfg, err)
	}
	if _, err := mgr.GetServerSummary(context.Background(), store.DBConnection{ID: "mssql-closed", Engine: "mssql", Host: "127.0.0.1", Port: 1}, "s3cr3t"); err == nil {
		t.Fatalf("expected clean dial error from unreachable MSSQL server")
	} else if strings.Contains(err.Error(), "s3cr3t") {
		t.Fatalf("expected secret scrubbed from MSSQL error, got %v", err)
	}
}

type errString string

func (e errString) Error() string { return string(e) }
