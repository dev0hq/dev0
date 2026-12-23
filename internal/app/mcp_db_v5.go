package app

import (
	"fmt"
	"strings"
)

const (
	maxMCPDBObjects  = 500
	maxMCPDBTriggers = 200
)

func mcpDBListDatabasesTool() mcpToolSpec {
	return mcpToolSpec{
		Name:        "db_list_databases",
		Description: "List databases/catalogs visible on a saved database connection (read-only).",
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"connId"},
			"properties": map[string]any{
				"connId": map[string]any{"type": "string"},
			},
		},
	}
}

func mcpDBListObjectsTool() mcpToolSpec {
	return mcpToolSpec{
		Name:        "db_list_objects",
		Description: "List tables, views, triggers, routines, and events for a database connection (read-only, capped at 500 objects).",
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"connId"},
			"properties": map[string]any{
				"connId":   map[string]any{"type": "string"},
				"database": map[string]any{"type": "string"},
				"schema":   map[string]any{"type": "string"},
			},
		},
	}
}

func mcpDBTableSchemaTool() mcpToolSpec {
	return mcpToolSpec{
		Name:        "db_table_schema",
		Description: "Inspect full table structure (columns, indexes, foreign keys, triggers, CREATE SQL) on a saved database connection (read-only).",
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"connId", "table"},
			"properties": map[string]any{
				"connId":   map[string]any{"type": "string"},
				"database": map[string]any{"type": "string"},
				"table":    map[string]any{"type": "string"},
			},
		},
	}
}

func (a *App) callMCPDBv5Tool(name string, args map[string]any) (any, error) {
	strArg := func(key string) string {
		if v, ok := args[key].(string); ok {
			return strings.TrimSpace(v)
		}
		return ""
	}
	connID := strArg("connId")
	if connID == "" {
		return nil, fmt.Errorf("connId is required")
	}
	dm, err := a.requireDBModule()
	if err != nil {
		return nil, err
	}
	switch name {
	case "db_list_databases":
		return dm.api.ListDBDatabases(connID)
	case "db_list_objects":
		objs, err := dm.api.ListDBObjects(connID, strArg("database"), strArg("schema"))
		if err != nil {
			return nil, err
		}
		truncated := len(objs) > maxMCPDBObjects
		if truncated {
			objs = objs[:maxMCPDBObjects]
		}
		return map[string]any{
			"objects":   objs,
			"count":     len(objs),
			"truncated": truncated,
		}, nil
	case "db_table_schema":
		table := strArg("table")
		if table == "" {
			return nil, fmt.Errorf("table is required")
		}
		schema, err := dm.api.GetDBTableFullSchema(connID, strArg("database"), table)
		if err != nil {
			return nil, err
		}
		if len(schema.Triggers) > maxMCPDBTriggers {
			schema.Triggers = schema.Triggers[:maxMCPDBTriggers]
		}
		return schema, nil
	default:
		return nil, fmt.Errorf("unknown tool %q", name)
	}
}
