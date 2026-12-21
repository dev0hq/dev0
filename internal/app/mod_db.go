package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/redisx"
	"github.com/dev0hq/dev0/internal/store"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// QueryBookmark stores a user-saved SQL snippet attached to a connection or global scope.
type QueryBookmark struct {
	ID           string `json:"id"`
	ConnectionID string `json:"connectionId"`
	Name         string `json:"name"`
	Statement    string `json:"statement"`
	CreatedAt    string `json:"createdAt"`
}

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

func (m *DBModule) Migrations() []store.Migration {
	return []store.Migration{
		{
			Version: 1,
			DDL: `CREATE TABLE IF NOT EXISTS db_query_bookmarks (
				id TEXT PRIMARY KEY,
				connection_id TEXT NOT NULL DEFAULT '',
				name TEXT NOT NULL,
				statement TEXT NOT NULL,
				created_at TEXT NOT NULL
			);`,
		},
		savedQueriesMigration(),
	}
}

func (m *DBModule) CLICommands() []CLICommand {
	return []CLICommand{
		{
			Name:    "db",
			Summary: "List configured database connections",
			Run: func(_ []string) (any, error) {
				_, deps, err := m.state()
				if err != nil {
					return nil, err
				}
				return deps.DB.ListDBConnections()
			},
		},
		{
			Name:    "backups",
			Summary: "Manage DB backups: backups [list|prune] [keep]",
			Run: func(args []string) (any, error) {
				action := "list"
				if len(args) > 0 && strings.TrimSpace(args[0]) != "" {
					action = strings.ToLower(strings.TrimSpace(args[0]))
				}
				switch action {
				case "list":
					return m.api.ListDBBackups()
				case "prune":
					_, deps, err := m.state()
					if err != nil {
						return nil, err
					}
					keep := deps.Config().BackupRetention
					if len(args) > 1 {
						if n, nerr := strconv.Atoi(args[1]); nerr == nil && n > 0 {
							keep = n
						}
					}
					removed, err := db.PruneBackups(deps.Config().BackupDir, keep)
					if err != nil {
						return nil, err
					}
					return map[string]any{"removed": removed, "keep": keep}, nil
				default:
					return nil, fmt.Errorf("unknown backups action %q", action)
				}
			},
		},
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
		if _, deps, err := m.state(); err == nil && deps.DB != nil {
			if raw, ok, _ := deps.DB.GetKV("backup_last_daily"); ok {
				if parsed, perr := time.Parse(time.RFC3339, raw); perr == nil {
					lastDaily = parsed
				}
			}
		}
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
					_ = deps.DB.SetKV("backup_last_daily", now.UTC().Format(time.RFC3339))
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
	return deps.DB.ListQueryHistory(connID, 200)
}

func (api *DBAPI) SearchQueryHistory(connID, search string, limit int) ([]store.QueryHistoryEntry, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 200 {
		limit = 200
	}
	all, err := deps.DB.ListQueryHistory(connID, 200)
	if err != nil {
		return nil, err
	}
	q := strings.ToLower(strings.TrimSpace(search))
	if q == "" {
		return all[:min(len(all), limit)], nil
	}
	out := make([]store.QueryHistoryEntry, 0)
	for _, entry := range all {
		if strings.Contains(strings.ToLower(entry.Statement), q) {
			out = append(out, entry)
			if len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}

func (api *DBAPI) DeleteQueryHistoryEntry(id int64) error {
	_, deps, err := api.m.state()
	if err != nil {
		return err
	}
	_, err = deps.DB.SQL().Exec(`DELETE FROM query_history WHERE id = ?`, id)
	return err
}

func (api *DBAPI) ClearQueryHistory(connID string) error {
	_, deps, err := api.m.state()
	if err != nil {
		return err
	}
	if strings.TrimSpace(connID) == "" {
		_, err = deps.DB.SQL().Exec(`DELETE FROM query_history`)
		return err
	}
	_, err = deps.DB.SQL().Exec(`DELETE FROM query_history WHERE connection_id = ?`, connID)
	return err
}

func (api *DBAPI) ListQueryBookmarks(connID string) ([]QueryBookmark, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	rows, err := deps.DB.SQL().Query(
		`SELECT id, connection_id, name, statement, created_at FROM db_query_bookmarks WHERE connection_id = ? OR connection_id = '' ORDER BY name`,
		strings.TrimSpace(connID),
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]QueryBookmark, 0)
	for rows.Next() {
		var b QueryBookmark
		if err := rows.Scan(&b.ID, &b.ConnectionID, &b.Name, &b.Statement, &b.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (api *DBAPI) SaveQueryBookmark(b QueryBookmark) (QueryBookmark, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return QueryBookmark{}, err
	}
	if strings.TrimSpace(b.Name) == "" || strings.TrimSpace(b.Statement) == "" {
		return QueryBookmark{}, fmt.Errorf("bookmark name and SQL statement are required")
	}
	if strings.TrimSpace(b.ID) == "" {
		id, err := store.NewSecretRef("qbm")
		if err != nil {
			return QueryBookmark{}, err
		}
		b.ID = id
	}
	if b.CreatedAt == "" {
		b.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	_, err = deps.DB.SQL().Exec(
		`INSERT INTO db_query_bookmarks (id, connection_id, name, statement, created_at)
		 VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET name=excluded.name, statement=excluded.statement, connection_id=excluded.connection_id`,
		b.ID, strings.TrimSpace(b.ConnectionID), strings.TrimSpace(b.Name), b.Statement, b.CreatedAt,
	)
	return b, err
}

func (api *DBAPI) DeleteQueryBookmark(id string) error {
	_, deps, err := api.m.state()
	if err != nil {
		return err
	}
	_, err = deps.DB.SQL().Exec(`DELETE FROM db_query_bookmarks WHERE id = ?`, id)
	return err
}

func (api *DBAPI) ExportQuery(res db.QueryResult, format string) (string, error) {
	if strings.EqualFold(format, "json") {
		return db.ExportJSON(res)
	}
	return db.ExportCSV(res)
}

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
	return sqlMgr.ExplainQuery(ctx, c, pw, sqlText)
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
	return sqlMgr.DeleteRowByKey(c, pw, table, pkValues)
}

func (api *DBAPI) ApplyDBBatchEdits(connID, table string, edits []db.RowEdit) error {
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return err
	}
	c, pw, err := deps.ResolveConn(connID)
	if err != nil {
		return err
	}
	return sqlMgr.ApplyBatchEdits(c, pw, table, edits)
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
	clean, err := canonicalPath(filePath)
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
	clean, err := canonicalPath(req.FilePath)
	if err != nil {
		return db.ImportDataResult{}, err
	}
	req.FilePath = clean
	c, pw, err := deps.ResolveConn(req.ConnectionID)
	if err != nil {
		return db.ImportDataResult{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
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
	if strings.TrimSpace(database) != "" {
		c.DatabaseName = strings.TrimSpace(database)
	}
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
	if strings.TrimSpace(database) != "" {
		c.DatabaseName = strings.TrimSpace(database)
	}
	return sqlMgr.ListForeignKeys(c, pw, table)
}
