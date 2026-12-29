package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/db"
)

func validateExportOutputPath(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", fmt.Errorf("export output path is empty")
	}
	if strings.ContainsAny(trimmed, "\x00\r\n") || isUNCOrDevicePath(trimmed) {
		return "", fmt.Errorf("invalid or network export output path")
	}
	if !filepath.IsAbs(trimmed) {
		return "", fmt.Errorf("export output path must be absolute")
	}
	for _, seg := range strings.FieldsFunc(trimmed, func(r rune) bool { return r == '/' || r == '\\' }) {
		if seg == ".." {
			return "", fmt.Errorf("export output path must not contain traversal segments")
		}
	}
	clean := filepath.Clean(trimmed)
	if info, err := os.Lstat(clean); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("refusing to write export through symlink %q", filepath.Base(clean))
		}
		if info.IsDir() {
			return "", fmt.Errorf("export output path points to a directory")
		}
	}
	parent := filepath.Dir(clean)
	if err := rejectSymlink(parent); err != nil {
		return "", err
	}
	pInfo, err := os.Stat(parent)
	if err != nil {
		return "", fmt.Errorf("export destination directory: %w", err)
	}
	if !pInfo.IsDir() {
		return "", fmt.Errorf("export destination parent is not a directory")
	}
	canon, err := canonicalPath(clean)
	if err != nil {
		return "", fmt.Errorf("resolve export output path: %w", err)
	}
	if canon == filepath.Dir(canon) {
		return "", fmt.Errorf("export output path cannot be a filesystem root")
	}
	if runtime.GOOS == "windows" {
		lower := strings.ToLower(canon)
		for _, env := range []string{"SystemRoot", "ProgramFiles", "ProgramFiles(x86)"} {
			if rawBase := strings.TrimSpace(os.Getenv(env)); rawBase != "" {
				base := strings.ToLower(filepath.Clean(rawBase))
				if baseCanon, cerr := canonicalPath(rawBase); cerr == nil {
					base = strings.ToLower(baseCanon)
				}
				if lower == base || strings.HasPrefix(lower, base+string(filepath.Separator)) {
					return "", fmt.Errorf("export output path cannot be inside %s", env)
				}
			}
		}
	}
	return canon, nil
}

// ExplainDBQuery runs a safe read-only EXPLAIN against connID and returns a structured QueryPlan.
func (api *DBAPI) ExplainDBQuery(connID, sqlText string) (db.QueryPlan, error) {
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
	parentCtx := deps.StopCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(parentCtx, 30*time.Second)
	defer cancel()
	start := time.Now()
	plan, err := sqlMgr.ExplainQuery(ctx, c, pw, sqlText)
	recordSQLTraceActivity(deps, c, "EXPLAIN "+sqlText, time.Since(start).Milliseconds(), err)
	return plan, err
}

// ExplainDBQueryAnalyze executes a rollback-wrapped EXPLAIN ANALYZE for a single read-only query.
// Production connections are blocked unless confirmProd is explicitly set to true.
func (api *DBAPI) ExplainDBQueryAnalyze(connID, sqlText string, confirmProd bool) (db.QueryPlan, error) {
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return db.QueryPlan{}, err
	}
	c, pw, err := deps.ResolveConn(connID)
	if err != nil {
		return db.QueryPlan{}, err
	}
	if db.IsProdEnv(c.Env) && !confirmProd {
		return db.QueryPlan{}, fmt.Errorf("blocked: EXPLAIN ANALYZE on production connection %q requires explicit confirmation", c.Label)
	}
	parentCtx := deps.StopCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(parentCtx, 30*time.Second)
	defer cancel()
	start := time.Now()
	plan, err := sqlMgr.ExplainQueryAnalyze(ctx, c, pw, sqlText, confirmProd)
	recordSQLTraceActivity(deps, c, "EXPLAIN ANALYZE "+sqlText, time.Since(start).Milliseconds(), err)
	return plan, err
}

// PreviewDBTableWithOptions selects rows from table with validated sort and parameterized filters.
func (api *DBAPI) PreviewDBTableWithOptions(connID, table string, opts db.TablePreviewOptions) (db.QueryResult, error) {
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return db.QueryResult{}, err
	}
	c, pw, err := deps.ResolveConn(connID)
	if err != nil {
		return db.QueryResult{}, err
	}
	start := time.Now()
	res, err := sqlMgr.PreviewTableWithOptions(c, pw, table, opts)
	dur := res.DurationMs
	if err != nil || dur <= 0 {
		dur = time.Since(start).Milliseconds()
	}
	recordSQLTraceActivity(deps, c, "PREVIEW "+table, dur, err)
	return res, err
}

// ExportQueryToFile streams a read-only query result directly to outPath in csv, json, or sql format.
// It guards against traversal/symlinks/UNC/relative paths, tracks a critical operation, and emits db:export-progress.
func (api *DBAPI) ExportQueryToFile(connID, query, format, outPath string) (db.ExportResult, error) {
	done := BeginCriticalOp()
	defer done()
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return db.ExportResult{}, err
	}
	if err := db.ValidateQuery(query, true, true); err != nil {
		return db.ExportResult{}, err
	}
	cleanPath, err := validateExportOutputPath(outPath)
	if err != nil {
		return db.ExportResult{}, err
	}
	c, pw, err := deps.ResolveConn(connID)
	if err != nil {
		return db.ExportResult{}, err
	}
	parentCtx := deps.StopCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(parentCtx, 5*time.Minute)
	defer cancel()
	res, err := sqlMgr.StreamExportQuery(ctx, c, pw, query, format, cleanPath, func(p db.ExportProgress) {
		if deps.EventsEmit != nil {
			deps.EventsEmit("db:export-progress", p)
		}
	})
	if err != nil {
		return db.ExportResult{}, err
	}
	deps.Log("db", "ok", fmt.Sprintf("exported %d rows (%s) to %s (%d ms)", res.Rows, res.Format, filepath.Base(res.OutPath), res.DurationMs))
	return res, nil
}

func (api *DBAPI) DiffDBSchemas(sourceConnID, targetConnID string) (db.SchemaDiff, error) {
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return db.SchemaDiff{}, err
	}
	sc, spw, err := deps.ResolveConn(sourceConnID)
	if err != nil {
		return db.SchemaDiff{}, err
	}
	tc, tpw, err := deps.ResolveConn(targetConnID)
	if err != nil {
		return db.SchemaDiff{}, err
	}
	src, err := sqlMgr.LoadSchemaMap(sc, spw)
	if err != nil {
		return db.SchemaDiff{}, err
	}
	tgt, err := sqlMgr.LoadSchemaMap(tc, tpw)
	if err != nil {
		return db.SchemaDiff{}, err
	}
	return db.CompareSchemasForEngine(src, tgt, sc.Engine), nil
}

func (api *DBAPI) GetDBTableDetails(connID, table string) (db.TableDetails, error) {
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return db.TableDetails{}, err
	}
	c, pw, err := deps.ResolveConn(connID)
	if err != nil {
		return db.TableDetails{}, err
	}
	return sqlMgr.GetTableDetails(c, pw, table)
}

func (api *DBAPI) UpdateDBRowByKey(connID, table string, pkValues map[string]any, targetCol string, newVal any) error {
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
	return sqlMgr.UpdateRowByKey(c, pw, table, pkValues, targetCol, newVal)
}

func (api *DBAPI) DeleteDBRowByKey(connID, table string, pkValues map[string]any) error {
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
	return sqlMgr.DeleteRowByKey(c, pw, table, pkValues)
}

func (api *DBAPI) ApplyDBBatchEdits(connID, table string, edits []db.RowEdit) error {
	return api.ApplyDBBatchEditsConfirmed(connID, table, edits, false)
}

// ApplyDBBatchEditsConfirmed applies staged row edits atomically inside a transaction,
// enforcing read-only locks and explicit confirmation on production connections.
func (api *DBAPI) ApplyDBBatchEditsConfirmed(connID, table string, edits []db.RowEdit, confirmProd bool) error {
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
	if db.IsProdEnv(c.Env) && !confirmProd {
		return fmt.Errorf("production database batch edit requires explicit confirmation")
	}
	return sqlMgr.ApplyBatchEdits(c, pw, table, edits)
}

// PreviewDBBatchEditsSQL formats staged row edits into a transaction-wrapped SQL preview without executing them.
func (api *DBAPI) PreviewDBBatchEditsSQL(connID, table string, edits []db.RowEdit) (string, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return "", err
	}
	c, _, err := deps.ResolveConn(connID)
	if err != nil {
		return "", err
	}
	return db.PreviewBatchEditsSQL(c.Engine, table, edits)
}

func (api *DBAPI) GetDBERDiagram(connID string) (db.ERDiagram, error) {
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return db.ERDiagram{}, err
	}
	c, pw, err := deps.ResolveConn(connID)
	if err != nil {
		return db.ERDiagram{}, err
	}
	return sqlMgr.BuildERDiagram(c, pw)
}

func (api *DBAPI) InsertDBRow(connID, table string, values map[string]any) error {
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
	return sqlMgr.InsertRow(c, pw, table, values)
}

func (api *DBAPI) ImportSQLDump(connID, filePath string) (db.ImportResult, error) {
	done := BeginCriticalOp()
	defer done()
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return db.ImportResult{}, err
	}
	cleanPath, err := validateRegularFilePath("SQL dump file", filePath)
	if err != nil {
		return db.ImportResult{}, err
	}
	c, pw, err := deps.ResolveConn(connID)
	if err != nil {
		return db.ImportResult{}, err
	}
	if c.ReadOnly {
		return db.ImportResult{}, fmt.Errorf("connection %q is read-only", c.Label)
	}
	if db.IsProdEnv(c.Env) {
		return db.ImportResult{}, fmt.Errorf("blocked: SQL import on production connection %q requires explicit confirmation", c.Label)
	}
	res, err := sqlMgr.ImportSQLFile(c, pw, cleanPath)
	if err == nil {
		msg := fmt.Sprintf("imported %d statements into %s (%d ms)", res.Statements, c.Label, res.DurationMs)
		deps.Log("db", "ok", msg)
		if deps.Notify != nil {
			deps.Notify("dev0-alert", "SQL import complete", msg)
		}
	}
	return res, err
}

func (api *DBAPI) ImportSQLText(connID, fileName, sqlText string) (db.ImportResult, error) {
	const maxInlineSQLBytes = 16 << 20
	if len(sqlText) > maxInlineSQLBytes {
		return db.ImportResult{}, fmt.Errorf("inline SQL exceeds 16 MiB limit; use the file picker to stream large dumps from disk")
	}
	done := BeginCriticalOp()
	defer done()
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return db.ImportResult{}, err
	}
	c, pw, err := deps.ResolveConn(connID)
	if err != nil {
		return db.ImportResult{}, err
	}
	if c.ReadOnly {
		return db.ImportResult{}, fmt.Errorf("connection %q is read-only", c.Label)
	}
	if db.IsProdEnv(c.Env) {
		return db.ImportResult{}, fmt.Errorf("blocked: SQL import on production connection %q requires explicit confirmation", c.Label)
	}
	res, err := sqlMgr.ImportSQLText(c, pw, fileName, sqlText)
	if err == nil {
		deps.Log("db", "ok", fmt.Sprintf("imported %d statements from %s (%d ms)", res.Statements, fileName, res.DurationMs))
	}
	return res, err
}

func (api *DBAPI) SnapshotDB(connID string) (db.BackupInfo, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return db.BackupInfo{}, err
	}
	c, _, err := deps.ResolveConn(connID)
	if err != nil {
		return db.BackupInfo{}, err
	}
	cfg := deps.Config()
	snap, err := db.SnapshotSQLiteWithRetention(c, cfg.BackupDir, cfg.BackupRetention)
	if err == nil {
		deps.Log("backup", "ok", fmt.Sprintf("created snapshot %s", snap.Name))
	}
	return snap, err
}

func (api *DBAPI) RestoreDB(connID, backupPath string) error {
	_, deps, err := api.m.state()
	if err != nil {
		return err
	}
	c, _, err := deps.ResolveConn(connID)
	if err != nil {
		return err
	}
	if c.ReadOnly {
		return fmt.Errorf("connection %q is read-only", c.Label)
	}
	if db.IsProdEnv(c.Env) {
		return fmt.Errorf("blocked: database restore on production connection %q requires explicit confirmation", c.Label)
	}
	db.EvictPool(connID)
	return db.RestoreSQLiteFromDir(c, backupPath, deps.Config().BackupDir)
}

func (api *DBAPI) ListDBBackups() ([]db.BackupInfo, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	return db.ListBackups(deps.Config().BackupDir)
}

func (api *DBAPI) RegisteredDBEngines() []string { return db.RegisteredEngines() }

func (api *DBAPI) DeleteDBBackup(backupPath string) error {
	_, deps, err := api.m.state()
	if err != nil {
		return err
	}
	backupsDir := deps.Config().BackupDir
	clean, err := validateRegularFilePath("backup file", backupPath)
	if err != nil {
		return err
	}
	ok, err := isPathWithin(backupsDir, clean)
	if err != nil || !ok {
		return fmt.Errorf("backup file is outside configured backups directory")
	}
	return os.Remove(clean)
}

func (api *DBAPI) RestoreSQLDump(connID, backupPath string) (db.ImportResult, error) {
	return api.ImportSQLDump(connID, backupPath)
}

func (api *DBAPI) DumpDatabaseNow(connID string) (db.BackupInfo, error) {
	return api.DumpDatabaseAdvanced(connID, false, nil)
}

func (api *DBAPI) DumpDatabaseAdvanced(connID string, gzipOut bool, tables []string) (db.BackupInfo, error) {
	done := BeginCriticalOp()
	defer done()
	_, deps, err := api.m.state()
	if err != nil {
		return db.BackupInfo{}, err
	}
	cfg := deps.Config()
	c, pw, err := deps.ResolveConn(connID)
	if err != nil {
		return db.BackupInfo{}, err
	}
	var binDirs []string
	if deps.RuntimeBinDirs != nil {
		binDirs = deps.RuntimeBinDirs()
	}
	info, err := db.DumpDatabaseWithOptions(c, pw, cfg.BackupDir, binDirs, db.DumpOptions{
		DialSSH: deps.DialSSH,
		Gzip:    gzipOut,
		Tables:  tables,
	})
	if err != nil {
		deps.Log("backup", "err", fmt.Sprintf("dump %s failed: %v", c.Label, err))
		return db.BackupInfo{}, err
	}
	_, _ = db.PruneBackups(cfg.BackupDir, cfg.BackupRetention)
	msg := fmt.Sprintf("dumped %s -> %s", c.Label, info.Name)
	deps.Log("backup", "ok", msg)
	if deps.Notify != nil {
		deps.Notify("dev0-alert", "Database backup complete", msg)
	}
	return info, nil
}

// PruneBackupsNow deletes snapshots older than cfg.BackupRetention.
func (api *DBAPI) PruneBackupsNow() (int, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return 0, err
	}
	cfg := deps.Config()
	if err := validateSafeBackupDir(cfg.BackupDir, deps.Paths.BackupsDir); err != nil {
		return 0, err
	}
	return db.PruneBackups(cfg.BackupDir, cfg.BackupRetention)
}

// PreviewDBImportFile inspects up to 10 sample rows from a regular CSV or JSON file.
func (api *DBAPI) PreviewDBImportFile(filePath, format string) (db.ImportPreview, error) {
	if _, _, err := api.m.state(); err != nil {
		return db.ImportPreview{}, err
	}
	rawAbs, err := filepath.Abs(strings.TrimSpace(filePath))
	if err != nil {
		return db.ImportPreview{}, err
	}
	if err := rejectSymlink(rawAbs); err != nil {
		return db.ImportPreview{}, err
	}
	clean, err := canonicalPath(rawAbs)
	if err != nil {
		return db.ImportPreview{}, err
	}
	return db.PreviewDataFile(clean, format)
}

// ImportDBTableData streams a CSV or JSON file into a table using chunked parameterized transactions.
func (api *DBAPI) ImportDBTableData(req db.ImportDataRequest) (db.ImportDataResult, error) {
	done := BeginCriticalOp()
	defer done()
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return db.ImportDataResult{}, err
	}
	rawAbs, err := filepath.Abs(strings.TrimSpace(req.FilePath))
	if err != nil {
		return db.ImportDataResult{}, err
	}
	if err := rejectSymlink(rawAbs); err != nil {
		return db.ImportDataResult{}, err
	}
	clean, err := canonicalPath(rawAbs)
	if err != nil {
		return db.ImportDataResult{}, err
	}
	req.FilePath = clean
	c, pw, err := deps.ResolveConn(req.ConnectionID)
	if err != nil {
		return db.ImportDataResult{}, err
	}
	parentCtx := deps.StopCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(parentCtx, 2*time.Minute)
	defer cancel()
	res, err := sqlMgr.ImportDataFile(ctx, c, pw, req)
	if err == nil {
		deps.Log("db", "ok", fmt.Sprintf("imported %d row(s) into %s (%d ms)", res.RowsInserted, req.Table, res.DurationMs))
	}
	return res, err
}

// GetDBSchemaCompletion returns table -> column names for schema-aware SQL autocomplete.
func (api *DBAPI) GetDBSchemaCompletion(connID, database string) (map[string][]string, error) {
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	c, pw, err := deps.ResolveConn(connID)
	if err != nil {
		return nil, err
	}
	c = db.WithDatabase(c, database)
	return sqlMgr.GetSchemaCompletion(c, pw)
}

// GetDBForeignKeys returns foreign key edges for a table (or entire database if table is empty).
func (api *DBAPI) GetDBForeignKeys(connID, database, table string) ([]db.ForeignKeyEdge, error) {
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	c, pw, err := deps.ResolveConn(connID)
	if err != nil {
		return nil, err
	}
	c = db.WithDatabase(c, database)
	return sqlMgr.ListForeignKeys(c, pw, table)
}
