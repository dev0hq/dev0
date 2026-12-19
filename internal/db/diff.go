package db

import (
	"fmt"
	"sort"
	"strings"
)

// SchemaDiff describes structural differences between source (e.g. local) and target (e.g. staging).
type SchemaDiff struct {
	MissingInTarget []string `json:"missingInTarget"` // tables present in source, missing in target
	MissingInSource []string `json:"missingInSource"` // tables present in target, missing in source
	ColumnDiffs     []string `json:"columnDiffs"`
	PatchPreview    string   `json:"patchPreview"` // read-only SQL preview, never auto-executed
}

func sanitizeSQLComment(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r == '\r' || r == '\n' || r < 0x20 || r == 0x7f {
			b.WriteByte(' ')
		} else {
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(b.String())
}

func quotePreviewIdent(s string) string {
	clean := sanitizeSQLComment(s)
	return `"` + strings.ReplaceAll(clean, `"`, `""`) + `"`
}

// CompareSchemas computes table and column differences and produces a safe SQL patch preview.
func CompareSchemas(source, target map[string][]ColumnInfo) SchemaDiff {
	diff := SchemaDiff{
		MissingInTarget: []string{},
		MissingInSource: []string{},
		ColumnDiffs:     []string{},
	}
	var sqlLines []string

	srcTables := sortedKeys(source)
	for _, tbl := range srcTables {
		safeTbl := sanitizeSQLComment(tbl)
		qTbl := quotePreviewIdent(tbl)
		tgtCols, exists := target[tbl]
		if !exists {
			diff.MissingInTarget = append(diff.MissingInTarget, tbl)
			sqlLines = append(sqlLines, fmt.Sprintf("-- Table %s exists in source only (review CREATE TABLE before applying)", safeTbl))
			continue
		}
		tgtMap := make(map[string]ColumnInfo, len(tgtCols))
		for _, c := range tgtCols {
			tgtMap[strings.ToLower(c.Name)] = c
		}
		for _, sc := range source[tbl] {
			safeCol := sanitizeSQLComment(sc.Name)
			safeType := sanitizeSQLComment(sc.Type)
			qCol := quotePreviewIdent(sc.Name)
			tc, ok := tgtMap[strings.ToLower(sc.Name)]
			if !ok {
				diff.ColumnDiffs = append(diff.ColumnDiffs, fmt.Sprintf("+ %s.%s (%s)", safeTbl, safeCol, safeType))
				sqlLines = append(sqlLines, fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s;", qTbl, qCol, safeType))
			} else if !strings.EqualFold(sc.Type, tc.Type) {
				safeTgtType := sanitizeSQLComment(tc.Type)
				diff.ColumnDiffs = append(diff.ColumnDiffs, fmt.Sprintf("~ %s.%s: %s -> %s", safeTbl, safeCol, safeTgtType, safeType))
				sqlLines = append(sqlLines, fmt.Sprintf("-- Column type mismatch on %s.%s: target=%s source=%s", safeTbl, safeCol, safeTgtType, safeType))
			}
		}
	}

	tgtTables := sortedKeys(target)
	for _, tbl := range tgtTables {
		if _, exists := source[tbl]; !exists {
			diff.MissingInSource = append(diff.MissingInSource, tbl)
			sqlLines = append(sqlLines, fmt.Sprintf("-- Table %s exists in target only", sanitizeSQLComment(tbl)))
		}
	}

	if len(sqlLines) == 0 {
		diff.PatchPreview = "-- Schemas match."
	} else {
		diff.PatchPreview = strings.Join(sqlLines, "\n")
	}
	return diff
}

func sortedKeys(m map[string][]ColumnInfo) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
