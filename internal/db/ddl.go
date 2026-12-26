package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/store"
)

// IndexInfo describes an index attached to a database table.
type IndexInfo struct {
	Name    string   `json:"name"`
	Columns []string `json:"columns,omitempty"`
	Unique  bool     `json:"unique"`
	Primary bool     `json:"primary,omitempty"`
	DDL     string   `json:"ddl,omitempty"`
}

// TableDDL holds native or reconstructed CREATE TABLE DDL and index metadata.
type TableDDL struct {
	Engine    string      `json:"engine"`
	Table     string      `json:"table"`
	CreateSQL string      `json:"createSql"`
	Indexes   []IndexInfo `json:"indexes"`
}

// GetTableDDL opens a connection and returns CREATE TABLE DDL and indexes for table.
func GetTableDDL(ctx context.Context, conn store.DBConnection, password, table string) (TableDDL, error) {
	mgr := NewManager(nil)
	handle, err := mgr.open(conn, password)
	if err != nil {
		return TableDDL{}, scrubErrSecret(err, password)
	}
	defer func() { _ = handle.Close() }()
	return getTableDDLWithHandle(ctx, handle, conn.Engine, table)
}

// GetTableDDL returns CREATE TABLE DDL and indexes for table using Manager pooling and SSH dialing.
func (m *Manager) GetTableDDL(ctx context.Context, conn store.DBConnection, password, table string) (TableDDL, error) {
	handle, release, err := m.acquire(conn, password)
	if err != nil {
		return TableDDL{}, scrubErrSecret(err, password)
	}
	defer release()
	return getTableDDLWithHandle(ctx, handle, conn.Engine, table)
}

func getTableDDLWithHandle(ctx context.Context, handle *sql.DB, engine, table string) (TableDDL, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
	}

	eng := strings.ToLower(strings.TrimSpace(engine))
	qTbl, err := quoteTableIdent(eng, table)
	if err != nil {
		return TableDDL{}, err
	}

	out := TableDDL{
		Engine:  eng,
		Table:   table,
		Indexes: make([]IndexInfo, 0),
	}

	switch eng {
	case "mysql", "mariadb":
		createSQL, idxs, err := getMySQLTableDDL(ctx, handle, qTbl)
		if err != nil {
			return TableDDL{}, err
		}
		out.CreateSQL = createSQL
		out.Indexes = idxs
	case "postgres":
		createSQL, idxs, err := getPostgresTableDDL(ctx, handle, table, qTbl)
		if err != nil {
			return TableDDL{}, err
		}
		out.CreateSQL = createSQL
		out.Indexes = idxs
	case "sqlite":
		createSQL, idxs, err := getSQLiteTableDDL(ctx, handle, table)
		if err != nil {
			return TableDDL{}, err
		}
		out.CreateSQL = createSQL
		out.Indexes = idxs
	case "mssql":
		createSQL, idxs, err := getMSSQLTableDDL(ctx, handle, table, qTbl)
		if err != nil {
			return TableDDL{}, err
		}
		out.CreateSQL = createSQL
		out.Indexes = idxs
	default:
		return TableDDL{}, fmt.Errorf("unsupported database engine %q", engine)
	}
	return out, nil
}

func getMySQLTableDDL(ctx context.Context, handle *sql.DB, qTbl string) (string, []IndexInfo, error) {
	createSQL, err := queryMySQLCreateSQL(ctx, handle, qTbl)
	if err != nil {
		return "", nil, err
	}

	rows, err := handle.QueryContext(ctx, "SHOW INDEX FROM "+qTbl)
	if err != nil {
		return createSQL, nil, err
	}
	defer func() { _ = rows.Close() }()

	cols, err := rows.Columns()
	if err != nil {
		return createSQL, nil, err
	}
	colIdx := make(map[string]int, len(cols))
	for i, c := range cols {
		colIdx[strings.ToLower(c)] = i
	}
	keyNamePos, okKey := colIdx["key_name"]
	colNamePos, okCol := colIdx["column_name"]
	nonUniquePos, okNU := colIdx["non_unique"]
	seqPos, okSeq := colIdx["seq_in_index"]

	type colSeq struct {
		seq  int
		name string
	}
	type idxAgg struct {
		info IndexInfo
		cols []colSeq
	}
	aggs := make(map[string]*idxAgg)

	vals := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	for rows.Next() {
		if err := rows.Scan(ptrs...); err != nil {
			return createSQL, nil, err
		}
		if !okKey {
			continue
		}
		name := sqlAnyString(vals[keyNamePos])
		if name == "" {
			continue
		}
		agg, exists := aggs[name]
		if !exists {
			unique := false
			if okNU {
				if n, err := strconv.Atoi(sqlAnyString(vals[nonUniquePos])); err == nil {
					unique = n == 0
				}
			}
			agg = &idxAgg{
				info: IndexInfo{
					Name:    name,
					Unique:  unique,
					Primary: strings.EqualFold(name, "PRIMARY"),
				},
			}
			aggs[name] = agg
		}
		if okCol {
			colName := sqlAnyString(vals[colNamePos])
			seq := len(agg.cols) + 1
			if okSeq {
				if s, err := strconv.Atoi(sqlAnyString(vals[seqPos])); err == nil {
					seq = s
				}
			}
			if colName != "" {
				agg.cols = append(agg.cols, colSeq{seq: seq, name: colName})
			}
		}
	}
	if err := rows.Err(); err != nil {
		return createSQL, nil, err
	}

	idxs := make([]IndexInfo, 0, len(aggs))
	for _, agg := range aggs {
		sort.Slice(agg.cols, func(i, j int) bool { return agg.cols[i].seq < agg.cols[j].seq })
		agg.info.Columns = make([]string, 0, len(agg.cols))
		for _, c := range agg.cols {
			agg.info.Columns = append(agg.info.Columns, c.name)
		}
		idxs = append(idxs, agg.info)
	}
	sort.Slice(idxs, func(i, j int) bool {
		if idxs[i].Primary != idxs[j].Primary {
			return idxs[i].Primary
		}
		return idxs[i].Name < idxs[j].Name
	})
	return createSQL, idxs, nil
}

// queryMySQLCreateSQL reads SHOW CREATE TABLE output dynamically because MySQL
// returns 2 columns for base tables and 4 columns for views.
func queryMySQLCreateSQL(ctx context.Context, handle *sql.DB, qTbl string) (string, error) {
	rows, err := handle.QueryContext(ctx, "SHOW CREATE TABLE "+qTbl)
	if err != nil {
		return "", err
	}
	defer func() { _ = rows.Close() }()

	cols, err := rows.Columns()
	if err != nil {
		return "", err
	}
	if len(cols) < 2 {
		return "", fmt.Errorf("unexpected SHOW CREATE TABLE column count: %d", len(cols))
	}
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return "", err
		}
		return "", fmt.Errorf("table %s not found", qTbl)
	}
	vals := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	if err := rows.Scan(ptrs...); err != nil {
		return "", err
	}
	return sqlAnyString(vals[1]), rows.Err()
}

func getPostgresTableDDL(ctx context.Context, handle *sql.DB, table, qTbl string) (string, []IndexInfo, error) {
	schemaName, tblName := splitPGTable(table)
	colRows, err := handle.QueryContext(ctx,
		`SELECT column_name, data_type, udt_name, character_maximum_length,
		        numeric_precision, numeric_scale, is_nullable, COALESCE(column_default, '')
		 FROM information_schema.columns
		 WHERE table_schema = $1 AND table_name = $2
		 ORDER BY ordinal_position`, schemaName, tblName)
	if err != nil {
		return "", nil, err
	}
	defer func() { _ = colRows.Close() }()

	defs := make([]string, 0)
	for colRows.Next() {
		var name, dataType, udtName, nullable, dflt string
		var charLen, numPrec, numScale sql.NullInt64
		if err := colRows.Scan(&name, &dataType, &udtName, &charLen, &numPrec, &numScale, &nullable, &dflt); err != nil {
			return "", nil, err
		}
		colType := formatPostgresType(dataType, udtName, charLen, numPrec, numScale)
		line := fmt.Sprintf("    %s %s", quoteAnyIdent("postgres", name), colType)
		if dflt != "" {
			line += " DEFAULT " + dflt
		}
		if strings.EqualFold(nullable, "NO") {
			line += " NOT NULL"
		}
		defs = append(defs, line)
	}
	if err := colRows.Err(); err != nil {
		return "", nil, err
	}
	if len(defs) == 0 {
		return "", nil, fmt.Errorf("table %q not found", table)
	}

	pkNames := make(map[string]bool)
	conRows, err := handle.QueryContext(ctx,
		`SELECT c.conname, c.contype::text, pg_get_constraintdef(c.oid, true)
		 FROM pg_constraint c
		 JOIN pg_class cl ON cl.oid = c.conrelid
		 JOIN pg_namespace n ON n.oid = cl.relnamespace
		 WHERE n.nspname = $1
		   AND cl.relname = $2
		   AND c.contype IN ('p', 'u', 'c', 'f')
		 ORDER BY CASE c.contype WHEN 'p' THEN 0 WHEN 'u' THEN 1 WHEN 'c' THEN 2 ELSE 3 END, c.conname`, schemaName, tblName)
	if err != nil {
		return "", nil, err
	}
	defer func() { _ = conRows.Close() }()

	for conRows.Next() {
		var conName, conType, conDef string
		if err := conRows.Scan(&conName, &conType, &conDef); err != nil {
			return "", nil, err
		}
		if conType == "p" {
			pkNames[conName] = true
		}
		defs = append(defs, fmt.Sprintf("    CONSTRAINT %s %s", quoteAnyIdent("postgres", conName), conDef))
	}
	if err := conRows.Err(); err != nil {
		return "", nil, err
	}

	createSQL := fmt.Sprintf("CREATE TABLE %s (\n%s\n);", qTbl, strings.Join(defs, ",\n"))

	idxRows, err := handle.QueryContext(ctx,
		`SELECT indexname, indexdef
		 FROM pg_indexes
		 WHERE schemaname = $1 AND tablename = $2
		 ORDER BY indexname`, schemaName, tblName)
	if err != nil {
		return createSQL, nil, err
	}
	defer func() { _ = idxRows.Close() }()

	idxs := make([]IndexInfo, 0)
	for idxRows.Next() {
		var name, def string
		if err := idxRows.Scan(&name, &def); err != nil {
			return createSQL, nil, err
		}
		upperDef := strings.ToUpper(strings.TrimSpace(def))
		idxs = append(idxs, IndexInfo{
			Name:    name,
			Columns: parseIndexColumnsFromDDL(def),
			Unique:  strings.HasPrefix(upperDef, "CREATE UNIQUE INDEX"),
			Primary: pkNames[name],
			DDL:     def,
		})
	}
	if err := idxRows.Err(); err != nil {
		return createSQL, nil, err
	}
	sort.Slice(idxs, func(i, j int) bool {
		if idxs[i].Primary != idxs[j].Primary {
			return idxs[i].Primary
		}
		return idxs[i].Name < idxs[j].Name
	})
	return createSQL, idxs, nil
}

func formatPostgresType(dataType, udtName string, charLen, numPrec, numScale sql.NullInt64) string {
	lower := strings.ToLower(strings.TrimSpace(dataType))
	switch lower {
	case "character varying":
		if charLen.Valid && charLen.Int64 > 0 {
			return fmt.Sprintf("varchar(%d)", charLen.Int64)
		}
		return "varchar"
	case "character":
		if charLen.Valid && charLen.Int64 > 0 {
			return fmt.Sprintf("char(%d)", charLen.Int64)
		}
		return "char"
	case "numeric", "decimal":
		if numPrec.Valid && numPrec.Int64 > 0 {
			if numScale.Valid && numScale.Int64 >= 0 {
				return fmt.Sprintf("%s(%d,%d)", lower, numPrec.Int64, numScale.Int64)
			}
			return fmt.Sprintf("%s(%d)", lower, numPrec.Int64)
		}
		return lower
	case "user-defined", "array":
		if udtName != "" {
			return udtName
		}
		return dataType
	default:
		return dataType
	}
}

func getSQLiteTableDDL(ctx context.Context, handle *sql.DB, table string) (string, []IndexInfo, error) {
	var createSQL string
	err := handle.QueryRowContext(ctx,
		`SELECT COALESCE(sql, '') FROM sqlite_master WHERE type IN ('table', 'view') AND name = ?`,
		table,
	).Scan(&createSQL)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", nil, fmt.Errorf("table %q not found", table)
		}
		return "", nil, err
	}

	idxDDLByName, err := loadSQLiteIndexDDL(ctx, handle, table)
	if err != nil {
		return createSQL, nil, err
	}

	// Gather pragma_index_list first before querying pragma_index_info so SQLite's single connection never nests cursors.
	type rawIdx struct {
		name   string
		unique bool
		origin string
	}
	rawIdxs := make([]rawIdx, 0, len(idxDDLByName))
	if err := func() error {
		listRows, err := handle.QueryContext(ctx, `SELECT name, "unique", origin FROM pragma_index_list(?)`, table)
		if err != nil {
			return err
		}
		defer func() { _ = listRows.Close() }()
		for listRows.Next() {
			var name, origin string
			var uniq int
			if scanErr := listRows.Scan(&name, &uniq, &origin); scanErr != nil {
				return scanErr
			}
			rawIdxs = append(rawIdxs, rawIdx{name: name, unique: uniq != 0, origin: origin})
		}
		return listRows.Err()
	}(); err != nil {
		return createSQL, nil, err
	}

	seen := make(map[string]bool, len(rawIdxs))
	idxs := make([]IndexInfo, 0, max(len(rawIdxs), len(idxDDLByName)))
	for _, ri := range rawIdxs {
		seen[ri.name] = true
		info := IndexInfo{
			Name:    ri.name,
			Unique:  ri.unique,
			Primary: ri.origin == "pk",
			DDL:     idxDDLByName[ri.name],
		}
		info.Columns = loadSQLiteIndexColumns(ctx, handle, ri.name)
		idxs = append(idxs, info)
	}
	for name, ddl := range idxDDLByName {
		if seen[name] {
			continue
		}
		upperDDL := strings.ToUpper(strings.TrimSpace(ddl))
		idxs = append(idxs, IndexInfo{
			Name:    name,
			Columns: parseIndexColumnsFromDDL(ddl),
			Unique:  strings.HasPrefix(upperDDL, "CREATE UNIQUE INDEX"),
			DDL:     ddl,
		})
	}
	sort.Slice(idxs, func(i, j int) bool {
		if idxs[i].Primary != idxs[j].Primary {
			return idxs[i].Primary
		}
		return idxs[i].Name < idxs[j].Name
	})
	return createSQL, idxs, nil
}

func loadSQLiteIndexDDL(ctx context.Context, handle *sql.DB, table string) (map[string]string, error) {
	ddlRows, err := handle.QueryContext(ctx,
		`SELECT name, COALESCE(sql, '') FROM sqlite_master WHERE type = 'index' AND tbl_name = ? ORDER BY name`,
		table,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = ddlRows.Close() }()

	idxDDLByName := make(map[string]string)
	for ddlRows.Next() {
		var name, ddl string
		if err := ddlRows.Scan(&name, &ddl); err != nil {
			return nil, err
		}
		idxDDLByName[name] = ddl
	}
	if err := ddlRows.Err(); err != nil {
		return nil, err
	}
	return idxDDLByName, nil
}

func loadSQLiteIndexColumns(ctx context.Context, handle *sql.DB, indexName string) []string {
	infoRows, err := handle.QueryContext(ctx, `SELECT name FROM pragma_index_info(?) ORDER BY seqno`, indexName)
	if err != nil {
		return nil
	}
	defer func() { _ = infoRows.Close() }()

	var cols []string
	for infoRows.Next() {
		var col sql.NullString
		if scanErr := infoRows.Scan(&col); scanErr == nil && col.Valid && col.String != "" {
			cols = append(cols, col.String)
		}
	}
	_ = infoRows.Err()
	return cols
}

func getMSSQLTableDDL(ctx context.Context, handle *sql.DB, table, qTbl string) (string, []IndexInfo, error) {
	schemaName, tblName := splitMSSQLTable(table)
	colRows, err := handle.QueryContext(ctx, `
		SELECT COLUMN_NAME, DATA_TYPE, CHARACTER_MAXIMUM_LENGTH, NUMERIC_PRECISION, NUMERIC_SCALE, IS_NULLABLE, COALESCE(COLUMN_DEFAULT, '')
		FROM INFORMATION_SCHEMA.COLUMNS
		WHERE TABLE_SCHEMA = @p1 AND TABLE_NAME = @p2
		ORDER BY ORDINAL_POSITION`, schemaName, tblName)
	if err != nil {
		return "", nil, err
	}
	defer func() { _ = colRows.Close() }()
	defs := make([]string, 0)
	for colRows.Next() {
		var name, dataType, nullable, dflt string
		var charLen, numPrec, numScale sql.NullInt64
		if err := colRows.Scan(&name, &dataType, &charLen, &numPrec, &numScale, &nullable, &dflt); err != nil {
			return "", nil, err
		}
		colType := dataType
		lower := strings.ToLower(dataType)
		if (lower == "varchar" || lower == "nvarchar" || lower == "char" || lower == "nchar") && charLen.Valid {
			if charLen.Int64 == -1 {
				colType = dataType + "(max)"
			} else if charLen.Int64 > 0 {
				colType = fmt.Sprintf("%s(%d)", dataType, charLen.Int64)
			}
		} else if (lower == "decimal" || lower == "numeric") && numPrec.Valid && numPrec.Int64 > 0 {
			if numScale.Valid && numScale.Int64 >= 0 {
				colType = fmt.Sprintf("%s(%d,%d)", dataType, numPrec.Int64, numScale.Int64)
			} else {
				colType = fmt.Sprintf("%s(%d)", dataType, numPrec.Int64)
			}
		}
		line := fmt.Sprintf("    %s %s", quoteMSSQLIdent(name), colType)
		if dflt != "" {
			line += " DEFAULT " + dflt
		}
		if strings.EqualFold(nullable, "NO") {
			line += " NOT NULL"
		}
		defs = append(defs, line)
	}
	if err := colRows.Err(); err != nil {
		return "", nil, err
	}
	if len(defs) == 0 {
		return "", nil, fmt.Errorf("table %q not found", table)
	}
	createSQL := fmt.Sprintf("CREATE TABLE %s (\n%s\n);", qTbl, strings.Join(defs, ",\n"))

	idxRows, err := handle.QueryContext(ctx, `
		SELECT i.name, i.is_unique, i.is_primary_key, c.name
		FROM sys.indexes i
		JOIN sys.index_columns ic ON ic.object_id = i.object_id AND ic.index_id = i.index_id
		JOIN sys.columns c ON c.object_id = ic.object_id AND c.column_id = ic.column_id
		JOIN sys.tables t ON t.object_id = i.object_id
		JOIN sys.schemas s ON s.schema_id = t.schema_id
		WHERE s.name = @p1 AND t.name = @p2 AND i.name IS NOT NULL AND ic.is_included_column = 0
		ORDER BY i.is_primary_key DESC, i.name, ic.key_ordinal`, schemaName, tblName)
	if err != nil {
		return createSQL, nil, nil
	}
	defer func() { _ = idxRows.Close() }()
	byName := make(map[string]*IndexInfo)
	var order []string
	for idxRows.Next() {
		var name, col string
		var uniq, pk bool
		if err := idxRows.Scan(&name, &uniq, &pk, &col); err != nil {
			return createSQL, nil, err
		}
		info, ok := byName[name]
		if !ok {
			info = &IndexInfo{Name: name, Unique: uniq, Primary: pk}
			byName[name] = info
			order = append(order, name)
		}
		info.Columns = append(info.Columns, col)
	}
	if err := idxRows.Err(); err != nil {
		return createSQL, nil, err
	}
	idxs := make([]IndexInfo, 0, len(order))
	for _, n := range order {
		idxs = append(idxs, *byName[n])
	}
	return createSQL, idxs, nil
}

func quoteAnyIdent(engine, ident string) string {
	if isMySQLFamily(engine) {
		return "`" + strings.ReplaceAll(ident, "`", "``") + "`"
	}
	if isMSSQL(engine) {
		return quoteMSSQLIdent(ident)
	}
	return `"` + strings.ReplaceAll(ident, `"`, `""`) + `"`
}

func sqlAnyString(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case []byte:
		return string(t)
	case string:
		return t
	default:
		return fmt.Sprint(t)
	}
}

func parseIndexColumnsFromDDL(ddl string) []string {
	open := strings.IndexByte(ddl, '(')
	if open < 0 {
		return nil
	}
	closeIdx := strings.LastIndexByte(ddl, ')')
	if closeIdx <= open {
		return nil
	}
	inner := ddl[open+1 : closeIdx]
	parts := strings.Split(inner, ",")
	cols := make([]string, 0, len(parts))
	for _, p := range parts {
		tok := strings.TrimSpace(p)
		if tok == "" {
			continue
		}
		fields := strings.Fields(tok)
		if len(fields) == 0 {
			continue
		}
		col := strings.Trim(fields[0], `"`+"`")
		if col != "" {
			cols = append(cols, col)
		}
	}
	return cols
}
