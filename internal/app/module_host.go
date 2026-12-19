package app

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/registry"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// ModuleHost manages registration, migrations, lazy lifecycle, CLI dispatch, and bindings for modules.
type ModuleHost struct {
	reg        *registry.Registry[Module]
	mu         sync.RWMutex
	order      []string
	active     map[string]bool
	modCancels map[string]context.CancelFunc
	started    bool
	baseCtx    context.Context
	deps       Deps
}

// NewModuleHost constructs a ModuleHost wired with core shell dependencies.
func NewModuleHost(deps Deps) *ModuleHost {
	h := &ModuleHost{
		reg:        registry.New[Module](),
		active:     make(map[string]bool),
		modCancels: make(map[string]context.CancelFunc),
		deps:       deps,
	}
	h.deps.Host = h
	return h
}

// SetDeps replaces the host dependency bundle (used once all cross-module callbacks are wired).
func (h *ModuleHost) SetDeps(deps Deps) {
	h.mu.Lock()
	deps.Host = h
	h.deps = deps
	h.mu.Unlock()
}

// Register adds a module to the host, rejecting empty or duplicate IDs.
func (h *ModuleHost) Register(m Module) error {
	if m == nil {
		return fmt.Errorf("cannot register nil module")
	}
	man := m.Manifest()
	id := strings.TrimSpace(strings.ToLower(man.ID))
	if id == "" {
		return fmt.Errorf("module manifest ID cannot be empty")
	}
	if _, exists := h.reg.Get(id); exists {
		return fmt.Errorf("duplicate module ID %q", id)
	}
	if err := h.reg.Register(id, m); err != nil {
		return err
	}
	h.mu.Lock()
	h.order = append(h.order, id)
	sort.SliceStable(h.order, func(i, j int) bool {
		mi, _ := h.reg.Get(h.order[i])
		mj, _ := h.reg.Get(h.order[j])
		oi, oj := mi.Manifest().Order, mj.Manifest().Order
		if oi != oj {
			return oi < oj
		}
		return mi.Manifest().ID < mj.Manifest().ID
	})
	h.mu.Unlock()
	return nil
}

// Get retrieves a registered module by ID.
func (h *ModuleHost) Get(id string) (Module, bool) {
	return h.reg.Get(strings.TrimSpace(strings.ToLower(id)))
}

// IsActive reports whether a module is currently initialized and enabled.
func (h *ModuleHost) IsActive(id string) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.active[strings.TrimSpace(strings.ToLower(id))]
}

// Manifests returns all registered module manifests in display order.
func (h *ModuleHost) Manifests() []ModuleManifest {
	h.mu.RLock()
	ids := append([]string(nil), h.order...)
	h.mu.RUnlock()
	out := make([]ModuleManifest, 0, len(ids))
	for _, id := range ids {
		if m, ok := h.reg.Get(id); ok {
			out = append(out, m.Manifest())
		}
	}
	return out
}

// DefaultEnabledIDs returns IDs marked DefaultEnabled or Required in order.
func (h *ModuleHost) DefaultEnabledIDs() []string {
	var out []string
	for _, man := range h.Manifests() {
		if man.DefaultEnabled || man.Required {
			out = append(out, man.ID)
		}
	}
	return out
}

func (h *ModuleHost) enabledSet(enabled []string) map[string]bool {
	set := make(map[string]bool, len(enabled)+1)
	if len(enabled) == 0 {
		for _, id := range h.DefaultEnabledIDs() {
			set[id] = true
		}
	} else {
		for _, raw := range enabled {
			if id := strings.TrimSpace(strings.ToLower(raw)); id != "" {
				set[id] = true
			}
		}
	}
	for _, man := range h.Manifests() {
		if man.Required {
			set[man.ID] = true
		}
	}
	return set
}

func (h *ModuleHost) enabledSetForConfig(cfg config.Config) map[string]bool {
	if cfg.DisabledModules != nil {
		disabled := make(map[string]bool, len(cfg.DisabledModules))
		for _, raw := range cfg.DisabledModules {
			if id := strings.TrimSpace(strings.ToLower(raw)); id != "" {
				disabled[id] = true
			}
		}
		set := make(map[string]bool)
		for _, man := range h.Manifests() {
			if man.Required || (man.DefaultEnabled && !disabled[man.ID]) {
				set[man.ID] = true
			}
		}
		return set
	}
	return h.enabledSet(cfg.EnabledModules)
}

// InitEnabledConfig runs module-scoped migrations and Init according to cfg (preferring DisabledModules opt-out).
func (h *ModuleHost) InitEnabledConfig(cfg config.Config) error {
	return h.initSet(h.enabledSetForConfig(cfg))
}

// InitEnabled runs module-scoped migrations and Init only for enabled/required modules.
func (h *ModuleHost) InitEnabled(enabled []string) error {
	return h.initSet(h.enabledSet(enabled))
}

func (h *ModuleHost) initSet(want map[string]bool) error {
	h.mu.RLock()
	ids := append([]string(nil), h.order...)
	deps := h.deps
	h.mu.RUnlock()

	for _, id := range ids {
		if !want[id] || h.IsActive(id) {
			continue
		}
		m, ok := h.reg.Get(id)
		if !ok {
			continue
		}
		if err := h.activateModule(id, m, deps); err != nil {
			h.CloseAll()
			return err
		}
	}
	return nil
}

func (h *ModuleHost) activateModule(id string, m Module, deps Deps) error {
	if mig, ok := m.(Migrator); ok && deps.DB != nil {
		if list := mig.Migrations(); len(list) > 0 {
			if err := deps.DB.ApplyModuleMigrations(id, list); err != nil {
				return fmt.Errorf("migrate module %q: %w", id, err)
			}
		}
	}
	if err := m.Init(deps); err != nil {
		return fmt.Errorf("init module %q: %w", id, err)
	}
	h.mu.Lock()
	h.active[id] = true
	startNow := h.started
	baseCtx := h.baseCtx
	h.mu.Unlock()

	if startNow {
		h.startModule(id, m, baseCtx)
	}
	return nil
}

func (h *ModuleHost) startModule(id string, m Module, baseCtx context.Context) {
	st, ok := m.(Starter)
	if !ok {
		return
	}
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	ctx, cancel := context.WithCancel(baseCtx)
	h.mu.Lock()
	if prev := h.modCancels[id]; prev != nil {
		prev()
	}
	h.modCancels[id] = cancel
	h.mu.Unlock()
	st.Start(ctx)
}

func (h *ModuleHost) deactivateModule(id string, m Module) {
	h.mu.Lock()
	if !h.active[id] {
		h.mu.Unlock()
		return
	}
	delete(h.active, id)
	cancel := h.modCancels[id]
	delete(h.modCancels, id)
	h.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	_ = m.Close()
}

// StartEnabled starts background loops for all currently active Starter modules.
func (h *ModuleHost) StartEnabled(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	h.mu.Lock()
	h.started = true
	h.baseCtx = ctx
	ids := append([]string(nil), h.order...)
	h.mu.Unlock()

	for _, id := range ids {
		if !h.IsActive(id) {
			continue
		}
		if m, ok := h.reg.Get(id); ok {
			h.startModule(id, m, ctx)
		}
	}
}

// ReconcileConfig dynamically enables/disables modules using cfg (preferring DisabledModules opt-out).
func (h *ModuleHost) ReconcileConfig(cfg config.Config) error {
	return h.reconcileSet(h.enabledSetForConfig(cfg))
}

// Reconcile dynamically enables newly toggled-on modules and closes newly disabled non-required modules.
func (h *ModuleHost) Reconcile(enabled []string) error {
	return h.reconcileSet(h.enabledSet(enabled))
}

func (h *ModuleHost) reconcileSet(want map[string]bool) error {
	h.mu.RLock()
	ids := append([]string(nil), h.order...)
	deps := h.deps
	h.mu.RUnlock()

	// Disable in reverse order first.
	for i := len(ids) - 1; i >= 0; i-- {
		id := ids[i]
		if want[id] || !h.IsActive(id) {
			continue
		}
		if m, ok := h.reg.Get(id); ok {
			h.deactivateModule(id, m)
		}
	}
	// Enable newly active modules in order.
	var firstErr error
	for _, id := range ids {
		if !want[id] || h.IsActive(id) {
			continue
		}
		if m, ok := h.reg.Get(id); ok {
			if err := h.activateModule(id, m, deps); err != nil && firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
}

// NotifyConfigChanged notifies active ConfigAware modules after config.json is saved.
func (h *ModuleHost) NotifyConfigChanged(prev, next config.Config) {
	h.mu.RLock()
	ids := append([]string(nil), h.order...)
	h.mu.RUnlock()
	for _, id := range ids {
		if !h.IsActive(id) {
			continue
		}
		if m, ok := h.reg.Get(id); ok {
			if ca, ok := m.(ConfigAware); ok {
				ca.OnConfigChanged(prev, next)
			}
		}
	}
}

// BootstrapEnabled collects initial payloads from all active Bootstrapper modules concurrently.
func (h *ModuleHost) BootstrapEnabled(ctx context.Context) map[string]any {
	h.mu.RLock()
	ids := append([]string(nil), h.order...)
	h.mu.RUnlock()

	type activeBoot struct {
		id string
		b  Bootstrapper
	}
	targets := make([]activeBoot, 0, len(ids))
	for _, id := range ids {
		if !h.IsActive(id) {
			continue
		}
		if m, ok := h.reg.Get(id); ok {
			if b, ok := m.(Bootstrapper); ok {
				targets = append(targets, activeBoot{id: id, b: b})
			}
		}
	}
	out := make(map[string]any, len(targets))
	if len(targets) == 0 {
		return out
	}
	results := make([]any, len(targets))
	var wg sync.WaitGroup
	wg.Add(len(targets))
	for i, t := range targets {
		go func(idx int, b Bootstrapper) {
			defer wg.Done()
			results[idx] = b.Bootstrap(ctx)
		}(i, t.b)
	}
	wg.Wait()
	for i, t := range targets {
		if results[i] != nil {
			out[t.id] = results[i]
		}
	}
	return out
}

// ExportProfileSections aggregates secret-free profile data from all active profile contributors.
func (h *ModuleHost) ExportProfileSections() (map[string]any, error) {
	h.mu.RLock()
	ids := append([]string(nil), h.order...)
	h.mu.RUnlock()
	out := make(map[string]any)
	for _, id := range ids {
		if !h.IsActive(id) {
			continue
		}
		m, ok := h.reg.Get(id)
		if !ok {
			continue
		}
		if multi, ok := m.(ProfileBundleContributor); ok {
			sections, err := multi.ExportProfileSections()
			if err != nil {
				return nil, fmt.Errorf("export %s profile: %w", id, err)
			}
			for k, v := range sections {
				out[k] = v
			}
		} else if single, ok := m.(ProfileSection); ok {
			val, err := single.ExportProfile()
			if err != nil {
				return nil, fmt.Errorf("export %s profile: %w", id, err)
			}
			out[single.ProfileKey()] = val
		}
	}
	return out, nil
}

// ImportProfileSections restores profile sections into matching active modules, ignoring unknown keys.
func (h *ModuleHost) ImportProfileSections(sections map[string]json.RawMessage) error {
	if len(sections) == 0 {
		return nil
	}
	h.mu.RLock()
	ids := append([]string(nil), h.order...)
	h.mu.RUnlock()
	for _, id := range ids {
		if !h.IsActive(id) {
			continue
		}
		m, ok := h.reg.Get(id)
		if !ok {
			continue
		}
		if multi, ok := m.(ProfileBundleContributor); ok {
			if err := multi.ImportProfileSections(sections); err != nil {
				return fmt.Errorf("import %s profile: %w", id, err)
			}
		} else if single, ok := m.(ProfileSection); ok {
			if raw, exists := sections[single.ProfileKey()]; exists && len(raw) > 0 {
				if err := single.ImportProfile(raw); err != nil {
					return fmt.Errorf("import %s profile: %w", id, err)
				}
			}
		}
	}
	return nil
}

// Services returns all registered Wails v3 services for binding generation.
// All services are registered regardless of EnabledModules so bindings remain deterministic.
func (h *ModuleHost) Services() []application.Service {
	h.mu.RLock()
	ids := append([]string(nil), h.order...)
	h.mu.RUnlock()
	var out []application.Service
	for _, id := range ids {
		if m, ok := h.reg.Get(id); ok {
			if b, ok := m.(RPCBinder); ok {
				out = append(out, b.Service())
			}
		}
	}
	return out
}

// CLICommands returns all registered CLI subcommands across modules.
func (h *ModuleHost) CLICommands() []CLICommand {
	h.mu.RLock()
	ids := append([]string(nil), h.order...)
	h.mu.RUnlock()
	var out []CLICommand
	for _, id := range ids {
		if m, ok := h.reg.Get(id); ok {
			if cp, ok := m.(CLIProvider); ok {
				out = append(out, cp.CLICommands()...)
			}
		}
	}
	return out
}

// RunCLI executes the named CLI command if registered by a module.
func (h *ModuleHost) RunCLI(name string, args []string) (any, bool, error) {
	target := strings.TrimSpace(strings.ToLower(name))
	for _, cmd := range h.CLICommands() {
		if strings.EqualFold(cmd.Name, target) {
			res, err := cmd.Run(args)
			return res, true, err
		}
	}
	return nil, false, nil
}

// CloseAll shuts down all active modules in reverse registration order.
func (h *ModuleHost) CloseAll() {
	h.mu.RLock()
	ids := append([]string(nil), h.order...)
	h.mu.RUnlock()
	for i := len(ids) - 1; i >= 0; i-- {
		id := ids[i]
		if m, ok := h.reg.Get(id); ok {
			h.deactivateModule(id, m)
		}
	}
}
