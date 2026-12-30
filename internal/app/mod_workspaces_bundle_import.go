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

func appendChangeIf(changes *[]string, field string, differs bool) {
	if differs {
		*changes = append(*changes, field)
	}
}

func computeBundleDiff(deps Deps, bundle config.TeamBundle, activeWorkspaceDir ...string) BundleDiffPreview {
	preview := BundleDiffPreview{
		Name:             bundle.Name,
		DigestSHA256:     bundle.DigestSHA256,
		WorkspaceQueries: len(bundle.WorkspaceQueries),
		Items:            []BundleDiffItem{},
	}
	record := func(section, id, label, action string, changes []string) {
		switch action {
		case "create":
			preview.Created++
		case "update":
			preview.Updated++
		case "unchanged":
			preview.Unchanged++
		}
		preview.Items = append(preview.Items, BundleDiffItem{
			Section: section,
			ID:      id,
			Label:   store.Redact(label),
			Action:  action,
			Changes: changes,
		})
	}
	if deps.DB == nil {
		return preview
	}
	for _, tpl := range bundle.DBTemplates {
		id := deterministicBundleID("bundle-db", fmt.Sprintf("%s|%s|%d|%s|%s", tpl.Engine, tpl.Host, tpl.Port, tpl.DatabaseName, tpl.Label))
		existing, ok, _ := deps.DB.GetDBConnection(id)
		action := "create"
		var changes []string
		if ok {
			appendChangeIf(&changes, "label", existing.Label != tpl.Label)
			appendChangeIf(&changes, "engine", existing.Engine != tpl.Engine)
			appendChangeIf(&changes, "host", existing.Host != tpl.Host)
			appendChangeIf(&changes, "port", existing.Port != tpl.Port)
			appendChangeIf(&changes, "database", existing.DatabaseName != tpl.DatabaseName)
			appendChangeIf(&changes, "username", existing.Username != tpl.Username)
			appendChangeIf(&changes, "folder", existing.Folder != tpl.Folder)
			appendChangeIf(&changes, "env", existing.Env != tpl.Env)
			appendChangeIf(&changes, "readOnly", existing.ReadOnly != tpl.ReadOnly)
			appendChangeIf(&changes, "tlsMode", existing.TLSMode != tpl.SSLMode)
			if len(changes) == 0 {
				action = "unchanged"
			} else {
				action = "update"
			}
		}
		record("db", id, tpl.Label, action, changes)
	}
	rFolders, _ := deps.DB.ListRedisConnectionFolders()
	for _, tpl := range bundle.RedisTemplates {
		id := deterministicBundleID("bundle-redis", fmt.Sprintf("%s|%d|%d|%s", tpl.Host, tpl.Port, tpl.DB, tpl.Label))
		existing, ok, _ := deps.DB.GetRedisConnection(id)
		tlsMode := ""
		if tpl.TLS {
			tlsMode = "require"
		}
		action := "create"
		var changes []string
		if ok {
			appendChangeIf(&changes, "label", existing.Label != tpl.Label)
			appendChangeIf(&changes, "host", existing.Host != tpl.Host)
			appendChangeIf(&changes, "port", existing.Port != tpl.Port)
			appendChangeIf(&changes, "db", existing.DatabaseIndex != tpl.DB)
			appendChangeIf(&changes, "mode", existing.Mode != tpl.Mode)
			appendChangeIf(&changes, "folder", rFolders[id] != tpl.Folder)
			appendChangeIf(&changes, "env", existing.Env != tpl.Env)
			appendChangeIf(&changes, "tlsMode", existing.TLSMode != tlsMode)
			appendChangeIf(&changes, "readOnly", existing.ReadOnly != tpl.ReadOnly)
			if len(changes) == 0 {
				action = "unchanged"
			} else {
				action = "update"
			}
		}
		record("redis", id, tpl.Label, action, changes)
	}
	for _, tpl := range bundle.SSHTemplates {
		id := deterministicBundleID("bundle-ssh", fmt.Sprintf("%s|%d|%s|%s", tpl.Host, tpl.Port, tpl.User, tpl.Label))
		existing, ok, _ := deps.DB.GetSSHHost(id)
		action := "create"
		var changes []string
		if ok {
			appendChangeIf(&changes, "label", existing.Label != tpl.Label)
			appendChangeIf(&changes, "host", existing.Host != tpl.Host)
			appendChangeIf(&changes, "port", existing.Port != tpl.Port)
			appendChangeIf(&changes, "user", existing.Username != tpl.User)
			appendChangeIf(&changes, "folder", existing.Folder != tpl.Folder)
			if len(changes) == 0 {
				action = "unchanged"
			} else {
				action = "update"
			}
		}
		record("ssh", id, tpl.Label, action, changes)
	}
	if deps.DB.SQL() != nil {
		for _, q := range bundle.SavedQueries {
			id := deterministicBundleID("bundle-q", "bundle|"+q.Name)
			var curTitle, curSQL string
			err := deps.DB.SQL().QueryRowContext(context.Background(), `SELECT title, sql_text FROM saved_queries WHERE id = ?`, id).Scan(&curTitle, &curSQL)
			action := "create"
			var changes []string
			if err == nil {
				appendChangeIf(&changes, "title", curTitle != q.Name)
				appendChangeIf(&changes, "sql", curSQL != q.Query)
				if len(changes) == 0 {
					action = "unchanged"
				} else {
					action = "update"
				}
			}
			record("query", id, q.Name, action, changes)
		}
		for _, col := range bundle.HTTPCollections {
			colID := deterministicBundleID("bundle-col", col.Name)
			var curName string
			err := deps.DB.SQL().QueryRowContext(context.Background(), `SELECT name FROM http_collections WHERE id = ?`, colID).Scan(&curName)
			action := "create"
			var changes []string
			if err == nil {
				appendChangeIf(&changes, "name", curName != col.Name)
				reqChanged := false
				for _, req := range col.Requests {
					reqID := deterministicBundleID("bundle-req", fmt.Sprintf("%s|%s|%s|%s", col.Name, req.Method, req.URL, req.Name))
					var curJSON string
					if rerr := deps.DB.SQL().QueryRowContext(context.Background(), `SELECT request_json FROM http_requests WHERE id = ?`, reqID).Scan(&curJSON); rerr != nil {
						reqChanged = true
						break
					}
					// #nosec G117 -- AuthToken field is omitted (empty zero value) in bundle comparison.
					rawReq, _ := json.Marshal(httpclient.Request{Method: req.Method, URL: req.URL, Headers: req.Headers, Body: req.Body})
					if curJSON != string(rawReq) {
						reqChanged = true
						break
					}
				}
				appendChangeIf(&changes, "requests", reqChanged)
				if len(changes) == 0 {
					action = "unchanged"
				} else {
					action = "update"
				}
			}
			record("http", colID, col.Name, action, changes)
		}
	}
	wsDir := ""
	if len(activeWorkspaceDir) > 0 {
		wsDir = strings.TrimSpace(activeWorkspaceDir[0])
	}
	if bundle.Workspace != nil {
		label := strings.TrimSpace(bundle.Workspace.Name)
		if label == "" {
			label = "workspace manifest"
		}
		action := "info"
		var changes []string
		if wsDir != "" {
			if mf, _, merr := config.LoadWorkspaceManifestV8(wsDir); merr == nil && mf != nil {
				appendChangeIf(&changes, "name", mf.Name != bundle.Workspace.Name)
				appendChangeIf(&changes, "domain", mf.Domain != bundle.Workspace.Domain)
				appendChangeIf(&changes, "runtime", mf.Runtime != bundle.Workspace.Runtime)
				bRt, _ := json.Marshal(bundle.Workspace.Runtimes)
				mRt, _ := json.Marshal(mf.Runtimes)
				appendChangeIf(&changes, "runtimes", string(bRt) != string(mRt))
				bSvc, _ := json.Marshal(bundle.Workspace.Services)
				mSvc, _ := json.Marshal(mf.Services)
				appendChangeIf(&changes, "services", string(bSvc) != string(mSvc))
				bOv, _ := json.Marshal(bundle.Workspace.Overlays)
				mOv, _ := json.Marshal(mf.Overlays)
				appendChangeIf(&changes, "overlays", string(bOv) != string(mOv))
				if len(changes) > 0 {
					action = "drift"
				}
			}
		}
		record("workspace", "bundle-workspace", label, action, changes)
	}
	for _, wq := range bundle.WorkspaceQueries {
		wqLabel := wq.FileName
		if wq.Name != "" {
			wqLabel = fmt.Sprintf("%s (%s)", wq.Name, wq.FileName)
		}
		record("workspace-query", deterministicBundleID("bundle-wq", wq.FileName), wqLabel, "info", nil)
	}
	return preview
}

func normalizeBundleConflictPolicy(raw string) (string, error) {
	switch p := strings.ToLower(strings.TrimSpace(raw)); p {
	case "", "overwrite":
		return "overwrite", nil
	case "skip", "keep_both":
		return p, nil
	default:
		return "", fmt.Errorf("unsupported bundle conflict policy %q (expected overwrite, skip, or keep_both)", raw)
	}
}

func makeIDFilterSet(ids []string) map[string]bool {
	if len(ids) == 0 {
		return nil
	}
	set := make(map[string]bool, len(ids))
	for _, id := range ids {
		if trimmed := strings.TrimSpace(id); trimmed != "" {
			set[trimmed] = true
		}
	}
	if len(set) == 0 {
		return nil
	}
	return set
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
	api.m.mu.RLock()
	activeDir := api.m.activeDir
	api.m.mu.RUnlock()
	return computeBundleDiff(deps, bundle, activeDir), nil
}

// ImportDev0Bundle enforces fail-closed SHA-256 verification and strict secret rejection
// before deterministically upserting sanitized connection templates, saved queries, and HTTP collections.
func (api *WorkspacesAPI) ImportDev0Bundle(inPath, expectedSHA256 string) (BundleImportResult, error) {
	return api.ImportDev0BundleWithOptions(inPath, expectedSHA256, BundleImportOptions{ConflictPolicy: "overwrite"})
}

// ImportDev0BundleWithOptions imports a SHA-256-verified .dev0.bundle using explicit conflict policy
// (overwrite | skip | keep_both) and optional item selection filters (onlyIds / skipIds).
func (api *WorkspacesAPI) ImportDev0BundleWithOptions(inPath, expectedSHA256 string, opts BundleImportOptions) (BundleImportResult, error) {
	policy, err := normalizeBundleConflictPolicy(opts.ConflictPolicy)
	if err != nil {
		return BundleImportResult{}, err
	}
	deps, err := api.m.state()
	if err != nil {
		return BundleImportResult{}, err
	}
	bundle, err := loadVerifiedBundle(inPath, expectedSHA256)
	if err != nil {
		return BundleImportResult{}, err
	}

	diff := computeBundleDiff(deps, bundle)
	actions := make(map[string]string, len(diff.Items))
	for _, it := range diff.Items {
		actions[it.ID] = it.Action
	}
	onlySet := makeIDFilterSet(opts.OnlyIDs)
	skipSet := makeIDFilterSet(opts.SkipIDs)
	digestTag := bundle.DigestSHA256
	if len(digestTag) > 6 {
		digestTag = digestTag[:6]
	}

	decide := func(id string) (doWrite bool, keepBoth bool, action string) {
		action = actions[id]
		if onlySet != nil && !onlySet[id] {
			return false, false, "skip"
		}
		if skipSet != nil && skipSet[id] {
			return false, false, "skip"
		}
		if action == "update" {
			switch policy {
			case "skip":
				return false, false, "skip"
			case "keep_both":
				return true, true, "create"
			}
		}
		if action == "unchanged" {
			return false, false, "unchanged"
		}
		return true, false, action
	}

	res := BundleImportResult{
		Name:         bundle.Name,
		DigestSHA256: bundle.DigestSHA256,
	}
	if deps.DB == nil {
		return res, errors.New("database unavailable")
	}

	now := time.Now().UTC().Format(time.RFC3339)
	for _, tpl := range bundle.DBTemplates {
		natKey := fmt.Sprintf("%s|%s|%d|%s|%s", tpl.Engine, tpl.Host, tpl.Port, tpl.DatabaseName, tpl.Label)
		id := deterministicBundleID("bundle-db", natKey)
		doWrite, keepBoth, act := decide(id)
		switch act {
		case "skip":
			res.Skipped++
			continue
		case "unchanged":
			res.Unchanged++
			res.ImportedDB++
			continue
		}
		if !doWrite {
			continue
		}
		targetID, targetLabel := id, tpl.Label
		if keepBoth {
			targetID = deterministicBundleID("bundle-db", natKey+"|copy|"+digestTag)
			targetLabel = tpl.Label + " (bundle)"
		}
		secretRef := ""
		if !keepBoth {
			if existing, ok, _ := deps.DB.GetDBConnection(targetID); ok {
				secretRef = existing.SecretRef // Preserve local keyring reference on upsert.
			}
		}
		conn := store.DBConnection{
			ID:           targetID,
			Label:        targetLabel,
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
			if act == "create" {
				res.Created++
			} else {
				res.Updated++
			}
		}
	}
	for _, tpl := range bundle.RedisTemplates {
		natKey := fmt.Sprintf("%s|%d|%d|%s", tpl.Host, tpl.Port, tpl.DB, tpl.Label)
		id := deterministicBundleID("bundle-redis", natKey)
		doWrite, keepBoth, act := decide(id)
		switch act {
		case "skip":
			res.Skipped++
			continue
		case "unchanged":
			res.Unchanged++
			res.ImportedRedis++
			continue
		}
		if !doWrite {
			continue
		}
		targetID, targetLabel := id, tpl.Label
		if keepBoth {
			targetID = deterministicBundleID("bundle-redis", natKey+"|copy|"+digestTag)
			targetLabel = tpl.Label + " (bundle)"
		}
		secretRef := ""
		if !keepBoth {
			if existing, ok, _ := deps.DB.GetRedisConnection(targetID); ok {
				secretRef = existing.SecretRef
			}
		}
		tlsMode := ""
		if tpl.TLS {
			tlsMode = "require"
		}
		conn := store.RedisConnection{
			ID:            targetID,
			Label:         targetLabel,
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
			_ = deps.DB.SetRedisConnectionFolder(conn.ID, tpl.Folder)
			res.ImportedRedis++
			if act == "create" {
				res.Created++
			} else {
				res.Updated++
			}
		}
	}
	for _, tpl := range bundle.SSHTemplates {
		natKey := fmt.Sprintf("%s|%d|%s|%s", tpl.Host, tpl.Port, tpl.User, tpl.Label)
		id := deterministicBundleID("bundle-ssh", natKey)
		doWrite, keepBoth, act := decide(id)
		switch act {
		case "skip":
			res.Skipped++
			continue
		case "unchanged":
			res.Unchanged++
			res.ImportedSSH++
			continue
		}
		if !doWrite {
			continue
		}
		targetID, targetLabel := id, tpl.Label
		if keepBoth {
			targetID = deterministicBundleID("bundle-ssh", natKey+"|copy|"+digestTag)
			targetLabel = tpl.Label + " (bundle)"
		}
		h := store.SSHHost{
			ID:       targetID,
			Label:    targetLabel,
			Host:     tpl.Host,
			Port:     tpl.Port,
			Username: tpl.User,
			Folder:   tpl.Folder,
			AuthType: "key",
		}
		if !keepBoth {
			if existing, ok, _ := deps.DB.GetSSHHost(targetID); ok {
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
		}
		if serr := deps.DB.SaveSSHHost(h); serr == nil {
			res.ImportedSSH++
			if act == "create" {
				res.Created++
			} else {
				res.Updated++
			}
		}
	}
	if deps.DB.SQL() != nil {
		for _, q := range bundle.SavedQueries {
			natKey := "bundle|" + q.Name
			id := deterministicBundleID("bundle-q", natKey)
			doWrite, keepBoth, act := decide(id)
			switch act {
			case "skip":
				res.Skipped++
				continue
			case "unchanged":
				res.Unchanged++
				res.ImportedQueries++
				continue
			}
			if !doWrite {
				continue
			}
			targetID, targetTitle := id, q.Name
			if keepBoth {
				targetID = deterministicBundleID("bundle-q", natKey+"|copy|"+digestTag)
				targetTitle = q.Name + " (bundle)"
			}
			if _, qerr := deps.DB.SQL().ExecContext(context.Background(),
				`INSERT INTO saved_queries (id, folder, title, conn_id, sql_text, updated_at)
				 VALUES (?, ?, ?, '', ?, ?)
				 ON CONFLICT(id) DO UPDATE SET title = excluded.title, sql_text = excluded.sql_text, updated_at = excluded.updated_at`,
				targetID, "bundle", targetTitle, q.Query, now,
			); qerr == nil {
				res.ImportedQueries++
				if act == "create" {
					res.Created++
				} else {
					res.Updated++
				}
			}
		}
		for _, col := range bundle.HTTPCollections {
			colID := deterministicBundleID("bundle-col", col.Name)
			doWrite, keepBoth, act := decide(colID)
			switch act {
			case "skip":
				res.Skipped++
				continue
			case "unchanged":
				res.Unchanged++
				res.ImportedHTTP++
				continue
			}
			if !doWrite {
				continue
			}
			targetColID, targetColName := colID, col.Name
			if keepBoth {
				targetColID = deterministicBundleID("bundle-col", col.Name+"|copy|"+digestTag)
				targetColName = col.Name + " (bundle)"
			}
			if _, cerr := deps.DB.SQL().ExecContext(context.Background(),
				`INSERT INTO http_collections (id, name, parent_id, created_at)
				 VALUES (?, ?, '', ?)
				 ON CONFLICT(id) DO UPDATE SET name = excluded.name`,
				targetColID, targetColName, now,
			); cerr != nil {
				continue
			}
			for _, req := range col.Requests {
				reqKey := fmt.Sprintf("%s|%s|%s|%s", col.Name, req.Method, req.URL, req.Name)
				if keepBoth {
					reqKey += "|copy|" + digestTag
				}
				reqID := deterministicBundleID("bundle-req", reqKey)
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
					reqID, targetColID, req.Name, string(rawReq), now,
				)
			}
			res.ImportedHTTP++
			if act == "create" {
				res.Created++
			} else {
				res.Updated++
			}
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
