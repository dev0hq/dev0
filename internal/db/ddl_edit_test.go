package db

import (
	"strings"
	"testing"
)

func TestBuildCreateTableSQLDialects(t *testing.T) {
	cols := []ColumnSpec{
		{Name: "id", Type: "BIGINT", PrimaryKey: true},
		{Name: "email", Type: "VARCHAR(255)", Nullable: false, Unique: true},
		{Name: "price", Type: "DECIMAL(10, 2)", Nullable: false, Default: "0.00"},
		{Name: "status", Type: "VARCHAR(32)", Nullable: false, Default: "'active'"},
		{Name: "created_at", Type: "TIMESTAMP", Nullable: false, Default: "CURRENT_TIMESTAMP"},
	}

	mysqlSQL, err := BuildCreateTableSQL("mysql", "users", cols)
	if err != nil {
		t.Fatalf("mysql: %v", err)
	}
	if !strings.Contains(mysqlSQL, "CREATE TABLE `users` (") {
		t.Fatalf("expected backtick table quoting, got:\n%s", mysqlSQL)
	}
	if !strings.Contains(mysqlSQL, "`id` BIGINT NOT NULL PRIMARY KEY") {
		t.Fatalf("expected inline PK, got:\n%s", mysqlSQL)
	}
	if !strings.Contains(mysqlSQL, "`email` VARCHAR(255) NOT NULL UNIQUE") {
		t.Fatalf("expected UNIQUE column, got:\n%s", mysqlSQL)
	}
	if !strings.Contains(mysqlSQL, "DEFAULT 'active'") {
		t.Fatalf("expected string default, got:\n%s", mysqlSQL)
	}

	for _, eng := range []string{"postgres", "sqlite"} {
		sqlText, err := BuildCreateTableSQL(eng, "users", cols)
		if err != nil {
			t.Fatalf("%s: %v", eng, err)
		}
		if !strings.Contains(sqlText, `CREATE TABLE "users" (`) {
			t.Fatalf("%s: expected double-quote table quoting, got:\n%s", eng, sqlText)
		}
	}

	// Composite primary key.
	compSQL, err := BuildCreateTableSQL("postgres", "user_roles", []ColumnSpec{
		{Name: "user_id", Type: "BIGINT", PrimaryKey: true},
		{Name: "role_id", Type: "BIGINT", PrimaryKey: true},
	})
	if err != nil {
		t.Fatalf("composite PK: %v", err)
	}
	if !strings.Contains(compSQL, `PRIMARY KEY ("user_id", "role_id")`) {
		t.Fatalf("expected composite PRIMARY KEY clause, got:\n%s", compSQL)
	}
}

func TestBuildCreateTableSQLRejectsUnsafeInputs(t *testing.T) {
	validCols := []ColumnSpec{{Name: "id", Type: "INT", PrimaryKey: true}}

	if _, err := BuildCreateTableSQL("oracle", "users", validCols); err == nil {
		t.Fatal("expected unsupported engine error")
	}
	if _, err := BuildCreateTableSQL("sqlite", "users; DROP TABLE x", validCols); err == nil {
		t.Fatal("expected unsafe table name error")
	}
	if _, err := BuildCreateTableSQL("sqlite", "users", nil); err == nil {
		t.Fatal("expected empty columns error")
	}
	if _, err := BuildCreateTableSQL("sqlite", "users", []ColumnSpec{
		{Name: "id", Type: "INT"},
		{Name: "ID", Type: "TEXT"},
	}); err == nil {
		t.Fatal("expected duplicate column error")
	}
	if _, err := BuildCreateTableSQL("mysql", "users", []ColumnSpec{
		{Name: "bad", Type: "INT; DROP TABLE users"},
	}); err == nil {
		t.Fatal("expected unsafe type error")
	}
	if _, err := BuildCreateTableSQL("postgres", "users", []ColumnSpec{
		{Name: "bad", Type: "TEXT", Default: "'x'); DROP TABLE users;--"},
	}); err == nil {
		t.Fatal("expected unsafe default error")
	}
	if _, err := BuildCreateTableSQL("mysql", "users", []ColumnSpec{
		{Name: "bad", Type: "TEXT", Default: `'it\'s'`},
	}); err == nil {
		t.Fatal("expected backslash default error")
	}
}

func TestBuildAlterTableSQL(t *testing.T) {
	addSQL, err := BuildAlterTableSQL("postgres", "users", TableAlterOp{
		Kind:   AlterOpAddColumn,
		Column: ColumnSpec{Name: "bio", Type: "TEXT", Nullable: true},
	})
	if err != nil || addSQL != `ALTER TABLE "users" ADD COLUMN "bio" TEXT;` {
		t.Fatalf("unexpected AddColumn SQL: %q (%v)", addSQL, err)
	}

	dropSQL, err := BuildAlterTableSQL("mysql", "users", TableAlterOp{
		Kind:       AlterOpDropColumn,
		ColumnName: "legacy_col",
	})
	if err != nil || dropSQL != "ALTER TABLE `users` DROP COLUMN `legacy_col`;" {
		t.Fatalf("unexpected DropColumn SQL: %q (%v)", dropSQL, err)
	}

	idxSQL, err := BuildAlterTableSQL("sqlite", "users", TableAlterOp{
		Kind:      AlterOpAddIndex,
		IndexName: "idx_users_email",
		IndexCols: []string{"email", "tenant_id"},
		Unique:    true,
	})
	if err != nil || idxSQL != `CREATE UNIQUE INDEX "idx_users_email" ON "users" ("email", "tenant_id");` {
		t.Fatalf("unexpected AddIndex SQL: %q (%v)", idxSQL, err)
	}

	dropIdxMySQL, err := BuildAlterTableSQL("mysql", "users", TableAlterOp{
		Kind:      AlterOpDropIndex,
		IndexName: "idx_users_email",
	})
	if err != nil || dropIdxMySQL != "DROP INDEX `idx_users_email` ON `users`;" {
		t.Fatalf("unexpected MySQL DropIndex SQL: %q (%v)", dropIdxMySQL, err)
	}

	dropIdxPG, err := BuildAlterTableSQL("postgres", "users", TableAlterOp{
		Kind:      AlterOpDropIndex,
		IndexName: "idx_users_email",
	})
	if err != nil || dropIdxPG != `DROP INDEX "idx_users_email";` {
		t.Fatalf("unexpected PG DropIndex SQL: %q (%v)", dropIdxPG, err)
	}

	if _, err := BuildAlterTableSQL("sqlite", "users", TableAlterOp{Kind: "Truncate"}); err == nil {
		t.Fatal("expected unsupported alter op error")
	}
	if _, err := BuildAlterTableSQL("sqlite", "users", TableAlterOp{
		Kind:      AlterOpAddIndex,
		IndexName: "idx_dup",
		IndexCols: []string{"email", "EMAIL"},
	}); err == nil {
		t.Fatal("expected duplicate index column error")
	}

	// RenameColumn
	renSQL, err := BuildAlterTableSQL("postgres", "users", TableAlterOp{
		Kind:          AlterOpRenameColumn,
		ColumnName:    "full_name",
		NewColumnName: "display_name",
	})
	if err != nil || renSQL != `ALTER TABLE "users" RENAME COLUMN "full_name" TO "display_name";` {
		t.Fatalf("unexpected RenameColumn SQL: %q (%v)", renSQL, err)
	}
	if _, err := BuildAlterTableSQL("postgres", "users", TableAlterOp{
		Kind:          AlterOpRenameColumn,
		ColumnName:    "full_name",
		NewColumnName: "bad; DROP TABLE users",
	}); err == nil {
		t.Fatal("expected unsafe newColumnName error")
	}

	// AlterColumnType
	pgTypeSQL, err := BuildAlterTableSQL("postgres", "users", TableAlterOp{
		Kind:       AlterOpAlterColumnType,
		ColumnName: "bio",
		NewType:    "VARCHAR(500)",
	})
	if err != nil || pgTypeSQL != `ALTER TABLE "users" ALTER COLUMN "bio" TYPE VARCHAR(500);` {
		t.Fatalf("unexpected PG AlterColumnType SQL: %q (%v)", pgTypeSQL, err)
	}
	myTypeSQL, err := BuildAlterTableSQL("mysql", "users", TableAlterOp{
		Kind:       AlterOpAlterColumnType,
		ColumnName: "bio",
		NewType:    "VARCHAR(500)",
	})
	if err != nil || myTypeSQL != "ALTER TABLE `users` MODIFY COLUMN `bio` VARCHAR(500);" {
		t.Fatalf("unexpected MySQL AlterColumnType SQL: %q (%v)", myTypeSQL, err)
	}
	sqliteTypeSQL, err := BuildAlterTableSQL("sqlite", "users", TableAlterOp{
		Kind:       AlterOpAlterColumnType,
		ColumnName: "bio",
		NewType:    "TEXT",
	})
	if err != nil || !strings.HasPrefix(sqliteTypeSQL, "-- SQLite does not support ALTER COLUMN TYPE") {
		t.Fatalf("unexpected SQLite AlterColumnType SQL: %q (%v)", sqliteTypeSQL, err)
	}

	// AddForeignKey
	fkPG, err := BuildAlterTableSQL("postgres", "orders", TableAlterOp{
		Kind:           AlterOpAddForeignKey,
		ColumnName:     "user_id",
		ConstraintName: "fk_orders_user",
		RefTable:       "public.users",
		RefColumn:      "id",
		OnDelete:       "CASCADE",
		OnUpdate:       "NO ACTION",
	})
	if err != nil || fkPG != `ALTER TABLE "orders" ADD CONSTRAINT "fk_orders_user" FOREIGN KEY ("user_id") REFERENCES "public"."users" ("id") ON DELETE CASCADE ON UPDATE NO ACTION;` {
		t.Fatalf("unexpected PG AddForeignKey SQL: %q (%v)", fkPG, err)
	}
	fkSQLite, err := BuildAlterTableSQL("sqlite", "orders", TableAlterOp{
		Kind:       AlterOpAddForeignKey,
		ColumnName: "user_id",
		RefTable:   "users",
		RefColumn:  "id",
		OnDelete:   "SET NULL",
	})
	if err != nil || !strings.Contains(fkSQLite, `CONSTRAINT "fk_orders_user_id" FOREIGN KEY ("user_id") REFERENCES "users" ("id") ON DELETE SET NULL`) {
		t.Fatalf("unexpected SQLite AddForeignKey SQL: %q (%v)", fkSQLite, err)
	}
	if _, err := BuildAlterTableSQL("postgres", "orders", TableAlterOp{
		Kind:       AlterOpAddForeignKey,
		ColumnName: "user_id",
		RefTable:   "users",
		RefColumn:  "id",
		OnDelete:   "CASCADE; DROP TABLE users",
	}); err == nil {
		t.Fatal("expected unsafe FK action error")
	}
}

func TestExportSchemaDiffSQL(t *testing.T) {
	diff := SchemaDiff{
		MissingInTarget: []string{"sessions\nDROP TABLE users"},
		MissingInSource: []string{"old_logs"},
		ColumnDiffs:     []string{"+ users.phone (VARCHAR(32))"},
		PatchPreview:    "ALTER TABLE `users` ADD COLUMN `phone` VARCHAR(32);",
	}
	script := ExportSchemaDiffSQL("mysql", diff)
	if !strings.Contains(script, "-- dev0 schema diff migration preview (mysql)") {
		t.Fatalf("missing header in:\n%s", script)
	}
	if !strings.Contains(script, "missingInTarget=1 missingInSource=1 columnDiffs=1") {
		t.Fatalf("missing summary in:\n%s", script)
	}
	if strings.Contains(script, "\nDROP TABLE users") {
		t.Fatalf("expected newline injection to be sanitized in:\n%s", script)
	}
	if !strings.Contains(script, "ALTER TABLE `users` ADD COLUMN `phone` VARCHAR(32);") {
		t.Fatalf("missing patch preview in:\n%s", script)
	}

	empty := ExportSchemaDiffSQL("", SchemaDiff{})
	if !strings.Contains(empty, "(generic)") || !strings.Contains(empty, "-- Schemas match.") {
		t.Fatalf("unexpected empty diff script:\n%s", empty)
	}
}

func TestValidateColumnTypeMSSQLMax(t *testing.T) {
	for _, valid := range []string{
		"NVARCHAR(MAX)",
		"nvarchar(max)",
		"VARCHAR(MAX)",
		"varchar( max )",
		"VARBINARY(MAX)",
	} {
		got, err := validateColumnType(valid)
		if err != nil {
			t.Fatalf("expected %q to be valid, got err: %v", valid, err)
		}
		if got == "" {
			t.Fatalf("expected non-empty normalized type for %q", valid)
		}
	}

	mssqlCreate, err := BuildCreateTableSQL("mssql", "dbo.docs", []ColumnSpec{
		{Name: "id", Type: "BIGINT", PrimaryKey: true},
		{Name: "body", Type: "NVARCHAR(MAX)", Nullable: true},
		{Name: "raw_text", Type: "VARCHAR(MAX)", Nullable: true},
		{Name: "payload", Type: "VARBINARY(MAX)", Nullable: true},
	})
	if err != nil {
		t.Fatalf("BuildCreateTableSQL mssql (MAX): %v", err)
	}
	for _, want := range []string{"[body] NVARCHAR(MAX)", "[raw_text] VARCHAR(MAX)", "[payload] VARBINARY(MAX)"} {
		if !strings.Contains(mssqlCreate, want) {
			t.Fatalf("expected %q in:\n%s", want, mssqlCreate)
		}
	}

	for _, invalid := range []string{
		"INT(MAX)",
		"TEXT(MAX)",
		"NVARCHAR(MAX); DROP TABLE users",
		"DECIMAL(MAX, 2)",
	} {
		if _, err := validateColumnType(invalid); err == nil {
			t.Fatalf("expected %q to be rejected", invalid)
		}
	}
}
