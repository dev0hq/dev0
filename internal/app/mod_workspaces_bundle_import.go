package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/fsutil"
	"github.com/dev0hq/dev0/internal/httpclient"
	"github.com/dev0hq/dev0/internal/store"
)

func loadVerifiedBundle(inPath, expectedSHA256 string) (config.TeamBundle, error) {
	cleanIn, err := validateRegularFilePath("team bundle file", inPath)
	if err != nil {
		return config.TeamBundle{}, err
	}
	data, err := fsutil.ReadFileCapped(cleanIn, 2<<20)
	if err != nil {
		return config.TeamBundle{}, fmt.Errorf("read team bundle: %w", err)
	}
	return config.VerifyAndParseTeamBundle(data, expectedSHA256)
}

func computeBundleDiff(deps Deps, bundle config.TeamBundle) BundleDiffPreview {
	preview := BundleDiffPreview{
		Name:             bundle.Name,
		DigestSHA256:     bundle.DigestSHA256,
		WorkspaceQueries: len(bundle.WorkspaceQueries),
		Items:            []BundleDiffItem{},
	}
	record := func(section, id, label, action string) {
		switch action {
		case "create":
			preview.Created++
		case "update":
			preview.Updated++
		default:
			preview.Unchanged++
		}
		preview.Items = append(preview.Items, BundleDiffItem{Section: section, ID: id, Label: store.Redact(label), Action: action})
	}
	if deps.DB == nil {
		return preview
	}
	for _, tpl := range bundle.DBTemplates {
		id := deterministicBundleID("bundle-db", fmt.Sprintf("%s|%s|%d|%s|%s", tpl.Engine, tpl.Host, tpl.Port, tpl.DatabaseName, tpl.Label))
		existing, ok, _ := deps.DB.GetDBConnection(id)
		action := "create"
		if ok {
			if existing.Label == tpl.Label && existing.Engine == tpl.Engine && existing.Host == tpl.Host && existing.Port == tpl.Port && existing.DatabaseName == tpl.DatabaseName && existing.Username == tpl.Username && existing.Env == tpl.Env && existing.ReadOnly == tpl.ReadOnly && existing.TLSMode == tpl.SSLMode {
				action = "unchanged"
			} else {
				action = "update"
			}
		}
		record("db", id, tpl.Label, action)
	}
	for _, tpl := range bundle.RedisTemplates {
		id := deterministicBundleID("bundle-redis", fmt.Sprintf("%s|%d|%d|%s", tpl.Host, tpl.Port, tpl.DB, tpl.Label))
		existing, ok, _ := deps.DB.GetRedisConnection(id)
		tlsMode := ""
		if tpl.TLS {
			tlsMode = "require"
		}
		action := "create"
		if ok {
			if existing.Label == tpl.Label && existing.Host == tpl.Host && existing.Port == tpl.Port && existing.DatabaseIndex == tpl.DB && existing.Mode == tpl.Mode && existing.Env == tpl.Env && existing.TLSMode == tlsMode && existing.ReadOnly == tpl.ReadOnly {
				action = "unchanged"
			} else {
				action = "update"
			}
		}
		record("redis", id, tpl.Label, action)
	}
	for _, tpl := range bundle.SSHTemplates {
		id := deterministicBundleID("bundle-ssh", fmt.Sprintf("%s|%d|%s|%s", tpl.Host, tpl.Port, tpl.User, tpl.Label))
		existing, ok, _ := deps.DB.GetSSHHost(id)
		action := "create"
		if ok {
			if existing.Label == tpl.Label && existing.Host == tpl.Host && existing.Port == tpl.Port && existing.Username == tpl.User && existing.Folder == tpl.Folder {
				action = "unchanged"
			} else {
				action = "update"
			}
		}
		record("ssh", id, tpl.Label, action)
	}
	if deps.DB.SQL() != nil {
		for _, q := range bundle.SavedQueries {
			id := deterministicBundleID("bundle-q", "bundle|"+q.Name)
			var curSQL string
			err := deps.DB.SQL().QueryRowContext(context.Background(), `SELECT sql_text FROM saved_queries WHERE id = ?`, id).Scan(&curSQL)
			action := "create"
			if err == nil {
				if curSQL == q.Query {
					action = "unchanged"
				} else {
					action = "update"
				}
			}
			record("query", id, q.Name, action)
		}
		for _, col := range bundle.HTTPCollections {
			colID := deterministicBundleID("bundle-col", col.Name)
			var curName string
			err := deps.DB.SQL().QueryRowContext(context.Background(), `SELECT name FROM http_collections WHERE id = ?`, colID).Scan(&curName)
			action := "create"
			if err == nil {
				action = "unchanged"
				for _, req := range col.Requests {
					reqID := deterministicBundleID("bundle-req", fmt.Sprintf("%s|%s|%s|%s", col.Name, req.Method, req.URL, req.Name))
					var curJSON string
					if rerr := deps.DB.SQL().QueryRowContext(context.Background(), `SELECT request_json FROM http_requests WHERE id = ?`, reqID).Scan(&curJSON); rerr != nil {
						action = "update"
						break
					}
					// #nosec G117 -- AuthToken field is omitted (empty zero value) in bundle comparison.
					rawReq, _ := json.Marshal(httpclient.Request{Method: req.Method, URL: req.URL, Headers: req.Headers, Body: req.Body})
					if curJSON != string(rawReq) {
						action = "update"
						break
					}
				}
			}
			record("http", colID, col.Name, action)
		}
	}
	return preview
}

// PreviewDev0Bundle performs a read-only, SHA-256-verified dry-run diff showing which records
// would be created, updated, or left unchanged by ImportDev0Bundle.
func (api *WorkspacesAPI) PreviewDev0Bundle(inPath, expectedSHA256 string) (BundleDiffPreview, error) {
	deps, err := api.m.state()
	if err != nil {
		return BundleDiffPreview{}, err
	}
	bundle, err := loadVerifiedBundle(inPath, expectedSHA256)
	if err != nil {
		return BundleDiffPreview{}, err
	}
	return computeBundleDiff(deps, bundle), nil
}

// ImportDev0Bundle enforces fail-closed SHA-256 verification and strict secret rejection
// before deterministically upserting sanitized connection templates, saved queries, and HTTP collections.
func (api *WorkspacesAPI) ImportDev0Bundle(inPath, expectedSHA256 string) (BundleImportResult, error) {
	deps, err := api.m.state()
	if err != nil {
		return BundleImportResult{}, err
	}
	bundle, err := loadVerifiedBundle(inPath, expectedSHA256)
	if err != nil {
		return BundleImportResult{}, err
	}

	diff := computeBundleDiff(deps, bundle)
	res := BundleImportResult{
		Name:         bundle.Name,
		DigestSHA256: bundle.DigestSHA256,
		Created:      diff.Created,
		Updated:      diff.Updated,
		Unchanged:    diff.Unchanged,
	}
	if deps.DB == nil {
		return res, errors.New("database unavailable")
	}

	now := time.Now().UTC().Format(time.RFC3339)
	for _, tpl := range bundle.DBTemplates {
		id := deterministicBundleID("bundle-db", fmt.Sprintf("%s|%s|%d|%s|%s", tpl.Engine, tpl.Host, tpl.Port, tpl.DatabaseName, tpl.Label))
		secretRef := ""
		if existing, ok, _ := deps.DB.GetDBConnection(id); ok {
			secretRef = existing.SecretRef // Preserve local keyring reference on upsert.
		}
		conn := store.DBConnection{
			ID:           id,
			Label:        tpl.Label,
			Engine:       tpl.Engine,
			Host:         tpl.Host,
			Port:         tpl.Port,
			DatabaseName: tpl.DatabaseName,
			Username:     tpl.Username,
			Folder:       tpl.Folder,
			Env:          tpl.Env,
			TLSMode:      tpl.SSLMode,
			ReadOnly:     tpl.ReadOnly,
			SecretRef:    secretRef,
		}
		if serr := deps.DB.SaveDBConnection(conn); serr == nil {
			res.ImportedDB++
		}
	}
	for _, tpl := range bundle.RedisTemplates {
		id := deterministicBundleID("bundle-redis", fmt.Sprintf("%s|%d|%d|%s", tpl.Host, tpl.Port, tpl.DB, tpl.Label))
		secretRef := ""
		if existing, ok, _ := deps.DB.GetRedisConnection(id); ok {
			secretRef = existing.SecretRef
		}
		tlsMode := ""
		if tpl.TLS {
			tlsMode = "require"
		}
		conn := store.RedisConnection{
			ID:            id,
			Label:         tpl.Label,
			Host:          tpl.Host,
			Port:          tpl.Port,
			DatabaseIndex: tpl.DB,
			Mode:          tpl.Mode,
			Env:           tpl.Env,
			TLSMode:       tlsMode,
			ReadOnly:      tpl.ReadOnly,
			SecretRef:     secretRef,
		}
		if serr := deps.DB.SaveRedisConnection(conn); serr == nil {
			if tpl.Folder != "" {
				_ = deps.DB.SetRedisConnectionFolder(conn.ID, tpl.Folder)
			}
			res.ImportedRedis++
		}
	}
	for _, tpl := range bundle.SSHTemplates {
		id := deterministicBundleID("bundle-ssh", fmt.Sprintf("%s|%d|%s|%s", tpl.Host, tpl.Port, tpl.User, tpl.Label))
		h := store.SSHHost{
			ID:       id,
			Label:    tpl.Label,
			Host:     tpl.Host,
			Port:     tpl.Port,
			Username: tpl.User,
			Folder:   tpl.Folder,
			AuthType: "key",
		}
		if existing, ok, _ := deps.DB.GetSSHHost(id); ok {
			if existing.AuthType != "" {
				h.AuthType = existing.AuthType
			}
			h.KeyPath = existing.KeyPath
			h.SecretRef = existing.SecretRef
			h.JumpHostID = existing.JumpHostID
			h.Env = existing.Env
			h.ForwardAgent = existing.ForwardAgent
			h.CreatedAt = existing.CreatedAt
		}
		if serr := deps.DB.SaveSSHHost(h); serr == nil {
			res.ImportedSSH++
		}
	}
	if deps.DB.SQL() != nil {
		for _, q := range bundle.SavedQueries {
			id := deterministicBundleID("bundle-q", "bundle|"+q.Name)
			if _, qerr := deps.DB.SQL().ExecContext(context.Background(),
				`INSERT INTO saved_queries (id, folder, title, conn_id, sql_text, updated_at)
				 VALUES (?, ?, ?, '', ?, ?)
				 ON CONFLICT(id) DO UPDATE SET title = excluded.title, sql_text = excluded.sql_text, updated_at = excluded.updated_at`,
				id, "bundle", q.Name, q.Query, now,
			); qerr == nil {
				res.ImportedQueries++
			}
		}
		for _, col := range bundle.HTTPCollections {
			colID := deterministicBundleID("bundle-col", col.Name)
			if _, cerr := deps.DB.SQL().ExecContext(context.Background(),
				`INSERT INTO http_collections (id, name, parent_id, created_at)
				 VALUES (?, ?, '', ?)
				 ON CONFLICT(id) DO UPDATE SET name = excluded.name`,
				colID, col.Name, now,
			); cerr != nil {
				continue
			}
			for _, req := range col.Requests {
				reqID := deterministicBundleID("bundle-req", fmt.Sprintf("%s|%s|%s|%s", col.Name, req.Method, req.URL, req.Name))
				// #nosec G117 -- AuthToken field is omitted (empty zero value) in bundle import.
				rawReq, mErr := json.Marshal(httpclient.Request{
					Method:  req.Method,
					URL:     req.URL,
					Headers: req.Headers,
					Body:    req.Body,
				})
				if mErr != nil {
					continue
				}
				_, _ = deps.DB.SQL().ExecContext(context.Background(),
					`INSERT INTO http_requests (id, collection_id, name, request_json, updated_at)
					 VALUES (?, ?, ?, ?, ?)
					 ON CONFLICT(id) DO UPDATE SET name = excluded.name, request_json = excluded.request_json, updated_at = excluded.updated_at`,
					reqID, colID, req.Name, string(rawReq), now,
				)
			}
			res.ImportedHTTP++
		}
	}
	return res, nil
}

func exportSanitizedHTTPCollections(deps Deps) []config.TeamBundleHTTPCollection {
	rows, err := deps.DB.SQL().QueryContext(context.Background(), `SELECT id, name FROM http_collections ORDER BY name LIMIT 100`)
	if err != nil {
		return nil
	}
	defer func() { _ = rows.Close() }()
	type colRow struct {
		id   string
		name string
	}
	var cols []colRow
	for rows.Next() {
		var c colRow
		if rows.Scan(&c.id, &c.name) == nil {
			cols = append(cols, c)
		}
	}
	_ = rows.Err()

	var out []config.TeamBundleHTTPCollection
	for _, c := range cols {
		rrows, rerr := deps.DB.SQL().QueryContext(context.Background(), `SELECT name, request_json FROM http_requests WHERE collection_id = ? ORDER BY name LIMIT 100`, c.id)
		if rerr != nil {
			continue
		}
		var reqs []config.TeamBundleHTTPRequest
		func() {
			defer func() { _ = rrows.Close() }()
			for rrows.Next() {
				var name, raw string
				if rrows.Scan(&name, &raw) != nil {
					continue
				}
				var r httpclient.Request
				if json.Unmarshal([]byte(raw), &r) != nil {
					continue
				}
				cleanHdrs := make(map[string]string)
				for hk, hv := range r.Headers {
					lower := strings.ToLower(strings.TrimSpace(hk))
					if lower == "authorization" || lower == "cookie" || lower == "set-cookie" ||
						strings.Contains(lower, "token") || strings.Contains(lower, "secret") || strings.Contains(lower, "api-key") || strings.Contains(lower, "apikey") {
						continue
					}
					cleanHdrs[hk] = store.Redact(hv)
				}
				reqs = append(reqs, config.TeamBundleHTTPRequest{
					Name:    store.Redact(name),
					Method:  r.Method,
					URL:     store.Redact(r.URL),
					Headers: cleanHdrs,
					Body:    store.Redact(r.Body),
				})
			}
			_ = rrows.Err()
		}()
		out = append(out, config.TeamBundleHTTPCollection{
			Name:     store.Redact(c.name),
			Requests: reqs,
		})
	}
	return out
}
