package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/store"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

func openPostgres(conn store.DBConnection, password string, dial DialFunc) (*sql.DB, error) {
	port := conn.Port
	if port <= 0 {
		port = 5432
	}
	if port > 65535 {
		return nil, fmt.Errorf("invalid postgres port %d", port)
	}
	host := conn.Host
	if host == "" {
		host = "127.0.0.1"
	}
	tlsCfg, err := resolveDBTLS(conn, host)
	if err != nil {
		return nil, err
	}
	pc, err := pgx.ParseConfig("")
	if err != nil {
		return nil, scrubErrSecret(err, password)
	}
	pc.Host = host
	pc.Port = uint16(port)
	pc.User = conn.Username
	pc.Password = password
	pc.Database = conn.DatabaseName
	pc.ConnectTimeout = 10 * time.Second
	pc.TLSConfig = tlsCfg
	if pc.RuntimeParams == nil {
		pc.RuntimeParams = make(map[string]string)
	}
	if conn.ReadOnly {
		pc.RuntimeParams["default_transaction_read_only"] = "on"
	}
	if conn.SSHHostID != "" && dial != nil {
		sshHostID := conn.SSHHostID
		pc.DialFunc = func(ctx context.Context, network, addr string) (net.Conn, error) {
			return dial(ctx, sshHostID, network, addr)
		}
	}
	return stdlib.OpenDB(*pc), nil
}

func parsePostgresPlanJSON(raw string) ([]PlanNode, error) {
	var entries []map[string]any
	if err := json.Unmarshal([]byte(raw), &entries); err != nil {
		return nil, err
	}
	nodes := make([]PlanNode, 0)
	seq := 0
	var walk func(node map[string]any, parentID string)
	walk = func(node map[string]any, parentID string) {
		if node == nil {
			return
		}
		seq++
		id := strconv.Itoa(seq)
		op, _ := node["Node Type"].(string)
		if op == "" {
			op = "Plan"
		}
		rel, _ := node["Relation Name"].(string)
		if alias, ok := node["Alias"].(string); ok && alias != "" && alias != rel {
			if rel != "" {
				rel = rel + " (" + alias + ")"
			} else {
				rel = alias
			}
		}
		var cost *float64
		if v, ok := node["Total Cost"].(float64); ok {
			c := v
			cost = &c
		}
		var rowEst *int64
		if v, ok := node["Plan Rows"].(float64); ok {
			n := int64(v)
			rowEst = &n
		}
		var actualRows *int64
		if v, ok := node["Actual Rows"].(float64); ok {
			n := int64(v)
			actualRows = &n
		}
		var actualTimeMs *float64
		if v, ok := node["Actual Total Time"].(float64); ok {
			t := v
			actualTimeMs = &t
		}
		var details []string
		for _, k := range []string{"Index Name", "Index Cond", "Filter", "Hash Cond", "Join Type", "Sort Key"} {
			if v, ok := node[k]; ok && v != nil {
				details = append(details, fmt.Sprintf("%s: %v", k, v))
			}
		}
		if hit, ok := node["Shared Hit Blocks"].(float64); ok {
			read, _ := node["Shared Read Blocks"].(float64)
			details = append(details, fmt.Sprintf("Buffers: hit=%d read=%d", int64(hit), int64(read)))
		}
		extra := make(map[string]any)
		for k, v := range node {
			if k == "Plans" || k == "Node Type" || k == "Relation Name" || k == "Total Cost" || k == "Plan Rows" {
				continue
			}
			extra[k] = v
		}
		pn := PlanNode{
			ID:           id,
			ParentID:     parentID,
			Op:           op,
			Relation:     rel,
			Detail:       strings.Join(details, " · "),
			Cost:         cost,
			Rows:         rowEst,
			ActualRows:   actualRows,
			ActualTimeMs: actualTimeMs,
		}
		if len(extra) > 0 {
			pn.Extra = extra
		}
		nodes = append(nodes, pn)
		if children, ok := node["Plans"].([]any); ok {
			for _, ch := range children {
				if cm, ok := ch.(map[string]any); ok {
					walk(cm, id)
				}
			}
		}
	}
	for _, entry := range entries {
		if root, ok := entry["Plan"].(map[string]any); ok {
			walk(root, "")
		}
	}
	return nodes, nil
}
