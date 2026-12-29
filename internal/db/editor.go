package db

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/store"
)

var identRe = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

func quoteIdent(engine, ident string) (string, error) {
	if !identRe.MatchString(ident) {
		return "", fmt.Errorf("unsafe identifier %q", ident)
	}
	if isMySQLFamily(engine) {
		return "`" + ident + "`", nil
	}
	if isMSSQL(engine) {
		return "[" + ident + "]", nil
	}
	return `"` + ident + `"`, nil
}

func quoteTableIdent(engine, table string) (string, error) {
	trimmed := strings.TrimSpace(table)
	if strings.EqualFold(engine, "postgres") || isMSSQL(engine) {
		if schema, name, ok := strings.Cut(trimmed, "."); ok {
			qs, err := quoteIdent(engine, schema)
			if err != nil {
				return "", err
			}
			qn, err := quoteIdent(engine, name)
			if err != nil {
				return "", err
			}
			return qs + "." + qn, nil
		}
	}
	return quoteIdent(engine, trimmed)
}

func placeholder(engine string, idx int) string {
	if strings.EqualFold(engine, "postgres") {
		return fmt.Sprintf("$%d", idx)
	}
	if isMSSQL(engine) {
		return fmt.Sprintf("@p%d", idx)
	}
	return "?"
}

// UpdateRow updates a single cell value by verified primary key inside a transaction, requiring exactly 1 affected row.
func (m *Manager) UpdateRow(conn store.DBConnection, password, table, pkCol string, pkVal any, targetCol string, newVal any) error {
	if conn.ReadOnly {
		return fmt.Errorf("connection %q is read-only", conn.Label)
	}
	qTbl, err := quoteTableIdent(conn.Engine, table)
	if err != nil {
		return err
	}
	qCol, err := quoteIdent(conn.Engine, targetCol)
	if err != nil {
		return err
	}
	qPK, err := quoteIdent(conn.Engine, pkCol)
	if err != nil {
		return err
	}
	stmt := fmt.Sprintf("UPDATE %s SET %s = %s WHERE %s = %s", qTbl, qCol, placeholder(conn.Engine, 1), qPK, placeholder(conn.Engine, 2))
	return m.execSingleRowByPK(conn, password, table, pkCol, stmt, newVal, pkVal)
}

// DeleteRow removes one row identified by verified primary key inside a transaction, requiring exactly 1 affected row.
func (m *Manager) DeleteRow(conn store.DBConnection, password, table, pkCol string, pkVal any) error {
	if conn.ReadOnly {
		return fmt.Errorf("connection %q is read-only", conn.Label)
	}
	qTbl, err := quoteTableIdent(conn.Engine, table)
	if err != nil {
		return err
	}
	qPK, err := quoteIdent(conn.Engine, pkCol)
	if err != nil {
		return err
	}
	stmt := fmt.Sprintf("DELETE FROM %s WHERE %s = %s", qTbl, qPK, placeholder(conn.Engine, 1))
	return m.execSingleRowByPK(conn, password, table, pkCol, stmt, pkVal)
}

func (m *Manager) execSingleRowByPK(conn store.DBConnection, password, table, pkCol, query string, args ...any) error {
	handle, release, err := m.acquire(conn, password)
	if err != nil {
		return err
	}
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	cols, err := describeTableWithHandle(ctx, handle, conn.Engine, table)
	if err != nil {
		return err
	}
	isPK := false
	for _, c := range cols {
		if strings.EqualFold(c.Name, pkCol) && c.PrimaryKey {
			isPK = true
			break
		}
	}
	if !isPK {
		return fmt.Errorf("column %q is not a primary key on table %q", pkCol, table)
	}

	tx, err := handle.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	if affected != 1 {
		_ = tx.Rollback()
		return fmt.Errorf("expected exactly 1 affected row, got %d (rolled back)", affected)
	}
	return tx.Commit()
}

// InsertRow inserts a row using parameterized values.
func (m *Manager) InsertRow(conn store.DBConnection, password, table string, values map[string]any) error {
	if conn.ReadOnly {
		return fmt.Errorf("connection %q is read-only", conn.Label)
	}
	if len(values) == 0 {
		return fmt.Errorf("no columns supplied")
	}
	qTbl, err := quoteTableIdent(conn.Engine, table)
	if err != nil {
		return err
	}
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	cols := make([]string, 0, len(keys))
	ph := make([]string, 0, len(keys))
	args := make([]any, 0, len(keys))
	for i, k := range keys {
		qk, err := quoteIdent(conn.Engine, k)
		if err != nil {
			return err
		}
		cols = append(cols, qk)
		ph = append(ph, placeholder(conn.Engine, i+1))
		args = append(args, values[k])
	}
	stmt := fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)", qTbl, strings.Join(cols, ", "), strings.Join(ph, ", "))
	return m.execParam(conn, password, stmt, args...)
}

func (m *Manager) execParam(conn store.DBConnection, password, query string, args ...any) error {
	handle, release, err := m.acquire(conn, password)
	if err != nil {
		return err
	}
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_, err = handle.ExecContext(ctx, query, args...)
	return err
}

// RowEdit describes a single staged table mutation applied atomically inside ApplyBatchEdits.
type RowEdit struct {
	Op        string         `json:"op"` // update | delete | insert
	Key       map[string]any `json:"key,omitempty"`
	TargetCol string         `json:"targetCol,omitempty"`
	NewVal    any            `json:"newVal,omitempty"`
	Values    map[string]any `json:"values,omitempty"`
}

// TableDetails holds DDL, indexes, triggers, and approximate/exact row count for one table.
type TableDetails struct {
	Table    string   `json:"table"`
	DDL      string   `json:"ddl"`
	Indexes  []string `json:"indexes"`
	Triggers []string `json:"triggers"`
	RowCount int64    `json:"rowCount"`
}

func buildPKWhereClause(engine string, cols []ColumnInfo, pkValues map[string]any, startIdx int) (string, []any, error) {
	if len(pkValues) == 0 {
		return "", nil, fmt.Errorf("primary key values required")
	}
	pkAllowed := make(map[string]bool)
	for _, c := range cols {
		if c.PrimaryKey {
			pkAllowed[strings.ToLower(c.Name)] = true
		}
	}
	allowRowID := strings.EqualFold(engine, "sqlite") && len(pkAllowed) == 0
	providedPK := make(map[string]bool, len(pkValues))
	keys := make([]string, 0, len(pkValues))
	for k := range pkValues {
		lower := strings.ToLower(k)
		if allowRowID && lower == "rowid" {
			keys = append(keys, k)
			continue
		}
		if !pkAllowed[lower] {
			return "", nil, fmt.Errorf("column %q is not part of the primary key", k)
		}
		providedPK[lower] = true
		keys = append(keys, k)
	}
	if len(pkAllowed) > 0 && len(providedPK) != len(pkAllowed) {
		missing := make([]string, 0, len(pkAllowed)-len(providedPK))
		for pkCol := range pkAllowed {
			if !providedPK[pkCol] {
				missing = append(missing, pkCol)
			}
		}
		sort.Strings(missing)
		return "", nil, fmt.Errorf("missing primary key column(s): %s", strings.Join(missing, ", "))
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	args := make([]any, 0, len(keys))
	for i, k := range keys {
		var qk string
		if allowRowID && strings.EqualFold(k, "rowid") {
			qk = "rowid"
		} else {
			var err error
			qk, err = quoteIdent(engine, k)
			if err != nil {
				return "", nil, err
			}
		}
		parts = append(parts, fmt.Sprintf("%s = %s", qk, placeholder(engine, startIdx+i)))
		args = append(args, pkValues[k])
	}
	return strings.Join(parts, " AND "), args, nil
}

// UpdateRowByKey updates a single cell using composite primary keys or SQLite rowid.
func (m *Manager) UpdateRowByKey(conn store.DBConnection, password, table string, pkValues map[string]any, targetCol string, newVal any) error {
	return m.ApplyBatchEdits(conn, password, table, []RowEdit{{Op: "update", Key: pkValues, TargetCol: targetCol, NewVal: newVal}})
}

// DeleteRowByKey deletes a single row using composite primary keys or SQLite rowid.
func (m *Manager) DeleteRowByKey(conn store.DBConnection, password, table string, pkValues map[string]any) error {
	return m.ApplyBatchEdits(conn, password, table, []RowEdit{{Op: "delete", Key: pkValues}})
}

// ApplyBatchEdits applies staged row updates, deletes, and inserts atomically inside one transaction.
func (m *Manager) ApplyBatchEdits(conn store.DBConnection, password, table string, edits []RowEdit) error {
	if conn.ReadOnly {
		return fmt.Errorf("connection %q is read-only", conn.Label)
	}
	if len(edits) == 0 {
		return nil
	}
	qTbl, err := quoteTableIdent(conn.Engine, table)
	if err != nil {
		return err
	}
	handle, release, err := m.acquire(conn, password)
	if err != nil {
		return err
	}
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cols, err := describeTableWithHandle(ctx, handle, conn.Engine, table)
	if err != nil {
		return err
	}
	tx, err := handle.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	for _, e := range edits {
		switch strings.ToLower(strings.TrimSpace(e.Op)) {
		case "update":
			qCol, err := quoteIdent(conn.Engine, e.TargetCol)
			if err != nil {
				_ = tx.Rollback()
				return err
			}
			where, pkArgs, err := buildPKWhereClause(conn.Engine, cols, e.Key, 2)
			if err != nil {
				_ = tx.Rollback()
				return err
			}
			stmt := fmt.Sprintf("UPDATE %s SET %s = %s WHERE %s", qTbl, qCol, placeholder(conn.Engine, 1), where)
			args := append([]any{e.NewVal}, pkArgs...)
			res, err := tx.ExecContext(ctx, stmt, args...)
			if err != nil {
				_ = tx.Rollback()
				return err
			}
			aff, err := res.RowsAffected()
			if err != nil {
				_ = tx.Rollback()
				return err
			}
			if aff != 1 {
				_ = tx.Rollback()
				return fmt.Errorf("update expected exactly 1 affected row, got %d (rolled back)", aff)
			}
		case "delete":
			where, pkArgs, err := buildPKWhereClause(conn.Engine, cols, e.Key, 1)
			if err != nil {
				_ = tx.Rollback()
				return err
			}
			stmt := fmt.Sprintf("DELETE FROM %s WHERE %s", qTbl, where)
			res, err := tx.ExecContext(ctx, stmt, pkArgs...)
			if err != nil {
				_ = tx.Rollback()
				return err
			}
			aff, err := res.RowsAffected()
			if err != nil {
				_ = tx.Rollback()
				return err
			}
			if aff != 1 {
				_ = tx.Rollback()
				return fmt.Errorf("delete expected exactly 1 affected row, got %d (rolled back)", aff)
			}
		case "insert":
			if len(e.Values) == 0 {
				_ = tx.Rollback()
				return fmt.Errorf("insert edit requires values")
			}
			keys := make([]string, 0, len(e.Values))
			for k := range e.Values {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			qCols := make([]string, 0, len(keys))
			ph := make([]string, 0, len(keys))
			args := make([]any, 0, len(keys))
			for i, k := range keys {
				qk, err := quoteIdent(conn.Engine, k)
				if err != nil {
					_ = tx.Rollback()
					return err
				}
				qCols = append(qCols, qk)
				ph = append(ph, placeholder(conn.Engine, i+1))
				args = append(args, e.Values[k])
			}
			stmt := fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)", qTbl, strings.Join(qCols, ", "), strings.Join(ph, ", "))
			if _, err := tx.ExecContext(ctx, stmt, args...); err != nil {
				_ = tx.Rollback()
				return err
			}
		default:
			_ = tx.Rollback()
			return fmt.Errorf("unsupported batch edit op %q", e.Op)
		}
	}
	return tx.Commit()
}

// GetTableDetails returns CREATE DDL, indexes, triggers, and row count for one table.
func (m *Manager) GetTableDetails(conn store.DBConnection, password, table string) (TableDetails, error) {
	qTbl, err := quoteTableIdent(conn.Engine, table)
	if err != nil {
		return TableDetails{}, err
	}
	handle, release, err := m.acquire(conn, password)
	if err != nil {
		return TableDetails{}, err
	}
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	out := TableDetails{Table: table, Indexes: []string{}, Triggers: []string{}}
	_ = handle.QueryRowContext(ctx, fmt.Sprintf("SELECT COUNT(*) FROM %s", qTbl)).Scan(&out.RowCount)

	switch strings.ToLower(conn.Engine) {
	case "sqlite":
		_ = handle.QueryRowContext(ctx, `SELECT COALESCE(sql, '') FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&out.DDL)
		if rows, err := handle.QueryContext(ctx, `SELECT name, COALESCE(sql, '') FROM sqlite_master WHERE type = 'index' AND tbl_name = ? ORDER BY name`, table); err == nil {
			defer func() { _ = rows.Close() }()
			for rows.Next() {
				var name, ddl string
				if rows.Scan(&name, &ddl) == nil {
					if ddl != "" {
						out.Indexes = append(out.Indexes, ddl)
					} else {
						out.Indexes = append(out.Indexes, name)
					}
				}
			}
			_ = rows.Err()
		}
		if rows, err := handle.QueryContext(ctx, `SELECT name, COALESCE(sql, '') FROM sqlite_master WHERE type = 'trigger' AND tbl_name = ? ORDER BY name`, table); err == nil {
			defer func() { _ = rows.Close() }()
			for rows.Next() {
				var name, ddl string
				if rows.Scan(&name, &ddl) == nil {
					if ddl != "" {
						out.Triggers = append(out.Triggers, ddl)
					} else {
						out.Triggers = append(out.Triggers, name)
					}
				}
			}
			_ = rows.Err()
		}
	case "mysql", "mariadb":
		var tblName, createDDL string
		if handle.QueryRowContext(ctx, "SHOW CREATE TABLE "+qTbl).Scan(&tblName, &createDDL) == nil {
			out.DDL = createDDL
		}
		if rows, err := handle.QueryContext(ctx, "SHOW INDEX FROM "+qTbl); err == nil {
			defer func() { _ = rows.Close() }()
			cols, _ := rows.Columns()
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			seen := map[string]bool{}
			for rows.Next() {
				if rows.Scan(ptrs...) == nil && len(vals) >= 3 {
					idx := fmt.Sprint(vals[2])
					if !seen[idx] {
						seen[idx] = true
						out.Indexes = append(out.Indexes, idx)
					}
				}
			}
			_ = rows.Err()
		}
		if rows, err := handle.QueryContext(ctx, `SELECT TRIGGER_NAME FROM information_schema.TRIGGERS WHERE EVENT_OBJECT_SCHEMA = DATABASE() AND EVENT_OBJECT_TABLE = ?`, table); err == nil {
			defer func() { _ = rows.Close() }()
			for rows.Next() {
				var name string
				if rows.Scan(&name) == nil {
					out.Triggers = append(out.Triggers, name)
				}
			}
			_ = rows.Err()
		}
	case "postgres":
		schemaName, tblName := splitPGTable(table)
		if rows, err := handle.QueryContext(ctx, `SELECT indexdef FROM pg_indexes WHERE schemaname = $1 AND tablename = $2 ORDER BY indexname`, schemaName, tblName); err == nil {
			defer func() { _ = rows.Close() }()
			for rows.Next() {
				var def string
				if rows.Scan(&def) == nil {
					out.Indexes = append(out.Indexes, def)
				}
			}
			_ = rows.Err()
		}
		if rows, err := handle.QueryContext(ctx, `SELECT trigger_name FROM information_schema.triggers WHERE trigger_schema = $1 AND event_object_table = $2 ORDER BY trigger_name`, schemaName, tblName); err == nil {
			defer func() { _ = rows.Close() }()
			for rows.Next() {
				var name string
				if rows.Scan(&name) == nil {
					out.Triggers = append(out.Triggers, name)
				}
			}
			_ = rows.Err()
		}
	case "mssql":
		if createSQL, idxs, err := getMSSQLTableDDL(ctx, handle, table, qTbl); err == nil {
			out.DDL = createSQL
			for _, idx := range idxs {
				out.Indexes = append(out.Indexes, idx.Name)
			}
		}
		schemaName, tblName := splitMSSQLTable(table)
		if rows, err := handle.QueryContext(ctx, `
			SELECT t.name
			FROM sys.triggers t
			JOIN sys.tables tbl ON tbl.object_id = t.parent_id
			JOIN sys.schemas s ON s.schema_id = tbl.schema_id
			WHERE s.name = @p1 AND tbl.name = @p2 AND t.is_ms_shipped = 0
			ORDER BY t.name`, schemaName, tblName); err == nil {
			defer func() { _ = rows.Close() }()
			for rows.Next() {
				var name string
				if rows.Scan(&name) == nil {
					out.Triggers = append(out.Triggers, name)
				}
			}
			_ = rows.Err()
		}
	}
	return out, nil
}

func formatSQLLiteralPreviewForEngine(engine string, v any) string {
	if v == nil {
		return "NULL"
	}
	switch val := v.(type) {
	case bool:
		if isMSSQL(engine) {
			if val {
				return "1"
			}
			return "0"
		}
		if val {
			return "TRUE"
		}
		return "FALSE"
	case int, int32, int64, uint, uint32, uint64, float32, float64:
		return fmt.Sprint(val)
	default:
		s := strings.ReplaceAll(fmt.Sprint(val), "'", "''")
		return "'" + s + "'"
	}
}

// PreviewBatchEditsSQL builds a human-readable, transaction-wrapped SQL preview for staged row edits without executing them.
func PreviewBatchEditsSQL(engine, table string, edits []RowEdit) (string, error) {
	if len(edits) == 0 {
		return "-- No staged edits.", nil
	}
	qTbl, err := quoteTableIdent(engine, table)
	if err != nil {
		return "", err
	}
	var sb strings.Builder
	sb.WriteString("BEGIN;\n")
	for _, e := range edits {
		switch strings.ToLower(strings.TrimSpace(e.Op)) {
		case "update":
			qCol, err := quoteIdent(engine, e.TargetCol)
			if err != nil {
				return "", err
			}
			where, err := formatPKWherePreview(engine, e.Key)
			if err != nil {
				return "", err
			}
			fmt.Fprintf(&sb, "UPDATE %s SET %s = %s WHERE %s;\n", qTbl, qCol, formatSQLLiteralPreviewForEngine(engine, e.NewVal), where)
		case "delete":
			where, err := formatPKWherePreview(engine, e.Key)
			if err != nil {
				return "", err
			}
			fmt.Fprintf(&sb, "DELETE FROM %s WHERE %s;\n", qTbl, where)
		case "insert":
			if len(e.Values) == 0 {
				return "", fmt.Errorf("insert edit requires values")
			}
			keys := make([]string, 0, len(e.Values))
			for k := range e.Values {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			qCols := make([]string, 0, len(keys))
			vals := make([]string, 0, len(keys))
			for _, k := range keys {
				qk, err := quoteIdent(engine, k)
				if err != nil {
					return "", err
				}
				qCols = append(qCols, qk)
				vals = append(vals, formatSQLLiteralPreviewForEngine(engine, e.Values[k]))
			}
			fmt.Fprintf(&sb, "INSERT INTO %s (%s) VALUES (%s);\n", qTbl, strings.Join(qCols, ", "), strings.Join(vals, ", "))
		default:
			return "", fmt.Errorf("unsupported batch edit op %q", e.Op)
		}
	}
	sb.WriteString("COMMIT;")
	return sb.String(), nil
}

func formatPKWherePreview(engine string, pkValues map[string]any) (string, error) {
	if len(pkValues) == 0 {
		return "", fmt.Errorf("primary key values required")
	}
	keys := make([]string, 0, len(pkValues))
	for k := range pkValues {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		qk := "rowid"
		if !strings.EqualFold(k, "rowid") {
			var err error
			qk, err = quoteIdent(engine, k)
			if err != nil {
				return "", err
			}
		}
		parts = append(parts, fmt.Sprintf("%s = %s", qk, formatSQLLiteralPreviewForEngine(engine, pkValues[k])))
	}
	return strings.Join(parts, " AND "), nil
}
