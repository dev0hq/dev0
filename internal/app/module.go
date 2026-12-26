package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/phpmgr"
	"github.com/dev0hq/dev0/internal/services"
	"github.com/dev0hq/dev0/internal/store"
	"github.com/dev0hq/dev0/internal/vhosts"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// ErrModuleDisabled is returned when an RPC or cross-module hook targets a disabled module.
var ErrModuleDisabled = errors.New("module is disabled")

// ErrDependencyUnavailable is returned when an optional Deps capability callback is unset.
var ErrDependencyUnavailable = errors.New("dependency unavailable")

func moduleDisabledError(id string) error {
	return fmt.Errorf("%w: %s", ErrModuleDisabled, id)
}

func depUnavailableError(name string) error {
	return fmt.Errorf("%w: %s", ErrDependencyUnavailable, name)
}

// ConfigStore exposes read/write access to config.json and resolved application paths.
type ConfigStore interface {
	GetConfig() config.Config
	UpdateConfig(cfg config.Config) (config.Config, error)
	ConfigPaths() config.Paths
}

// SiteReader provides read-only discovery of local sites.
type SiteReader interface {
	Sites() []vhosts.Site
}

// ServiceController provides status inspection and mutation hooks for managed local services.
type ServiceController interface {
	ServiceStatuses() []services.ServiceStatus
	NotifyServiceStateChanged()
	OverrideServiceBinary(id, binPath string) error
	OverrideServicePort(id string, port int) error
	ReloadServiceManifests() error
}

// DBResolver resolves saved database credentials and persists/creates databases across modules.
type DBResolver interface {
	ResolveDBConnection(id string) (store.DBConnection, string, error)
	EnsureDatabase(conn store.DBConnection, password, dbName string) error
	PersistDBConnection(conn store.DBConnection, password string) (store.DBConnection, error)
}

// RuntimeProvider exposes discovered PHP/runtime directories and switching operations.
type RuntimeProvider interface {
	PHPVersions() []phpmgr.PHPVersion
	BinDirs() []string
	BinPaths() []string
	RefreshRuntimes()
	SelectPHP(version string) error
}

// ModuleManifest is the backend single source of truth describing a feature module.
type ModuleManifest struct {
	ID             string `json:"id"`
	Label          string `json:"label"`
	Description    string `json:"description"`
	Icon           string `json:"icon"`
	Order          int    `json:"order"`
	DefaultEnabled bool   `json:"defaultEnabled"`
	PinnedBottom   bool   `json:"pinnedBottom,omitempty"`
	KeepAlive      bool   `json:"keepAlive,omitempty"`
	Required       bool   `json:"required,omitempty"`
}

// Module is the minimal contract implemented by every pluggable dev0 backend module.
type Module interface {
	Manifest() ModuleManifest
	Init(deps Deps) error
	Close() error
}

// Migrator lets a module declare its own versioned SQLite DDL scoped to its module ID.
type Migrator interface {
	Migrations() []store.Migration
}

// Starter lets a module launch background work tied to a per-module cancellable context.
type Starter interface {
	Start(ctx context.Context)
}

// Bootstrapper contributes initial data to BootstrapPayload.ModuleData[id].
type Bootstrapper interface {
	Bootstrap(ctx context.Context) any
}

// ProfileSection lets a module participate in plain and encrypted profile export/import.
// Modules contributing multiple legacy JSON keys implement ProfileBundleContributor instead.
type ProfileSection interface {
	ProfileKey() string
	ExportProfile() (any, error)
	ImportProfile(raw json.RawMessage) error
}

// ProfileBundleContributor allows a module to export/import multiple top-level bundle keys
// while preserving backward compatibility with existing encrypted profile bundles.
type ProfileBundleContributor interface {
	ExportProfileSections() (map[string]any, error)
	ImportProfileSections(sections map[string]json.RawMessage) error
}

// CLICommand describes one `--cli <name>` subcommand owned by a module.
type CLICommand struct {
	Name    string
	Summary string
	Run     func(args []string) (any, error)
}

// CLIProvider lets a module register `--cli` subcommands without editing main.go.
type CLIProvider interface {
	CLICommands() []CLICommand
}

// RPCBinder exposes a concrete Wails v3 service via application.NewService for static binding generation.
type RPCBinder interface {
	Service() application.Service
}

// ConfigAware notifies active modules whenever config.json is saved.
type ConfigAware interface {
	OnConfigChanged(prev, next config.Config)
}

// Deps bundles core infrastructure and narrow cross-module callbacks supplied to modules.
type Deps struct {
	Ctx                   func() context.Context
	StopCtx               context.Context
	Paths                 config.Paths
	Config                func() config.Config
	SaveConfig            func(config.Config) (config.Config, error)
	DB                    *store.DB
	Secrets               store.SecretStore
	Log                   func(source, level, message string)
	EventsEmit            func(event string, data ...any)
	Notify                func(category, title, body string)
	OnServiceStateChanged func()
	OnMCPToolsChanged     func()
	OnMCPResourceUpdated  func(uri string)
	ResolveConn           func(id string) (store.DBConnection, string, error)
	DialSSH               func(ctx context.Context, hostID, network, addr string) (net.Conn, error)
	ListSites             func() []vhosts.Site
	ListPHPVersions       func() []phpmgr.PHPVersion
	ListServiceStatuses   func() []services.ServiceStatus
	RuntimeBinDirs        func() []string
	RuntimeBinPaths       func() []string
	SetServiceBinary      func(id, binPath string) error
	SetServicePort        func(id string, port int) error
	ReloadManifests       func() error
	ScanRuntimes          func()
	CreateDatabase        func(conn store.DBConnection, password, dbName string) error
	SaveDBConnection      func(conn store.DBConnection, password string) (store.DBConnection, error)
	SwitchActivePHP       func(version string) error
	Host                  *ModuleHost
	Bus                   *EventBus
	InProcess             bool
}

var (
	_ ConfigStore       = (*Deps)(nil)
	_ SiteReader        = (*Deps)(nil)
	_ ServiceController = (*Deps)(nil)
	_ DBResolver        = (*Deps)(nil)
	_ RuntimeProvider   = (*Deps)(nil)
)

// GetConfig returns the current configuration snapshot, or zero value if unset.
func (d *Deps) GetConfig() config.Config {
	if d == nil || d.Config == nil {
		return config.Config{}
	}
	return d.Config()
}

// UpdateConfig validates and persists cfg through the configured SaveConfig callback.
func (d *Deps) UpdateConfig(cfg config.Config) (config.Config, error) {
	if d == nil || d.SaveConfig == nil {
		return config.Config{}, depUnavailableError("SaveConfig")
	}
	return d.SaveConfig(cfg)
}

// ConfigPaths returns resolved application paths.
func (d *Deps) ConfigPaths() config.Paths {
	if d == nil {
		return config.Paths{}
	}
	return d.Paths
}

// Sites returns discovered local sites, or nil if site discovery is unavailable.
func (d *Deps) Sites() []vhosts.Site {
	if d == nil || d.ListSites == nil {
		return nil
	}
	return d.ListSites()
}

// ServiceStatuses returns current managed service statuses, or nil if unavailable.
func (d *Deps) ServiceStatuses() []services.ServiceStatus {
	if d == nil || d.ListServiceStatuses == nil {
		return nil
	}
	return d.ListServiceStatuses()
}

// NotifyServiceStateChanged invokes the service-state change hook if configured.
func (d *Deps) NotifyServiceStateChanged() {
	if d == nil || d.OnServiceStateChanged == nil {
		return
	}
	d.OnServiceStateChanged()
}

// OverrideServiceBinary updates a managed service binary override.
func (d *Deps) OverrideServiceBinary(id, binPath string) error {
	if d == nil || d.SetServiceBinary == nil {
		return depUnavailableError("SetServiceBinary")
	}
	return d.SetServiceBinary(id, binPath)
}

// OverrideServicePort updates a managed service port override.
func (d *Deps) OverrideServicePort(id string, port int) error {
	if d == nil || d.SetServicePort == nil {
		return depUnavailableError("SetServicePort")
	}
	return d.SetServicePort(id, port)
}

// ReloadServiceManifests reloads declarative service manifests from disk.
func (d *Deps) ReloadServiceManifests() error {
	if d == nil || d.ReloadManifests == nil {
		return depUnavailableError("ReloadManifests")
	}
	return d.ReloadManifests()
}

// ResolveDBConnection looks up a saved database connection and its secret password.
func (d *Deps) ResolveDBConnection(id string) (store.DBConnection, string, error) {
	if d == nil || d.ResolveConn == nil {
		return store.DBConnection{}, "", depUnavailableError("ResolveConn")
	}
	return d.ResolveConn(id)
}

// EnsureDatabase creates a database using the provided connection profile.
func (d *Deps) EnsureDatabase(conn store.DBConnection, password, dbName string) error {
	if d == nil || d.CreateDatabase == nil {
		return depUnavailableError("CreateDatabase")
	}
	return d.CreateDatabase(conn, password, dbName)
}

// PersistDBConnection saves a database connection profile and optional password secret.
func (d *Deps) PersistDBConnection(conn store.DBConnection, password string) (store.DBConnection, error) {
	if d == nil || d.SaveDBConnection == nil {
		return store.DBConnection{}, depUnavailableError("SaveDBConnection")
	}
	return d.SaveDBConnection(conn, password)
}

// PHPVersions returns discovered PHP installations, or nil if unavailable.
func (d *Deps) PHPVersions() []phpmgr.PHPVersion {
	if d == nil || d.ListPHPVersions == nil {
		return nil
	}
	return d.ListPHPVersions()
}

// BinDirs returns managed runtime binary directories, or nil if unavailable.
func (d *Deps) BinDirs() []string {
	if d == nil || d.RuntimeBinDirs == nil {
		return nil
	}
	return d.RuntimeBinDirs()
}

// BinPaths returns managed runtime executable paths, or nil if unavailable.
func (d *Deps) BinPaths() []string {
	if d == nil || d.RuntimeBinPaths == nil {
		return nil
	}
	return d.RuntimeBinPaths()
}

// RefreshRuntimes triggers a runtime rescan if configured.
func (d *Deps) RefreshRuntimes() {
	if d == nil || d.ScanRuntimes == nil {
		return
	}
	d.ScanRuntimes()
}

// SelectPHP switches the active PHP version through SwitchActivePHP.
func (d *Deps) SelectPHP(version string) error {
	if d == nil || d.SwitchActivePHP == nil {
		return depUnavailableError("SwitchActivePHP")
	}
	return d.SwitchActivePHP(version)
}
