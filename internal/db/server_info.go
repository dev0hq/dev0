package db

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/store"
)

const serverAdminTimeout = 10 * time.Second

// ServerSummary describes high-level engine, uptime, and session metadata for a connected database server.
type ServerSummary struct {
	Engine          string `json:"engine"`
	Version         string `json:"version"`
	UptimeSec       int64  `json:"uptimeSec"`
	ActiveConns     int    `json:"activeConns"`
	CurrentUser     string `json:"currentUser"`
	CurrentDatabase string `json:"currentDatabase"`
	Hostname        string `json:"hostname"`
	ReadOnly        bool   `json:"readOnly"`
}

// ServerProcess describes an active server session or running query entry.
type ServerProcess struct {
	ID       string `json:"id"`
	User     string `json:"user"`
	Host     string `json:"host"`
	Database string `json:"database"`
	Command  string `json:"command"`
	TimeSec  int64  `json:"timeSec"`
	State    string `json:"state"`
	Query    string `json:"query"`
}

// ServerKV describes a server variable, runtime status metric, or SQLite PRAGMA entry.
type ServerKV struct {
	Name     string `json:"name"`
	Value    string `json:"value"`
	Category string `json:"category,omitempty"`
}

// ServerUser describes a database account or role visible to the current connection.
type ServerUser struct {
	Name      string `json:"name"`
	Host      string `json:"host,omitempty"`
	Superuser bool   `json:"superuser"`
	CanLogin  bool   `json:"canLogin"`
	Grants    string `json:"grants,omitempty"`
}

func (m *Manager) withAdminHandle(ctx context.Context, conn store.DBConnection, password string, fn func(context.Context, *sql.DB, string) error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, serverAdminTimeout)
		defer cancel()
	}
	handle, release, err := m.acquire(conn, password)
	if err != nil {
		return scrubErrSecret(err, password)
	}
	defer release()
	return scrubErrSecret(fn(ctx, handle, strings.ToLower(strings.TrimSpace(conn.Engine))), password)
}

func matchServerKVFilter(kv ServerKV, lf string) bool {
	if lf == "" {
		return true
	}
	return strings.Contains(strings.ToLower(kv.Name), lf) ||
		strings.Contains(strings.ToLower(kv.Value), lf) ||
		strings.Contains(strings.ToLower(kv.Category), lf)
}

func appendMatchingKV(out []ServerKV, name, value, category, lf string) []ServerKV {
	if kv := (ServerKV{Name: name, Value: value, Category: category}); matchServerKVFilter(kv, lf) {
		return append(out, kv)
	}
	return out
}

func isPermissionDeniedError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "1142") || strings.Contains(msg, "1044") ||
		strings.Contains(msg, "command denied") || strings.Contains(msg, "access denied") ||
		strings.Contains(msg, "permission denied")
}

func querySinglePragmaString(ctx context.Context, handle *sql.DB, pragma string) string {
	var raw any
	if err := handle.QueryRowContext(ctx, "PRAGMA "+pragma).Scan(&raw); err != nil || raw == nil {
		return ""
	}
	return sqlAnyString(raw)
}

// scanRowAsKV executes query and emits every returned column of the first row as a ServerKV entry.
func scanRowAsKV(ctx context.Context, handle *sql.DB, query, category, lf string) ([]ServerKV, error) {
	rows, err := handle.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	cols, err := rows.Columns()
	if err != nil || !rows.Next() {
		if err != nil {
			return nil, err
		}
		return nil, rows.Err()
	}
	vals, ptrs := make([]any, len(cols)), make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	if err := rows.Scan(ptrs...); err != nil {
		return nil, err
	}
	out := make([]ServerKV, 0, len(cols))
	for i, col := range cols {
		if vals[i] != nil {
			out = appendMatchingKV(out, col, sqlAnyString(vals[i]), category, lf)
		}
	}
	return out, rows.Err()
}

// GetServerSummary returns engine version, uptime, connection count, and session identity metadata.
func (m *Manager) GetServerSummary(ctx context.Context, conn store.DBConnection, password string) (ServerSummary, error) {
	summary := ServerSummary{Engine: strings.ToLower(strings.TrimSpace(conn.Engine)), ReadOnly: conn.ReadOnly}
	err := m.withAdminHandle(ctx, conn, password, func(ctx context.Context, h *sql.DB, eng string) error {
		switch eng {
		case "mysql", "mariadb":
			return getMySQLServerSummary(ctx, h, &summary)
		case "postgres":
			return getPostgresServerSummary(ctx, h, &summary)
		case "sqlite":
			return getSQLiteServerSummary(ctx, h, conn, &summary)
		case "mssql":
			return getMSSQLServerSummary(ctx, h, &summary)
		default:
			return fmt.Errorf("unsupported database engine %q", conn.Engine)
		}
	})
	if err != nil {
		return ServerSummary{}, err
	}
	return summary, nil
}

func getMySQLServerSummary(ctx context.Context, h *sql.DB, s *ServerSummary) error {
	var ver, user, dbName, host sql.NullString
	if err := h.QueryRowContext(ctx, `SELECT VERSION(), CURRENT_USER(), COALESCE(DATABASE(), ''), COALESCE(@@hostname, '')`).Scan(&ver, &user, &dbName, &host); err != nil {
		return err
	}
	s.Version, s.CurrentUser, s.CurrentDatabase, s.Hostname = ver.String, user.String, dbName.String, host.String
	var k, v sql.NullString
	if h.QueryRowContext(ctx, `SHOW GLOBAL STATUS LIKE 'Uptime'`).Scan(&k, &v) == nil && v.Valid {
		s.UptimeSec, _ = strconv.ParseInt(strings.TrimSpace(v.String), 10, 64)
	}
	k, v = sql.NullString{}, sql.NullString{}
	if h.QueryRowContext(ctx, `SHOW GLOBAL STATUS LIKE 'Threads_connected'`).Scan(&k, &v) == nil && v.Valid {
		s.ActiveConns, _ = strconv.Atoi(strings.TrimSpace(v.String))
	}
	return nil
}

func getPostgresServerSummary(ctx context.Context, h *sql.DB, s *ServerSummary) error {
	var ver, user, dbName, host sql.NullString
	var uptime, active sql.NullInt64
	err := h.QueryRowContext(ctx, `SELECT version(), EXTRACT(EPOCH FROM (now() - pg_postmaster_start_time()))::bigint, (SELECT count(*) FROM pg_stat_activity), current_user, current_database(), COALESCE(inet_server_addr()::text, '')`).Scan(&ver, &uptime, &active, &user, &dbName, &host)
	if err != nil {
		if !isPermissionDeniedError(err) {
			return err
		}
		if ferr := h.QueryRowContext(ctx, `SELECT version(), current_user, current_database(), COALESCE(inet_server_addr()::text, '')`).Scan(&ver, &user, &dbName, &host); ferr != nil {
			return ferr
		}
	}
	s.Version, s.UptimeSec, s.ActiveConns = ver.String, uptime.Int64, int(active.Int64)
	s.CurrentUser, s.CurrentDatabase, s.Hostname = user.String, dbName.String, host.String
	return nil
}

func getSQLiteServerSummary(ctx context.Context, h *sql.DB, conn store.DBConnection, s *ServerSummary) error {
	var version string
	if err := h.QueryRowContext(ctx, `SELECT sqlite_version()`).Scan(&version); err != nil {
		return err
	}
	var details []string
	for _, p := range []string{"journal_mode", "page_size", "page_count"} {
		if v := querySinglePragmaString(ctx, h, p); v != "" {
			details = append(details, p+"="+v)
		}
	}
	s.Version = version
	if len(details) > 0 {
		s.Version = fmt.Sprintf("%s (%s)", version, strings.Join(details, ", "))
	}
	s.ActiveConns, s.CurrentUser, s.Hostname = 1, "local", "localhost"
	s.CurrentDatabase = conn.DatabaseName
	if strings.TrimSpace(conn.FilePath) != "" {
		s.CurrentDatabase = filepath.Base(conn.FilePath)
	}
	return nil
}

func getMSSQLServerSummary(ctx context.Context, h *sql.DB, s *ServerSummary) error {
	var ver, user, dbName, host sql.NullString
	if err := h.QueryRowContext(ctx, `SELECT @@VERSION, SUSER_SNAME(), COALESCE(DB_NAME(), ''), COALESCE(@@SERVERNAME, '')`).Scan(&ver, &user, &dbName, &host); err != nil {
		return err
	}
	s.Version = trimServerVersion("mssql", ver.String)
	s.CurrentUser, s.CurrentDatabase, s.Hostname = user.String, dbName.String, host.String
	var uptime sql.NullInt64
	if h.QueryRowContext(ctx, `SELECT DATEDIFF_BIG(SECOND, sqlserver_start_time, SYSDATETIME()) FROM sys.dm_os_sys_info`).Scan(&uptime) == nil {
		s.UptimeSec = uptime.Int64
	}
	var active sql.NullInt64
	if h.QueryRowContext(ctx, `SELECT COUNT(*) FROM sys.dm_exec_sessions WHERE is_user_process = 1`).Scan(&active) == nil {
		s.ActiveConns = int(active.Int64)
	}
	return nil
}

// ListServerProcesses returns active server sessions/queries (empty slice for SQLite).
func (m *Manager) ListServerProcesses(ctx context.Context, conn store.DBConnection, password string) ([]ServerProcess, error) {
	if strings.EqualFold(strings.TrimSpace(conn.Engine), "sqlite") {
		return []ServerProcess{}, nil
	}
	var procs []ServerProcess
	err := m.withAdminHandle(ctx, conn, password, func(ctx context.Context, h *sql.DB, eng string) error {
		var qerr error
		switch eng {
		case "mysql", "mariadb":
			procs, qerr = listMySQLProcesses(ctx, h)
		case "postgres":
			procs, qerr = listPostgresProcesses(ctx, h)
		case "mssql":
			procs, qerr = listMSSQLProcesses(ctx, h)
		default:
			return fmt.Errorf("unsupported database engine %q", conn.Engine)
		}
		return qerr
	})
	return procs, err
}

func listMySQLProcesses(ctx context.Context, h *sql.DB) ([]ServerProcess, error) {
	rows, err := h.QueryContext(ctx, `SHOW FULL PROCESSLIST`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	pos := make(map[string]int, len(cols))
	for i, c := range cols {
		pos[strings.ToLower(c)] = i
	}
	vals, ptrs := make([]any, len(cols)), make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	get := func(name string) string {
		if idx, ok := pos[name]; ok && idx < len(vals) && vals[idx] != nil {
			return sqlAnyString(vals[idx])
		}
		return ""
	}
	out := make([]ServerProcess, 0)
	for rows.Next() {
		clear(vals)
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		tSec, _ := strconv.ParseInt(strings.TrimSpace(get("time")), 10, 64)
		out = append(out, ServerProcess{ID: get("id"), User: get("user"), Host: get("host"), Database: get("db"), Command: get("command"), TimeSec: tSec, State: get("state"), Query: get("info")})
	}
	return out, rows.Err()
}

func listPostgresProcesses(ctx context.Context, h *sql.DB) ([]ServerProcess, error) {
	rows, err := h.QueryContext(ctx, `SELECT pid::text, COALESCE(usename, ''), COALESCE(client_addr::text, ''), COALESCE(datname, ''), COALESCE(backend_type, ''), COALESCE(EXTRACT(EPOCH FROM (now() - query_start))::bigint, 0), COALESCE(state, ''), COALESCE(query, '') FROM pg_stat_activity ORDER BY pid`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]ServerProcess, 0)
	for rows.Next() {
		var p ServerProcess
		if err := rows.Scan(&p.ID, &p.User, &p.Host, &p.Database, &p.Command, &p.TimeSec, &p.State, &p.Query); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func listMSSQLProcesses(ctx context.Context, h *sql.DB) ([]ServerProcess, error) {
	rows, err := h.QueryContext(ctx, `
		SELECT CAST(s.session_id AS VARCHAR(20)),
		       COALESCE(s.login_name, ''),
		       COALESCE(s.host_name, ''),
		       COALESCE(DB_NAME(s.database_id), ''),
		       COALESCE(r.command, s.status, ''),
		       COALESCE(r.total_elapsed_time / 1000, 0),
		       COALESCE(r.status, s.status, ''),
		       COALESCE(t.text, '')
		FROM sys.dm_exec_sessions s
		LEFT JOIN sys.dm_exec_requests r ON r.session_id = s.session_id
		OUTER APPLY sys.dm_exec_sql_text(r.sql_handle) t
		WHERE s.is_user_process = 1
		ORDER BY s.session_id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]ServerProcess, 0)
	for rows.Next() {
		var p ServerProcess
		if err := rows.Scan(&p.ID, &p.User, &p.Host, &p.Database, &p.Command, &p.TimeSec, &p.State, &p.Query); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// KillServerProcess cancels an active query/process by positive integer ID.
// Refuses execution when conn.ReadOnly is true.
func (m *Manager) KillServerProcess(ctx context.Context, conn store.DBConnection, password, processID string) error {
	if conn.ReadOnly {
		return fmt.Errorf("blocked by read-only lock: cannot kill server process")
	}
	trimmed := strings.TrimSpace(processID)
	pid, err := strconv.ParseInt(trimmed, 10, 64)
	if err != nil || pid <= 0 || strings.HasPrefix(trimmed, "+") {
		return fmt.Errorf("invalid process ID %q: must be a positive integer", processID)
	}
	if strings.EqualFold(strings.TrimSpace(conn.Engine), "sqlite") {
		return fmt.Errorf("kill server process is not supported for SQLite")
	}
	return m.withAdminHandle(ctx, conn, password, func(ctx context.Context, h *sql.DB, eng string) error {
		switch eng {
		case "mysql", "mariadb":
			_, qerr := h.ExecContext(ctx, fmt.Sprintf("KILL QUERY %d", pid))
			return qerr
		case "postgres":
			var cancelled bool
			if qerr := h.QueryRowContext(ctx, `SELECT pg_cancel_backend($1)`, pid).Scan(&cancelled); qerr != nil {
				return qerr
			}
			if !cancelled {
				return fmt.Errorf("process %d could not be cancelled (already exited or not permitted)", pid)
			}
			return nil
		case "mssql":
			_, qerr := h.ExecContext(ctx, fmt.Sprintf("KILL %d", pid))
			return qerr
		default:
			return fmt.Errorf("unsupported database engine %q", conn.Engine)
		}
	})
}

var sqliteVariablePragmas = []struct{ name, category string }{
	{"journal_mode", "wal"}, {"wal_autocheckpoint", "wal"}, {"synchronous", "durability"},
	{"page_size", "storage"}, {"page_count", "storage"}, {"freelist_count", "storage"},
	{"max_page_count", "storage"}, {"journal_size_limit", "storage"}, {"auto_vacuum", "storage"},
	{"cache_size", "memory"}, {"mmap_size", "memory"}, {"temp_store", "memory"},
	{"foreign_keys", "schema"}, {"recursive_triggers", "schema"}, {"encoding", "locale"},
	{"busy_timeout", "concurrency"}, {"locking_mode", "concurrency"}, {"read_uncommitted", "concurrency"},
	{"secure_delete", "security"}, {"user_version", "meta"}, {"schema_version", "meta"}, {"application_id", "meta"},
}

// ListServerVariables returns server variables (or key PRAGMAs on SQLite), filtered case-insensitively.
func (m *Manager) ListServerVariables(ctx context.Context, conn store.DBConnection, password, filter string) ([]ServerKV, error) {
	lf := strings.ToLower(strings.TrimSpace(filter))
	var items []ServerKV
	err := m.withAdminHandle(ctx, conn, password, func(ctx context.Context, h *sql.DB, eng string) error {
		var qerr error
		switch eng {
		case "mysql", "mariadb":
			items, qerr = queryMySQLKV(ctx, h, `SHOW VARIABLES`, "variable", lf)
		case "postgres":
			items, qerr = listPostgresVariables(ctx, h, lf)
		case "sqlite":
			items = listSQLiteVariables(ctx, h, lf)
		case "mssql":
			items, qerr = listMSSQLVariables(ctx, h, lf)
		default:
			return fmt.Errorf("unsupported database engine %q", conn.Engine)
		}
		return qerr
	})
	return items, err
}

func queryMySQLKV(ctx context.Context, h *sql.DB, stmt, category, lf string) ([]ServerKV, error) {
	rows, err := h.QueryContext(ctx, stmt)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]ServerKV, 0)
	for rows.Next() {
		var name, val sql.NullString
		if err := rows.Scan(&name, &val); err != nil {
			return nil, err
		}
		out = appendMatchingKV(out, name.String, val.String, category, lf)
	}
	return out, rows.Err()
}

func listPostgresVariables(ctx context.Context, h *sql.DB, lf string) ([]ServerKV, error) {
	rows, err := h.QueryContext(ctx, `SELECT name, COALESCE(setting, ''), COALESCE(category, '') FROM pg_settings ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]ServerKV, 0)
	for rows.Next() {
		var kv ServerKV
		if err := rows.Scan(&kv.Name, &kv.Value, &kv.Category); err != nil {
			return nil, err
		}
		if matchServerKVFilter(kv, lf) {
			out = append(out, kv)
		}
	}
	return out, rows.Err()
}

func listSQLiteVariables(ctx context.Context, h *sql.DB, lf string) []ServerKV {
	out := make([]ServerKV, 0, len(sqliteVariablePragmas)+1)
	var ver string
	if h.QueryRowContext(ctx, `SELECT sqlite_version()`).Scan(&ver) == nil {
		out = appendMatchingKV(out, "sqlite_version", ver, "meta", lf)
	}
	for _, p := range sqliteVariablePragmas {
		if val := querySinglePragmaString(ctx, h, p.name); val != "" {
			out = appendMatchingKV(out, p.name, val, p.category, lf)
		}
	}
	return out
}

func listMSSQLVariables(ctx context.Context, h *sql.DB, lf string) ([]ServerKV, error) {
	rows, err := h.QueryContext(ctx, `SELECT name, CAST(value_in_use AS NVARCHAR(256)), COALESCE(description, 'config') FROM sys.configurations ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]ServerKV, 0)
	for rows.Next() {
		var kv ServerKV
		if err := rows.Scan(&kv.Name, &kv.Value, &kv.Category); err != nil {
			return nil, err
		}
		if matchServerKVFilter(kv, lf) {
			out = append(out, kv)
		}
	}
	return out, rows.Err()
}

// ListServerStatus returns runtime server metrics (or PRAGMA/storage stats on SQLite), filtered case-insensitively.
func (m *Manager) ListServerStatus(ctx context.Context, conn store.DBConnection, password, filter string) ([]ServerKV, error) {
	lf := strings.ToLower(strings.TrimSpace(filter))
	var items []ServerKV
	err := m.withAdminHandle(ctx, conn, password, func(ctx context.Context, h *sql.DB, eng string) error {
		var qerr error
		switch eng {
		case "mysql", "mariadb":
			items, qerr = queryMySQLKV(ctx, h, `SHOW GLOBAL STATUS`, "status", lf)
		case "postgres":
			items, qerr = listPostgresStatus(ctx, h, lf)
		case "sqlite":
			items = listSQLiteStatus(ctx, h, lf)
		case "mssql":
			items, qerr = listMSSQLStatus(ctx, h, lf)
		default:
			return fmt.Errorf("unsupported database engine %q", conn.Engine)
		}
		return qerr
	})
	return items, err
}

func listPostgresStatus(ctx context.Context, h *sql.DB, lf string) ([]ServerKV, error) {
	out, err := scanRowAsKV(ctx, h, `SELECT numbackends, xact_commit, xact_rollback, blks_read, blks_hit, tup_returned, tup_fetched, tup_inserted, tup_updated, tup_deleted, deadlocks FROM pg_stat_database WHERE datname = current_database()`, "database", lf)
	if err != nil {
		return nil, err
	}
	if bg, berr := scanRowAsKV(ctx, h, `SELECT checkpoints_timed, checkpoints_req, buffers_checkpoint, buffers_clean, buffers_backend, buffers_alloc FROM pg_stat_bgwriter`, "bgwriter", lf); berr == nil {
		out = append(out, bg...)
	} else if cp, cerr := scanRowAsKV(ctx, h, `SELECT num_timed AS checkpoints_timed, num_requested AS checkpoints_req, buffers_written FROM pg_stat_checkpointer`, "checkpointer", lf); cerr == nil {
		out = append(out, cp...) // PostgreSQL 17+ moved checkpoint stats to pg_stat_checkpointer.
	}
	return out, nil
}

func listSQLiteStatus(ctx context.Context, h *sql.DB, lf string) []ServerKV {
	out := make([]ServerKV, 0, 12)
	var pageSize, pageCount, freelistCount int64
	for _, name := range []string{"page_size", "page_count", "freelist_count", "cache_size", "cache_spill", "journal_mode", "wal_autocheckpoint"} {
		val := querySinglePragmaString(ctx, h, name)
		if val == "" {
			continue
		}
		switch name {
		case "page_size":
			pageSize, _ = strconv.ParseInt(val, 10, 64)
		case "page_count":
			pageCount, _ = strconv.ParseInt(val, 10, 64)
		case "freelist_count":
			freelistCount, _ = strconv.ParseInt(val, 10, 64)
		}
		out = appendMatchingKV(out, name, val, "stats", lf)
	}
	if pageSize > 0 && pageCount >= 0 {
		out = appendMatchingKV(out, "database_bytes", strconv.FormatInt(pageSize*pageCount, 10), "storage", lf)
		out = appendMatchingKV(out, "freelist_bytes", strconv.FormatInt(pageSize*freelistCount, 10), "storage", lf)
	}
	for _, kind := range []struct{ key, sqlTy string }{{"table_count", "table"}, {"view_count", "view"}, {"index_count", "index"}} {
		var cnt int64
		if h.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type = ? AND name NOT LIKE 'sqlite_%'`, kind.sqlTy).Scan(&cnt) == nil {
			out = appendMatchingKV(out, kind.key, strconv.FormatInt(cnt, 10), "objects", lf)
		}
	}
	return out
}

func listMSSQLStatus(ctx context.Context, h *sql.DB, lf string) ([]ServerKV, error) {
	rows, err := h.QueryContext(ctx, `SELECT TOP 100 RTRIM(counter_name), CAST(cntr_value AS VARCHAR(32)), RTRIM(object_name) FROM sys.dm_os_performance_counters WHERE instance_name = '' OR instance_name = '_Total' ORDER BY object_name, counter_name`)
	if err != nil {
		if isPermissionDeniedError(err) {
			return []ServerKV{}, nil
		}
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]ServerKV, 0)
	for rows.Next() {
		var kv ServerKV
		if err := rows.Scan(&kv.Name, &kv.Value, &kv.Category); err != nil {
			return nil, err
		}
		if matchServerKVFilter(kv, lf) {
			out = append(out, kv)
		}
	}
	return out, rows.Err()
}

// ListServerUsers returns database accounts/roles (empty slice on SQLite or MySQL permission errors).
func (m *Manager) ListServerUsers(ctx context.Context, conn store.DBConnection, password string) ([]ServerUser, error) {
	if strings.EqualFold(strings.TrimSpace(conn.Engine), "sqlite") {
		return []ServerUser{}, nil
	}
	var users []ServerUser
	err := m.withAdminHandle(ctx, conn, password, func(ctx context.Context, h *sql.DB, eng string) error {
		var qerr error
		switch eng {
		case "mysql", "mariadb":
			users, qerr = listMySQLUsers(ctx, h)
		case "postgres":
			users, qerr = listPostgresUsers(ctx, h)
		case "mssql":
			users, qerr = listMSSQLUsers(ctx, h)
		default:
			return fmt.Errorf("unsupported database engine %q", conn.Engine)
		}
		return qerr
	})
	return users, err
}

func listMySQLUsers(ctx context.Context, h *sql.DB) ([]ServerUser, error) {
	rows, err := h.QueryContext(ctx, `SELECT User, Host FROM mysql.user ORDER BY User, Host`)
	if err != nil {
		if isPermissionDeniedError(err) {
			return []ServerUser{}, nil
		}
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]ServerUser, 0)
	for rows.Next() {
		var user, host sql.NullString
		if err := rows.Scan(&user, &host); err != nil {
			return nil, err
		}
		out = append(out, ServerUser{Name: user.String, Host: host.String, CanLogin: true})
	}
	return out, rows.Err()
}

func listMSSQLUsers(ctx context.Context, h *sql.DB) ([]ServerUser, error) {
	rows, err := h.QueryContext(ctx, `
		SELECT name, type_desc,
		       CASE WHEN IS_SRVROLEMEMBER('sysadmin', name) = 1 THEN 1 ELSE 0 END,
		       CASE WHEN authentication_type <> 0 THEN 1 ELSE 0 END
		FROM sys.database_principals
		WHERE type IN ('S', 'U', 'G') AND name NOT LIKE '##%'
		ORDER BY name`)
	if err != nil {
		if isPermissionDeniedError(err) {
			return []ServerUser{}, nil
		}
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]ServerUser, 0)
	for rows.Next() {
		var u ServerUser
		var su, login int
		if err := rows.Scan(&u.Name, &u.Grants, &su, &login); err != nil {
			return nil, err
		}
		u.Superuser = su == 1
		u.CanLogin = login == 1
		out = append(out, u)
	}
	return out, rows.Err()
}

func listPostgresUsers(ctx context.Context, h *sql.DB) ([]ServerUser, error) {
	rows, err := h.QueryContext(ctx, `SELECT rolname, rolsuper, rolcanlogin FROM pg_roles ORDER BY rolname`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]ServerUser, 0)
	for rows.Next() {
		var u ServerUser
		if err := rows.Scan(&u.Name, &u.Superuser, &u.CanLogin); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}
