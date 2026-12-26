package db

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/store"
)

const pgUserSchemaFilter = `NOT IN ('pg_catalog', 'information_schema') AND %s NOT LIKE 'pg_toast%%' AND %s NOT LIKE 'pg_temp_%%'`

func splitPGTable(table string) (string, string) {
	trimmed := strings.TrimSpace(table)
	if schema, name, ok := strings.Cut(trimmed, "."); ok && schema != "" && name != "" {
		return schema, name
	}
	return "public", trimmed
}

func formatPGQualifiedTable(schema, table string) string {
	if schema == "" || schema == "public" {
		return table
	}
	return schema + "." + table
}

func listSchemasWithHandle(ctx context.Context, handle *sql.DB, engine string) ([]string, error) {
	if !strings.EqualFold(engine, "postgres") {
		return []string{}, nil
	}
	q := fmt.Sprintf(
		`SELECT schema_name FROM information_schema.schemata
		 WHERE schema_name %s
		 ORDER BY CASE WHEN schema_name = 'public' THEN 0 ELSE 1 END, schema_name`,
		fmt.Sprintf(pgUserSchemaFilter, "schema_name", "schema_name"),
	)
	rows, err := handle.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]string, 0)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out = append(out, name)
	}
	return out, rows.Err()
}

// ListSchemas returns non-system schema names for Postgres (empty slice for SQLite/MySQL).
func (m *Manager) ListSchemas(conn store.DBConnection, password string) ([]string, error) {
	if !strings.EqualFold(conn.Engine, "postgres") {
		return []string{}, nil
	}
	handle, release, err := m.acquire(conn, password)
	if err != nil {
		return nil, err
	}
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	return listSchemasWithHandle(ctx, handle, conn.Engine)
}

func listTablesWithHandle(ctx context.Context, handle *sql.DB, engine string, pgSchema ...string) ([]string, error) {
	selectedSchema := ""
	if len(pgSchema) > 0 {
		selectedSchema = strings.TrimSpace(pgSchema[0])
	}
	switch strings.ToLower(engine) {
	case "sqlite":
		rows, err := handle.QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type IN ('table','view') AND name NOT LIKE 'sqlite_%' ORDER BY name`)
		if err != nil {
			return nil, err
		}
		defer func() { _ = rows.Close() }()
		out := make([]string, 0)
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				return nil, err
			}
			out = append(out, name)
		}
		return out, rows.Err()
	case "mysql", "mariadb":
		rows, err := handle.QueryContext(ctx, `SHOW TABLES`)
		if err != nil {
			return nil, err
		}
		defer func() { _ = rows.Close() }()
		out := make([]string, 0)
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				return nil, err
			}
			out = append(out, name)
		}
		return out, rows.Err()
	case "postgres":
		var (
			rows *sql.Rows
			err  error
		)
		if selectedSchema != "" {
			rows, err = handle.QueryContext(ctx,
				`SELECT table_schema, table_name FROM information_schema.tables
				 WHERE table_schema = $1
				 ORDER BY table_name`, selectedSchema)
		} else {
			q := fmt.Sprintf(
				`SELECT table_schema, table_name FROM information_schema.tables
				 WHERE table_schema %s
				 ORDER BY CASE WHEN table_schema = 'public' THEN 0 ELSE 1 END, table_schema, table_name`,
				fmt.Sprintf(pgUserSchemaFilter, "table_schema", "table_schema"),
			)
			rows, err = handle.QueryContext(ctx, q)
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
			out = append(out, formatPGQualifiedTable(schemaName, tableName))
		}
		return out, rows.Err()
	case "mssql":
		return listMSSQLTables(ctx, handle, selectedSchema)
	default:
		return nil, fmt.Errorf("unsupported engine %q", engine)
	}
}

// ListTables returns table names for sqlite, mysql, or postgres (across all non-system schemas for postgres).
func (m *Manager) ListTables(conn store.DBConnection, password string) ([]string, error) {
	return m.ListTablesInSchema(conn, password, "")
}

// ListTablesInSchema returns table names filtered to schema on Postgres (all non-system schemas when empty).
func (m *Manager) ListTablesInSchema(conn store.DBConnection, password, schema string) ([]string, error) {
	handle, release, err := m.acquire(conn, password)
	if err != nil {
		return nil, err
	}
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	return listTablesWithHandle(ctx, handle, conn.Engine, schema)
}

func describeTableWithHandle(ctx context.Context, handle *sql.DB, engine, table string) ([]ColumnInfo, error) {
	switch strings.ToLower(engine) {
	case "sqlite":
		rows, err := handle.QueryContext(ctx, `SELECT cid, name, type, "notnull", dflt_value, pk FROM pragma_table_info(?) ORDER BY cid`, table)
		if err != nil {
			return nil, err
		}
		defer func() { _ = rows.Close() }()
		var cols []ColumnInfo
		for rows.Next() {
			var cid, notNull, pk int
			var name, colType string
			var dflt sql.NullString
			if err := rows.Scan(&cid, &name, &colType, &notNull, &dflt, &pk); err != nil {
				return nil, err
			}
			cols = append(cols, ColumnInfo{Name: name, Type: colType, Nullable: notNull == 0, PrimaryKey: pk > 0, Default: dflt.String})
		}
		return cols, rows.Err()
	case "postgres":
		schemaName, tblName := splitPGTable(table)
		rows, err := handle.QueryContext(ctx,
			`SELECT c.column_name, c.data_type, c.is_nullable, COALESCE(c.column_default, ''),
			        EXISTS (
			          SELECT 1 FROM information_schema.table_constraints tc
			          JOIN information_schema.key_column_usage kcu
			            ON tc.constraint_name = kcu.constraint_name
			           AND tc.table_schema = kcu.table_schema
			           AND tc.table_name = kcu.table_name
			          WHERE tc.constraint_type = 'PRIMARY KEY'
			            AND tc.table_schema = c.table_schema
			            AND tc.table_name = c.table_name
			            AND kcu.column_name = c.column_name
			        ) AS is_pk
			 FROM information_schema.columns c
			 WHERE c.table_schema = $1 AND c.table_name = $2
			 ORDER BY c.ordinal_position`, schemaName, tblName)
		if err != nil {
			return nil, err
		}
		defer func() { _ = rows.Close() }()
		var cols []ColumnInfo
		for rows.Next() {
			var name, typ, nullable, dflt string
			var isPK bool
			if err := rows.Scan(&name, &typ, &nullable, &dflt, &isPK); err != nil {
				return nil, err
			}
			cols = append(cols, ColumnInfo{Name: name, Type: typ, Nullable: nullable == "YES", PrimaryKey: isPK, Default: dflt})
		}
		return cols, rows.Err()
	case "mysql", "mariadb":
		rows, err := handle.QueryContext(ctx,
			`SELECT column_name, column_type, is_nullable, column_key, COALESCE(column_default, '')
			 FROM information_schema.columns WHERE table_schema=DATABASE() AND table_name=? ORDER BY ordinal_position`, table)
		if err != nil {
			return nil, err
		}
		defer func() { _ = rows.Close() }()
		var cols []ColumnInfo
		for rows.Next() {
			var name, typ, nullable, key, dflt string
			if err := rows.Scan(&name, &typ, &nullable, &key, &dflt); err != nil {
				return nil, err
			}
			cols = append(cols, ColumnInfo{Name: name, Type: typ, Nullable: nullable == "YES", PrimaryKey: key == "PRI", Default: dflt})
		}
		return cols, rows.Err()
	case "mssql":
		return describeMSSQLTable(ctx, handle, table)
	default:
		return nil, fmt.Errorf("unsupported engine %q", engine)
	}
}

// DescribeTable returns column definitions for one table.
func (m *Manager) DescribeTable(conn store.DBConnection, password, table string) ([]ColumnInfo, error) {
	handle, release, err := m.acquire(conn, password)
	if err != nil {
		return nil, err
	}
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	return describeTableWithHandle(ctx, handle, conn.Engine, table)
}

func loadSchemaMapWithHandle(ctx context.Context, handle *sql.DB, engine string) (map[string][]ColumnInfo, error) {
	switch strings.ToLower(engine) {
	case "mysql", "mariadb":
		rows, err := handle.QueryContext(ctx,
			`SELECT table_name, column_name, column_type, is_nullable, column_key, COALESCE(column_default, '')
			 FROM information_schema.columns
			 WHERE table_schema = DATABASE()
			 ORDER BY table_name, ordinal_position`)
		if err != nil {
			return nil, err
		}
		defer func() { _ = rows.Close() }()
		res := make(map[string][]ColumnInfo)
		for rows.Next() {
			var tbl, name, typ, nullable, key, dflt string
			if err := rows.Scan(&tbl, &name, &typ, &nullable, &key, &dflt); err != nil {
				return nil, err
			}
			res[tbl] = append(res[tbl], ColumnInfo{Name: name, Type: typ, Nullable: nullable == "YES", PrimaryKey: key == "PRI", Default: dflt})
		}
		return res, rows.Err()
	case "postgres":
		q := fmt.Sprintf(
			`SELECT c.table_schema, c.table_name, c.column_name, c.data_type, c.is_nullable, COALESCE(c.column_default, ''),
			        (pk.column_name IS NOT NULL) AS is_pk
			 FROM information_schema.columns c
			 LEFT JOIN (
			   SELECT DISTINCT kcu.table_schema, kcu.table_name, kcu.column_name
			   FROM information_schema.table_constraints tc
			   JOIN information_schema.key_column_usage kcu
			     ON tc.constraint_name = kcu.constraint_name
			    AND tc.table_schema = kcu.table_schema
			    AND tc.table_name = kcu.table_name
			   WHERE tc.constraint_type = 'PRIMARY KEY'
			     AND tc.table_schema %s
			 ) pk
			   ON pk.table_schema = c.table_schema
			  AND pk.table_name = c.table_name
			  AND pk.column_name = c.column_name
			 WHERE c.table_schema %s
			 ORDER BY CASE WHEN c.table_schema = 'public' THEN 0 ELSE 1 END, c.table_schema, c.table_name, c.ordinal_position`,
			fmt.Sprintf(pgUserSchemaFilter, "tc.table_schema", "tc.table_schema"),
			fmt.Sprintf(pgUserSchemaFilter, "c.table_schema", "c.table_schema"),
		)
		rows, err := handle.QueryContext(ctx, q)
		if err != nil {
			return nil, err
		}
		defer func() { _ = rows.Close() }()
		res := make(map[string][]ColumnInfo)
		for rows.Next() {
			var schemaName, tbl, name, typ, nullable, dflt string
			var isPK bool
			if err := rows.Scan(&schemaName, &tbl, &name, &typ, &nullable, &dflt, &isPK); err != nil {
				return nil, err
			}
			key := formatPGQualifiedTable(schemaName, tbl)
			res[key] = append(res[key], ColumnInfo{Name: name, Type: typ, Nullable: nullable == "YES", PrimaryKey: isPK, Default: dflt})
		}
		return res, rows.Err()
	}

	tables, err := listTablesWithHandle(ctx, handle, engine)
	if err != nil {
		return nil, err
	}
	res := make(map[string][]ColumnInfo, len(tables))
	for _, tbl := range tables {
		cols, err := describeTableWithHandle(ctx, handle, engine, tbl)
		if err != nil {
			return nil, err
		}
		res[tbl] = cols
	}
	return res, nil
}

// LoadSchemaMap fetches every table and its columns (used by Schema Diff).
func (m *Manager) LoadSchemaMap(conn store.DBConnection, password string) (map[string][]ColumnInfo, error) {
	handle, release, err := m.acquire(conn, password)
	if err != nil {
		return nil, err
	}
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return loadSchemaMapWithHandle(ctx, handle, conn.Engine)
}

// PreviewTable selects a paginated slice of rows from table using strict identifier quoting.
func (m *Manager) PreviewTable(conn store.DBConnection, password, table string, limit, offset int) (QueryResult, error) {
	qTbl, err := quoteTableIdent(conn.Engine, table)
	if err != nil {
		return QueryResult{}, err
	}
	if limit <= 0 {
		limit = defaultQueryLimit
	} else if limit > maxQueryLimit {
		limit = maxQueryLimit
	}
	if offset < 0 {
		offset = 0
	}
	var stmt string
	if isMSSQL(conn.Engine) {
		stmt = fmt.Sprintf("SELECT * FROM %s ORDER BY (SELECT NULL) OFFSET %d ROWS FETCH NEXT %d ROWS ONLY", qTbl, offset, limit)
	} else {
		stmt = fmt.Sprintf("SELECT * FROM %s LIMIT %d OFFSET %d", qTbl, limit, offset)
	}
	return m.RunQuery("", conn, password, stmt, true, limit, offset)
}
