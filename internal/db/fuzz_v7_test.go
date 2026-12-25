package db

import "testing"

func FuzzExplainPlanParser(f *testing.F) {
	f.Add(`[{"Plan":{"Node Type":"Seq Scan","Relation Name":"users","Startup Cost":0.0,"Total Cost":12.5,"Plan Rows":100,"Actual Rows":98,"Actual Total Time":0.42},"Execution Time":1.23}]`, "pg")
	f.Add(`{"query_block":{"select_id":1,"cost_info":{"query_cost":"4.20"},"table":{"table_name":"orders","access_type":"ALL","rows_examined_per_scan":500,"filtered":"100.00"}}}`, "mysql")
	f.Add(`<ShowPlanXML xmlns="http://schemas.microsoft.com/sqlserver/2004/07/showplan"><BatchSequence><Batch><Statements><StmtSimple><QueryPlan><RelOp NodeId="0" PhysicalOp="Clustered Index Scan" LogicalOp="Clustered Index Scan" EstimateRows="42" EstimatedTotalSubtreeCost="0.01"><IndexScan><Object Table="[users]" Index="[PK_users]"/></IndexScan></RelOp></QueryPlan></StmtSimple></Statements></Batch></BatchSequence></ShowPlanXML>`, "mssql")
	f.Add("1|0|0|SCAN users\n2|0|0|SEARCH orders USING INDEX idx_user (user_id=?)", "sqlite")
	f.Add(`{`, "pg")
	f.Add(`[[[`, "mysql")
	f.Add(`<ShowPlanXML><RelOp`, "mssql")
	f.Add(``, "sqlite")

	f.Fuzz(func(t *testing.T, raw, mode string) {
		switch mode {
		case "pg":
			nodes, _, err := ParsePostgresExplainJSON(raw)
			if err == nil {
				_, _ = flattenExplainTree(nodes)
			}
		case "mysql":
			nodes, err := ParseMySQLExplainJSON(raw)
			if err == nil {
				_, _ = flattenExplainTree(nodes)
			}
		case "mssql":
			nodes, err := ParseMSSQLShowPlanXML(raw)
			if err == nil {
				_, _ = flattenExplainTree(nodes)
			}
		default:
			rows := make([][]any, 0, 8)
			lineStart := 0
			for i := 0; i <= len(raw) && len(rows) < 64; i++ {
				if i == len(raw) || raw[i] == '\n' {
					if i > lineStart {
						rows = append(rows, []any{len(rows), 0, 0, raw[lineStart:i]})
					}
					lineStart = i + 1
				}
			}
			nodes := ParseSQLiteExplainRows(rows)
			_, _ = flattenExplainTree(nodes)
		}
	})
}
