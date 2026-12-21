package app

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/redisx"
)

type mcpRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type mcpResponse struct {
	JSONRPC string    `json:"jsonrpc"`
	ID      any       `json:"id"`
	Result  any       `json:"result,omitempty"`
	Error   *mcpError `json:"error,omitempty"`
}

type mcpError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type mcpToolSpec struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	mutating    bool
}

func mcpTools() []mcpToolSpec {
	return []mcpToolSpec{
		{
			Name:        "doctor",
			Description: "Run read-only dev0 environment diagnostics.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			Name:        "services_status",
			Description: "Return live status of managed local services and PHP pools.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			Name:        "sites_list",
			Description: "List discovered local .test sites.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			Name:        "logs_tail",
			Description: "Tail recent secret-redacted log entries (max 200).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"source": map[string]any{"type": "string"},
					"level":  map[string]any{"type": "string"},
					"limit":  map[string]any{"type": "integer"},
				},
			},
		},
		{
			Name:        "db_query",
			Description: "Execute a strictly read-only SQL query against a saved connection (Safe Mode enforced).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"connId", "sql"},
				"properties": map[string]any{
					"connId": map[string]any{"type": "string"},
					"sql":    map[string]any{"type": "string"},
					"limit":  map[string]any{"type": "integer"},
				},
			},
		},
		{
			Name:        "redis_cmd",
			Description: "Execute a strictly read-only Redis command against a saved connection.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"connId", "command"},
				"properties": map[string]any{
					"connId":  map[string]any{"type": "string"},
					"command": map[string]any{"type": "string"},
				},
			},
		},
		{
			Name:        "mailpit_list",
			Description: "List recent messages captured in local Mailpit.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
	}
}

// ServeMCP runs a minimal, opt-in, read-first JSON-RPC 2.0 MCP server over stdio.
func (a *App) ServeMCP(in io.Reader, out io.Writer) error {
	return a.ServeMCPWithPolicy(in, out, DefaultMCPPolicy())
}

func (a *App) handleMCPRequest(req mcpRequest) mcpResponse {
	return a.handleMCPRequestWithPolicy(req, DefaultMCPPolicy())
}

func (a *App) callMCPTool(name string, args map[string]any) (any, error) {
	strArg := func(key string) string {
		if v, ok := args[key].(string); ok {
			return strings.TrimSpace(v)
		}
		return ""
	}
	intArg := func(key string, def, maxV int) int {
		if v, ok := args[key].(float64); ok && int(v) > 0 {
			if int(v) > maxV {
				return maxV
			}
			return int(v)
		}
		return def
	}

	switch name {
	case "doctor":
		if a.runtimeAPI == nil {
			return nil, fmt.Errorf("doctor unavailable")
		}
		return a.runtimeAPI.RunDoctor(), nil
	case "services_status":
		return a.buildCLIStatus(), nil
	case "sites_list":
		if stm := a.sitesMod(); stm != nil {
			return stm.ListSites(), nil
		}
		return []any{}, nil
	case "logs_tail":
		if a.logBuf == nil {
			return []any{}, nil
		}
		src := strArg("source")
		if src == "" {
			src = "all"
		}
		lvl := strArg("level")
		if lvl == "" {
			lvl = "all"
		}
		return a.logBuf.Query(src, lvl, "", intArg("limit", 50, 200)), nil
	case "db_query":
		sqlText := strArg("sql")
		connID := strArg("connId")
		if connID == "" || sqlText == "" {
			return nil, fmt.Errorf("connId and sql are required")
		}
		// Enforce strictly read-only + Safe Mode on MCP queries regardless of connection flag.
		if err := db.ValidateQuery(sqlText, true, true); err != nil {
			return nil, fmt.Errorf("MCP read-only policy rejected query: %w", err)
		}
		if a.host == nil {
			return nil, moduleDisabledError("database")
		}
		modAny, ok := a.host.Get("database")
		if !ok {
			return nil, moduleDisabledError("database")
		}
		dm, ok := modAny.(*DBModule)
		if !ok {
			return nil, fmt.Errorf("database module unavailable")
		}
		return dm.api.RunDBQuery("mcp", connID, sqlText, intArg("limit", 50, 200), 0)
	case "redis_cmd":
		connID := strArg("connId")
		cmdText := strArg("command")
		if connID == "" || cmdText == "" {
			return nil, fmt.Errorf("connId and command are required")
		}
		if err := redisx.ValidateCommand(cmdText, true, true); err != nil {
			return nil, fmt.Errorf("MCP read-only policy rejected command: %w", err)
		}
		if a.host == nil {
			return nil, moduleDisabledError("redis")
		}
		modAny, ok := a.host.Get("redis")
		if !ok {
			return nil, moduleDisabledError("redis")
		}
		rm, ok := modAny.(*RedisModule)
		if !ok {
			return nil, fmt.Errorf("redis module unavailable")
		}
		return rm.api.RedisExec(connID, cmdText)
	case "mailpit_list":
		if sm := a.servicesMod(); sm != nil {
			return sm.api.MailpitListMessages()
		}
		return []any{}, nil
	default:
		return nil, fmt.Errorf("unknown tool %q", name)
	}
}
