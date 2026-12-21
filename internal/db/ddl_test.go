package db

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/store"
)

func TestGetTableDDLSQLite(t *testing.T) {
	dbFile := filepath.Join(t.TempDir(), "ddl.sqlite")
	conn := store.DBConnection{ID: "ddl1", Label: "Local", Engine: "sqlite", FilePath: dbFile}
	m := NewManager(nil)
	defer m.ClosePools()

	_, err := m.ImportSQLText(conn, "", "init.sql", `
		CREATE TABLE accounts (
			id INTEGER PRIMARY KEY,
			email TEXT NOT NULL UNIQUE,
			org_id INTEGER NOT NULL,
			created_at TEXT DEFAULT CURRENT_TIMESTAMP
		);
		CREATE INDEX idx_accounts_org ON accounts(org_id, email);
		CREATE UNIQUE INDEX idx_accounts_email_lower ON accounts(lower(email));
	`)
	if err != nil {
		t.Fatalf("seed sqlite: %v", err)
	}

	got, err := GetTableDDL(context.Background(), conn, "", "accounts")
	if err != nil {
		t.Fatalf("GetTableDDL: %v", err)
	}
	if got.Engine != "sqlite" || got.Table != "accounts" {
		t.Fatalf("unexpected header: %+v", got)
	}
	if !strings.Contains(got.CreateSQL, "CREATE TABLE accounts") {
		t.Fatalf("missing CREATE TABLE DDL: %q", got.CreateSQL)
	}
	if len(got.Indexes) < 2 {
		t.Fatalf("expected at least 2 indexes, got %+v", got.Indexes)
	}
	var foundOrg, foundUnique bool
	for _, idx := range got.Indexes {
		if idx.Name == "idx_accounts_org" {
			foundOrg = true
			if idx.Unique || len(idx.Columns) != 2 || idx.Columns[0] != "org_id" || idx.Columns[1] != "email" {
				t.Fatalf("unexpected org index: %+v", idx)
			}
			if !strings.Contains(idx.DDL, "CREATE INDEX idx_accounts_org") {
				t.Fatalf("missing org index DDL: %+v", idx)
			}
		}
		if idx.Name == "idx_accounts_email_lower" {
			foundUnique = true
			if !idx.Unique {
				t.Fatalf("expected unique index: %+v", idx)
			}
		}
	}
	if !foundOrg || !foundUnique {
		t.Fatalf("missing expected indexes: %+v", got.Indexes)
	}

	// Unsafe identifier and missing table must fail cleanly.
	if _, err := GetTableDDL(context.Background(), conn, "", "accounts; DROP TABLE accounts"); err == nil {
		t.Fatal("expected unsafe identifier error")
	}
	if _, err := GetTableDDL(context.Background(), conn, "", "does_not_exist"); err == nil {
		t.Fatal("expected missing table error")
	}
	if _, err := GetTableDDL(context.Background(), store.DBConnection{Engine: "oracle"}, "", "accounts"); err == nil {
		t.Fatal("expected unsupported engine error")
	}
}

func TestParseIndexColumnsFromDDL(t *testing.T) {
	cols := parseIndexColumnsFromDDL(`CREATE UNIQUE INDEX public.idx_u ON public.users USING btree ("org_id", email DESC)`)
	if len(cols) != 2 || cols[0] != "org_id" || cols[1] != "email" {
		t.Fatalf("unexpected parsed columns: %+v", cols)
	}
}

func TestBindNamedParamsSafetyAndSyntax(t *testing.T) {
	sql := `SELECT id::text, ':literal' AS s, "col:name" AS c /* :comment */ FROM users WHERE email = :email AND name = :name -- :line_comment
	        AND bio = $$:dollar$$ AND tag = $t$:tagged$t$`
	bound, err := BindNamedParams(sql, map[string]string{
		"email": "o'brien@example.com",
		"name":  `a\'; DROP TABLE users; --`,
	})
	if err != nil {
		t.Fatalf("BindNamedParams: %v", err)
	}
	if !strings.Contains(bound, "id::text") {
		t.Fatalf("type cast broken: %s", bound)
	}
	if !strings.Contains(bound, "':literal'") || !strings.Contains(bound, `"col:name"`) ||
		!strings.Contains(bound, "/* :comment */") || !strings.Contains(bound, "-- :line_comment") ||
		!strings.Contains(bound, "$$:dollar$$") || !strings.Contains(bound, "$t$:tagged$t$") {
		t.Fatalf("placeholder inside literal/comment/identifier was modified: %s", bound)
	}
	if !strings.Contains(bound, "'o''brien@example.com'") {
		t.Fatalf("single quote not escaped cleanly: %s", bound)
	}
	if !strings.Contains(bound, `'a\\''; DROP TABLE users; --'`) {
		t.Fatalf("backslash+quote not escaped cleanly: %s", bound)
	}
	if err := ValidateQuery(bound, true, true); err != nil {
		t.Fatalf("bound read-only query failed ValidateQuery Safe Mode: %v (sql=%s)", err, bound)
	}

	// Trailing backslash value must also remain ValidateQuery compatible.
	boundSlash, err := BindNamedParams(`SELECT * FROM files WHERE path = :p`, map[string]string{"p": `C:\temp\`})
	if err != nil {
		t.Fatalf("BindNamedParams trailing slash: %v", err)
	}
	if err := ValidateQuery(boundSlash, true, true); err != nil {
		t.Fatalf("trailing backslash failed ValidateQuery: %v (sql=%s)", err, boundSlash)
	}

	// Assignment operator := must pass through unchanged.
	boundAssign, err := BindNamedParams(`SELECT @x := :val`, map[string]string{"val": "42"})
	if err != nil || boundAssign != `SELECT @x := '42'` {
		t.Fatalf("assignment operator failed: bound=%q err=%v", boundAssign, err)
	}

	// Rejection cases: missing param, malformed param name, numeric param, NUL byte, unclosed string.
	if _, err := BindNamedParams(`SELECT * FROM t WHERE id = :missing`, map[string]string{}); err == nil {
		t.Fatal("expected missing param error")
	}
	if _, err := BindNamedParams(`SELECT 1`, map[string]string{"bad-name": "1"}); err == nil {
		t.Fatal("expected malformed parameter map key error")
	}
	if _, err := BindNamedParams(`SELECT * FROM t WHERE id = :123`, map[string]string{}); err == nil {
		t.Fatal("expected malformed numeric placeholder error")
	}
	if _, err := BindNamedParams(`SELECT * FROM t WHERE name = :n`, map[string]string{"n": "a\x00b"}); err == nil {
		t.Fatal("expected NUL byte rejection")
	}
	if _, err := BindNamedParams(`SELECT 'unterminated :x`, map[string]string{"x": "1"}); err == nil {
		t.Fatal("expected unterminated literal rejection")
	}
}
