package app

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/plugins"
	"github.com/dev0hq/dev0/internal/store"
	"github.com/dev0hq/dev0/internal/workspace"
)

// LookupDBFKValues returns capped (<= 50) parameterized foreign-key autocomplete options.
func (api *DBAPI) LookupDBFKValues(connID string, req db.FKLookupRequest) (db.FKLookupResult, error) {
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return db.FKLookupResult{}, err
	}
	c, pw, err := deps.ResolveConn(connID)
	if err != nil {
		return db.FKLookupResult{}, err
	}
	parentCtx := deps.StopCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(parentCtx, 8*time.Second)
	defer cancel()
	return sqlMgr.LookupFKValues(ctx, c, pw, req)
}

// ExplainDBQueryPlan runs a unified EXPLAIN (or rollback-wrapped EXPLAIN ANALYZE when analyze=true).
// Production connections strictly require confirmProd=true when analyze=true.
func (api *DBAPI) ExplainDBQueryPlan(connID, database, sqlText string, analyze, confirmProd bool) (db.ExplainPlanResult, error) {
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return db.ExplainPlanResult{}, err
	}
	c, pw, err := deps.ResolveConn(connID)
	if err != nil {
		return db.ExplainPlanResult{}, err
	}
	if analyze && db.IsProdEnv(c.Env) && !confirmProd {
		return db.ExplainPlanResult{}, fmt.Errorf("blocked: EXPLAIN ANALYZE on production connection %q requires explicit confirmation", c.Label)
	}
	if err := db.ValidateQuery(sqlText, true, true); err != nil {
		return db.ExplainPlanResult{}, err
	}
	target := db.WithDatabase(c, database)
	parentCtx := deps.StopCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(parentCtx, 30*time.Second)
	defer cancel()
	return sqlMgr.ExplainQueryPlan(ctx, target, pw, sqlText, analyze, confirmProd)
}

// ListWorkspaceSQLQueries loads `.dev0/queries/*.sql` files with frontmatter metadata from projectDir.
func (api *DBAPI) ListWorkspaceSQLQueries(projectDir string) ([]workspace.WorkspaceSQLQuery, error) {
	if _, _, err := api.m.state(); err != nil {
		return nil, err
	}
	return workspace.ListWorkspaceQueries(projectDir)
}

// SaveWorkspaceSQLQuery atomically writes a `.dev0/queries/*.sql` file under projectDir.
func (api *DBAPI) SaveWorkspaceSQLQuery(projectDir string, q workspace.WorkspaceSQLQuery) (workspace.WorkspaceSQLQuery, error) {
	if _, _, err := api.m.state(); err != nil {
		return workspace.WorkspaceSQLQuery{}, err
	}
	return workspace.SaveWorkspaceQuery(projectDir, q)
}

// DeleteWorkspaceSQLQuery removes a `.dev0/queries/<fileName>` file after path-traversal checks.
func (api *DBAPI) DeleteWorkspaceSQLQuery(projectDir, fileName string) error {
	if _, _, err := api.m.state(); err != nil {
		return err
	}
	return workspace.DeleteWorkspaceQuery(projectDir, fileName)
}

// ListDBBackupSchedules returns persisted encrypted backup schedules (keyring refs only, zero passphrases).
func (api *DBAPI) ListDBBackupSchedules(connID string) ([]store.DBBackupSchedule, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	return deps.DB.ListDBBackupSchedules(connID)
}

// SaveDBBackupSchedule creates or updates a scheduled DEV0ENC1 encrypted backup policy.
// Any provided passphrase is stored exclusively in the OS keyring under an opaque reference.
func (api *DBAPI) SaveDBBackupSchedule(sched store.DBBackupSchedule, passphrase string) (store.DBBackupSchedule, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return store.DBBackupSchedule{}, err
	}
	if deps.Secrets == nil {
		return store.DBBackupSchedule{}, fmt.Errorf("OS keyring secret store is unavailable")
	}
	sched.ConnectionID = strings.TrimSpace(sched.ConnectionID)
	conn, ok, err := deps.DB.GetDBConnection(sched.ConnectionID)
	if err != nil {
		return store.DBBackupSchedule{}, err
	}
	if !ok {
		return store.DBBackupSchedule{}, fmt.Errorf("database connection %q not found", sched.ConnectionID)
	}
	if strings.EqualFold(conn.Engine, "redis") {
		return store.DBBackupSchedule{}, fmt.Errorf("scheduled SQL backups are not supported for redis")
	}
	if err := db.ValidateBackupScheduleCron(sched.Cron); err != nil {
		return store.DBBackupSchedule{}, err
	}
	if strings.TrimSpace(sched.BackupDir) == "" {
		sched.BackupDir = deps.Config().BackupDir
	}
	if err := validateSafeBackupDir(sched.BackupDir, deps.Paths.BackupsDir); err != nil {
		return store.DBBackupSchedule{}, err
	}
	sched.BackupDir = filepath.Clean(strings.TrimSpace(sched.BackupDir))
	if strings.TrimSpace(sched.Label) == "" {
		sched.Label = conn.Label + " encrypted backup"
	}

	var existingRef string
	if strings.TrimSpace(sched.ID) == "" {
		id, err := store.NewSecretRef("bsched")
		if err != nil {
			return store.DBBackupSchedule{}, err
		}
		sched.ID = id
	} else if existing, found, gerr := deps.DB.GetDBBackupSchedule(sched.ID); gerr != nil {
		return store.DBBackupSchedule{}, gerr
	} else if found {
		existingRef = existing.PassphraseRef
	}
	sched.PassphraseRef = existingRef

	createdSecret := false
	if strings.TrimSpace(passphrase) != "" {
		if sched.PassphraseRef == "" {
			ref, err := store.NewSecretRef("bakpass")
			if err != nil {
				return store.DBBackupSchedule{}, err
			}
			sched.PassphraseRef = ref
			createdSecret = true
		}
		if err := deps.Secrets.Set(sched.PassphraseRef, passphrase); err != nil {
			return store.DBBackupSchedule{}, fmt.Errorf("store backup passphrase in OS keyring: %w", err)
		}
	}
	if sched.PassphraseRef == "" {
		return store.DBBackupSchedule{}, fmt.Errorf("backup encryption passphrase is required for a new schedule")
	}
	if err := deps.DB.SaveDBBackupSchedule(sched); err != nil {
		if createdSecret {
			_ = deps.Secrets.Delete(sched.PassphraseRef)
		}
		return store.DBBackupSchedule{}, err
	}
	saved, _, err := deps.DB.GetDBBackupSchedule(sched.ID)
	if err != nil {
		return sched, nil
	}
	return saved, nil
}

// DeleteDBBackupSchedule deletes a backup schedule and removes its OS keyring passphrase entry.
func (api *DBAPI) DeleteDBBackupSchedule(id string) error {
	_, deps, err := api.m.state()
	if err != nil {
		return err
	}
	trimmed := strings.TrimSpace(id)
	if trimmed == "" {
		return fmt.Errorf("backup schedule id is required")
	}
	if existing, ok, gerr := deps.DB.GetDBBackupSchedule(trimmed); gerr == nil && ok && existing.PassphraseRef != "" && deps.Secrets != nil {
		_ = deps.Secrets.Delete(existing.PassphraseRef)
	}
	return deps.DB.DeleteDBBackupSchedule(trimmed)
}

// RunDBBackupScheduleNow immediately executes one scheduled DEV0ENC1 encrypted backup using the OS keyring passphrase.
func (api *DBAPI) RunDBBackupScheduleNow(id string) (db.ScheduledBackupRunResult, error) {
	done := BeginCriticalOp()
	defer done()
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return db.ScheduledBackupRunResult{}, err
	}
	sched, ok, err := deps.DB.GetDBBackupSchedule(id)
	if err != nil {
		return db.ScheduledBackupRunResult{}, err
	}
	if !ok {
		return db.ScheduledBackupRunResult{}, fmt.Errorf("backup schedule %q not found", id)
	}
	if err := validateSafeBackupDir(sched.BackupDir, deps.Paths.BackupsDir); err != nil {
		return db.ScheduledBackupRunResult{}, err
	}
	c, pw, err := deps.ResolveConn(sched.ConnectionID)
	if err != nil {
		return db.ScheduledBackupRunResult{}, err
	}
	parentCtx := deps.StopCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(parentCtx, 5*time.Minute)
	defer cancel()

	res, err := db.RunScheduledEncryptedBackup(ctx, sqlMgr, c, pw, sched, deps.Secrets)
	if err != nil {
		_ = deps.DB.RecordDBBackupScheduleRun(sched.ID, "error", err.Error(), "", time.Now().UTC().Format(time.RFC3339))
		deps.Log("backup", "err", fmt.Sprintf("scheduled encrypted backup %s failed: %s", sched.Label, store.Redact(err.Error())))
		return db.ScheduledBackupRunResult{}, err
	}
	_ = deps.DB.RecordDBBackupScheduleRun(sched.ID, "ok", "", res.FileName, res.ExecutedAt)
	deps.Log("backup", "ok", fmt.Sprintf("scheduled encrypted backup %s -> %s (%d rows, %d ms)", sched.Label, res.FileName, res.Rows, res.DurationMs))
	return res, nil
}

// PluginDBStreamResult collects bounded chunks returned by a `db:driver:stream` v5 plugin query.
type PluginDBStreamResult struct {
	PluginID  string                       `json:"pluginId"`
	Columns   []string                     `json:"columns,omitempty"`
	Chunks    []plugins.DBQueryStreamChunk `json:"chunks"`
	TotalRows int                          `json:"totalRows"`
	Truncated bool                         `json:"truncated,omitempty"`
}

// StreamDBQueryViaPlugin streams query results through an approved running v5 `db:driver:stream`
// plugin, strictly enforcing db.ValidateQuery Safe Mode checks and db.IsProdEnv confirmProd guards.
func (api *DBAPI) StreamDBQueryViaPlugin(pluginID, connID, sqlText string, batchSize, maxRows int, confirmProd bool) (PluginDBStreamResult, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return PluginDBStreamResult{}, err
	}
	trimmedSQL := strings.TrimSpace(sqlText)
	if trimmedSQL == "" {
		return PluginDBStreamResult{}, fmt.Errorf("sql query is required")
	}
	if strings.ContainsRune(trimmedSQL, '\x00') {
		return PluginDBStreamResult{}, fmt.Errorf("sql query must not contain null byte")
	}
	readOnly := false
	if strings.TrimSpace(connID) != "" {
		c, _, err := deps.ResolveConn(connID)
		if err != nil {
			return PluginDBStreamResult{}, err
		}
		readOnly = c.ReadOnly
		if db.IsProdEnv(c.Env) && !confirmProd {
			return PluginDBStreamResult{}, fmt.Errorf("blocked: streaming plugin query on production connection %q requires explicit confirmation", c.Label)
		}
	}
	safeMode := true
	if deps.Config != nil {
		safeMode = deps.Config().SafeModeDefault
	}
	if err := db.ValidateQuery(trimmedSQL, readOnly, safeMode); err != nil {
		return PluginDBStreamResult{}, err
	}
	if err := plugins.CheckPluginDBQueryNoSQL(trimmedSQL, safeMode); err != nil {
		return PluginDBStreamResult{}, err
	}
	if deps.Host == nil {
		return PluginDBStreamResult{}, moduleDisabledError("plugins")
	}
	modAny, ok := deps.Host.Get("plugins")
	if !ok {
		return PluginDBStreamResult{}, moduleDisabledError("plugins")
	}
	pm, ok := modAny.(*PluginsModule)
	if !ok || pm == nil {
		return PluginDBStreamResult{}, moduleDisabledError("plugins")
	}

	out := PluginDBStreamResult{
		PluginID: strings.TrimSpace(pluginID),
		Chunks:   make([]plugins.DBQueryStreamChunk, 0),
	}
	total, err := pm.streamDBQueryForHost(nonNilContext(deps.StopCtx), pluginID, plugins.DBQueryStreamRequest{
		ConnectionID: strings.TrimSpace(connID),
		SQL:          trimmedSQL,
		BatchSize:    batchSize,
		MaxRows:      maxRows,
	}, func(chunk plugins.DBQueryStreamChunk) error {
		if len(out.Columns) == 0 && len(chunk.Columns) > 0 {
			out.Columns = append([]string(nil), chunk.Columns...)
		}
		if chunk.Truncated {
			out.Truncated = true
		}
		out.Chunks = append(out.Chunks, chunk)
		return nil
	})
	if err != nil {
		return PluginDBStreamResult{}, err
	}
	out.TotalRows = total
	return out, nil
}
