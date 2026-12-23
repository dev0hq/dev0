package db

import (
	"strings"
	"testing"
)

func FuzzPreviewFilterSQL(f *testing.F) {
	f.Add("sqlite", "users", "id", "DESC", "email", "LIKE", "%@example.com", 50, 0)
	f.Add("postgres", "billing.invoices", "created_at", "ASC", "status", "=", "paid", 100, 50)
	f.Add("mysql", "orders", "total", "DESC", "note", "IS NULL", "", 25, 0)
	f.Add("sqlite", "users; DROP TABLE users;--", "id", "ASC", "name", "=", "' OR '1'='1", 50, 0)
	f.Add("postgres", "users", "id; --", "ASC", "id", "=", "1", 50, 0)
	f.Add("mysql", "users", "id", "ASC; DROP TABLE x", "id", "=", "1", 50, 0)
	f.Add("postgres", "users", "id", "ASC", "email", "ILIKE", "admin' OR 1=1--", 200, 10)
	f.Add("sqlite", "users", "", "", "deleted_at", "IS NOT NULL", "ignored", 5000, -5)

	f.Fuzz(func(t *testing.T, engine, table, sortCol, sortDir, filterCol, filterOp, filterVal string, limit, offset int) {
		opts := TablePreviewOptions{
			SortCol: sortCol,
			SortDir: sortDir,
			Limit:   limit,
			Offset:  offset,
		}
		if filterCol != "" || filterOp != "" || filterVal != "" {
			opts.Filters = []TableFilter{{
				Column: filterCol,
				Op:     filterOp,
				Value:  filterVal,
			}}
		}
		stmt, args, err := BuildPreviewTableSQL(engine, table, opts)
		if err != nil {
			return
		}
		if !strings.HasPrefix(stmt, "SELECT * FROM ") {
			t.Fatalf("unexpected statement prefix: %q", stmt)
		}
		if !strings.Contains(stmt, " LIMIT ") || !strings.Contains(stmt, " OFFSET ") {
			t.Fatalf("missing pagination clauses: %q", stmt)
		}
		if strings.Contains(stmt, ";") || strings.Contains(stmt, "--") || strings.Contains(stmt, "/*") {
			t.Fatalf("unsafe SQL metacharacters in generated statement: %q", stmt)
		}
		if len(opts.Filters) == 1 {
			normOp, oerr := normalizeFilterOp(filterOp)
			if oerr != nil {
				t.Fatalf("expected error for invalid op %q, got stmt %q", filterOp, stmt)
			}
			if normOp == "IS NULL" || normOp == "IS NOT NULL" {
				if len(args) != 0 {
					t.Fatalf("expected 0 bind args for %s, got %d", normOp, len(args))
				}
			} else {
				if len(args) != 1 || args[0] != filterVal {
					t.Fatalf("expected single bind arg matching filterVal, got %v", args)
				}
			}
		}
	})
}

func FuzzValidateWhereClause(f *testing.F) {
	seeds := []string{
		"",
		"id = 1",
		"(a = 1 AND b = 'two') OR c IS NULL",
		"name = 'O''Brien'",
		"1=1; DROP TABLE users",
		"1=1 -- comment",
		"1=1 /* comment */",
		"INTO OUTFILE '/tmp/a'",
		"LOAD_FILE('/etc/passwd')",
		"INSERT INTO t VALUES (1)",
		"((unbalanced)",
		"'unclosed",
		`a = '\' OR 1=1; DROP TABLE users --'`,
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		if err := ValidateWhereClause(raw); err != nil {
			return
		}
		if len(strings.TrimSpace(raw)) > maxRawWhereLength {
			t.Fatalf("accepted overlong WHERE clause: len=%d", len(raw))
		}
		if strings.IndexByte(raw, 0) >= 0 {
			t.Fatalf("accepted NUL byte in WHERE clause: %q", raw)
		}
	})
}

func FuzzBuildTableAlterBatchSQL(f *testing.F) {
	f.Add("postgres", "users", "add_column", "bio", "TEXT", "", "", "", "")
	f.Add("mysql", "users", "set_table_comment", "", "", "", "hello world", "", "")
	f.Add("postgres", "public.users", "rename_table", "", "", "accounts", "", "", "")
	f.Add("mysql", "users", "drop_fk", "", "", "", "", "fk_org", "")
	f.Add("postgres", "users", "alter_column_default", "status", "", "", "", "", "'active'")
	f.Add("sqlite", "users; DROP TABLE x", "drop_column", "id", "", "", "", "", "")
	f.Add("mysql", "users", "alter_column_nullability", "email", "VARCHAR(255)", "", "", "", "")

	f.Fuzz(func(t *testing.T, engine, table, kind, colName, colType, newTable, comment, constraint, defaultVal string) {
		nullable := true
		ops := []TableAlterOp{{
			Kind:           kind,
			ColumnName:     colName,
			Column:         ColumnSpec{Name: colName, Type: colType, Nullable: true},
			NewType:        colType,
			NewTableName:   newTable,
			TableComment:   comment,
			ConstraintName: constraint,
			DefaultValue:   defaultVal,
			Nullable:       &nullable,
		}}
		stmts, err := BuildTableAlterBatchSQL(engine, table, ops)
		if err != nil {
			return
		}
		for _, s := range stmts {
			if strings.IndexByte(s, 0) >= 0 {
				t.Fatalf("generated DDL contains NUL byte: %q", s)
			}
		}
	})
}

func FuzzBuildDataSyncSQL(f *testing.F) {
	f.Add("sqlite", "users", "id", "name", "alice", "bob")
	f.Add("mysql", "users", "id", "email", "a@b.c", "x@y.z")
	f.Add("mariadb", "orders", "id", "status", "open", "paid")
	f.Add("postgres", "public.users", "id", "bio", "O'Brien", "it's")
	f.Add("mssql", "dbo.users", "id", "name", "a]b", "c; DROP TABLE users;--")
	f.Add("sqlite", "users; DROP TABLE x", "id", "name", "a", "b")

	f.Fuzz(func(t *testing.T, engine, table, keyCol, col, addedVal, changedVal string) {
		added := []map[string]any{{keyCol: 1, col: addedVal}}
		removed := []map[string]any{{keyCol: 2, col: "old"}}
		changed := []DataDiffRowChange{{
			Key:         map[string]any{keyCol: 3},
			Before:      map[string]any{keyCol: 3, col: addedVal},
			After:       map[string]any{keyCol: 3, col: changedVal},
			ChangedCols: []string{col},
		}}
		stmts := BuildDataSyncSQL(engine, table, []string{keyCol}, []string{keyCol, col}, added, removed, changed)
		for _, s := range stmts {
			if strings.IndexByte(s, 0) >= 0 {
				t.Fatalf("generated sync SQL contains NUL byte: %q", s)
			}
		}
	})
}

func FuzzDecryptBackupBytes(f *testing.F) {
	f.Add([]byte(""), "secret")
	f.Add([]byte("DEV0ENC1short"), "secret")
	f.Add([]byte("BADMAGIC01234567890123456789012345678901234567890123456789"), "secret")
	f.Add([]byte("DEV0ENC1"), "")

	f.Fuzz(func(t *testing.T, blob []byte, passphrase string) {
		if len(blob) > 4096 || len(passphrase) > 128 {
			return
		}
		_, _ = DecryptBackupBytes(blob, passphrase)
	})
}
