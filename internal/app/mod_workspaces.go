package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/store"
	"github.com/dev0hq/dev0/internal/workspace"

	"github.com/wailsapp/wails/v3/pkg/application"
)

const activeWorkspaceKVKey = "active_workspace"

// WorkspaceActionResult reports structured per-step status for workspace up, down, and switch actions.
type WorkspaceActionResult struct {
	Action               string   `json:"action"`
	Path                 string   `json:"path"`
	Active               bool     `json:"active"`
	Trusted              bool     `json:"trusted"`
	ServicesStarted      []string `json:"servicesStarted"`
	WatchersStarted      []string `json:"watchersStarted"`
	WatchersStopped      []string `json:"watchersStopped"`
	RemoteTunnelsStarted []string `json:"remoteTunnelsStarted,omitempty"`
	ProxyApplied         string   `json:"proxyApplied,omitempty"`
	HooksRun             []string `json:"hooksRun"`
	Errors               []string `json:"errors"`
}

// WorkspacesModule manages declarative .dev0.json v6 workspaces, lockfiles, and trust approvals.
type WorkspacesModule struct {
	mu             sync.RWMutex
	active         bool
	deps           Deps
	api            *WorkspacesAPI
	activeDir      string
	watchers       map[string][]string
	remoteDevboxes map[string][]string
}

var (
	_ Module       = (*WorkspacesModule)(nil)
	_ Migrator     = (*WorkspacesModule)(nil)
	_ Bootstrapper = (*WorkspacesModule)(nil)
	_ RPCBinder    = (*WorkspacesModule)(nil)
	_ CLIProvider  = (*WorkspacesModule)(nil)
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
		Description:    "Declarative .dev0.json v6 manifests, lockfile drift, and fail-closed trust approval",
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
	m.remoteDevboxes = make(map[string][]string)
	m.mu.Unlock()
	return nil
}

func (m *WorkspacesModule) Close() error {
	m.mu.Lock()
	m.active = false
	m.activeDir = ""
	m.watchers = nil
	m.remoteDevboxes = nil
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
				portable := false
				dir := "."
				for _, arg := range args[1:] {
					trimmed := strings.TrimSpace(arg)
					if trimmed == "" {
						continue
					}
					if strings.EqualFold(trimmed, "--portable") {
						portable = true
						continue
					}
					dir = trimmed
				}
				switch sub {
				case "status":
					return m.api.InspectWorkspace(dir)
				case "doctor":
					return m.api.WorkspaceDoctor(dir)
				case "lock":
					if portable {
						return m.api.GenerateWorkspaceLockPortable(dir)
					}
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
	err := b.db.QueryRowContext(context.Background(),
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
	_, err := b.db.ExecContext(context.Background(),
		`INSERT INTO trusted_workspaces (path, manifest_sha256, approved_at)
		 VALUES (?, ?, ?)
		 ON CONFLICT(path) DO UPDATE SET manifest_sha256 = excluded.manifest_sha256, approved_at = excluded.approved_at`,
		rec.Path, rec.ManifestSHA256, rec.ApprovedAt,
	)
	return err
}

func (b *sqliteTrustBackend) Delete(canonicalPath string) error {
	_, err := b.db.ExecContext(context.Background(), `DELETE FROM trusted_workspaces WHERE path = ?`, canonicalPath)
	return err
}

// WorkspacesAPI exposes workspace inspection, trust approval, drift doctor, lockfile,
// and v3/v4/v5-to-v6 migration RPC methods to Wails.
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
	return api.generateWorkspaceLockWithOptions(projectDir, workspace.LockfileOptions{})
}

// MigrateWorkspaceManifest atomically upgrades a v8/v9/v10 .dev0.json to schemaVersion 11 with backup.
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
