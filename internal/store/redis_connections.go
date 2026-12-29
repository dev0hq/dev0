package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// RedisConnection represents a saved Redis connection profile stored in its dedicated
// redis_connections SQLite table (decoupled from SQL db_connections in v4.0.0).
// Secrets always live in OS keyring under SecretRef.
type RedisConnection struct {
	ID            string   `json:"id"`
	Label         string   `json:"label"`
	Host          string   `json:"host"`
	Port          int      `json:"port"`
	Username      string   `json:"username"`
	DatabaseIndex int      `json:"databaseIndex"`
	SecretRef     string   `json:"secretRef"`
	SSHHostID     string   `json:"sshHostId"`
	Env           string   `json:"env"` // local, staging, production
	ReadOnly      bool     `json:"readOnly"`
	TLSMode       string   `json:"tlsMode"`                 // "", disable, require, skip-verify, verify-ca, verify-full
	Mode          string   `json:"mode,omitempty"`          // "", standalone, sentinel, cluster
	MasterName    string   `json:"masterName,omitempty"`    // Redis Sentinel master name
	SentinelAddrs []string `json:"sentinelAddrs,omitempty"` // Redis Sentinel host:port seeds
	ClusterAddrs  []string `json:"clusterAddrs,omitempty"`  // Redis Cluster host:port seeds
	Protocol      int      `json:"protocol,omitempty"`      // 0/2 = RESP2, 3 = RESP3
	CreatedAt     string   `json:"createdAt"`
}

// ToDBConnection adapts a RedisConnection into the shared redisx connection payload.
func (c RedisConnection) ToDBConnection() DBConnection {
	port := c.Port
	if port <= 0 {
		port = 6379
	}
	dbIdx := c.DatabaseIndex
	if dbIdx < 0 {
		dbIdx = 0
	}
	return DBConnection{
		ID:            c.ID,
		Label:         c.Label,
		Engine:        "redis",
		Host:          c.Host,
		Port:          port,
		Username:      c.Username,
		DatabaseName:  strconv.Itoa(dbIdx),
		SecretRef:     c.SecretRef,
		SSHHostID:     c.SSHHostID,
		Env:           c.Env,
		ReadOnly:      c.ReadOnly,
		TLSMode:       c.TLSMode,
		Mode:          c.Mode,
		MasterName:    c.MasterName,
		SentinelAddrs: append([]string(nil), c.SentinelAddrs...),
		ClusterAddrs:  append([]string(nil), c.ClusterAddrs...),
		Protocol:      c.Protocol,
		CreatedAt:     c.CreatedAt,
	}
}

// MigrateRedisConnections creates the dedicated redis_connections table (module migration
// redis v3) and losslessly migrates any legacy engine='redis' rows out of db_connections.
func (d *DB) MigrateRedisConnections() error {
	if d == nil || d.sql == nil {
		return nil
	}
	return d.redisConnsInit.run(func() error {
		if err := d.ensureDBConnRedisColumns(); err != nil {
			return err
		}
		return d.ApplyModuleMigrations("redis", []Migration{
			{
				Version: 3,
				DDL: `
			CREATE TABLE IF NOT EXISTS redis_connections (
				id TEXT PRIMARY KEY,
				label TEXT NOT NULL,
				host TEXT NOT NULL DEFAULT '127.0.0.1',
				port INTEGER NOT NULL DEFAULT 6379,
				username TEXT NOT NULL DEFAULT '',
				database_index INTEGER NOT NULL DEFAULT 0,
				secret_ref TEXT NOT NULL DEFAULT '',
				ssh_host_id TEXT NOT NULL DEFAULT '',
				env TEXT NOT NULL DEFAULT 'local',
				read_only INTEGER NOT NULL DEFAULT 0,
				tls_mode TEXT NOT NULL DEFAULT '',
				mode TEXT NOT NULL DEFAULT '',
				master_name TEXT NOT NULL DEFAULT '',
				sentinel_addrs TEXT NOT NULL DEFAULT '[]',
				cluster_addrs TEXT NOT NULL DEFAULT '[]',
				protocol INTEGER NOT NULL DEFAULT 2,
				created_at TEXT NOT NULL
			);
			INSERT OR IGNORE INTO redis_connections (
				id, label, host, port, username, database_index, secret_ref, ssh_host_id,
				env, read_only, tls_mode, mode, master_name, sentinel_addrs, cluster_addrs, protocol, created_at
			)
			SELECT
				id, label, host,
				CASE WHEN port > 0 THEN port ELSE 6379 END,
				username,
				CASE
					WHEN TRIM(database_name) = '' THEN 0
					WHEN CAST(database_name AS INTEGER) < 0 THEN 0
					ELSE CAST(database_name AS INTEGER)
				END,
				secret_ref, ssh_host_id, env, read_only, tls_mode,
				redis_mode, redis_master_name, sentinel_addrs, cluster_addrs, 2, created_at
			FROM db_connections
			WHERE LOWER(engine) = 'redis';
			DELETE FROM db_connections WHERE LOWER(engine) = 'redis';`,
			},
		})
	})
}

// SaveRedisConnection inserts or updates a dedicated Redis connection profile.
func (d *DB) SaveRedisConnection(c RedisConnection) error {
	if strings.TrimSpace(c.ID) == "" {
		return fmt.Errorf("redis connection id required")
	}
	if err := d.MigrateRedisConnections(); err != nil {
		return err
	}
	if strings.TrimSpace(c.Host) == "" {
		c.Host = "127.0.0.1"
	}
	if c.Port <= 0 {
		c.Port = 6379
	}
	if c.DatabaseIndex < 0 {
		c.DatabaseIndex = 0
	}
	if strings.TrimSpace(c.Env) == "" {
		c.Env = "local"
	}
	if c.Protocol != 3 {
		c.Protocol = 2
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
		INSERT INTO redis_connections (
			id, label, host, port, username, database_index, secret_ref, ssh_host_id,
			env, read_only, tls_mode, mode, master_name, sentinel_addrs, cluster_addrs, protocol, created_at
		)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			label=excluded.label, host=excluded.host, port=excluded.port, username=excluded.username,
			database_index=excluded.database_index, secret_ref=excluded.secret_ref, ssh_host_id=excluded.ssh_host_id,
			env=excluded.env, read_only=excluded.read_only, tls_mode=excluded.tls_mode,
			mode=excluded.mode, master_name=excluded.master_name,
			sentinel_addrs=excluded.sentinel_addrs, cluster_addrs=excluded.cluster_addrs, protocol=excluded.protocol`,
		c.ID, c.Label, c.Host, c.Port, c.Username, c.DatabaseIndex, c.SecretRef, c.SSHHostID,
		c.Env, ro, c.TLSMode, strings.TrimSpace(c.Mode), strings.TrimSpace(c.MasterName), sentinels, clusters, c.Protocol, c.CreatedAt,
	)
	return err
}

// GetRedisConnection returns one saved Redis connection profile by ID.
func (d *DB) GetRedisConnection(id string) (RedisConnection, bool, error) {
	if err := d.MigrateRedisConnections(); err != nil {
		return RedisConnection{}, false, err
	}
	var c RedisConnection
	var ro int
	var sentinels, clusters string
	err := d.sql.QueryRowContext(context.Background(), `
		SELECT id, label, host, port, username, database_index, secret_ref, ssh_host_id,
		       env, read_only, tls_mode, mode, master_name, sentinel_addrs, cluster_addrs, protocol, created_at
		FROM redis_connections WHERE id = ?`, id).
		Scan(&c.ID, &c.Label, &c.Host, &c.Port, &c.Username, &c.DatabaseIndex, &c.SecretRef, &c.SSHHostID,
			&c.Env, &ro, &c.TLSMode, &c.Mode, &c.MasterName, &sentinels, &clusters, &c.Protocol, &c.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return RedisConnection{}, false, nil
	}
	if err != nil {
		return RedisConnection{}, false, err
	}
	c.ReadOnly = ro == 1
	c.SentinelAddrs = unmarshalAddrList(sentinels)
	c.ClusterAddrs = unmarshalAddrList(clusters)
	if c.Protocol != 3 {
		c.Protocol = 2
	}
	return c, true, nil
}

// ListRedisConnections returns all saved Redis connection profiles sorted by env and label.
func (d *DB) ListRedisConnections() ([]RedisConnection, error) {
	if err := d.MigrateRedisConnections(); err != nil {
		return nil, err
	}
	rows, err := d.sql.QueryContext(context.Background(), `
		SELECT id, label, host, port, username, database_index, secret_ref, ssh_host_id,
		       env, read_only, tls_mode, mode, master_name, sentinel_addrs, cluster_addrs, protocol, created_at
		FROM redis_connections ORDER BY env, label`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]RedisConnection, 0)
	for rows.Next() {
		var c RedisConnection
		var ro int
		var sentinels, clusters string
		if err := rows.Scan(&c.ID, &c.Label, &c.Host, &c.Port, &c.Username, &c.DatabaseIndex, &c.SecretRef, &c.SSHHostID,
			&c.Env, &ro, &c.TLSMode, &c.Mode, &c.MasterName, &sentinels, &clusters, &c.Protocol, &c.CreatedAt); err != nil {
			return nil, err
		}
		c.ReadOnly = ro == 1
		c.SentinelAddrs = unmarshalAddrList(sentinels)
		c.ClusterAddrs = unmarshalAddrList(clusters)
		if c.Protocol != 3 {
			c.Protocol = 2
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// DeleteRedisConnection removes a Redis connection profile and cascades redis_console_history.
func (d *DB) DeleteRedisConnection(id string) error {
	if err := d.MigrateRedisConnections(); err != nil {
		return err
	}
	tx, err := d.sql.BeginTx(context.Background(), nil)
	if err != nil {
		return err
	}
	var hasHist int
	_ = tx.QueryRowContext(context.Background(), `SELECT COUNT(1) FROM sqlite_master WHERE type='table' AND name='redis_console_history'`).Scan(&hasHist)
	if hasHist > 0 {
		if _, err := tx.ExecContext(context.Background(), `DELETE FROM redis_console_history WHERE connection_id = ?`, id); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	if _, err := tx.ExecContext(context.Background(), `DELETE FROM redis_connections WHERE id = ?`, id); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}
