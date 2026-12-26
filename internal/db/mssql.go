package db

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"strings"

	"github.com/dev0hq/dev0/internal/store"

	mssql "github.com/microsoft/go-mssqldb"
	"github.com/microsoft/go-mssqldb/msdsn"
)

func init() {
	_ = drivers.Register("mssql", openMSSQL)
}

type mssqlHostDialer struct {
	dial      DialFunc
	sshHostID string
	host      string
}

func (d mssqlHostDialer) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	return d.dial(ctx, d.sshHostID, network, addr)
}

func (d mssqlHostDialer) HostName() string {
	return d.host
}

func buildMSSQLConfig(conn store.DBConnection, password string) (msdsn.Config, error) {
	port := conn.Port
	if port <= 0 {
		port = 1433
	}
	if port > 65535 {
		return msdsn.Config{}, fmt.Errorf("invalid mssql port %d", port)
	}
	host := strings.TrimSpace(conn.Host)
	if host == "" {
		host = "127.0.0.1"
	}
	tlsCfg, err := resolveDBTLS(conn, host)
	if err != nil {
		return msdsn.Config{}, err
	}

	cfg := msdsn.Config{
		Host:           host,
		Port:           uint64(port),
		User:           conn.Username,
		Password:       password,
		Database:       conn.DatabaseName,
		DialTimeout:    10e9,
		ReadOnlyIntent: conn.ReadOnly,
		TLSConfig:      tlsCfg,
		Protocols:      []string{"tcp"},
		Parameters:     make(map[string]string),
	}
	mode := strings.ToLower(strings.TrimSpace(conn.TLSMode))
	if tlsCfg != nil {
		cfg.Encryption = msdsn.EncryptionRequired
		if mode == "require" {
			cfg.TrustServerCertificate = true
		}
	} else {
		cfg.Encryption = msdsn.EncryptionDisabled
	}
	if conn.ReadOnly {
		cfg.Parameters["ApplicationIntent"] = "ReadOnly"
	}
	return cfg, nil
}

func openMSSQL(conn store.DBConnection, password string, dial DialFunc) (*sql.DB, error) {
	cfg, err := buildMSSQLConfig(conn, password)
	if err != nil {
		return nil, scrubErrSecret(err, password)
	}
	connector := mssql.NewConnectorConfig(cfg)
	if conn.SSHHostID != "" && dial != nil {
		connector.Dialer = mssqlHostDialer{
			dial:      dial,
			sshHostID: conn.SSHHostID,
			host:      cfg.Host,
		}
	}
	return sql.OpenDB(connector), nil
}

func splitMSSQLTable(table string) (string, string) {
	trimmed := strings.TrimSpace(table)
	if schema, name, ok := strings.Cut(trimmed, "."); ok && schema != "" && name != "" {
		return schema, name
	}
	return "dbo", trimmed
}

func formatMSSQLQualifiedTable(schema, table string) string {
	if schema == "" || strings.EqualFold(schema, "dbo") {
		return table
	}
	return schema + "." + table
}

func listMSSQLDatabases(ctx context.Context, handle *sql.DB) ([]DatabaseInfo, error) {
	const q = `
		SELECT d.name,
		       COALESCE(d.collation_name, ''),
		       d.database_id
		FROM sys.databases d
		ORDER BY d.name`
	rows, err := handle.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := make([]DatabaseInfo, 0)
	for rows.Next() {
		var info DatabaseInfo
		var dbID int
		if err := rows.Scan(&info.Name, &info.Collation, &dbID); err != nil {
			return nil, err
		}
		info.IsSystem = dbID <= 4
		out = append(out, info)
	}
	return out, rows.Err()
}

func listMSSQLTables(ctx context.Context, handle *sql.DB, schema string) ([]string, error) {
	var (
		rows *sql.Rows
		err  error
	)
	if schema != "" {
		rows, err = handle.QueryContext(ctx,
			`SELECT TABLE_SCHEMA, TABLE_NAME
			 FROM INFORMATION_SCHEMA.TABLES
			 WHERE TABLE_TYPE IN ('BASE TABLE', 'VIEW') AND TABLE_SCHEMA = @p1
			 ORDER BY TABLE_NAME`, schema)
	} else {
		rows, err = handle.QueryContext(ctx,
			`SELECT TABLE_SCHEMA, TABLE_NAME
			 FROM INFORMATION_SCHEMA.TABLES
			 WHERE TABLE_TYPE IN ('BASE TABLE', 'VIEW')
			 ORDER BY CASE WHEN TABLE_SCHEMA = 'dbo' THEN 0 ELSE 1 END, TABLE_SCHEMA, TABLE_NAME`)
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := make([]string, 0)
	for rows.Next() {
		var schemaName, tableName string
		if err := rows.Scan(&schemaName, &tableName); err != nil {
			return nil, err
		}
		out = append(out, formatMSSQLQualifiedTable(schemaName, tableName))
	}
	return out, rows.Err()
}

func describeMSSQLTable(ctx context.Context, handle *sql.DB, table string) ([]ColumnInfo, error) {
	schemaName, tblName := splitMSSQLTable(table)
	const q = `
		SELECT c.COLUMN_NAME,
		       c.DATA_TYPE,
		       c.IS_NULLABLE,
		       COALESCE(c.COLUMN_DEFAULT, ''),
		       CASE WHEN EXISTS (
		           SELECT 1
		           FROM INFORMATION_SCHEMA.TABLE_CONSTRAINTS tc
		           JOIN INFORMATION_SCHEMA.KEY_COLUMN_USAGE kcu
		             ON tc.CONSTRAINT_NAME = kcu.CONSTRAINT_NAME
		            AND tc.TABLE_SCHEMA = kcu.TABLE_SCHEMA
		            AND tc.TABLE_NAME = kcu.TABLE_NAME
		           WHERE tc.CONSTRAINT_TYPE = 'PRIMARY KEY'
		             AND tc.TABLE_SCHEMA = c.TABLE_SCHEMA
		             AND tc.TABLE_NAME = c.TABLE_NAME
		             AND kcu.COLUMN_NAME = c.COLUMN_NAME
		       ) THEN 1 ELSE 0 END AS is_pk
		FROM INFORMATION_SCHEMA.COLUMNS c
		WHERE c.TABLE_SCHEMA = @p1 AND c.TABLE_NAME = @p2
		ORDER BY c.ORDINAL_POSITION`
	rows, err := handle.QueryContext(ctx, q, schemaName, tblName)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var cols []ColumnInfo
	for rows.Next() {
		var name, typ, nullable, dflt string
		var isPK int
		if err := rows.Scan(&name, &typ, &nullable, &dflt, &isPK); err != nil {
			return nil, err
		}
		cols = append(cols, ColumnInfo{
			Name:       name,
			Type:       typ,
			Nullable:   strings.EqualFold(nullable, "YES"),
			PrimaryKey: isPK == 1,
			Default:    dflt,
		})
	}
	return cols, rows.Err()
}

func quoteMSSQLIdent(ident string) string {
	return "[" + strings.ReplaceAll(ident, "]", "]]") + "]"
}
