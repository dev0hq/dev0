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

func moduleDisabledError(id string) error {
	return fmt.Errorf("%w: %s", ErrModuleDisabled, id)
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
}
