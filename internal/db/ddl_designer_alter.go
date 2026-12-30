package db

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/store"
)

func resolveAlterColName(op TableAlterOp) string {
	if n := strings.TrimSpace(op.ColumnName); n != "" {
		return n
	}
	return strings.TrimSpace(op.Column.Name)
}

// BuildTableAlterBatchSQL generates a slice of dialect-aware DDL statements for a batch
// of alteration ops, supporting all BuildAlterTableSQL kinds plus set_table_comment,
// rename_table, drop_fk, alter_column_default, and alter_column_nullability.
func BuildTableAlterBatchSQL(engine, table string, ops []TableAlterOp) ([]string, error) {
	eng, err := normalizeDDLEngine(engine)
	if err != nil {
		return nil, err
	}
	curTable := strings.TrimSpace(table)
	if _, err := quoteTableIdent(eng, curTable); err != nil {
		return nil, err
	}
	if len(ops) == 0 {
		return []string{}, nil
	}

	stmts := make([]string, 0, len(ops))
	for _, op := range ops {
		kind := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(op.Kind)), "_", "")
		qTbl, err := quoteTableIdent(eng, curTable)
		if err != nil {
			return nil, err
		}
		switch kind {
		case "settablecomment":
			if strings.IndexByte(op.TableComment, 0) >= 0 {
				return nil, fmt.Errorf("table comment contains NUL byte")
			}
			switch eng {
			case "mysql", "mariadb":
				stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s COMMENT = %s;", qTbl, quoteSQLString("mysql", op.TableComment)))
			case "postgres":
				stmts = append(stmts, fmt.Sprintf("COMMENT ON TABLE %s IS %s;", qTbl, quoteSQLString("postgres", op.TableComment)))
			case "mssql":
				schemaName, tblName := splitMSSQLTable(curTable)
				valLit := quoteSQLString("mssql", op.TableComment)
				schLit := quoteSQLString("mssql", schemaName)
				tblLit := quoteSQLString("mssql", tblName)
				stmts = append(stmts, fmt.Sprintf(
					"IF EXISTS (SELECT 1 FROM fn_listextendedproperty(N'MS_Description', N'SCHEMA', N%s, N'TABLE', N%s, DEFAULT, DEFAULT)) EXEC sp_updateextendedproperty @name = N'MS_Description', @value = N%s, @level0type = N'SCHEMA', @level0name = N%s, @level1type = N'TABLE', @level1name = N%s ELSE EXEC sp_addextendedproperty @name = N'MS_Description', @value = N%s, @level0type = N'SCHEMA', @level0name = N%s, @level1type = N'TABLE', @level1name = N%s;",
					schLit, tblLit,
					valLit, schLit, tblLit,
					valLit, schLit, tblLit,
				))
			default:
				stmts = append(stmts, fmt.Sprintf("-- SQLite does not support table comments for %s.", qTbl))
			}

		case "renametable":
			newName := strings.TrimSpace(op.NewTableName)
			switch eng {
			case "mssql":
				if _, nerr := quoteIdent(eng, newName); nerr != nil {
					return nil, nerr
				}
				rawCur := curTable
				if !strings.Contains(rawCur, ".") {
					rawCur = "dbo." + rawCur
				}
				stmts = append(stmts, fmt.Sprintf("EXEC sp_rename N%s, N%s;", quoteSQLString("mssql", rawCur), quoteSQLString("mssql", newName)))
				if sch, _, hasSchema := strings.Cut(curTable, "."); hasSchema {
					curTable = sch + "." + newName
				} else {
					curTable = newName
				}
			case "postgres", "sqlite":
				qNew, nerr := quoteIdent(eng, newName)
				if nerr != nil {
					return nil, nerr
				}
				stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s RENAME TO %s;", qTbl, qNew))
				if sch, _, hasSchema := strings.Cut(curTable, "."); eng == "postgres" && hasSchema {
					curTable = sch + "." + newName
				} else {
					curTable = newName
				}
			default:
				qNew, nerr := quoteTableIdent(eng, newName)
				if nerr != nil {
					return nil, nerr
				}
				stmts = append(stmts, fmt.Sprintf("RENAME TABLE %s TO %s;", qTbl, qNew))
				curTable = newName
			}

		case "dropfk", "dropforeignkey":
			qCon, cerr := quoteIdent(eng, strings.TrimSpace(op.ConstraintName))
			if cerr != nil {
				return nil, cerr
			}
			switch eng {
			case "mysql", "mariadb":
				stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s DROP FOREIGN KEY %s;", qTbl, qCon))
			case "postgres", "mssql":
				stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s DROP CONSTRAINT %s;", qTbl, qCon))
			default:
				stmts = append(stmts, fmt.Sprintf("-- SQLite cannot drop foreign keys via ALTER TABLE.\n-- Recreate %s without constraint %s inside a transaction.", qTbl, qCon))
			}

		case "altercolumndefault":
			qCol, cerr := quoteIdent(eng, resolveAlterColName(op))
			if cerr != nil {
				return nil, cerr
			}
			rawDef := strings.TrimSpace(op.DefaultValue)
			if rawDef == "" {
				rawDef = strings.TrimSpace(op.Column.Default)
			}
			defExpr, derr := validateDefaultExpr(rawDef)
			if derr != nil {
				return nil, derr
			}
			switch eng {
			case "sqlite":
				stmts = append(stmts, fmt.Sprintf("-- SQLite does not support ALTER COLUMN DEFAULT directly.\n-- Recreate %s to change default on %s.", qTbl, qCol))
			case "mssql":
				if defExpr == "" {
					if cName := strings.TrimSpace(op.ConstraintName); cName != "" {
						qCon, cerr := quoteIdent(eng, cName)
						if cerr != nil {
							return nil, cerr
						}
						stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s DROP CONSTRAINT %s;", qTbl, qCon))
					} else {
						schemaName, tblName := splitMSSQLTable(curTable)
						stmts = append(stmts, fmt.Sprintf(
							"DECLARE @df nvarchar(128); SELECT @df = dc.name FROM sys.default_constraints dc JOIN sys.columns c ON dc.parent_object_id = c.object_id AND dc.parent_column_id = c.column_id WHERE dc.parent_object_id = OBJECT_ID(N%s) AND c.name = N%s; IF @df IS NOT NULL EXEC(N'ALTER TABLE %s DROP CONSTRAINT ' + QUOTENAME(@df));",
							quoteSQLString("mssql", schemaName+"."+tblName),
							quoteSQLString("mssql", resolveAlterColName(op)),
							qTbl,
						))
					}
				} else if cName := strings.TrimSpace(op.ConstraintName); cName != "" {
					qCon, cerr := quoteIdent(eng, cName)
					if cerr != nil {
						return nil, cerr
					}
					stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s ADD CONSTRAINT %s DEFAULT %s FOR %s;", qTbl, qCon, defExpr, qCol))
				} else {
					stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s ADD DEFAULT %s FOR %s;", qTbl, defExpr, qCol))
				}
			default:
				if defExpr == "" {
					stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s ALTER COLUMN %s DROP DEFAULT;", qTbl, qCol))
				} else {
					stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s ALTER COLUMN %s SET DEFAULT %s;", qTbl, qCol, defExpr))
				}
			}

		case "altercolumnnullability":
			qCol, cerr := quoteIdent(eng, resolveAlterColName(op))
			if cerr != nil {
				return nil, cerr
			}
			nullable := op.Column.Nullable
			if op.Nullable != nil {
				nullable = *op.Nullable
			}
			switch eng {
			case "postgres":
				act := "SET NOT NULL"
				if nullable {
					act = "DROP NOT NULL"
				}
				stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s ALTER COLUMN %s %s;", qTbl, qCol, act))
			case "mysql", "mariadb":
				rawType := strings.TrimSpace(op.NewType)
				if rawType == "" {
					rawType = strings.TrimSpace(op.Column.Type)
				}
				colType, terr := validateColumnType(rawType)
				if terr != nil {
					return nil, fmt.Errorf("MySQL alter_column_nullability requires column type: %w", terr)
				}
				nullKw := "NOT NULL"
				if nullable {
					nullKw = "NULL"
				}
				stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s MODIFY COLUMN %s %s %s;", qTbl, qCol, colType, nullKw))
			case "mssql":
				rawType := strings.TrimSpace(op.NewType)
				if rawType == "" {
					rawType = strings.TrimSpace(op.Column.Type)
				}
				colType, terr := validateColumnType(rawType)
				if terr != nil {
					return nil, fmt.Errorf("MSSQL alter_column_nullability requires column type: %w", terr)
				}
				nullKw := "NOT NULL"
				if nullable {
					nullKw = "NULL"
				}
				stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s ALTER COLUMN %s %s %s;", qTbl, qCol, colType, nullKw))
			default:
				stmts = append(stmts, fmt.Sprintf("-- SQLite does not support ALTER COLUMN nullability directly.\n-- Recreate %s to change nullability on %s.", qTbl, qCol))
			}

		default:
			stmt, berr := BuildAlterTableSQL(eng, curTable, op)
			if berr != nil {
				return nil, berr
			}
			stmts = append(stmts, stmt)
		}
	}
	return stmts, nil
}

// ApplyTableDDL executes DDL statements sequentially against the target database.
// Refuses on read-only connections and rejects empty statements. Wraps execution in a
// transaction for Postgres and SQLite.
func (m *Manager) ApplyTableDDL(ctx context.Context, conn store.DBConnection, password, database string, statements []string) error {
	if conn.ReadOnly {
		return fmt.Errorf("connection %q is read-only", conn.Label)
	}
	eng, err := normalizeDDLEngine(conn.Engine)
	if err != nil {
		return err
	}
	if len(statements) == 0 {
		return fmt.Errorf("no DDL statements provided")
	}
	cleaned := make([]string, len(statements))
	for i, s := range statements {
		trimmed := strings.TrimSpace(s)
		if trimmed == "" {
			return fmt.Errorf("DDL statement %d is empty", i+1)
		}
		cleaned[i] = trimmed
	}

	conn = WithDatabase(conn, database)
	handle, release, err := m.acquire(conn, password)
	if err != nil {
		return scrubErrSecret(err, password)
	}
	defer release()

	ctx, cancel := ensureDBCtx(ctx, 30*time.Second)
	defer cancel()

	if eng == "postgres" || eng == "sqlite" || eng == "mssql" {
		tx, err := handle.BeginTx(ctx, nil)
		if err != nil {
			return scrubErrSecret(err, password)
		}
		for i, stmt := range cleaned {
			if _, err := tx.ExecContext(ctx, stmt); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("DDL statement %d failed: %w", i+1, scrubErrSecret(err, password))
			}
		}
		return scrubErrSecret(tx.Commit(), password)
	}
	for i, stmt := range cleaned {
		if _, err := handle.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("DDL statement %d failed: %w", i+1, scrubErrSecret(err, password))
		}
	}
	return nil
}

// MaintainTables executes an allowlisted maintenance operation (analyze, optimize, check,
// truncate, drop) against one or more strictly quoted tables and returns the executed SQL.
func (m *Manager) MaintainTables(ctx context.Context, conn store.DBConnection, password, database string, tables []string, op string) ([]string, error) {
	eng, err := normalizeDDLEngine(conn.Engine)
	if err != nil {
		return nil, err
	}
	normOp := strings.ToLower(strings.TrimSpace(op))
	switch normOp {
	case "analyze", "optimize", "check", "truncate", "drop":
	default:
		return nil, fmt.Errorf("unsupported table maintenance op %q", op)
	}
	if conn.ReadOnly && (normOp == "truncate" || normOp == "drop" || normOp == "optimize") {
		return nil, fmt.Errorf("connection %q is read-only: %s is not allowed", conn.Label, normOp)
	}
	if len(tables) == 0 {
		return nil, fmt.Errorf("at least one table is required")
	}

	stmts := make([]string, 0, len(tables))
	for _, t := range tables {
		qTbl, qerr := quoteTableIdent(eng, strings.TrimSpace(t))
		if qerr != nil {
			return nil, qerr
		}
		switch normOp {
		case "analyze":
			if isMySQLFamily(eng) {
				stmts = append(stmts, "ANALYZE TABLE "+qTbl+";")
			} else if eng == "mssql" {
				stmts = append(stmts, "UPDATE STATISTICS "+qTbl+";")
			} else {
				stmts = append(stmts, "ANALYZE "+qTbl+";")
			}
		case "optimize":
			if isMySQLFamily(eng) {
				stmts = append(stmts, "OPTIMIZE TABLE "+qTbl+";")
			} else if eng == "postgres" {
				stmts = append(stmts, "VACUUM ANALYZE "+qTbl+";")
			} else if eng == "mssql" {
				stmts = append(stmts, "ALTER INDEX ALL ON "+qTbl+" REORGANIZE;")
			} else {
				return nil, fmt.Errorf("SQLite does not support per-table optimize; use VACUUM on the database")
			}
		case "check":
			if isMySQLFamily(eng) {
				stmts = append(stmts, "CHECK TABLE "+qTbl+";")
			} else if eng == "mssql" {
				stmts = append(stmts, fmt.Sprintf("DBCC CHECKTABLE (N%s);", quoteSQLString("mssql", strings.TrimSpace(t))))
			} else if eng == "sqlite" {
				stmts = append(stmts, "PRAGMA integrity_check;")
			} else {
				return nil, fmt.Errorf("postgres does not support per-table CHECK TABLE")
			}
		case "truncate":
			if eng == "sqlite" {
				stmts = append(stmts, "DELETE FROM "+qTbl+";")
			} else {
				stmts = append(stmts, "TRUNCATE TABLE "+qTbl+";")
			}
		case "drop":
			stmts = append(stmts, "DROP TABLE "+qTbl+";")
		}
	}
	if eng == "sqlite" && normOp == "check" && len(stmts) > 1 {
		stmts = stmts[:1]
	}

	conn = WithDatabase(conn, database)
	handle, release, err := m.acquire(conn, password)
	if err != nil {
		return nil, scrubErrSecret(err, password)
	}
	defer release()

	ctx, cancel := ensureDBCtx(ctx, 30*time.Second)
	defer cancel()

	executed := make([]string, 0, len(stmts))
	for _, stmt := range stmts {
		if _, err := handle.ExecContext(ctx, stmt); err != nil {
			return executed, scrubErrSecret(err, password)
		}
		executed = append(executed, stmt)
	}
	return executed, nil
}
