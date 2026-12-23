package db

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/store"
)

func TestGetTableFullSchemaSQLite(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "schema_designer.sqlite")
	conn := store.DBConnection{ID: "sq-design", Label: "Local", Engine: "sqlite", FilePath: dbPath}
	mgr := NewManager(nil)
	defer mgr.ClosePools()

	setup := []string{
		`CREATE TABLE parents (id INTEGER PRIMARY KEY AUTOINCREMENT, code TEXT NOT NULL UNIQUE)`,
		`CREATE TABLE children (id INTEGER PRIMARY KEY AUTOINCREMENT, parent_id INTEGER NOT NULL, label TEXT DEFAULT 'x', FOREIGN KEY (parent_id) REFERENCES parents(id))`,
		`CREATE INDEX idx_children_parent ON children(parent_id)`,
		`CREATE TRIGGER trg_children_ins AFTER INSERT ON children BEGIN SELECT 1; END`,
	}
	for _, s := range setup {
		if _, err := mgr.RunQuery("setup", conn, "", s, false, 50, 0); err != nil {
			t.Fatalf("setup %q: %v", s, err)
		}
	}

	parentSchema, err := mgr.GetTableFullSchema(context.Background(), conn, "", "", "parents")
	if err != nil {
		t.Fatalf("GetTableFullSchema parents: %v", err)
	}
	if len(parentSchema.Columns) != 2 {
		t.Fatalf("expected 2 columns, got %+v", parentSchema.Columns)
	}
	if !parentSchema.Columns[0].PrimaryKey || !parentSchema.Columns[0].AutoIncrement {
		t.Fatalf("expected id PK+AutoIncrement, got %+v", parentSchema.Columns[0])
	}
	if !parentSchema.Columns[1].Unique {
		t.Fatalf("expected code Unique=true, got %+v", parentSchema.Columns[1])
	}

	childSchema, err := mgr.GetTableFullSchema(context.Background(), conn, "", "", "children")
	if err != nil {
		t.Fatalf("GetTableFullSchema children: %v", err)
	}
	if len(childSchema.ForeignKeys) != 1 || childSchema.ForeignKeys[0].ToTable != "parents" {
		t.Fatalf("expected FK to parents, got %+v", childSchema.ForeignKeys)
	}
	if len(childSchema.Triggers) != 1 || childSchema.Triggers[0].Name != "trg_children_ins" {
		t.Fatalf("expected trigger trg_children_ins, got %+v", childSchema.Triggers)
	}
	if len(childSchema.Indexes) == 0 {
		t.Fatalf("expected index on children, got %+v", childSchema.Indexes)
	}
}

func TestBuildTableAlterBatchSQL(t *testing.T) {
	notNull := false
	nullable := true

	pgOps := []TableAlterOp{
		{Kind: "add_column", Column: ColumnSpec{Name: "bio", Type: "TEXT", Nullable: true}},
		{Kind: "set_table_comment", TableComment: "User's profile table"},
		{Kind: "drop_fk", ConstraintName: "fk_users_org"},
		{Kind: "alter_column_default", ColumnName: "status", DefaultValue: "'active'"},
		{Kind: "alter_column_default", ColumnName: "legacy", DefaultValue: ""},
		{Kind: "alter_column_nullability", ColumnName: "email", Nullable: &notNull},
		{Kind: "alter_column_nullability", ColumnName: "bio", Nullable: &nullable},
		{Kind: "rename_table", NewTableName: "accounts"},
		{Kind: "drop_column", ColumnName: "legacy"},
	}
	pgStmts, err := BuildTableAlterBatchSQL("postgres", "public.users", pgOps)
	if err != nil {
		t.Fatalf("postgres batch: %v", err)
	}
	wantPG := []string{
		`ALTER TABLE "public"."users" ADD COLUMN "bio" TEXT;`,
		`COMMENT ON TABLE "public"."users" IS 'User''s profile table';`,
		`ALTER TABLE "public"."users" DROP CONSTRAINT "fk_users_org";`,
		`ALTER TABLE "public"."users" ALTER COLUMN "status" SET DEFAULT 'active';`,
		`ALTER TABLE "public"."users" ALTER COLUMN "legacy" DROP DEFAULT;`,
		`ALTER TABLE "public"."users" ALTER COLUMN "email" SET NOT NULL;`,
		`ALTER TABLE "public"."users" ALTER COLUMN "bio" DROP NOT NULL;`,
		`ALTER TABLE "public"."users" RENAME TO "accounts";`,
		`ALTER TABLE "public"."accounts" DROP COLUMN "legacy";`,
	}
	if len(pgStmts) != len(wantPG) {
		t.Fatalf("got %d statements, want %d: %#v", len(pgStmts), len(wantPG), pgStmts)
	}
	for i := range wantPG {
		if pgStmts[i] != wantPG[i] {
			t.Fatalf("pg[%d] got %q, want %q", i, pgStmts[i], wantPG[i])
		}
	}

	myOps := []TableAlterOp{
		{Kind: "set_table_comment", TableComment: "App users"},
		{Kind: "drop_fk", ConstraintName: "fk_org"},
		{Kind: "alter_column_nullability", ColumnName: "email", NewType: "VARCHAR(255)", Nullable: &notNull},
		{Kind: "rename_table", NewTableName: "members"},
	}
	myStmts, err := BuildTableAlterBatchSQL("mysql", "users", myOps)
	if err != nil {
		t.Fatalf("mysql batch: %v", err)
	}
	if myStmts[0] != "ALTER TABLE `users` COMMENT = 'App users';" ||
		myStmts[1] != "ALTER TABLE `users` DROP FOREIGN KEY `fk_org`;" ||
		myStmts[2] != "ALTER TABLE `users` MODIFY COLUMN `email` VARCHAR(255) NOT NULL;" ||
		myStmts[3] != "RENAME TABLE `users` TO `members`;" {
		t.Fatalf("unexpected mysql statements: %#v", myStmts)
	}

	// MySQL alter_column_nullability without type must error.
	if _, err := BuildTableAlterBatchSQL("mysql", "users", []TableAlterOp{
		{Kind: "alter_column_nullability", ColumnName: "email", Nullable: &notNull},
	}); err == nil {
		t.Fatal("expected error when MySQL alter_column_nullability omits type")
	}

	// Reject SQL injection in table rename or comment NUL byte.
	if _, err := BuildTableAlterBatchSQL("sqlite", "users", []TableAlterOp{
		{Kind: "rename_table", NewTableName: "users; DROP TABLE x"},
	}); err == nil {
		t.Fatal("expected error for unsafe rename_table")
	}
	if _, err := BuildTableAlterBatchSQL("postgres", "users", []TableAlterOp{
		{Kind: "set_table_comment", TableComment: "bad\x00comment"},
	}); err == nil {
		t.Fatal("expected error for NUL byte in comment")
	}
}

func TestApplyTableDDLAndMaintainTablesSQLite(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "apply_maintain.sqlite")
	conn := store.DBConnection{ID: "sq-apply", Label: "Local", Engine: "sqlite", FilePath: dbPath}
	roConn := conn
	roConn.ReadOnly = true
	mgr := NewManager(nil)
	defer mgr.ClosePools()

	// ReadOnly blocks ApplyTableDDL.
	if err := mgr.ApplyTableDDL(context.Background(), roConn, "", "", []string{`CREATE TABLE t (id INT)`}); err == nil {
		t.Fatal("expected ReadOnly error on ApplyTableDDL")
	}
	// Empty statements rejected.
	if err := mgr.ApplyTableDDL(context.Background(), conn, "", "", nil); err == nil {
		t.Fatal("expected error for empty statements slice")
	}
	if err := mgr.ApplyTableDDL(context.Background(), conn, "", "", []string{`CREATE TABLE t (id INT)`, "   "}); err == nil {
		t.Fatal("expected error for blank statement")
	}

	// Transaction rollback on SQLite when second statement fails.
	err := mgr.ApplyTableDDL(context.Background(), conn, "", "", []string{
		`CREATE TABLE rolled_back (id INTEGER PRIMARY KEY)`,
		`INVALID SQL SYNTAX`,
	})
	if err == nil {
		t.Fatal("expected error on invalid DDL")
	}
	tables, _ := mgr.ListTables(conn, "")
	for _, tbl := range tables {
		if tbl == "rolled_back" {
			t.Fatal("expected rolled_back table not to exist after tx rollback")
		}
	}

	// Valid batch commits cleanly.
	if err := mgr.ApplyTableDDL(context.Background(), conn, "", "", []string{
		`CREATE TABLE logs (id INTEGER PRIMARY KEY, msg TEXT)`,
		`INSERT INTO logs (msg) VALUES ('hello')`,
	}); err != nil {
		t.Fatalf("ApplyTableDDL commit: %v", err)
	}

	// ReadOnly blocks truncate, drop, optimize.
	for _, op := range []string{"truncate", "drop", "optimize"} {
		if _, err := mgr.MaintainTables(context.Background(), roConn, "", "", []string{"logs"}, op); err == nil {
			t.Fatalf("expected ReadOnly error for %s", op)
		}
	}
	// Invalid op and unsafe table rejected.
	if _, err := mgr.MaintainTables(context.Background(), conn, "", "", []string{"logs"}, "shred"); err == nil {
		t.Fatal("expected error for unsupported maintenance op")
	}
	if _, err := mgr.MaintainTables(context.Background(), conn, "", "", []string{"logs; DROP TABLE logs"}, "analyze"); err == nil {
		t.Fatal("expected error for unsafe table ident")
	}

	// Analyze, check, truncate, drop succeed on SQLite.
	executed, err := mgr.MaintainTables(context.Background(), conn, "", "", []string{"logs"}, "analyze")
	if err != nil || len(executed) != 1 || executed[0] != `ANALYZE "logs";` {
		t.Fatalf("analyze: %#v (%v)", executed, err)
	}
	executed, err = mgr.MaintainTables(context.Background(), conn, "", "", []string{"logs"}, "check")
	if err != nil || len(executed) != 1 || !strings.Contains(executed[0], "integrity_check") {
		t.Fatalf("check: %#v (%v)", executed, err)
	}
	executed, err = mgr.MaintainTables(context.Background(), conn, "", "", []string{"logs"}, "truncate")
	if err != nil || len(executed) != 1 || executed[0] != `DELETE FROM "logs";` {
		t.Fatalf("truncate: %#v (%v)", executed, err)
	}
	executed, err = mgr.MaintainTables(context.Background(), conn, "", "", []string{"logs"}, "drop")
	if err != nil || len(executed) != 1 || executed[0] != `DROP TABLE "logs";` {
		t.Fatalf("drop: %#v (%v)", executed, err)
	}
}
