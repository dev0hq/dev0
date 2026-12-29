package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

type onceInit struct {
	mu   sync.Mutex
	done bool
}

func (o *onceInit) run(fn func() error) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.done {
		return nil
	}
	if err := fn(); err != nil {
		return err
	}
	o.done = true
	return nil
}

// DB wraps the pure-Go SQLite metadata database (zero CGO required).
type DB struct {
	sql        *sql.DB
	path       string
	v3BackedUp bool
	secrets    SecretStore

	sshColsInit        onceInit
	dbConnColsInit     onceInit
	redisConnsInit     onceInit
	redisFolderInit    onceInit
	backupSchedInit    onceInit
	logPresetsInit     onceInit
	logWatchesInit     onceInit
	httpCookiesInit    onceInit
	httpRealtimeInit   onceInit
	httpRunsInit       onceInit
	reqTracesInit      onceInit
	worktreeStacksInit onceInit
}

// SetSecretStore attaches an optional SecretStore used for cascading keyring cleanup
// (e.g., removing bakpass_* backup passphrase entries when a DB connection is deleted).
func (d *DB) SetSecretStore(s SecretStore) {
	if d == nil {
		return
	}
	d.secrets = s
}

// Path returns the filesystem path this SQLite store was opened from (empty for in-memory DBs).
func (d *DB) Path() string {
	if d == nil {
		return ""
	}
	return d.path
}

// sqliteFileURI builds a safe SQLite file: URI from a filesystem path without allowing query/fragment injection.
func sqliteFileURI(path string, query string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("resolve sqlite path: %w", err)
	}
	slash := filepath.ToSlash(abs)
	if !strings.HasPrefix(slash, "/") {
		slash = "/" + slash
	}
	u := url.URL{
		Scheme:   "file",
		Path:     slash,
		RawQuery: query,
	}
	return u.String(), nil
}

// Open initializes SQLite with WAL mode, foreign keys, and schema migrations.
func Open(path string) (*DB, error) {
	dsn, err := sqliteFileURI(path, "_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)&_pragma=temp_store(MEMORY)&_pragma=cache_size(-8000)&_pragma=mmap_size(67108864)")
	if err != nil {
		return nil, fmt.Errorf("open sqlite %s: %w", path, err)
	}
	conn, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite %s: %w", path, err)
	}
	conn.SetMaxOpenConns(1)
	if err := conn.PingContext(context.Background()); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("ping sqlite %s: %w", path, err)
	}
	db := &DB{sql: conn, path: path}
	if err := db.migrate(); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return db, nil
}

// Close closes the underlying database handle.
func (d *DB) Close() error {
	if d == nil || d.sql == nil {
		return nil
	}
	return d.sql.Close()
}

// Migration defines one versioned DDL step scoped to the core database or a module.
type Migration struct {
	Version int
	DDL     string
}

func (d *DB) migrate() error {
	if _, err := d.sql.ExecContext(context.Background(), `CREATE TABLE IF NOT EXISTS schema_migrations (
		version INTEGER PRIMARY KEY,
		applied_at TEXT NOT NULL
	);`); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}

	migrations := []Migration{
		{
			Version: 1,
			DDL: `
			CREATE TABLE IF NOT EXISTS kv_state (
				key TEXT PRIMARY KEY,
				value TEXT NOT NULL,
				updated_at TEXT NOT NULL
			);
			-- Reserved for manual site registration (planned for v1.1).
			CREATE TABLE IF NOT EXISTS sites (
				id TEXT PRIMARY KEY,
				domain TEXT NOT NULL UNIQUE,
				path TEXT NOT NULL,
				runtime TEXT NOT NULL DEFAULT 'auto',
				proxy_port INTEGER NOT NULL DEFAULT 0,
				tls_enabled INTEGER NOT NULL DEFAULT 0,
				created_at TEXT NOT NULL
			);
			CREATE TABLE IF NOT EXISTS ssh_hosts (
				id TEXT PRIMARY KEY,
				label TEXT NOT NULL,
				host TEXT NOT NULL,
				port INTEGER NOT NULL DEFAULT 22,
				username TEXT NOT NULL,
				auth_type TEXT NOT NULL DEFAULT 'key',
				key_path TEXT NOT NULL DEFAULT '',
				secret_ref TEXT NOT NULL DEFAULT '',
				jump_host_id TEXT NOT NULL DEFAULT '',
				env TEXT NOT NULL DEFAULT 'local',
				folder TEXT NOT NULL DEFAULT '',
				created_at TEXT NOT NULL
			);
			CREATE TABLE IF NOT EXISTS db_connections (
				id TEXT PRIMARY KEY,
				label TEXT NOT NULL,
				engine TEXT NOT NULL,
				host TEXT NOT NULL DEFAULT '127.0.0.1',
				port INTEGER NOT NULL DEFAULT 0,
				username TEXT NOT NULL DEFAULT '',
				database_name TEXT NOT NULL DEFAULT '',
				file_path TEXT NOT NULL DEFAULT '',
				secret_ref TEXT NOT NULL DEFAULT '',
				ssh_host_id TEXT NOT NULL DEFAULT '',
				env TEXT NOT NULL DEFAULT 'local',
				read_only INTEGER NOT NULL DEFAULT 0,
				created_at TEXT NOT NULL
			);
			CREATE TABLE IF NOT EXISTS snippets (
				id TEXT PRIMARY KEY,
				name TEXT NOT NULL,
				command TEXT NOT NULL,
				category TEXT NOT NULL DEFAULT 'general',
				env_guard TEXT NOT NULL DEFAULT 'none',
				created_at TEXT NOT NULL
			);
			CREATE TABLE IF NOT EXISTS git_accounts (
				id TEXT PRIMARY KEY,
				provider TEXT NOT NULL,
				label TEXT NOT NULL,
				base_url TEXT NOT NULL,
				secret_ref TEXT NOT NULL,
				enabled INTEGER NOT NULL DEFAULT 1,
				created_at TEXT NOT NULL
			);
			CREATE TABLE IF NOT EXISTS query_history (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				connection_id TEXT NOT NULL,
				statement TEXT NOT NULL,
				duration_ms INTEGER NOT NULL DEFAULT 0,
				executed_at TEXT NOT NULL
			);
			`,
		},
		{
			Version: 2,
			DDL:     `CREATE INDEX IF NOT EXISTS idx_query_history_conn ON query_history(connection_id, id DESC);`,
		},
		{
			Version: 3,
			DDL:     `ALTER TABLE db_connections ADD COLUMN tls_mode TEXT NOT NULL DEFAULT '';`,
		},
		{
			Version: 4,
			DDL: `CREATE TABLE IF NOT EXISTS module_migrations (
				module_id TEXT NOT NULL,
				version INTEGER NOT NULL,
				applied_at TEXT NOT NULL,
				PRIMARY KEY (module_id, version)
			);`,
		},
	}

	for _, m := range migrations {
		var exists int
		if err := d.sql.QueryRowContext(context.Background(), `SELECT COUNT(1) FROM schema_migrations WHERE version = ?`, m.Version).Scan(&exists); err != nil {
			return fmt.Errorf("check migration %d: %w", m.Version, err)
		}
		if exists > 0 {
			continue
		}
		upperDDL := strings.ToUpper(m.DDL)
		if !d.v3BackedUp && d.path != "" && (strings.Contains(upperDDL, "DROP TABLE") || strings.Contains(upperDDL, "DELETE FROM")) {
			if _, berr := d.BackupBeforeMigration(); berr == nil {
				d.v3BackedUp = true
			}
		}
		tx, err := d.sql.BeginTx(context.Background(), nil)
		if err != nil {
			return fmt.Errorf("begin migration %d: %w", m.Version, err)
		}
		if _, err := tx.ExecContext(context.Background(), m.DDL); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("exec migration %d: %w", m.Version, err)
		}
		if _, err := tx.ExecContext(context.Background(), `INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)`, m.Version, time.Now().UTC().Format(time.RFC3339)); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("record migration %d: %w", m.Version, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit migration %d: %w", m.Version, err)
		}
	}
	return nil
}

// SQL returns the underlying database handle so self-contained modules can own their own queries.
func (d *DB) SQL() *sql.DB {
	if d == nil {
		return nil
	}
	return d.sql
}

// ApplyModuleMigrations runs versioned DDL scoped strictly to moduleID inside module_migrations.
func (d *DB) ApplyModuleMigrations(moduleID string, migrations []Migration) error {
	id := strings.TrimSpace(strings.ToLower(moduleID))
	if id == "" {
		return fmt.Errorf("module migration id cannot be empty")
	}
	for _, m := range migrations {
		if m.Version <= 0 {
			return fmt.Errorf("module %q migration version must be > 0 (got %d)", id, m.Version)
		}
		var exists int
		if err := d.sql.QueryRowContext(context.Background(),
			`SELECT COUNT(1) FROM module_migrations WHERE module_id = ? AND version = ?`,
			id, m.Version,
		).Scan(&exists); err != nil {
			return fmt.Errorf("check %s migration %d: %w", id, m.Version, err)
		}
		if exists > 0 {
			continue
		}
		upperDDL := strings.ToUpper(m.DDL)
		if !d.v3BackedUp && d.path != "" && (strings.Contains(upperDDL, "DROP TABLE") || strings.Contains(upperDDL, "DELETE FROM")) {
			if _, berr := d.BackupBeforeMigration(); berr == nil {
				d.v3BackedUp = true
			}
		}
		tx, err := d.sql.BeginTx(context.Background(), nil)
		if err != nil {
			return fmt.Errorf("begin %s migration %d: %w", id, m.Version, err)
		}
		if _, err := tx.ExecContext(context.Background(), m.DDL); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("exec %s migration %d: %w", id, m.Version, err)
		}
		if _, err := tx.ExecContext(context.Background(),
			`INSERT INTO module_migrations (module_id, version, applied_at) VALUES (?, ?, ?)`,
			id, m.Version, time.Now().UTC().Format(time.RFC3339),
		); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("record %s migration %d: %w", id, m.Version, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit %s migration %d: %w", id, m.Version, err)
		}
	}
	return nil
}

// SetKV stores a simple persisted UI or app state entry.
func (d *DB) SetKV(key, value string) error {
	_, err := d.sql.ExecContext(context.Background(),
		`INSERT INTO kv_state (key, value, updated_at) VALUES (?, ?, ?)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		key, value, time.Now().UTC().Format(time.RFC3339),
	)
	return err
}

// GetKV reads a persisted state entry, returning ("", false, nil) if absent.
func (d *DB) GetKV(key string) (string, bool, error) {
	var val string
	err := d.sql.QueryRowContext(context.Background(), `SELECT value FROM kv_state WHERE key = ?`, key).Scan(&val)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return val, true, nil
}
