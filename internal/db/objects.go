package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/store"
)

// DBObjectInfo describes a database object (table, view, trigger, routine, or event).
type DBObjectInfo struct {
	Name          string `json:"name"`
	Schema        string `json:"schema,omitempty"`
	Kind          string `json:"kind"` // table | view | trigger | routine | event
	RowCountEst   int64  `json:"rowCountEst"`
	DataBytes     int64  `json:"dataBytes"`
	IndexBytes    int64  `json:"indexBytes"`
	Engine        string `json:"engine,omitempty"`
	Collation     string `json:"collation,omitempty"`
	AutoIncrement string `json:"autoIncrement,omitempty"`
	UpdatedAt     string `json:"updatedAt,omitempty"`
	Comment       string `json:"comment,omitempty"`
	SubType       string `json:"subType,omitempty"`
}

func isPermissionErr(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, needle := range []string{
		"access denied", "permission denied", "command denied",
		"insufficient privilege", "error 1142", "error 1044", "42501",
	} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}

func scanOptionalObjects(ctx context.Context, handle *sql.DB, query string, args []any, scanRow func(*sql.Rows) (DBObjectInfo, error)) ([]DBObjectInfo, error) {
	rows, err := handle.QueryContext(ctx, query, args...)
	if err != nil {
		if isPermissionErr(err) {
			return nil, nil
		}
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []DBObjectInfo
	for rows.Next() {
		obj, serr := scanRow(rows)
		if serr != nil {
			return nil, serr
		}
		out = append(out, obj)
	}
	if err := rows.Err(); err != nil {
		if isPermissionErr(err) {
			return nil, nil
		}
		return nil, err
	}
	return out, nil
}

// ListObjects returns tables, views, triggers, routines, and events (where supported)
// for the given connection, database, and optional Postgres schema.
func (m *Manager) ListObjects(ctx context.Context, conn store.DBConnection, password, database, schema string) ([]DBObjectInfo, error) {
	conn = WithDatabase(conn, database)
	handle, release, err := m.acquire(conn, password)
	if err != nil {
		return nil, scrubErrSecret(err, password)
	}
	defer release()

	ctx, cancel := ensureDBCtx(ctx, 15*time.Second)
	defer cancel()

	out, err := listObjectsWithHandle(ctx, handle, conn.Engine, strings.TrimSpace(schema))
	if err != nil {
		return nil, scrubErrSecret(err, password)
	}
	return out, nil
}

func listObjectsWithHandle(ctx context.Context, handle *sql.DB, engine, schema string) ([]DBObjectInfo, error) {
	switch strings.ToLower(strings.TrimSpace(engine)) {
	case "mysql", "mariadb":
		return listMySQLObjects(ctx, handle)
	case "postgres":
		return listPostgresObjects(ctx, handle, schema)
	case "sqlite":
		return listSQLiteObjects(ctx, handle)
	case "mssql":
		return listMSSQLObjects(ctx, handle, schema)
	default:
		return nil, fmt.Errorf("unsupported database engine %q", engine)
	}
}

func listMSSQLObjects(ctx context.Context, handle *sql.DB, schema string) ([]DBObjectInfo, error) {
	out := make([]DBObjectInfo, 0)
	var (
		args  []any
		where string
	)
	if schema != "" {
		where = " AND s.name = @p1"
		args = []any{schema}
	}
	tblQ := `
		SELECT s.name, o.name, o.type,
		       COALESCE((SELECT SUM(p.rows) FROM sys.partitions p WHERE p.object_id = o.object_id AND p.index_id IN (0, 1)), 0)
		FROM sys.objects o
		JOIN sys.schemas s ON s.schema_id = o.schema_id
		WHERE o.type IN ('U', 'V') AND o.is_ms_shipped = 0` + where + `
		ORDER BY CASE WHEN s.name = 'dbo' THEN 0 ELSE 1 END, s.name, o.name`
	rows, err := handle.QueryContext(ctx, tblQ, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var obj DBObjectInfo
		var typ string
		if err := rows.Scan(&obj.Schema, &obj.Name, &typ, &obj.RowCountEst); err != nil {
			return nil, err
		}
		typ = strings.TrimSpace(typ)
		if typ == "V" {
			obj.Kind, obj.SubType = "view", "VIEW"
		} else {
			obj.Kind, obj.SubType = "table", "BASE TABLE"
		}
		out = append(out, obj)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	_ = rows.Close()

	trgQ := `
		SELECT s.name, t.name, OBJECT_NAME(t.parent_id)
		FROM sys.triggers t
		JOIN sys.objects o ON o.object_id = t.object_id
		JOIN sys.schemas s ON s.schema_id = o.schema_id
		WHERE t.is_ms_shipped = 0 AND t.parent_class = 1` + where + `
		ORDER BY s.name, t.name`
	triggers, err := scanOptionalObjects(ctx, handle, trgQ, args, func(r *sql.Rows) (DBObjectInfo, error) {
		var sch, name string
		var parent sql.NullString
		if err := r.Scan(&sch, &name, &parent); err != nil {
			return DBObjectInfo{}, err
		}
		sub := ""
		if parent.Valid && parent.String != "" {
			sub = "ON " + parent.String
		}
		return DBObjectInfo{Name: name, Schema: sch, Kind: "trigger", SubType: sub}, nil
	})
	if err != nil {
		return nil, err
	}
	out = append(out, triggers...)

	routQ := `
		SELECT s.name, o.name, o.type
		FROM sys.objects o
		JOIN sys.schemas s ON s.schema_id = o.schema_id
		WHERE o.type IN ('P', 'FN', 'IF', 'TF') AND o.is_ms_shipped = 0` + where + `
		ORDER BY s.name, o.name`
	routines, err := scanOptionalObjects(ctx, handle, routQ, args, func(r *sql.Rows) (DBObjectInfo, error) {
		var sch, name, typ string
		if err := r.Scan(&sch, &name, &typ); err != nil {
			return DBObjectInfo{}, err
		}
		sub := "FUNCTION"
		if strings.TrimSpace(typ) == "P" {
			sub = "PROCEDURE"
		}
		return DBObjectInfo{Name: name, Schema: sch, Kind: "routine", SubType: sub}, nil
	})
	if err != nil {
		return nil, err
	}
	return append(out, routines...), nil
}

func listMySQLObjects(ctx context.Context, handle *sql.DB) ([]DBObjectInfo, error) {
	out := make([]DBObjectInfo, 0)

	tblRows, err := handle.QueryContext(ctx, `
		SELECT TABLE_NAME, TABLE_TYPE, COALESCE(ENGINE, ''), COALESCE(TABLE_ROWS, 0),
		       COALESCE(DATA_LENGTH, 0), COALESCE(INDEX_LENGTH, 0),
		       COALESCE(CAST(AUTO_INCREMENT AS CHAR), ''), COALESCE(TABLE_COLLATION, ''),
		       COALESCE(CAST(UPDATE_TIME AS CHAR), ''), COALESCE(TABLE_COMMENT, '')
		FROM information_schema.TABLES WHERE TABLE_SCHEMA = DATABASE() ORDER BY TABLE_NAME`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tblRows.Close() }()
	for tblRows.Next() {
		var name, tableType string
		var obj DBObjectInfo
		if err := tblRows.Scan(
			&name, &tableType, &obj.Engine, &obj.RowCountEst, &obj.DataBytes,
			&obj.IndexBytes, &obj.AutoIncrement, &obj.Collation, &obj.UpdatedAt, &obj.Comment,
		); err != nil {
			return nil, err
		}
		obj.Name = name
		obj.Kind = "table"
		if strings.EqualFold(tableType, "VIEW") {
			obj.Kind = "view"
		}
		obj.SubType = tableType
		out = append(out, obj)
	}
	if err := tblRows.Err(); err != nil {
		_ = tblRows.Close()
		return nil, err
	}
	_ = tblRows.Close()

	triggers, err := scanOptionalObjects(ctx, handle,
		`SELECT TRIGGER_NAME, COALESCE(ACTION_TIMING, ''), COALESCE(EVENT_MANIPULATION, ''), COALESCE(EVENT_OBJECT_TABLE, '')
		 FROM information_schema.TRIGGERS WHERE TRIGGER_SCHEMA = DATABASE() ORDER BY TRIGGER_NAME`,
		nil, func(r *sql.Rows) (DBObjectInfo, error) {
			var name, timing, event, tbl string
			if err := r.Scan(&name, &timing, &event, &tbl); err != nil {
				return DBObjectInfo{}, err
			}
			sub := strings.TrimSpace(timing + " " + event)
			if tbl != "" {
				sub = strings.TrimSpace(sub + " ON " + tbl)
			}
			return DBObjectInfo{Name: name, Kind: "trigger", SubType: sub}, nil
		})
	if err != nil {
		return nil, err
	}
	out = append(out, triggers...)

	routines, err := scanOptionalObjects(ctx, handle,
		`SELECT ROUTINE_NAME, COALESCE(ROUTINE_TYPE, ''), COALESCE(ROUTINE_COMMENT, '')
		 FROM information_schema.ROUTINES WHERE ROUTINE_SCHEMA = DATABASE() ORDER BY ROUTINE_NAME`,
		nil, func(r *sql.Rows) (DBObjectInfo, error) {
			var name, rtype, comment string
			if err := r.Scan(&name, &rtype, &comment); err != nil {
				return DBObjectInfo{}, err
			}
			return DBObjectInfo{Name: name, Kind: "routine", SubType: rtype, Comment: comment}, nil
		})
	if err != nil {
		return nil, err
	}
	out = append(out, routines...)

	events, err := scanOptionalObjects(ctx, handle,
		`SELECT EVENT_NAME, COALESCE(EVENT_TYPE, ''), COALESCE(STATUS, ''), COALESCE(EVENT_COMMENT, '')
		 FROM information_schema.EVENTS WHERE EVENT_SCHEMA = DATABASE() ORDER BY EVENT_NAME`,
		nil, func(r *sql.Rows) (DBObjectInfo, error) {
			var name, etype, status, comment string
			if err := r.Scan(&name, &etype, &status, &comment); err != nil {
				return DBObjectInfo{}, err
			}
			sub := etype
			if status != "" {
				sub = strings.TrimSpace(sub + " (" + status + ")")
			}
			return DBObjectInfo{Name: name, Kind: "event", SubType: sub, Comment: comment}, nil
		})
	if err != nil {
		return nil, err
	}
	return append(out, events...), nil
}

func pgSchemaPredicate(schema string) (string, []any) {
	if schema != "" {
		return "n.nspname = $1", []any{schema}
	}
	return "n.nspname " + fmt.Sprintf(pgUserSchemaFilter, "n.nspname", "n.nspname"), nil
}

func listPostgresObjects(ctx context.Context, handle *sql.DB, schema string) ([]DBObjectInfo, error) {
	pred, args := pgSchemaPredicate(schema)
	out := make([]DBObjectInfo, 0)

	relQ := fmt.Sprintf(`
		SELECT n.nspname, c.relname, c.relkind::text, GREATEST(c.reltuples::bigint, 0),
		       COALESCE(pg_table_size(c.oid), 0), COALESCE(pg_indexes_size(c.oid), 0),
		       COALESCE(obj_description(c.oid, 'pg_class'), '')
		FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE c.relkind IN ('r', 'p', 'v', 'm') AND %s
		ORDER BY CASE WHEN n.nspname = 'public' THEN 0 ELSE 1 END, n.nspname, c.relname`, pred)
	relRows, err := handle.QueryContext(ctx, relQ, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = relRows.Close() }()
	for relRows.Next() {
		var obj DBObjectInfo
		var relkind string
		if err := relRows.Scan(&obj.Schema, &obj.Name, &relkind, &obj.RowCountEst, &obj.DataBytes, &obj.IndexBytes, &obj.Comment); err != nil {
			return nil, err
		}
		switch relkind {
		case "r":
			obj.Kind = "table"
		case "p":
			obj.Kind, obj.SubType = "table", "PARTITIONED"
		case "v":
			obj.Kind = "view"
		case "m":
			obj.Kind, obj.SubType = "view", "MATERIALIZED"
		}
		out = append(out, obj)
	}
	if err := relRows.Err(); err != nil {
		_ = relRows.Close()
		return nil, err
	}
	_ = relRows.Close()

	trgQ := fmt.Sprintf(`
		SELECT n.nspname, t.tgname, c.relname, COALESCE(obj_description(t.oid, 'pg_trigger'), '')
		FROM pg_trigger t JOIN pg_class c ON c.oid = t.tgrelid JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE NOT t.tgisinternal AND %s ORDER BY n.nspname, t.tgname`, pred)
	triggers, err := scanOptionalObjects(ctx, handle, trgQ, args, func(r *sql.Rows) (DBObjectInfo, error) {
		var sch, name, tbl, comment string
		if err := r.Scan(&sch, &name, &tbl, &comment); err != nil {
			return DBObjectInfo{}, err
		}
		return DBObjectInfo{Name: name, Schema: sch, Kind: "trigger", SubType: "ON " + tbl, Comment: comment}, nil
	})
	if err != nil {
		return nil, err
	}
	out = append(out, triggers...)

	procQ := fmt.Sprintf(`
		SELECT n.nspname, p.proname, p.prokind::text, COALESCE(obj_description(p.oid, 'pg_proc'), '')
		FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace
		WHERE %s ORDER BY n.nspname, p.proname`, pred)
	routines, err := scanOptionalObjects(ctx, handle, procQ, args, func(r *sql.Rows) (DBObjectInfo, error) {
		var sch, name, prokind, comment string
		if err := r.Scan(&sch, &name, &prokind, &comment); err != nil {
			return DBObjectInfo{}, err
		}
		sub := "FUNCTION"
		switch prokind {
		case "p":
			sub = "PROCEDURE"
		case "a":
			sub = "AGGREGATE"
		case "w":
			sub = "WINDOW"
		}
		return DBObjectInfo{Name: name, Schema: sch, Kind: "routine", SubType: sub, Comment: comment}, nil
	})
	if err != nil {
		return nil, err
	}
	return append(out, routines...), nil
}

func listSQLiteObjects(ctx context.Context, handle *sql.DB) ([]DBObjectInfo, error) {
	rows, err := handle.QueryContext(ctx, `
		SELECT type, name, tbl_name FROM sqlite_master
		WHERE type IN ('table', 'view', 'trigger') AND name NOT LIKE 'sqlite_%'
		ORDER BY type, name`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := make([]DBObjectInfo, 0)
	for rows.Next() {
		var kind, name, tblName string
		if err := rows.Scan(&kind, &name, &tblName); err != nil {
			return nil, err
		}
		obj := DBObjectInfo{Name: name, Kind: kind}
		if kind == "trigger" && tblName != "" {
			obj.SubType = "ON " + tblName
		}
		out = append(out, obj)
	}
	return out, rows.Err()
}

// GetObjectDDL returns the CREATE DDL for a table, view, trigger, routine, or event.
func (m *Manager) GetObjectDDL(ctx context.Context, conn store.DBConnection, password, database, schema, kind, name string) (string, error) {
	conn = WithDatabase(conn, database)
	eng, err := normalizeDDLEngine(conn.Engine)
	if err != nil {
		return "", err
	}
	normKind := strings.ToLower(strings.TrimSpace(kind))
	switch normKind {
	case "table", "view", "trigger", "routine", "procedure", "function", "event":
	default:
		return "", fmt.Errorf("unsupported object kind %q", kind)
	}
	trimmedName := strings.TrimSpace(name)
	if trimmedName == "" {
		return "", fmt.Errorf("object name is required")
	}

	handle, release, err := m.acquire(conn, password)
	if err != nil {
		return "", scrubErrSecret(err, password)
	}
	defer release()

	ctx, cancel := ensureDBCtx(ctx, 15*time.Second)
	defer cancel()

	ddl, err := getObjectDDLWithHandle(ctx, handle, eng, strings.TrimSpace(schema), normKind, trimmedName)
	if err != nil {
		return "", scrubErrSecret(err, password)
	}
	return ddl, nil
}

func getObjectDDLWithHandle(ctx context.Context, handle *sql.DB, eng, schema, kind, name string) (string, error) {
	switch eng {
	case "sqlite":
		if _, err := quoteIdent(eng, name); err != nil {
			return "", err
		}
		if kind != "table" && kind != "view" && kind != "trigger" {
			return "", fmt.Errorf("SQLite does not support DDL lookup for %q", kind)
		}
		var ddl string
		err := handle.QueryRowContext(ctx, `SELECT COALESCE(sql, '') FROM sqlite_master WHERE type = ? AND name = ?`, kind, name).Scan(&ddl)
		if errors.Is(err, sql.ErrNoRows) {
			return "", fmt.Errorf("%s %q not found", kind, name)
		}
		return ddl, err

	case "mysql", "mariadb":
		qName, err := quoteIdent(eng, name)
		if err != nil {
			return "", err
		}
		switch kind {
		case "table", "view":
			return queryMySQLCreateSQL(ctx, handle, qName)
		case "trigger":
			return queryMySQLShowCreateCol(ctx, handle, "SHOW CREATE TRIGGER "+qName, "sql original statement", 2)
		case "event":
			return queryMySQLShowCreateCol(ctx, handle, "SHOW CREATE EVENT "+qName, "create event", 3)
		case "procedure":
			return queryMySQLShowCreateCol(ctx, handle, "SHOW CREATE PROCEDURE "+qName, "create procedure", 2)
		case "function":
			return queryMySQLShowCreateCol(ctx, handle, "SHOW CREATE FUNCTION "+qName, "create function", 2)
		case "routine":
			if ddl, perr := queryMySQLShowCreateCol(ctx, handle, "SHOW CREATE PROCEDURE "+qName, "create procedure", 2); perr == nil {
				return ddl, nil
			}
			return queryMySQLShowCreateCol(ctx, handle, "SHOW CREATE FUNCTION "+qName, "create function", 2)
		default:
			return "", fmt.Errorf("unsupported MySQL object kind %q", kind)
		}

	case "postgres":
		if schema == "" {
			schema, name = splitPGTable(name)
		}
		if _, err := quoteIdent(eng, schema); err != nil {
			return "", err
		}
		if _, err := quoteIdent(eng, name); err != nil {
			return "", err
		}
		qualified := formatPGQualifiedTable(schema, name)
		qTbl := quoteAnyIdent(eng, schema) + "." + quoteAnyIdent(eng, name)
		switch kind {
		case "table":
			ddl, _, err := getPostgresTableDDL(ctx, handle, qualified, qTbl)
			return ddl, err
		case "view":
			var relkind, def string
			err := handle.QueryRowContext(ctx, `
				SELECT c.relkind::text, COALESCE(pg_get_viewdef(c.oid, true), '')
				FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
				WHERE n.nspname = $1 AND c.relname = $2 AND c.relkind IN ('v', 'm')`,
				schema, name).Scan(&relkind, &def)
			if errors.Is(err, sql.ErrNoRows) {
				return "", fmt.Errorf("view %q not found", qualified)
			}
			if err != nil {
				return "", err
			}
			if relkind == "m" {
				return fmt.Sprintf("CREATE MATERIALIZED VIEW %s AS\n%s", qTbl, def), nil
			}
			return fmt.Sprintf("CREATE OR REPLACE VIEW %s AS\n%s", qTbl, def), nil
		case "trigger":
			var def string
			err := handle.QueryRowContext(ctx, `
				SELECT pg_get_triggerdef(t.oid, true)
				FROM pg_trigger t JOIN pg_class c ON c.oid = t.tgrelid JOIN pg_namespace n ON n.oid = c.relnamespace
				WHERE n.nspname = $1 AND t.tgname = $2 AND NOT t.tgisinternal LIMIT 1`,
				schema, name).Scan(&def)
			if errors.Is(err, sql.ErrNoRows) {
				return "", fmt.Errorf("trigger %q not found", qualified)
			}
			if err != nil {
				return "", err
			}
			return def + ";", nil
		case "routine", "procedure", "function":
			var def string
			err := handle.QueryRowContext(ctx, `
				SELECT pg_get_functiondef(p.oid)
				FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace
				WHERE n.nspname = $1 AND p.proname = $2 LIMIT 1`,
				schema, name).Scan(&def)
			if errors.Is(err, sql.ErrNoRows) {
				return "", fmt.Errorf("routine %q not found", qualified)
			}
			return def, err
		default:
			return "", fmt.Errorf("postgres does not support DDL lookup for %q", kind)
		}
	case "mssql":
		if schema == "" {
			schema, name = splitMSSQLTable(name)
		}
		if _, err := quoteIdent(eng, schema); err != nil {
			return "", err
		}
		if _, err := quoteIdent(eng, name); err != nil {
			return "", err
		}
		qualified := formatMSSQLQualifiedTable(schema, name)
		qTbl := quoteMSSQLIdent(schema) + "." + quoteMSSQLIdent(name)
		if kind == "table" {
			ddl, _, err := getMSSQLTableDDL(ctx, handle, qualified, qTbl)
			return ddl, err
		}
		var def sql.NullString
		err := handle.QueryRowContext(ctx, `SELECT OBJECT_DEFINITION(OBJECT_ID(@p1))`, schema+"."+name).Scan(&def)
		if errors.Is(err, sql.ErrNoRows) || !def.Valid || strings.TrimSpace(def.String) == "" {
			return "", fmt.Errorf("%s %q not found", kind, qualified)
		}
		return def.String, err
	default:
		return "", fmt.Errorf("unsupported database engine %q", eng)
	}
}

func queryMySQLShowCreateCol(ctx context.Context, handle *sql.DB, stmt, targetCol string, fallbackIdx int) (string, error) {
	rows, err := handle.QueryContext(ctx, stmt)
	if err != nil {
		return "", err
	}
	defer func() { _ = rows.Close() }()

	cols, err := rows.Columns()
	if err != nil {
		return "", err
	}
	idx := fallbackIdx
	for i, c := range cols {
		if strings.EqualFold(c, targetCol) {
			idx = i
			break
		}
	}
	if idx >= len(cols) {
		return "", fmt.Errorf("unexpected column count %d from %s", len(cols), stmt)
	}
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return "", err
		}
		return "", fmt.Errorf("object not found")
	}
	vals := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	if err := rows.Scan(ptrs...); err != nil {
		return "", err
	}
	return sqlAnyString(vals[idx]), rows.Err()
}
