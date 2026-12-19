package store

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// SSHHost represents a saved SSH server profile (secrets live in KeyringStore under SecretRef).
type SSHHost struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Host       string `json:"host"`
	Port       int    `json:"port"`
	Username   string `json:"username"`
	AuthType   string `json:"authType"` // key, password, agent
	KeyPath    string `json:"keyPath"`
	SecretRef  string `json:"secretRef"`
	JumpHostID string `json:"jumpHostId"`
	Env        string `json:"env"` // local, staging, production
	Folder     string `json:"folder"`
	CreatedAt  string `json:"createdAt"`
}

// DBConnection represents a saved database or Redis profile.
type DBConnection struct {
	ID           string `json:"id"`
	Label        string `json:"label"`
	Engine       string `json:"engine"` // mysql, postgres, sqlite, redis
	Host         string `json:"host"`
	Port         int    `json:"port"`
	Username     string `json:"username"`
	DatabaseName string `json:"databaseName"`
	FilePath     string `json:"filePath"`
	SecretRef    string `json:"secretRef"`
	SSHHostID    string `json:"sshHostId"`
	Env          string `json:"env"` // local, staging, production
	ReadOnly     bool   `json:"readOnly"`
	TLSMode      string `json:"tlsMode"` // "", disable, require, verify-ca, verify-full
	CreatedAt    string `json:"createdAt"`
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

// SaveSSHHost inserts or updates an SSH host record.
func (d *DB) SaveSSHHost(h SSHHost) error {
	if h.ID == "" {
		return fmt.Errorf("ssh host id required")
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
	_, err := d.sql.Exec(`
		INSERT INTO ssh_hosts (id, label, host, port, username, auth_type, key_path, secret_ref, jump_host_id, env, folder, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			label=excluded.label, host=excluded.host, port=excluded.port, username=excluded.username,
			auth_type=excluded.auth_type, key_path=excluded.key_path, secret_ref=excluded.secret_ref,
			jump_host_id=excluded.jump_host_id, env=excluded.env, folder=excluded.folder`,
		h.ID, h.Label, h.Host, h.Port, h.Username, h.AuthType, h.KeyPath, h.SecretRef, h.JumpHostID, h.Env, h.Folder, h.CreatedAt,
	)
	return err
}

// ListSSHHosts returns saved SSH hosts sorted by environment and label.
func (d *DB) ListSSHHosts() ([]SSHHost, error) {
	rows, err := d.sql.Query(`SELECT id, label, host, port, username, auth_type, key_path, secret_ref, jump_host_id, env, folder, created_at FROM ssh_hosts ORDER BY env, label`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]SSHHost, 0)
	for rows.Next() {
		var h SSHHost
		if err := rows.Scan(&h.ID, &h.Label, &h.Host, &h.Port, &h.Username, &h.AuthType, &h.KeyPath, &h.SecretRef, &h.JumpHostID, &h.Env, &h.Folder, &h.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// GetSSHHost returns one saved SSH host by ID, or (SSHHost{}, false, nil) if absent.
func (d *DB) GetSSHHost(id string) (SSHHost, bool, error) {
	var h SSHHost
	err := d.sql.QueryRow(`SELECT id, label, host, port, username, auth_type, key_path, secret_ref, jump_host_id, env, folder, created_at FROM ssh_hosts WHERE id = ?`, id).
		Scan(&h.ID, &h.Label, &h.Host, &h.Port, &h.Username, &h.AuthType, &h.KeyPath, &h.SecretRef, &h.JumpHostID, &h.Env, &h.Folder, &h.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return SSHHost{}, false, nil
	}
	if err != nil {
		return SSHHost{}, false, err
	}
	return h, true, nil
}

// DeleteSSHHost removes an SSH host record.
func (d *DB) DeleteSSHHost(id string) error {
	_, err := d.sql.Exec(`DELETE FROM ssh_hosts WHERE id = ?`, id)
	return err
}

// SaveDBConnection inserts or updates a DB/Redis connection profile.
func (d *DB) SaveDBConnection(c DBConnection) error {
	if c.ID == "" {
		return fmt.Errorf("db connection id required")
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
	_, err := d.sql.Exec(`
		INSERT INTO db_connections (id, label, engine, host, port, username, database_name, file_path, secret_ref, ssh_host_id, env, read_only, tls_mode, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			label=excluded.label, engine=excluded.engine, host=excluded.host, port=excluded.port,
			username=excluded.username, database_name=excluded.database_name, file_path=excluded.file_path,
			secret_ref=excluded.secret_ref, ssh_host_id=excluded.ssh_host_id, env=excluded.env, read_only=excluded.read_only,
			tls_mode=excluded.tls_mode`,
		c.ID, c.Label, c.Engine, c.Host, c.Port, c.Username, c.DatabaseName, c.FilePath, c.SecretRef, c.SSHHostID, c.Env, ro, c.TLSMode, c.CreatedAt,
	)
	return err
}

// GetDBConnection returns one saved DB/Redis connection profile by ID.
func (d *DB) GetDBConnection(id string) (DBConnection, bool, error) {
	var c DBConnection
	var ro int
	err := d.sql.QueryRow(`SELECT id, label, engine, host, port, username, database_name, file_path, secret_ref, ssh_host_id, env, read_only, tls_mode, created_at FROM db_connections WHERE id = ?`, id).
		Scan(&c.ID, &c.Label, &c.Engine, &c.Host, &c.Port, &c.Username, &c.DatabaseName, &c.FilePath, &c.SecretRef, &c.SSHHostID, &c.Env, &ro, &c.TLSMode, &c.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return DBConnection{}, false, nil
	}
	if err != nil {
		return DBConnection{}, false, err
	}
	c.ReadOnly = ro == 1
	return c, true, nil
}

// ListDBConnections returns all saved DB/Redis connection profiles.
func (d *DB) ListDBConnections() ([]DBConnection, error) {
	rows, err := d.sql.Query(`SELECT id, label, engine, host, port, username, database_name, file_path, secret_ref, ssh_host_id, env, read_only, tls_mode, created_at FROM db_connections ORDER BY env, engine, label`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]DBConnection, 0)
	for rows.Next() {
		var c DBConnection
		var ro int
		if err := rows.Scan(&c.ID, &c.Label, &c.Engine, &c.Host, &c.Port, &c.Username, &c.DatabaseName, &c.FilePath, &c.SecretRef, &c.SSHHostID, &c.Env, &ro, &c.TLSMode, &c.CreatedAt); err != nil {
			return nil, err
		}
		c.ReadOnly = ro == 1
		out = append(out, c)
	}
	return out, rows.Err()
}

// DeleteDBConnection deletes a saved DB/Redis profile and its query history.
func (d *DB) DeleteDBConnection(id string) error {
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM query_history WHERE connection_id = ?`, id); err != nil {
		_ = tx.Rollback()
		return err
	}
	if _, err := tx.Exec(`DELETE FROM db_connections WHERE id = ?`, id); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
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
	_, err := d.sql.Exec(`
		INSERT INTO snippets (id, name, command, category, env_guard, created_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET name=excluded.name, command=excluded.command, category=excluded.category, env_guard=excluded.env_guard`,
		s.ID, s.Name, s.Command, s.Category, s.EnvGuard, s.CreatedAt,
	)
	return err
}

// ListSnippets returns saved deploy/SSH snippets.
func (d *DB) ListSnippets() ([]Snippet, error) {
	rows, err := d.sql.Query(`SELECT id, name, command, category, env_guard, created_at FROM snippets ORDER BY category, name`)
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
	_, err := d.sql.Exec(`DELETE FROM snippets WHERE id = ?`, id)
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
	_, err := d.sql.Exec(`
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
	err := d.sql.QueryRow(`SELECT id, provider, label, base_url, secret_ref, enabled, created_at FROM git_accounts WHERE id = ?`, id).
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
	rows, err := d.sql.Query(`SELECT id, provider, label, base_url, secret_ref, enabled, created_at FROM git_accounts ORDER BY provider, label`)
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
	_, err := d.sql.Exec(`DELETE FROM git_accounts WHERE id = ?`, id)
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
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	if _, err := tx.Exec(
		`INSERT INTO query_history (connection_id, statement, duration_ms, executed_at) VALUES (?, ?, ?, ?)`,
		connID, stmt, durationMs, nowISO(),
	); err != nil {
		_ = tx.Rollback()
		return err
	}
	if _, err := tx.Exec(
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
	rows, err := d.sql.Query(`SELECT id, connection_id, statement, duration_ms, executed_at FROM query_history WHERE connection_id = ? ORDER BY id DESC LIMIT ?`, connID, limit)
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
