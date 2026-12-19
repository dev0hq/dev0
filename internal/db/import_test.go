package db

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dev0hq/dev0/internal/store"
)

func TestSplitSQLStatements(t *testing.T) {
	dump := `
-- header comment
/* multi
line comment */
CREATE TABLE items (id INTEGER PRIMARY KEY, note TEXT);
INSERT INTO items VALUES (1, 'hello; world');
INSERT INTO items VALUES (2, 'it''s ok; really');
# hash comment
INSERT INTO items VALUES (3, "double; quoted");
`
	stmts := SplitSQLStatements(dump)
	if len(stmts) != 4 {
		t.Fatalf("expected 4 statements, got %d: %#v", len(stmts), stmts)
	}
}

func TestSplitSQLStatementsDelimiterAndCRLF(t *testing.T) {
	dump := "  delimiter //\r\nCREATE PROCEDURE p() BEGIN SELECT 1; END //\r\nDELIMITER ;\r\nSELECT 'a;b';\r\n"
	stmts := SplitSQLStatements(dump)
	if len(stmts) != 2 {
		t.Fatalf("expected 2 statements, got %d: %#v", len(stmts), stmts)
	}
	if stmts[0] != "CREATE PROCEDURE p() BEGIN SELECT 1; END" {
		t.Fatalf("unexpected procedure stmt: %q", stmts[0])
	}
	if stmts[1] != "SELECT 'a;b'" {
		t.Fatalf("unexpected select stmt: %q", stmts[1])
	}
}

func TestImportSQLFileSQLite(t *testing.T) {
	tmp := t.TempDir()
	dbFile := filepath.Join(tmp, "test.sqlite")
	sqlFile := filepath.Join(tmp, "seed.sql")
	content := `
CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT);
INSERT INTO users VALUES (1, 'Alice; A');
INSERT INTO users VALUES (2, 'Bob');
`
	if err := os.WriteFile(sqlFile, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	conn := store.DBConnection{ID: "c1", Label: "Local", Engine: "sqlite", FilePath: dbFile}
	mgr := NewManager(nil)
	res, err := mgr.ImportSQLFile(conn, "", sqlFile)
	if err != nil {
		t.Fatalf("ImportSQLFile failed: %v", err)
	}
	if res.Statements != 3 {
		t.Fatalf("expected 3 statements, got %d", res.Statements)
	}
	qRes, err := mgr.RunQuery("q1", conn, "", "SELECT name FROM users ORDER BY id", true, 10, 0)
	if err != nil || qRes.RowCount != 2 {
		t.Fatalf("expected 2 rows, got %+v (%v)", qRes, err)
	}
	roConn := conn
	roConn.ReadOnly = true
	if err := mgr.CreateDatabase(roConn, "", "newdb"); err == nil {
		t.Fatal("expected CreateDatabase rejected on read-only connection")
	}
	if _, err := mgr.ImportSQLFile(conn, "", tmp); err == nil {
		t.Fatal("expected directory rejected in ImportSQLFile")
	}
}
