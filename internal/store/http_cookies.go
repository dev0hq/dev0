package store

import (
	"context"
	"fmt"
	"strings"
	"time"
)

const maxHTTPCookiesPerScope = 200

// HTTPCookieRecord persists metadata for an HTTP cookie scoped to a workspace/env.
// Sensitive/auth cookies (session/auth/token/jwt/csrf/sid/HttpOnly) NEVER store Value
// plaintext in SQLite — their value lives exclusively in SecretStore under SecretRef.
type HTTPCookieRecord struct {
	ID          string `json:"id"`
	Scope       string `json:"scope"`
	Domain      string `json:"domain"`
	Path        string `json:"path"`
	Name        string `json:"name"`
	Value       string `json:"value"`
	SecretRef   string `json:"secretRef,omitempty"`
	IsSensitive bool   `json:"isSensitive"`
	Secure      bool   `json:"secure,omitempty"`
	HttpOnly    bool   `json:"httpOnly,omitempty"`
	SameSite    string `json:"sameSite,omitempty"`
	ExpiresAt   string `json:"expiresAt,omitempty"`
	UpdatedAt   string `json:"updatedAt"`
}

// MigrateHTTPCookies idempotently creates the http_cookies table using its own migration namespace.
func (d *DB) MigrateHTTPCookies() error {
	if d == nil || d.sql == nil {
		return fmt.Errorf("database unavailable")
	}
	return d.httpCookiesInit.run(func() error {
		return d.ApplyModuleMigrations("http_cookies", []Migration{
			{
				Version: 1,
				DDL: `CREATE TABLE IF NOT EXISTS http_cookies (
				id TEXT PRIMARY KEY,
				scope TEXT NOT NULL DEFAULT 'default',
				domain TEXT NOT NULL,
				path TEXT NOT NULL DEFAULT '/',
				name TEXT NOT NULL,
				value TEXT NOT NULL DEFAULT '',
				secret_ref TEXT NOT NULL DEFAULT '',
				is_sensitive INTEGER NOT NULL DEFAULT 0,
				secure INTEGER NOT NULL DEFAULT 0,
				http_only INTEGER NOT NULL DEFAULT 0,
				same_site TEXT NOT NULL DEFAULT '',
				expires_at TEXT NOT NULL DEFAULT '',
				updated_at TEXT NOT NULL,
				UNIQUE(scope, domain, path, name)
			);
			CREATE INDEX IF NOT EXISTS idx_http_cookies_scope ON http_cookies(scope, domain);`,
			},
		})
	})
}

func normalizeCookieScope(scope string) string {
	s := strings.TrimSpace(scope)
	if s == "" {
		return "default"
	}
	return s
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// UpsertHTTPCookie inserts or updates a cookie record.
// When rec.IsSensitive or rec.HttpOnly is true, the value MUST be stored in secrets via an opaque SecretRef
// and is never persisted plaintext in SQLite (fails closed if secrets is nil).
func (d *DB) UpsertHTTPCookie(secrets SecretStore, rec HTTPCookieRecord) (HTTPCookieRecord, error) {
	if err := d.MigrateHTTPCookies(); err != nil {
		return HTTPCookieRecord{}, err
	}
	rec.Scope = normalizeCookieScope(rec.Scope)
	rec.Domain = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(rec.Domain), "."))
	rec.Path = strings.TrimSpace(rec.Path)
	if rec.Path == "" {
		rec.Path = "/"
	}
	rec.Name = strings.TrimSpace(rec.Name)
	if rec.Domain == "" || rec.Name == "" {
		return HTTPCookieRecord{}, fmt.Errorf("cookie domain and name are required")
	}
	if rec.HttpOnly {
		rec.IsSensitive = true
	}

	var existingID, existingRef string
	_ = d.sql.QueryRowContext(context.Background(),
		`SELECT id, secret_ref FROM http_cookies WHERE scope = ? AND domain = ? AND path = ? AND name = ?`,
		rec.Scope, rec.Domain, rec.Path, rec.Name,
	).Scan(&existingID, &existingRef)
	if rec.ID == "" {
		if existingID != "" {
			rec.ID = existingID
		} else {
			id, err := NewSecretRef("hck")
			if err != nil {
				return HTTPCookieRecord{}, err
			}
			rec.ID = id
		}
	}

	storedValue := rec.Value
	storedRef := ""
	if rec.IsSensitive {
		if secrets == nil {
			return HTTPCookieRecord{}, fmt.Errorf("OS keyring unavailable: refusing to store sensitive cookie %q in SQLite", rec.Name)
		}
		storedRef = existingRef
		if storedRef == "" {
			var err error
			storedRef, err = NewSecretRef("hcksec")
			if err != nil {
				return HTTPCookieRecord{}, err
			}
		}
		if err := secrets.Set(storedRef, rec.Value); err != nil {
			return HTTPCookieRecord{}, fmt.Errorf("store sensitive cookie %q in OS keyring: %w", rec.Name, err)
		}
		storedValue = ""
	} else if existingRef != "" && secrets != nil {
		_ = secrets.Delete(existingRef)
	}

	rec.SecretRef = storedRef
	rec.UpdatedAt = time.Now().UTC().Format(time.RFC3339)

	_, err := d.sql.ExecContext(context.Background(),
		`INSERT INTO http_cookies (id, scope, domain, path, name, value, secret_ref, is_sensitive, secure, http_only, same_site, expires_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(scope, domain, path, name) DO UPDATE SET
			value = excluded.value,
			secret_ref = excluded.secret_ref,
			is_sensitive = excluded.is_sensitive,
			secure = excluded.secure,
			http_only = excluded.http_only,
			same_site = excluded.same_site,
			expires_at = excluded.expires_at,
			updated_at = excluded.updated_at`,
		rec.ID, rec.Scope, rec.Domain, rec.Path, rec.Name, storedValue, storedRef,
		boolToInt(rec.IsSensitive), boolToInt(rec.Secure), boolToInt(rec.HttpOnly),
		rec.SameSite, rec.ExpiresAt, rec.UpdatedAt,
	)
	if err != nil {
		return HTTPCookieRecord{}, fmt.Errorf("upsert http cookie: %w", err)
	}

	// Enforce per-scope cap by evicting oldest cookies and their keyring secrets.
	d.pruneHTTPCookies(secrets, rec.Scope)

	rec.Value = storedValue
	return rec, nil
}

func (d *DB) pruneHTTPCookies(secrets SecretStore, scope string) {
	rows, err := d.sql.QueryContext(context.Background(),
		`SELECT id, secret_ref FROM http_cookies WHERE scope = ? ORDER BY updated_at DESC, rowid DESC LIMIT -1 OFFSET ?`,
		scope, maxHTTPCookiesPerScope,
	)
	if err != nil {
		return
	}
	defer func() { _ = rows.Close() }()
	var ids, refs []string
	for rows.Next() {
		var id, ref string
		if rows.Scan(&id, &ref) == nil {
			ids = append(ids, id)
			if ref != "" {
				refs = append(refs, ref)
			}
		}
	}
	if rows.Err() != nil {
		return
	}
	for _, ref := range refs {
		if secrets != nil {
			_ = secrets.Delete(ref)
		}
	}
	for _, id := range ids {
		_, _ = d.sql.ExecContext(context.Background(), `DELETE FROM http_cookies WHERE id = ?`, id)
	}
}

// ListHTTPCookies returns persisted cookie metadata for scope.
// Sensitive cookie values are always returned empty (never leaked to UI).
func (d *DB) ListHTTPCookies(scope string) ([]HTTPCookieRecord, error) {
	if err := d.MigrateHTTPCookies(); err != nil {
		return nil, err
	}
	norm := normalizeCookieScope(scope)
	rows, err := d.sql.QueryContext(context.Background(),
		`SELECT id, scope, domain, path, name, value, secret_ref, is_sensitive, secure, http_only, same_site, expires_at, updated_at
		 FROM http_cookies WHERE scope = ? ORDER BY domain ASC, path ASC, name ASC`,
		norm,
	)
	if err != nil {
		return nil, fmt.Errorf("list http cookies: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]HTTPCookieRecord, 0)
	for rows.Next() {
		var c HTTPCookieRecord
		var sens, sec, httpOnly int
		if err := rows.Scan(&c.ID, &c.Scope, &c.Domain, &c.Path, &c.Name, &c.Value, &c.SecretRef, &sens, &sec, &httpOnly, &c.SameSite, &c.ExpiresAt, &c.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan http cookie: %w", err)
		}
		c.IsSensitive = sens != 0
		c.Secure = sec != 0
		c.HttpOnly = httpOnly != 0
		if c.IsSensitive || c.HttpOnly {
			c.Value = ""
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ResolveHTTPCookies returns cookies for scope with sensitive values hydrated from secrets
// strictly for outbound HTTP request execution.
func (d *DB) ResolveHTTPCookies(secrets SecretStore, scope string) ([]HTTPCookieRecord, error) {
	list, err := d.ListHTTPCookies(scope)
	if err != nil {
		return nil, err
	}
	if secrets == nil {
		return list, nil
	}
	for i := range list {
		if (list[i].IsSensitive || list[i].HttpOnly) && list[i].SecretRef != "" {
			if val, gerr := secrets.Get(list[i].SecretRef); gerr == nil {
				list[i].Value = val
			}
		}
	}
	return list, nil
}

// DeleteHTTPCookie removes a single cookie and its OS keyring secret (if any).
func (d *DB) DeleteHTTPCookie(secrets SecretStore, id string) error {
	if err := d.MigrateHTTPCookies(); err != nil {
		return err
	}
	cleanID := strings.TrimSpace(id)
	if cleanID == "" {
		return fmt.Errorf("cookie id is required")
	}
	var ref string
	if secrets != nil && d.sql.QueryRowContext(context.Background(), `SELECT secret_ref FROM http_cookies WHERE id = ?`, cleanID).Scan(&ref) == nil && ref != "" {
		_ = secrets.Delete(ref)
	}
	_, err := d.sql.ExecContext(context.Background(), `DELETE FROM http_cookies WHERE id = ?`, cleanID)
	return err
}

// DeleteHTTPCookieByKey removes a cookie matching (scope, domain, path, name) and its keyring entry.
func (d *DB) DeleteHTTPCookieByKey(secrets SecretStore, scope, domain, path, name string) error {
	if err := d.MigrateHTTPCookies(); err != nil {
		return err
	}
	normScope := normalizeCookieScope(scope)
	normDomain := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(domain), "."))
	normPath := strings.TrimSpace(path)
	if normPath == "" {
		normPath = "/"
	}
	normName := strings.TrimSpace(name)
	var ref string
	if secrets != nil && d.sql.QueryRowContext(context.Background(),
		`SELECT secret_ref FROM http_cookies WHERE scope = ? AND domain = ? AND path = ? AND name = ?`,
		normScope, normDomain, normPath, normName,
	).Scan(&ref) == nil && ref != "" {
		_ = secrets.Delete(ref)
	}
	_, err := d.sql.ExecContext(context.Background(),
		`DELETE FROM http_cookies WHERE scope = ? AND domain = ? AND path = ? AND name = ?`,
		normScope, normDomain, normPath, normName,
	)
	return err
}

// ClearHTTPCookies removes all cookies for scope (or all scopes when scope == "*") and deletes their keyring secrets.
func (d *DB) ClearHTTPCookies(secrets SecretStore, scope string) error {
	if err := d.MigrateHTTPCookies(); err != nil {
		return err
	}
	all := strings.TrimSpace(scope) == "*"
	norm := normalizeCookieScope(scope)
	if secrets != nil {
		var query string
		var args []any
		if all {
			query = `SELECT secret_ref FROM http_cookies WHERE secret_ref != ''`
		} else {
			query = `SELECT secret_ref FROM http_cookies WHERE scope = ? AND secret_ref != ''`
			args = []any{norm}
		}
		var refs []string
		func() {
			rows, err := d.sql.QueryContext(context.Background(), query, args...)
			if err != nil {
				return
			}
			defer func() { _ = rows.Close() }()
			for rows.Next() {
				var r string
				if rows.Scan(&r) == nil && r != "" {
					refs = append(refs, r)
				}
			}
			_ = rows.Err()
		}()
		for _, r := range refs {
			_ = secrets.Delete(r)
		}
	}
	if all {
		_, err := d.sql.ExecContext(context.Background(), `DELETE FROM http_cookies`)
		return err
	}
	_, err := d.sql.ExecContext(context.Background(), `DELETE FROM http_cookies WHERE scope = ?`, norm)
	return err
}
