package db

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/store"
)

// ColumnDetail holds extended per-column metadata for visual table design.
type ColumnDetail struct {
	Name          string `json:"name"`
	Type          string `json:"type"`
	Nullable      bool   `json:"nullable"`
	PrimaryKey    bool   `json:"primaryKey"`
	AutoIncrement bool   `json:"autoIncrement,omitempty"`
	Unique        bool   `json:"unique,omitempty"`
	Default       string `json:"default,omitempty"`
	Extra         string `json:"extra,omitempty"`
	Collation     string `json:"collation,omitempty"`
	Comment       string `json:"comment,omitempty"`
}

// TableFullSchema aggregates complete table structure for the visual DDL designer.
type TableFullSchema struct {
	Engine        string           `json:"engine"`
	Database      string           `json:"database,omitempty"`
	Table         string           `json:"table"`
	CreateSQL     string           `json:"createSql"`
	TableEngine   string           `json:"tableEngine,omitempty"`
	Collation     string           `json:"collation,omitempty"`
	Comment       string           `json:"comment,omitempty"`
	AutoIncrement string           `json:"autoIncrement,omitempty"`
	Columns       []ColumnDetail   `json:"columns"`
	Indexes       []IndexInfo      `json:"indexes"`
	ForeignKeys   []ForeignKeyEdge `json:"foreignKeys"`
	Triggers      []DBObjectInfo   `json:"triggers"`
}

// GetTableFullSchema returns full structural metadata (columns, indexes, foreign keys,
// triggers, and table properties) for one table across SQLite, MySQL, and Postgres.
func (m *Manager) GetTableFullSchema(ctx context.Context, conn store.DBConnection, password, database, table string) (TableFullSchema, error) {
	conn = WithDatabase(conn, database)
	eng, err := normalizeDDLEngine(conn.Engine)
	if err != nil {
		return TableFullSchema{}, err
	}
	trimmedTable := strings.TrimSpace(table)
	if _, err := quoteTableIdent(eng, trimmedTable); err != nil {
		return TableFullSchema{}, err
	}
	handle, release, err := m.acquire(conn, password)
	if err != nil {
		return TableFullSchema{}, scrubErrSecret(err, password)
	}
	defer release()

	ctx, cancel := ensureDBCtx(ctx, 15*time.Second)
	defer cancel()

	out, err := getTableFullSchemaWithHandle(ctx, handle, eng, conn.DatabaseName, trimmedTable)
	if err != nil {
		return TableFullSchema{}, scrubErrSecret(err, password)
	}
	return out, nil
}

func getTableFullSchemaWithHandle(ctx context.Context, handle *sql.DB, eng, database, table string) (TableFullSchema, error) {
	ddl, err := getTableDDLWithHandle(ctx, handle, eng, table)
	if err != nil {
		return TableFullSchema{}, err
	}
	out := TableFullSchema{
		Engine: eng, Database: database, Table: table, CreateSQL: ddl.CreateSQL,
		Columns: make([]ColumnDetail, 0), Indexes: ddl.Indexes,
		ForeignKeys: make([]ForeignKeyEdge, 0), Triggers: make([]DBObjectInfo, 0),
	}
	if out.Indexes == nil {
		out.Indexes = make([]IndexInfo, 0)
	}
	switch eng {
	case "sqlite":
		err = populateSQLiteFullSchema(ctx, handle, table, &out)
	case "mysql", "mariadb":
		err = populateMySQLFullSchema(ctx, handle, table, &out)
	case "postgres":
		err = populatePostgresFullSchema(ctx, handle, table, &out)
	case "mssql":
		err = populateMSSQLFullSchema(ctx, handle, table, &out)
	}
	if err != nil {
		return TableFullSchema{}, err
	}
	return out, nil
}

func singleColUniqueSet(indexes []IndexInfo) map[string]bool {
	set := make(map[string]bool)
	for _, idx := range indexes {
		if idx.Unique && len(idx.Columns) == 1 {
			set[strings.ToLower(idx.Columns[0])] = true
		}
	}
	return set
}

func scanRows(ctx context.Context, handle *sql.DB, query string, args []any, optional bool, fn func(*sql.Rows) error) error {
	rows, err := handle.QueryContext(ctx, query, args...)
	if err != nil {
		if optional && isPermissionErr(err) {
			return nil
		}
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		if err := fn(rows); err != nil {
			return err
		}
	}
	if err := rows.Err(); err != nil {
		if optional && isPermissionErr(err) {
			return nil
		}
		return err
	}
	return nil
}

func populateSQLiteFullSchema(ctx context.Context, handle *sql.DB, table string, out *TableFullSchema) error {
	uniqueCols := singleColUniqueSet(out.Indexes)
	hasAutoInc := strings.Contains(strings.ToUpper(out.CreateSQL), "AUTOINCREMENT")
	if err := scanRows(ctx, handle, `SELECT name, type, "notnull", dflt_value, pk FROM pragma_table_info(?) ORDER BY cid`, []any{table}, false, func(r *sql.Rows) error {
		var name, colType string
		var notNull, pk int
		var dflt sql.NullString
		if err := r.Scan(&name, &colType, &notNull, &dflt, &pk); err != nil {
			return err
		}
		autoInc := pk > 0 && strings.EqualFold(strings.TrimSpace(colType), "INTEGER") && hasAutoInc
		extra := ""
		if autoInc {
			extra = "AUTOINCREMENT"
		}
		out.Columns = append(out.Columns, ColumnDetail{
			Name: name, Type: colType, Nullable: notNull == 0, PrimaryKey: pk > 0,
			AutoIncrement: autoInc, Unique: uniqueCols[strings.ToLower(name)], Default: dflt.String, Extra: extra,
		})
		return nil
	}); err != nil {
		return err
	}
	if err := scanRows(ctx, handle, `SELECT "table", "from", "to" FROM pragma_foreign_key_list(?) ORDER BY id, seq`, []any{table}, false, func(r *sql.Rows) error {
		var toTable, fromCol, toCol string
		if err := r.Scan(&toTable, &fromCol, &toCol); err != nil {
			return err
		}
		out.ForeignKeys = append(out.ForeignKeys, ForeignKeyEdge{FromTable: table, FromColumn: fromCol, ToTable: toTable, ToColumn: toCol})
		return nil
	}); err != nil {
		return err
	}
	return scanRows(ctx, handle, `SELECT name FROM sqlite_master WHERE type = 'trigger' AND tbl_name = ? ORDER BY name`, []any{table}, false, func(r *sql.Rows) error {
		var name string
		if err := r.Scan(&name); err != nil {
			return err
		}
		out.Triggers = append(out.Triggers, DBObjectInfo{Name: name, Kind: "trigger", SubType: "ON " + table})
		return nil
	})
}

func populateMySQLFullSchema(ctx context.Context, handle *sql.DB, table string, out *TableFullSchema) error {
	_ = handle.QueryRowContext(ctx, `
		SELECT COALESCE(ENGINE, ''), COALESCE(TABLE_COLLATION, ''), COALESCE(TABLE_COMMENT, ''), COALESCE(CAST(AUTO_INCREMENT AS CHAR), '')
		FROM information_schema.TABLES WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ?`, table,
	).Scan(&out.TableEngine, &out.Collation, &out.Comment, &out.AutoIncrement)

	if err := scanRows(ctx, handle, `
		SELECT COLUMN_NAME, COLUMN_TYPE, IS_NULLABLE, COLUMN_KEY, COALESCE(COLUMN_DEFAULT, ''),
		       COALESCE(EXTRA, ''), COALESCE(COLLATION_NAME, ''), COALESCE(COLUMN_COMMENT, '')
		FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ? ORDER BY ORDINAL_POSITION`,
		[]any{table}, false, func(r *sql.Rows) error {
			var col ColumnDetail
			var nullable, key string
			if err := r.Scan(&col.Name, &col.Type, &nullable, &key, &col.Default, &col.Extra, &col.Collation, &col.Comment); err != nil {
				return err
			}
			col.Nullable = strings.EqualFold(nullable, "YES")
			col.PrimaryKey = key == "PRI"
			col.Unique = key == "UNI"
			col.AutoIncrement = strings.Contains(strings.ToLower(col.Extra), "auto_increment")
			out.Columns = append(out.Columns, col)
			return nil
		}); err != nil {
		return err
	}
	if err := scanRows(ctx, handle, `
		SELECT COLUMN_NAME, REFERENCED_TABLE_NAME, REFERENCED_COLUMN_NAME
		FROM information_schema.KEY_COLUMN_USAGE
		WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ? AND REFERENCED_TABLE_NAME IS NOT NULL
		ORDER BY CONSTRAINT_NAME, ORDINAL_POSITION`,
		[]any{table}, true, func(r *sql.Rows) error {
			var fromCol, toTable, toCol string
			if err := r.Scan(&fromCol, &toTable, &toCol); err != nil {
				return err
			}
			out.ForeignKeys = append(out.ForeignKeys, ForeignKeyEdge{FromTable: table, FromColumn: fromCol, ToTable: toTable, ToColumn: toCol})
			return nil
		}); err != nil {
		return err
	}
	return scanRows(ctx, handle, `
		SELECT TRIGGER_NAME, COALESCE(ACTION_TIMING, ''), COALESCE(EVENT_MANIPULATION, '')
		FROM information_schema.TRIGGERS WHERE TRIGGER_SCHEMA = DATABASE() AND EVENT_OBJECT_TABLE = ? ORDER BY TRIGGER_NAME`,
		[]any{table}, true, func(r *sql.Rows) error {
			var name, timing, event string
			if err := r.Scan(&name, &timing, &event); err != nil {
				return err
			}
			out.Triggers = append(out.Triggers, DBObjectInfo{Name: name, Kind: "trigger", SubType: strings.TrimSpace(timing + " " + event + " ON " + table)})
			return nil
		})
}

func populatePostgresFullSchema(ctx context.Context, handle *sql.DB, table string, out *TableFullSchema) error {
	schemaName, tblName := splitPGTable(table)
	uniqueCols := singleColUniqueSet(out.Indexes)
	args := []any{schemaName, tblName}

	_ = handle.QueryRowContext(ctx, `
		SELECT COALESCE(obj_description(c.oid, 'pg_class'), '')
		FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = $1 AND c.relname = $2`, schemaName, tblName).Scan(&out.Comment)

	if err := scanRows(ctx, handle, `
		SELECT c.column_name, c.data_type, c.is_nullable, COALESCE(c.column_default, ''),
		       COALESCE(c.collation_name, ''), COALESCE(c.is_identity, 'NO'),
		       COALESCE(pg_catalog.col_description(cl.oid, c.ordinal_position), ''),
		       EXISTS (
		         SELECT 1 FROM information_schema.table_constraints tc
		         JOIN information_schema.key_column_usage kcu
		           ON tc.constraint_name = kcu.constraint_name AND tc.table_schema = kcu.table_schema AND tc.table_name = kcu.table_name
		         WHERE tc.constraint_type = 'PRIMARY KEY' AND tc.table_schema = c.table_schema
		           AND tc.table_name = c.table_name AND kcu.column_name = c.column_name
		       ) AS is_pk
		FROM information_schema.columns c
		JOIN pg_namespace n ON n.nspname = c.table_schema
		JOIN pg_class cl ON cl.relnamespace = n.oid AND cl.relname = c.table_name
		WHERE c.table_schema = $1 AND c.table_name = $2 ORDER BY c.ordinal_position`,
		args, false, func(r *sql.Rows) error {
			var col ColumnDetail
			var nullable, isIdentity string
			if err := r.Scan(&col.Name, &col.Type, &nullable, &col.Default, &col.Collation, &isIdentity, &col.Comment, &col.PrimaryKey); err != nil {
				return err
			}
			col.Nullable = strings.EqualFold(nullable, "YES")
			col.Unique = uniqueCols[strings.ToLower(col.Name)]
			col.AutoIncrement = strings.EqualFold(isIdentity, "YES") || strings.Contains(strings.ToLower(col.Default), "nextval(")
			if col.AutoIncrement {
				col.Extra = "identity/sequence"
			}
			out.Columns = append(out.Columns, col)
			return nil
		}); err != nil {
		return err
	}
	if err := scanRows(ctx, handle, `
		SELECT kcu.column_name, ccu.table_schema, ccu.table_name, ccu.column_name
		FROM information_schema.table_constraints tc
		JOIN information_schema.key_column_usage kcu
		  ON tc.constraint_name = kcu.constraint_name AND tc.table_schema = kcu.table_schema AND tc.table_name = kcu.table_name
		JOIN information_schema.constraint_column_usage ccu
		  ON ccu.constraint_name = tc.constraint_name AND tc.constraint_schema = ccu.constraint_schema
		WHERE tc.constraint_type = 'FOREIGN KEY' AND tc.table_schema = $1 AND tc.table_name = $2
		ORDER BY tc.constraint_name, kcu.ordinal_position`,
		args, true, func(r *sql.Rows) error {
			var fromCol, toSchema, toTbl, toCol string
			if err := r.Scan(&fromCol, &toSchema, &toTbl, &toCol); err != nil {
				return err
			}
			out.ForeignKeys = append(out.ForeignKeys, ForeignKeyEdge{
				FromTable: table, FromColumn: fromCol, ToTable: formatPGQualifiedTable(toSchema, toTbl), ToColumn: toCol,
			})
			return nil
		}); err != nil {
		return err
	}
	return scanRows(ctx, handle, `
		SELECT t.tgname, COALESCE(obj_description(t.oid, 'pg_trigger'), '')
		FROM pg_trigger t JOIN pg_class c ON c.oid = t.tgrelid JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE NOT t.tgisinternal AND n.nspname = $1 AND c.relname = $2 ORDER BY t.tgname`,
		args, true, func(r *sql.Rows) error {
			var name, comment string
			if err := r.Scan(&name, &comment); err != nil {
				return err
			}
			out.Triggers = append(out.Triggers, DBObjectInfo{Name: name, Schema: schemaName, Kind: "trigger", SubType: "ON " + tblName, Comment: comment})
			return nil
		})
}

func populateMSSQLFullSchema(ctx context.Context, handle *sql.DB, table string, out *TableFullSchema) error {
	schemaName, tblName := splitMSSQLTable(table)
	uniqueCols := singleColUniqueSet(out.Indexes)
	cols, err := describeMSSQLTable(ctx, handle, table)
	if err != nil {
		return err
	}
	for _, c := range cols {
		out.Columns = append(out.Columns, ColumnDetail{
			Name: c.Name, Type: c.Type, Nullable: c.Nullable, PrimaryKey: c.PrimaryKey,
			Unique: uniqueCols[strings.ToLower(c.Name)], Default: c.Default,
		})
	}
	fks, _ := listForeignKeysWithHandle(ctx, handle, "mssql", []string{table})
	for _, fk := range fks {
		if strings.EqualFold(fk.FromTable, formatMSSQLQualifiedTable(schemaName, tblName)) || strings.EqualFold(fk.FromTable, table) {
			out.ForeignKeys = append(out.ForeignKeys, fk)
		}
	}
	return scanRows(ctx, handle, `
		SELECT t.name FROM sys.triggers t
		JOIN sys.tables tbl ON tbl.object_id = t.parent_id
		JOIN sys.schemas s ON s.schema_id = tbl.schema_id
		WHERE s.name = @p1 AND tbl.name = @p2 AND t.is_ms_shipped = 0 ORDER BY t.name`,
		[]any{schemaName, tblName}, true, func(r *sql.Rows) error {
			var name string
			if err := r.Scan(&name); err != nil {
				return err
			}
			out.Triggers = append(out.Triggers, DBObjectInfo{Name: name, Schema: schemaName, Kind: "trigger", SubType: "ON " + tblName})
			return nil
		})
}
