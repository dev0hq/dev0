package store

import (
	"context"
	"fmt"
	"strings"
)

// ensureRedisFolderColumn idempotently adds the folder column to redis_connections
// using module migration redis v4.
func (d *DB) ensureRedisFolderColumn() error {
	if d == nil || d.sql == nil {
		return nil
	}
	return d.redisFolderInit.run(func() error {
		if err := d.MigrateRedisConnections(); err != nil {
			return err
		}
		rows, err := d.sql.QueryContext(context.Background(), `PRAGMA table_info(redis_connections)`)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		hasFolder := false
		for rows.Next() {
			var (
				cid     int
				name    string
				colType string
				notNull int
				dflt    any
				pk      int
			)
			if err := rows.Scan(&cid, &name, &colType, &notNull, &dflt, &pk); err != nil {
				return err
			}
			if strings.EqualFold(name, "folder") {
				hasFolder = true
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
		_ = rows.Close()
		if hasFolder {
			return nil
		}
		return d.ApplyModuleMigrations("redis", []Migration{
			{
				Version: 4,
				DDL:     `ALTER TABLE redis_connections ADD COLUMN folder TEXT NOT NULL DEFAULT '';`,
			},
		})
	})
}

// SetRedisConnectionFolder assigns a grouping folder label to an existing Redis connection.
func (d *DB) SetRedisConnectionFolder(id, folder string) error {
	cid := strings.TrimSpace(id)
	if cid == "" {
		return fmt.Errorf("redis connection id required")
	}
	if err := d.ensureRedisFolderColumn(); err != nil {
		return err
	}
	res, err := d.sql.ExecContext(context.Background(), `UPDATE redis_connections SET folder = ? WHERE id = ?`, strings.TrimSpace(folder), cid)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err == nil && affected == 0 {
		return fmt.Errorf("redis connection %q not found", cid)
	}
	return nil
}

// ListRedisConnectionFolders returns a map of Redis connection ID to its assigned folder.
// Connections with an empty folder are included with "".
func (d *DB) ListRedisConnectionFolders() (map[string]string, error) {
	if err := d.ensureRedisFolderColumn(); err != nil {
		return nil, err
	}
	rows, err := d.sql.QueryContext(context.Background(), `SELECT id, folder FROM redis_connections ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make(map[string]string)
	for rows.Next() {
		var id, folder string
		if err := rows.Scan(&id, &folder); err != nil {
			return nil, err
		}
		out[id] = folder
	}
	return out, rows.Err()
}
