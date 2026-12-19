package app

import (
	"fmt"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/store"
)

func (a *App) ListDBConnections() ([]store.DBConnection, error) { return a.db.ListDBConnections() }

func (a *App) SaveDBConnection(c store.DBConnection, password string) (store.DBConnection, error) {
	var existingRef string
	if c.ID == "" {
		ref, err := store.NewSecretRef("db")
		if err != nil {
			return store.DBConnection{}, err
		}
		c.ID = ref
	} else if existing, ok, err := a.db.GetDBConnection(c.ID); err != nil {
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
		if err := a.secrets.Set(c.SecretRef, password); err != nil {
			return store.DBConnection{}, fmt.Errorf("store db password: %w", err)
		}
	}
	if err := a.db.SaveDBConnection(c); err != nil {
		if createdSecret {
			_ = a.secrets.Delete(c.SecretRef)
		}
		return store.DBConnection{}, err
	}
	return c, nil
}

func (a *App) DeleteDBConnection(id string) error {
	if conns, err := a.db.ListDBConnections(); err == nil {
		for _, c := range conns {
			if c.ID == id && c.SecretRef != "" {
				_ = a.secrets.Delete(c.SecretRef)
				break
			}
		}
	}
	return a.db.DeleteDBConnection(id)
}

func (a *App) resolveDBConn(id string) (store.DBConnection, string, error) {
	list, err := a.db.ListDBConnections()
	if err != nil {
		return store.DBConnection{}, "", err
	}
	for _, c := range list {
		if c.ID == id {
			pw := ""
			if c.SecretRef != "" {
				pw, _ = a.secrets.Get(c.SecretRef)
			}
			return c, pw, nil
		}
	}
	return store.DBConnection{}, "", fmt.Errorf("connection %q not found", id)
}

func (a *App) TestDBConnection(id string) error {
	c, pw, err := a.resolveDBConn(id)
	if err != nil {
		return err
	}
	return a.sqlMgr.TestConnection(c, pw)
}

func (a *App) ListDBTables(id string) ([]string, error) {
	c, pw, err := a.resolveDBConn(id)
	if err != nil {
		return nil, err
	}
	return a.sqlMgr.ListTables(c, pw)
}

func (a *App) DescribeDBTable(id, table string) ([]db.ColumnInfo, error) {
	c, pw, err := a.resolveDBConn(id)
	if err != nil {
		return nil, err
	}
	return a.sqlMgr.DescribeTable(c, pw, table)
}

func (a *App) PreviewDBTable(connID, table string, limit, offset int) (db.QueryResult, error) {
	c, pw, err := a.resolveDBConn(connID)
	if err != nil {
		return db.QueryResult{}, err
	}
	return a.sqlMgr.PreviewTable(c, pw, table, limit, offset)
}

func (a *App) RunDBQuery(queryID, connID, sqlText string, limit, offset int) (db.QueryResult, error) {
	c, pw, err := a.resolveDBConn(connID)
	if err != nil {
		return db.QueryResult{}, err
	}
	res, err := a.sqlMgr.RunQuery(queryID, c, pw, sqlText, a.getConfig().SafeModeDefault, limit, offset)
	if err == nil {
		_ = a.db.RecordQueryHistory(connID, sqlText, res.DurationMs)
	}
	return res, err
}

func (a *App) CancelDBQuery(queryID string) { a.sqlMgr.CancelQuery(queryID) }

func (a *App) ListQueryHistory(connID string) ([]store.QueryHistoryEntry, error) {
	return a.db.ListQueryHistory(connID, 30)
}

func (a *App) ExportQuery(res db.QueryResult, format string) (string, error) {
	if strings.EqualFold(format, "json") {
		return db.ExportJSON(res)
	}
	return db.ExportCSV(res)
}

func (a *App) DiffDBSchemas(sourceConnID, targetConnID string) (db.SchemaDiff, error) {
	sc, spw, err := a.resolveDBConn(sourceConnID)
	if err != nil {
		return db.SchemaDiff{}, err
	}
	tc, tpw, err := a.resolveDBConn(targetConnID)
	if err != nil {
		return db.SchemaDiff{}, err
	}
	src, err := a.sqlMgr.LoadSchemaMap(sc, spw)
	if err != nil {
		return db.SchemaDiff{}, err
	}
	tgt, err := a.sqlMgr.LoadSchemaMap(tc, tpw)
	if err != nil {
		return db.SchemaDiff{}, err
	}
	return db.CompareSchemas(src, tgt), nil
}

func (a *App) GetDBERDiagram(connID string) (db.ERDiagram, error) {
	c, pw, err := a.resolveDBConn(connID)
	if err != nil {
		return db.ERDiagram{}, err
	}
	return a.sqlMgr.BuildERDiagram(c, pw)
}

func (a *App) UpdateDBRow(connID, table, pkCol string, pkVal any, targetCol string, newVal any) error {
	c, pw, err := a.resolveDBConn(connID)
	if err != nil {
		return err
	}
	return a.sqlMgr.UpdateRow(c, pw, table, pkCol, pkVal, targetCol, newVal)
}

func (a *App) DeleteDBRow(connID, table, pkCol string, pkVal any) error {
	c, pw, err := a.resolveDBConn(connID)
	if err != nil {
		return err
	}
	return a.sqlMgr.DeleteRow(c, pw, table, pkCol, pkVal)
}

func (a *App) InsertDBRow(connID, table string, values map[string]any) error {
	c, pw, err := a.resolveDBConn(connID)
	if err != nil {
		return err
	}
	return a.sqlMgr.InsertRow(c, pw, table, values)
}

func (a *App) ImportSQLDump(connID, filePath string) (db.ImportResult, error) {
	c, pw, err := a.resolveDBConn(connID)
	if err != nil {
		return db.ImportResult{}, err
	}
	res, err := a.sqlMgr.ImportSQLFile(c, pw, filePath)
	if err == nil {
		a.logBuf.Append("db", "ok", fmt.Sprintf("imported %d statements into %s (%d ms)", res.Statements, c.Label, res.DurationMs))
	}
	return res, err
}

func (a *App) ImportSQLText(connID, fileName, sqlText string) (db.ImportResult, error) {
	const maxInlineSQLBytes = 16 << 20
	if len(sqlText) > maxInlineSQLBytes {
		return db.ImportResult{}, fmt.Errorf("inline SQL exceeds 16 MiB limit; use the file picker to stream large dumps from disk")
	}
	c, pw, err := a.resolveDBConn(connID)
	if err != nil {
		return db.ImportResult{}, err
	}
	res, err := a.sqlMgr.ImportSQLText(c, pw, fileName, sqlText)
	if err == nil {
		a.logBuf.Append("db", "ok", fmt.Sprintf("imported %d statements from %s (%d ms)", res.Statements, fileName, res.DurationMs))
	}
	return res, err
}

func (a *App) SnapshotDB(connID string) (db.BackupInfo, error) {
	c, _, err := a.resolveDBConn(connID)
	if err != nil {
		return db.BackupInfo{}, err
	}
	snap, err := db.SnapshotSQLite(c, a.getConfig().BackupDir)
	if err == nil {
		a.logBuf.Append("backup", "ok", fmt.Sprintf("created snapshot %s", snap.Name))
	}
	return snap, err
}

func (a *App) RestoreDB(connID, backupPath string) error {
	c, _, err := a.resolveDBConn(connID)
	if err != nil {
		return err
	}
	return db.RestoreSQLiteFromDir(c, backupPath, a.getConfig().BackupDir)
}

func (a *App) ListDBBackups() ([]db.BackupInfo, error) { return db.ListBackups(a.getConfig().BackupDir) }
func (a *App) RegisteredDBEngines() []string          { return db.RegisteredEngines() }

func (a *App) DumpDatabaseNow(connID string) (db.BackupInfo, error) {
	cfg := a.getConfig()
	c, pw, err := a.resolveDBConn(connID)
	if err != nil {
		return db.BackupInfo{}, err
	}
	info, err := db.DumpDatabase(c, pw, cfg.BackupDir, a.collectRuntimeBinDirs())
	if err != nil {
		a.logBuf.Append("backup", "err", fmt.Sprintf("dump %s failed: %v", c.Label, err))
		return db.BackupInfo{}, err
	}
	_, _ = db.PruneBackups(cfg.BackupDir, cfg.BackupRetention)
	a.logBuf.Append("backup", "ok", fmt.Sprintf("dumped %s -> %s", c.Label, info.Name))
	return info, nil
}

// PruneBackupsNow deletes snapshots older than cfg.BackupRetention.
func (a *App) PruneBackupsNow() (int, error) {
	cfg := a.getConfig()
	if err := validateSafeBackupDir(cfg.BackupDir, a.paths.BackupsDir); err != nil {
		return 0, err
	}
	return db.PruneBackups(cfg.BackupDir, cfg.BackupRetention)
}

func (a *App) startBackupScheduler() {
	a.bgWG.Add(1)
	go func() {
		defer a.bgWG.Done()
		ticker := time.NewTicker(1 * time.Hour)
		defer ticker.Stop()
		var lastDaily time.Time
		for {
			select {
			case <-a.stopCh:
				return
			case now := <-ticker.C:
				sched := strings.ToLower(strings.TrimSpace(a.getConfig().BackupSchedule))
				if sched == "" || sched == "off" {
					continue
				}
				if sched == "daily" && !lastDaily.IsZero() && now.Sub(lastDaily) < 23*time.Hour {
					continue
				}
				conns, err := a.db.ListDBConnections()
				if err != nil {
					continue
				}
				dumped := 0
				for _, c := range conns {
					select {
					case <-a.stopCh:
						return
					default:
					}
					if c.Env != "local" || c.Engine == "redis" {
						continue
					}
					if _, err := a.DumpDatabaseNow(c.ID); err == nil {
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
