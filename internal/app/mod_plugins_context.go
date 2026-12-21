package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/plugins"
	"github.com/dev0hq/dev0/internal/store"
)

const (
	maxPluginContextSites    = 200
	maxPluginContextServices = 200
	defaultPluginContextLogs = 50
	maxPluginContextLogs     = 200
)

// PluginSiteSnapshot is a redacted site summary delivered only to plugins granted read:sites.
type PluginSiteSnapshot struct {
	Name       string   `json:"name"`
	Domain     string   `json:"domain"`
	Path       string   `json:"path"`
	Runtime    string   `json:"runtime,omitempty"`
	TLSEnabled bool     `json:"tlsEnabled,omitempty"`
	Aliases    []string `json:"aliases,omitempty"`
}

// PluginServiceSnapshot is a redacted service summary delivered only to plugins granted read:services.
type PluginServiceSnapshot struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Running bool   `json:"running"`
	Port    int    `json:"port,omitempty"`
	PID     int    `json:"pid,omitempty"`
	Health  string `json:"health,omitempty"`
}

// PluginLogSnapshot is a redacted log entry delivered only to plugins granted read:logs.
type PluginLogSnapshot struct {
	TS      string `json:"ts,omitempty"`
	Source  string `json:"source"`
	Level   string `json:"level"`
	Message string `json:"message"`
}

// PluginHostContextSnapshot carries strictly scoped, secret-redacted host context for a plugin.
// Only fields whose corresponding read:* capability was explicitly approved are populated.
type PluginHostContextSnapshot struct {
	PluginID    string                  `json:"pluginId"`
	Granted     []string                `json:"granted"`
	Sites       []PluginSiteSnapshot    `json:"sites,omitempty"`
	Services    []PluginServiceSnapshot `json:"services,omitempty"`
	Logs        []PluginLogSnapshot     `json:"logs,omitempty"`
	GeneratedAt string                  `json:"generatedAt"`
}

// PacksReloadEvent is published on the EventBus whenever Tier A packs are reloaded or changed.
type PacksReloadEvent struct {
	PackCount            int                     `json:"packCount"`
	ServiceManifestCount int                     `json:"serviceManifestCount"`
	HTTPTemplateCount    int                     `json:"httpTemplateCount"`
	Errors               []plugins.PackLoadError `json:"errors,omitempty"`
}

func hasAnyReadCapability(caps []string) bool {
	return slices.Contains(caps, plugins.CapReadSites) ||
		slices.Contains(caps, plugins.CapReadServices) ||
		slices.Contains(caps, plugins.CapReadLogs)
}

func buildPluginContextSnapshot(deps Deps, plugin plugins.DiscoveredPlugin, logLimit int) PluginHostContextSnapshot {
	if logLimit <= 0 {
		logLimit = defaultPluginContextLogs
	}
	if logLimit > maxPluginContextLogs {
		logLimit = maxPluginContextLogs
	}
	caps := plugin.Manifest.Capabilities
	snap := PluginHostContextSnapshot{
		PluginID:    plugin.Manifest.ID,
		Granted:     []string{},
		GeneratedAt: time.Now().UTC().Format(time.RFC3339),
	}

	if slices.Contains(caps, plugins.CapReadSites) {
		snap.Granted = append(snap.Granted, plugins.CapReadSites)
		sites := make([]PluginSiteSnapshot, 0)
		if deps.ListSites != nil {
			discovered := deps.ListSites()
			if len(discovered) > maxPluginContextSites {
				discovered = discovered[:maxPluginContextSites]
			}
			for _, s := range discovered {
				aliases := make([]string, 0, len(s.Aliases))
				for _, a := range s.Aliases {
					aliases = append(aliases, store.Redact(a))
				}
				sites = append(sites, PluginSiteSnapshot{
					Name:       store.Redact(s.Name),
					Domain:     store.Redact(s.Domain),
					Path:       store.Redact(s.Path),
					Runtime:    s.Runtime,
					TLSEnabled: s.TLSEnabled,
					Aliases:    aliases,
				})
			}
		}
		snap.Sites = sites
	}

	if slices.Contains(caps, plugins.CapReadServices) {
		snap.Granted = append(snap.Granted, plugins.CapReadServices)
		svcs := make([]PluginServiceSnapshot, 0)
		if deps.ListServiceStatuses != nil {
			statuses := deps.ListServiceStatuses()
			if len(statuses) > maxPluginContextServices {
				statuses = statuses[:maxPluginContextServices]
			}
			for _, st := range statuses {
				health := ""
				if st.Healthy != nil {
					if *st.Healthy {
						health = "healthy"
					} else {
						health = "unhealthy"
					}
				}
				svcs = append(svcs, PluginServiceSnapshot{
					ID:      store.Redact(st.ID),
					Name:    store.Redact(st.Name),
					Running: strings.EqualFold(st.Status, "running"),
					Port:    st.ActivePort,
					PID:     st.PID,
					Health:  health,
				})
			}
		}
		snap.Services = svcs
	}

	if slices.Contains(caps, plugins.CapReadLogs) {
		snap.Granted = append(snap.Granted, plugins.CapReadLogs)
		logItems := make([]PluginLogSnapshot, 0)
		if deps.Host != nil {
			if modAny, ok := deps.Host.Get("logs"); ok {
				if lm, ok := modAny.(*LogsModule); ok && lm.buf != nil {
					entries := lm.buf.Query("all", "all", "", logLimit)
					for _, e := range entries {
						logItems = append(logItems, PluginLogSnapshot{
							TS:      e.TS,
							Source:  store.Redact(e.Source),
							Level:   e.Level,
							Message: store.Redact(e.Message),
						})
					}
				}
			}
		}
		snap.Logs = logItems
	}

	return snap
}

func (m *PluginsModule) pushContextAsync(deps Deps, sup *plugins.Supervisor, plugin plugins.DiscoveredPlugin) {
	if sup == nil || !hasAnyReadCapability(plugin.Manifest.Capabilities) {
		return
	}
	snap := buildPluginContextSnapshot(deps, plugin, defaultPluginContextLogs)
	go func() {
		ctx, cancel := context.WithTimeout(nonNilContext(deps.StopCtx), 5*time.Second)
		defer cancel()
		_, _ = sup.Call(ctx, plugin.Manifest.ID, "context.update", snap)
	}()
}

// GetPluginContextSnapshot builds a scoped, redacted host context snapshot strictly matching
// the approved read:sites / read:services / read:logs capabilities of pluginID.
func (api *PluginsAPI) GetPluginContextSnapshot(pluginID string) (PluginHostContextSnapshot, error) {
	deps, _, err := api.m.state()
	if err != nil {
		return PluginHostContextSnapshot{}, err
	}
	plugin, err := findDiscoveredPlugin(deps.Paths.BaseDir, pluginID)
	if err != nil {
		return PluginHostContextSnapshot{}, err
	}
	if err := checkPluginApproved(deps.DB, plugin); err != nil {
		return PluginHostContextSnapshot{}, err
	}
	if !hasAnyReadCapability(plugin.Manifest.Capabilities) {
		return PluginHostContextSnapshot{}, fmt.Errorf("%w: plugin %q has no granted read:* capability", ErrPluginCapabilityDenied, plugin.Manifest.ID)
	}
	return buildPluginContextSnapshot(deps, plugin, defaultPluginContextLogs), nil
}

// PushPluginContext delivers a fresh scoped, redacted host context snapshot via context.update
// to a running approved plugin granted at least one read:* capability.
func (api *PluginsAPI) PushPluginContext(pluginID string) (PluginHostContextSnapshot, error) {
	deps, sup, err := api.m.state()
	if err != nil {
		return PluginHostContextSnapshot{}, err
	}
	plugin, err := findDiscoveredPlugin(deps.Paths.BaseDir, pluginID)
	if err != nil {
		return PluginHostContextSnapshot{}, err
	}
	if err := checkPluginApproved(deps.DB, plugin); err != nil {
		return PluginHostContextSnapshot{}, err
	}
	if !hasAnyReadCapability(plugin.Manifest.Capabilities) {
		return PluginHostContextSnapshot{}, fmt.Errorf("%w: plugin %q has no granted read:* capability", ErrPluginCapabilityDenied, plugin.Manifest.ID)
	}
	if sup == nil {
		return PluginHostContextSnapshot{}, fmt.Errorf("plugin supervisor unavailable")
	}
	snap := buildPluginContextSnapshot(deps, plugin, defaultPluginContextLogs)
	ctx, cancel := context.WithTimeout(nonNilContext(deps.StopCtx), plugins.DefaultRPCTimeout)
	defer cancel()
	if _, err := sup.Call(ctx, plugin.Manifest.ID, "context.update", snap); err != nil {
		return PluginHostContextSnapshot{}, err
	}
	return snap, nil
}

// ListPacksDetailed returns all valid Tier A packs alongside any per-file parse errors.
func (api *PluginsAPI) ListPacksDetailed() (plugins.PacksLoadResult, error) {
	deps, _, err := api.m.state()
	if err != nil {
		return plugins.PacksLoadResult{}, err
	}
	return plugins.LoadPacksDetailed(deps.Paths.BaseDir)
}

// ReloadPacks reloads Tier A packs, surfaces per-file parse errors, and notifies
// ServicesModule and HTTPModule via ReloadManifests and EventBus events.
func (api *PluginsAPI) ReloadPacks() (plugins.PacksLoadResult, error) {
	deps, _, err := api.m.state()
	if err != nil {
		return plugins.PacksLoadResult{}, err
	}
	res, err := plugins.LoadPacksDetailed(deps.Paths.BaseDir)
	if err != nil {
		return plugins.PacksLoadResult{}, err
	}
	notifyPacksReloaded(deps, res)
	return res, nil
}

func notifyPacksReloaded(deps Deps, res plugins.PacksLoadResult) {
	svcCount := 0
	httpCount := 0
	for _, p := range res.Packs {
		svcCount += len(p.ServiceManifests)
		httpCount += len(p.HTTPTemplates)
	}
	if deps.ReloadManifests != nil {
		if err := deps.ReloadManifests(); err != nil && deps.Log != nil {
			deps.Log("plugins", "warn", fmt.Sprintf("reload service manifests after pack change: %v", err))
		}
	}
	ev := PacksReloadEvent{
		PackCount:            len(res.Packs),
		ServiceManifestCount: svcCount,
		HTTPTemplateCount:    httpCount,
		Errors:               res.Errors,
	}
	Publish(deps.Bus, "plugins:packs-reloaded", ev)
	Publish(deps.Bus, "http:packs-reloaded", ev)
	if deps.EventsEmit != nil {
		deps.EventsEmit("plugins:packs-reloaded", ev)
	}
}

func (m *PluginsModule) runPluginsCLI(args []string) (any, error) {
	sub := "list"
	if len(args) > 0 && strings.TrimSpace(args[0]) != "" {
		sub = strings.ToLower(strings.TrimSpace(args[0]))
	}
	switch sub {
	case "list":
		return m.api.ListPlugins()
	case "packs":
		return m.api.ListPacksDetailed()
	case "verify":
		target := ""
		if len(args) > 1 {
			target = strings.TrimSpace(args[1])
		}
		return m.api.verifyPlugins(target)
	case "start":
		if len(args) < 2 {
			return nil, errors.New("usage: dev0 --cli plugins start <id>")
		}
		return m.api.StartPlugin(args[1])
	case "stop":
		if len(args) < 2 {
			return nil, errors.New("usage: dev0 --cli plugins stop <id>")
		}
		if err := m.api.StopPlugin(args[1]); err != nil {
			return nil, err
		}
		return map[string]any{"stopped": true, "id": strings.TrimSpace(args[1])}, nil
	case "approve":
		if len(args) < 2 {
			return nil, errors.New("usage: dev0 --cli plugins approve <id> --sha256 <hex>")
		}
		id := strings.TrimSpace(args[1])
		expectedSHA := ""
		for i := 2; i < len(args); i++ {
			a := strings.TrimSpace(args[i])
			if a == "--sha256" && i+1 < len(args) {
				expectedSHA = strings.TrimSpace(args[i+1])
				i++
			} else if strings.HasPrefix(a, "--sha256=") {
				expectedSHA = strings.TrimSpace(strings.TrimPrefix(a, "--sha256="))
			}
		}
		if expectedSHA == "" {
			return nil, errors.New("explicit --sha256 <hex> digest is required to approve a plugin from CLI")
		}
		deps, _, err := m.state()
		if err != nil {
			return nil, err
		}
		plugin, err := findDiscoveredPlugin(deps.Paths.BaseDir, id)
		if err != nil {
			return nil, err
		}
		if !digestsEqual(expectedSHA, plugin.Manifest.SHA256) {
			return nil, fmt.Errorf("sha256 mismatch for plugin %q: provided digest does not match manifest sha256", id)
		}
		return m.api.ApprovePlugin(id)
	case "revoke":
		if len(args) < 2 {
			return nil, errors.New("usage: dev0 --cli plugins revoke <id>")
		}
		if err := m.api.RevokePlugin(args[1]); err != nil {
			return nil, err
		}
		return map[string]any{"revoked": true, "id": strings.TrimSpace(args[1])}, nil
	case "uninstall":
		if len(args) < 2 {
			return nil, errors.New("usage: dev0 --cli plugins uninstall <id> [--pack]")
		}
		id := strings.TrimSpace(args[1])
		isPack := false
		for _, a := range args[2:] {
			if strings.TrimSpace(a) == "--pack" {
				isPack = true
			}
		}
		if isPack {
			if err := m.api.UninstallPack(id); err != nil {
				return nil, err
			}
			return map[string]any{"uninstalled": true, "kind": "pack", "id": id}, nil
		}
		if err := m.api.UninstallPlugin(id); err != nil {
			return nil, err
		}
		return map[string]any{"uninstalled": true, "kind": "plugin", "id": id}, nil
	default:
		return nil, fmt.Errorf("unknown plugins subcommand %q (use list, packs, verify, start, stop, approve, revoke, or uninstall)", sub)
	}
}
