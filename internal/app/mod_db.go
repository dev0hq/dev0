package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/redisx"
	"github.com/dev0hq/dev0/internal/store"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// DBModule owns SQL database connections, query execution, schema diff, ER diagram, imports, and scheduled backups.
type DBModule struct {
	mu         sync.RWMutex
	deps       Deps
	sqlMgr     *db.Manager
	poolBroker *daemon.DBPoolBroker
	poolMu     sync.Mutex
	poolCounts map[string]uint64
	bgWG       sync.WaitGroup
	api        *DBAPI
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
		{
			Version: 3,
			DDL: `INSERT OR IGNORE INTO saved_queries (id, folder, title, conn_id, sql_text, updated_at)
			SELECT id, 'Migrated', name, connection_id, statement, created_at FROM db_query_bookmarks;
			DROP TABLE IF EXISTS db_query_bookmarks;`,
		},
	}
}

func (m *DBModule) CLICommands() []CLICommand {
	return []CLICommand{
		{
			Name:    "db",
			Summary: "Database commands: db [list|databases <connId>|objects <connId> [db]|schema <connId> <table> [db]|processes <connId>|query <connId> <sql> [--format json|csv|table]|diff <srcId> <tgtId> <table>]",
			Run: func(args []string) (any, error) {
				action := "list"
				if len(args) > 0 && strings.TrimSpace(args[0]) != "" {
					action = strings.ToLower(strings.TrimSpace(args[0]))
				}
				switch action {
				case "list":
					_, deps, err := m.state()
					if err != nil {
						return nil, err
					}
					return deps.DB.ListDBConnections()
				case "databases":
					if len(args) < 2 || strings.TrimSpace(args[1]) == "" {
						return nil, fmt.Errorf("usage: db databases <connId>")
					}
					return m.api.ListDBDatabases(strings.TrimSpace(args[1]))
				case "objects":
					if len(args) < 2 || strings.TrimSpace(args[1]) == "" {
						return nil, fmt.Errorf("usage: db objects <connId> [database]")
					}
					database := ""
					if len(args) > 2 {
						database = strings.TrimSpace(args[2])
					}
					return m.api.ListDBObjects(strings.TrimSpace(args[1]), database, "")
				case "schema":
					if len(args) < 3 || strings.TrimSpace(args[1]) == "" || strings.TrimSpace(args[2]) == "" {
						return nil, fmt.Errorf("usage: db schema <connId> <table> [database]")
					}
					database := ""
					if len(args) > 3 {
						database = strings.TrimSpace(args[3])
					}
					return m.api.GetDBTableFullSchema(strings.TrimSpace(args[1]), database, strings.TrimSpace(args[2]))
				case "processes":
					if len(args) < 2 || strings.TrimSpace(args[1]) == "" {
						return nil, fmt.Errorf("usage: db processes <connId>")
					}
					return m.api.ListDBServerProcesses(strings.TrimSpace(args[1]))
				case "query":
					return runDBQueryCLI(m.api, args[1:])
				case "diff":
					if len(args) < 4 || strings.TrimSpace(args[1]) == "" || strings.TrimSpace(args[2]) == "" || strings.TrimSpace(args[3]) == "" {
						return nil, fmt.Errorf("usage: db diff <srcId> <tgtId> <table>")
					}
					return m.api.DiffDBTableData(strings.TrimSpace(args[1]), strings.TrimSpace(args[2]), db.DataDiffOptions{Table: strings.TrimSpace(args[3])})
				default:
					return nil, fmt.Errorf("unknown db subcommand %q (expected list, databases, objects, schema, processes, query, or diff)", action)
				}
			},
		},
		{
			Name:    "backups",
			Summary: "Manage DB backups: backups [list|prune [keep]|jobs|trigger <jobId>|history [jobId] [limit]]",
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
				case "jobs":
					ctx, cancel := context.WithTimeout(context.Background(), daemonListTimeout)
					defer cancel()
					return ListDaemonJobs(ctx, "")
				case "trigger":
					if len(args) < 2 || strings.TrimSpace(args[1]) == "" {
						return nil, fmt.Errorf("usage: backups trigger <jobId>")
					}
					ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
					defer cancel()
					return TriggerDaemonJob(ctx, "", strings.TrimSpace(args[1]))
				case "history":
					jobID := ""
					limit := 20
					if len(args) > 1 {
						jobID = strings.TrimSpace(args[1])
					}
					if len(args) > 2 {
						if n, nerr := strconv.Atoi(args[2]); nerr == nil && n > 0 {
							limit = n
						}
					}
					ctx, cancel := context.WithTimeout(context.Background(), daemonListTimeout)
					defer cancel()
					return ListDaemonJobHistory(ctx, "", jobID, limit)
				default:
					return nil, fmt.Errorf("unknown backups action %q", action)
				}
			},
		},
	}
}

func (m *DBModule) Init(deps Deps) error {
	broker := daemon.NewDBPoolBroker()
	broker.SetOnEvict(func(poolID string) {
		db.EvictPool(poolID)
	})
	m.mu.Lock()
	m.deps = deps
	m.sqlMgr = db.NewManager(deps.DialSSH)
	m.poolBroker = broker
	m.poolCounts = make(map[string]uint64)
	m.mu.Unlock()
	return nil
}

// Start syncs ownership awareness with dev0d's SchedulerOwner.
// The legacy 1-hour unencrypted DumpDatabaseNow loop has been retired in favor of
// dev0d's SchedulerOwner polling encrypted db_backup_schedules (DEV0ENC1).
func (m *DBModule) Start(ctx context.Context) {
	_, deps, err := m.state()
	if err != nil || deps.Config == nil {
		return
	}
	cfg := deps.Config()
	own := DaemonOwnershipConfigFromConfig(cfg.Daemon)
	if !cfg.Daemon.Enabled || !own.OwnScheduler {
		return
	}
	m.bgWG.Add(1)
	go func() {
		defer m.bgWG.Done()
		qCtx, cancel := context.WithTimeout(ctx, daemonListTimeout)
		defer cancel()
		if jobs, jErr := ListDaemonJobs(qCtx, ""); jErr == nil && deps.Log != nil {
			deps.Log("backup", "info", fmt.Sprintf("dev0d scheduler owns %d backup job(s)", len(jobs)))
		}
	}()
}

func (m *DBModule) recordPoolUsage(deps Deps, conn store.DBConnection) {
	if strings.TrimSpace(conn.ID) == "" {
		return
	}
	m.mu.RLock()
	broker := m.poolBroker
	m.mu.RUnlock()
	if broker == nil {
		return
	}
	m.poolMu.Lock()
	if m.poolCounts == nil {
		m.poolCounts = make(map[string]uint64)
	}
	m.poolCounts[conn.ID]++
	count := m.poolCounts[conn.ID]
	m.poolMu.Unlock()

	entry := daemon.PoolEntry{
		ID:           conn.ID,
		ConnID:       conn.ID,
		Driver:       conn.Engine,
		Label:        conn.Label,
		ActiveConns:  1,
		TotalQueries: count,
		LastUsedAt:   time.Now().UTC(),
	}
	_ = broker.Upsert(entry)
	if deps.Config != nil && deps.Config().Daemon.Enabled {
		m.bgWG.Add(1)
		go func() {
			defer m.bgWG.Done()
			ctx, cancel := context.WithTimeout(context.Background(), daemonListTimeout)
			defer cancel()
			_ = UpsertDaemonDBPool(ctx, "", entry)
		}()
	}
}

func (m *DBModule) evictPool(deps Deps, connID string) {
	id := strings.TrimSpace(connID)
	if id == "" {
		return
	}
	m.mu.RLock()
	broker := m.poolBroker
	m.mu.RUnlock()
	evicted := false
	if broker != nil {
		evicted = broker.Evict(id)
	}
	if !evicted {
		db.EvictPool(id)
	}
	redisx.EvictPool(id)
	m.poolMu.Lock()
	delete(m.poolCounts, id)
	m.poolMu.Unlock()
	if deps.Config != nil && deps.Config().Daemon.Enabled {
		m.bgWG.Add(1)
		go func() {
			defer m.bgWG.Done()
			ctx, cancel := context.WithTimeout(context.Background(), daemonListTimeout)
			defer cancel()
			_ = EvictDaemonDBPool(ctx, "", id)
		}()
	}
}

func (m *DBModule) Close() error {
	m.mu.Lock()
	sqlMgr := m.sqlMgr
	broker := m.poolBroker
	m.sqlMgr = nil
	m.poolBroker = nil
	m.mu.Unlock()
	m.bgWG.Wait()
	if broker != nil {
		for _, p := range broker.List() {
			broker.Evict(p.ID)
		}
	}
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
		m.evictPool(deps, c.ID)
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
	c.DatabaseName = strings.TrimSpace(c.DatabaseName)
	c.FilePath = strings.TrimSpace(c.FilePath)
	eng := strings.ToLower(strings.TrimSpace(c.Engine))
	if eng == "sqlite" && c.FilePath == "" {
		return store.DBConnection{}, fmt.Errorf("SQLite connection requires a file path")
	}
	// MySQL and Postgres intentionally allow an empty DatabaseName for server-level connections.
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
	if sqlMgr, _, serr := api.m.state(); serr == nil {
		_ = sqlMgr.RollbackTx(c.ID)
	}
	api.m.evictPool(deps, c.ID)
	return c, nil
}

func (api *DBAPI) DeleteDBConnection(id string) error {
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return err
	}
	_ = sqlMgr.RollbackTx(id)
	if c, ok, err := deps.DB.GetDBConnection(id); err == nil && ok && c.SecretRef != "" {
		_ = deps.Secrets.Delete(c.SecretRef)
	}
	api.m.evictPool(deps, id)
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
	api.m.recordPoolUsage(deps, c)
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
	api.m.recordPoolUsage(deps, c)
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
	api.m.recordPoolUsage(deps, c)
	return sqlMgr.DescribeTable(c, pw, table)
}

func recordSQLTraceActivity(deps Deps, conn store.DBConnection, query string, durationMs int64, err error) {
	if deps.Host == nil {
		return
	}
	modAny, ok := deps.Host.Get("http")
	if !ok {
		return
	}
	hm, ok := modAny.(*HTTPModule)
	if !ok || hm == nil {
		return
	}
	entry := TraceSQLActivity{
		TimestampMs:  time.Now().UnixMilli(),
		ConnectionID: conn.ID,
		Database:     conn.DatabaseName,
		Query:        query,
		DurationMs:   durationMs,
	}
	if err != nil {
		entry.Error = err.Error()
	}
	hm.RecordSQLActivity(entry)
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
	start := time.Now()
	res, err := sqlMgr.PreviewTable(c, pw, table, limit, offset)
	dur := res.DurationMs
	if err != nil || dur <= 0 {
		dur = time.Since(start).Milliseconds()
	}
	recordSQLTraceActivity(deps, c, "PREVIEW "+table, dur, err)
	api.m.recordPoolUsage(deps, c)
	return res, err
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
	start := time.Now()
	res, err := sqlMgr.RunQuery(queryID, c, pw, sqlText, deps.Config().SafeModeDefault, limit, offset)
	dur := res.DurationMs
	if err != nil || dur <= 0 {
		dur = time.Since(start).Milliseconds()
	}
	recordSQLTraceActivity(deps, c, sqlText, dur, err)
	api.m.recordPoolUsage(deps, c)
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

func (api *DBAPI) ExportQuery(res db.QueryResult, format string) (string, error) {
	if strings.EqualFold(format, "json") {
		return db.ExportJSON(res)
	}
	return db.ExportCSV(res)
}
