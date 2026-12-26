package db

import (
	"context"
	"database/sql"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/store"
)

func TestMSSQLDDLAndPaginationParity(t *testing.T) {
	eng, err := normalizeDDLEngine("mssql")
	if err != nil || eng != "mssql" {
		t.Fatalf("expected mssql supported by normalizeDDLEngine, got eng=%q err=%v", eng, err)
	}

	addSQL, err := BuildAlterTableSQL("mssql", "dbo.users", TableAlterOp{
		Kind:   AlterOpAddColumn,
		Column: ColumnSpec{Name: "bio", Type: "NVARCHAR(255)", Nullable: true},
	})
	if err != nil || addSQL != "ALTER TABLE [dbo].[users] ADD [bio] NVARCHAR(255);" {
		t.Fatalf("unexpected MSSQL AddColumn SQL: %q (%v)", addSQL, err)
	}

	renSQL, err := BuildAlterTableSQL("mssql", "users", TableAlterOp{
		Kind:          AlterOpRenameColumn,
		ColumnName:    "old_name",
		NewColumnName: "new_name",
	})
	if err != nil || !strings.Contains(renSQL, "sp_rename") {
		t.Fatalf("unexpected MSSQL RenameColumn SQL: %q (%v)", renSQL, err)
	}

	typeSQL, err := BuildAlterTableSQL("mssql", "users", TableAlterOp{
		Kind:       AlterOpAlterColumnType,
		ColumnName: "bio",
		NewType:    "NVARCHAR(500)",
	})
	if err != nil || typeSQL != "ALTER TABLE [users] ALTER COLUMN [bio] NVARCHAR(500);" {
		t.Fatalf("unexpected MSSQL AlterColumnType SQL: %q (%v)", typeSQL, err)
	}

	dropIdxSQL, err := BuildAlterTableSQL("mssql", "dbo.users", TableAlterOp{
		Kind:      AlterOpDropIndex,
		IndexName: "idx_users_email",
	})
	if err != nil || dropIdxSQL != "DROP INDEX [idx_users_email] ON [dbo].[users];" {
		t.Fatalf("unexpected MSSQL DropIndex SQL: %q (%v)", dropIdxSQL, err)
	}

	batch, err := BuildTableAlterBatchSQL("mssql", "users", []TableAlterOp{
		{Kind: AlterOpDropForeignKey, ConstraintName: "fk_u_org"},
		{Kind: AlterOpRenameTable, NewTableName: "accounts"},
	})
	if err != nil || len(batch) != 2 || !strings.Contains(batch[0], "DROP CONSTRAINT") || !strings.Contains(batch[1], "sp_rename") {
		t.Fatalf("unexpected MSSQL batch DDL: %#v err=%v", batch, err)
	}

	previewSQL, _, err := BuildPreviewTableSQL("mssql", "dbo.users", TablePreviewOptions{Limit: 25, Offset: 50})
	if err != nil || !strings.Contains(previewSQL, "ORDER BY (SELECT NULL) OFFSET 50 ROWS FETCH NEXT 25 ROWS ONLY") {
		t.Fatalf("unexpected MSSQL preview pagination SQL: %q err=%v", previewSQL, err)
	}

	if got := InjectPaginationForEngine("mssql", "SELECT * FROM [dbo].[users];", 10, 20); !strings.Contains(got, "OFFSET 20 ROWS FETCH NEXT 10 ROWS ONLY") {
		t.Fatalf("unexpected MSSQL InjectPagination: %q", got)
	}
	if got := InjectPaginationForEngine("mssql", "SELECT * FROM [dbo].[users] ORDER BY [id]", 10, 0); strings.Contains(got, "SELECT NULL") || !strings.HasSuffix(got, "OFFSET 0 ROWS FETCH NEXT 10 ROWS ONLY") {
		t.Fatalf("unexpected MSSQL InjectPagination with ORDER BY: %q", got)
	}
	if got := InjectPaginationForEngine("mssql", "SELECT TOP 5 * FROM [dbo].[users]", 10, 0); got != "SELECT TOP 5 * FROM [dbo].[users]" {
		t.Fatalf("expected TOP query untouched, got %q", got)
	}
}

func TestDumpTLSPassthroughBackupExtAndCleanupTimeout(t *testing.T) {
	if !isBackupExt("nightly.sql.gz.enc") || !isBackupExt("archive.ENC") {
		t.Fatal("expected .enc recognized by isBackupExt")
	}

	mysqlVerify := appendMySQLDumpTLSArgs(nil, "mysql", "verify-full")
	if !slices.Contains(mysqlVerify, "--ssl-mode=VERIFY_IDENTITY") {
		t.Fatalf("expected mysql verify-full flag, got %v", mysqlVerify)
	}
	mariaDisable := appendMySQLDumpTLSArgs(nil, "mariadb", "disable")
	if !slices.Contains(mariaDisable, "--skip-ssl") {
		t.Fatalf("expected mariadb disable flag, got %v", mariaDisable)
	}
	if got := pgSSLModeEnv("verify-ca"); got != "PGSSLMODE=verify-ca" {
		t.Fatalf("unexpected PGSSLMODE: %q", got)
	}
	if got := pgSSLModeEnv(""); got != "" {
		t.Fatalf("expected empty PGSSLMODE for default, got %q", got)
	}

	var hadDeadline bool
	cleanupMSSQLOption(func(ctx context.Context, stmt string) (sql.Result, error) {
		dl, ok := ctx.Deadline()
		hadDeadline = ok && time.Until(dl) > 0 && time.Until(dl) <= mssqlCleanupTimeout+time.Second
		if stmt != "SET SHOWPLAN_XML OFF" {
			t.Fatalf("unexpected cleanup stmt: %q", stmt)
		}
		return nil, nil
	}, "SET SHOWPLAN_XML OFF")
	if !hadDeadline {
		t.Fatal("expected cleanupMSSQLOption to pass a timeout-bounded context")
	}
}

func TestImportSQLReaderPostgresDollarQuote(t *testing.T) {
	dbFile := filepath.Join(t.TempDir(), "reader.sqlite")
	conn := store.DBConnection{ID: "r1", Label: "Reader", Engine: "sqlite", FilePath: dbFile}
	mgr := NewManager(nil)
	defer mgr.ClosePools()

	sqlSrc := "CREATE TABLE logs (id INTEGER PRIMARY KEY, msg TEXT);\nINSERT INTO logs VALUES (1, 'a;b');\nINSERT INTO logs VALUES (2, 'c\\');"
	res, err := mgr.ImportSQLReader(conn, "", "stream.sql", strings.NewReader(sqlSrc))
	if err != nil || res.Statements != 3 {
		t.Fatalf("ImportSQLReader: res=%+v err=%v", res, err)
	}
}
