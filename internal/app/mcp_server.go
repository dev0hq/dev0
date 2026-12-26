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

// mcpNotification is a JSON-RPC 2.0 server-to-client notification emitted by MCP Hub v3.
type mcpNotification struct {
	JSONRPC string          `json:"jsonrpc"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type mcpToolSpec struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	mutating    bool
}

func mcpTools() []mcpToolSpec {
	base := []mcpToolSpec{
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
		mcpDBListDatabasesTool(),
		mcpDBListObjectsTool(),
		mcpDBTableSchemaTool(),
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
		{
			Name:        "service_restart",
			Description: "Restart a managed local service (opt-in interactive-write; requires human approval).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"serviceId"},
				"properties": map[string]any{
					"serviceId": map[string]any{"type": "string"},
				},
			},
			mutating: true,
		},
		{
			Name:        "workspace_up",
			Description: "Bring up a SHA-256 trusted local workspace (opt-in interactive-write; requires human approval).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"path"},
				"properties": map[string]any{
					"path": map[string]any{"type": "string"},
				},
			},
			mutating: true,
		},
		{
			Name:        "db_write_query",
			Description: "Execute a mutating SQL statement (opt-in interactive-write; Safe Mode, confirmProd, and human approval enforced).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"connId", "sql"},
				"properties": map[string]any{
					"connId":      map[string]any{"type": "string"},
					"sql":         map[string]any{"type": "string"},
					"limit":       map[string]any{"type": "integer"},
					"confirmProd": map[string]any{"type": "boolean"},
				},
			},
			mutating: true,
		},
		{
			Name:        "redis_write_cmd",
			Description: "Execute a mutating Redis command (opt-in interactive-write; Safe Mode, confirmProd, and human approval enforced).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"connId", "command"},
				"properties": map[string]any{
					"connId":      map[string]any{"type": "string"},
					"command":     map[string]any{"type": "string"},
					"confirmProd": map[string]any{"type": "boolean"},
				},
			},
			mutating: true,
		},
	}
	return append(base, mcpV6Tools()...)
}

// ServeMCP runs a minimal, opt-in, read-first JSON-RPC 2.0 MCP server over stdio.
func (a *App) ServeMCP(in io.Reader, out io.Writer) error {
	return a.ServeMCPWithPolicy(in, out, DefaultMCPPolicy())
}

func (a *App) handleMCPRequest(req mcpRequest) mcpResponse {
	return a.handleMCPRequestWithPolicy(req, DefaultMCPPolicy())
}

func isMCPProdEnv(env string) bool {
	return db.IsProdEnv(env)
}

func (a *App) checkMCPConnWriteGuard(connID string, confirmProd bool) error {
	if a.db == nil {
		return fmt.Errorf("connection store unavailable")
	}
	conn, ok, err := a.db.GetDBConnection(connID)
	if err != nil {
		return err
	}
	if ok {
		if conn.ReadOnly {
			return fmt.Errorf("connection %q is marked read-only", conn.Label)
		}
		if isMCPProdEnv(conn.Env) && !confirmProd {
			return fmt.Errorf("mutating MCP operation on production connection %q requires confirmProd=true", conn.Label)
		}
		return nil
	}
	rconn, rok, rerr := a.db.GetRedisConnection(connID)
	if rerr != nil {
		return rerr
	}
	if !rok {
		return fmt.Errorf("connection %q not found", connID)
	}
	if rconn.ReadOnly {
		return fmt.Errorf("connection %q is marked read-only", rconn.Label)
	}
	if isMCPProdEnv(rconn.Env) && !confirmProd {
		return fmt.Errorf("mutating MCP operation on production connection %q requires confirmProd=true", rconn.Label)
	}
	return nil
}

func (a *App) callMCPTool(name string, args map[string]any) (any, error) {
	strArg := func(key string) string {
		if v, ok := args[key].(string); ok {
			return strings.TrimSpace(v)
		}
		return ""
	}
	boolArg := func(key string) bool {
		if v, ok := args[key].(bool); ok {
			return v
		}
		return false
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
	case "db_list_databases", "db_list_objects", "db_table_schema":
		return a.callMCPDBv5Tool(name, args)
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
		dm, err := a.requireDBModule()
		if err != nil {
			return nil, err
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
		rm, err := a.requireRedisModule()
		if err != nil {
			return nil, err
		}
		return rm.api.RedisExec(connID, cmdText)
	case "mailpit_list":
		if sm := a.servicesMod(); sm != nil {
			return sm.api.MailpitListMessages()
		}
		return []any{}, nil
	case "service_restart":
		serviceID := strArg("serviceId")
		if serviceID == "" {
			return nil, fmt.Errorf("serviceId is required")
		}
		sm := a.servicesMod()
		if sm == nil {
			return nil, moduleDisabledError("services")
		}
		return sm.api.RestartService(serviceID)
	case "workspace_up":
		projectDir := strArg("path")
		if projectDir == "" {
			return nil, fmt.Errorf("path is required")
		}
		if a.host == nil {
			return nil, moduleDisabledError("workspaces")
		}
		modAny, ok := a.host.Get("workspaces")
		if !ok {
			return nil, moduleDisabledError("workspaces")
		}
		wm, ok := modAny.(*WorkspacesModule)
		if !ok {
			return nil, fmt.Errorf("workspaces module unavailable")
		}
		return wm.api.WorkspaceUp(projectDir)
	case "db_write_query":
		connID := strArg("connId")
		sqlText := strArg("sql")
		if connID == "" || sqlText == "" {
			return nil, fmt.Errorf("connId and sql are required")
		}
		// Always enforce Safe Mode on MCP write queries to prevent unguarded DELETE/UPDATE/DROP/TRUNCATE.
		if err := db.ValidateQuery(sqlText, false, true); err != nil {
			return nil, fmt.Errorf("MCP Safe Mode rejected query: %w", err)
		}
		if err := a.checkMCPConnWriteGuard(connID, boolArg("confirmProd")); err != nil {
			return nil, err
		}
		dm, err := a.requireDBModule()
		if err != nil {
			return nil, err
		}
		return dm.api.RunDBQuery("mcp-write", connID, sqlText, intArg("limit", 50, 200), 0)
	case "redis_write_cmd":
		connID := strArg("connId")
		cmdText := strArg("command")
		if connID == "" || cmdText == "" {
			return nil, fmt.Errorf("connId and command are required")
		}
		if err := redisx.ValidateCommand(cmdText, false, true); err != nil {
			return nil, fmt.Errorf("MCP Safe Mode rejected command: %w", err)
		}
		if err := a.checkMCPConnWriteGuard(connID, boolArg("confirmProd")); err != nil {
			return nil, err
		}
		rm, err := a.requireRedisModule()
		if err != nil {
			return nil, err
		}
		return rm.api.RedisExec(connID, cmdText)
	default:
		if res, handled, err := a.callMCPV6Tool(name, args); handled {
			return res, err
		}
		return nil, fmt.Errorf("unknown tool %q", name)
	}
}

func (a *App) requireDBModule() (*DBModule, error) {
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
	return dm, nil
}

func (a *App) requireRedisModule() (*RedisModule, error) {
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
	return rm, nil
}
