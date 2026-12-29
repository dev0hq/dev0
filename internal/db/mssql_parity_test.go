package db

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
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
	if err := cleanupMSSQLOption(func(ctx context.Context, stmt string) (sql.Result, error) {
		dl, ok := ctx.Deadline()
		hadDeadline = ok && time.Until(dl) > 0 && time.Until(dl) <= mssqlCleanupTimeout+time.Second
		if stmt != "SET SHOWPLAN_XML OFF" {
			t.Fatalf("unexpected cleanup stmt: %q", stmt)
		}
		return nil, nil
	}, "SET SHOWPLAN_XML OFF"); err != nil {
		t.Fatalf("cleanupMSSQLOption: %v", err)
	}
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

func TestMSSQLBatchDDLAndPreviewLiterals(t *testing.T) {
	notNull := false
	nullable := true
	stmts, err := BuildTableAlterBatchSQL("mssql", "dbo.users", []TableAlterOp{
		{Kind: AlterOpSetTableComment, TableComment: "User's profile"},
		{Kind: AlterOpAlterColumnDefault, ColumnName: "status", DefaultValue: "'active'"},
		{Kind: AlterOpAlterColumnDefault, ColumnName: "status", ConstraintName: "DF_users_status", DefaultValue: "'pending'"},
		{Kind: AlterOpAlterColumnDefault, ColumnName: "legacy", DefaultValue: ""},
		{Kind: AlterOpAlterColumnDefault, ColumnName: "legacy", ConstraintName: "DF_users_legacy", DefaultValue: ""},
		{Kind: AlterOpAlterColumnNullability, ColumnName: "email", NewType: "NVARCHAR(255)", Nullable: &notNull},
		{Kind: AlterOpAlterColumnNullability, ColumnName: "bio", NewType: "NVARCHAR(4000)", Nullable: &nullable},
	})
	if err != nil {
		t.Fatalf("BuildTableAlterBatchSQL mssql: %v", err)
	}
	if len(stmts) != 7 {
		t.Fatalf("expected 7 statements, got %d: %#v", len(stmts), stmts)
	}
	if !strings.Contains(stmts[0], "sp_updateextendedproperty") || !strings.Contains(stmts[0], "sp_addextendedproperty") || !strings.Contains(stmts[0], "N'User''s profile'") {
		t.Fatalf("unexpected MSSQL comment DDL: %s", stmts[0])
	}
	if stmts[1] != "ALTER TABLE [dbo].[users] ADD DEFAULT 'active' FOR [status];" {
		t.Fatalf("unexpected MSSQL set default DDL: %s", stmts[1])
	}
	if stmts[2] != "ALTER TABLE [dbo].[users] ADD CONSTRAINT [DF_users_status] DEFAULT 'pending' FOR [status];" {
		t.Fatalf("unexpected MSSQL named set default DDL: %s", stmts[2])
	}
	if !strings.Contains(stmts[3], "sys.default_constraints") || !strings.Contains(stmts[3], "OBJECT_ID(N'dbo.users')") {
		t.Fatalf("unexpected MSSQL dynamic drop default DDL: %s", stmts[3])
	}
	if stmts[4] != "ALTER TABLE [dbo].[users] DROP CONSTRAINT [DF_users_legacy];" {
		t.Fatalf("unexpected MSSQL named drop default DDL: %s", stmts[4])
	}
	if stmts[5] != "ALTER TABLE [dbo].[users] ALTER COLUMN [email] NVARCHAR(255) NOT NULL;" {
		t.Fatalf("unexpected MSSQL alter NOT NULL DDL: %s", stmts[5])
	}
	if stmts[6] != "ALTER TABLE [dbo].[users] ALTER COLUMN [bio] NVARCHAR(4000) NULL;" {
		t.Fatalf("unexpected MSSQL alter NULL DDL: %s", stmts[6])
	}

	if _, err := BuildTableAlterBatchSQL("mssql", "users", []TableAlterOp{
		{Kind: AlterOpAlterColumnNullability, ColumnName: "email", Nullable: &notNull},
	}); err == nil {
		t.Fatal("expected error when MSSQL alter_column_nullability omits type")
	}

	preview, err := PreviewBatchEditsSQL("mssql", "dbo.users", []RowEdit{
		{Op: "update", Key: map[string]any{"id": 1}, TargetCol: "active", NewVal: true},
		{Op: "insert", Values: map[string]any{"id": 2, "active": false}},
	})
	if err != nil {
		t.Fatalf("PreviewBatchEditsSQL mssql: %v", err)
	}
	if !strings.Contains(preview, "SET [active] = 1") || !strings.Contains(preview, "VALUES (0, 2)") {
		t.Fatalf("expected MSSQL bit literals 1/0 in preview, got:\n%s", preview)
	}
}

type fakeMSSQLConnector struct {
	opens   atomic.Int32
	closes  atomic.Int32
	failOff bool
	xml     string
}

func (f *fakeMSSQLConnector) Connect(context.Context) (driver.Conn, error) {
	f.opens.Add(1)
	return &fakeMSSQLConn{parent: f}, nil
}
func (f *fakeMSSQLConnector) Driver() driver.Driver { return nil }

type fakeMSSQLConn struct {
	parent *fakeMSSQLConnector
}

func (c *fakeMSSQLConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("not impl") }
func (c *fakeMSSQLConn) Close() error                        { c.parent.closes.Add(1); return nil }
func (c *fakeMSSQLConn) Begin() (driver.Tx, error)           { return fakeMSSQLTx{}, nil }
func (c *fakeMSSQLConn) ExecContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Result, error) {
	if c.parent.failOff && strings.Contains(strings.ToUpper(query), "OFF") {
		return nil, errors.New("simulated cleanup failure")
	}
	return driver.RowsAffected(0), nil
}
func (c *fakeMSSQLConn) QueryContext(_ context.Context, _ string, _ []driver.NamedValue) (driver.Rows, error) {
	return &fakeMSSQLRows{val: c.parent.xml}, nil
}

type fakeMSSQLTx struct{}

func (fakeMSSQLTx) Commit() error   { return nil }
func (fakeMSSQLTx) Rollback() error { return nil }

type fakeMSSQLRows struct {
	val  string
	done bool
}

func (r *fakeMSSQLRows) Columns() []string { return []string{"XML"} }
func (r *fakeMSSQLRows) Close() error      { return nil }
func (r *fakeMSSQLRows) Next(dest []driver.Value) error {
	if r.done {
		return io.EOF
	}
	r.done = true
	dest[0] = r.val
	return nil
}

func TestExplainMSSQLPlanDiscardsTaintedConn(t *testing.T) {
	const xmlPlan = `<ShowPlanXML xmlns="http://schemas.microsoft.com/sqlserver/2004/07/showplan" Version="1.5"><BatchSequence><Batch><Statements><StmtSimple StatementText="SELECT 1"><QueryPlan><RelOp NodeId="0" PhysicalOp="Constant Scan" LogicalOp="Constant Scan" EstimateRows="1" EstimatedTotalSubtreeCost="0.001"/></QueryPlan></StmtSimple></Statements></Batch></BatchSequence></ShowPlanXML>`

	for _, tc := range []struct {
		name    string
		analyze bool
		failOff bool
	}{
		{name: "showplan_ok_still_discarded", analyze: false, failOff: false},
		{name: "showplan_off_fails_discarded", analyze: false, failOff: true},
		{name: "statistics_xml_ok_still_discarded", analyze: true, failOff: false},
		{name: "statistics_xml_off_fails_discarded", analyze: true, failOff: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fc := &fakeMSSQLConnector{failOff: tc.failOff, xml: xmlPlan}
			db := sql.OpenDB(fc)
			defer func() { _ = db.Close() }()
			db.SetMaxOpenConns(2)
			db.SetMaxIdleConns(2)

			res, err := explainMSSQLPlan(context.Background(), db, "SELECT 1", tc.analyze)
			if err != nil {
				t.Fatalf("explainMSSQLPlan: %v", err)
			}
			if res.Engine != "mssql" || len(res.Root) != 1 {
				t.Fatalf("unexpected plan result: %+v", res)
			}
			if fc.closes.Load() < 1 {
				t.Fatalf("expected tainted connection to be closed, opens=%d closes=%d", fc.opens.Load(), fc.closes.Load())
			}
			// Next pooled checkout must open a fresh connection rather than reusing the tainted one.
			c, err := db.Conn(context.Background())
			if err != nil {
				t.Fatalf("db.Conn: %v", err)
			}
			_ = c.Close()
			if fc.opens.Load() < 2 {
				t.Fatalf("expected tainted conn NOT to be reused; opens=%d closes=%d", fc.opens.Load(), fc.closes.Load())
			}
		})
	}
}

func TestExplainQueryPlanDialectAwareLexing(t *testing.T) {
	// MSSQL treats backslash literally inside single quotes, so `'a\' ; SELECT 2` is TWO statements.
	if _, err := ExplainQueryPlan(context.Background(), nil, "mssql", "SELECT 'a\\' ; SELECT 2", false); err == nil || !strings.Contains(err.Error(), "single SQL statement") {
		t.Fatalf("expected MSSQL dialect-aware multi-statement error, got %v", err)
	}
	// Verify ExportSQLAdvancedWriter validates MSSQL engine and rejects empty writer.
	mgr := NewManager(nil)
	var buf bytes.Buffer
	if _, err := mgr.ExportSQLAdvancedWriter(context.Background(), store.DBConnection{Engine: "mssql"}, "", SQLExportOptions{}, nil, nil); err == nil {
		t.Fatal("expected error for nil writer")
	}
	if _, err := mgr.ExportSQLAdvancedWriter(context.Background(), store.DBConnection{Engine: "oracle"}, "", SQLExportOptions{}, &buf, nil); err == nil {
		t.Fatal("expected error for unsupported engine oracle")
	}
}
