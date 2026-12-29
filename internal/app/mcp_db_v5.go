package app

import (
	"fmt"
	"strings"
)

const (
	maxMCPDBObjects  = 500
	maxMCPDBTriggers = 200
)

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
