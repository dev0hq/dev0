package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/store"

	"github.com/go-sql-driver/mysql"
)

func openMySQL(conn store.DBConnection, password string, dial DialFunc) (*sql.DB, error) {
	port := conn.Port
	if port <= 0 {
		port = 3306
	}
	host := conn.Host
	if host == "" {
		host = "127.0.0.1"
	}
	tlsCfg, err := resolveDBTLS(conn, host)
	if err != nil {
		return nil, err
	}
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	cfg := mysql.NewConfig()
	cfg.User = conn.Username
	cfg.Passwd = password
	cfg.DBName = conn.DatabaseName
	cfg.ParseTime = true
	cfg.Timeout = 10 * time.Second
	cfg.ReadTimeout = 30 * time.Second
	cfg.WriteTimeout = 30 * time.Second
	cfg.Net = "tcp"
	cfg.Addr = addr
	cfg.TLS = tlsCfg
	if conn.ReadOnly {
		if cfg.Params == nil {
			cfg.Params = make(map[string]string)
		}
		cfg.Params["transaction_read_only"] = "1"
	}

	if conn.SSHHostID != "" && dial != nil {
		sshHostID := conn.SSHHostID
		cfg.DialFunc = func(ctx context.Context, network, target string) (net.Conn, error) {
			return dial(ctx, sshHostID, network, target)
		}
	}
	connector, err := mysql.NewConnector(cfg)
	if err != nil {
		return nil, scrubErrSecret(err, password)
	}
	return sql.OpenDB(connector), nil
}

func parseMySQLPlanJSON(raw string) ([]PlanNode, error) {
	var root map[string]any
	if err := json.Unmarshal([]byte(raw), &root); err != nil {
		return nil, err
	}
	nodes := make([]PlanNode, 0)
	seq := 0
	var walk func(obj map[string]any, parentID, fallbackOp string)
	walk = func(obj map[string]any, parentID, fallbackOp string) {
		if obj == nil {
			return
		}
		if qb, ok := obj["query_block"].(map[string]any); ok {
			seq++
			id := strconv.Itoa(seq)
			var cost *float64
			if ci, ok := qb["cost_info"].(map[string]any); ok {
				if s, ok := ci["query_cost"].(string); ok {
					if f, err := strconv.ParseFloat(s, 64); err == nil {
						cost = &f
					}
				}
			}
			nodes = append(nodes, PlanNode{ID: id, ParentID: parentID, Op: "QUERY BLOCK", Cost: cost})
			walk(qb, id, "STEP")
			return
		}
		if tbl, ok := obj["table"].(map[string]any); ok {
			seq++
			id := strconv.Itoa(seq)
			name, _ := tbl["table_name"].(string)
			access, _ := tbl["access_type"].(string)
			op := "TABLE"
			if access != "" {
				op = strings.ToUpper(access)
			}
			var rowEst *int64
			if r, ok := tbl["rows_examined_per_scan"].(float64); ok {
				n := int64(r)
				rowEst = &n
			}
			var cost *float64
			if ci, ok := tbl["cost_info"].(map[string]any); ok {
				if s, ok := ci["read_cost"].(string); ok {
					if f, err := strconv.ParseFloat(s, 64); err == nil {
						cost = &f
					}
				}
			}
			var details []string
			if k, ok := tbl["key"].(string); ok && k != "" {
				details = append(details, "key: "+k)
			}
			if ac, ok := tbl["attached_condition"].(string); ok && ac != "" {
				details = append(details, "filter: "+ac)
			}
			nodes = append(nodes, PlanNode{
				ID:       id,
				ParentID: parentID,
				Op:       op,
				Relation: name,
				Detail:   strings.Join(details, " · "),
				Cost:     cost,
				Rows:     rowEst,
			})
			return
		}
		if nl, ok := obj["nested_loop"].([]any); ok {
			for _, item := range nl {
				if im, ok := item.(map[string]any); ok {
					walk(im, parentID, fallbackOp)
				}
			}
		}
		for _, k := range []string{"ordering_operation", "grouping_operation", "duplicates_removal"} {
			if sub, ok := obj[k].(map[string]any); ok {
				seq++
				id := strconv.Itoa(seq)
				nodes = append(nodes, PlanNode{ID: id, ParentID: parentID, Op: strings.ToUpper(strings.ReplaceAll(k, "_", " "))})
				walk(sub, id, fallbackOp)
			}
		}
	}
	walk(root, "", "QUERY")
	return nodes, nil
}
