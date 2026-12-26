package db

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/hex"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/registry"
	"github.com/dev0hq/dev0/internal/store"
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
	maxResultSets  = 32       // cap result sets per multi-statement execution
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

// QueryResultSet holds rows returned by a single result set within a query execution.
type QueryResultSet struct {
	Columns   []string `json:"columns"`
	Rows      [][]any  `json:"rows"`
	RowCount  int      `json:"rowCount"`
	Truncated bool     `json:"truncated,omitempty"`
	Warning   string   `json:"warning,omitempty"`
}

// QueryResult holds paginated rows returned by an executed query.
type QueryResult struct {
	Columns      []string         `json:"columns"`
	Rows         [][]any          `json:"rows"`
	RowCount     int              `json:"rowCount"`
	TotalCount   *int64           `json:"totalCount,omitempty"`
	AffectedRows int64            `json:"affectedRows"`
	DurationMs   int64            `json:"durationMs"`
	ExecutedSQL  string           `json:"executedSql"`
	Truncated    bool             `json:"truncated,omitempty"`
	Warning      string           `json:"warning,omitempty"`
	ResultSets   []QueryResultSet `json:"resultSets,omitempty"`
}

// PlanNode represents one normalized step in a database query execution plan.
type PlanNode struct {
	ID           string         `json:"id"`
	ParentID     string         `json:"parentId,omitempty"`
	Op           string         `json:"op"`
	Relation     string         `json:"relation,omitempty"`
	Detail       string         `json:"detail,omitempty"`
	Cost         *float64       `json:"cost,omitempty"`
	Rows         *int64         `json:"rows,omitempty"`
	ActualRows   *int64         `json:"actualRows,omitempty"`
	ActualTimeMs *float64       `json:"actualTimeMs,omitempty"`
	Extra        map[string]any `json:"extra,omitempty"`
}

// QueryPlan holds raw and normalized EXPLAIN output returned by ExplainQuery.
type QueryPlan struct {
	Engine     string     `json:"engine"`
	Format     string     `json:"format"` // sqlite | json | text
	Statement  string     `json:"statement"`
	RawJSON    string     `json:"rawJson,omitempty"`
	Columns    []string   `json:"columns,omitempty"`
	RawRows    [][]any    `json:"rawRows,omitempty"`
	Nodes      []PlanNode `json:"nodes"`
	DurationMs int64      `json:"durationMs"`
	Analyzed   bool       `json:"analyzed,omitempty"`
	RolledBack bool       `json:"rolledBack,omitempty"`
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

type cancelEntry struct {
	id     uint64
	cancel context.CancelFunc
}

// Manager pools active DB handles and tracks cancellable in-flight queries and pinned transactions.
type Manager struct {
	mu            sync.Mutex
	dial          DialFunc
	nextCancelID  uint64
	cancels       map[string]cancelEntry
	txMu          sync.Mutex
	txs           map[txKey]*pinnedTx
	txIdleTimeout time.Duration
}

// NewManager creates a database query/introspection manager.
func NewManager(dial DialFunc) *Manager {
	return &Manager{
		dial:          dial,
		cancels:       make(map[string]cancelEntry),
		txs:           make(map[txKey]*pinnedTx),
		txIdleTimeout: defaultTxIdleTimeout,
	}
}

// WithDatabase returns a copy of conn with DatabaseName overridden when
// database is non-empty (after trimming) and the engine is not sqlite.
func WithDatabase(conn store.DBConnection, database string) store.DBConnection {
	dbName := strings.TrimSpace(database)
	if dbName == "" || strings.EqualFold(conn.Engine, "sqlite") {
		return conn
	}
	out := conn
	out.DatabaseName = dbName
	return out
}

type dbPoolKey struct {
	mgr      *Manager
	connID   string
	database string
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

// hasActiveTx reports whether (connID, database) currently holds a live pinned transaction on m.
// Lock order: callers may hold dbPoolMu before acquiring m.txMu (never the reverse).
func (m *Manager) hasActiveTx(connID string, database ...string) bool {
	if m == nil {
		return false
	}
	id := strings.TrimSpace(connID)
	if id == "" {
		return false
	}
	dbName := ""
	if len(database) > 0 {
		dbName = strings.TrimSpace(database[0])
	}
	m.txMu.Lock()
	defer m.txMu.Unlock()
	if dbName != "" {
		entry, ok := m.txs[makeTxKey(id, dbName)]
		return ok && entry != nil && !entry.done
	}
	for k, entry := range m.txs {
		if k.connID == id && entry != nil && !entry.done {
			return true
		}
	}
	return false
}

func reapIdleDBPools() {
	now := time.Now()
	var stale []*sql.DB
	dbPoolMu.Lock()
	dbReaperArmed = false
	for k, e := range dbPools {
		// Never reap a pool whose manager still holds an active pinned transaction (5m idle timeout).
		if k.mgr != nil && k.mgr.hasActiveTx(k.connID, k.database) {
			continue
		}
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

// ClosePools safely rolls back any active pinned transactions and closes all pooled *sql.DB handles created by this Manager.
func (m *Manager) ClosePools() {
	m.RollbackAllTxs()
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

	key := dbPoolKey{mgr: m, connID: conn.ID, database: conn.DatabaseName}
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
			if k.mgr != nil && k.mgr.hasActiveTx(k.connID, k.database) {
				continue
			}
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

// ConnectionTestResult holds diagnostic metadata from a transient database connectivity test.
type ConnectionTestResult struct {
	OK            bool   `json:"ok"`
	LatencyMs     int64  `json:"latencyMs"`
	ServerVersion string `json:"serverVersion,omitempty"`
	Engine        string `json:"engine"`
	ViaSSH        bool   `json:"viaSsh"`
	TLSActive     bool   `json:"tlsActive"`
	Message       string `json:"message,omitempty"`
}

func trimServerVersion(engine, raw string) string {
	v := strings.TrimSpace(raw)
	if v == "" {
		return ""
	}
	if engine == "postgres" {
		if idx := strings.Index(v, " on "); idx > 0 {
			v = strings.TrimSpace(v[:idx])
		}
		if idx := strings.Index(v, ","); idx > 0 {
			v = strings.TrimSpace(v[:idx])
		}
	} else if engine == "mssql" {
		if idx := strings.IndexAny(v, "\r\n"); idx > 0 {
			v = strings.TrimSpace(v[:idx])
		}
	}
	if len(v) > 80 {
		v = strings.TrimSpace(v[:80])
	}
	return v
}

func queryServerVersion(ctx context.Context, handle *sql.DB, engine string) string {
	var q string
	switch engine {
	case "mysql", "mariadb":
		q = "SELECT VERSION()"
	case "postgres":
		q = "SELECT version()"
	case "sqlite":
		q = "SELECT sqlite_version()"
	case "mssql":
		q = "SELECT @@VERSION"
	default:
		return ""
	}
	var raw string
	if err := handle.QueryRowContext(ctx, q).Scan(&raw); err != nil {
		return ""
	}
	return trimServerVersion(engine, raw)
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

// TestConnectionDetailed opens a transient (non-pooled) handle, pings with an 8s timeout,
// and reports latency, server version, SSH tunnel usage, and TLS status.
func (m *Manager) TestConnectionDetailed(ctx context.Context, conn store.DBConnection, password string) (ConnectionTestResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	engine := strings.ToLower(strings.TrimSpace(conn.Engine))
	res := ConnectionTestResult{
		Engine: engine,
		ViaSSH: strings.TrimSpace(conn.SSHHostID) != "",
	}
	if engine != "sqlite" {
		host := strings.TrimSpace(conn.Host)
		if host == "" {
			host = "127.0.0.1"
		}
		tlsCfg, tlsErr := resolveDBTLS(conn, host)
		if tlsErr != nil {
			return res, scrubErrSecret(tlsErr, password)
		}
		res.TLSActive = tlsCfg != nil
	}

	pingCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	handle, err := m.open(conn, password)
	if err != nil {
		return res, scrubErrSecret(err, password)
	}
	defer func() { _ = handle.Close() }()

	start := time.Now()
	if err := handle.PingContext(pingCtx); err != nil {
		res.LatencyMs = time.Since(start).Milliseconds()
		return res, scrubErrSecret(err, password)
	}
	res.LatencyMs = time.Since(start).Milliseconds()
	res.ServerVersion = queryServerVersion(pingCtx, handle, engine)
	res.OK = true
	res.Message = "Connected"
	return res, nil
}
