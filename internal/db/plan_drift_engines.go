package db

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/dev0hq/dev0/internal/store"
)

// CapturePlanDriftSnapshot acquires a pooled handle for any supported SQL engine
// (sqlite, postgres, mysql, mariadb, mssql) and captures a schema + EXPLAIN drift snapshot.
func (m *Manager) CapturePlanDriftSnapshot(ctx context.Context, conn store.DBConnection, password, id, label string, trackedQueries []PlanDriftQueryEntry) (PlanDriftSnapshot, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	handle, release, err := m.acquire(conn, password)
	if err != nil {
		return PlanDriftSnapshot{}, scrubErrSecret(err, password)
	}
	defer release()
	return CapturePlanDriftSnapshot(ctx, handle, conn.Engine, id, label, trackedQueries)
}

func readSQLiteSchemaObjects(ctx context.Context, handle *sql.DB) ([]SchemaObjectFingerprint, error) {
	rows, err := handle.QueryContext(ctx, `
		SELECT type, name, tbl_name, COALESCE(sql, '')
		FROM sqlite_master
		WHERE name NOT LIKE 'sqlite_%' AND type IN ('table','index','view','trigger')
		ORDER BY type, name
		LIMIT ?`, maxPlanDriftObjects)
	if err != nil {
		return nil, fmt.Errorf("read sqlite schema: %w", err)
	}
	defer func() { _ = rows.Close() }()
	return scanDriftObjects(rows)
}

func readPostgresSchemaObjects(ctx context.Context, handle *sql.DB) ([]SchemaObjectFingerprint, error) {
	rows, err := handle.QueryContext(ctx, `
		SELECT 'table' AS type,
		       t.table_schema || '.' || t.table_name AS name,
		       t.table_name AS tbl_name,
		       COALESCE((
		           SELECT string_agg(
		               c.column_name || ':' || c.data_type || ':' || c.is_nullable || ':' || COALESCE(c.column_default, ''),
		               ',' ORDER BY c.ordinal_position
		           )
		           FROM information_schema.columns c
		           WHERE c.table_schema = t.table_schema AND c.table_name = t.table_name
		       ), '') AS sql
		FROM information_schema.tables t
		WHERE t.table_schema NOT IN ('pg_catalog', 'information_schema') AND t.table_type = 'BASE TABLE'
		UNION ALL
		SELECT 'view' AS type, table_schema || '.' || table_name AS name, table_name AS tbl_name, COALESCE(view_definition, '') AS sql
		FROM information_schema.views
		WHERE table_schema NOT IN ('pg_catalog', 'information_schema')
		UNION ALL
		SELECT 'index' AS type, schemaname || '.' || indexname AS name, tablename AS tbl_name, COALESCE(indexdef, '') AS sql
		FROM pg_indexes
		WHERE schemaname NOT IN ('pg_catalog', 'information_schema')
		ORDER BY type, name
		LIMIT $1`, maxPlanDriftObjects)
	if err != nil {
		return nil, fmt.Errorf("read postgres schema: %w", err)
	}
	defer func() { _ = rows.Close() }()
	return scanDriftObjects(rows)
}

func readMySQLSchemaObjects(ctx context.Context, handle *sql.DB) ([]SchemaObjectFingerprint, error) {
	rows, err := handle.QueryContext(ctx, `
		SELECT 'table' AS type, TABLE_NAME AS name, TABLE_NAME AS tbl_name, CONCAT(COALESCE(ENGINE, ''), ':', COALESCE(TABLE_COLLATION, '')) AS sql
		FROM information_schema.tables
		WHERE TABLE_SCHEMA = DATABASE() AND TABLE_TYPE = 'BASE TABLE'
		UNION ALL
		SELECT 'view' AS type, TABLE_NAME AS name, TABLE_NAME AS tbl_name, COALESCE(VIEW_DEFINITION, '') AS sql
		FROM information_schema.views
		WHERE TABLE_SCHEMA = DATABASE()
		UNION ALL
		SELECT 'index' AS type, CONCAT(TABLE_NAME, '.', INDEX_NAME) AS name, TABLE_NAME AS tbl_name,
		       GROUP_CONCAT(COLUMN_NAME ORDER BY SEQ_IN_INDEX SEPARATOR ',') AS sql
		FROM information_schema.statistics
		WHERE TABLE_SCHEMA = DATABASE()
		GROUP BY TABLE_NAME, INDEX_NAME
		ORDER BY type, name
		LIMIT ?`, maxPlanDriftObjects)
	if err != nil {
		return nil, fmt.Errorf("read mysql schema: %w", err)
	}
	defer func() { _ = rows.Close() }()
	return scanDriftObjects(rows)
}

func readMSSQLSchemaObjects(ctx context.Context, handle *sql.DB) ([]SchemaObjectFingerprint, error) {
	rows, err := handle.QueryContext(ctx, `
		SELECT TOP (@p1) x.type, x.name, x.tbl_name, x.sql_text
		FROM (
			SELECT 'table' AS type,
			       s.name + '.' + t.name AS name,
			       t.name AS tbl_name,
			       COALESCE(STUFF((
			           SELECT ',' + c.name + ':' + ty.name + '(' + CAST(c.max_length AS varchar(16)) + '):' +
			                  CAST(c.is_nullable AS varchar(1)) + ':' + COALESCE(dc.definition, '')
			           FROM sys.columns c
			           JOIN sys.types ty ON ty.user_type_id = c.user_type_id
			           LEFT JOIN sys.default_constraints dc ON dc.object_id = c.default_object_id
			           WHERE c.object_id = t.object_id
			           ORDER BY c.column_id
			           FOR XML PATH(''), TYPE
			       ).value('.', 'nvarchar(max)'), 1, 1, ''), '') AS sql_text
			FROM sys.tables t
			JOIN sys.schemas s ON s.schema_id = t.schema_id
			UNION ALL
			SELECT 'view' AS type,
			       s.name + '.' + v.name AS name,
			       v.name AS tbl_name,
			       COALESCE(OBJECT_DEFINITION(v.object_id), '') AS sql_text
			FROM sys.views v
			JOIN sys.schemas s ON s.schema_id = v.schema_id
			UNION ALL
			SELECT 'index' AS type,
			       s.name + '.' + t.name + '.' + i.name AS name,
			       t.name AS tbl_name,
			       COALESCE(i.type_desc, '') + ':' + COALESCE(STUFF((
			           SELECT ',' + c.name + CASE WHEN ic.is_included_column = 1 THEN '[inc]' ELSE '' END
			           FROM sys.index_columns ic
			           JOIN sys.columns c ON c.object_id = ic.object_id AND c.column_id = ic.column_id
			           WHERE ic.object_id = i.object_id AND ic.index_id = i.index_id
			           ORDER BY ic.is_included_column, ic.key_ordinal, ic.index_column_id
			           FOR XML PATH(''), TYPE
			       ).value('.', 'nvarchar(max)'), 1, 1, ''), '') AS sql_text
			FROM sys.indexes i
			JOIN sys.tables t ON t.object_id = i.object_id
			JOIN sys.schemas s ON s.schema_id = t.schema_id
			WHERE i.name IS NOT NULL
		) x
		ORDER BY x.type, x.name`, maxPlanDriftObjects)
	if err != nil {
		return nil, fmt.Errorf("read mssql schema: %w", err)
	}
	defer func() { _ = rows.Close() }()
	return scanDriftObjects(rows)
}

func scanDriftObjects(rows *sql.Rows) ([]SchemaObjectFingerprint, error) {
	out := make([]SchemaObjectFingerprint, 0)
	for rows.Next() {
		var obj SchemaObjectFingerprint
		if err := rows.Scan(&obj.Type, &obj.Name, &obj.Table, &obj.SQL); err != nil {
			return nil, err
		}
		normSQL := strings.Join(strings.Fields(obj.SQL), " ")
		obj.SQL = normSQL
		obj.Hash = hashTextSHA256(obj.Type + "|" + obj.Name + "|" + obj.Table + "|" + normSQL)
		out = append(out, obj)
	}
	return out, rows.Err()
}

// NormalizeExplainPlanForDrift parses raw EXPLAIN output from postgres (JSON),
// mysql/mariadb (JSON), mssql (ShowPlanXML), or sqlite (EXPLAIN QUERY PLAN text lines)
// into a normalized ExplainPlanResult for offline plan drift comparison and CI gates.
func NormalizeExplainPlanForDrift(engine, statement, rawPlan string) (ExplainPlanResult, error) {
	eng := strings.ToLower(strings.TrimSpace(engine))
	raw := strings.TrimSpace(rawPlan)
	if raw == "" {
		return ExplainPlanResult{}, fmt.Errorf("raw explain plan is empty")
	}
	res := ExplainPlanResult{
		Engine:    eng,
		Statement: strings.TrimSpace(statement),
		RawPlan:   raw,
	}
	switch {
	case eng == "postgres":
		roots, totalMs, err := ParsePostgresExplainJSON(raw)
		if err != nil {
			return ExplainPlanResult{}, err
		}
		res.Format = "json"
		res.Root = roots
		res.TotalTimeMs = totalMs
	case isMySQLFamily(eng):
		roots, err := ParseMySQLExplainJSON(raw)
		if err != nil {
			return ExplainPlanResult{}, err
		}
		res.Format = "json"
		res.Root = roots
	case isMSSQL(eng):
		roots, err := ParseMSSQLShowPlanXML(raw)
		if err != nil {
			return ExplainPlanResult{}, err
		}
		res.Format = "xml"
		res.Root = roots
	case eng == "sqlite":
		lines := strings.Split(raw, "\n")
		rows := make([][]any, 0, len(lines))
		for i, line := range lines {
			txt := strings.TrimSpace(line)
			if txt == "" {
				continue
			}
			rows = append(rows, []any{i + 1, 0, 0, txt})
		}
		res.Format = "sqlite"
		res.Root = ParseSQLiteExplainRows(rows)
	default:
		return ExplainPlanResult{}, fmt.Errorf("unsupported explain plan engine %q", engine)
	}
	res.Flat, res.Warnings = flattenExplainTree(res.Root)
	if len(res.Root) > 0 {
		res.TotalCost = res.Root[0].EstimatedCost
		if res.TotalTimeMs == nil {
			res.TotalTimeMs = res.Root[0].ActualTimeMs
		}
	}
	return res, nil
}

func classifyPlanDiffSeverity(diff ExplainPlanDiff) string {
	if diff.Verdict != "regression" {
		return "none"
	}
	if len(diff.RemovedIndexes) > 0 {
		return "critical"
	}
	if diff.TotalCostDeltaPct != nil && *diff.TotalCostDeltaPct >= 100 {
		return "critical"
	}
	if len(diff.AddedSeqScans) >= 2 {
		return "critical"
	}
	return "warn"
}
