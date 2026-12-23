package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

const (
	// ProtocolVersionV4 is the v6.0.0 Plugin Protocol v4 supporting tabs, formatters, and MCP tools.
	ProtocolVersionV4 = 4
	// ProtocolVersionV3 aliases ProtocolVersion (3) for explicit version negotiation clarity.
	ProtocolVersionV3 = ProtocolVersion

	// Tier B Plugin Protocol v4 capability identifiers.
	CapUITab          = "ui:tab"
	CapFormatterSQL   = "formatter:sql"
	CapFormatterRedis = "formatter:redis"
	CapMCPTool        = "mcp:tool"

	// Protocol v4 JSON-RPC method names.
	MethodUITabUpdate    = "ui.tab.update"
	MethodFormatterSQL   = "formatter.sql"
	MethodFormatterRedis = "formatter.redis"
	MethodMCPToolList    = "mcp.tools.list"
	MethodMCPToolCall    = "mcp.tools.call"

	maxFormatterInputBytes = 512 << 10 // 512 KiB
	maxMCPToolResults      = 64
)

var (
	pluginTabIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,47}$`)
	mcpToolNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,63}$`)
)

// PluginTabSpec describes a custom UI tab declared by a v4 plugin holding `ui:tab`.
type PluginTabSpec struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Icon  string `json:"icon,omitempty"`
	Route string `json:"route,omitempty"`
	Order int    `json:"order,omitempty"`
}

// Validate checks a PluginTabSpec for safe identifiers and display metadata.
func (t PluginTabSpec) Validate() error {
	if !pluginTabIDPattern.MatchString(strings.TrimSpace(t.ID)) {
		return fmt.Errorf("invalid plugin tab id %q", t.ID)
	}
	if strings.TrimSpace(t.Title) == "" || hasControlChars(t.Title) || len(t.Title) > 64 {
		return fmt.Errorf("plugin tab %q has invalid title", t.ID)
	}
	if hasControlChars(t.Icon) || hasControlChars(t.Route) {
		return fmt.Errorf("plugin tab %q contains control characters", t.ID)
	}
	if r := strings.TrimSpace(t.Route); r != "" && (!strings.HasPrefix(r, "/") || strings.Contains(r, "..")) {
		return fmt.Errorf("plugin tab %q route must start with / without traversal", t.ID)
	}
	return nil
}

// ValidateTabCapability verifies `ui:tab` is granted and spec is valid.
func ValidateTabCapability(caps []string, spec PluginTabSpec) error {
	if !slices.Contains(caps, CapUITab) {
		return errors.New("plugin capability ui:tab is required")
	}
	return spec.Validate()
}

// PluginMCPToolSpec describes a tool contributed by a v4 plugin holding `mcp:tool`.
type PluginMCPToolSpec struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema,omitempty"`
	ReadOnly    bool           `json:"readOnly,omitempty"`
}

// Validate checks a PluginMCPToolSpec for safe naming and bounded description.
func (t PluginMCPToolSpec) Validate() error {
	if !mcpToolNamePattern.MatchString(strings.TrimSpace(t.Name)) {
		return fmt.Errorf("invalid plugin mcp tool name %q", t.Name)
	}
	if hasControlChars(t.Description) || len(t.Description) > 512 {
		return fmt.Errorf("plugin mcp tool %q has invalid description", t.Name)
	}
	return nil
}

// NegotiateProtocolV4 negotiates Plugin Protocol v4 with a running plugin, cleanly falling
// back to v3 or the v2 adapter shim when the plugin reports an older protocol version.
func (s *Supervisor) NegotiateProtocolV4(ctx context.Context, id string) (int, []string, error) {
	mp, ok := s.get(id)
	if !ok {
		return 0, nil, fmt.Errorf("plugin %q is not running", id)
	}
	raw, err := mp.client.CallRaw(ctx, MethodPluginHello, HelloParams{
		ProtocolVersion:    ProtocolVersionV4,
		MinProtocolVersion: ProtocolVersionV2,
		Capabilities:       append([]string(nil), mp.plugin.Manifest.Capabilities...),
	})
	if err != nil {
		var rpcErr *RPCError
		if errors.As(err, &rpcErr) && rpcErr.Code == rpcErrMethodNotFound {
			mp.mu.Lock()
			mp.protocolVersion = ProtocolVersionV2
			mp.mu.Unlock()
			return ProtocolVersionV2, nil, nil
		}
		return 0, nil, err
	}
	var res HelloResult
	if uerr := json.Unmarshal(raw, &res); uerr == nil {
		switch res.ProtocolVersion {
		case ProtocolVersionV4, ProtocolVersionV3:
			mp.mu.Lock()
			mp.protocolVersion = res.ProtocolVersion
			mp.mu.Unlock()
			return res.ProtocolVersion, res.Features, nil
		}
	}
	mp.mu.Lock()
	mp.protocolVersion = ProtocolVersionV2
	mp.mu.Unlock()
	return ProtocolVersionV2, nil, nil
}

func (s *Supervisor) requirePluginCap(id, requiredCap string) (*managedPlugin, error) {
	mp, ok := s.get(id)
	if !ok {
		return nil, fmt.Errorf("plugin %q is not running", id)
	}
	mp.mu.Lock()
	running := mp.state == StateRunning
	mp.mu.Unlock()
	if !running {
		return nil, fmt.Errorf("plugin %q is not running", id)
	}
	if !slices.Contains(mp.plugin.Manifest.Capabilities, requiredCap) {
		return nil, fmt.Errorf("plugin %q lacks required capability %q", id, requiredCap)
	}
	return mp, nil
}

// FormatSQLViaPlugin invokes `formatter.sql` on a running v4 plugin holding `formatter:sql`.
func (s *Supervisor) FormatSQLViaPlugin(ctx context.Context, id, sqlText string) (string, error) {
	if len(sqlText) > maxFormatterInputBytes {
		return "", fmt.Errorf("sql input exceeds %d byte limit", maxFormatterInputBytes)
	}
	mp, err := s.requirePluginCap(id, CapFormatterSQL)
	if err != nil {
		return "", err
	}
	raw, err := mp.client.CallRaw(ctx, MethodFormatterSQL, map[string]string{"sql": sqlText})
	if err != nil {
		return "", err
	}
	var res struct {
		Formatted string `json:"formatted"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return "", fmt.Errorf("decode formatter.sql result: %w", err)
	}
	if len(res.Formatted) > maxFormatterInputBytes*2 {
		return "", errors.New("formatted sql output exceeds size cap")
	}
	return res.Formatted, nil
}

// FormatRedisViaPlugin invokes `formatter.redis` on a running v4 plugin holding `formatter:redis`.
func (s *Supervisor) FormatRedisViaPlugin(ctx context.Context, id, value string) (string, error) {
	if len(value) > maxFormatterInputBytes {
		return "", fmt.Errorf("redis input exceeds %d byte limit", maxFormatterInputBytes)
	}
	mp, err := s.requirePluginCap(id, CapFormatterRedis)
	if err != nil {
		return "", err
	}
	raw, err := mp.client.CallRaw(ctx, MethodFormatterRedis, map[string]string{"value": value})
	if err != nil {
		return "", err
	}
	var res struct {
		Formatted string `json:"formatted"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return "", fmt.Errorf("decode formatter.redis result: %w", err)
	}
	if len(res.Formatted) > maxFormatterInputBytes*2 {
		return "", errors.New("formatted redis output exceeds size cap")
	}
	return res.Formatted, nil
}

// ListMCPToolsViaPlugin queries `mcp.tools.list` on a running v4 plugin holding `mcp:tool`.
func (s *Supervisor) ListMCPToolsViaPlugin(ctx context.Context, id string) ([]PluginMCPToolSpec, error) {
	mp, err := s.requirePluginCap(id, CapMCPTool)
	if err != nil {
		return nil, err
	}
	raw, err := mp.client.CallRaw(ctx, MethodMCPToolList, nil)
	if err != nil {
		return nil, err
	}
	var res struct {
		Tools []PluginMCPToolSpec `json:"tools"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, fmt.Errorf("decode mcp.tools.list result: %w", err)
	}
	if len(res.Tools) > maxMCPToolResults {
		return nil, fmt.Errorf("plugin returned too many MCP tools (max %d)", maxMCPToolResults)
	}
	for _, t := range res.Tools {
		if err := t.Validate(); err != nil {
			return nil, err
		}
	}
	return res.Tools, nil
}

// CallMCPToolViaPlugin invokes `mcp.tools.call` on a running v4 plugin holding `mcp:tool`.
func (s *Supervisor) CallMCPToolViaPlugin(ctx context.Context, id, toolName string, args map[string]any) (json.RawMessage, error) {
	if !mcpToolNamePattern.MatchString(strings.TrimSpace(toolName)) {
		return nil, fmt.Errorf("invalid mcp tool name %q", toolName)
	}
	mp, err := s.requirePluginCap(id, CapMCPTool)
	if err != nil {
		return nil, err
	}
	return mp.client.CallRaw(ctx, MethodMCPToolCall, map[string]any{
		"name":      strings.TrimSpace(toolName),
		"arguments": args,
	})
}
