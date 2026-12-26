package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/store"
)

func isDBProdEnv(env string) bool {
	return db.IsProdEnv(env)
}

func dbCallCtx(deps Deps, timeout time.Duration) (context.Context, context.CancelFunc) {
	parent := deps.StopCtx
	if parent == nil {
		parent = context.Background()
	}
	return context.WithTimeout(parent, timeout)
}

func dbSafeMode(deps Deps) bool {
	if deps.Config == nil {
		return true
	}
	return deps.Config().SafeModeDefault
}

// ListDBDatabases lists databases/catalogs visible on the given connection.
func (api *DBAPI) ListDBDatabases(connID string) ([]db.DatabaseInfo, error) {
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	c, pw, err := deps.ResolveConn(connID)
	if err != nil {
		return nil, err
	}
	ctx, cancel := dbCallCtx(deps, 15*time.Second)
	defer cancel()
	return sqlMgr.ListDatabases(ctx, c, pw)
}

// CreateDBDatabase creates a database on a MySQL or Postgres connection.
// Blocks read-only connections and requires confirmProd on production connections.
func (api *DBAPI) CreateDBDatabase(connID, name, charset, collation string) error {
	return api.CreateDBDatabaseConfirmed(connID, name, charset, collation, false)
}

// CreateDBDatabaseConfirmed creates a database with explicit production confirmation.
// Blocks read-only connections and refuses production connections unless confirmProd is true.
func (api *DBAPI) CreateDBDatabaseConfirmed(connID, name, charset, collation string, confirmProd bool) error {
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return err
	}
	c, pw, err := deps.ResolveConn(connID)
	if err != nil {
		return err
	}
	if c.ReadOnly {
		return fmt.Errorf("connection %q is read-only", c.Label)
	}
	if isDBProdEnv(c.Env) && !confirmProd {
		return fmt.Errorf("blocked: creating database on production connection %q requires explicit confirmation", c.Label)
	}
	ctx, cancel := dbCallCtx(deps, 15*time.Second)
	defer cancel()
	return sqlMgr.CreateDatabaseWithOptions(ctx, c, pw, name, charset, collation)
}

// DropDBDatabase drops a non-system database.
// Blocks read-only connections and refuses production connections unless confirmProd is true.
func (api *DBAPI) DropDBDatabase(connID, name string, confirmProd bool) error {
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return err
	}
	c, pw, err := deps.ResolveConn(connID)
	if err != nil {
		return err
	}
	if c.ReadOnly {
		return fmt.Errorf("connection %q is read-only", c.Label)
	}
	if isDBProdEnv(c.Env) && !confirmProd {
		return fmt.Errorf("blocked: dropping database on production connection %q requires explicit confirmation", c.Label)
	}
	ctx, cancel := dbCallCtx(deps, 15*time.Second)
	defer cancel()
	return sqlMgr.DropDatabase(ctx, c, pw, name)
}

// ListDBObjects returns tables, views, triggers, routines, and events for a database/schema.
func (api *DBAPI) ListDBObjects(connID, database, schema string) ([]db.DBObjectInfo, error) {
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	c, pw, err := deps.ResolveConn(connID)
	if err != nil {
		return nil, err
	}
	ctx, cancel := dbCallCtx(deps, 15*time.Second)
	defer cancel()
	return sqlMgr.ListObjects(ctx, c, pw, database, schema)
}

// GetDBObjectDDL returns CREATE DDL for a table, view, trigger, routine, or event.
func (api *DBAPI) GetDBObjectDDL(connID, database, schema, kind, name string) (string, error) {
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return "", err
	}
	c, pw, err := deps.ResolveConn(connID)
	if err != nil {
		return "", err
	}
	ctx, cancel := dbCallCtx(deps, 15*time.Second)
	defer cancel()
	return sqlMgr.GetObjectDDL(ctx, c, pw, database, schema, kind, name)
}

// GetDBTableFullSchema returns complete table metadata for the visual DDL designer.
func (api *DBAPI) GetDBTableFullSchema(connID, database, table string) (db.TableFullSchema, error) {
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return db.TableFullSchema{}, err
	}
	c, pw, err := deps.ResolveConn(connID)
	if err != nil {
		return db.TableFullSchema{}, err
	}
	ctx, cancel := dbCallCtx(deps, 15*time.Second)
	defer cancel()
	return sqlMgr.GetTableFullSchema(ctx, c, pw, database, table)
}

// PreviewTableAlterBatchSQL generates dialect-aware DDL statements for a batch of table alteration ops.
func (api *DBAPI) PreviewTableAlterBatchSQL(engine, table string, ops []db.TableAlterOp) ([]string, error) {
	return db.BuildTableAlterBatchSQL(engine, table, ops)
}

// ApplyDBTableDDL executes DDL statements against database.
// Blocks read-only connections, enforces Safe Mode validation, and requires confirmProd on production.
func (api *DBAPI) ApplyDBTableDDL(connID, database string, statements []string, confirmProd bool) error {
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return err
	}
	c, pw, err := deps.ResolveConn(connID)
	if err != nil {
		return err
	}
	if c.ReadOnly {
		return fmt.Errorf("connection %q is read-only", c.Label)
	}
	if isDBProdEnv(c.Env) && !confirmProd {
		return fmt.Errorf("blocked: applying DDL on production connection %q requires explicit confirmation", c.Label)
	}
	if len(statements) == 0 {
		return fmt.Errorf("no DDL statements provided")
	}
	if dbSafeMode(deps) {
		for i, stmt := range statements {
			if verr := db.ValidateQuery(stmt, false, true); verr != nil {
				return fmt.Errorf("safe mode blocked DDL statement %d: %w", i+1, verr)
			}
		}
	}
	ctx, cancel := dbCallCtx(deps, 30*time.Second)
	defer cancel()
	return sqlMgr.ApplyTableDDL(ctx, c, pw, database, statements)
}

// MaintainDBTables runs an allowlisted table maintenance op (analyze, optimize, check, truncate, drop).
// Blocks read-only connections and requires confirmProd on production for truncate, drop, and optimize.
func (api *DBAPI) MaintainDBTables(connID, database string, tables []string, op string, confirmProd bool) ([]string, error) {
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	c, pw, err := deps.ResolveConn(connID)
	if err != nil {
		return nil, err
	}
	normOp := strings.ToLower(strings.TrimSpace(op))
	destructive := normOp == "truncate" || normOp == "drop" || normOp == "optimize"
	if destructive && c.ReadOnly {
		return nil, fmt.Errorf("connection %q is read-only: %s is not allowed", c.Label, normOp)
	}
	if destructive && isDBProdEnv(c.Env) && !confirmProd {
		return nil, fmt.Errorf("blocked: %s on production connection %q requires explicit confirmation", normOp, c.Label)
	}
	ctx, cancel := dbCallCtx(deps, 30*time.Second)
	defer cancel()
	return sqlMgr.MaintainTables(ctx, c, pw, database, tables, normOp)
}

// FormatDBRows formats tabular rows into insert, update, tsv, markdown, csv, or json text.
func (api *DBAPI) FormatDBRows(engine, table string, columns []string, rows [][]any, pkCols []string, format string) (string, error) {
	return db.FormatRows(engine, table, columns, rows, pkCols, format)
}

// RunDBQueryInDatabase executes a query scoped to database with an explicit timeout and records history.
func (api *DBAPI) RunDBQueryInDatabase(queryID, connID, database, sqlText string, limit, offset, timeoutSec int) (db.QueryResult, error) {
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return db.QueryResult{}, err
	}
	c, pw, err := deps.ResolveConn(connID)
	if err != nil {
		return db.QueryResult{}, err
	}
	c = db.WithDatabase(c, database)
	res, err := sqlMgr.RunQueryWithTimeout(queryID, c, pw, sqlText, dbSafeMode(deps), limit, offset, timeoutSec)
	if err == nil && deps.DB != nil {
		_ = deps.DB.RecordQueryHistory(connID, sqlText, res.DurationMs)
	}
	return res, err
}

// DescribeDBTableInDatabase returns column metadata for table inside database.
func (api *DBAPI) DescribeDBTableInDatabase(connID, database, table string) ([]db.ColumnInfo, error) {
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	c, pw, err := deps.ResolveConn(connID)
	if err != nil {
		return nil, err
	}
	return sqlMgr.DescribeTable(db.WithDatabase(c, database), pw, table)
}

// GetDBERDiagramInDatabase returns the ER diagram for database.
func (api *DBAPI) GetDBERDiagramInDatabase(connID, database string) (db.ERDiagram, error) {
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return db.ERDiagram{}, err
	}
	c, pw, err := deps.ResolveConn(connID)
	if err != nil {
		return db.ERDiagram{}, err
	}
	return sqlMgr.BuildERDiagram(db.WithDatabase(c, database), pw)
}

// ExplainDBQueryInDatabase runs a strictly read-only EXPLAIN against database.
func (api *DBAPI) ExplainDBQueryInDatabase(connID, database, sqlText string) (db.QueryPlan, error) {
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return db.QueryPlan{}, err
	}
	if err := db.ValidateQuery(sqlText, true, true); err != nil {
		return db.QueryPlan{}, err
	}
	c, pw, err := deps.ResolveConn(connID)
	if err != nil {
		return db.QueryPlan{}, err
	}
	ctx, cancel := dbCallCtx(deps, 30*time.Second)
	defer cancel()
	return sqlMgr.ExplainQuery(ctx, db.WithDatabase(c, database), pw, sqlText)
}

// ExplainDBQueryAnalyzeInDatabase executes a rollback-wrapped EXPLAIN ANALYZE against database.
// Refuses production connections unless confirmProd is true.
func (api *DBAPI) ExplainDBQueryAnalyzeInDatabase(connID, database, sqlText string, confirmProd bool) (db.QueryPlan, error) {
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return db.QueryPlan{}, err
	}
	c, pw, err := deps.ResolveConn(connID)
	if err != nil {
		return db.QueryPlan{}, err
	}
	if isDBProdEnv(c.Env) && !confirmProd {
		return db.QueryPlan{}, fmt.Errorf("blocked: EXPLAIN ANALYZE on production connection %q requires explicit confirmation", c.Label)
	}
	ctx, cancel := dbCallCtx(deps, 30*time.Second)
	defer cancel()
	return sqlMgr.ExplainQueryAnalyze(ctx, db.WithDatabase(c, database), pw, sqlText, confirmProd)
}

// ApplyDBBatchEditsInDatabase applies staged row edits atomically against database.
// Enforces read-only locks and explicit confirmation on production connections.
func (api *DBAPI) ApplyDBBatchEditsInDatabase(connID, database, table string, edits []db.RowEdit, confirmProd bool) error {
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return err
	}
	c, pw, err := deps.ResolveConn(connID)
	if err != nil {
		return err
	}
	if c.ReadOnly {
		return fmt.Errorf("connection %q is read-only", c.Label)
	}
	if isDBProdEnv(c.Env) && !confirmProd {
		return fmt.Errorf("production database batch edit requires explicit confirmation")
	}
	return sqlMgr.ApplyBatchEdits(db.WithDatabase(c, database), pw, table, edits)
}

// InsertDBRowInDatabase inserts one row into table inside database.
func (api *DBAPI) InsertDBRowInDatabase(connID, database, table string, values map[string]any) error {
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return err
	}
	c, pw, err := deps.ResolveConn(connID)
	if err != nil {
		return err
	}
	if c.ReadOnly {
		return fmt.Errorf("connection %q is read-only", c.Label)
	}
	if db.IsProdEnv(c.Env) {
		return fmt.Errorf("blocked: row insert on production connection %q requires explicit confirmation", c.Label)
	}
	return sqlMgr.InsertRow(db.WithDatabase(c, database), pw, table, values)
}

// UpdateDBRowByKeyInDatabase updates a single cell identified by primary key inside database.
func (api *DBAPI) UpdateDBRowByKeyInDatabase(connID, database, table string, pkValues map[string]any, targetCol string, newVal any) error {
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return err
	}
	c, pw, err := deps.ResolveConn(connID)
	if err != nil {
		return err
	}
	if c.ReadOnly {
		return fmt.Errorf("connection %q is read-only", c.Label)
	}
	if db.IsProdEnv(c.Env) {
		return fmt.Errorf("blocked: row update on production connection %q requires explicit confirmation", c.Label)
	}
	return sqlMgr.UpdateRowByKey(db.WithDatabase(c, database), pw, table, pkValues, targetCol, newVal)
}

// DeleteDBRowByKeyInDatabase deletes a single row identified by primary key inside database.
func (api *DBAPI) DeleteDBRowByKeyInDatabase(connID, database, table string, pkValues map[string]any) error {
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return err
	}
	c, pw, err := deps.ResolveConn(connID)
	if err != nil {
		return err
	}
	if c.ReadOnly {
		return fmt.Errorf("connection %q is read-only", c.Label)
	}
	if db.IsProdEnv(c.Env) {
		return fmt.Errorf("blocked: row delete on production connection %q requires explicit confirmation", c.Label)
	}
	return sqlMgr.DeleteRowByKey(db.WithDatabase(c, database), pw, table, pkValues)
}

func (api *DBAPI) runTestConnectionDetailed(sqlMgr *db.Manager, deps Deps, c store.DBConnection, password string) (db.ConnectionTestResult, error) {
	ctx, cancel := dbCallCtx(deps, 10*time.Second)
	defer cancel()

	// Preserve typed SSH TOFU challenges across internal/db secret scrubbing.
	if strings.TrimSpace(c.SSHHostID) != "" && deps.DialSSH != nil {
		var (
			tofuMu  sync.Mutex
			tofuErr error
		)
		mgr := db.NewManager(func(dctx context.Context, sshHostID, network, addr string) (net.Conn, error) {
			nc, derr := deps.DialSSH(dctx, sshHostID, network, addr)
			if derr != nil {
				if wrapped := wrapTOFU(derr); !errors.Is(wrapped, derr) {
					tofuMu.Lock()
					tofuErr = wrapped
					tofuMu.Unlock()
				}
			}
			return nc, derr
		})
		res, err := mgr.TestConnectionDetailed(ctx, c, password)
		if err != nil {
			tofuMu.Lock()
			savedTOFU := tofuErr
			tofuMu.Unlock()
			if savedTOFU != nil {
				return res, savedTOFU
			}
			return res, wrapTOFU(err)
		}
		return res, nil
	}

	res, err := sqlMgr.TestConnectionDetailed(ctx, c, password)
	if err != nil {
		return res, wrapTOFU(err)
	}
	return res, nil
}

// TestDBConnectionDetailed tests a saved DB connection and returns latency, server version, SSH, and TLS details.
func (api *DBAPI) TestDBConnectionDetailed(id string) (db.ConnectionTestResult, error) {
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return db.ConnectionTestResult{}, err
	}
	c, pw, err := deps.ResolveConn(id)
	if err != nil {
		return db.ConnectionTestResult{}, err
	}
	return api.runTestConnectionDetailed(sqlMgr, deps, c, pw)
}

// TestDBConnectionDraft tests an unsaved or edited DB connection profile before saving.
// When password is empty and c.ID references a saved connection, the stored keyring secret is reused.
func (api *DBAPI) TestDBConnectionDraft(c store.DBConnection, password string) (db.ConnectionTestResult, error) {
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return db.ConnectionTestResult{}, err
	}
	c.ID = strings.TrimSpace(c.ID)
	c.Engine = strings.ToLower(strings.TrimSpace(c.Engine))
	c.DatabaseName = strings.TrimSpace(c.DatabaseName)
	c.FilePath = strings.TrimSpace(c.FilePath)
	c.Host = strings.TrimSpace(c.Host)
	c.Username = strings.TrimSpace(c.Username)
	c.SSHHostID = strings.TrimSpace(c.SSHHostID)

	switch c.Engine {
	case "sqlite":
		if c.FilePath == "" {
			return db.ConnectionTestResult{}, fmt.Errorf("SQLite connection requires a file path")
		}
	case "mysql", "mariadb", "postgres", "mssql":
		if c.Host == "" {
			c.Host = "127.0.0.1"
		}
		if strings.ContainsAny(c.Host, " \t\r\n/@") {
			return db.ConnectionTestResult{}, fmt.Errorf("invalid database host %q", c.Host)
		}
		if c.Port < 0 || c.Port > 65535 {
			return db.ConnectionTestResult{}, fmt.Errorf("invalid port %d (expected 1-65535)", c.Port)
		}
	default:
		return db.ConnectionTestResult{}, fmt.Errorf("unsupported database engine %q", c.Engine)
	}

	if password == "" && c.ID != "" && deps.DB != nil {
		existing, ok, gerr := deps.DB.GetDBConnection(c.ID)
		if gerr != nil {
			return db.ConnectionTestResult{}, gerr
		}
		if ok && existing.SecretRef != "" && deps.Secrets != nil {
			sec, serr := deps.Secrets.Get(existing.SecretRef)
			if serr != nil {
				if !store.IsSecretNotFound(serr) {
					return db.ConnectionTestResult{}, fmt.Errorf("read saved password for %q from Credential Manager: %w", existing.Label, serr)
				}
			} else {
				password = sec
			}
		}
	}

	return api.runTestConnectionDetailed(sqlMgr, deps, c, password)
}
