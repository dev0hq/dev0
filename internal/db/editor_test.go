package db

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/store"
)

func TestERDiagramAndRowCRUD(t *testing.T) {
	dbFile := filepath.Join(t.TempDir(), "crud.sqlite")
	conn := store.DBConnection{ID: "c1", Label: "Local", Engine: "sqlite", FilePath: dbFile}
	m := NewManager(nil)
	defer m.ClosePools()
	_, err := m.ImportSQLText(conn, "", "init.sql", `
		CREATE TABLE orgs (id INTEGER PRIMARY KEY, name TEXT);
		CREATE TABLE users (id INTEGER PRIMARY KEY, org_id INTEGER REFERENCES orgs(id), email TEXT);
		INSERT INTO orgs VALUES (1, 'Acme');
		INSERT INTO users VALUES (10, 1, 'a@acme.test');
	`)
	if err != nil {
		t.Fatal(err)
	}
	er, err := m.BuildERDiagram(conn, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(er.Tables) != 2 || len(er.Edges) != 1 || !strings.Contains(er.Mermaid, "orgs ||--o{ users") {
		t.Fatalf("unexpected ER diagram: %+v", er)
	}
	if err := m.InsertRow(conn, "", "users", map[string]any{"id": 11, "org_id": 1, "email": "b@acme.test"}); err != nil {
		t.Fatal(err)
	}
	if err := m.UpdateRow(conn, "", "users", "id", 11, "email", "b2@acme.test"); err != nil {
		t.Fatal(err)
	}
	q, err := m.RunQuery("q", conn, "", "SELECT email FROM users WHERE id = 11", true, 10, 0)
	if err != nil || q.RowCount != 1 || q.Rows[0][0] != "b2@acme.test" {
		t.Fatalf("update check failed: %+v (%v)", q, err)
	}
	if err := m.DeleteRow(conn, "", "users", "id", 11); err != nil {
		t.Fatal(err)
	}
	// Non-PK column and missing row (RowsAffected != 1) must be rejected.
	if err := m.UpdateRow(conn, "", "users", "email", "a@acme.test", "email", "x@acme.test"); err == nil {
		t.Fatal("expected UpdateRow on non-PK column rejected")
	}
	if err := m.DeleteRow(conn, "", "users", "email", "a@acme.test"); err == nil {
		t.Fatal("expected DeleteRow on non-PK column rejected")
	}
	if err := m.DeleteRow(conn, "", "users", "id", 9999); err == nil {
		t.Fatal("expected DeleteRow affecting 0 rows rejected")
	}
	if sanitizeMermaidIdent("users\nclick x \"javascript:alert(1)\"") == "users\nclick x \"javascript:alert(1)\"" {
		t.Fatal("expected mermaid identifier sanitized")
	}
}

func TestBuildERDiagramMultipleForeignKeysSingleQuery(t *testing.T) {
	dbFile := filepath.Join(t.TempDir(), "multi_fk.sqlite")
	conn := store.DBConnection{ID: "fk1", Label: "Local", Engine: "sqlite", FilePath: dbFile}
	m := NewManager(nil)
	defer m.ClosePools()
	_, err := m.ImportSQLText(conn, "", "init.sql", `
		CREATE TABLE orgs (id INTEGER PRIMARY KEY);
		CREATE TABLE users (id INTEGER PRIMARY KEY, org_id INTEGER REFERENCES orgs(id));
		CREATE TABLE items (
			id INTEGER PRIMARY KEY,
			org_id INTEGER REFERENCES orgs(id),
			owner_id INTEGER REFERENCES users(id)
		);
	`)
	if err != nil {
		t.Fatal(err)
	}
	er, err := m.BuildERDiagram(conn, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(er.Tables) != 3 || len(er.Edges) != 3 {
		t.Fatalf("expected 3 tables and 3 FK edges, got tables=%d edges=%+v", len(er.Tables), er.Edges)
	}
	if er.Edges[0].FromTable != "items" || er.Edges[1].FromTable != "items" || er.Edges[2].FromTable != "users" {
		t.Fatalf("expected deterministic FK ordering, got %+v", er.Edges)
	}
}
