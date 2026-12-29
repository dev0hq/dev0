package db

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/store"
)

func TestWithDatabaseAndPoolIsolation(t *testing.T) {
	base := store.DBConnection{
		ID:           "conn-1",
		Engine:       "mysql",
		DatabaseName: "app",
	}
	overridden := WithDatabase(base, " analytics ")
	if overridden.DatabaseName != "analytics" || base.DatabaseName != "app" {
		t.Fatalf("expected immutable copy with DatabaseName=analytics, got %q (base=%q)", overridden.DatabaseName, base.DatabaseName)
	}
	if same := WithDatabase(base, "  "); same.DatabaseName != "app" {
		t.Fatalf("expected empty override to preserve DatabaseName, got %q", same.DatabaseName)
	}
	sq := store.DBConnection{ID: "sq-1", Engine: "sqlite", FilePath: "a.db", DatabaseName: ""}
	if got := WithDatabase(sq, "other"); got.DatabaseName != "" {
		t.Fatalf("expected sqlite WithDatabase to be a no-op, got %q", got.DatabaseName)
	}

	// Verify dbPoolKey isolates per (mgr, connID, database) and EvictPool clears all DBs for connID.
	dir := t.TempDir()
	mgr := NewManager(nil)
	defer mgr.ClosePools()

	c1 := store.DBConnection{ID: "multi-1", Engine: "sqlite", FilePath: filepath.Join(dir, "a.sqlite"), DatabaseName: "db1"}
	c2 := store.DBConnection{ID: "multi-1", Engine: "sqlite", FilePath: filepath.Join(dir, "a.sqlite"), DatabaseName: "db2"}
	_, rel1, err := mgr.acquire(c1, "")
	if err != nil {
		t.Fatalf("acquire c1: %v", err)
	}
	rel1()
	_, rel2, err := mgr.acquire(c2, "")
	if err != nil {
		t.Fatalf("acquire c2: %v", err)
	}
	rel2()

	dbPoolMu.Lock()
	countBefore := 0
	for k := range dbPools {
		if k.mgr == mgr && k.connID == "multi-1" {
			countBefore++
		}
	}
	dbPoolMu.Unlock()
	if countBefore != 2 {
		t.Fatalf("expected 2 pooled entries for (multi-1, db1/db2), got %d", countBefore)
	}

	EvictPool("multi-1")
	dbPoolMu.Lock()
	countAfter := 0
	for k := range dbPools {
		if k.mgr == mgr && k.connID == "multi-1" {
			countAfter++
		}
	}
	dbPoolMu.Unlock()
	if countAfter != 0 {
		t.Fatalf("expected EvictPool to clear all DB entries, got %d remaining", countAfter)
	}
}

func TestListDatabasesSQLite(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "dbs.sqlite")
	conn := store.DBConnection{ID: "sq-dbs", Label: "Local", Engine: "sqlite", FilePath: dbPath}
	mgr := NewManager(nil)
	defer mgr.ClosePools()

	if _, err := mgr.RunQuery("setup", conn, "", `CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT); CREATE TABLE posts (id INTEGER PRIMARY KEY);`, false, 50, 0); err != nil {
		t.Fatalf("setup: %v", err)
	}

	dbs, err := mgr.ListDatabases(context.Background(), conn, "")
	if err != nil {
		t.Fatalf("ListDatabases: %v", err)
	}
	if len(dbs) == 0 {
		t.Fatal("expected at least main database")
	}
	var found bool
	for _, d := range dbs {
		if d.Name == "main" {
			found = true
			if d.TableCount != 2 {
				t.Fatalf("expected 2 tables in main, got %d", d.TableCount)
			}
			if d.SizeBytes <= 0 {
				t.Fatalf("expected positive file size for main, got %d", d.SizeBytes)
			}
			wantPath, err := filepath.EvalSymlinks(dbPath)
			if err != nil {
				wantPath = filepath.Clean(dbPath)
			}
			gotPath, err := filepath.EvalSymlinks(d.Path)
			if err != nil {
				gotPath = filepath.Clean(d.Path)
			}
			if gotPath != wantPath {
				t.Fatalf("expected path %q, got %q", wantPath, gotPath)
			}
			if d.IsSystem {
				t.Fatal("expected main IsSystem=false")
			}
		}
	}
	if !found {
		t.Fatalf("did not find main db in %+v", dbs)
	}
}

func TestCreateAndDropDatabaseValidation(t *testing.T) {
	mgr := NewManager(nil)

	// ReadOnly rejected.
	ro := store.DBConnection{Label: "RO", Engine: "mysql", ReadOnly: true}
	if err := mgr.CreateDatabaseWithOptions(context.Background(), ro, "", "app_db", "utf8mb4", "utf8mb4_unicode_ci"); err == nil {
		t.Fatal("expected ReadOnly error on CreateDatabaseWithOptions")
	}
	if err := mgr.DropDatabase(context.Background(), ro, "", "app_db"); err == nil {
		t.Fatal("expected ReadOnly error on DropDatabase")
	}

	// SQLite rejected with clear error.
	sq := store.DBConnection{Label: "SQ", Engine: "sqlite", FilePath: "x.db"}
	if err := mgr.CreateDatabaseWithOptions(context.Background(), sq, "", "app_db", "", ""); err == nil || !strings.Contains(err.Error(), "SQLite") {
		t.Fatalf("expected clear SQLite error, got %v", err)
	}
	if err := mgr.DropDatabase(context.Background(), sq, "", "app_db"); err == nil || !strings.Contains(err.Error(), "SQLite") {
		t.Fatalf("expected clear SQLite error, got %v", err)
	}

	// System DBs blocked on DropDatabase (MySQL, Postgres, and MSSQL).
	for _, sysDB := range []string{"mysql", "information_schema", "performance_schema", "sys", "postgres", "template0", "template1", "master", "tempdb", "model", "msdb", "MYSQL", "MASTER"} {
		pg := store.DBConnection{Label: "PG", Engine: "postgres"}
		err := mgr.DropDatabase(context.Background(), pg, "", sysDB)
		if err == nil || !strings.Contains(strings.ToLower(err.Error()), "system database") {
			t.Fatalf("expected system database block for %q, got %v", sysDB, err)
		}
	}

	// SQL builder validation and quoting.
	mySQL, err := buildCreateDatabaseSQL("mysql", "analytics_db", "utf8mb4", "utf8mb4_unicode_ci")
	if err != nil || mySQL != "CREATE DATABASE `analytics_db` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;" {
		t.Fatalf("unexpected mysql SQL: %q (%v)", mySQL, err)
	}
	pgSQL, err := buildCreateDatabaseSQL("postgres", "analytics_db", "UTF8", "en_US.UTF-8")
	if err != nil || pgSQL != `CREATE DATABASE "analytics_db" ENCODING 'UTF8' LC_COLLATE 'en_US.UTF-8';` {
		t.Fatalf("unexpected postgres SQL: %q (%v)", pgSQL, err)
	}
	msSQL, err := buildCreateDatabaseSQL("mssql", "analytics_db", "", "Latin1_General_CI_AS")
	if err != nil || msSQL != "CREATE DATABASE [analytics_db] COLLATE Latin1_General_CI_AS;" {
		t.Fatalf("unexpected mssql SQL: %q (%v)", msSQL, err)
	}
	msSQLPlain, err := buildCreateDatabaseSQL("mssql", "analytics_db", "", "")
	if err != nil || msSQLPlain != "CREATE DATABASE [analytics_db];" {
		t.Fatalf("unexpected plain mssql SQL: %q (%v)", msSQLPlain, err)
	}
	if _, err := buildCreateDatabaseSQL("mssql", "analytics_db", "utf8mb4", ""); err == nil {
		t.Fatal("expected error when MSSQL CREATE DATABASE specifies charset")
	}
	if _, err := buildCreateDatabaseSQL("mysql", "bad; DROP TABLE x", "", ""); err == nil {
		t.Fatal("expected unsafe database name error")
	}
	if _, err := buildCreateDatabaseSQL("mysql", "good", "utf8mb4; DROP", ""); err == nil {
		t.Fatal("expected unsafe charset error")
	}
	if _, err := buildCreateDatabaseSQL("postgres", "good", "UTF8", "en' OR 1=1"); err == nil {
		t.Fatal("expected unsafe collation error")
	}
}
