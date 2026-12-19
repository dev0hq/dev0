package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/redisx"
	"github.com/dev0hq/dev0/internal/store"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// DBModule owns SQL database connections, query execution, schema diff, ER diagram, imports, and scheduled backups.
type DBModule struct {
	mu     sync.RWMutex
	deps   Deps
	sqlMgr *db.Manager
	bgWG   sync.WaitGroup
	api    *DBAPI
}

// NewDBModule constructs the Database module.
func NewDBModule() *DBModule {
	m := &DBModule{}
	m.api = &DBAPI{m: m}
	return m
}

func (m *DBModule) Manifest() ModuleManifest {
	return ModuleManifest{
		ID:             "database",
		Label:          "Databases",
		Description:    "MySQL, PostgreSQL, SQLite over SSH with backups and schema diff",
		Icon:           "database",
		Order:          50,
		DefaultEnabled: true,
	}
}

func (m *DBModule) Init(deps Deps) error {
	m.mu.Lock()
	m.deps = deps
	m.sqlMgr = db.NewManager(deps.DialSSH)
	m.mu.Unlock()
	return nil
}

func (m *DBModule) Start(ctx context.Context) {
	m.bgWG.Add(1)
	go func() {
		defer m.bgWG.Done()
		ticker := time.NewTicker(1 * time.Hour)
		defer ticker.Stop()
		var lastDaily time.Time
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				_, deps, err := m.state()
				if err != nil {
					return
				}
				sched := strings.ToLower(strings.TrimSpace(deps.Config().BackupSchedule))
				if sched == "" || sched == "off" {
					continue
				}
				if sched == "daily" && !lastDaily.IsZero() && now.Sub(lastDaily) < 23*time.Hour {
					continue
				}
				conns, err := deps.DB.ListDBConnections()
				if err != nil {
					continue
				}
				dumped := 0
				for _, c := range conns {
					select {
					case <-ctx.Done():
						return
					default:
					}
					if c.Env != "local" || c.Engine == "redis" {
						continue
					}
					if _, err := m.api.DumpDatabaseNow(c.ID); err == nil {
						dumped++
					}
				}
				if sched == "daily" && dumped > 0 {
					lastDaily = now
				}
			}
		}
	}()
}

func (m *DBModule) Close() error {
	m.mu.Lock()
	sqlMgr := m.sqlMgr
	m.sqlMgr = nil
	m.mu.Unlock()
	m.bgWG.Wait()
	if sqlMgr != nil {
		sqlMgr.ClosePools()
	}
	return nil
}

func (m *DBModule) Service() application.Service { return application.NewService(m.api) }

func (m *DBModule) state() (*db.Manager, Deps, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.sqlMgr == nil {
		return nil, Deps{}, moduleDisabledError("database")
	}
	return m.sqlMgr, m.deps, nil
}

func (m *DBModule) CreateDatabase(conn store.DBConnection, password, dbName string) error {
	sqlMgr, _, err := m.state()
	if err != nil {
		return err
	}
	return sqlMgr.CreateDatabase(conn, password, dbName)
}

func (m *DBModule) ProfileKey() string { return "dbConns" }

func (m *DBModule) ExportProfile() (any, error) {
	_, deps, err := m.state()
	if err != nil {
		return nil, err
	}
	conns, err := deps.DB.ListDBConnections()
	if err != nil {
		return nil, err
	}
	for i := range conns {
		conns[i].SecretRef = ""
	}
	return conns, nil
}

func (m *DBModule) ImportProfile(raw json.RawMessage) error {
	_, deps, err := m.state()
	if err != nil {
		return err
	}
	var conns []store.DBConnection
	if err := json.Unmarshal(raw, &conns); err != nil {
		return fmt.Errorf("decode dbConns: %w", err)
	}
	for _, c := range conns {
		c.SecretRef = ""
		if existing, found, gerr := deps.DB.GetDBConnection(c.ID); gerr == nil && found {
			c.SecretRef = existing.SecretRef
		}
		if err := deps.DB.SaveDBConnection(c); err != nil {
			return fmt.Errorf("import db connection %q: %w", c.Label, err)
		}
		db.EvictPool(c.ID)
		redisx.EvictPool(c.ID)
	}
	return nil
}

// DBAPI exposes database management, query execution, backup, diff, ER, and import RPC methods to Wails.
type DBAPI struct {
	m *DBModule
}

func (api *DBAPI) ListDBConnections() ([]store.DBConnection, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	return deps.DB.ListDBConnections()
}

func (api *DBAPI) SaveDBConnection(c store.DBConnection, password string) (store.DBConnection, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return store.DBConnection{}, err
	}
	var existingRef string
	if c.ID == "" {
		ref, err := store.NewSecretRef("db")
		if err != nil {
			return store.DBConnection{}, err
		}
		c.ID = ref
	} else if existing, ok, err := deps.DB.GetDBConnection(c.ID); err != nil {
		return store.DBConnection{}, err
	} else if ok {
		existingRef = existing.SecretRef
	}
	c.SecretRef = existingRef

	createdSecret := false
	if password != "" {
		if c.SecretRef == "" {
			ref, err := store.NewSecretRef("sec")
			if err != nil {
				return store.DBConnection{}, err
			}
			c.SecretRef = ref
			createdSecret = true
		}
		if err := deps.Secrets.Set(c.SecretRef, password); err != nil {
			return store.DBConnection{}, fmt.Errorf("store db password: %w", err)
		}
	}
	if err := deps.DB.SaveDBConnection(c); err != nil {
		if createdSecret {
			_ = deps.Secrets.Delete(c.SecretRef)
		}
		return store.DBConnection{}, err
	}
	db.EvictPool(c.ID)
	redisx.EvictPool(c.ID)
	return c, nil
}

func (api *DBAPI) DeleteDBConnection(id string) error {
	_, deps, err := api.m.state()
	if err != nil {
		return err
	}
	if c, ok, err := deps.DB.GetDBConnection(id); err == nil && ok && c.SecretRef != "" {
		_ = deps.Secrets.Delete(c.SecretRef)
	}
	db.EvictPool(id)
	redisx.EvictPool(id)
	return deps.DB.DeleteDBConnection(id)
}

func (api *DBAPI) TestDBConnection(id string) error {
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return err
	}
	c, pw, err := deps.ResolveConn(id)
	if err != nil {
		return err
	}
	return sqlMgr.TestConnection(c, pw)
}

func (api *DBAPI) ListDBTables(id string) ([]string, error) {
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	c, pw, err := deps.ResolveConn(id)
	if err != nil {
		return nil, err
	}
	return sqlMgr.ListTables(c, pw)
}

func (api *DBAPI) DescribeDBTable(id, table string) ([]db.ColumnInfo, error) {
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	c, pw, err := deps.ResolveConn(id)
	if err != nil {
		return nil, err
	}
	return sqlMgr.DescribeTable(c, pw, table)
}

func (api *DBAPI) PreviewDBTable(connID, table string, limit, offset int) (db.QueryResult, error) {
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return db.QueryResult{}, err
	}
	c, pw, err := deps.ResolveConn(connID)
	if err != nil {
		return db.QueryResult{}, err
	}
	return sqlMgr.PreviewTable(c, pw, table, limit, offset)
}

func (api *DBAPI) RunDBQuery(queryID, connID, sqlText string, limit, offset int) (db.QueryResult, error) {
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return db.QueryResult{}, err
	}
	c, pw, err := deps.ResolveConn(connID)
	if err != nil {
		return db.QueryResult{}, err
	}
	res, err := sqlMgr.RunQuery(queryID, c, pw, sqlText, deps.Config().SafeModeDefault, limit, offset)
	if err == nil {
		_ = deps.DB.RecordQueryHistory(connID, sqlText, res.DurationMs)
	}
	return res, err
}

func (api *DBAPI) CancelDBQuery(queryID string) {
	if sqlMgr, _, err := api.m.state(); err == nil {
		sqlMgr.CancelQuery(queryID)
	}
}

func (api *DBAPI) ListQueryHistory(connID string) ([]store.QueryHistoryEntry, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	return deps.DB.ListQueryHistory(connID, 30)
}

func (api *DBAPI) ExportQuery(res db.QueryResult, format string) (string, error) {
	if strings.EqualFold(format, "json") {
		return db.ExportJSON(res)
	}
	return db.ExportCSV(res)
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
	return db.CompareSchemas(src, tgt), nil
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

func (api *DBAPI) UpdateDBRow(connID, table, pkCol string, pkVal any, targetCol string, newVal any) error {
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return err
	}
	c, pw, err := deps.ResolveConn(connID)
	if err != nil {
		return err
	}
	return sqlMgr.UpdateRow(c, pw, table, pkCol, pkVal, targetCol, newVal)
}

func (api *DBAPI) DeleteDBRow(connID, table, pkCol string, pkVal any) error {
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return err
	}
	c, pw, err := deps.ResolveConn(connID)
	if err != nil {
		return err
	}
	return sqlMgr.DeleteRow(c, pw, table, pkCol, pkVal)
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

func (api *DBAPI) DumpDatabaseNow(connID string) (db.BackupInfo, error) {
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
	info, err := db.DumpDatabase(c, pw, cfg.BackupDir, binDirs)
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
