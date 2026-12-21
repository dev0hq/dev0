package app

import (
	"context"
	"encoding/json"
	"fmt"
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
