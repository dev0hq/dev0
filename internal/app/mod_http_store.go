package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/store"
)

func (api *HTTPAPI) ListHTTPCollections() ([]HTTPCollection, error) {
	deps, err := api.m.dbDeps()
	if err != nil {
		return nil, err
	}
	rows, err := deps.DB.SQL().QueryContext(context.Background(), `SELECT id, name, parent_id, created_at FROM http_collections ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]HTTPCollection, 0)
	for rows.Next() {
		var c HTTPCollection
		if err := rows.Scan(&c.ID, &c.Name, &c.ParentID, &c.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (api *HTTPAPI) SaveHTTPCollection(c HTTPCollection) (HTTPCollection, error) {
	deps, err := api.m.dbDeps()
	if err != nil {
		return HTTPCollection{}, err
	}
	if c.Name == "" {
		return HTTPCollection{}, fmt.Errorf("collection name required")
	}
	if c.ID == "" {
		c.ID, err = store.NewSecretRef("hcol")
		if err != nil {
			return HTTPCollection{}, err
		}
	}
	if c.CreatedAt == "" {
		c.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	_, err = deps.DB.SQL().ExecContext(context.Background(),
		`INSERT INTO http_collections (id, name, parent_id, created_at) VALUES (?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET name=excluded.name, parent_id=excluded.parent_id`,
		c.ID, c.Name, c.ParentID, c.CreatedAt,
	)
	return c, err
}

func (api *HTTPAPI) DeleteHTTPCollection(id string) error {
	deps, err := api.m.dbDeps()
	if err != nil {
		return err
	}
	if deps.Secrets != nil {
		var refs []string
		func() {
			rows, qerr := deps.DB.SQL().QueryContext(context.Background(), `SELECT secret_ref FROM http_requests WHERE collection_id = ? AND secret_ref != ''`, id)
			if qerr != nil {
				return
			}
			defer func() { _ = rows.Close() }()
			for rows.Next() {
				var ref string
				if rows.Scan(&ref) == nil && strings.TrimSpace(ref) != "" {
					refs = append(refs, ref)
				}
			}
			_ = rows.Err()
		}()
		for _, ref := range refs {
			_ = deps.Secrets.Delete(ref)
		}
	}
	tx, err := deps.DB.SQL().BeginTx(context.Background(), nil)
	if err != nil {
		return err
	}
	for _, stmt := range []string{
		`DELETE FROM http_extractors WHERE request_id IN (SELECT id FROM http_requests WHERE collection_id = ?)`,
		`DELETE FROM http_assertions WHERE request_id IN (SELECT id FROM http_requests WHERE collection_id = ?)`,
		`DELETE FROM http_requests WHERE collection_id = ?`,
		`DELETE FROM http_collections WHERE id = ?`,
	} {
		if _, err := tx.ExecContext(context.Background(), stmt, id); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

func (api *HTTPAPI) ListHTTPRequests(collectionID string) ([]HTTPSavedRequest, error) {
	deps, err := api.m.dbDeps()
	if err != nil {
		return nil, err
	}
	var rows *sql.Rows
	if collectionID == "" {
		rows, err = deps.DB.SQL().QueryContext(context.Background(), `SELECT id, collection_id, name, request_json, secret_ref, updated_at FROM http_requests ORDER BY name`)
	} else {
		rows, err = deps.DB.SQL().QueryContext(context.Background(), `SELECT id, collection_id, name, request_json, secret_ref, updated_at FROM http_requests WHERE collection_id = ? ORDER BY name`, collectionID)
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]HTTPSavedRequest, 0)
	for rows.Next() {
		var r HTTPSavedRequest
		var raw, secretRef string
		if err := rows.Scan(&r.ID, &r.CollectionID, &r.Name, &raw, &secretRef, &r.UpdatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(raw), &r.Request)
		if secretRef != "" && r.Request.SecretRef == "" {
			r.Request.SecretRef = secretRef
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (api *HTTPAPI) SaveHTTPRequest(r HTTPSavedRequest) (HTTPSavedRequest, error) {
	deps, err := api.m.dbDeps()
	if err != nil {
		return HTTPSavedRequest{}, err
	}
	if r.Name == "" {
		return HTTPSavedRequest{}, fmt.Errorf("request name required")
	}
	var existingRef string
	if r.ID == "" {
		r.ID, err = store.NewSecretRef("hreq")
		if err != nil {
			return HTTPSavedRequest{}, err
		}
	} else {
		_ = deps.DB.SQL().QueryRowContext(context.Background(), `SELECT secret_ref FROM http_requests WHERE id = ?`, r.ID).Scan(&existingRef)
	}
	r.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	scrubbed, err := persistHTTPRequestSecrets(deps, existingRef, r.Request)
	if err != nil {
		return HTTPSavedRequest{}, err
	}
	r.Request = scrubbed
	// #nosec G117 -- Request secrets were scrubbed into OS keyring by persistHTTPRequestSecrets above.
	raw, err := json.Marshal(r.Request)
	if err != nil {
		return HTTPSavedRequest{}, err
	}
	_, err = deps.DB.SQL().ExecContext(context.Background(),
		`INSERT INTO http_requests (id, collection_id, name, request_json, secret_ref, updated_at) VALUES (?, ?, ?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET collection_id=excluded.collection_id, name=excluded.name, request_json=excluded.request_json, secret_ref=excluded.secret_ref, updated_at=excluded.updated_at`,
		r.ID, r.CollectionID, r.Name, string(raw), r.Request.SecretRef, r.UpdatedAt,
	)
	return r, err
}

func (api *HTTPAPI) DeleteHTTPRequest(id string) error {
	deps, err := api.m.dbDeps()
	if err != nil {
		return err
	}
	var existingRef string
	if deps.Secrets != nil && deps.DB.SQL().QueryRowContext(context.Background(), `SELECT secret_ref FROM http_requests WHERE id = ?`, id).Scan(&existingRef) == nil && existingRef != "" {
		_ = deps.Secrets.Delete(existingRef)
	}
	tx, err := deps.DB.SQL().BeginTx(context.Background(), nil)
	if err != nil {
		return err
	}
	for _, stmt := range []string{
		`DELETE FROM http_extractors WHERE request_id = ?`,
		`DELETE FROM http_assertions WHERE request_id = ?`,
		`DELETE FROM http_requests WHERE id = ?`,
	} {
		if _, err := tx.ExecContext(context.Background(), stmt, id); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

func (api *HTTPAPI) ListHTTPHistory(limit int) ([]HTTPHistoryItem, error) {
	deps, err := api.m.dbDeps()
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := deps.DB.SQL().QueryContext(context.Background(), `SELECT id, request_json, status, duration_ms, executed_at FROM http_history ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]HTTPHistoryItem, 0)
	for rows.Next() {
		var it HTTPHistoryItem
		var raw string
		if err := rows.Scan(&it.ID, &raw, &it.Status, &it.DurationMs, &it.ExecutedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(raw), &it.Request)
		out = append(out, it)
	}
	return out, rows.Err()
}

func (api *HTTPAPI) ClearHTTPHistory() error {
	deps, err := api.m.dbDeps()
	if err != nil {
		return err
	}
	_, err = deps.DB.SQL().ExecContext(context.Background(), `DELETE FROM http_history`)
	return err
}

func (api *HTTPAPI) ListHTTPEnvironments() ([]HTTPEnvironment, error) {
	deps, err := api.m.dbDeps()
	if err != nil {
		return nil, err
	}
	rows, err := deps.DB.SQL().QueryContext(context.Background(), `SELECT id, name, variables_json, secret_ref, secret_keys_json, updated_at FROM http_environments ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]HTTPEnvironment, 0)
	for rows.Next() {
		var env HTTPEnvironment
		var raw, secretKeysJSON string
		if err := rows.Scan(&env.ID, &env.Name, &raw, &env.SecretRef, &secretKeysJSON, &env.UpdatedAt); err != nil {
			return nil, err
		}
		env.Variables = map[string]string{}
		_ = json.Unmarshal([]byte(raw), &env.Variables)
		if secretKeysJSON != "" && secretKeysJSON != "[]" {
			_ = json.Unmarshal([]byte(secretKeysJSON), &env.SecretKeys)
		}
		out = append(out, env)
	}
	return out, rows.Err()
}

func (api *HTTPAPI) SaveHTTPEnvironment(env HTTPEnvironment) (HTTPEnvironment, error) {
	deps, err := api.m.dbDeps()
	if err != nil {
		return HTTPEnvironment{}, err
	}
	if env.Name == "" {
		return HTTPEnvironment{}, fmt.Errorf("environment name required")
	}
	var existingRef string
	if env.ID == "" {
		env.ID, err = store.NewSecretRef("henv")
		if err != nil {
			return HTTPEnvironment{}, err
		}
	} else {
		_ = deps.DB.SQL().QueryRowContext(context.Background(), `SELECT secret_ref FROM http_environments WHERE id = ?`, env.ID).Scan(&existingRef)
	}
	if env.Variables == nil {
		env.Variables = map[string]string{}
	}
	env, err = persistHTTPEnvSecrets(deps, existingRef, env)
	if err != nil {
		return HTTPEnvironment{}, err
	}
	env.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	raw, err := json.Marshal(env.Variables)
	if err != nil {
		return HTTPEnvironment{}, err
	}
	secretKeysRaw := "[]"
	if len(env.SecretKeys) > 0 {
		if b, merr := json.Marshal(env.SecretKeys); merr == nil {
			secretKeysRaw = string(b)
		}
	}
	_, err = deps.DB.SQL().ExecContext(context.Background(),
		`INSERT INTO http_environments (id, name, variables_json, secret_ref, secret_keys_json, updated_at) VALUES (?, ?, ?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET name=excluded.name, variables_json=excluded.variables_json, secret_ref=excluded.secret_ref, secret_keys_json=excluded.secret_keys_json, updated_at=excluded.updated_at`,
		env.ID, env.Name, string(raw), env.SecretRef, secretKeysRaw, env.UpdatedAt,
	)
	return env, err
}

func (api *HTTPAPI) DeleteHTTPEnvironment(id string) error {
	deps, err := api.m.dbDeps()
	if err != nil {
		return err
	}
	var existingRef string
	if deps.Secrets != nil && deps.DB.SQL().QueryRowContext(context.Background(), `SELECT secret_ref FROM http_environments WHERE id = ?`, id).Scan(&existingRef) == nil && existingRef != "" {
		_ = deps.Secrets.Delete(existingRef)
	}
	_, err = deps.DB.SQL().ExecContext(context.Background(), `DELETE FROM http_environments WHERE id = ?`, id)
	if err == nil {
		api.m.mu.Lock()
		if api.m.activeEnvID == id {
			api.m.activeEnvID = ""
		}
		api.m.mu.Unlock()
	}
	return err
}
