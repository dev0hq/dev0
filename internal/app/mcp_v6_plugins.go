package app

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/dev0hq/dev0/internal/plugins"
	"github.com/dev0hq/dev0/internal/store"
)

const mcpPluginToolPrefix = "plugin:"

func formatPluginMCPToolName(pluginID, toolName string) string {
	return mcpPluginToolPrefix + strings.TrimSpace(pluginID) + ":" + strings.TrimSpace(toolName)
}

func parsePluginMCPToolName(fullName string) (pluginID, toolName string, ok bool) {
	if !strings.HasPrefix(fullName, mcpPluginToolPrefix) {
		return "", "", false
	}
	rest := strings.TrimPrefix(fullName, mcpPluginToolPrefix)
	pid, tname, found := strings.Cut(rest, ":")
	pid = strings.TrimSpace(pid)
	tname = strings.TrimSpace(tname)
	if !found || pid == "" || tname == "" || strings.Contains(tname, ":") {
		return "", "", false
	}
	return pid, tname, true
}

func (a *App) listAllMCPTools() []mcpToolSpec {
	tools := mcpTools()
	pm, err := a.requirePluginsModule()
	if err != nil {
		return tools
	}
	pluginTools, err := pm.api.ListPluginMCPTools("")
	if err != nil || len(pluginTools) == 0 {
		return tools
	}
	for _, pt := range pluginTools {
		schema := map[string]any{"type": "object", "properties": map[string]any{}}
		if len(pt.InputSchema) > 0 {
			schema = pt.InputSchema
		}
		desc := strings.TrimSpace(pt.Description)
		if desc == "" {
			desc = "Plugin-provided MCP tool."
		}
		tools = append(tools, mcpToolSpec{
			Name:        formatPluginMCPToolName(pt.PluginID, pt.Name),
			Description: fmt.Sprintf("[plugin:%s] %s", pt.PluginID, desc),
			InputSchema: schema,
			mutating:    !pt.ReadOnly,
		})
	}
	return tools
}

func (a *App) handleFederatedPluginMCPTool(id any, fullName string, rawArgs json.RawMessage, argsMap map[string]any, policy MCPPolicy) mcpResponse {
	mode := policy.normalizedMode()
	pluginID, toolName, ok := parsePluginMCPToolName(fullName)
	if !ok {
		err := fmt.Errorf("invalid federated plugin MCP tool name %q (expected plugin:<id>:<tool>)", fullName)
		a.recordMCPAudit(fullName, mode, "denied", err.Error())
		return mcpToolErrorResponse(id, err)
	}
	pm, err := a.requirePluginsModule()
	if err != nil {
		a.recordMCPAudit(fullName, mode, "error", err.Error())
		return mcpToolErrorResponse(id, err)
	}
	deps, sup, err := pm.state()
	if err != nil {
		a.recordMCPAudit(fullName, mode, "error", err.Error())
		return mcpToolErrorResponse(id, err)
	}
	plugin, err := requireApprovedPluginCapability(deps, pluginID, plugins.CapMCPTool)
	if err != nil {
		a.recordMCPAudit(fullName, mode, "denied", err.Error())
		return mcpToolErrorResponse(id, err)
	}
	if !slices.Contains(plugin.Manifest.Capabilities, plugins.CapMCPTool) || sup == nil {
		err := fmt.Errorf("plugin %q supervisor or mcp:tool capability unavailable", pluginID)
		a.recordMCPAudit(fullName, mode, "denied", err.Error())
		return mcpToolErrorResponse(id, err)
	}

	listCtx, listCancel := context.WithTimeout(nonNilContext(deps.StopCtx), plugins.DefaultRPCTimeout)
	specs, err := sup.ListMCPToolsViaPlugin(listCtx, plugin.Manifest.ID)
	listCancel()
	if err != nil {
		a.recordMCPAudit(fullName, mode, "error", err.Error())
		return mcpToolErrorResponse(id, err)
	}
	var spec *plugins.PluginMCPToolSpec
	for i := range specs {
		if specs[i].Name == toolName {
			cp := specs[i]
			spec = &cp
			break
		}
	}
	if spec == nil {
		err := fmt.Errorf("plugin %q does not declare MCP tool %q", plugin.Manifest.ID, toolName)
		a.recordMCPAudit(fullName, mode, "denied", err.Error())
		return mcpToolErrorResponse(id, err)
	}

	auditName := formatPluginMCPToolName(plugin.Manifest.ID, toolName)
	if err := policy.AllowCall(auditName, !spec.ReadOnly, rawArgs); err != nil {
		a.recordMCPAudit(auditName, mode, "denied", err.Error())
		return mcpToolErrorResponse(id, err)
	}

	callCtx, callCancel := context.WithTimeout(nonNilContext(deps.StopCtx), plugins.DefaultRPCTimeout)
	res, err := sup.CallMCPToolViaPlugin(callCtx, plugin.Manifest.ID, toolName, argsMap)
	callCancel()
	if err != nil {
		a.recordMCPAudit(auditName, mode, "error", err.Error())
		return mcpToolErrorResponse(id, err)
	}
	a.recordMCPAudit(auditName, mode, "ok", fmt.Sprintf("plugin tool call succeeded args=%s", store.Redact(string(rawArgs))))
	return mcpResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result: map[string]any{
			"content": []map[string]any{{"type": "text", "text": store.Redact(string(res))}},
		},
	}
}
