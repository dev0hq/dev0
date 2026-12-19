package db

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/registry"
	"github.com/dev0hq/dev0/internal/store"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	_ "modernc.org/sqlite"
)

// ColumnInfo describes a column inside a database table.
type ColumnInfo struct {
	Name       string `json:"name"`
	Type       string `json:"type"`
	Nullable   bool   `json:"nullable"`
	PrimaryKey bool   `json:"primaryKey"`
	Default    string `json:"default,omitempty"`
}

const (
	maxQueryRows   = 5000
	maxQueryBytes  = 16 << 20 // 16 MiB total result bytes
	maxCellBytes   = 64 << 10 // 64 KiB per cell
	maxExportBytes = 16 << 20 // 16 MiB CSV/JSON export cap
	maxDBPools     = 16
	dbPoolIdleTTL  = 2 * time.Minute
)

var (
	sysCertPoolOnce sync.Once
	sysCertPool     *x509.CertPool
	sysCertPoolErr  error
)

func systemCertPool() (*x509.CertPool, error) {
	sysCertPoolOnce.Do(func() {
		sysCertPool, sysCertPoolErr = x509.SystemCertPool()
	})
	return sysCertPool, sysCertPoolErr
}

// QueryResult holds paginated rows returned by an executed query.
type QueryResult struct {
	Columns      []string `json:"columns"`
	Rows         [][]any  `json:"rows"`
	RowCount     int      `json:"rowCount"`
	AffectedRows int64    `json:"affectedRows"`
	DurationMs   int64    `json:"durationMs"`
	ExecutedSQL  string   `json:"executedSql"`
	Truncated    bool     `json:"truncated,omitempty"`
	Warning      string   `json:"warning,omitempty"`
}

// DialFunc opens a network connection (optionally tunneled over SSH).
type DialFunc func(ctx context.Context, sshHostID, network, addr string) (net.Conn, error)

// DriverFactory builds a *sql.DB for a connection profile and secret.
type DriverFactory func(conn store.DBConnection, password string, dial DialFunc) (*sql.DB, error)

var drivers = registry.New[DriverFactory]()

func init() {
	_ = drivers.Register("sqlite", openSQLite)
	_ = drivers.Register("mysql", openMySQL)
	_ = drivers.Register("postgres", openPostgres)
}

// RegisterDriver registers a new SQL engine (e.g., sqlserver, clickhouse).
func RegisterDriver(engine string, factory DriverFactory) error {
	return drivers.Register(strings.ToLower(engine), factory)
}

// RegisteredEngines returns all registered SQL engine identifiers.
func RegisteredEngines() []string { return drivers.Keys() }

var plainNegNumRe = regexp.MustCompile(`^-\d+(\.\d+)?$`)

func isLoopbackHost(host string) bool {
	h := strings.ToLower(strings.Trim(strings.TrimSpace(host), "[]"))
	return h == "127.0.0.1" || h == "::1" || h == "localhost"
}

func resolveDBTLS(conn store.DBConnection, host string) (*tls.Config, error) {
	mode := strings.ToLower(strings.TrimSpace(conn.TLSMode))
	if mode == "disable" {
		return nil, nil
	}
	if mode == "" {
		if conn.SSHHostID != "" || isLoopbackHost(host) {
			return nil, nil
		}
		mode = "verify-full"
	}
	switch mode {
	case "verify-full":
		return &tls.Config{
			MinVersion: tls.VersionTLS12,
			ServerName: host,
		}, nil
	case "require":
		return &tls.Config{
			MinVersion:         tls.VersionTLS12,
			InsecureSkipVerify: true,
			ServerName:         host,
		}, nil
	case "verify-ca":
		return &tls.Config{
			MinVersion:         tls.VersionTLS12,
			InsecureSkipVerify: true,
			VerifyConnection: func(cs tls.ConnectionState) error {
				if len(cs.PeerCertificates) == 0 {
					return fmt.Errorf("server presented no TLS certificate")
				}
				roots, err := systemCertPool()
				if err != nil {
					return fmt.Errorf("load system CA pool: %w", err)
				}
				intermediates := x509.NewCertPool()
				for _, cert := range cs.PeerCertificates[1:] {
					intermediates.AddCert(cert)
				}
				_, err = cs.PeerCertificates[0].Verify(x509.VerifyOptions{
					Roots:         roots,
					Intermediates: intermediates,
				})
				return err
			},
		}, nil
	default:
		return nil, fmt.Errorf("unsupported tlsMode %q (expected disable, require, verify-ca, or verify-full)", conn.TLSMode)
	}
}

func scrubErrSecret(err error, password string) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	if password != "" {
		msg = strings.ReplaceAll(msg, password, "[REDACTED]")
	}
	return fmt.Errorf("%s", store.Redact(msg))
}

func buildSQLiteURI(filePath string, readOnly bool) (string, error) {
	trimmed := strings.TrimSpace(filePath)
	if trimmed == "" {
		return "", fmt.Errorf("SQLite connection requires filePath")
	}
	if strings.HasPrefix(strings.ToLower(trimmed), "file:") {
		return "", fmt.Errorf("SQLite filePath must be a filesystem path, not a file: URI")
	}
	if strings.ContainsAny(trimmed, "?#\x00") {
		return "", fmt.Errorf("SQLite filePath contains disallowed URI characters")
	}
	abs, err := filepath.Abs(trimmed)
	if err != nil {
		return "", fmt.Errorf("resolve SQLite path: %w", err)
	}
	slash := filepath.ToSlash(abs)
	if !strings.HasPrefix(slash, "/") {
		slash = "/" + slash
	}
	rawQuery := "_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)"
	if readOnly {
		rawQuery = "mode=ro&_pragma=query_only(ON)&" + rawQuery
	}
	u := url.URL{
		Scheme:   "file",
		Path:     slash,
		RawQuery: rawQuery,
	}
	return u.String(), nil
}

func openSQLite(conn store.DBConnection, _ string, _ DialFunc) (*sql.DB, error) {
	dsn, err := buildSQLiteURI(conn.FilePath, conn.ReadOnly)
	if err != nil {
		return nil, err
	}
	h, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	h.SetMaxOpenConns(1)
	return h, nil
}

func openMySQL(conn store.DBConnection, password string, dial DialFunc) (*sql.DB, error) {
	port := conn.Port
	if port <= 0 {
		port = 3306
	}
	host := conn.Host
	if host == "" {
		host = "127.0.0.1"
	}
	tlsCfg, err := resolveDBTLS(conn, host)
	if err != nil {
		return nil, err
	}
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	cfg := mysql.NewConfig()
	cfg.User = conn.Username
	cfg.Passwd = password
	cfg.DBName = conn.DatabaseName
	cfg.ParseTime = true
	cfg.Timeout = 10 * time.Second
	cfg.ReadTimeout = 30 * time.Second
	cfg.WriteTimeout = 30 * time.Second
	cfg.Net = "tcp"
	cfg.Addr = addr
	cfg.TLS = tlsCfg
	if conn.ReadOnly {
		if cfg.Params == nil {
			cfg.Params = make(map[string]string)
		}
		cfg.Params["transaction_read_only"] = "1"
	}

	if conn.SSHHostID != "" && dial != nil {
		sshHostID := conn.SSHHostID
		cfg.DialFunc = func(ctx context.Context, network, target string) (net.Conn, error) {
			return dial(ctx, sshHostID, network, target)
		}
	}
	connector, err := mysql.NewConnector(cfg)
	if err != nil {
		return nil, scrubErrSecret(err, password)
	}
	return sql.OpenDB(connector), nil
}

func openPostgres(conn store.DBConnection, password string, dial DialFunc) (*sql.DB, error) {
	port := conn.Port
	if port <= 0 {
		port = 5432
	}
	if port > 65535 {
		return nil, fmt.Errorf("invalid postgres port %d", port)
	}
	host := conn.Host
	if host == "" {
		host = "127.0.0.1"
	}
	tlsCfg, err := resolveDBTLS(conn, host)
	if err != nil {
		return nil, err
	}
	pc, err := pgx.ParseConfig("")
	if err != nil {
		return nil, scrubErrSecret(err, password)
	}
	pc.Host = host
	pc.Port = uint16(port)
	pc.User = conn.Username
	pc.Password = password
	pc.Database = conn.DatabaseName
	pc.ConnectTimeout = 10 * time.Second
	pc.TLSConfig = tlsCfg
	if pc.RuntimeParams == nil {
		pc.RuntimeParams = make(map[string]string)
	}
	if conn.ReadOnly {
		pc.RuntimeParams["default_transaction_read_only"] = "on"
	}
	if conn.SSHHostID != "" && dial != nil {
		sshHostID := conn.SSHHostID
		pc.DialFunc = func(ctx context.Context, network, addr string) (net.Conn, error) {
			return dial(ctx, sshHostID, network, addr)
		}
	}
	return stdlib.OpenDB(*pc), nil
}

type cancelEntry struct {
	id     uint64
	cancel context.CancelFunc
}

// Manager pools active DB handles and tracks cancellable in-flight queries.
type Manager struct {
	mu           sync.Mutex
	dial         DialFunc
	nextCancelID uint64
	cancels      map[string]cancelEntry
}

// NewManager creates a database query/introspection manager.
func NewManager(dial DialFunc) *Manager {
	return &Manager{
		dial:    dial,
		cancels: make(map[string]cancelEntry),
	}
}

type dbPoolKey struct {
	mgr    *Manager
	connID string
}

type dbPoolEntry struct {
	configHash string
	db         *sql.DB
	lastUsed   time.Time
}

var (
	dbPoolMu      sync.Mutex
	dbPools       = make(map[dbPoolKey]*dbPoolEntry)
	dbReaperArmed bool
)

func hashDBConfig(conn store.DBConnection, password string) string {
	h := sha256.New()
	writeField := func(s string) {
		fmt.Fprintf(h, "%d:%s|", len(s), s)
	}
	writeField(strings.ToLower(conn.Engine))
	writeField(conn.Host)
	writeField(strconv.Itoa(conn.Port))
	writeField(conn.Username)
	writeField(conn.DatabaseName)
	writeField(conn.FilePath)
	writeField(conn.SSHHostID)
	writeField(strconv.FormatBool(conn.ReadOnly))
	writeField(strings.ToLower(strings.TrimSpace(conn.TLSMode)))
	writeField(password)
	return hex.EncodeToString(h.Sum(nil))
}

func armDBPoolReaperLocked() {
	if dbReaperArmed || len(dbPools) == 0 {
		return
	}
	dbReaperArmed = true
	time.AfterFunc(30*time.Second, reapIdleDBPools)
}

func reapIdleDBPools() {
	now := time.Now()
	var stale []*sql.DB
	dbPoolMu.Lock()
	dbReaperArmed = false
	for k, e := range dbPools {
		if now.Sub(e.lastUsed) >= dbPoolIdleTTL {
			stale = append(stale, e.db)
			delete(dbPools, k)
		}
	}
	armDBPoolReaperLocked()
	dbPoolMu.Unlock()
	for _, h := range stale {
		_ = h.Close()
	}
}

// EvictPool closes and removes any pooled *sql.DB handle cached for connID.
func EvictPool(connID string) {
	if connID == "" {
		return
	}
	var closed []*sql.DB
	dbPoolMu.Lock()
	for k, e := range dbPools {
		if k.connID == connID {
			closed = append(closed, e.db)
			delete(dbPools, k)
		}
	}
	dbPoolMu.Unlock()
	for _, h := range closed {
		_ = h.Close()
	}
}

// ClosePools closes and removes every pooled *sql.DB handle across all managers.
func ClosePools() {
	var closed []*sql.DB
	dbPoolMu.Lock()
	for k, e := range dbPools {
		closed = append(closed, e.db)
		delete(dbPools, k)
	}
	dbPoolMu.Unlock()
	for _, h := range closed {
		_ = h.Close()
	}
}

// ClosePools closes all pooled *sql.DB handles created by this Manager.
func (m *Manager) ClosePools() {
	var closed []*sql.DB
	dbPoolMu.Lock()
	for k, e := range dbPools {
		if k.mgr == m {
			closed = append(closed, e.db)
			delete(dbPools, k)
		}
	}
	dbPoolMu.Unlock()
	for _, h := range closed {
		_ = h.Close()
	}
}

func (m *Manager) acquire(conn store.DBConnection, password string) (*sql.DB, func(), error) {
	if conn.ID == "" {
		h, err := m.open(conn, password)
		if err != nil {
			return nil, nil, err
		}
		return h, func() { _ = h.Close() }, nil
	}

	key := dbPoolKey{mgr: m, connID: conn.ID}
	cfgHash := hashDBConfig(conn, password)
	now := time.Now()

	dbPoolMu.Lock()
	if existing, ok := dbPools[key]; ok {
		if existing.configHash == cfgHash {
			existing.lastUsed = now
			h := existing.db
			dbPoolMu.Unlock()
			return h, func() {}, nil
		}
		delete(dbPools, key)
		old := existing.db
		dbPoolMu.Unlock()
		_ = old.Close()
	} else {
		dbPoolMu.Unlock()
	}

	fresh, err := m.open(conn, password)
	if err != nil {
		return nil, nil, err
	}
	fresh.SetConnMaxIdleTime(dbPoolIdleTTL)
	if strings.EqualFold(conn.Engine, "sqlite") {
		fresh.SetMaxOpenConns(1)
		fresh.SetMaxIdleConns(1)
	} else {
		fresh.SetMaxOpenConns(4)
		fresh.SetMaxIdleConns(2)
	}

	var evicted []*sql.DB
	dbPoolMu.Lock()
	if winner, ok := dbPools[key]; ok && winner.configHash == cfgHash {
		winner.lastUsed = time.Now()
		h := winner.db
		dbPoolMu.Unlock()
		_ = fresh.Close()
		return h, func() {}, nil
	} else if ok {
		evicted = append(evicted, winner.db)
		delete(dbPools, key)
	}
	for len(dbPools) >= maxDBPools {
		var (
			oldestKey dbPoolKey
			oldestAt  time.Time
			found     bool
		)
		for k, e := range dbPools {
			if !found || e.lastUsed.Before(oldestAt) {
				oldestKey = k
				oldestAt = e.lastUsed
				found = true
			}
		}
		if !found {
			break
		}
		evicted = append(evicted, dbPools[oldestKey].db)
		delete(dbPools, oldestKey)
	}
	dbPools[key] = &dbPoolEntry{
		configHash: cfgHash,
		db:         fresh,
		lastUsed:   time.Now(),
	}
	armDBPoolReaperLocked()
	dbPoolMu.Unlock()

	for _, h := range evicted {
		go func(old *sql.DB) { _ = old.Close() }(h)
	}
	return fresh, func() {}, nil
}

func (m *Manager) open(conn store.DBConnection, password string) (*sql.DB, error) {
	factory, ok := drivers.Get(strings.ToLower(conn.Engine))
	if !ok {
		return nil, fmt.Errorf("unsupported database engine %q", conn.Engine)
	}
	return factory(conn, password, m.dial)
}

// TestConnection verifies reachability with a short timeout.
func (m *Manager) TestConnection(conn store.DBConnection, password string) error {
	handle, err := m.open(conn, password)
	if err != nil {
		return err
	}
	defer func() { _ = handle.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	return handle.PingContext(ctx)
}

func listTablesWithHandle(ctx context.Context, handle *sql.DB, engine string) ([]string, error) {
	var q string
	switch strings.ToLower(engine) {
	case "sqlite":
		q = `SELECT name FROM sqlite_master WHERE type IN ('table','view') AND name NOT LIKE 'sqlite_%' ORDER BY name`
	case "mysql":
		q = `SHOW TABLES`
	case "postgres":
		q = `SELECT table_name FROM information_schema.tables WHERE table_schema = 'public' ORDER BY table_name`
	default:
		return nil, fmt.Errorf("unsupported engine %q", engine)
	}

	rows, err := handle.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]string, 0)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out = append(out, name)
	}
	return out, rows.Err()
}

// ListTables returns table names for sqlite, mysql, or postgres.
func (m *Manager) ListTables(conn store.DBConnection, password string) ([]string, error) {
	handle, release, err := m.acquire(conn, password)
	if err != nil {
		return nil, err
	}
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	return listTablesWithHandle(ctx, handle, conn.Engine)
}

func describeTableWithHandle(ctx context.Context, handle *sql.DB, engine, table string) ([]ColumnInfo, error) {
	switch strings.ToLower(engine) {
	case "sqlite":
		rows, err := handle.QueryContext(ctx, `SELECT cid, name, type, "notnull", dflt_value, pk FROM pragma_table_info(?) ORDER BY cid`, table)
		if err != nil {
			return nil, err
		}
		defer func() { _ = rows.Close() }()
		var cols []ColumnInfo
		for rows.Next() {
			var cid, notNull, pk int
			var name, colType string
			var dflt sql.NullString
			if err := rows.Scan(&cid, &name, &colType, &notNull, &dflt, &pk); err != nil {
				return nil, err
			}
			cols = append(cols, ColumnInfo{Name: name, Type: colType, Nullable: notNull == 0, PrimaryKey: pk > 0, Default: dflt.String})
		}
		return cols, rows.Err()
	case "postgres":
		rows, err := handle.QueryContext(ctx,
			`SELECT c.column_name, c.data_type, c.is_nullable, COALESCE(c.column_default, ''),
			        EXISTS (
			          SELECT 1 FROM information_schema.table_constraints tc
			          JOIN information_schema.key_column_usage kcu
			            ON tc.constraint_name = kcu.constraint_name
			           AND tc.table_schema = kcu.table_schema
			           AND tc.table_name = kcu.table_name
			          WHERE tc.constraint_type = 'PRIMARY KEY'
			            AND tc.table_schema = c.table_schema
			            AND tc.table_name = c.table_name
			            AND kcu.column_name = c.column_name
			        ) AS is_pk
			 FROM information_schema.columns c
			 WHERE c.table_schema='public' AND c.table_name=$1
			 ORDER BY c.ordinal_position`, table)
		if err != nil {
			return nil, err
		}
		defer func() { _ = rows.Close() }()
		var cols []ColumnInfo
		for rows.Next() {
			var name, typ, nullable, dflt string
			var isPK bool
			if err := rows.Scan(&name, &typ, &nullable, &dflt, &isPK); err != nil {
				return nil, err
			}
			cols = append(cols, ColumnInfo{Name: name, Type: typ, Nullable: nullable == "YES", PrimaryKey: isPK, Default: dflt})
		}
		return cols, rows.Err()
	case "mysql":
		rows, err := handle.QueryContext(ctx,
			`SELECT column_name, column_type, is_nullable, column_key, COALESCE(column_default, '')
			 FROM information_schema.columns WHERE table_schema=DATABASE() AND table_name=? ORDER BY ordinal_position`, table)
		if err != nil {
			return nil, err
		}
		defer func() { _ = rows.Close() }()
		var cols []ColumnInfo
		for rows.Next() {
			var name, typ, nullable, key, dflt string
			if err := rows.Scan(&name, &typ, &nullable, &key, &dflt); err != nil {
				return nil, err
			}
			cols = append(cols, ColumnInfo{Name: name, Type: typ, Nullable: nullable == "YES", PrimaryKey: key == "PRI", Default: dflt})
		}
		return cols, rows.Err()
	default:
		return nil, fmt.Errorf("unsupported engine %q", engine)
	}
}

// DescribeTable returns column definitions for one table.
func (m *Manager) DescribeTable(conn store.DBConnection, password, table string) ([]ColumnInfo, error) {
	handle, release, err := m.acquire(conn, password)
	if err != nil {
		return nil, err
	}
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	return describeTableWithHandle(ctx, handle, conn.Engine, table)
}

func loadSchemaMapWithHandle(ctx context.Context, handle *sql.DB, engine string) (map[string][]ColumnInfo, error) {
	switch strings.ToLower(engine) {
	case "mysql":
		rows, err := handle.QueryContext(ctx,
			`SELECT table_name, column_name, column_type, is_nullable, column_key, COALESCE(column_default, '')
			 FROM information_schema.columns
			 WHERE table_schema = DATABASE()
			 ORDER BY table_name, ordinal_position`)
		if err != nil {
			return nil, err
		}
		defer func() { _ = rows.Close() }()
		res := make(map[string][]ColumnInfo)
		for rows.Next() {
			var tbl, name, typ, nullable, key, dflt string
			if err := rows.Scan(&tbl, &name, &typ, &nullable, &key, &dflt); err != nil {
				return nil, err
			}
			res[tbl] = append(res[tbl], ColumnInfo{Name: name, Type: typ, Nullable: nullable == "YES", PrimaryKey: key == "PRI", Default: dflt})
		}
		return res, rows.Err()
	case "postgres":
		rows, err := handle.QueryContext(ctx,
			`SELECT c.table_name, c.column_name, c.data_type, c.is_nullable, COALESCE(c.column_default, ''),
			        (pk.column_name IS NOT NULL) AS is_pk
			 FROM information_schema.columns c
			 LEFT JOIN (
			   SELECT DISTINCT kcu.table_schema, kcu.table_name, kcu.column_name
			   FROM information_schema.table_constraints tc
			   JOIN information_schema.key_column_usage kcu
			     ON tc.constraint_name = kcu.constraint_name
			    AND tc.table_schema = kcu.table_schema
			    AND tc.table_name = kcu.table_name
			   WHERE tc.constraint_type = 'PRIMARY KEY'
			     AND tc.table_schema = 'public'
			 ) pk
			   ON pk.table_schema = c.table_schema
			  AND pk.table_name = c.table_name
			  AND pk.column_name = c.column_name
			 WHERE c.table_schema = 'public'
			 ORDER BY c.table_name, c.ordinal_position`)
		if err != nil {
			return nil, err
		}
		defer func() { _ = rows.Close() }()
		res := make(map[string][]ColumnInfo)
		for rows.Next() {
			var tbl, name, typ, nullable, dflt string
			var isPK bool
			if err := rows.Scan(&tbl, &name, &typ, &nullable, &dflt, &isPK); err != nil {
				return nil, err
			}
			res[tbl] = append(res[tbl], ColumnInfo{Name: name, Type: typ, Nullable: nullable == "YES", PrimaryKey: isPK, Default: dflt})
		}
		return res, rows.Err()
	}

	tables, err := listTablesWithHandle(ctx, handle, engine)
	if err != nil {
		return nil, err
	}
	res := make(map[string][]ColumnInfo, len(tables))
	for _, tbl := range tables {
		cols, err := describeTableWithHandle(ctx, handle, engine, tbl)
		if err != nil {
			return nil, err
		}
		res[tbl] = cols
	}
	return res, nil
}

// LoadSchemaMap fetches every table and its columns (used by Schema Diff).
func (m *Manager) LoadSchemaMap(conn store.DBConnection, password string) (map[string][]ColumnInfo, error) {
	handle, release, err := m.acquire(conn, password)
	if err != nil {
		return nil, err
	}
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return loadSchemaMapWithHandle(ctx, handle, conn.Engine)
}

// PreviewTable selects a paginated slice of rows from table using strict identifier quoting.
func (m *Manager) PreviewTable(conn store.DBConnection, password, table string, limit, offset int) (QueryResult, error) {
	qTbl, err := quoteIdent(conn.Engine, table)
	if err != nil {
		return QueryResult{}, err
	}
	if limit <= 0 {
		limit = defaultQueryLimit
	} else if limit > maxQueryLimit {
		limit = maxQueryLimit
	}
	if offset < 0 {
		offset = 0
	}
	stmt := fmt.Sprintf("SELECT * FROM %s LIMIT %d OFFSET %d", qTbl, limit, offset)
	return m.RunQuery("", conn, password, stmt, true, limit, offset)
}

// CancelQuery aborts a running query for queryID if still active.
func (m *Manager) CancelQuery(queryID string) {
	m.mu.Lock()
	entry, ok := m.cancels[queryID]
	delete(m.cancels, queryID)
	m.mu.Unlock()
	if ok && entry.cancel != nil {
		entry.cancel()
	}
}

// RunQuery validates safe-mode rules, applies pagination to SELECTs, and executes with cancellation support.
func (m *Manager) RunQuery(queryID string, conn store.DBConnection, password, sqlText string, safeMode bool, limit, offset int) (QueryResult, error) {
	if err := ValidateQuery(sqlText, conn.ReadOnly, safeMode); err != nil {
		return QueryResult{}, err
	}
	execSQL := InjectPagination(sqlText, limit, offset)
	handle, release, err := m.acquire(conn, password)
	if err != nil {
		return QueryResult{}, err
	}
	defer release()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	if queryID != "" {
		m.mu.Lock()
		prev, hadPrev := m.cancels[queryID]
		m.nextCancelID++
		tokenID := m.nextCancelID
		m.cancels[queryID] = cancelEntry{id: tokenID, cancel: cancel}
		m.mu.Unlock()
		if hadPrev && prev.cancel != nil {
			prev.cancel()
		}
		defer func() {
			m.mu.Lock()
			if cur, exists := m.cancels[queryID]; exists && cur.id == tokenID {
				delete(m.cancels, queryID)
			}
			m.mu.Unlock()
			cancel()
		}()
	} else {
		defer cancel()
	}

	start := time.Now()
	verb := firstSQLVerb(execSQL)
	if verb == "SELECT" || verb == "WITH" || verb == "SHOW" || verb == "PRAGMA" || verb == "EXPLAIN" {
		rows, err := handle.QueryContext(ctx, execSQL)
		if err != nil {
			return QueryResult{}, err
		}
		defer func() { _ = rows.Close() }()
		cols, err := rows.Columns()
		if err != nil {
			return QueryResult{}, err
		}
		data := make([][]any, 0, 64)
		raw := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range raw {
			ptrs[i] = &raw[i]
		}
		totalBytes := 0
		truncated := false
		warning := ""
		for rows.Next() {
			if len(data) >= maxQueryRows {
				truncated = true
				warning = fmt.Sprintf("result truncated at %d rows", maxQueryRows)
				break
			}
			for i := range raw {
				raw[i] = nil
			}
			if err := rows.Scan(ptrs...); err != nil {
				return QueryResult{}, err
			}
			norm := make([]any, len(cols))
			for i, v := range raw {
				switch val := v.(type) {
				case []byte:
					if len(val) > maxCellBytes {
						s := string(val[:maxCellBytes]) + "... [truncated]"
						norm[i] = s
						totalBytes += len(s)
					} else {
						s := string(val)
						norm[i] = s
						totalBytes += len(s)
					}
				case string:
					if len(val) > maxCellBytes {
						s := val[:maxCellBytes] + "... [truncated]"
						norm[i] = s
						totalBytes += len(s)
					} else {
						norm[i] = val
						totalBytes += len(val)
					}
				default:
					norm[i] = val
					totalBytes += 16
				}
			}
			data = append(data, norm)
			if totalBytes >= maxQueryBytes {
				truncated = true
				warning = fmt.Sprintf("result truncated at %d MiB", maxQueryBytes>>20)
				break
			}
		}
		if err := rows.Err(); err != nil {
			return QueryResult{}, err
		}
		return QueryResult{
			Columns:     cols,
			Rows:        data,
			RowCount:    len(data),
			DurationMs:  time.Since(start).Milliseconds(),
			ExecutedSQL: execSQL,
			Truncated:   truncated,
			Warning:     warning,
		}, nil
	}

	res, err := handle.ExecContext(ctx, execSQL)
	if err != nil {
		return QueryResult{}, err
	}
	affected, _ := res.RowsAffected()
	return QueryResult{
		Columns:      []string{"affected_rows"},
		Rows:         [][]any{{affected}},
		RowCount:     1,
		AffectedRows: affected,
		DurationMs:   time.Since(start).Milliseconds(),
		ExecutedSQL:  execSQL,
	}, nil
}

func sanitizeCSVCell(cell string) string {
	if cell == "" {
		return ""
	}
	checkPrefix := func(s string) bool {
		if s == "" {
			return false
		}
		switch s[0] {
		case '=', '+', '@', '\t', '\r':
			return true
		case '-':
			return !plainNegNumRe.MatchString(strings.TrimSpace(s))
		default:
			return false
		}
	}
	trimmed := strings.TrimLeft(cell, " \v\f")
	if checkPrefix(cell) || checkPrefix(trimmed) {
		return "'" + cell
	}
	return cell
}

// ExportCSV serializes a QueryResult into RFC 4180 CSV text with spreadsheet formula neutralization.
func ExportCSV(res QueryResult) (string, error) {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	hdr := make([]string, len(res.Columns))
	for i, c := range res.Columns {
		hdr[i] = sanitizeCSVCell(c)
	}
	if err := w.Write(hdr); err != nil {
		return "", err
	}
	approxBytes := buf.Len()
	for i, row := range res.Rows {
		rec := make([]string, len(row))
		for j, v := range row {
			if v == nil {
				rec[j] = ""
			} else {
				rec[j] = sanitizeCSVCell(fmt.Sprint(v))
			}
			approxBytes += len(rec[j]) + 1
		}
		if approxBytes > maxExportBytes {
			return "", fmt.Errorf("CSV export exceeds %d MiB limit", maxExportBytes>>20)
		}
		if err := w.Write(rec); err != nil {
			return "", err
		}
		if i&255 == 255 {
			w.Flush()
			if buf.Len() > maxExportBytes {
				return "", fmt.Errorf("CSV export exceeds %d MiB limit", maxExportBytes>>20)
			}
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return "", err
	}
	if buf.Len() > maxExportBytes {
		return "", fmt.Errorf("CSV export exceeds %d MiB limit", maxExportBytes>>20)
	}
	return buf.String(), nil
}

// ExportJSON serializes a QueryResult as a pretty JSON array of objects.
func ExportJSON(res QueryResult) (string, error) {
	if len(res.Rows) == 0 {
		return "[]", nil
	}
	var buf bytes.Buffer
	buf.WriteString("[\n")
	obj := make(map[string]any, len(res.Columns))
	for rIdx, row := range res.Rows {
		clear(obj)
		for i, col := range res.Columns {
			if i < len(row) {
				obj[col] = row[i]
			} else {
				obj[col] = nil
			}
		}
		data, err := json.MarshalIndent(obj, "  ", "  ")
		if err != nil {
			return "", err
		}
		if rIdx > 0 {
			buf.WriteString(",\n")
		}
		if buf.Len()+2+len(data)+2 > maxExportBytes {
			return "", fmt.Errorf("JSON export exceeds %d MiB limit", maxExportBytes>>20)
		}
		buf.WriteString("  ")
		buf.Write(data)
	}
	buf.WriteString("\n]")
	return buf.String(), nil
}
