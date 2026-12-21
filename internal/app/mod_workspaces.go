package app

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/services"
	"github.com/dev0hq/dev0/internal/store"
	"github.com/dev0hq/dev0/internal/workspace"

	"github.com/wailsapp/wails/v3/pkg/application"
)

const activeWorkspaceKVKey = "active_workspace"

// WorkspaceActionResult reports structured per-step status for workspace up, down, and switch actions.
type WorkspaceActionResult struct {
	Action          string   `json:"action"`
	Path            string   `json:"path"`
	Active          bool     `json:"active"`
	Trusted         bool     `json:"trusted"`
	ServicesStarted []string `json:"servicesStarted"`
	WatchersStarted []string `json:"watchersStarted"`
	WatchersStopped []string `json:"watchersStopped"`
	Errors          []string `json:"errors"`
}

// WorkspacesModule manages declarative .dev0.json v2 workspaces, lockfiles, and trust approvals.
type WorkspacesModule struct {
	mu        sync.RWMutex
	active    bool
	deps      Deps
	api       *WorkspacesAPI
	activeDir string
	watchers  map[string][]string
}

var (
	_ Module      = (*WorkspacesModule)(nil)
	_ Migrator    = (*WorkspacesModule)(nil)
	_ RPCBinder   = (*WorkspacesModule)(nil)
	_ CLIProvider = (*WorkspacesModule)(nil)
)

// NewWorkspacesModule constructs the Workspaces module.
func NewWorkspacesModule() *WorkspacesModule {
	m := &WorkspacesModule{}
	m.api = &WorkspacesAPI{m: m}
	return m
}

func (m *WorkspacesModule) Manifest() ModuleManifest {
	return ModuleManifest{
		ID:             "workspaces",
		Label:          "Workspaces",
		Description:    "Declarative .dev0.json v2 manifests, lockfile drift, and fail-closed trust approval",
		Icon:           "folder",
		Order:          15,
		DefaultEnabled: true,
	}
}

func (m *WorkspacesModule) Migrations() []store.Migration {
	return []store.Migration{
		{
			Version: 1,
			DDL: `CREATE TABLE IF NOT EXISTS trusted_workspaces (
				path TEXT PRIMARY KEY,
				manifest_sha256 TEXT NOT NULL,
				approved_at TEXT NOT NULL
			);`,
		},
	}
}

func (m *WorkspacesModule) Init(deps Deps) error {
	activeDir := ""
	if deps.DB != nil && deps.DB.SQL() != nil {
		if val, ok, err := deps.DB.GetKV(activeWorkspaceKVKey); err == nil && ok {
			activeDir = strings.TrimSpace(val)
		}
	}
	m.mu.Lock()
	m.deps = deps
	m.active = true
	m.activeDir = activeDir
	m.watchers = make(map[string][]string)
	m.mu.Unlock()
	return nil
}

func (m *WorkspacesModule) Close() error {
	m.mu.Lock()
	m.active = false
	m.activeDir = ""
	m.watchers = nil
	m.mu.Unlock()
	return nil
}

func (m *WorkspacesModule) Service() application.Service {
	return application.NewService(m.api)
}

func (m *WorkspacesModule) state() (Deps, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if !m.active {
		return Deps{}, moduleDisabledError("workspaces")
	}
	return m.deps, nil
}

func (m *WorkspacesModule) trustStore(deps Deps) *workspace.TrustStore {
	if deps.DB == nil || deps.DB.SQL() == nil {
		return workspace.NewTrustStore(nil)
	}
	return workspace.NewTrustStore(&sqliteTrustBackend{db: deps.DB.SQL()})
}

// RequireTrusted fails closed unless projectDir's .dev0.json SHA-256 matches an approved record.
// Callers must pass this check before executing any workspace-declared command.
func (m *WorkspacesModule) RequireTrusted(projectDir string) (workspace.TrustStatus, error) {
	status, err := m.api.WorkspaceStatus(projectDir)
	if err != nil {
		return status, err
	}
	if !status.Trusted {
		reason := status.Reason
		if reason == "" {
			reason = "workspace is not trusted"
		}
		return status, fmt.Errorf("workspace execution blocked: %s", reason)
	}
	return status, nil
}

func (m *WorkspacesModule) CLICommands() []CLICommand {
	return []CLICommand{
		{
			Name:    "workspace",
			Summary: "Manage declarative workspaces: workspace <status|doctor|lock|migrate|trust-status|up|down|switch> [dir]",
			Run: func(args []string) (any, error) {
				if len(args) == 0 {
					return nil, errors.New("usage: dev0 --cli workspace <status|doctor|lock|migrate|trust-status|up|down|switch> [dir]")
				}
				sub := strings.ToLower(strings.TrimSpace(args[0]))
				dir := "."
				if len(args) > 1 && strings.TrimSpace(args[1]) != "" {
					dir = args[1]
				}
				switch sub {
				case "status":
					return m.api.InspectWorkspace(dir)
				case "doctor":
					return m.api.WorkspaceDoctor(dir)
				case "lock":
					return m.api.GenerateWorkspaceLock(dir)
				case "migrate":
					if err := m.api.MigrateWorkspaceManifest(dir); err != nil {
						return nil, err
					}
					return map[string]any{"migrated": true, "path": dir}, nil
				case "trust-status":
					return m.api.WorkspaceStatus(dir)
				case "up":
					return m.api.WorkspaceUp(dir)
				case "down":
					return m.api.WorkspaceDown(dir)
				case "switch":
					return m.api.WorkspaceSwitch(dir)
				default:
					return nil, fmt.Errorf("unknown workspace subcommand %q (use status, doctor, lock, migrate, trust-status, up, down, or switch)", args[0])
				}
			},
		},
	}
}

type sqliteTrustBackend struct {
	db *sql.DB
}

func (b *sqliteTrustBackend) Get(canonicalPath string) (workspace.TrustRecord, bool, error) {
	var rec workspace.TrustRecord
	err := b.db.QueryRow(
		`SELECT path, manifest_sha256, approved_at FROM trusted_workspaces WHERE path = ?`,
		canonicalPath,
	).Scan(&rec.Path, &rec.ManifestSHA256, &rec.ApprovedAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return workspace.TrustRecord{}, false, nil
		}
		return workspace.TrustRecord{}, false, err
	}
	return rec, true, nil
}

func (b *sqliteTrustBackend) Put(rec workspace.TrustRecord) error {
	_, err := b.db.Exec(
		`INSERT INTO trusted_workspaces (path, manifest_sha256, approved_at)
		 VALUES (?, ?, ?)
		 ON CONFLICT(path) DO UPDATE SET manifest_sha256 = excluded.manifest_sha256, approved_at = excluded.approved_at`,
		rec.Path, rec.ManifestSHA256, rec.ApprovedAt,
	)
	return err
}

func (b *sqliteTrustBackend) Delete(canonicalPath string) error {
	_, err := b.db.Exec(`DELETE FROM trusted_workspaces WHERE path = ?`, canonicalPath)
	return err
}

// WorkspacesAPI exposes workspace inspection, trust approval, drift doctor, lockfile,
// and v1-to-v2 migration RPC methods to Wails.
type WorkspacesAPI struct {
	m *WorkspacesModule
}

// InspectWorkspace loads manifest, lockfile, and fail-closed trust status without executing commands.
func (api *WorkspacesAPI) InspectWorkspace(projectDir string) (workspace.Inspection, error) {
	deps, err := api.m.state()
	if err != nil {
		return workspace.Inspection{}, err
	}
	clean, err := validateExistingLocalDir(projectDir)
	if err != nil {
		return workspace.Inspection{}, err
	}
	return workspace.Inspect(clean, api.m.trustStore(deps))
}

// TrustWorkspace validates projectDir's .dev0.json and pins trust to its exact SHA-256 digest.
func (api *WorkspacesAPI) TrustWorkspace(projectDir string) (workspace.TrustRecord, error) {
	deps, err := api.m.state()
	if err != nil {
		return workspace.TrustRecord{}, err
	}
	if deps.DB == nil || deps.DB.SQL() == nil {
		return workspace.TrustRecord{}, errors.New("database unavailable")
	}
	clean, err := validateExistingLocalDir(projectDir)
	if err != nil {
		return workspace.TrustRecord{}, err
	}
	return api.m.trustStore(deps).Trust(clean)
}

// RevokeWorkspaceTrust removes any saved trust approval for projectDir.
func (api *WorkspacesAPI) RevokeWorkspaceTrust(projectDir string) error {
	deps, err := api.m.state()
	if err != nil {
		return err
	}
	if deps.DB == nil || deps.DB.SQL() == nil {
		return errors.New("database unavailable")
	}
	clean, err := validateExistingLocalDir(projectDir)
	if err != nil {
		return err
	}
	return api.m.trustStore(deps).Revoke(clean)
}

// WorkspaceDoctor performs read-only drift and .env.example consistency checks.
func (api *WorkspacesAPI) WorkspaceDoctor(projectDir string) (workspace.DoctorReport, error) {
	deps, err := api.m.state()
	if err != nil {
		return workspace.DoctorReport{}, err
	}
	clean, err := validateExistingLocalDir(projectDir)
	if err != nil {
		return workspace.DoctorReport{}, err
	}
	manifest, _, _ := config.LoadWorkspaceManifest(clean)
	runtimes := resolveWorkspaceRuntimes(deps, manifest)
	return workspace.Doctor(clean, runtimes, api.m.trustStore(deps))
}

// GenerateWorkspaceLock records the current .dev0.json SHA-256 and resolved runtimes in .dev0.lock.
func (api *WorkspacesAPI) GenerateWorkspaceLock(projectDir string) (workspace.Lockfile, error) {
	deps, err := api.m.state()
	if err != nil {
		return workspace.Lockfile{}, err
	}
	clean, err := validateExistingLocalDir(projectDir)
	if err != nil {
		return workspace.Lockfile{}, err
	}
	manifest, _, err := config.LoadWorkspaceManifest(clean)
	if err != nil {
		return workspace.Lockfile{}, err
	}
	if manifest == nil {
		return workspace.Lockfile{}, errors.New("no .dev0.json manifest found")
	}
	runtimes := resolveWorkspaceRuntimes(deps, manifest)
	lf, err := workspace.BuildLockfile(clean, runtimes)
	if err != nil {
		return workspace.Lockfile{}, err
	}
	if err := workspace.WriteLockfile(clean, lf); err != nil {
		return workspace.Lockfile{}, err
	}
	return lf, nil
}

// MigrateWorkspaceManifest atomically upgrades a v1 .dev0.json to schemaVersion 2 with backup.
func (api *WorkspacesAPI) MigrateWorkspaceManifest(projectDir string) error {
	if _, err := api.m.state(); err != nil {
		return err
	}
	clean, err := validateExistingLocalDir(projectDir)
	if err != nil {
		return err
	}
	return config.MigrateWorkspaceFile(clean)
}

// WorkspaceStatus returns fail-closed trust status for projectDir.
func (api *WorkspacesAPI) WorkspaceStatus(projectDir string) (workspace.TrustStatus, error) {
	deps, err := api.m.state()
	if err != nil {
		return workspace.TrustStatus{}, err
	}
	clean, err := validateExistingLocalDir(projectDir)
	if err != nil {
		return workspace.TrustStatus{}, err
	}
	return api.m.trustStore(deps).Verify(clean)
}

// ActiveWorkspace returns the currently active workspace directory, if any.
func (api *WorkspacesAPI) ActiveWorkspace() (string, error) {
	deps, err := api.m.state()
	if err != nil {
		return "", err
	}
	api.m.mu.RLock()
	active := api.m.activeDir
	api.m.mu.RUnlock()
	if active == "" && deps.DB != nil && deps.DB.SQL() != nil {
		if val, ok, kerr := deps.DB.GetKV(activeWorkspaceKVKey); kerr == nil && ok {
			active = strings.TrimSpace(val)
		}
	}
	return active, nil
}

// WorkspaceUp loads projectDir's .dev0.json manifest, enforces fail-closed trust before running
// any declared watcher/command, starts declared services that are not already running, and
// launches declared watchers. Untrusted workspaces are rejected without executing commands.
func (api *WorkspacesAPI) WorkspaceUp(projectDir string) (WorkspaceActionResult, error) {
	res := newWorkspaceActionResult("up")
	deps, err := api.m.state()
	if err != nil {
		return res, err
	}
	clean, err := validateExistingLocalDir(projectDir)
	if err != nil {
		res.Errors = append(res.Errors, err.Error())
		return res, err
	}
	canon, err := workspace.CanonicalProjectPath(clean)
	if err != nil {
		res.Errors = append(res.Errors, err.Error())
		return res, err
	}
	res.Path = canon

	manifest, _, err := config.LoadWorkspaceManifest(canon)
	if err != nil {
		res.Errors = append(res.Errors, err.Error())
		return res, err
	}
	if manifest == nil {
		err = errors.New("no .dev0.json manifest found")
		res.Errors = append(res.Errors, err.Error())
		return res, err
	}

	// Enforce fail-closed trust before touching any service, watcher, hook, or seed command.
	if _, err := api.m.RequireTrusted(canon); err != nil {
		res.Trusted = false
		res.Errors = append(res.Errors, err.Error())
		return res, err
	}
	res.Trusted = true

	svcMod := workspaceServicesModule(deps)
	statuses := make(map[string]string)
	var statusList []services.ServiceStatus
	if deps.ListServiceStatuses != nil {
		statusList = deps.ListServiceStatuses()
	} else if svcMod != nil {
		statusList = svcMod.ListStatuses()
	}
	for _, st := range statusList {
		statuses[strings.ToLower(strings.TrimSpace(st.ID))] = strings.ToLower(strings.TrimSpace(st.Status))
	}

	seenSvc := make(map[string]struct{}, len(manifest.Services))
	for _, rawID := range manifest.Services {
		id := strings.ToLower(strings.TrimSpace(rawID))
		if id == "" {
			continue
		}
		if _, dup := seenSvc[id]; dup {
			continue
		}
		seenSvc[id] = struct{}{}
		if statuses[id] == "running" {
			continue
		}
		if svcMod == nil {
			res.Errors = append(res.Errors, fmt.Sprintf("start service %q: services module unavailable", id))
			continue
		}
		if serr := svcMod.StartService(id); serr != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("start service %q: %v", id, serr))
			continue
		}
		res.ServicesStarted = append(res.ServicesStarted, id)
	}

	siteKey := workspaceWatcherSite(canon)
	var tracked []string
	for _, w := range manifest.Watchers {
		if svcMod == nil {
			res.Errors = append(res.Errors, fmt.Sprintf("start watcher %q: services module unavailable", w.Name))
			continue
		}
		workDir := canon
		if rel := strings.TrimSpace(w.WorkDir); rel != "" {
			cand := filepath.Join(canon, filepath.FromSlash(rel))
			ok, perr := isPathWithin(canon, cand)
			if perr != nil || !ok {
				res.Errors = append(res.Errors, fmt.Sprintf("start watcher %q: workDir escapes workspace", w.Name))
				continue
			}
			if rerr := rejectSymlink(cand); rerr != nil {
				res.Errors = append(res.Errors, fmt.Sprintf("start watcher %q: %v", w.Name, rerr))
				continue
			}
			info, serr := os.Stat(cand)
			if serr != nil || !info.IsDir() {
				res.Errors = append(res.Errors, fmt.Sprintf("start watcher %q: workDir is not an accessible directory", w.Name))
				continue
			}
			workDir = cand
		}
		ws, werr := svcMod.api.StartWatcher(siteKey, w.Name, w.Command, workDir)
		if werr != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("start watcher %q: %v", w.Name, werr))
			continue
		}
		res.WatchersStarted = append(res.WatchersStarted, ws.ID)
		tracked = append(tracked, ws.ID)
	}
	if len(tracked) > 0 {
		api.m.recordWatchers(canon, tracked)
	}

	api.m.mu.RLock()
	res.Active = api.m.activeDir != "" && sameWorkspacePath(api.m.activeDir, canon)
	api.m.mu.RUnlock()
	return res, nil
}

// WorkspaceDown stops active watchers associated with projectDir without requiring trust.
func (api *WorkspacesAPI) WorkspaceDown(projectDir string) (WorkspaceActionResult, error) {
	res := newWorkspaceActionResult("down")
	deps, err := api.m.state()
	if err != nil {
		return res, err
	}
	clean, err := validateExistingLocalDir(projectDir)
	if err != nil {
		res.Errors = append(res.Errors, err.Error())
		return res, err
	}
	canon, err := workspace.CanonicalProjectPath(clean)
	if err != nil {
		res.Errors = append(res.Errors, err.Error())
		return res, err
	}
	res.Path = canon

	siteKey := workspaceWatcherSite(canon)
	idSet := make(map[string]struct{})
	api.m.mu.Lock()
	for _, id := range api.m.watchers[canon] {
		if id != "" {
			idSet[id] = struct{}{}
		}
	}
	delete(api.m.watchers, canon)
	wasActive := api.m.activeDir != "" && sameWorkspacePath(api.m.activeDir, canon)
	api.m.mu.Unlock()

	svcMod := workspaceServicesModule(deps)
	if svcMod != nil {
		for _, w := range svcMod.ListWatchers() {
			if w.Status != "running" && w.PID <= 0 {
				continue
			}
			if strings.EqualFold(w.Site, siteKey) || (w.WorkDir != "" && sameWorkspacePath(w.WorkDir, canon)) {
				idSet[w.ID] = struct{}{}
			}
		}
	}

	ids := make([]string, 0, len(idSet))
	for id := range idSet {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	for _, id := range ids {
		if svcMod == nil {
			res.Errors = append(res.Errors, fmt.Sprintf("stop watcher %q: services module unavailable", id))
			continue
		}
		if serr := svcMod.api.StopWatcher(id); serr != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("stop watcher %q: %v", id, serr))
			continue
		}
		res.WatchersStopped = append(res.WatchersStopped, id)
	}

	if wasActive {
		if serr := api.m.setActiveWorkspace(deps, ""); serr != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("clear active workspace: %v", serr))
		}
	}
	res.Active = false
	return res, nil
}

// WorkspaceSwitch brings up projectDir (enforcing fail-closed trust) and records it as the active
// workspace in memory and kv_state. Untrusted workspaces are rejected without updating active state.
func (api *WorkspacesAPI) WorkspaceSwitch(projectDir string) (WorkspaceActionResult, error) {
	res, err := api.WorkspaceUp(projectDir)
	res.Action = "switch"
	if err != nil {
		return res, err
	}
	deps, serr := api.m.state()
	if serr != nil {
		res.Errors = append(res.Errors, serr.Error())
		return res, serr
	}
	if serr := api.m.setActiveWorkspace(deps, res.Path); serr != nil {
		res.Errors = append(res.Errors, fmt.Sprintf("persist active workspace: %v", serr))
	}
	res.Active = true
	return res, nil
}

func newWorkspaceActionResult(action string) WorkspaceActionResult {
	return WorkspaceActionResult{
		Action:          action,
		ServicesStarted: []string{},
		WatchersStarted: []string{},
		WatchersStopped: []string{},
		Errors:          []string{},
	}
}

func (m *WorkspacesModule) setActiveWorkspace(deps Deps, canon string) error {
	m.mu.Lock()
	m.activeDir = canon
	m.mu.Unlock()
	if deps.DB != nil && deps.DB.SQL() != nil {
		return deps.DB.SetKV(activeWorkspaceKVKey, canon)
	}
	return nil
}

func (m *WorkspacesModule) recordWatchers(canon string, ids []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.watchers == nil {
		m.watchers = make(map[string][]string)
	}
	seen := make(map[string]struct{}, len(m.watchers[canon])+len(ids))
	for _, existing := range m.watchers[canon] {
		seen[existing] = struct{}{}
	}
	for _, id := range ids {
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		m.watchers[canon] = append(m.watchers[canon], id)
	}
}

func workspaceServicesModule(deps Deps) *ServicesModule {
	if deps.Host == nil {
		return nil
	}
	modAny, ok := deps.Host.Get("services")
	if !ok {
		return nil
	}
	sm, _ := modAny.(*ServicesModule)
	return sm
}

func workspaceWatcherSite(canon string) string {
	sum := sha256.Sum256([]byte(canon))
	base := strings.ToLower(filepath.Base(canon))
	var b strings.Builder
	for _, r := range base {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
		if b.Len() >= 20 {
			break
		}
	}
	slug := strings.Trim(b.String(), "-")
	if slug == "" {
		slug = "app"
	}
	return fmt.Sprintf("ws-%s-%s", slug, hex.EncodeToString(sum[:4]))
}

func sameWorkspacePath(a, b string) bool {
	ca, errA := canonicalPath(a)
	cb, errB := canonicalPath(b)
	if errA != nil || errB != nil {
		ca = filepath.Clean(strings.TrimSpace(a))
		cb = filepath.Clean(strings.TrimSpace(b))
	}
	if runtime.GOOS == "windows" {
		return strings.EqualFold(ca, cb)
	}
	return ca == cb
}

// resolveWorkspaceRuntimes collects declared runtime versions and optional binary SHA-256
// hashes using only read-only metadata discovery (never executing project commands).
func resolveWorkspaceRuntimes(deps Deps, manifest *config.WorkspaceManifestV2) map[string]workspace.ResolvedRuntime {
	out := make(map[string]workspace.ResolvedRuntime)
	if manifest == nil {
		return out
	}

	if wantPHP := strings.TrimSpace(manifest.Runtimes.PHP); wantPHP != "" {
		rt := workspace.ResolvedRuntime{Version: wantPHP}
		if deps.ListPHPVersions != nil {
			for _, v := range deps.ListPHPVersions() {
				if v.Version == wantPHP || strings.HasPrefix(v.Version, wantPHP+".") {
					rt.Version = v.Version
					rt.Path = v.PHPExe
					if v.PHPExe != "" {
						if sha, err := workspace.HashFileSHA256(v.PHPExe); err == nil {
							rt.SHA256 = sha
						}
					}
					break
				}
			}
		}
		out["php"] = rt
	}

	if wantNode := strings.TrimSpace(manifest.Runtimes.Node); wantNode != "" {
		rt := workspace.ResolvedRuntime{Version: wantNode}
		if bin := findRuntimeBinary(deps, "node.exe", "node"); bin != "" {
			rt.Path = bin
			if sha, err := workspace.HashFileSHA256(bin); err == nil {
				rt.SHA256 = sha
			}
		}
		out["node"] = rt
	}

	if wantComposer := strings.TrimSpace(manifest.Runtimes.Composer); wantComposer != "" {
		rt := workspace.ResolvedRuntime{Version: wantComposer}
		if bin := findRuntimeBinary(deps, "composer.phar", "composer.bat", "composer"); bin != "" {
			rt.Path = bin
			if sha, err := workspace.HashFileSHA256(bin); err == nil {
				rt.SHA256 = sha
			}
		}
		out["composer"] = rt
	}

	return out
}

func findRuntimeBinary(deps Deps, names ...string) string {
	if deps.RuntimeBinDirs == nil {
		return ""
	}
	for _, dir := range deps.RuntimeBinDirs() {
		for _, name := range names {
			cand := filepath.Join(dir, name)
			if info, err := os.Lstat(cand); err == nil && info.Mode()&os.ModeSymlink == 0 && info.Mode().IsRegular() {
				return cand
			}
		}
	}
	return ""
}
