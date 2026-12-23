package db

import (
	"slices"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/store"
	"github.com/microsoft/go-mssqldb/msdsn"
)

func TestMariaDBAndMSSQLRegistered(t *testing.T) {
	engines := RegisteredEngines()
	for _, want := range []string{"sqlite", "mysql", "mariadb", "postgres", "mssql"} {
		if !slices.Contains(engines, want) {
			t.Fatalf("expected engine %q in RegisteredEngines()=%v", want, engines)
		}
	}
}

func TestMariaDBDialectEquivalence(t *testing.T) {
	if !isMySQLFamily("mariadb") || !isMySQLFamily("MariaDB") || !isMySQLFamily("mysql") || isMySQLFamily("postgres") {
		t.Fatal("isMySQLFamily returned unexpected result")
	}
	q, err := quoteIdent("mariadb", "users")
	if err != nil || q != "`users`" {
		t.Fatalf("quoteIdent(mariadb, users) = (%q, %v)", q, err)
	}
	if got := quoteExportIdent("mariadb", "a`b"); got != "`a``b`" {
		t.Fatalf("quoteExportIdent(mariadb) = %q", got)
	}
	if got := formatSQLLiteral("mariadb", "a\\b'c\n"); got != `'a\\b''c\n'` {
		t.Fatalf("formatSQLLiteral(mariadb) = %q", got)
	}
	if got := quotePreviewIdentFor("mariadb", "tbl"); got != "`tbl`" {
		t.Fatalf("quotePreviewIdentFor(mariadb) = %q", got)
	}
	if got := quoteAnyIdent("mariadb", "a`b"); got != "`a``b`" {
		t.Fatalf("quoteAnyIdent(mariadb) = %q", got)
	}
	alter, err := BuildTableAlterBatchSQL("mariadb", "users", []TableAlterOp{
		{Kind: "set_table_comment", TableComment: "accounts"},
		{Kind: "drop_fk", ConstraintName: "fk_org"},
	})
	if err != nil || len(alter) != 2 || !strings.Contains(alter[0], "`users`") || !strings.Contains(alter[1], "DROP FOREIGN KEY") {
		t.Fatalf("BuildTableAlterBatchSQL(mariadb) = (%v, %v)", alter, err)
	}
	rowsSQL, err := FormatRows("mariadb", "users", []string{"id", "email"}, [][]any{{1, "a@b.c"}}, []string{"id"}, "insert")
	if err != nil || !strings.Contains(rowsSQL, "INSERT INTO `users`") {
		t.Fatalf("FormatRows(mariadb) = (%q, %v)", rowsSQL, err)
	}
	previewSQL, args, err := BuildPreviewTableSQL("mariadb", "users", TablePreviewOptions{
		Filters: []TableFilter{{Column: "email", Op: "=", Value: "a@b.c"}},
		Limit:   10,
	})
	if err != nil || !strings.Contains(previewSQL, "`users`") || len(args) != 1 {
		t.Fatalf("BuildPreviewTableSQL(mariadb) = (%q, %v, %v)", previewSQL, args, err)
	}
}

func TestMSSQLQuotingAndConfig(t *testing.T) {
	q, err := quoteIdent("mssql", "orders")
	if err != nil || q != "[orders]" {
		t.Fatalf("quoteIdent(mssql, orders) = (%q, %v)", q, err)
	}
	qt, err := quoteTableIdent("mssql", "sales.orders")
	if err != nil || qt != "[sales].[orders]" {
		t.Fatalf("quoteTableIdent(mssql, sales.orders) = (%q, %v)", qt, err)
	}
	if _, err := quoteIdent("mssql", "bad]; DROP TABLE x--"); err == nil {
		t.Fatal("expected unsafe mssql identifier to fail")
	}
	if got := quoteMSSQLIdent("a]b"); got != "[a]]b]" {
		t.Fatalf("quoteMSSQLIdent = %q", got)
	}
	if got := placeholder("mssql", 2); got != "@p2" {
		t.Fatalf("placeholder(mssql, 2) = %q", got)
	}
	if got := formatMSSQLQualifiedTable("dbo", "users"); got != "users" {
		t.Fatalf("formatMSSQLQualifiedTable(dbo, users) = %q", got)
	}
	if got := formatMSSQLQualifiedTable("hr", "employees"); got != "hr.employees" {
		t.Fatalf("formatMSSQLQualifiedTable(hr, employees) = %q", got)
	}
	if got := trimServerVersion("mssql", "Microsoft SQL Server 2022\n\tCopyright..."); got != "Microsoft SQL Server 2022" {
		t.Fatalf("trimServerVersion(mssql) = %q", got)
	}

	cfg, err := buildMSSQLConfig(store.DBConnection{
		Engine:       "mssql",
		Host:         "db.internal.example",
		Username:     "reader",
		DatabaseName: "appdb",
		ReadOnly:     true,
		TLSMode:      "verify-full",
	}, "pw123")
	if err != nil {
		t.Fatalf("buildMSSQLConfig: %v", err)
	}
	if cfg.Port != 1433 || !cfg.ReadOnlyIntent || cfg.Parameters["ApplicationIntent"] != "ReadOnly" {
		t.Fatalf("unexpected mssql readonly/port config: %+v", cfg)
	}
	if cfg.Encryption != msdsn.EncryptionRequired || cfg.TLSConfig == nil || cfg.TrustServerCertificate {
		t.Fatalf("expected verify-full TLS config, got encryption=%v tls=%v trust=%v", cfg.Encryption, cfg.TLSConfig != nil, cfg.TrustServerCertificate)
	}

	localCfg, err := buildMSSQLConfig(store.DBConnection{
		Engine:   "mssql",
		Host:     "127.0.0.1",
		Port:     14330,
		ReadOnly: false,
	}, "")
	if err != nil {
		t.Fatalf("buildMSSQLConfig local: %v", err)
	}
	if localCfg.Port != 14330 || localCfg.Encryption != msdsn.EncryptionDisabled {
		t.Fatalf("unexpected local mssql config: %+v", localCfg)
	}
	if _, err := buildMSSQLConfig(store.DBConnection{Engine: "mssql", Port: 70000}, ""); err == nil {
		t.Fatal("expected out-of-range mssql port to fail")
	}
}
