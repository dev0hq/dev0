package db

import (
	"bytes"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// FormatRows serializes tabular query rows into insert, update, tsv, markdown, csv, or json
// with strict dialect-aware escaping and identifier validation.
func FormatRows(engine, table string, columns []string, rows [][]any, pkCols []string, format string) (string, error) {
	if len(columns) == 0 {
		return "", fmt.Errorf("at least one column is required")
	}
	fmtLower := strings.ToLower(strings.TrimSpace(format))
	switch fmtLower {
	case "insert":
		return formatRowsInsert(engine, table, columns, rows)
	case "update":
		return formatRowsUpdate(engine, table, columns, rows, pkCols)
	case "tsv":
		return formatRowsTSV(columns, rows), nil
	case "markdown":
		return formatRowsMarkdown(columns, rows), nil
	case "csv":
		return formatRowsCSV(columns, rows)
	case "json":
		return formatRowsJSON(columns, rows)
	default:
		return "", fmt.Errorf("unsupported row export format %q (expected insert, update, tsv, markdown, csv, or json)", format)
	}
}

func rowCell(row []any, idx int) any {
	if idx < 0 || idx >= len(row) {
		return nil
	}
	return row[idx]
}

func formatCellText(v any) string {
	switch val := v.(type) {
	case nil:
		return ""
	case []byte:
		if utf8.Valid(val) {
			return string(val)
		}
		return "0x" + hex.EncodeToString(val)
	case time.Time:
		return val.UTC().Format(time.RFC3339)
	default:
		return fmt.Sprint(val)
	}
}

func formatRowsInsert(engine, table string, columns []string, rows [][]any) (string, error) {
	eng, err := normalizeDDLEngine(engine)
	if err != nil {
		return "", err
	}
	qTbl, err := quoteTableIdent(eng, strings.TrimSpace(table))
	if err != nil {
		return "", err
	}
	qCols := make([]string, len(columns))
	for i, c := range columns {
		qc, cerr := quoteIdent(eng, strings.TrimSpace(c))
		if cerr != nil {
			return "", cerr
		}
		qCols[i] = qc
	}
	if len(rows) == 0 {
		return "", nil
	}

	prefix := "INSERT INTO " + qTbl + " (" + strings.Join(qCols, ", ") + ") VALUES ("
	var b strings.Builder
	for i, row := range rows {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(prefix)
		for ci := range columns {
			if ci > 0 {
				b.WriteString(", ")
			}
			b.WriteString(formatSQLLiteral(eng, rowCell(row, ci)))
		}
		b.WriteString(");")
	}
	return b.String(), nil
}

func formatRowsUpdate(engine, table string, columns []string, rows [][]any, pkCols []string) (string, error) {
	eng, err := normalizeDDLEngine(engine)
	if err != nil {
		return "", err
	}
	qTbl, err := quoteTableIdent(eng, strings.TrimSpace(table))
	if err != nil {
		return "", err
	}
	if len(pkCols) == 0 {
		return "", fmt.Errorf("UPDATE export requires at least one primary key column")
	}

	qCols := make([]string, len(columns))
	colIdxByLower := make(map[string]int, len(columns))
	for i, c := range columns {
		trimmed := strings.TrimSpace(c)
		qc, cerr := quoteIdent(eng, trimmed)
		if cerr != nil {
			return "", cerr
		}
		qCols[i] = qc
		colIdxByLower[strings.ToLower(trimmed)] = i
	}

	pkSet := make(map[int]bool, len(pkCols))
	pkIndices := make([]int, 0, len(pkCols))
	for _, pk := range pkCols {
		trimmed := strings.TrimSpace(pk)
		idx, ok := colIdxByLower[strings.ToLower(trimmed)]
		if !ok {
			return "", fmt.Errorf("primary key column %q not found in result columns", pk)
		}
		if !pkSet[idx] {
			pkSet[idx] = true
			pkIndices = append(pkIndices, idx)
		}
	}

	setIndices := make([]int, 0, len(columns))
	for i := range columns {
		if !pkSet[i] {
			setIndices = append(setIndices, i)
		}
	}
	if len(setIndices) == 0 {
		for i := range columns {
			setIndices = append(setIndices, i)
		}
	}
	if len(rows) == 0 {
		return "", nil
	}

	var b strings.Builder
	for ri, row := range rows {
		if ri > 0 {
			b.WriteByte('\n')
		}
		b.WriteString("UPDATE ")
		b.WriteString(qTbl)
		b.WriteString(" SET ")
		for si, ci := range setIndices {
			if si > 0 {
				b.WriteString(", ")
			}
			b.WriteString(qCols[ci])
			b.WriteString(" = ")
			b.WriteString(formatSQLLiteral(eng, rowCell(row, ci)))
		}
		b.WriteString(" WHERE ")
		for wi, ci := range pkIndices {
			if wi > 0 {
				b.WriteString(" AND ")
			}
			val := rowCell(row, ci)
			b.WriteString(qCols[ci])
			if val == nil {
				b.WriteString(" IS NULL")
			} else {
				b.WriteString(" = ")
				b.WriteString(formatSQLLiteral(eng, val))
			}
		}
		b.WriteByte(';')
	}
	return b.String(), nil
}

var tsvReplacer = strings.NewReplacer(
	`\`, `\\`,
	"\t", `\t`,
	"\r", `\r`,
	"\n", `\n`,
)

func formatRowsTSV(columns []string, rows [][]any) string {
	var b strings.Builder
	for i, c := range columns {
		if i > 0 {
			b.WriteByte('\t')
		}
		b.WriteString(tsvReplacer.Replace(sanitizeCSVCell(c)))
	}
	for _, row := range rows {
		b.WriteByte('\n')
		for ci := range columns {
			if ci > 0 {
				b.WriteByte('\t')
			}
			b.WriteString(tsvReplacer.Replace(sanitizeCSVCell(formatCellText(rowCell(row, ci)))))
		}
	}
	return b.String()
}

var mdReplacer = strings.NewReplacer(
	"|", `\|`,
	"\r\n", "<br>",
	"\r", "<br>",
	"\n", "<br>",
)

func formatRowsMarkdown(columns []string, rows [][]any) string {
	var b strings.Builder
	b.WriteByte('|')
	for _, c := range columns {
		b.WriteByte(' ')
		b.WriteString(mdReplacer.Replace(c))
		b.WriteString(" |")
	}
	b.WriteString("\n|")
	for range columns {
		b.WriteString(" --- |")
	}
	for _, row := range rows {
		b.WriteString("\n|")
		for ci := range columns {
			b.WriteByte(' ')
			b.WriteString(mdReplacer.Replace(formatCellText(rowCell(row, ci))))
			b.WriteString(" |")
		}
	}
	return b.String()
}

func formatRowsCSV(columns []string, rows [][]any) (string, error) {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	hdr := make([]string, len(columns))
	for i, c := range columns {
		hdr[i] = sanitizeCSVCell(c)
	}
	if err := w.Write(hdr); err != nil {
		return "", err
	}
	rec := make([]string, len(columns))
	for _, row := range rows {
		for ci := range columns {
			rec[ci] = sanitizeCSVCell(formatCellText(rowCell(row, ci)))
		}
		if err := w.Write(rec); err != nil {
			return "", err
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return "", err
	}
	return buf.String(), nil
}

func formatRowsJSON(columns []string, rows [][]any) (string, error) {
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		obj := make(map[string]any, len(columns))
		for ci, col := range columns {
			v := rowCell(row, ci)
			if b, ok := v.([]byte); ok {
				if utf8.Valid(b) {
					obj[col] = string(b)
				} else {
					obj[col] = "0x" + hex.EncodeToString(b)
				}
			} else {
				obj[col] = v
			}
		}
		out = append(out, obj)
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(out); err != nil {
		return "", err
	}
	return strings.TrimSuffix(buf.String(), "\n"), nil
}
