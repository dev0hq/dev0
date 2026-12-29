package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// RegisteredSite represents a manually registered project stored in the sites table.
type RegisteredSite struct {
	ID         string `json:"id"`
	Domain     string `json:"domain"`
	Path       string `json:"path"`
	Runtime    string `json:"runtime"`
	ProxyPort  int    `json:"proxyPort"`
	TLSEnabled bool   `json:"tlsEnabled"`
	CreatedAt  string `json:"createdAt"`
}

// ListRegisteredSites returns all manually registered sites sorted by domain.
func (d *DB) ListRegisteredSites() ([]RegisteredSite, error) {
	rows, err := d.sql.QueryContext(context.Background(), `SELECT id, domain, path, runtime, proxy_port, tls_enabled, created_at FROM sites ORDER BY domain`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]RegisteredSite, 0)
	for rows.Next() {
		var s RegisteredSite
		var tlsInt int
		if err := rows.Scan(&s.ID, &s.Domain, &s.Path, &s.Runtime, &s.ProxyPort, &tlsInt, &s.CreatedAt); err != nil {
			return nil, err
		}
		s.TLSEnabled = tlsInt != 0
		out = append(out, s)
	}
	return out, rows.Err()
}

// SaveRegisteredSite inserts or updates a manually registered site record.
func (d *DB) SaveRegisteredSite(s RegisteredSite) error {
	if strings.TrimSpace(s.ID) == "" {
		return fmt.Errorf("site id required")
	}
	if strings.TrimSpace(s.Domain) == "" || strings.TrimSpace(s.Path) == "" {
		return fmt.Errorf("site domain and path are required")
	}
	if strings.TrimSpace(s.Runtime) == "" {
		s.Runtime = "auto"
	}
	if s.CreatedAt == "" {
		s.CreatedAt = nowISO()
	}
	tlsInt := 0
	if s.TLSEnabled {
		tlsInt = 1
	}
	_, err := d.sql.ExecContext(context.Background(), `
		INSERT INTO sites (id, domain, path, runtime, proxy_port, tls_enabled, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			domain=excluded.domain, path=excluded.path, runtime=excluded.runtime,
			proxy_port=excluded.proxy_port, tls_enabled=excluded.tls_enabled`,
		s.ID, strings.ToLower(strings.TrimSpace(s.Domain)), strings.TrimSpace(s.Path), s.Runtime, s.ProxyPort, tlsInt, s.CreatedAt,
	)
	return err
}

// GetRegisteredSite fetches a manually registered site by ID.
func (d *DB) GetRegisteredSite(id string) (RegisteredSite, bool, error) {
	var s RegisteredSite
	var tlsInt int
	err := d.sql.QueryRowContext(context.Background(), `SELECT id, domain, path, runtime, proxy_port, tls_enabled, created_at FROM sites WHERE id = ?`, id).
		Scan(&s.ID, &s.Domain, &s.Path, &s.Runtime, &s.ProxyPort, &tlsInt, &s.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return RegisteredSite{}, false, nil
	}
	if err != nil {
		return RegisteredSite{}, false, err
	}
	s.TLSEnabled = tlsInt != 0
	return s, true, nil
}

// DeleteRegisteredSite removes a manually registered site by ID.
func (d *DB) DeleteRegisteredSite(id string) error {
	_, err := d.sql.ExecContext(context.Background(), `DELETE FROM sites WHERE id = ?`, id)
	return err
}
