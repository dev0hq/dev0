package app

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/logs"
	"github.com/dev0hq/dev0/internal/plugins"
	"github.com/dev0hq/dev0/internal/store"
)

const methodUITabsList = "ui.tabs.list"

// PluginTabInfo pairs a validated Protocol v4 PluginTabSpec with its owning plugin metadata.
type PluginTabInfo struct {
	PluginID   string `json:"pluginId"`
	PluginName string `json:"pluginName"`
	plugins.PluginTabSpec
}

// PluginMCPToolInfo pairs a validated Protocol v4 PluginMCPToolSpec with its owning plugin metadata.
type PluginMCPToolInfo struct {
	PluginID   string `json:"pluginId"`
	PluginName string `json:"pluginName"`
	plugins.PluginMCPToolSpec
}

var pluginMCPWriteApprovers sync.Map

// setPluginMCPWriteApprover installs an explicit interactive-write approval callback for unit tests.
func setPluginMCPWriteApprover(m *PluginsModule, fn func(tool string, args json.RawMessage) error) {
	if fn == nil {
		pluginMCPWriteApprovers.Delete(m)
		return
	}
	pluginMCPWriteApprovers.Store(m, fn)
}

func lookupOwningAppForDeps(deps Deps) *App {
	if deps.Host == nil {
		return nil
	}
	mcpHubRegistryMu.Lock()
	defer mcpHubRegistryMu.Unlock()
	for a := range mcpHubRegistry {
		if a != nil && a.host == deps.Host {
			return a
		}
	}
	return nil
}

func recordPluginMCPAudit(deps Deps, tool, mode, status, summary string) {
	cleanTool := store.Redact(strings.TrimSpace(tool))
	cleanMode := strings.TrimSpace(mode)
	if cleanMode == "" {
		cleanMode = MCPModeReadOnly
	}
	cleanStatus := strings.TrimSpace(status)
	cleanSummary := truncateMCPSummary(store.Redact(strings.TrimSpace(summary)))

	if owner := lookupOwningAppForDeps(deps); owner != nil {
		owner.recordMCPAudit(cleanTool, cleanMode, cleanStatus, cleanSummary)
		return
	}
	if deps.DB == nil || deps.DB.SQL() == nil {
		return
	}
	entry := MCPAuditEntry{
		ID:      fmt.Sprintf("paud-%d", time.Now().UnixNano()),
		Time:    time.Now().UTC().Format(time.RFC3339),
		Tool:    cleanTool,
		Mode:    cleanMode,
		Status:  cleanStatus,
		Summary: cleanSummary,
	}
	_ = persistMCPAuditEntrySQL(deps.DB, entry)
}

// ListPluginTabs queries all running, approved Protocol v4 plugins holding `ui:tab`
// via `ui.tabs.list` and returns validated tab descriptors in deterministic order.
func (api *PluginsAPI) ListPluginTabs() ([]PluginTabInfo, error) {
	deps, sup, err := api.m.state()
	if err != nil {
		return nil, err
	}
	if sup == nil {
		return []PluginTabInfo{}, nil
	}
	discovered, err := plugins.DiscoverPlugins(deps.Paths.BaseDir)
	if err != nil {
		return nil, err
	}
	out := make([]PluginTabInfo, 0)
	for _, p := range discovered {
		if !slices.Contains(p.Manifest.Capabilities, plugins.CapUITab) {
			continue
		}
		if err := checkPluginApproved(deps.DB, p); err != nil {
			continue
		}
		st, ok := sup.Status(p.Manifest.ID)
		if !ok || st.State != plugins.StateRunning {
			continue
		}
		ctx, cancel := context.WithTimeout(nonNilContext(deps.StopCtx), plugins.DefaultRPCTimeout)
		raw, callErr := sup.Call(ctx, p.Manifest.ID, methodUITabsList, nil)
		cancel()
		if callErr != nil {
			continue
		}
		var res struct {
			Tabs []plugins.PluginTabSpec `json:"tabs"`
		}
		if json.Unmarshal(raw, &res) != nil {
			continue
		}
		for _, tab := range res.Tabs {
			if plugins.ValidateTabCapability(p.Manifest.Capabilities, tab) != nil {
				continue
			}
			out = append(out, PluginTabInfo{
				PluginID:      p.Manifest.ID,
				PluginName:    p.Manifest.Name,
				PluginTabSpec: tab,
			})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Order != out[j].Order {
			return out[i].Order < out[j].Order
		}
		if out[i].PluginID != out[j].PluginID {
			return out[i].PluginID < out[j].PluginID
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// FormatSQLWithPlugin invokes `formatter.sql` on an approved running v4 plugin holding `formatter:sql`.
func (api *PluginsAPI) FormatSQLWithPlugin(pluginID, sqlText string) (string, error) {
	deps, sup, err := api.m.state()
	if err != nil {
		return "", err
	}
	plugin, err := requireApprovedPluginCapability(deps, pluginID, plugins.CapFormatterSQL)
	if err != nil {
		return "", err
	}
	if sup == nil {
		return "", fmt.Errorf("plugin supervisor unavailable")
	}
	ctx, cancel := context.WithTimeout(nonNilContext(deps.StopCtx), plugins.DefaultRPCTimeout)
	defer cancel()
	return sup.FormatSQLViaPlugin(ctx, plugin.Manifest.ID, sqlText)
}

// FormatRedisWithPlugin invokes `formatter.redis` on an approved running v4 plugin holding `formatter:redis`.
func (api *PluginsAPI) FormatRedisWithPlugin(pluginID, value string) (string, error) {
	deps, sup, err := api.m.state()
	if err != nil {
		return "", err
	}
	plugin, err := requireApprovedPluginCapability(deps, pluginID, plugins.CapFormatterRedis)
	if err != nil {
		return "", err
	}
	if sup == nil {
		return "", fmt.Errorf("plugin supervisor unavailable")
	}
	ctx, cancel := context.WithTimeout(nonNilContext(deps.StopCtx), plugins.DefaultRPCTimeout)
	defer cancel()
	return sup.FormatRedisViaPlugin(ctx, plugin.Manifest.ID, value)
}

// ListPluginMCPTools lists validated MCP tools exposed by a specific approved v4 plugin,
// or across all running approved plugins holding `mcp:tool` when pluginID is empty.
func (api *PluginsAPI) ListPluginMCPTools(pluginID string) ([]PluginMCPToolInfo, error) {
	deps, sup, err := api.m.state()
	if err != nil {
		return nil, err
	}
	if sup == nil {
		return []PluginMCPToolInfo{}, nil
	}
	trimmed := strings.TrimSpace(pluginID)
	if trimmed != "" {
		plugin, err := requireApprovedPluginCapability(deps, trimmed, plugins.CapMCPTool)
		if err != nil {
			return nil, err
		}
		ctx, cancel := context.WithTimeout(nonNilContext(deps.StopCtx), plugins.DefaultRPCTimeout)
		defer cancel()
		tools, err := sup.ListMCPToolsViaPlugin(ctx, plugin.Manifest.ID)
		if err != nil {
			return nil, err
		}
		out := make([]PluginMCPToolInfo, 0, len(tools))
		for _, t := range tools {
			out = append(out, PluginMCPToolInfo{
				PluginID:          plugin.Manifest.ID,
				PluginName:        plugin.Manifest.Name,
				PluginMCPToolSpec: t,
			})
		}
		return out, nil
	}

	discovered, err := plugins.DiscoverPlugins(deps.Paths.BaseDir)
	if err != nil {
		return nil, err
	}
	out := make([]PluginMCPToolInfo, 0)
	for _, p := range discovered {
		if !slices.Contains(p.Manifest.Capabilities, plugins.CapMCPTool) {
			continue
		}
		if checkPluginApproved(deps.DB, p) != nil {
			continue
		}
		st, ok := sup.Status(p.Manifest.ID)
		if !ok || st.State != plugins.StateRunning {
			continue
		}
		ctx, cancel := context.WithTimeout(nonNilContext(deps.StopCtx), plugins.DefaultRPCTimeout)
		tools, terr := sup.ListMCPToolsViaPlugin(ctx, p.Manifest.ID)
		cancel()
		if terr != nil {
			continue
		}
		for _, t := range tools {
			out = append(out, PluginMCPToolInfo{
				PluginID:          p.Manifest.ID,
				PluginName:        p.Manifest.Name,
				PluginMCPToolSpec: t,
			})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].PluginID != out[j].PluginID {
			return out[i].PluginID < out[j].PluginID
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

// CallPluginMCPTool invokes a declared MCP tool on an approved running v4 plugin holding `mcp:tool`,
// strictly enforcing ReadOnly checks, fail-closed interactive-write human approval, and redacted
// SQLite audit ring logging.
func (api *PluginsAPI) CallPluginMCPTool(pluginID, toolName string, args map[string]any, mode string) (json.RawMessage, error) {
	deps, sup, err := api.m.state()
	if err != nil {
		return nil, err
	}
	effectiveMode, err := normalizeMCPHubMode(mode)
	if err != nil {
		return nil, err
	}
	cleanTool := strings.TrimSpace(toolName)
	plugin, err := requireApprovedPluginCapability(deps, pluginID, plugins.CapMCPTool)
	if err != nil {
		recordPluginMCPAudit(deps, fmt.Sprintf("plugin:%s:%s", strings.TrimSpace(pluginID), cleanTool), effectiveMode, "denied", err.Error())
		return nil, err
	}
	auditTool := fmt.Sprintf("plugin:%s:%s", plugin.Manifest.ID, cleanTool)
	if sup == nil {
		err := fmt.Errorf("plugin supervisor unavailable")
		recordPluginMCPAudit(deps, auditTool, effectiveMode, "error", err.Error())
		return nil, err
	}

	listCtx, listCancel := context.WithTimeout(nonNilContext(deps.StopCtx), plugins.DefaultRPCTimeout)
	tools, err := sup.ListMCPToolsViaPlugin(listCtx, plugin.Manifest.ID)
	listCancel()
	if err != nil {
		recordPluginMCPAudit(deps, auditTool, effectiveMode, "error", err.Error())
		return nil, err
	}

	var spec *plugins.PluginMCPToolSpec
	for i := range tools {
		if tools[i].Name == cleanTool {
			cp := tools[i]
			spec = &cp
			break
		}
	}
	if spec == nil {
		err := fmt.Errorf("plugin %q does not declare MCP tool %q", plugin.Manifest.ID, cleanTool)
		recordPluginMCPAudit(deps, auditTool, effectiveMode, "denied", err.Error())
		return nil, err
	}

	argsJSON, _ := json.Marshal(args)
	if len(argsJSON) == 0 || string(argsJSON) == "null" {
		argsJSON = []byte("{}")
	}

	if !spec.ReadOnly {
		if effectiveMode != MCPModeInteractiveWrite {
			err := fmt.Errorf("plugin MCP tool %q is mutating and blocked in %s mode", cleanTool, effectiveMode)
			recordPluginMCPAudit(deps, auditTool, effectiveMode, "denied", err.Error())
			return nil, err
		}
		var (
			approveErr error
			alreadyAud bool
		)
		if fnVal, ok := pluginMCPWriteApprovers.Load(api.m); ok {
			approveErr = fnVal.(func(string, json.RawMessage) error)(auditTool, argsJSON)
		} else if owner := lookupOwningAppForDeps(deps); owner != nil {
			approveErr = owner.requestMCPWriteApprovalErr(auditTool, argsJSON)
			alreadyAud = true
		} else {
			approveErr = ErrMCPNoGUIApprover
		}
		if approveErr != nil {
			if !alreadyAud {
				recordPluginMCPAudit(deps, auditTool, effectiveMode, "denied", approveErr.Error())
			}
			return nil, approveErr
		}
	}

	callCtx, callCancel := context.WithTimeout(nonNilContext(deps.StopCtx), plugins.DefaultRPCTimeout)
	res, err := sup.CallMCPToolViaPlugin(callCtx, plugin.Manifest.ID, cleanTool, args)
	callCancel()
	if err != nil {
		recordPluginMCPAudit(deps, auditTool, effectiveMode, "error", err.Error())
		return nil, err
	}
	summary := fmt.Sprintf("args=%s", store.Redact(string(argsJSON)))
	recordPluginMCPAudit(deps, auditTool, effectiveMode, "ok", summary)
	return res, nil
}

// PluginNegotiationResult reports the outcome of an explicit Protocol v10 negotiation handshake.
type PluginNegotiationResult struct {
	ID              string   `json:"id"`
	ProtocolVersion int      `json:"protocolVersion"`
	Features        []string `json:"features,omitempty"`
}

// NegotiatePlugin runs `plugin.hello` (Protocol v10 with v9/v8 fallback, rejecting v7 and lower) against a running approved plugin.
func (api *PluginsAPI) NegotiatePlugin(id string) (PluginNegotiationResult, error) {
	deps, sup, err := api.m.state()
	if err != nil {
		return PluginNegotiationResult{}, err
	}
	plugin, err := findDiscoveredPlugin(deps.Paths.BaseDir, id)
	if err != nil {
		return PluginNegotiationResult{}, err
	}
	if err := checkPluginApproved(deps.DB, plugin); err != nil {
		return PluginNegotiationResult{}, err
	}
	if sup == nil {
		return PluginNegotiationResult{}, fmt.Errorf("plugin supervisor unavailable")
	}
	ctx, cancel := context.WithTimeout(nonNilContext(deps.StopCtx), plugins.DefaultRPCTimeout)
	defer cancel()
	ver, features, err := sup.NegotiateProtocolV10(ctx, plugin.Manifest.ID)
	if err != nil {
		return PluginNegotiationResult{}, err
	}
	return PluginNegotiationResult{
		ID:              plugin.Manifest.ID,
		ProtocolVersion: ver,
		Features:        features,
	}, nil
}

func (m *PluginsModule) listRunningLogParserIDs() []string {
	deps, sup, err := m.state()
	if err != nil || sup == nil {
		return nil
	}
	discovered, err := plugins.DiscoverPlugins(deps.Paths.BaseDir)
	if err != nil {
		return nil
	}
	out := make([]string, 0)
	for _, p := range discovered {
		if !slices.Contains(p.Manifest.Capabilities, plugins.CapLogParser) {
			continue
		}
		if checkPluginApproved(deps.DB, p) != nil {
			continue
		}
		if st, ok := sup.Status(p.Manifest.ID); ok && st.State == plugins.StateRunning {
			out = append(out, p.Manifest.ID)
		}
	}
	sort.Strings(out)
	return out
}

func (m *PluginsModule) parseLogsForHost(ctx context.Context, pluginID, source string, lines []string) ([]logs.Entry, error) {
	deps, sup, err := m.state()
	if err != nil {
		return nil, err
	}
	plugin, err := requireApprovedPluginCapability(deps, pluginID, plugins.CapLogParser)
	if err != nil {
		return nil, err
	}
	if sup == nil {
		return nil, fmt.Errorf("plugin supervisor unavailable")
	}
	return logs.ParseLinesWithPluginFunc(nonNilContext(ctx), source, lines, func(callCtx context.Context, src string, bounded []string) ([]logs.Entry, error) {
		parsed, pErr := sup.ParseLogsViaPlugin(callCtx, plugin.Manifest.ID, plugins.LogParseRequest{
			Source: src,
			Lines:  bounded,
		})
		if pErr != nil {
			return nil, pErr
		}
		entries := make([]logs.Entry, len(parsed))
		for i, pl := range parsed {
			entries[i] = logs.Entry{
				TS:      pl.Timestamp,
				Source:  src,
				Level:   pl.Level,
				Message: pl.Message,
				Raw:     pl.Message,
				Fields:  pl.Fields,
			}
		}
		return entries, nil
	})
}

func (m *PluginsModule) streamDBQueryForHost(
	ctx context.Context,
	pluginID string,
	req plugins.DBQueryStreamRequest,
	onChunk func(plugins.DBQueryStreamChunk) error,
) (int, error) {
	deps, sup, err := m.state()
	if err != nil {
		return 0, err
	}
	plugin, err := requireApprovedPluginCapability(deps, pluginID, plugins.CapDBDriverStream)
	if err != nil {
		return 0, err
	}
	if sup == nil {
		return 0, fmt.Errorf("plugin supervisor unavailable")
	}
	streamID := strings.TrimSpace(req.StreamID)
	if streamID == "" {
		streamID = fmt.Sprintf("ps-%s-%d", plugin.Manifest.ID, time.Now().UnixNano())
		req.StreamID = streamID
	}
	wrappedChunk := func(chunk plugins.DBQueryStreamChunk) error {
		if deps.EventsEmit != nil {
			deps.EventsEmit("db:plugin-stream:chunk", map[string]any{
				"pluginId": plugin.Manifest.ID,
				"streamId": streamID,
				"chunk":    chunk,
			})
		}
		if onChunk != nil {
			return onChunk(chunk)
		}
		return nil
	}
	total, streamErr := sup.StreamDBQueryViaPluginV7(nonNilContext(ctx), plugin.Manifest.ID, req, wrappedChunk)
	if deps.EventsEmit != nil {
		endPayload := map[string]any{
			"pluginId":  plugin.Manifest.ID,
			"streamId":  streamID,
			"totalRows": total,
		}
		if streamErr != nil {
			endPayload["error"] = store.Redact(streamErr.Error())
		}
		deps.EventsEmit("db:plugin-stream:end", endPayload)
	}
	return total, streamErr
}
