package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"strings"
	"time"
)

func buildMSSQLPlanResult(stmt, rawXML string, started time.Time, analyze bool) (ExplainPlanResult, error) {
	roots, err := ParseMSSQLShowPlanXML(rawXML)
	if err != nil {
		return ExplainPlanResult{}, err
	}
	flat, warnings := flattenExplainTree(roots)
	res := ExplainPlanResult{
		Engine:     "mssql",
		Format:     "xml",
		Statement:  stmt,
		RawPlan:    rawXML,
		Root:       roots,
		Flat:       flat,
		DurationMs: time.Since(started).Milliseconds(),
		Analyzed:   analyze,
		RolledBack: analyze,
		Warnings:   warnings,
	}
	if len(roots) > 0 {
		res.TotalCost = roots[0].EstimatedCost
		if analyze {
			res.TotalTimeMs = roots[0].ActualTimeMs
		}
	}
	return res, nil
}

const mssqlCleanupTimeout = 5 * time.Second

func cleanupMSSQLOption(execFn func(context.Context, string) (sql.Result, error), stmt string) error {
	ctx, cancel := context.WithTimeout(context.Background(), mssqlCleanupTimeout)
	defer cancel()
	_, err := execFn(ctx, stmt)
	return err
}

func explainMSSQLPlan(ctx context.Context, handle *sql.DB, stmt string, analyze bool) (ExplainPlanResult, error) {
	start := time.Now()
	sqlConn, err := handle.Conn(ctx)
	if err != nil {
		return ExplainPlanResult{}, fmt.Errorf("acquire mssql session for showplan: %w", err)
	}
	// Mark the session tainted once SHOWPLAN_XML / STATISTICS XML is enabled so it is
	// never returned to the connection pool and reused by subsequent queries.
	discardConn := false
	defer func() {
		if discardConn {
			_ = sqlConn.Raw(func(any) error { return driver.ErrBadConn })
		}
		_ = sqlConn.Close()
	}()

	if !analyze {
		discardConn = true
		if _, err := sqlConn.ExecContext(ctx, "SET SHOWPLAN_XML ON"); err != nil {
			return ExplainPlanResult{}, fmt.Errorf("enable SHOWPLAN_XML: %w", err)
		}
		defer func() {
			_ = cleanupMSSQLOption(func(c context.Context, q string) (sql.Result, error) {
				return sqlConn.ExecContext(c, q)
			}, "SET SHOWPLAN_XML OFF")
		}()

		rows, err := sqlConn.QueryContext(ctx, stmt)
		if err != nil {
			return ExplainPlanResult{}, err
		}
		defer func() { _ = rows.Close() }()
		rawXML, err := collectXMLText(rows)
		if err != nil {
			return ExplainPlanResult{}, err
		}
		return buildMSSQLPlanResult(stmt, rawXML, start, false)
	}

	tx, err := sqlConn.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		if tx, err = sqlConn.BeginTx(ctx, nil); err != nil {
			return ExplainPlanResult{}, fmt.Errorf("begin rollback tx for STATISTICS XML: %w", err)
		}
	}
	defer func() {
		_ = tx.Rollback()
		if discardConn {
			_ = cleanupMSSQLOption(func(c context.Context, q string) (sql.Result, error) {
				return sqlConn.ExecContext(c, q)
			}, "SET STATISTICS XML OFF")
		}
	}()

	discardConn = true
	if _, err := tx.ExecContext(ctx, "SET STATISTICS XML ON"); err != nil {
		return ExplainPlanResult{}, fmt.Errorf("enable STATISTICS XML: %w", err)
	}

	rows, err := tx.QueryContext(ctx, stmt)
	if err != nil {
		return ExplainPlanResult{}, err
	}
	defer func() { _ = rows.Close() }()
	var rawXML string
	for {
		if part, cerr := collectXMLText(rows); cerr == nil && strings.Contains(part, "ShowPlanXML") {
			rawXML = part
			break
		}
		if !rows.NextResultSet() {
			break
		}
	}
	return buildMSSQLPlanResult(stmt, rawXML, start, true)
}

func collectXMLText(rows *sql.Rows) (string, error) {
	var sb strings.Builder
	for rows.Next() {
		var chunk sql.NullString
		if err := rows.Scan(&chunk); err != nil {
			return "", err
		}
		if chunk.Valid {
			if sb.Len()+len(chunk.String) > maxExplainPlanBytes {
				return "", fmt.Errorf("showplan xml exceeds %d MiB cap", maxExplainPlanBytes>>20)
			}
			sb.WriteString(chunk.String)
		}
	}
	return sb.String(), rows.Err()
}
