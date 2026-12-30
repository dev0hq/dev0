package db

import (
	"strings"
	"testing"
)

func TestASTPolicyCrossDialectGoldenCorpus(t *testing.T) {
	type goldenCase struct {
		name             string
		engine           string
		sql              string
		wantKind         SQLStmtKind
		wantWriteClass   SQLWriteClass
		wantReadOnlyErr  bool
		wantSafeModeErr  bool
		wantMCPApproval  bool
		wantPaginate     bool
		wantPaginateKind string
	}

	cases := []goldenCase{
		// --- SQLite ---
		{
			name: "sqlite simple select", engine: "sqlite",
			sql: "SELECT id, email FROM users ORDER BY id", wantKind: StmtSelect, wantWriteClass: WriteClassRead,
			wantPaginate: true, wantPaginateKind: "limit_offset",
		},
		{
			name: "sqlite select already limited", engine: "sqlite",
			sql: "SELECT id FROM users LIMIT 10", wantKind: StmtSelect, wantWriteClass: WriteClassRead,
			wantPaginate: false, wantPaginateKind: "limit_offset",
		},
		{
			name: "sqlite select quoted [limit] still paginatable", engine: "sqlite",
			sql: "SELECT [limit] FROM users", wantKind: StmtSelect, wantWriteClass: WriteClassRead,
			wantPaginate: true, wantPaginateKind: "limit_offset",
		},
		{
			name: "sqlite read pragma", engine: "sqlite",
			sql: "PRAGMA table_info('users')", wantKind: StmtPragma, wantWriteClass: WriteClassRead,
			wantPaginate: false, wantPaginateKind: "none",
		},
		{
			name: "sqlite write pragma eq", engine: "sqlite",
			sql: "PRAGMA journal_mode = WAL", wantKind: StmtPragma, wantWriteClass: WriteClassAdmin,
			wantReadOnlyErr: true, wantSafeModeErr: true, wantMCPApproval: true, wantPaginateKind: "none",
		},
		{
			name: "sqlite write pragma quoted", engine: "sqlite",
			sql: `PRAGMA "writable_schema"(1)`, wantKind: StmtPragma, wantWriteClass: WriteClassAdmin,
			wantReadOnlyErr: true, wantSafeModeErr: true, wantMCPApproval: true, wantPaginateKind: "none",
		},
		{
			name: "sqlite explain query plan", engine: "sqlite",
			sql: "EXPLAIN QUERY PLAN SELECT * FROM users", wantKind: StmtExplain, wantWriteClass: WriteClassRead,
			wantPaginateKind: "none",
		},
		{
			name: "sqlite delete scoped", engine: "sqlite",
			sql: "DELETE FROM users WHERE id = 1", wantKind: StmtDelete, wantWriteClass: WriteClassDMLScoped,
			wantReadOnlyErr: true, wantSafeModeErr: false, wantMCPApproval: true, wantPaginateKind: "none",
		},
		{
			name: "sqlite delete unscoped quoted where", engine: "sqlite",
			sql: `DELETE FROM "where"`, wantKind: StmtDelete, wantWriteClass: WriteClassDMLUnscoped,
			wantReadOnlyErr: true, wantSafeModeErr: true, wantMCPApproval: true, wantPaginateKind: "none",
		},
		{
			name: "sqlite attach blocked", engine: "sqlite",
			sql: "ATTACH DATABASE '/tmp/x.db' AS x", wantKind: StmtAdmin, wantWriteClass: WriteClassAdmin,
			wantReadOnlyErr: true, wantSafeModeErr: true, wantMCPApproval: true, wantPaginateKind: "none",
		},
		{
			name: "sqlite nested block comment smuggling blocked", engine: "sqlite",
			sql: "SELECT 1 /* /* */ ; DROP TABLE users -- */", wantKind: StmtSelect, wantWriteClass: WriteClassDDL,
			wantReadOnlyErr: true, wantSafeModeErr: true, wantMCPApproval: true, wantPaginateKind: "none",
		},

		// --- MySQL / MariaDB ---
		{
			name: "mysql backtick select", engine: "mysql",
			sql: "SELECT `id`, `name` FROM `users`", wantKind: StmtSelect, wantWriteClass: WriteClassRead,
			wantPaginate: true, wantPaginateKind: "limit_offset",
		},
		{
			name: "mysql explain format json", engine: "mysql",
			sql: "EXPLAIN FORMAT=JSON SELECT * FROM users", wantKind: StmtExplain, wantWriteClass: WriteClassRead,
			wantPaginateKind: "none",
		},
		{
			name: "mysql explain analyze blocked", engine: "mysql",
			sql: "EXPLAIN ANALYZE SELECT * FROM users", wantKind: StmtExplain, wantWriteClass: WriteClassExec,
			wantReadOnlyErr: true, wantSafeModeErr: true, wantMCPApproval: true, wantPaginateKind: "none",
		},
		{
			name: "mysql exec comment drop blocked", engine: "mysql",
			sql: "SELECT 1 /*!50000 ; DROP TABLE users */", wantKind: StmtSelect, wantWriteClass: WriteClassDDL,
			wantReadOnlyErr: true, wantSafeModeErr: true, wantMCPApproval: true, wantPaginateKind: "none",
		},
		{
			name: "mysql into outfile blocked", engine: "mysql",
			sql: "SELECT * FROM users INTO OUTFILE '/tmp/dump.csv'", wantKind: StmtSelect, wantWriteClass: WriteClassDDL,
			wantReadOnlyErr: true, wantSafeModeErr: true, wantMCPApproval: true, wantPaginateKind: "none",
		},
		{
			name: "mysql hash comment smuggling blocked", engine: "mysql",
			sql: "SELECT 1 # comment\n; DELETE FROM users", wantKind: StmtSelect, wantWriteClass: WriteClassDMLUnscoped,
			wantReadOnlyErr: true, wantSafeModeErr: true, wantMCPApproval: true, wantPaginateKind: "none",
		},
		{
			name: "mariadb insert scoped", engine: "mariadb",
			sql: "INSERT INTO logs (msg) VALUES ('ok')", wantKind: StmtInsert, wantWriteClass: WriteClassDMLScoped,
			wantReadOnlyErr: true, wantSafeModeErr: false, wantMCPApproval: true, wantPaginateKind: "none",
		},
		{
			name: "mysql optimize blocked", engine: "mysql",
			sql: "OPTIMIZE TABLE users", wantKind: StmtAdmin, wantWriteClass: WriteClassAdmin,
			wantReadOnlyErr: true, wantSafeModeErr: true, wantMCPApproval: true, wantPaginateKind: "none",
		},

		// --- PostgreSQL ---
		{
			name: "postgres cte read", engine: "postgres",
			sql:      "WITH active AS (SELECT id FROM users WHERE active = true) SELECT * FROM active",
			wantKind: StmtWith, wantWriteClass: WriteClassRead, wantPaginate: true, wantPaginateKind: "limit_offset",
		},
		{
			name: "postgres quoted delete cte name allowed", engine: "postgres",
			sql:      `WITH "delete" AS (SELECT 1) SELECT * FROM "delete"`,
			wantKind: StmtWith, wantWriteClass: WriteClassRead, wantPaginate: true, wantPaginateKind: "limit_offset",
		},
		{
			name: "postgres writable cte blocked in read-only and unscoped safe mode", engine: "postgres",
			sql:      "WITH d AS (DELETE FROM users) SELECT * FROM d",
			wantKind: StmtWith, wantWriteClass: WriteClassDMLUnscoped,
			wantReadOnlyErr: true, wantSafeModeErr: true, wantMCPApproval: true, wantPaginate: false, wantPaginateKind: "none",
		},
		{
			name: "postgres writable scoped cte allowed in safe mode writable", engine: "postgres",
			sql:      "WITH d AS (DELETE FROM users WHERE id = 5) SELECT * FROM d",
			wantKind: StmtWith, wantWriteClass: WriteClassDMLScoped,
			wantReadOnlyErr: true, wantSafeModeErr: false, wantMCPApproval: true, wantPaginate: false, wantPaginateKind: "none",
		},
		{
			name: "postgres nested comment containing LIMIT stays paginatable", engine: "postgres",
			sql:      "SELECT /* /* */ LIMIT 10 */ * FROM users",
			wantKind: StmtSelect, wantWriteClass: WriteClassRead, wantPaginate: true, wantPaginateKind: "limit_offset",
		},
		{
			name: "postgres explain (analyze true) blocked", engine: "postgres",
			sql:      "EXPLAIN (COSTS off, ANALYZE true) SELECT * FROM users",
			wantKind: StmtExplain, wantWriteClass: WriteClassExec,
			wantReadOnlyErr: true, wantSafeModeErr: true, wantMCPApproval: true, wantPaginateKind: "none",
		},
		{
			name: "postgres dollar quote safe string", engine: "postgres",
			sql:      "SELECT $tag$ ; DROP TABLE users; -- $tag$ AS note",
			wantKind: StmtSelect, wantWriteClass: WriteClassRead, wantPaginate: true, wantPaginateKind: "limit_offset",
		},
		{
			name: "postgres copy blocked", engine: "postgres",
			sql:      "COPY users TO '/tmp/u.csv'",
			wantKind: StmtAdmin, wantWriteClass: WriteClassAdmin,
			wantReadOnlyErr: true, wantSafeModeErr: true, wantMCPApproval: true, wantPaginateKind: "none",
		},
		{
			name: "postgres alter table ddl", engine: "postgres",
			sql:      "ALTER TABLE users ADD COLUMN role text",
			wantKind: StmtDDL, wantWriteClass: WriteClassDDL,
			wantReadOnlyErr: true, wantSafeModeErr: true, wantMCPApproval: true, wantPaginateKind: "none",
		},

		// --- MSSQL ---
		{
			name: "mssql select needs offset fetch", engine: "mssql",
			sql:      "SELECT [id], [email] FROM [dbo].[users] ORDER BY [id]",
			wantKind: StmtSelect, wantWriteClass: WriteClassRead, wantPaginate: true, wantPaginateKind: "offset_fetch",
		},
		{
			name: "mssql select top skips pagination", engine: "mssql",
			sql:      "SELECT TOP 5 [id] FROM [dbo].[users]",
			wantKind: StmtSelect, wantWriteClass: WriteClassRead, wantPaginate: false, wantPaginateKind: "offset_fetch",
		},
		{
			name: "mssql quoted [top] still paginatable", engine: "mssql",
			sql:      "SELECT [top] FROM [dbo].[users]",
			wantKind: StmtSelect, wantWriteClass: WriteClassRead, wantPaginate: true, wantPaginateKind: "offset_fetch",
		},
		{
			name: "mssql select into blocked", engine: "mssql",
			sql:      "SELECT * INTO #tmp FROM [dbo].[users]",
			wantKind: StmtSelect, wantWriteClass: WriteClassDDL,
			wantReadOnlyErr: true, wantSafeModeErr: true, wantMCPApproval: true, wantPaginate: false, wantPaginateKind: "none",
		},
		{
			name: "mssql exec blocked", engine: "mssql",
			sql:      "EXEC dbo.sp_who2",
			wantKind: StmtExec, wantWriteClass: WriteClassExec,
			wantReadOnlyErr: true, wantSafeModeErr: true, wantMCPApproval: true, wantPaginateKind: "none",
		},
		{
			name: "mssql bare sp_executesql blocked", engine: "mssql",
			sql:      "sp_executesql N'SELECT 1'",
			wantKind: StmtExec, wantWriteClass: WriteClassExec,
			wantReadOnlyErr: true, wantSafeModeErr: true, wantMCPApproval: true, wantPaginateKind: "none",
		},
		{
			name: "mssql schema qualified xp_cmdshell blocked", engine: "mssql",
			sql:      "master.dbo.xp_cmdshell 'whoami'",
			wantKind: StmtUnknown, wantWriteClass: WriteClassExec,
			wantReadOnlyErr: true, wantSafeModeErr: true, wantMCPApproval: true, wantPaginateKind: "none",
		},
		{
			name: "mssql dbcc blocked", engine: "mssql",
			sql:      "DBCC CHECKDB(app)",
			wantKind: StmtAdmin, wantWriteClass: WriteClassAdmin,
			wantReadOnlyErr: true, wantSafeModeErr: true, wantMCPApproval: true, wantPaginateKind: "none",
		},
		{
			name: "mssql update scoped", engine: "mssql",
			sql:      "UPDATE [dbo].[users] SET [name] = 'alice' WHERE [id] = 1",
			wantKind: StmtUpdate, wantWriteClass: WriteClassDMLScoped,
			wantReadOnlyErr: true, wantSafeModeErr: false, wantMCPApproval: true, wantPaginateKind: "none",
		},
		{
			name: "mssql update unscoped blocked", engine: "mssql",
			sql:      "UPDATE [dbo].[users] SET [name] = 'alice'",
			wantKind: StmtUpdate, wantWriteClass: WriteClassDMLUnscoped,
			wantReadOnlyErr: true, wantSafeModeErr: true, wantMCPApproval: true, wantPaginateKind: "none",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			roDec := EvaluateSQLPolicy(tc.engine, tc.sql, true, true)
			if len(roDec.Statements) == 0 {
				t.Fatalf("expected parsed statements for %q", tc.sql)
			}
			if roDec.Statements[0].Kind != tc.wantKind {
				t.Errorf("kind=%q want %q", roDec.Statements[0].Kind, tc.wantKind)
			}
			if roDec.WriteClass != tc.wantWriteClass {
				t.Errorf("writeClass=%q want %q", roDec.WriteClass, tc.wantWriteClass)
			}
			if (!roDec.Allowed) != tc.wantReadOnlyErr {
				t.Errorf("readOnly allowed=%v (reason=%q) wantErr=%v", roDec.Allowed, roDec.Reason, tc.wantReadOnlyErr)
			}
			smDec := EvaluateSQLPolicy(tc.engine, tc.sql, false, true)
			if (!smDec.Allowed) != tc.wantSafeModeErr {
				t.Errorf("safeMode allowed=%v (reason=%q) wantErr=%v", smDec.Allowed, smDec.Reason, tc.wantSafeModeErr)
			}
			if roDec.RequiresMCPApproval != tc.wantMCPApproval {
				t.Errorf("requiresMCPApproval=%v want %v", roDec.RequiresMCPApproval, tc.wantMCPApproval)
			}
			if roDec.PaginationEligible != tc.wantPaginate {
				t.Errorf("paginationEligible=%v want %v", roDec.PaginationEligible, tc.wantPaginate)
			}
			if roDec.PaginationStyle != tc.wantPaginateKind {
				t.Errorf("paginationStyle=%q want %q", roDec.PaginationStyle, tc.wantPaginateKind)
			}
			_, needApproval, reason := ClassifySQLForMCP(tc.engine, tc.sql)
			if needApproval != tc.wantMCPApproval {
				t.Errorf("ClassifySQLForMCP approval=%v (reason=%q) want %v", needApproval, reason, tc.wantMCPApproval)
			}
		})
	}
}

func TestASTPolicyMultiStatementAndExplainPagination(t *testing.T) {
	dec := EvaluateSQLPolicy("postgres", "SELECT 1; DELETE FROM users WHERE id = 2", false, true)
	if !dec.Allowed {
		t.Fatalf("expected writable safe mode to allow scoped multi-statement, got %q", dec.Reason)
	}
	if dec.WriteClass != WriteClassDMLScoped || !dec.RequiresMCPApproval {
		t.Fatalf("unexpected multi-statement classification: %+v", dec)
	}
	if dec.PaginationEligible {
		t.Fatalf("multi-statement query must not be pagination-eligible")
	}

	got := InjectPaginationForEngine("mssql", "SELECT [id] FROM [dbo].[users] WHERE [active] = 1", 25, 50)
	if !strings.Contains(got, "ORDER BY (SELECT NULL) OFFSET 50 ROWS FETCH NEXT 25 ROWS ONLY") {
		t.Fatalf("unexpected MSSQL pagination: %q", got)
	}

	// Engine-specific Postgres dollar-quote string is safe in Postgres mode,
	// while engine-agnostic ValidateQuery stays fail-closed across all dialects.
	if err := ValidateQueryForEngine("postgres", "SELECT $tag$ ; DROP TABLE x; -- $tag$", true, true); err != nil {
		t.Fatalf("postgres dollar-quote string should be allowed in postgres mode: %v", err)
	}
	if err := ValidateQuery("SELECT $tag$ ; DROP TABLE x; -- $tag$", true, true); err == nil {
		t.Fatalf("engine-agnostic ValidateQuery must stay fail-closed on dollar-quote desync")
	}
}
