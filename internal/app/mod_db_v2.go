package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/store"
)

// SavedQuery stores a named SQL snippet organized by optional folder and connection scope.
type SavedQuery struct {
	ID        string `json:"id"`
	Folder    string `json:"folder"`
	Title     string `json:"title"`
	ConnID    string `json:"connId"`
	SQLText   string `json:"sqlText"`
	UpdatedAt string `json:"updatedAt"`
}

// savedQueriesMigration returns version 2 of the database module schema for saved queries.
func savedQueriesMigration() store.Migration {
	return store.Migration{
		Version: 2,
		DDL: `CREATE TABLE IF NOT EXISTS saved_queries (
			id TEXT PRIMARY KEY,
			folder TEXT NOT NULL DEFAULT '',
			title TEXT NOT NULL,
			conn_id TEXT NOT NULL DEFAULT '',
			sql_text TEXT NOT NULL,
			updated_at TEXT NOT NULL
		);`,
	}
}

// ListSavedQueries returns saved queries scoped to connID plus global queries,
// or all saved queries when connID is empty.
func (api *DBAPI) ListSavedQueries(connID string) ([]SavedQuery, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	trimmed := strings.TrimSpace(connID)
	var query string
	var args []any
	if trimmed == "" {
		query = `SELECT id, folder, title, conn_id, sql_text, updated_at FROM saved_queries ORDER BY folder, title, id`
	} else {
		query = `SELECT id, folder, title, conn_id, sql_text, updated_at FROM saved_queries WHERE conn_id = ? OR conn_id = '' ORDER BY folder, title, id`
		args = []any{trimmed}
	}
	rows, err := deps.DB.SQL().QueryContext(context.Background(), query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := make([]SavedQuery, 0)
	for rows.Next() {
		var q SavedQuery
		if err := rows.Scan(&q.ID, &q.Folder, &q.Title, &q.ConnID, &q.SQLText, &q.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, q)
	}
	return out, rows.Err()
}

// SaveQuery creates or updates a saved SQL query in the database module store.
func (api *DBAPI) SaveQuery(q SavedQuery) (SavedQuery, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return SavedQuery{}, err
	}
	q.Folder = strings.TrimSpace(q.Folder)
	q.Title = strings.TrimSpace(q.Title)
	q.ConnID = strings.TrimSpace(q.ConnID)
	if q.Title == "" || strings.TrimSpace(q.SQLText) == "" {
		return SavedQuery{}, fmt.Errorf("query title and SQL text are required")
	}
	q.ID = strings.TrimSpace(q.ID)
	if q.ID == "" {
		id, err := store.NewSecretRef("sq")
		if err != nil {
			return SavedQuery{}, err
		}
		q.ID = id
	}
	q.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	_, err = deps.DB.SQL().ExecContext(context.Background(),
		`INSERT INTO saved_queries (id, folder, title, conn_id, sql_text, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET
		   folder = excluded.folder,
		   title = excluded.title,
		   conn_id = excluded.conn_id,
		   sql_text = excluded.sql_text,
		   updated_at = excluded.updated_at`,
		q.ID, q.Folder, q.Title, q.ConnID, q.SQLText, q.UpdatedAt,
	)
	if err != nil {
		return SavedQuery{}, err
	}
	return q, nil
}

// DeleteSavedQuery removes a saved SQL query by ID.
func (api *DBAPI) DeleteSavedQuery(id string) error {
	_, deps, err := api.m.state()
	if err != nil {
		return err
	}
	trimmed := strings.TrimSpace(id)
	if trimmed == "" {
		return fmt.Errorf("saved query id is required")
	}
	_, err = deps.DB.SQL().ExecContext(context.Background(), `DELETE FROM saved_queries WHERE id = ?`, trimmed)
	return err
}

// GetDBTableDDL returns native or reconstructed CREATE TABLE DDL and index metadata for table.
func (api *DBAPI) GetDBTableDDL(connID, table string) (db.TableDDL, error) {
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return db.TableDDL{}, err
	}
	c, pw, err := deps.ResolveConn(connID)
	if err != nil {
		return db.TableDDL{}, err
	}
	parentCtx := deps.StopCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(parentCtx, 15*time.Second)
	defer cancel()
	return sqlMgr.GetTableDDL(ctx, c, pw, table)
}

// PreviewTableCreateSQL builds a validated, dialect-aware CREATE TABLE SQL preview without executing it.
func (api *DBAPI) PreviewTableCreateSQL(engine, table string, cols []db.ColumnSpec) (string, error) {
	return db.BuildCreateTableSQL(engine, table, cols)
}

// PreviewTableAlterSQL builds a validated, dialect-aware ALTER TABLE / index SQL preview without executing it.
func (api *DBAPI) PreviewTableAlterSQL(engine, table string, op db.TableAlterOp) (string, error) {
	return db.BuildAlterTableSQL(engine, table, op)
}

// ExportSchemaDiffSQL formats a SchemaDiff into a previewable, comment-sanitized SQL migration script.
func (api *DBAPI) ExportSchemaDiffSQL(engine string, diff db.SchemaDiff) string {
	return db.ExportSchemaDiffSQL(engine, diff)
}

// ListDBSchemas returns non-system schema names for Postgres connections (empty slice for SQLite/MySQL).
func (api *DBAPI) ListDBSchemas(connID string) ([]string, error) {
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	c, pw, err := deps.ResolveConn(connID)
	if err != nil {
		return nil, err
	}
	return sqlMgr.ListSchemas(c, pw)
}

// ListDBTablesInSchema returns table names for connID, optionally filtered to a single Postgres schema.
func (api *DBAPI) ListDBTablesInSchema(connID, schema string) ([]string, error) {
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	c, pw, err := deps.ResolveConn(connID)
	if err != nil {
		return nil, err
	}
	return sqlMgr.ListTablesInSchema(c, pw, schema)
}

// RunDBQueryWithTimeout executes a SQL query with an explicit timeout in seconds (1s-300s, default 30s).
func (api *DBAPI) RunDBQueryWithTimeout(queryID, connID, sqlText string, limit, offset, timeoutSec int) (db.QueryResult, error) {
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return db.QueryResult{}, err
	}
	c, pw, err := deps.ResolveConn(connID)
	if err != nil {
		return db.QueryResult{}, err
	}
	res, viaDaemon, err := api.m.runDBQuery(deps, sqlMgr, queryID, c, pw, sqlText, limit, offset, timeoutSec)
	if viaDaemon {
		api.m.recordLocalPoolUsage(c, 1)
	} else {
		api.m.recordPoolUsage(deps, c)
	}
	if err == nil {
		_ = deps.DB.RecordQueryHistory(connID, sqlText, res.DurationMs)
	}
	return res, err
}
