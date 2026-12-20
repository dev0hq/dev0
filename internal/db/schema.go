package db

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/store"
)

func listTablesWithHandle(ctx context.Context, handle *sql.DB, engine string) ([]string, error) {
	var q string
	switch strings.ToLower(engine) {
	case "sqlite":
		q = `SELECT name FROM sqlite_master WHERE type IN ('table','view') AND name NOT LIKE 'sqlite_%' ORDER BY name`
	case "mysql":
		q = `SHOW TABLES`
	case "postgres":
		q = `SELECT table_name FROM information_schema.tables WHERE table_schema = 'public' ORDER BY table_name`
	default:
		return nil, fmt.Errorf("unsupported engine %q", engine)
	}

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

// ListTables returns table names for sqlite, mysql, or postgres.
func (m *Manager) ListTables(conn store.DBConnection, password string) ([]string, error) {
	handle, release, err := m.acquire(conn, password)
	if err != nil {
		return nil, err
	}
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	return listTablesWithHandle(ctx, handle, conn.Engine)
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
			 WHERE c.table_schema='public' AND c.table_name=$1
			 ORDER BY c.ordinal_position`, table)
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
	case "mysql":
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
	case "mysql":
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
		rows, err := handle.QueryContext(ctx,
			`SELECT c.table_name, c.column_name, c.data_type, c.is_nullable, COALESCE(c.column_default, ''),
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
			     AND tc.table_schema = 'public'
			 ) pk
			   ON pk.table_schema = c.table_schema
			  AND pk.table_name = c.table_name
			  AND pk.column_name = c.column_name
			 WHERE c.table_schema = 'public'
			 ORDER BY c.table_name, c.ordinal_position`)
		if err != nil {
			return nil, err
		}
		defer func() { _ = rows.Close() }()
		res := make(map[string][]ColumnInfo)
		for rows.Next() {
			var tbl, name, typ, nullable, dflt string
			var isPK bool
			if err := rows.Scan(&tbl, &name, &typ, &nullable, &dflt, &isPK); err != nil {
				return nil, err
			}
			res[tbl] = append(res[tbl], ColumnInfo{Name: name, Type: typ, Nullable: nullable == "YES", PrimaryKey: isPK, Default: dflt})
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
	qTbl, err := quoteIdent(conn.Engine, table)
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
	stmt := fmt.Sprintf("SELECT * FROM %s LIMIT %d OFFSET %d", qTbl, limit, offset)
	return m.RunQuery("", conn, password, stmt, true, limit, offset)
}
