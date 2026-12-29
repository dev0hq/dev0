package db

import (
	"fmt"
	"regexp"
	"strings"
)

// Supported table alteration operation kinds for BuildAlterTableSQL and BuildTableAlterBatchSQL.
const (
	AlterOpAddColumn              = "AddColumn"
	AlterOpDropColumn             = "DropColumn"
	AlterOpRenameColumn           = "RenameColumn"
	AlterOpAlterColumnType        = "AlterColumnType"
	AlterOpAddForeignKey          = "AddForeignKey"
	AlterOpAddIndex               = "AddIndex"
	AlterOpDropIndex              = "DropIndex"
	AlterOpSetTableComment        = "SetTableComment"
	AlterOpRenameTable            = "RenameTable"
	AlterOpDropForeignKey         = "DropForeignKey"
	AlterOpAlterColumnDefault     = "AlterColumnDefault"
	AlterOpAlterColumnNullability = "AlterColumnNullability"
)

// ColumnSpec describes a column definition for visual DDL generation.
type ColumnSpec struct {
	Name       string `json:"name"`
	Type       string `json:"type"`
	Nullable   bool   `json:"nullable"`
	PrimaryKey bool   `json:"primaryKey"`
	Default    string `json:"default,omitempty"`
	Unique     bool   `json:"unique,omitempty"`
}

// TableAlterOp describes a single ALTER TABLE or index operation for DDL preview.
type TableAlterOp struct {
	Kind           string     `json:"kind"`
	Column         ColumnSpec `json:"column"`
	ColumnName     string     `json:"columnName,omitempty"`
	NewColumnName  string     `json:"newColumnName,omitempty"`
	NewType        string     `json:"newType,omitempty"`
	ConstraintName string     `json:"constraintName,omitempty"`
	RefTable       string     `json:"refTable,omitempty"`
	RefColumn      string     `json:"refColumn,omitempty"`
	OnDelete       string     `json:"onDelete,omitempty"`
	OnUpdate       string     `json:"onUpdate,omitempty"`
	IndexName      string     `json:"indexName,omitempty"`
	IndexCols      []string   `json:"indexCols,omitempty"`
	Unique         bool       `json:"unique,omitempty"`
	NewTableName   string     `json:"newTableName,omitempty"`
	TableComment   string     `json:"tableComment,omitempty"`
	DefaultValue   string     `json:"defaultValue,omitempty"`
	Nullable       *bool      `json:"nullable,omitempty"`
}

var allowedFKActions = map[string]string{
	"":            "",
	"NO ACTION":   "NO ACTION",
	"RESTRICT":    "RESTRICT",
	"CASCADE":     "CASCADE",
	"SET NULL":    "SET NULL",
	"SET DEFAULT": "SET DEFAULT",
}

func normalizeFKAction(raw string) (string, error) {
	norm := strings.Join(strings.Fields(strings.ToUpper(strings.TrimSpace(raw))), " ")
	act, ok := allowedFKActions[norm]
	if !ok {
		return "", fmt.Errorf("unsupported foreign key action %q", raw)
	}
	return act, nil
}

var (
	// Matches safe SQL column types such as INT, VARCHAR(255), NVARCHAR(MAX),
	// VARBINARY(MAX), DECIMAL(10, 2), INT UNSIGNED, DOUBLE PRECISION, or
	// TIMESTAMP WITH TIME ZONE.
	colTypeRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*(?:\s*\(\s*(?:[Mm][Aa][Xx]|\d+(?:\s*,\s*\d+)?)\s*\))?(?:\s+[A-Za-z][A-Za-z0-9_]*){0,4}$`)

	// Matches simple numeric literals such as 0, -42, or 3.14.
	defaultNumRe = regexp.MustCompile(`^-?\d+(?:\.\d+)?$`)

	// Matches single-quoted string literals without backslashes or control characters.
	defaultStrRe = regexp.MustCompile(`^'(?:[^'\\\x00-\x1f\x7f]|'')*'$`)
)

var safeDefaultKeywords = map[string]bool{
	"NULL":                true,
	"TRUE":                true,
	"FALSE":               true,
	"CURRENT_TIMESTAMP":   true,
	"CURRENT_DATE":        true,
	"CURRENT_TIME":        true,
	"NOW()":               true,
	"UUID()":              true,
	"GEN_RANDOM_UUID()":   true,
	"CURRENT_TIMESTAMP()": true,
}

func normalizeDDLEngine(engine string) (string, error) {
	eng := strings.ToLower(strings.TrimSpace(engine))
	switch eng {
	case "mysql", "mariadb", "postgres", "sqlite", "mssql":
		return eng, nil
	default:
		return "", fmt.Errorf("unsupported database engine %q", engine)
	}
}

func validateColumnType(raw string) (string, error) {
	t := strings.Join(strings.Fields(strings.TrimSpace(raw)), " ")
	if t == "" {
		return "", fmt.Errorf("column type is required")
	}
	if len(t) > 64 {
		return "", fmt.Errorf("column type %q exceeds 64 characters", raw)
	}
	if strings.Contains(t, ";") || strings.Contains(t, "--") || strings.Contains(t, "/*") || strings.Contains(t, "*/") {
		return "", fmt.Errorf("unsafe column type %q", raw)
	}
	if !colTypeRe.MatchString(t) {
		return "", fmt.Errorf("invalid column type %q", raw)
	}
	if openIdx := strings.IndexByte(t, '('); openIdx >= 0 {
		if closeIdx := strings.IndexByte(t[openIdx+1:], ')'); closeIdx >= 0 {
			arg := strings.ToUpper(strings.TrimSpace(t[openIdx+1 : openIdx+1+closeIdx]))
			if arg == "MAX" {
				base := strings.ToUpper(strings.TrimSpace(t[:openIdx]))
				if base != "VARCHAR" && base != "NVARCHAR" && base != "VARBINARY" {
					return "", fmt.Errorf("invalid column type %q: (MAX) is only supported for VARCHAR, NVARCHAR, and VARBINARY", raw)
				}
			}
		}
	}
	return t, nil
}

func validateDefaultExpr(raw string) (string, error) {
	d := strings.TrimSpace(raw)
	if d == "" {
		return "", nil
	}
	if len(d) > 128 {
		return "", fmt.Errorf("default expression exceeds 128 characters")
	}
	if strings.ContainsAny(d, ";\r\n\x00") || strings.Contains(d, "--") || strings.Contains(d, "/*") || strings.Contains(d, "*/") {
		return "", fmt.Errorf("unsafe default expression %q", raw)
	}
	upper := strings.ToUpper(d)
	if safeDefaultKeywords[upper] {
		return upper, nil
	}
	if defaultNumRe.MatchString(d) || defaultStrRe.MatchString(d) {
		return d, nil
	}
	return "", fmt.Errorf("unsupported default expression %q", raw)
}

func formatColumnDef(engine string, col ColumnSpec, inlinePK bool) (string, error) {
	qName, err := quoteIdent(engine, strings.TrimSpace(col.Name))
	if err != nil {
		return "", err
	}
	colType, err := validateColumnType(col.Type)
	if err != nil {
		return "", err
	}
	defExpr, err := validateDefaultExpr(col.Default)
	if err != nil {
		return "", err
	}

	var b strings.Builder
	b.WriteString(qName)
	b.WriteByte(' ')
	b.WriteString(colType)
	if !col.Nullable || col.PrimaryKey {
		b.WriteString(" NOT NULL")
	}
	if inlinePK && col.PrimaryKey {
		b.WriteString(" PRIMARY KEY")
	} else if col.Unique && !col.PrimaryKey {
		b.WriteString(" UNIQUE")
	}
	if defExpr != "" {
		b.WriteString(" DEFAULT ")
		b.WriteString(defExpr)
	}
	return b.String(), nil
}

// BuildCreateTableSQL generates a dialect-aware CREATE TABLE statement using
// strict identifier quoting and column type/default validation.
func BuildCreateTableSQL(engine, table string, cols []ColumnSpec) (string, error) {
	eng, err := normalizeDDLEngine(engine)
	if err != nil {
		return "", err
	}
	qTbl, err := quoteTableIdent(eng, strings.TrimSpace(table))
	if err != nil {
		return "", err
	}
	if len(cols) == 0 {
		return "", fmt.Errorf("at least one column is required")
	}

	seen := make(map[string]bool, len(cols))
	pkCols := make([]string, 0, len(cols))
	for _, c := range cols {
		name := strings.TrimSpace(c.Name)
		qName, qerr := quoteIdent(eng, name)
		if qerr != nil {
			return "", qerr
		}
		key := strings.ToLower(name)
		if seen[key] {
			return "", fmt.Errorf("duplicate column %q", name)
		}
		seen[key] = true
		if c.PrimaryKey {
			pkCols = append(pkCols, qName)
		}
	}

	inlinePK := len(pkCols) == 1
	lines := make([]string, 0, len(cols)+1)
	for _, c := range cols {
		def, derr := formatColumnDef(eng, c, inlinePK)
		if derr != nil {
			return "", derr
		}
		lines = append(lines, "  "+def)
	}
	if len(pkCols) > 1 {
		lines = append(lines, "  PRIMARY KEY ("+strings.Join(pkCols, ", ")+")")
	}

	return fmt.Sprintf("CREATE TABLE %s (\n%s\n);", qTbl, strings.Join(lines, ",\n")), nil
}

// BuildAlterTableSQL generates a dialect-aware ALTER TABLE or index DDL statement
// using strict identifier quoting and validation.
func BuildAlterTableSQL(engine, table string, op TableAlterOp) (string, error) {
	eng, err := normalizeDDLEngine(engine)
	if err != nil {
		return "", err
	}
	qTbl, err := quoteTableIdent(eng, strings.TrimSpace(table))
	if err != nil {
		return "", err
	}

	kind := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(op.Kind)), "_", "")
	switch kind {
	case "addcolumn":
		def, derr := formatColumnDef(eng, op.Column, true)
		if derr != nil {
			return "", derr
		}
		if eng == "mssql" {
			return fmt.Sprintf("ALTER TABLE %s ADD %s;", qTbl, def), nil
		}
		return fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s;", qTbl, def), nil

	case "dropcolumn":
		name := strings.TrimSpace(op.ColumnName)
		if name == "" {
			name = strings.TrimSpace(op.Column.Name)
		}
		qCol, qerr := quoteIdent(eng, name)
		if qerr != nil {
			return "", qerr
		}
		return fmt.Sprintf("ALTER TABLE %s DROP COLUMN %s;", qTbl, qCol), nil

	case "renamecolumn":
		oldName := strings.TrimSpace(op.ColumnName)
		if oldName == "" {
			oldName = strings.TrimSpace(op.Column.Name)
		}
		qOld, qerr := quoteIdent(eng, oldName)
		if qerr != nil {
			return "", qerr
		}
		newName := strings.TrimSpace(op.NewColumnName)
		qNew, nerr := quoteIdent(eng, newName)
		if nerr != nil {
			return "", nerr
		}
		if eng == "mssql" {
			rawTbl := strings.TrimSpace(table)
			if !strings.Contains(rawTbl, ".") {
				rawTbl = "dbo." + rawTbl
			}
			return fmt.Sprintf("EXEC sp_rename N%s, N%s, 'COLUMN';", quoteSQLString("mssql", rawTbl+"."+oldName), quoteSQLString("mssql", newName)), nil
		}
		return fmt.Sprintf("ALTER TABLE %s RENAME COLUMN %s TO %s;", qTbl, qOld, qNew), nil

	case "altercolumntype":
		colName := strings.TrimSpace(op.ColumnName)
		if colName == "" {
			colName = strings.TrimSpace(op.Column.Name)
		}
		qCol, qerr := quoteIdent(eng, colName)
		if qerr != nil {
			return "", qerr
		}
		rawType := strings.TrimSpace(op.NewType)
		if rawType == "" {
			rawType = strings.TrimSpace(op.Column.Type)
		}
		colType, terr := validateColumnType(rawType)
		if terr != nil {
			return "", terr
		}
		switch eng {
		case "postgres":
			return fmt.Sprintf("ALTER TABLE %s ALTER COLUMN %s TYPE %s;", qTbl, qCol, colType), nil
		case "mysql", "mariadb":
			return fmt.Sprintf("ALTER TABLE %s MODIFY COLUMN %s %s;", qTbl, qCol, colType), nil
		case "mssql":
			return fmt.Sprintf("ALTER TABLE %s ALTER COLUMN %s %s;", qTbl, qCol, colType), nil
		default:
			return fmt.Sprintf(
				"-- SQLite does not support ALTER COLUMN TYPE directly.\n-- Recreate %s with %s %s and copy rows inside a transaction.",
				qTbl, qCol, colType,
			), nil
		}

	case "addforeignkey":
		colName := strings.TrimSpace(op.ColumnName)
		if colName == "" {
			colName = strings.TrimSpace(op.Column.Name)
		}
		qCol, qerr := quoteIdent(eng, colName)
		if qerr != nil {
			return "", qerr
		}
		qRefTbl, rterr := quoteTableIdent(eng, strings.TrimSpace(op.RefTable))
		if rterr != nil {
			return "", rterr
		}
		qRefCol, rcerr := quoteIdent(eng, strings.TrimSpace(op.RefColumn))
		if rcerr != nil {
			return "", rcerr
		}
		cName := strings.TrimSpace(op.ConstraintName)
		if cName == "" {
			rawTbl := strings.ReplaceAll(strings.TrimSpace(table), ".", "_")
			cName = fmt.Sprintf("fk_%s_%s", rawTbl, colName)
		}
		qCon, cerr := quoteIdent(eng, cName)
		if cerr != nil {
			return "", cerr
		}
		onDel, derr := normalizeFKAction(op.OnDelete)
		if derr != nil {
			return "", derr
		}
		onUpd, uerr := normalizeFKAction(op.OnUpdate)
		if uerr != nil {
			return "", uerr
		}
		clause := fmt.Sprintf("CONSTRAINT %s FOREIGN KEY (%s) REFERENCES %s (%s)", qCon, qCol, qRefTbl, qRefCol)
		if onDel != "" {
			clause += " ON DELETE " + onDel
		}
		if onUpd != "" {
			clause += " ON UPDATE " + onUpd
		}
		if eng == "sqlite" {
			return fmt.Sprintf(
				"-- SQLite cannot add foreign keys via ALTER TABLE.\n-- Include in CREATE TABLE %s:\n--   %s",
				qTbl, clause,
			), nil
		}
		return fmt.Sprintf("ALTER TABLE %s ADD %s;", qTbl, clause), nil

	case "addindex":
		qIdx, qerr := quoteIdent(eng, strings.TrimSpace(op.IndexName))
		if qerr != nil {
			return "", qerr
		}
		if len(op.IndexCols) == 0 {
			return "", fmt.Errorf("index requires at least one column")
		}
		seen := make(map[string]bool, len(op.IndexCols))
		qCols := make([]string, 0, len(op.IndexCols))
		for _, col := range op.IndexCols {
			trimmed := strings.TrimSpace(col)
			qc, cerr := quoteIdent(eng, trimmed)
			if cerr != nil {
				return "", cerr
			}
			key := strings.ToLower(trimmed)
			if seen[key] {
				return "", fmt.Errorf("duplicate index column %q", trimmed)
			}
			seen[key] = true
			qCols = append(qCols, qc)
		}
		uniqueKw := ""
		if op.Unique {
			uniqueKw = "UNIQUE "
		}
		return fmt.Sprintf("CREATE %sINDEX %s ON %s (%s);", uniqueKw, qIdx, qTbl, strings.Join(qCols, ", ")), nil

	case "dropindex":
		qIdx, qerr := quoteIdent(eng, strings.TrimSpace(op.IndexName))
		if qerr != nil {
			return "", qerr
		}
		if isMySQLFamily(eng) || eng == "mssql" {
			return fmt.Sprintf("DROP INDEX %s ON %s;", qIdx, qTbl), nil
		}
		return fmt.Sprintf("DROP INDEX %s;", qIdx), nil

	default:
		return "", fmt.Errorf("unsupported alter operation %q", op.Kind)
	}
}

// ExportSchemaDiffSQL formats a SchemaDiff as a previewable, comment-sanitized
// SQL migration script. It never executes statements against a database.
func ExportSchemaDiffSQL(engine string, diff SchemaDiff) string {
	engLabel := sanitizeSQLComment(strings.ToLower(strings.TrimSpace(engine)))
	if engLabel == "" {
		engLabel = "generic"
	}

	var b strings.Builder
	fmt.Fprintf(&b, "-- dev0 schema diff migration preview (%s)\n", engLabel)
	fmt.Fprintf(&b, "-- Review carefully before running against any database.\n")
	fmt.Fprintf(
		&b,
		"-- Summary: missingInTarget=%d missingInSource=%d columnDiffs=%d\n",
		len(diff.MissingInTarget),
		len(diff.MissingInSource),
		len(diff.ColumnDiffs),
	)

	if len(diff.MissingInTarget) > 0 {
		b.WriteString("--\n-- Tables missing in target:\n")
		for _, tbl := range diff.MissingInTarget {
			fmt.Fprintf(&b, "--   + %s\n", sanitizeSQLComment(tbl))
		}
	}
	if len(diff.MissingInSource) > 0 {
		b.WriteString("--\n-- Tables only in target:\n")
		for _, tbl := range diff.MissingInSource {
			fmt.Fprintf(&b, "--   - %s\n", sanitizeSQLComment(tbl))
		}
	}

	b.WriteByte('\n')
	patch := strings.TrimSpace(diff.PatchPreview)
	if patch == "" {
		b.WriteString("-- Schemas match.\n")
		return b.String()
	}
	b.WriteString(patch)
	b.WriteByte('\n')
	return b.String()
}
