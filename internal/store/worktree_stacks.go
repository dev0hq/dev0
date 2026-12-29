package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// WorktreeStack tracks an ephemeral branch worktree environment linked to a parent site.
// Zero secrets are persisted in this table; DB credentials live strictly in OS keyring under DBConnID.
type WorktreeStack struct {
	ID           string `json:"id"`
	SiteID       string `json:"siteId"`
	SiteDomain   string `json:"siteDomain"`
	RepoPath     string `json:"repoPath"`
	Branch       string `json:"branch"`
	Slug         string `json:"slug"`
	WorktreePath string `json:"worktreePath"`
	Domain       string `json:"domain"`
	TLSEnabled   bool   `json:"tlsEnabled"`
	CertFile     string `json:"certFile,omitempty"`
	KeyFile      string `json:"keyFile,omitempty"`
	DBConnID     string `json:"dbConnId,omitempty"`
	DBEngine     string `json:"dbEngine,omitempty"`
	SourceDB     string `json:"sourceDb,omitempty"`
	ClonedDB     string `json:"clonedDb,omitempty"`
	ClonedDBPath string `json:"clonedDbPath,omitempty"`
	RedisPrefix  string `json:"redisPrefix,omitempty"`
	EnvBackup    string `json:"envBackup,omitempty"`
	Status       string `json:"status"` // active, error
	CreatedAt    string `json:"createdAt"`
	UpdatedAt    string `json:"updatedAt"`
}

const worktreeStacksMigrationDDL = `
CREATE TABLE IF NOT EXISTS worktree_stacks (
	id TEXT PRIMARY KEY,
	site_id TEXT NOT NULL,
	site_domain TEXT NOT NULL,
	repo_path TEXT NOT NULL,
	branch TEXT NOT NULL,
	slug TEXT NOT NULL,
	worktree_path TEXT NOT NULL,
	domain TEXT NOT NULL UNIQUE,
	tls_enabled INTEGER NOT NULL DEFAULT 0,
	cert_file TEXT NOT NULL DEFAULT '',
	key_file TEXT NOT NULL DEFAULT '',
	db_conn_id TEXT NOT NULL DEFAULT '',
	db_engine TEXT NOT NULL DEFAULT '',
	source_db TEXT NOT NULL DEFAULT '',
	cloned_db TEXT NOT NULL DEFAULT '',
	cloned_db_path TEXT NOT NULL DEFAULT '',
	redis_prefix TEXT NOT NULL DEFAULT '',
	env_backup TEXT NOT NULL DEFAULT '',
	status TEXT NOT NULL DEFAULT 'active',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	UNIQUE(site_domain, slug)
);
CREATE INDEX IF NOT EXISTS idx_worktree_stacks_site ON worktree_stacks(site_domain, created_at DESC);
`

// MigrateWorktreeStacks idempotently creates the worktree_stacks table using module migrations.
func (d *DB) MigrateWorktreeStacks() error {
	if d == nil || d.sql == nil {
		return nil
	}
	return d.worktreeStacksInit.run(func() error {
		return d.ApplyModuleMigrations("worktree_stacks", []Migration{
			{
				Version: 1,
				DDL:     worktreeStacksMigrationDDL,
			},
		})
	})
}

func scanWorktreeStack(scanner interface{ Scan(...any) error }) (WorktreeStack, error) {
	var s WorktreeStack
	var tlsInt int
	err := scanner.Scan(
		&s.ID, &s.SiteID, &s.SiteDomain, &s.RepoPath, &s.Branch, &s.Slug,
		&s.WorktreePath, &s.Domain, &tlsInt, &s.CertFile, &s.KeyFile,
		&s.DBConnID, &s.DBEngine, &s.SourceDB, &s.ClonedDB, &s.ClonedDBPath,
		&s.RedisPrefix, &s.EnvBackup, &s.Status, &s.CreatedAt, &s.UpdatedAt,
	)
	if err != nil {
		return WorktreeStack{}, err
	}
	s.TLSEnabled = tlsInt != 0
	return s, nil
}

const worktreeStackColumns = `id, site_id, site_domain, repo_path, branch, slug, worktree_path, domain, tls_enabled, cert_file, key_file, db_conn_id, db_engine, source_db, cloned_db, cloned_db_path, redis_prefix, env_backup, status, created_at, updated_at`

// SaveWorktreeStack inserts or updates a worktree stack metadata record.
func (d *DB) SaveWorktreeStack(s WorktreeStack) error {
	if d == nil || d.sql == nil {
		return fmt.Errorf("database unavailable")
	}
	if err := d.MigrateWorktreeStacks(); err != nil {
		return err
	}
	s.ID = strings.TrimSpace(s.ID)
	s.SiteDomain = strings.ToLower(strings.TrimSpace(s.SiteDomain))
	s.Domain = strings.ToLower(strings.TrimSpace(s.Domain))
	s.Slug = strings.ToLower(strings.TrimSpace(s.Slug))
	if s.ID == "" || s.SiteDomain == "" || s.Domain == "" || s.Slug == "" || strings.TrimSpace(s.WorktreePath) == "" {
		return fmt.Errorf("worktree stack requires id, siteDomain, domain, slug, and worktreePath")
	}
	now := nowISO()
	if s.CreatedAt == "" {
		s.CreatedAt = now
	}
	s.UpdatedAt = now
	if strings.TrimSpace(s.Status) == "" {
		s.Status = "active"
	}
	tlsInt := 0
	if s.TLSEnabled {
		tlsInt = 1
	}
	_, err := d.sql.ExecContext(context.Background(), `
		INSERT INTO worktree_stacks (`+worktreeStackColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			site_id=excluded.site_id,
			site_domain=excluded.site_domain,
			repo_path=excluded.repo_path,
			branch=excluded.branch,
			slug=excluded.slug,
			worktree_path=excluded.worktree_path,
			domain=excluded.domain,
			tls_enabled=excluded.tls_enabled,
			cert_file=excluded.cert_file,
			key_file=excluded.key_file,
			db_conn_id=excluded.db_conn_id,
			db_engine=excluded.db_engine,
			source_db=excluded.source_db,
			cloned_db=excluded.cloned_db,
			cloned_db_path=excluded.cloned_db_path,
			redis_prefix=excluded.redis_prefix,
			env_backup=excluded.env_backup,
			status=excluded.status,
			updated_at=excluded.updated_at`,
		s.ID, s.SiteID, s.SiteDomain, s.RepoPath, s.Branch, s.Slug,
		s.WorktreePath, s.Domain, tlsInt, s.CertFile, s.KeyFile,
		s.DBConnID, s.DBEngine, s.SourceDB, s.ClonedDB, s.ClonedDBPath,
		s.RedisPrefix, s.EnvBackup, s.Status, s.CreatedAt, s.UpdatedAt,
	)
	return err
}

// GetWorktreeStack retrieves a worktree stack by ID.
func (d *DB) GetWorktreeStack(id string) (WorktreeStack, bool, error) {
	if d == nil || d.sql == nil {
		return WorktreeStack{}, false, fmt.Errorf("database unavailable")
	}
	if err := d.MigrateWorktreeStacks(); err != nil {
		return WorktreeStack{}, false, err
	}
	row := d.sql.QueryRowContext(context.Background(), `SELECT `+worktreeStackColumns+` FROM worktree_stacks WHERE id = ?`, strings.TrimSpace(id))
	s, err := scanWorktreeStack(row)
	if errors.Is(err, sql.ErrNoRows) {
		return WorktreeStack{}, false, nil
	}
	if err != nil {
		return WorktreeStack{}, false, err
	}
	return s, true, nil
}

// GetWorktreeStackBySiteAndBranch retrieves a stack matching a site (ID or domain) and branch (or slug).
func (d *DB) GetWorktreeStackBySiteAndBranch(siteRef, branchOrSlug string) (WorktreeStack, bool, error) {
	if d == nil || d.sql == nil {
		return WorktreeStack{}, false, fmt.Errorf("database unavailable")
	}
	if err := d.MigrateWorktreeStacks(); err != nil {
		return WorktreeStack{}, false, err
	}
	sr := strings.ToLower(strings.TrimSpace(siteRef))
	br := strings.TrimSpace(branchOrSlug)
	row := d.sql.QueryRowContext(context.Background(), `
		SELECT `+worktreeStackColumns+` FROM worktree_stacks
		WHERE (LOWER(site_id) = ? OR LOWER(site_domain) = ?)
		  AND (branch = ? OR LOWER(slug) = LOWER(?))
		LIMIT 1`, sr, sr, br, br)
	s, err := scanWorktreeStack(row)
	if errors.Is(err, sql.ErrNoRows) {
		return WorktreeStack{}, false, nil
	}
	if err != nil {
		return WorktreeStack{}, false, err
	}
	return s, true, nil
}

// ListWorktreeStacks returns persisted worktree stacks, optionally filtered by site ID or domain.
func (d *DB) ListWorktreeStacks(siteFilter string) ([]WorktreeStack, error) {
	if d == nil || d.sql == nil {
		return nil, fmt.Errorf("database unavailable")
	}
	if err := d.MigrateWorktreeStacks(); err != nil {
		return nil, err
	}
	filter := strings.ToLower(strings.TrimSpace(siteFilter))
	var (
		rows *sql.Rows
		err  error
	)
	if filter == "" {
		rows, err = d.sql.QueryContext(context.Background(), `SELECT `+worktreeStackColumns+` FROM worktree_stacks ORDER BY created_at DESC, domain ASC`)
	} else {
		rows, err = d.sql.QueryContext(context.Background(), `
			SELECT `+worktreeStackColumns+` FROM worktree_stacks
			WHERE LOWER(site_id) = ? OR LOWER(site_domain) = ? OR LOWER(domain) = ?
			ORDER BY created_at DESC, domain ASC`, filter, filter, filter)
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := make([]WorktreeStack, 0)
	for rows.Next() {
		s, err := scanWorktreeStack(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// DeleteWorktreeStack removes a worktree stack record by ID.
func (d *DB) DeleteWorktreeStack(id string) error {
	if d == nil || d.sql == nil {
		return fmt.Errorf("database unavailable")
	}
	if err := d.MigrateWorktreeStacks(); err != nil {
		return err
	}
	_, err := d.sql.ExecContext(context.Background(), `DELETE FROM worktree_stacks WHERE id = ?`, strings.TrimSpace(id))
	return err
}
