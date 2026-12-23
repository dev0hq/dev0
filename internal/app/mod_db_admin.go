package app

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/db"
)

// GetDBServerSummary returns high-level engine, uptime, and session identity metadata.
func (api *DBAPI) GetDBServerSummary(connID string) (db.ServerSummary, error) {
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return db.ServerSummary{}, err
	}
	c, pw, err := deps.ResolveConn(connID)
	if err != nil {
		return db.ServerSummary{}, err
	}
	ctx, cancel := dbCallCtx(deps, 15*time.Second)
	defer cancel()
	return sqlMgr.GetServerSummary(ctx, c, pw)
}

// ListDBServerProcesses returns active server sessions/queries (empty slice on SQLite).
func (api *DBAPI) ListDBServerProcesses(connID string) ([]db.ServerProcess, error) {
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
	return sqlMgr.ListServerProcesses(ctx, c, pw)
}

// KillDBServerProcess cancels an active server query/process by ID.
// Blocks read-only connections and requires confirmProd on production connections.
func (api *DBAPI) KillDBServerProcess(connID, processID string, confirmProd bool) error {
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return err
	}
	c, pw, err := deps.ResolveConn(connID)
	if err != nil {
		return err
	}
	if c.ReadOnly {
		return fmt.Errorf("blocked by read-only lock: cannot kill server process on %q", c.Label)
	}
	if isDBProdEnv(c.Env) && !confirmProd {
		return fmt.Errorf("blocked: killing server process on production connection %q requires explicit confirmation", c.Label)
	}
	ctx, cancel := dbCallCtx(deps, 15*time.Second)
	defer cancel()
	return sqlMgr.KillServerProcess(ctx, c, pw, processID)
}

// ListDBServerVariables returns server variables (or PRAGMAs on SQLite), filtered case-insensitively.
func (api *DBAPI) ListDBServerVariables(connID, filter string) ([]db.ServerKV, error) {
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
	return sqlMgr.ListServerVariables(ctx, c, pw, filter)
}

// ListDBServerStatus returns runtime server metrics (or storage/object stats on SQLite), filtered case-insensitively.
func (api *DBAPI) ListDBServerStatus(connID, filter string) ([]db.ServerKV, error) {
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
	return sqlMgr.ListServerStatus(ctx, c, pw, filter)
}

// ListDBServerUsers returns database accounts/roles (empty slice on SQLite or MySQL permission errors).
func (api *DBAPI) ListDBServerUsers(connID string) ([]db.ServerUser, error) {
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
	return sqlMgr.ListServerUsers(ctx, c, pw)
}

// ExportDBSQLAdvanced writes a pure-Go streaming SQL schema/data dump with optional gzip compression.
// Validates opts.OutPath against traversal/symlinks/UNC/relative paths, tracks a critical op, and emits db:export-progress.
func (api *DBAPI) ExportDBSQLAdvanced(connID string, opts db.SQLExportOptions) (db.ExportResult, error) {
	done := BeginCriticalOp()
	defer done()
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return db.ExportResult{}, err
	}
	if strings.TrimSpace(opts.OutPath) != "" {
		cleanPath, verr := validateExportOutputPath(opts.OutPath)
		if verr != nil {
			return db.ExportResult{}, verr
		}
		opts.OutPath = cleanPath
	} else {
		return db.ExportResult{}, fmt.Errorf("export output path is empty")
	}
	c, pw, err := deps.ResolveConn(connID)
	if err != nil {
		return db.ExportResult{}, err
	}
	ctx, cancel := dbCallCtx(deps, 5*time.Minute)
	defer cancel()
	res, err := sqlMgr.ExportSQLAdvanced(ctx, c, pw, opts, func(p db.ExportProgress) {
		if deps.EventsEmit != nil {
			deps.EventsEmit("db:export-progress", p)
		}
	})
	if err != nil {
		return db.ExportResult{}, err
	}
	if deps.Log != nil {
		deps.Log("db", "ok", fmt.Sprintf("exported SQL dump (%d rows, %s) to %s (%d ms)", res.Rows, res.Format, filepath.Base(res.OutPath), res.DurationMs))
	}
	return res, nil
}
