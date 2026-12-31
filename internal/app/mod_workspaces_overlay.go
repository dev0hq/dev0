package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/fsutil"
	"github.com/dev0hq/dev0/internal/store"
)

const activeOverlayKVKey = "active_workspace_overlay"

func workspaceOverlayKVKey(dir string) string {
	clean := strings.ToLower(filepath.Clean(strings.TrimSpace(dir)))
	sum := sha256.Sum256([]byte(clean))
	return activeOverlayKVKey + ":" + hex.EncodeToString(sum[:6])
}

func resolveSavedWorkspaceOverlay(deps Deps, dir string) string {
	if deps.DB != nil && deps.DB.SQL() != nil && strings.TrimSpace(dir) != "" {
		if val, ok, err := deps.DB.GetKV(workspaceOverlayKVKey(dir)); err == nil && ok {
			return strings.TrimSpace(val)
		}
	}
	return ""
}

func syncGlobalActiveOverlay(deps Deps, ovName string, enforceSafeMode bool) error {
	if deps.Config != nil && deps.SaveConfig != nil {
		next := deps.Config().Clone()
		next.ActiveOverlay = ovName
		if enforceSafeMode {
			next.SafeModeDefault = true
		}
		if _, err := deps.SaveConfig(next); err != nil {
			return err
		}
	}
	if deps.DB != nil && deps.DB.SQL() != nil {
		_ = deps.DB.SetKV(activeOverlayKVKey, ovName)
	}
	return nil
}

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

// BundleImportOptions controls conflict resolution and selective item import for .dev0.bundle files.
type BundleImportOptions struct {
	ConflictPolicy string   `json:"conflictPolicy,omitempty"` // overwrite | skip | keep_both
	SkipIDs        []string `json:"skipIds,omitempty"`
	OnlyIDs        []string `json:"onlyIds,omitempty"`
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
	Skipped         int    `json:"skipped"`
}

// BundleDiffItem describes one planned bundle upsert entry during dry-run preview.
type BundleDiffItem struct {
	Section string   `json:"section"` // db | redis | ssh | query | http | workspace | workspace-query
	ID      string   `json:"id"`
	Label   string   `json:"label"`
	Action  string   `json:"action"` // create | update | unchanged | info | drift
	Changes []string `json:"changes,omitempty"`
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
	mf, _, err := config.LoadWorkspaceManifestV8(dir)
	if err != nil {
		return nil, err
	}
	if mf == nil || len(mf.Overlays) == 0 {
		return []WorkspaceOverlayInfo{}, nil
	}
	activeName := resolveSavedWorkspaceOverlay(deps, dir)
	if activeName == "" && deps.DB != nil && deps.DB.SQL() != nil {
		if _, hasKey, _ := deps.DB.GetKV(workspaceOverlayKVKey(dir)); !hasKey && deps.Config != nil {
			api.m.mu.RLock()
			isActiveDir := api.m.activeDir != "" && sameWorkspacePath(api.m.activeDir, dir)
			api.m.mu.RUnlock()
			if isActiveDir {
				activeName = strings.TrimSpace(deps.Config().ActiveOverlay)
			}
		}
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
		if dir, derr := api.resolveOverlayDir(projectDir); derr == nil && dir != "" && deps.DB != nil && deps.DB.SQL() != nil {
			_ = deps.DB.SetKV(workspaceOverlayKVKey(dir), "")
			_ = deps.DB.SetKV("active_overlay_db_conn_id:"+workspaceOverlayKVKey(dir), "")
		}
		if err := syncGlobalActiveOverlay(deps, "", false); err != nil {
			return WorkspaceOverlayResult{}, err
		}
		return WorkspaceOverlayResult{Applied: true}, nil
	}

	dir, err := api.resolveOverlayDir(projectDir)
	if err != nil {
		return WorkspaceOverlayResult{}, err
	}
	mf, _, err := config.LoadWorkspaceManifestV8(dir)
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
	wsKey := workspaceOverlayKVKey(dir)
	if deps.DB != nil && deps.DB.SQL() != nil {
		_ = deps.DB.SetKV(wsKey, ovName)
	}
	if err := syncGlobalActiveOverlay(deps, ovName, effectiveSafeMode); err != nil {
		return WorkspaceOverlayResult{}, err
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

	// Persist active overlay DB connection reference & publish/emit tunnel activation intent.
	if deps.DB != nil && deps.DB.SQL() != nil {
		_ = deps.DB.SetKV("active_overlay_db_conn_id", strings.TrimSpace(ov.DBConnID))
		_ = deps.DB.SetKV("active_overlay_db_conn_id:"+wsKey, strings.TrimSpace(ov.DBConnID))
	}
	if len(ov.SSHTunnels) > 0 {
		tunnelEvt := map[string]any{
			"projectDir": dir,
			"overlay":    ovName,
			"tunnels":    ov.SSHTunnels,
		}
		Publish(deps.Bus, "workspace:overlay-tunnels", tunnelEvt)
		if deps.EventsEmit != nil {
			deps.EventsEmit("workspace:overlay-tunnels", tunnelEvt)
		}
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
			if mf, _, merr := config.LoadWorkspaceManifestV8(validDir); merr == nil && mf != nil {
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
			if rows, qerr := deps.DB.SQL().QueryContext(context.Background(), `SELECT title, sql_text FROM saved_queries ORDER BY title LIMIT 200`); qerr == nil {
				func() {
					defer func() { _ = rows.Close() }()
					for rows.Next() {
						var title, sqlText string
						if rows.Scan(&title, &sqlText) == nil {
							bundle.SavedQueries = append(bundle.SavedQueries, config.TeamBundleSavedQuery{
								Name:  store.Redact(title),
								Query: store.Redact(sqlText),
							})
						}
					}
					_ = rows.Err()
				}()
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
