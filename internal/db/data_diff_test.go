package db

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/store"
)

func seedDiffSQLite(t *testing.T, path, schema string) store.DBConnection {
	t.Helper()
	conn := store.DBConnection{ID: filepath.Base(path), Label: filepath.Base(path), Engine: "sqlite", FilePath: path}
	h, err := openSQLite(conn, "", nil)
	if err != nil {
		t.Fatalf("open sqlite %s: %v", path, err)
	}
	defer func() { _ = h.Close() }()
	if _, err := h.Exec(schema); err != nil {
		t.Fatalf("seed sqlite %s: %v", path, err)
	}
	return conn
}

func TestDiffTableDataAndApplyDataSync(t *testing.T) {
	dir := t.TempDir()
	src := seedDiffSQLite(t, filepath.Join(dir, "src.sqlite"), `
		CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT, role TEXT);
		INSERT INTO users (id, name, role) VALUES (1, 'Alice', 'admin'), (2, 'Bob', 'editor'), (3, 'Carol', 'viewer');
	`)
	tgt := seedDiffSQLite(t, filepath.Join(dir, "tgt.sqlite"), `
		CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT, role TEXT);
		INSERT INTO users (id, name, role) VALUES (1, 'Alice', 'admin'), (2, 'Bobby', 'editor'), (4, 'Dave', 'guest');
	`)

	mgr := NewManager(nil)
	defer mgr.ClosePools()

	ctx := context.Background()
	diff, err := mgr.DiffTableData(ctx, src, "", tgt, "", DataDiffOptions{Table: "users"})
	if err != nil {
		t.Fatalf("DiffTableData: %v", err)
	}
	if len(diff.KeyColumns) != 1 || diff.KeyColumns[0] != "id" {
		t.Fatalf("expected auto-detected PK [id], got %v", diff.KeyColumns)
	}
	if diff.Summary.Added != 1 || diff.Summary.Removed != 1 || diff.Summary.Changed != 1 || diff.Summary.Unchanged != 1 {
		t.Fatalf("unexpected summary: %+v", diff.Summary)
	}
	if len(diff.SyncSQL) != 3 {
		t.Fatalf("expected 3 sync statements, got %v", diff.SyncSQL)
	}

	// Read-only target refuses ApplyDataSync.
	roTgt := tgt
	roTgt.ReadOnly = true
	if err := mgr.ApplyDataSync(ctx, roTgt, "", "", diff.SyncSQL); err == nil {
		t.Fatal("expected read-only target to reject ApplyDataSync")
	}

	// Failing statement rolls back entire transaction.
	if err := mgr.ApplyDataSync(ctx, tgt, "", "", append(append([]string{}, diff.SyncSQL...), "INVALID SQL")); err == nil {
		t.Fatal("expected invalid statement to fail ApplyDataSync")
	}
	afterFail, err := mgr.DiffTableData(ctx, src, "", tgt, "", DataDiffOptions{Table: "users"})
	if err != nil {
		t.Fatalf("DiffTableData after rollback: %v", err)
	}
	if afterFail.Summary.Added != 1 || afterFail.Summary.Removed != 1 || afterFail.Summary.Changed != 1 {
		t.Fatalf("expected rollback to preserve target state, got %+v", afterFail.Summary)
	}

	// Apply valid sync SQL and verify target now matches source.
	if err := mgr.ApplyDataSync(ctx, tgt, "", "", diff.SyncSQL); err != nil {
		t.Fatalf("ApplyDataSync: %v", err)
	}
	afterSync, err := mgr.DiffTableData(ctx, src, "", tgt, "", DataDiffOptions{Table: "users"})
	if err != nil {
		t.Fatalf("DiffTableData after sync: %v", err)
	}
	if afterSync.Summary.Added != 0 || afterSync.Summary.Removed != 0 || afterSync.Summary.Changed != 0 || afterSync.Summary.Unchanged != 3 {
		t.Fatalf("expected identical tables after sync, got %+v", afterSync.Summary)
	}
}

func TestDiffTableDataTruncationAndQuoting(t *testing.T) {
	dir := t.TempDir()
	src := seedDiffSQLite(t, filepath.Join(dir, "s2.sqlite"), `
		CREATE TABLE items (id INTEGER PRIMARY KEY, label TEXT);
		INSERT INTO items (id, label) VALUES (1, 'a'), (2, 'b'), (3, 'c');
	`)
	tgt := seedDiffSQLite(t, filepath.Join(dir, "t2.sqlite"), `
		CREATE TABLE items (id INTEGER PRIMARY KEY, label TEXT);
		INSERT INTO items (id, label) VALUES (1, 'a');
	`)
	mgr := NewManager(nil)
	defer mgr.ClosePools()

	res, err := mgr.DiffTableData(context.Background(), src, "", tgt, "", DataDiffOptions{Table: "items", MaxRows: 2})
	if err != nil {
		t.Fatalf("DiffTableData maxRows=2: %v", err)
	}
	if !res.Truncated {
		t.Fatal("expected Truncated=true when source exceeds MaxRows")
	}

	// Unsafe identifiers fail closed.
	if stmts := BuildDataSyncSQL("sqlite", "users; DROP TABLE x", []string{"id"}, []string{"id"}, []map[string]any{{"id": 1}}, nil, nil); len(stmts) != 0 {
		t.Fatalf("expected nil/empty statements for unsafe table name, got %v", stmts)
	}

	// Dialect quoting check across mariadb and mssql.
	mariaStmts := BuildDataSyncSQL("mariadb", "users", []string{"id"}, []string{"id", "name"}, []map[string]any{{"id": 1, "name": "O'Brien"}}, nil, nil)
	if len(mariaStmts) != 1 || !strings.Contains(mariaStmts[0], "`users`") || !strings.Contains(mariaStmts[0], "'O''Brien'") {
		t.Fatalf("unexpected mariadb sync SQL: %v", mariaStmts)
	}
	mssqlStmts := BuildDataSyncSQL("mssql", "dbo.users", []string{"id"}, []string{"id", "name"}, nil, []map[string]any{{"id": 9}}, nil)
	if len(mssqlStmts) != 1 || !strings.Contains(mssqlStmts[0], "[dbo].[users]") || !strings.Contains(mssqlStmts[0], "[id] = 9") {
		t.Fatalf("unexpected mssql sync SQL: %v", mssqlStmts)
	}
}
