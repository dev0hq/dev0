package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/fsutil"
	"github.com/dev0hq/dev0/internal/httpclient"
	"github.com/dev0hq/dev0/internal/store"
)

const activeOverlayKVKey = "active_workspace_overlay"

// WorkspaceOverlayInfo summarizes a declarative overlay from .dev0.json v6.
type WorkspaceOverlayInfo struct {
	Name       string   `json:"name"`
	Env        string   `json:"env,omitempty"`
	DBConnID   string   `json:"dbConnId,omitempty"`
	HTTPEnv    string   `json:"httpEnv,omitempty"`
	SSHTunnels []string `json:"sshTunnels,omitempty"`
	SafeMode   bool     `json:"safeMode"`
	IsProd     bool     `json:"isProd"`
	Active     bool     `json:"active"`
}

// WorkspaceOverlayResult reports the outcome of applying a workspace overlay.
type WorkspaceOverlayResult struct {
	Name       string   `json:"name"`
	Env        string   `json:"env,omitempty"`
	DBConnID   string   `json:"dbConnId,omitempty"`
	HTTPEnv    string   `json:"httpEnv,omitempty"`
	SSHTunnels []string `json:"sshTunnels,omitempty"`
	SafeMode   bool     `json:"safeMode"`
	IsProd     bool     `json:"isProd"`
	Applied    bool     `json:"applied"`
}

// BundleExportResult describes a written sanitized .dev0.bundle artifact.
type BundleExportResult struct {
	Path             string `json:"path"`
	DigestSHA256     string `json:"digestSha256"`
	Bytes            int    `json:"bytes"`
	DBTemplates      int    `json:"dbTemplates"`
	RedisTemplates   int    `json:"redisTemplates"`
	SSHTemplates     int    `json:"sshTemplates"`
	SavedQueries     int    `json:"savedQueries"`
	WorkspaceQueries int    `json:"workspaceQueries"`
	HTTPCollections  int    `json:"httpCollections"`
}

// BundleImportResult describes the outcome of a verified .dev0.bundle import.
type BundleImportResult struct {
	Name            string `json:"name"`
	DigestSHA256    string `json:"digestSha256"`
	ImportedDB      int    `json:"importedDb"`
	ImportedRedis   int    `json:"importedRedis"`
	ImportedSSH     int    `json:"importedSsh"`
	ImportedQueries int    `json:"importedQueries"`
	ImportedHTTP    int    `json:"importedHttp"`
	Created         int    `json:"created"`
	Updated         int    `json:"updated"`
	Unchanged       int    `json:"unchanged"`
}

// BundleDiffItem describes one planned bundle upsert entry during dry-run preview.
type BundleDiffItem struct {
	Section string `json:"section"` // db | redis | ssh | query | http
	ID      string `json:"id"`
	Label   string `json:"label"`
	Action  string `json:"action"` // create | update | unchanged
}

// BundleDiffPreview summarizes the read-only dry-run diff for importing a verified .dev0.bundle.
type BundleDiffPreview struct {
	Name             string           `json:"name"`
	DigestSHA256     string           `json:"digestSha256"`
	Created          int              `json:"created"`
	Updated          int              `json:"updated"`
	Unchanged        int              `json:"unchanged"`
	WorkspaceQueries int              `json:"workspaceQueries"`
	Items            []BundleDiffItem `json:"items"`
}

func deterministicBundleID(prefix, naturalKey string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(naturalKey))))
	return prefix + "-" + hex.EncodeToString(sum[:6])
}

func (api *WorkspacesAPI) resolveOverlayDir(projectDir string) (string, error) {
	dir := strings.TrimSpace(projectDir)
	if dir == "" {
		active, err := api.ActiveWorkspace()
		if err != nil {
			return "", err
		}
		dir = active
	}
	if strings.TrimSpace(dir) == "" {
		return "", errors.New("no active workspace selected")
	}
	return validateExistingLocalDir(dir)
}

// ListWorkspaceOverlays returns overlays declared in the active (or specified) .dev0.json v7 manifest.
func (api *WorkspacesAPI) ListWorkspaceOverlays(projectDir string) ([]WorkspaceOverlayInfo, error) {
	deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	dir, err := api.resolveOverlayDir(projectDir)
	if err != nil {
		return []WorkspaceOverlayInfo{}, nil
	}
	mf, _, err := config.LoadWorkspaceManifestV7(dir)
	if err != nil {
		return nil, err
	}
	if mf == nil || len(mf.Overlays) == 0 {
		return []WorkspaceOverlayInfo{}, nil
	}
	activeName := ""
	if deps.Config != nil {
		activeName = strings.TrimSpace(deps.Config().ActiveOverlay)
	}
	out := make([]WorkspaceOverlayInfo, 0, len(mf.Overlays))
	for name, ov := range mf.Overlays {
		isProd := config.IsProdOverlay(name, ov)
		out = append(out, WorkspaceOverlayInfo{
			Name:       name,
			Env:        ov.Env,
			DBConnID:   ov.DBConnID,
			HTTPEnv:    ov.HTTPEnv,
			SSHTunnels: ov.SSHTunnels,
			SafeMode:   ov.SafeMode || isProd,
			IsProd:     isProd,
			Active:     activeName != "" && strings.EqualFold(activeName, name),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// ApplyWorkspaceOverlay activates a declared overlay from .dev0.json v7.
// Production overlays require confirmProd=true and always enforce Safe Mode ON.
func (api *WorkspacesAPI) ApplyWorkspaceOverlay(projectDir, name string, confirmProd bool) (WorkspaceOverlayResult, error) {
	deps, err := api.m.state()
	if err != nil {
		return WorkspaceOverlayResult{}, err
	}
	ovName := strings.TrimSpace(name)
	if ovName == "" {
		if deps.Config != nil && deps.SaveConfig != nil {
			next := deps.Config().Clone()
			next.ActiveOverlay = ""
			if _, serr := deps.SaveConfig(next); serr != nil {
				return WorkspaceOverlayResult{}, serr
			}
		}
		if deps.DB != nil && deps.DB.SQL() != nil {
			_ = deps.DB.SetKV(activeOverlayKVKey, "")
		}
		return WorkspaceOverlayResult{Applied: true}, nil
	}

	dir, err := api.resolveOverlayDir(projectDir)
	if err != nil {
		return WorkspaceOverlayResult{}, err
	}
	mf, _, err := config.LoadWorkspaceManifestV7(dir)
	if err != nil {
		return WorkspaceOverlayResult{}, err
	}
	if mf == nil {
		return WorkspaceOverlayResult{}, errors.New("no .dev0.json manifest found")
	}
	ov, ok := mf.Overlays[ovName]
	if !ok {
		return WorkspaceOverlayResult{}, fmt.Errorf("overlay %q not found in workspace manifest", ovName)
	}
	if err := ov.Validate(); err != nil {
		return WorkspaceOverlayResult{}, err
	}

	isProd := config.IsProdOverlay(ovName, ov)
	if isProd && !confirmProd {
		return WorkspaceOverlayResult{}, fmt.Errorf("blocked: production overlay %q requires explicit confirmation", ovName)
	}
	effectiveSafeMode := ov.SafeMode || isProd

	if deps.Config != nil && deps.SaveConfig != nil {
		next := deps.Config().Clone()
		next.ActiveOverlay = ovName
		if effectiveSafeMode {
			next.SafeModeDefault = true
		}
		if _, serr := deps.SaveConfig(next); serr != nil {
			return WorkspaceOverlayResult{}, serr
		}
	}
	if deps.DB != nil && deps.DB.SQL() != nil {
		_ = deps.DB.SetKV(activeOverlayKVKey, ovName)
	}

	// Switch active HTTP environment if HTTP module is enabled and matches overlay.HTTPEnv.
	if envRef := strings.TrimSpace(ov.HTTPEnv); envRef != "" && deps.Host != nil {
		if hmAny, ok := deps.Host.Get("http"); ok {
			if hm, ok := hmAny.(*HTTPModule); ok {
				if envID, eerr := hm.resolveEnvironmentID(deps, envRef); eerr == nil && envID != "" {
					_ = hm.api.SetActiveHTTPEnvironment(envID)
				}
			}
		}
	}

	// Persist active overlay DB connection reference & emit tunnel activation intent.
	if deps.DB != nil && deps.DB.SQL() != nil {
		_ = deps.DB.SetKV("active_overlay_db_conn_id", strings.TrimSpace(ov.DBConnID))
	}
	if len(ov.SSHTunnels) > 0 && deps.EventsEmit != nil {
		deps.EventsEmit("workspace:overlay-tunnels", map[string]any{
			"overlay": ovName,
			"tunnels": ov.SSHTunnels,
		})
	}

	res := WorkspaceOverlayResult{
		Name:       ovName,
		Env:        ov.Env,
		DBConnID:   ov.DBConnID,
		HTTPEnv:    ov.HTTPEnv,
		SSHTunnels: ov.SSHTunnels,
		SafeMode:   effectiveSafeMode,
		IsProd:     isProd,
		Applied:    true,
	}
	if deps.EventsEmit != nil {
		deps.EventsEmit("workspace:overlay-changed", res)
	}
	return res, nil
}

// ExportDev0Bundle exports a sanitized, secret-free .dev0.bundle JSON file atomically
// (including .dev0/queries/*.sql metadata directly from disk) and returns its SHA-256 digest.
func (api *WorkspacesAPI) ExportDev0Bundle(projectDir, outPath string) (BundleExportResult, error) {
	deps, err := api.m.state()
	if err != nil {
		return BundleExportResult{}, err
	}
	cleanOut, err := validateExportOutputPath(outPath)
	if err != nil {
		return BundleExportResult{}, err
	}
	bundle := config.TeamBundle{
		SchemaVersion: config.TeamBundleSchemaVersion,
		CreatedAt:     time.Now().UTC().Format(time.RFC3339),
	}

	if dir := strings.TrimSpace(projectDir); dir != "" {
		if validDir, derr := validateExistingLocalDir(dir); derr == nil {
			queriesDir := ""
			if mf, _, merr := config.LoadWorkspaceManifestV7(validDir); merr == nil && mf != nil {
				queriesDir = mf.QueriesDir
				bundle.Name = mf.Name
				bundle.Workspace = &config.TeamBundleWorkspace{
					Name:     mf.Name,
					Domain:   mf.Domain,
					Runtime:  mf.Runtime,
					Runtimes: mf.Runtimes,
					Services: mf.Services,
					Tasks:    mf.Tasks,
					Routes:   mf.Routes,
					Overlays: mf.Overlays,
				}
			}
			if wqs, qerr := config.CollectWorkspaceQueriesForBundle(validDir, queriesDir); qerr == nil && len(wqs) > 0 {
				bundle.WorkspaceQueries = wqs
			}
		}
	}

	if deps.DB != nil {
		if conns, cerr := deps.DB.ListDBConnections(); cerr == nil {
			for _, c := range conns {
				if strings.EqualFold(c.Engine, "redis") {
					continue
				}
				bundle.DBTemplates = append(bundle.DBTemplates, config.TeamBundleDBTemplate{
					Label:        store.Redact(c.Label),
					Engine:       c.Engine,
					Host:         c.Host,
					Port:         c.Port,
					DatabaseName: c.DatabaseName,
					Username:     c.Username,
					Folder:       c.Folder,
					Env:          c.Env,
					SSLMode:      c.TLSMode,
					ReadOnly:     c.ReadOnly,
					SafeMode:     strings.EqualFold(c.Env, "production"),
				})
			}
		}
		if rconns, cerr := deps.DB.ListRedisConnections(); cerr == nil {
			rFolders, _ := deps.DB.ListRedisConnectionFolders()
			for _, c := range rconns {
				tlsOn := c.TLSMode != "" && !strings.EqualFold(c.TLSMode, "disable")
				bundle.RedisTemplates = append(bundle.RedisTemplates, config.TeamBundleRedisTemplate{
					Label:    store.Redact(c.Label),
					Host:     c.Host,
					Port:     c.Port,
					DB:       c.DatabaseIndex,
					Mode:     c.Mode,
					Folder:   rFolders[c.ID],
					Env:      c.Env,
					TLS:      tlsOn,
					ReadOnly: c.ReadOnly,
					SafeMode: strings.EqualFold(c.Env, "production"),
				})
			}
		}
		if hosts, herr := deps.DB.ListSSHHosts(); herr == nil {
			for _, h := range hosts {
				bundle.SSHTemplates = append(bundle.SSHTemplates, config.TeamBundleSSHTemplate{
					Label:  store.Redact(h.Label),
					Host:   h.Host,
					Port:   h.Port,
					User:   h.Username,
					Folder: h.Folder,
				})
			}
		}
		if deps.DB.SQL() != nil {
			if rows, qerr := deps.DB.SQL().Query(`SELECT title, sql_text FROM saved_queries ORDER BY title LIMIT 200`); qerr == nil {
				for rows.Next() {
					var title, sqlText string
					if rows.Scan(&title, &sqlText) == nil {
						bundle.SavedQueries = append(bundle.SavedQueries, config.TeamBundleSavedQuery{
							Name:  store.Redact(title),
							Query: store.Redact(sqlText),
						})
					}
				}
				_ = rows.Close()
			}
			bundle.HTTPCollections = exportSanitizedHTTPCollections(deps)
		}
	}

	raw, digest, err := config.MarshalTeamBundle(bundle)
	if err != nil {
		return BundleExportResult{}, err
	}
	if err := fsutil.WriteAtomicTemp(filepath.Dir(cleanOut), ".dev0-bundle-*.tmp", cleanOut, raw, 0o600); err != nil {
		return BundleExportResult{}, fmt.Errorf("write team bundle: %w", err)
	}
	return BundleExportResult{
		Path:             cleanOut,
		DigestSHA256:     digest,
		Bytes:            len(raw),
		DBTemplates:      len(bundle.DBTemplates),
		RedisTemplates:   len(bundle.RedisTemplates),
		SSHTemplates:     len(bundle.SSHTemplates),
		SavedQueries:     len(bundle.SavedQueries),
		WorkspaceQueries: len(bundle.WorkspaceQueries),
		HTTPCollections:  len(bundle.HTTPCollections),
	}, nil
}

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
			err := deps.DB.SQL().QueryRow(`SELECT sql_text FROM saved_queries WHERE id = ?`, id).Scan(&curSQL)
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
			err := deps.DB.SQL().QueryRow(`SELECT name FROM http_collections WHERE id = ?`, colID).Scan(&curName)
			action := "create"
			if err == nil {
				action = "unchanged"
				for _, req := range col.Requests {
					reqID := deterministicBundleID("bundle-req", fmt.Sprintf("%s|%s|%s|%s", col.Name, req.Method, req.URL, req.Name))
					var curJSON string
					if rerr := deps.DB.SQL().QueryRow(`SELECT request_json FROM http_requests WHERE id = ?`, reqID).Scan(&curJSON); rerr != nil {
						action = "update"
						break
					}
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
			if _, qerr := deps.DB.SQL().Exec(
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
			if _, cerr := deps.DB.SQL().Exec(
				`INSERT INTO http_collections (id, name, parent_id, created_at)
				 VALUES (?, ?, '', ?)
				 ON CONFLICT(id) DO UPDATE SET name = excluded.name`,
				colID, col.Name, now,
			); cerr != nil {
				continue
			}
			for _, req := range col.Requests {
				reqID := deterministicBundleID("bundle-req", fmt.Sprintf("%s|%s|%s|%s", col.Name, req.Method, req.URL, req.Name))
				rawReq, mErr := json.Marshal(httpclient.Request{
					Method:  req.Method,
					URL:     req.URL,
					Headers: req.Headers,
					Body:    req.Body,
				})
				if mErr != nil {
					continue
				}
				_, _ = deps.DB.SQL().Exec(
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
	rows, err := deps.DB.SQL().Query(`SELECT id, name FROM http_collections ORDER BY name LIMIT 100`)
	if err != nil {
		return nil
	}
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
	_ = rows.Close()

	var out []config.TeamBundleHTTPCollection
	for _, c := range cols {
		rrows, rerr := deps.DB.SQL().Query(`SELECT name, request_json FROM http_requests WHERE collection_id = ? ORDER BY name LIMIT 100`, c.id)
		if rerr != nil {
			continue
		}
		var reqs []config.TeamBundleHTTPRequest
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
		_ = rrows.Close()
		out = append(out, config.TeamBundleHTTPCollection{
			Name:     store.Redact(c.name),
			Requests: reqs,
		})
	}
	return out
}
