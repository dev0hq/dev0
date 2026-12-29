package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// SSHHost represents a saved SSH server profile (secrets live in KeyringStore under SecretRef).
type SSHHost struct {
	ID           string `json:"id"`
	Label        string `json:"label"`
	Host         string `json:"host"`
	Port         int    `json:"port"`
	Username     string `json:"username"`
	AuthType     string `json:"authType"` // key, password, agent
	KeyPath      string `json:"keyPath"`
	SecretRef    string `json:"secretRef"`
	JumpHostID   string `json:"jumpHostId"`
	Env          string `json:"env"` // local, staging, production
	Folder       string `json:"folder"`
	ForwardAgent bool   `json:"forwardAgent,omitempty"`
	CreatedAt    string `json:"createdAt"`
}

// DBConnection represents a saved database or Redis profile.
type DBConnection struct {
	ID            string   `json:"id"`
	Label         string   `json:"label"`
	Engine        string   `json:"engine"` // mysql, postgres, sqlite, redis
	Host          string   `json:"host"`
	Port          int      `json:"port"`
	Username      string   `json:"username"`
	DatabaseName  string   `json:"databaseName"`
	FilePath      string   `json:"filePath"`
	SecretRef     string   `json:"secretRef"`
	SSHHostID     string   `json:"sshHostId"`
	Env           string   `json:"env"` // local, staging, production
	Folder        string   `json:"folder,omitempty"`
	ReadOnly      bool     `json:"readOnly"`
	TLSMode       string   `json:"tlsMode"`                 // "", disable, require, skip-verify, verify-ca, verify-full
	Mode          string   `json:"mode,omitempty"`          // "", standalone, sentinel, cluster
	MasterName    string   `json:"masterName,omitempty"`    // Redis Sentinel master name
	SentinelAddrs []string `json:"sentinelAddrs,omitempty"` // Redis Sentinel host:port seeds
	ClusterAddrs  []string `json:"clusterAddrs,omitempty"`  // Redis Cluster host:port seeds
	Protocol      int      `json:"protocol,omitempty"`      // Redis protocol version (0/2 = RESP2, 3 = RESP3)
	CreatedAt     string   `json:"createdAt"`
}

// Snippet represents a reusable SSH or deploy command.
type Snippet struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Command   string `json:"command"`
	Category  string `json:"category"`
	EnvGuard  string `json:"envGuard"` // none, confirm-prod
	CreatedAt string `json:"createdAt"`
}

// GitAccount represents a connected GitHub, GitLab (or self-hosted) PAT profile.
type GitAccount struct {
	ID        string `json:"id"`
	Provider  string `json:"provider"` // github, gitlab
	Label     string `json:"label"`
	BaseURL   string `json:"baseUrl"`
	SecretRef string `json:"secretRef"`
	Enabled   bool   `json:"enabled"`
	CreatedAt string `json:"createdAt"`
}

// QueryHistoryEntry records a past SQL execution (with secrets redacted).
type QueryHistoryEntry struct {
	ID           int64  `json:"id"`
	ConnectionID string `json:"connectionId"`
	Statement    string `json:"statement"`
	DurationMs   int64  `json:"durationMs"`
	ExecutedAt   string `json:"executedAt"`
}

func nowISO() string { return time.Now().UTC().Format(time.RFC3339) }

func (d *DB) ensureSSHHostColumns() error {
	if d == nil || d.sql == nil {
		return nil
	}
	return d.sshColsInit.run(func() error {
		rows, err := d.sql.QueryContext(context.Background(), `PRAGMA table_info(ssh_hosts)`)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		have := make(map[string]bool)
		for rows.Next() {
			var cid int
			var name, colType string
			var notNull, pk int
			var dflt any
			if err := rows.Scan(&cid, &name, &colType, &notNull, &dflt, &pk); err != nil {
				return err
			}
			have[strings.ToLower(name)] = true
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if err := rows.Close(); err != nil {
			return err
		}
		if !have["forward_agent"] {
			if _, err := d.sql.ExecContext(context.Background(), `ALTER TABLE ssh_hosts ADD COLUMN forward_agent INTEGER NOT NULL DEFAULT 0;`); err != nil && !strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
				return fmt.Errorf("add ssh_hosts.forward_agent: %w", err)
			}
		}
		return nil
	})
}

// SaveSSHHost inserts or updates an SSH host record.
func (d *DB) SaveSSHHost(h SSHHost) error {
	if h.ID == "" {
		return fmt.Errorf("ssh host id required")
	}
	if err := d.ensureSSHHostColumns(); err != nil {
		return err
	}
	if h.Port <= 0 {
		h.Port = 22
	}
	if h.Env == "" {
		h.Env = "local"
	}
	if h.CreatedAt == "" {
		h.CreatedAt = nowISO()
	}
	fa := 0
	if h.ForwardAgent {
		fa = 1
	}
	_, err := d.sql.ExecContext(context.Background(), `
		INSERT INTO ssh_hosts (id, label, host, port, username, auth_type, key_path, secret_ref, jump_host_id, env, folder, forward_agent, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			label=excluded.label, host=excluded.host, port=excluded.port, username=excluded.username,
			auth_type=excluded.auth_type, key_path=excluded.key_path, secret_ref=excluded.secret_ref,
			jump_host_id=excluded.jump_host_id, env=excluded.env, folder=excluded.folder, forward_agent=excluded.forward_agent`,
		h.ID, h.Label, h.Host, h.Port, h.Username, h.AuthType, h.KeyPath, h.SecretRef, h.JumpHostID, h.Env, h.Folder, fa, h.CreatedAt,
	)
	return err
}

// ListSSHHosts returns saved SSH hosts sorted by environment and label.
func (d *DB) ListSSHHosts() ([]SSHHost, error) {
	if err := d.ensureSSHHostColumns(); err != nil {
		return nil, err
	}
	rows, err := d.sql.QueryContext(context.Background(), `SELECT id, label, host, port, username, auth_type, key_path, secret_ref, jump_host_id, env, folder, forward_agent, created_at FROM ssh_hosts ORDER BY env, label`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]SSHHost, 0)
	for rows.Next() {
		var h SSHHost
		var fa int
		if err := rows.Scan(&h.ID, &h.Label, &h.Host, &h.Port, &h.Username, &h.AuthType, &h.KeyPath, &h.SecretRef, &h.JumpHostID, &h.Env, &h.Folder, &fa, &h.CreatedAt); err != nil {
			return nil, err
		}
		h.ForwardAgent = fa == 1
		out = append(out, h)
	}
	return out, rows.Err()
}

// GetSSHHost returns one saved SSH host by ID, or (SSHHost{}, false, nil) if absent.
func (d *DB) GetSSHHost(id string) (SSHHost, bool, error) {
	if err := d.ensureSSHHostColumns(); err != nil {
		return SSHHost{}, false, err
	}
	var h SSHHost
	var fa int
	err := d.sql.QueryRowContext(context.Background(), `SELECT id, label, host, port, username, auth_type, key_path, secret_ref, jump_host_id, env, folder, forward_agent, created_at FROM ssh_hosts WHERE id = ?`, id).
		Scan(&h.ID, &h.Label, &h.Host, &h.Port, &h.Username, &h.AuthType, &h.KeyPath, &h.SecretRef, &h.JumpHostID, &h.Env, &h.Folder, &fa, &h.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return SSHHost{}, false, nil
	}
	if err != nil {
		return SSHHost{}, false, err
	}
	h.ForwardAgent = fa == 1
	return h, true, nil
}

// DeleteSSHHost removes an SSH host record.
func (d *DB) DeleteSSHHost(id string) error {
	_, err := d.sql.ExecContext(context.Background(), `DELETE FROM ssh_hosts WHERE id = ?`, id)
	return err
}

func (d *DB) ensureDBConnRedisColumns() error {
	if d == nil || d.sql == nil {
		return nil
	}
	return d.dbConnColsInit.run(func() error {
		rows, err := d.sql.QueryContext(context.Background(), `PRAGMA table_info(db_connections)`)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		have := make(map[string]bool)
		for rows.Next() {
			var cid int
			var name, colType string
			var notNull, pk int
			var dflt any
			if err := rows.Scan(&cid, &name, &colType, &notNull, &dflt, &pk); err != nil {
				return err
			}
			have[strings.ToLower(name)] = true
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if err := rows.Close(); err != nil {
			return err
		}
		cols := []struct {
			name string
			ddl  string
		}{
			{"redis_mode", `ALTER TABLE db_connections ADD COLUMN redis_mode TEXT NOT NULL DEFAULT '';`},
			{"redis_master_name", `ALTER TABLE db_connections ADD COLUMN redis_master_name TEXT NOT NULL DEFAULT '';`},
			{"sentinel_addrs", `ALTER TABLE db_connections ADD COLUMN sentinel_addrs TEXT NOT NULL DEFAULT '[]';`},
			{"cluster_addrs", `ALTER TABLE db_connections ADD COLUMN cluster_addrs TEXT NOT NULL DEFAULT '[]';`},
			{"folder", `ALTER TABLE db_connections ADD COLUMN folder TEXT NOT NULL DEFAULT '';`},
		}
		for _, col := range cols {
			if have[col.name] {
				continue
			}
			if _, err := d.sql.ExecContext(context.Background(), col.ddl); err != nil && !strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
				return fmt.Errorf("add db_connections.%s: %w", col.name, err)
			}
		}
		return nil
	})
}

func marshalAddrList(addrs []string) string {
	clean := make([]string, 0, len(addrs))
	for _, a := range addrs {
		if t := strings.TrimSpace(a); t != "" {
			clean = append(clean, t)
		}
	}
	if len(clean) == 0 {
		return "[]"
	}
	raw, err := json.Marshal(clean)
	if err != nil {
		return "[]"
	}
	return string(raw)
}

func unmarshalAddrList(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "[]" || raw == "null" {
		return nil
	}
	var out []string
	if err := json.Unmarshal([]byte(raw), &out); err != nil || len(out) == 0 {
		return nil
	}
	return out
}

// SaveDBConnection inserts or updates a DB/Redis connection profile.
func (d *DB) SaveDBConnection(c DBConnection) error {
	if c.ID == "" {
		return fmt.Errorf("db connection id required")
	}
	if err := d.ensureDBConnRedisColumns(); err != nil {
		return err
	}
	if c.Env == "" {
		c.Env = "local"
	}
	if c.CreatedAt == "" {
		c.CreatedAt = nowISO()
	}
	ro := 0
	if c.ReadOnly {
		ro = 1
	}
	sentinels := marshalAddrList(c.SentinelAddrs)
	clusters := marshalAddrList(c.ClusterAddrs)
	_, err := d.sql.ExecContext(context.Background(), `
		INSERT INTO db_connections (id, label, engine, host, port, username, database_name, file_path, secret_ref, ssh_host_id, env, folder, read_only, tls_mode, redis_mode, redis_master_name, sentinel_addrs, cluster_addrs, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			label=excluded.label, engine=excluded.engine, host=excluded.host, port=excluded.port,
			username=excluded.username, database_name=excluded.database_name, file_path=excluded.file_path,
			secret_ref=excluded.secret_ref, ssh_host_id=excluded.ssh_host_id, env=excluded.env, folder=excluded.folder, read_only=excluded.read_only,
			tls_mode=excluded.tls_mode, redis_mode=excluded.redis_mode, redis_master_name=excluded.redis_master_name,
			sentinel_addrs=excluded.sentinel_addrs, cluster_addrs=excluded.cluster_addrs`,
		c.ID, c.Label, c.Engine, c.Host, c.Port, c.Username, c.DatabaseName, c.FilePath, c.SecretRef, c.SSHHostID, c.Env, strings.TrimSpace(c.Folder), ro, c.TLSMode, strings.TrimSpace(c.Mode), strings.TrimSpace(c.MasterName), sentinels, clusters, c.CreatedAt,
	)
	return err
}

// GetDBConnection returns one saved DB/Redis connection profile by ID.
func (d *DB) GetDBConnection(id string) (DBConnection, bool, error) {
	if err := d.ensureDBConnRedisColumns(); err != nil {
		return DBConnection{}, false, err
	}
	var c DBConnection
	var ro int
	var sentinels, clusters string
	err := d.sql.QueryRowContext(context.Background(), `SELECT id, label, engine, host, port, username, database_name, file_path, secret_ref, ssh_host_id, env, folder, read_only, tls_mode, redis_mode, redis_master_name, sentinel_addrs, cluster_addrs, created_at FROM db_connections WHERE id = ?`, id).
		Scan(&c.ID, &c.Label, &c.Engine, &c.Host, &c.Port, &c.Username, &c.DatabaseName, &c.FilePath, &c.SecretRef, &c.SSHHostID, &c.Env, &c.Folder, &ro, &c.TLSMode, &c.Mode, &c.MasterName, &sentinels, &clusters, &c.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return DBConnection{}, false, nil
	}
	if err != nil {
		return DBConnection{}, false, err
	}
	c.ReadOnly = ro == 1
	c.SentinelAddrs = unmarshalAddrList(sentinels)
	c.ClusterAddrs = unmarshalAddrList(clusters)
	return c, true, nil
}

// ListDBConnections returns all saved DB/Redis connection profiles.
func (d *DB) ListDBConnections() ([]DBConnection, error) {
	if err := d.ensureDBConnRedisColumns(); err != nil {
		return nil, err
	}
	rows, err := d.sql.QueryContext(context.Background(), `SELECT id, label, engine, host, port, username, database_name, file_path, secret_ref, ssh_host_id, env, folder, read_only, tls_mode, redis_mode, redis_master_name, sentinel_addrs, cluster_addrs, created_at FROM db_connections ORDER BY folder, env, engine, label`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]DBConnection, 0)
	for rows.Next() {
		var c DBConnection
		var ro int
		var sentinels, clusters string
		if err := rows.Scan(&c.ID, &c.Label, &c.Engine, &c.Host, &c.Port, &c.Username, &c.DatabaseName, &c.FilePath, &c.SecretRef, &c.SSHHostID, &c.Env, &c.Folder, &ro, &c.TLSMode, &c.Mode, &c.MasterName, &sentinels, &clusters, &c.CreatedAt); err != nil {
			return nil, err
		}
		c.ReadOnly = ro == 1
		c.SentinelAddrs = unmarshalAddrList(sentinels)
		c.ClusterAddrs = unmarshalAddrList(clusters)
		out = append(out, c)
	}
	return out, rows.Err()
}

// DeleteDBConnection deletes a saved DB profile, cascades query_history and db_backup_schedules,
// and cleans up bakpass_* keyring refs if a SecretStore is attached via SetSecretStore.
func (d *DB) DeleteDBConnection(id string) error {
	_, err := d.DeleteDBConnectionWithSecrets(id, d.secrets)
	return err
}

// DeleteDBConnectionWithSecrets deletes a saved DB profile, cascades query_history and
// db_backup_schedules, removes collected bakpass_* refs from secrets (when non-nil), and
// returns the deleted backup passphrase refs.
func (d *DB) DeleteDBConnectionWithSecrets(id string, secrets SecretStore) ([]string, error) {
	tx, err := d.sql.BeginTx(context.Background(), nil)
	if err != nil {
		return nil, err
	}
	var bakRefs []string
	var hasSchedules int
	_ = tx.QueryRowContext(context.Background(), `SELECT COUNT(1) FROM sqlite_master WHERE type='table' AND name='db_backup_schedules'`).Scan(&hasSchedules)
	if hasSchedules > 0 {
		rerr := func() error {
			rows, qerr := tx.QueryContext(context.Background(), `SELECT passphrase_ref FROM db_backup_schedules WHERE connection_id = ?`, id)
			if qerr != nil {
				return qerr
			}
			defer func() { _ = rows.Close() }()
			for rows.Next() {
				var ref string
				if serr := rows.Scan(&ref); serr == nil && strings.HasPrefix(ref, "bakpass_") {
					bakRefs = append(bakRefs, ref)
				}
			}
			return rows.Err()
		}()
		if rerr != nil {
			_ = tx.Rollback()
			return nil, rerr
		}
		if _, err := tx.ExecContext(context.Background(), `DELETE FROM db_backup_schedules WHERE connection_id = ?`, id); err != nil {
			_ = tx.Rollback()
			return nil, err
		}
	}
	if _, err := tx.ExecContext(context.Background(), `DELETE FROM query_history WHERE connection_id = ?`, id); err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	if _, err := tx.ExecContext(context.Background(), `DELETE FROM db_connections WHERE id = ?`, id); err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if secrets != nil {
		for _, ref := range bakRefs {
			_ = secrets.Delete(ref)
		}
	}
	return bakRefs, nil
}

// SaveSnippet inserts or updates a deploy/SSH snippet.
func (d *DB) SaveSnippet(s Snippet) error {
	if s.ID == "" {
		return fmt.Errorf("snippet id required")
	}
	if s.Category == "" {
		s.Category = "general"
	}
	if s.EnvGuard == "" {
		s.EnvGuard = "confirm-prod"
	}
	if s.CreatedAt == "" {
		s.CreatedAt = nowISO()
	}
	_, err := d.sql.ExecContext(context.Background(), `
		INSERT INTO snippets (id, name, command, category, env_guard, created_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET name=excluded.name, command=excluded.command, category=excluded.category, env_guard=excluded.env_guard`,
		s.ID, s.Name, s.Command, s.Category, s.EnvGuard, s.CreatedAt,
	)
	return err
}

// ListSnippets returns saved deploy/SSH snippets.
func (d *DB) ListSnippets() ([]Snippet, error) {
	rows, err := d.sql.QueryContext(context.Background(), `SELECT id, name, command, category, env_guard, created_at FROM snippets ORDER BY category, name`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]Snippet, 0)
	for rows.Next() {
		var s Snippet
		if err := rows.Scan(&s.ID, &s.Name, &s.Command, &s.Category, &s.EnvGuard, &s.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// DeleteSnippet removes a snippet by ID.
func (d *DB) DeleteSnippet(id string) error {
	_, err := d.sql.ExecContext(context.Background(), `DELETE FROM snippets WHERE id = ?`, id)
	return err
}

// SaveGitAccount stores a GitHub/GitLab account reference (PAT stays in KeyringStore).
func (d *DB) SaveGitAccount(g GitAccount) error {
	if g.ID == "" {
		return fmt.Errorf("git account id required")
	}
	if g.CreatedAt == "" {
		g.CreatedAt = nowISO()
	}
	en := 0
	if g.Enabled {
		en = 1
	}
	_, err := d.sql.ExecContext(context.Background(), `
		INSERT INTO git_accounts (id, provider, label, base_url, secret_ref, enabled, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET provider=excluded.provider, label=excluded.label, base_url=excluded.base_url, secret_ref=excluded.secret_ref, enabled=excluded.enabled`,
		g.ID, g.Provider, g.Label, g.BaseURL, g.SecretRef, en, g.CreatedAt,
	)
	return err
}

// GetGitAccount returns one saved Git host account reference by ID.
func (d *DB) GetGitAccount(id string) (GitAccount, bool, error) {
	var g GitAccount
	var en int
	err := d.sql.QueryRowContext(context.Background(), `SELECT id, provider, label, base_url, secret_ref, enabled, created_at FROM git_accounts WHERE id = ?`, id).
		Scan(&g.ID, &g.Provider, &g.Label, &g.BaseURL, &g.SecretRef, &en, &g.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return GitAccount{}, false, nil
	}
	if err != nil {
		return GitAccount{}, false, err
	}
	g.Enabled = en == 1
	return g, true, nil
}

// ListGitAccounts returns connected Git host account metadata without tokens.
func (d *DB) ListGitAccounts() ([]GitAccount, error) {
	rows, err := d.sql.QueryContext(context.Background(), `SELECT id, provider, label, base_url, secret_ref, enabled, created_at FROM git_accounts ORDER BY provider, label`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]GitAccount, 0)
	for rows.Next() {
		var g GitAccount
		var en int
		if err := rows.Scan(&g.ID, &g.Provider, &g.Label, &g.BaseURL, &g.SecretRef, &en, &g.CreatedAt); err != nil {
			return nil, err
		}
		g.Enabled = en == 1
		out = append(out, g)
	}
	return out, rows.Err()
}

// DeleteGitAccount removes a Git host account reference.
func (d *DB) DeleteGitAccount(id string) error {
	_, err := d.sql.ExecContext(context.Background(), `DELETE FROM git_accounts WHERE id = ?`, id)
	return err
}

const (
	maxQueryHistoryStmtBytes = 16 << 10 // 16 KiB per stored SQL statement
	maxQueryHistoryRows      = 200      // rows retained per connection
)

// RecordQueryHistory saves a truncated, redacted SQL statement execution and prunes old rows.
func (d *DB) RecordQueryHistory(connID, statement string, durationMs int64) error {
	stmt := statement
	truncated := false
	if len(stmt) > maxQueryHistoryStmtBytes {
		stmt = stmt[:maxQueryHistoryStmtBytes]
		truncated = true
	}
	stmt = Redact(stmt)
	if len(stmt) > maxQueryHistoryStmtBytes {
		stmt = stmt[:maxQueryHistoryStmtBytes]
		truncated = true
	}
	if truncated {
		stmt += "... [truncated]"
	}
	tx, err := d.sql.BeginTx(context.Background(), nil)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(context.Background(),
		`INSERT INTO query_history (connection_id, statement, duration_ms, executed_at) VALUES (?, ?, ?, ?)`,
		connID, stmt, durationMs, nowISO(),
	); err != nil {
		_ = tx.Rollback()
		return err
	}
	if _, err := tx.ExecContext(context.Background(),
		`DELETE FROM query_history WHERE connection_id = ? AND id NOT IN (
			SELECT id FROM query_history WHERE connection_id = ? ORDER BY id DESC LIMIT ?
		)`,
		connID, connID, maxQueryHistoryRows,
	); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

// ListQueryHistory returns recent SQL statements for a connection (newest first).
func (d *DB) ListQueryHistory(connID string, limit int) ([]QueryHistoryEntry, error) {
	if limit <= 0 {
		limit = 50
	} else if limit > 500 {
		limit = 500
	}
	rows, err := d.sql.QueryContext(context.Background(), `SELECT id, connection_id, statement, duration_ms, executed_at FROM query_history WHERE connection_id = ? ORDER BY id DESC LIMIT ?`, connID, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]QueryHistoryEntry, 0)
	for rows.Next() {
		var e QueryHistoryEntry
		if err := rows.Scan(&e.ID, &e.ConnectionID, &e.Statement, &e.DurationMs, &e.ExecutedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
