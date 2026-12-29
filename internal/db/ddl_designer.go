package db

import (
	"context"
	"database/sql"
	"fmt"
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

func resolveAlterColName(op TableAlterOp) string {
	if n := strings.TrimSpace(op.ColumnName); n != "" {
		return n
	}
	return strings.TrimSpace(op.Column.Name)
}

// BuildTableAlterBatchSQL generates a slice of dialect-aware DDL statements for a batch
// of alteration ops, supporting all BuildAlterTableSQL kinds plus set_table_comment,
// rename_table, drop_fk, alter_column_default, and alter_column_nullability.
func BuildTableAlterBatchSQL(engine, table string, ops []TableAlterOp) ([]string, error) {
	eng, err := normalizeDDLEngine(engine)
	if err != nil {
		return nil, err
	}
	curTable := strings.TrimSpace(table)
	if _, err := quoteTableIdent(eng, curTable); err != nil {
		return nil, err
	}
	if len(ops) == 0 {
		return []string{}, nil
	}

	stmts := make([]string, 0, len(ops))
	for _, op := range ops {
		kind := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(op.Kind)), "_", "")
		qTbl, err := quoteTableIdent(eng, curTable)
		if err != nil {
			return nil, err
		}
		switch kind {
		case "settablecomment":
			if strings.IndexByte(op.TableComment, 0) >= 0 {
				return nil, fmt.Errorf("table comment contains NUL byte")
			}
			switch eng {
			case "mysql", "mariadb":
				stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s COMMENT = %s;", qTbl, quoteSQLString("mysql", op.TableComment)))
			case "postgres":
				stmts = append(stmts, fmt.Sprintf("COMMENT ON TABLE %s IS %s;", qTbl, quoteSQLString("postgres", op.TableComment)))
			case "mssql":
				schemaName, tblName := splitMSSQLTable(curTable)
				valLit := quoteSQLString("mssql", op.TableComment)
				schLit := quoteSQLString("mssql", schemaName)
				tblLit := quoteSQLString("mssql", tblName)
				stmts = append(stmts, fmt.Sprintf(
					"IF EXISTS (SELECT 1 FROM fn_listextendedproperty(N'MS_Description', N'SCHEMA', N%s, N'TABLE', N%s, DEFAULT, DEFAULT)) EXEC sp_updateextendedproperty @name = N'MS_Description', @value = N%s, @level0type = N'SCHEMA', @level0name = N%s, @level1type = N'TABLE', @level1name = N%s ELSE EXEC sp_addextendedproperty @name = N'MS_Description', @value = N%s, @level0type = N'SCHEMA', @level0name = N%s, @level1type = N'TABLE', @level1name = N%s;",
					schLit, tblLit,
					valLit, schLit, tblLit,
					valLit, schLit, tblLit,
				))
			default:
				stmts = append(stmts, fmt.Sprintf("-- SQLite does not support table comments for %s.", qTbl))
			}

		case "renametable":
			newName := strings.TrimSpace(op.NewTableName)
			switch eng {
			case "mssql":
				if _, nerr := quoteIdent(eng, newName); nerr != nil {
					return nil, nerr
				}
				rawCur := curTable
				if !strings.Contains(rawCur, ".") {
					rawCur = "dbo." + rawCur
				}
				stmts = append(stmts, fmt.Sprintf("EXEC sp_rename N%s, N%s;", quoteSQLString("mssql", rawCur), quoteSQLString("mssql", newName)))
				if sch, _, hasSchema := strings.Cut(curTable, "."); hasSchema {
					curTable = sch + "." + newName
				} else {
					curTable = newName
				}
			case "postgres", "sqlite":
				qNew, nerr := quoteIdent(eng, newName)
				if nerr != nil {
					return nil, nerr
				}
				stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s RENAME TO %s;", qTbl, qNew))
				if sch, _, hasSchema := strings.Cut(curTable, "."); eng == "postgres" && hasSchema {
					curTable = sch + "." + newName
				} else {
					curTable = newName
				}
			default:
				qNew, nerr := quoteTableIdent(eng, newName)
				if nerr != nil {
					return nil, nerr
				}
				stmts = append(stmts, fmt.Sprintf("RENAME TABLE %s TO %s;", qTbl, qNew))
				curTable = newName
			}

		case "dropfk", "dropforeignkey":
			qCon, cerr := quoteIdent(eng, strings.TrimSpace(op.ConstraintName))
			if cerr != nil {
				return nil, cerr
			}
			switch eng {
			case "mysql", "mariadb":
				stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s DROP FOREIGN KEY %s;", qTbl, qCon))
			case "postgres", "mssql":
				stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s DROP CONSTRAINT %s;", qTbl, qCon))
			default:
				stmts = append(stmts, fmt.Sprintf("-- SQLite cannot drop foreign keys via ALTER TABLE.\n-- Recreate %s without constraint %s inside a transaction.", qTbl, qCon))
			}

		case "altercolumndefault":
			qCol, cerr := quoteIdent(eng, resolveAlterColName(op))
			if cerr != nil {
				return nil, cerr
			}
			rawDef := strings.TrimSpace(op.DefaultValue)
			if rawDef == "" {
				rawDef = strings.TrimSpace(op.Column.Default)
			}
			defExpr, derr := validateDefaultExpr(rawDef)
			if derr != nil {
				return nil, derr
			}
			switch eng {
			case "sqlite":
				stmts = append(stmts, fmt.Sprintf("-- SQLite does not support ALTER COLUMN DEFAULT directly.\n-- Recreate %s to change default on %s.", qTbl, qCol))
			case "mssql":
				if defExpr == "" {
					if cName := strings.TrimSpace(op.ConstraintName); cName != "" {
						qCon, cerr := quoteIdent(eng, cName)
						if cerr != nil {
							return nil, cerr
						}
						stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s DROP CONSTRAINT %s;", qTbl, qCon))
					} else {
						schemaName, tblName := splitMSSQLTable(curTable)
						stmts = append(stmts, fmt.Sprintf(
							"DECLARE @df nvarchar(128); SELECT @df = dc.name FROM sys.default_constraints dc JOIN sys.columns c ON dc.parent_object_id = c.object_id AND dc.parent_column_id = c.column_id WHERE dc.parent_object_id = OBJECT_ID(N%s) AND c.name = N%s; IF @df IS NOT NULL EXEC(N'ALTER TABLE %s DROP CONSTRAINT ' + QUOTENAME(@df));",
							quoteSQLString("mssql", schemaName+"."+tblName),
							quoteSQLString("mssql", resolveAlterColName(op)),
							qTbl,
						))
					}
				} else if cName := strings.TrimSpace(op.ConstraintName); cName != "" {
					qCon, cerr := quoteIdent(eng, cName)
					if cerr != nil {
						return nil, cerr
					}
					stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s ADD CONSTRAINT %s DEFAULT %s FOR %s;", qTbl, qCon, defExpr, qCol))
				} else {
					stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s ADD DEFAULT %s FOR %s;", qTbl, defExpr, qCol))
				}
			default:
				if defExpr == "" {
					stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s ALTER COLUMN %s DROP DEFAULT;", qTbl, qCol))
				} else {
					stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s ALTER COLUMN %s SET DEFAULT %s;", qTbl, qCol, defExpr))
				}
			}

		case "altercolumnnullability":
			qCol, cerr := quoteIdent(eng, resolveAlterColName(op))
			if cerr != nil {
				return nil, cerr
			}
			nullable := op.Column.Nullable
			if op.Nullable != nil {
				nullable = *op.Nullable
			}
			switch eng {
			case "postgres":
				act := "SET NOT NULL"
				if nullable {
					act = "DROP NOT NULL"
				}
				stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s ALTER COLUMN %s %s;", qTbl, qCol, act))
			case "mysql", "mariadb":
				rawType := strings.TrimSpace(op.NewType)
				if rawType == "" {
					rawType = strings.TrimSpace(op.Column.Type)
				}
				colType, terr := validateColumnType(rawType)
				if terr != nil {
					return nil, fmt.Errorf("MySQL alter_column_nullability requires column type: %w", terr)
				}
				nullKw := "NOT NULL"
				if nullable {
					nullKw = "NULL"
				}
				stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s MODIFY COLUMN %s %s %s;", qTbl, qCol, colType, nullKw))
			case "mssql":
				rawType := strings.TrimSpace(op.NewType)
				if rawType == "" {
					rawType = strings.TrimSpace(op.Column.Type)
				}
				colType, terr := validateColumnType(rawType)
				if terr != nil {
					return nil, fmt.Errorf("MSSQL alter_column_nullability requires column type: %w", terr)
				}
				nullKw := "NOT NULL"
				if nullable {
					nullKw = "NULL"
				}
				stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s ALTER COLUMN %s %s %s;", qTbl, qCol, colType, nullKw))
			default:
				stmts = append(stmts, fmt.Sprintf("-- SQLite does not support ALTER COLUMN nullability directly.\n-- Recreate %s to change nullability on %s.", qTbl, qCol))
			}

		default:
			stmt, berr := BuildAlterTableSQL(eng, curTable, op)
			if berr != nil {
				return nil, berr
			}
			stmts = append(stmts, stmt)
		}
	}
	return stmts, nil
}

// ApplyTableDDL executes DDL statements sequentially against the target database.
// Refuses on read-only connections and rejects empty statements. Wraps execution in a
// transaction for Postgres and SQLite.
func (m *Manager) ApplyTableDDL(ctx context.Context, conn store.DBConnection, password, database string, statements []string) error {
	if conn.ReadOnly {
		return fmt.Errorf("connection %q is read-only", conn.Label)
	}
	eng, err := normalizeDDLEngine(conn.Engine)
	if err != nil {
		return err
	}
	if len(statements) == 0 {
		return fmt.Errorf("no DDL statements provided")
	}
	cleaned := make([]string, len(statements))
	for i, s := range statements {
		trimmed := strings.TrimSpace(s)
		if trimmed == "" {
			return fmt.Errorf("DDL statement %d is empty", i+1)
		}
		cleaned[i] = trimmed
	}

	conn = WithDatabase(conn, database)
	handle, release, err := m.acquire(conn, password)
	if err != nil {
		return scrubErrSecret(err, password)
	}
	defer release()

	ctx, cancel := ensureDBCtx(ctx, 30*time.Second)
	defer cancel()

	if eng == "postgres" || eng == "sqlite" || eng == "mssql" {
		tx, err := handle.BeginTx(ctx, nil)
		if err != nil {
			return scrubErrSecret(err, password)
		}
		for i, stmt := range cleaned {
			if _, err := tx.ExecContext(ctx, stmt); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("DDL statement %d failed: %w", i+1, scrubErrSecret(err, password))
			}
		}
		return scrubErrSecret(tx.Commit(), password)
	}
	for i, stmt := range cleaned {
		if _, err := handle.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("DDL statement %d failed: %w", i+1, scrubErrSecret(err, password))
		}
	}
	return nil
}

// MaintainTables executes an allowlisted maintenance operation (analyze, optimize, check,
// truncate, drop) against one or more strictly quoted tables and returns the executed SQL.
func (m *Manager) MaintainTables(ctx context.Context, conn store.DBConnection, password, database string, tables []string, op string) ([]string, error) {
	eng, err := normalizeDDLEngine(conn.Engine)
	if err != nil {
		return nil, err
	}
	normOp := strings.ToLower(strings.TrimSpace(op))
	switch normOp {
	case "analyze", "optimize", "check", "truncate", "drop":
	default:
		return nil, fmt.Errorf("unsupported table maintenance op %q", op)
	}
	if conn.ReadOnly && (normOp == "truncate" || normOp == "drop" || normOp == "optimize") {
		return nil, fmt.Errorf("connection %q is read-only: %s is not allowed", conn.Label, normOp)
	}
	if len(tables) == 0 {
		return nil, fmt.Errorf("at least one table is required")
	}

	stmts := make([]string, 0, len(tables))
	for _, t := range tables {
		qTbl, qerr := quoteTableIdent(eng, strings.TrimSpace(t))
		if qerr != nil {
			return nil, qerr
		}
		switch normOp {
		case "analyze":
			if isMySQLFamily(eng) {
				stmts = append(stmts, "ANALYZE TABLE "+qTbl+";")
			} else if eng == "mssql" {
				stmts = append(stmts, "UPDATE STATISTICS "+qTbl+";")
			} else {
				stmts = append(stmts, "ANALYZE "+qTbl+";")
			}
		case "optimize":
			if isMySQLFamily(eng) {
				stmts = append(stmts, "OPTIMIZE TABLE "+qTbl+";")
			} else if eng == "postgres" {
				stmts = append(stmts, "VACUUM ANALYZE "+qTbl+";")
			} else if eng == "mssql" {
				stmts = append(stmts, "ALTER INDEX ALL ON "+qTbl+" REORGANIZE;")
			} else {
				return nil, fmt.Errorf("SQLite does not support per-table optimize; use VACUUM on the database")
			}
		case "check":
			if isMySQLFamily(eng) {
				stmts = append(stmts, "CHECK TABLE "+qTbl+";")
			} else if eng == "mssql" {
				stmts = append(stmts, fmt.Sprintf("DBCC CHECKTABLE (N%s);", quoteSQLString("mssql", strings.TrimSpace(t))))
			} else if eng == "sqlite" {
				stmts = append(stmts, "PRAGMA integrity_check;")
			} else {
				return nil, fmt.Errorf("postgres does not support per-table CHECK TABLE")
			}
		case "truncate":
			if eng == "sqlite" {
				stmts = append(stmts, "DELETE FROM "+qTbl+";")
			} else {
				stmts = append(stmts, "TRUNCATE TABLE "+qTbl+";")
			}
		case "drop":
			stmts = append(stmts, "DROP TABLE "+qTbl+";")
		}
	}
	if eng == "sqlite" && normOp == "check" && len(stmts) > 1 {
		stmts = stmts[:1]
	}

	conn = WithDatabase(conn, database)
	handle, release, err := m.acquire(conn, password)
	if err != nil {
		return nil, scrubErrSecret(err, password)
	}
	defer release()

	ctx, cancel := ensureDBCtx(ctx, 30*time.Second)
	defer cancel()

	executed := make([]string, 0, len(stmts))
	for _, stmt := range stmts {
		if _, err := handle.ExecContext(ctx, stmt); err != nil {
			return executed, scrubErrSecret(err, password)
		}
		executed = append(executed, stmt)
	}
	return executed, nil
}
