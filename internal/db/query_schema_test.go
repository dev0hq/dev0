package db

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/store"
)

func TestNormalizeQueryTimeout(t *testing.T) {
	cases := []struct {
		in   int
		want time.Duration
	}{
		{0, 30 * time.Second},
		{-10, 30 * time.Second},
		{1, 1 * time.Second},
		{45, 45 * time.Second},
		{300, 300 * time.Second},
		{999, 300 * time.Second},
	}
	for _, tc := range cases {
		if got := NormalizeQueryTimeout(tc.in); got != tc.want {
			t.Fatalf("NormalizeQueryTimeout(%d) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestReturnsResultRows(t *testing.T) {
	wantTrue := []string{
		"SELECT 1",
		"WITH x AS (SELECT 1) SELECT * FROM x",
		"VALUES (1, 'a'), (2, 'b')",
		"TABLE users",
		"DESCRIBE users",
		"DESC users",
		"INSERT INTO users (name) VALUES ('alice') RETURNING id, name",
		"UPDATE users SET name = 'bob' WHERE id = 1 RETURNING *",
		"DELETE FROM users WHERE id = 1 RETURNING id",
		"-- comment\nINSERT INTO t (x) VALUES (1) RETURNING x;",
	}
	for _, q := range wantTrue {
		if !returnsResultRows(q) {
			t.Fatalf("expected returnsResultRows(%q) = true", q)
		}
	}

	wantFalse := []string{
		"INSERT INTO logs (msg) VALUES ('RETURNING home')",
		"UPDATE users SET note = 'RETURNING' WHERE id = 1",
		"DELETE FROM users WHERE id = 1",
		"CREATE TABLE foo (id INT)",
	}
	for _, q := range wantFalse {
		if returnsResultRows(q) {
			t.Fatalf("expected returnsResultRows(%q) = false", q)
		}
	}
}

func TestRunQueryWithTimeoutValuesAndReturning(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "query_routing.sqlite")
	conn := store.DBConnection{
		ID:       "sqlite-test",
		Label:    "SQLite Test",
		Engine:   "sqlite",
		FilePath: dbPath,
		Env:      "local",
	}
	mgr := NewManager(nil)
	defer mgr.ClosePools()

	if _, err := mgr.RunQueryWithTimeout("q1", conn, "", `CREATE TABLE items (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL)`, false, 50, 0, 10); err != nil {
		t.Fatalf("create table: %v", err)
	}

	valRes, err := mgr.RunQueryWithTimeout("q2", conn, "", `VALUES (1, 'alpha'), (2, 'beta')`, true, 50, 0, 15)
	if err != nil {
		t.Fatalf("VALUES query: %v", err)
	}
	if valRes.RowCount != 2 || len(valRes.Columns) != 2 {
		t.Fatalf("unexpected VALUES result: %+v", valRes)
	}

	retRes, err := mgr.RunQueryWithTimeout("q3", conn, "", `INSERT INTO items (name) VALUES ('widget') RETURNING id, name`, true, 50, 0, 15)
	if err != nil {
		t.Fatalf("INSERT RETURNING: %v", err)
	}
	if retRes.RowCount != 1 || len(retRes.Columns) != 2 || retRes.Columns[0] != "id" || retRes.Columns[1] != "name" {
		t.Fatalf("unexpected RETURNING result: %+v", retRes)
	}
	if retRes.Rows[0][1] != "widget" {
		t.Fatalf("unexpected RETURNING row value: %+v", retRes.Rows[0])
	}
}

func TestPGSchemaQualificationHelpers(t *testing.T) {
	s, tbl := splitPGTable("analytics.events")
	if s != "analytics" || tbl != "events" {
		t.Fatalf("splitPGTable(analytics.events) = (%q, %q)", s, tbl)
	}
	s, tbl = splitPGTable("users")
	if s != "public" || tbl != "users" {
		t.Fatalf("splitPGTable(users) = (%q, %q)", s, tbl)
	}
	if got := formatPGQualifiedTable("public", "users"); got != "users" {
		t.Fatalf("formatPGQualifiedTable(public, users) = %q", got)
	}
	if got := formatPGQualifiedTable("billing", "invoices"); got != "billing.invoices" {
		t.Fatalf("formatPGQualifiedTable(billing, invoices) = %q", got)
	}

	q, err := quoteTableIdent("postgres", "billing.invoices")
	if err != nil || q != `"billing"."invoices"` {
		t.Fatalf("quoteTableIdent(postgres, billing.invoices) = (%q, %v)", q, err)
	}
	if _, err := quoteTableIdent("postgres", "billing.inv;DROP TABLE x"); err == nil {
		t.Fatal("expected unsafe qualified table name to fail")
	}
	if _, err := quoteTableIdent("sqlite", "billing.invoices"); err == nil {
		t.Fatal("expected dotted table name to fail on sqlite")
	}
}

func TestPreviewBatchEditsSQL(t *testing.T) {
	sqlPreview, err := PreviewBatchEditsSQL("postgres", "billing.items", []RowEdit{
		{
			Op:        "update",
			Key:       map[string]any{"org_id": 7, "item_id": 42},
			TargetCol: "label",
			NewVal:    "O'Reilly",
		},
		{
			Op:  "delete",
			Key: map[string]any{"org_id": 7, "item_id": 99},
		},
	})
	if err != nil {
		t.Fatalf("PreviewBatchEditsSQL: %v", err)
	}
	for _, want := range []string{
		`BEGIN;`,
		`UPDATE "billing"."items" SET "label" = 'O''Reilly' WHERE "item_id" = 42 AND "org_id" = 7;`,
		`DELETE FROM "billing"."items" WHERE "item_id" = 99 AND "org_id" = 7;`,
		`COMMIT;`,
	} {
		if !strings.Contains(sqlPreview, want) {
			t.Fatalf("preview missing %q:\n%s", want, sqlPreview)
		}
	}
}
