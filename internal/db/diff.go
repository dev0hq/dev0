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

func quotePreviewIdentFor(engine, s string) string {
	clean := sanitizeSQLComment(s)
	if isMySQLFamily(engine) {
		return "`" + strings.ReplaceAll(clean, "`", "``") + "`"
	}
	if isMSSQL(engine) {
		return quoteMSSQLIdent(clean)
	}
	return `"` + strings.ReplaceAll(clean, `"`, `""`) + `"`
}

// CompareSchemas computes table and column differences and produces a safe SQL patch preview.
func CompareSchemas(source, target map[string][]ColumnInfo) SchemaDiff {
	return CompareSchemasForEngine(source, target, "")
}

// CompareSchemasForEngine computes full table/column diffs (including drops, nullability,
// defaults, primary keys, and engine-specific quoting).
func CompareSchemasForEngine(source, target map[string][]ColumnInfo, engine string) SchemaDiff {
	diff := SchemaDiff{
		MissingInTarget: []string{},
		MissingInSource: []string{},
		ColumnDiffs:     []string{},
	}
	var sqlLines []string

	srcTables := sortedKeys(source)
	for _, tbl := range srcTables {
		safeTbl := sanitizeSQLComment(tbl)
		qTbl := quotePreviewIdentFor(engine, tbl)
		tgtCols, exists := target[tbl]
		if !exists {
			diff.MissingInTarget = append(diff.MissingInTarget, tbl)
			sqlLines = append(sqlLines, fmt.Sprintf("-- Table %s exists in source only (review CREATE TABLE before applying)", safeTbl))
			continue
		}
		tgtMap := make(map[string]ColumnInfo, len(tgtCols))
		srcMap := make(map[string]ColumnInfo, len(source[tbl]))
		for _, c := range tgtCols {
			tgtMap[strings.ToLower(c.Name)] = c
		}
		for _, sc := range source[tbl] {
			srcMap[strings.ToLower(sc.Name)] = sc
			safeCol := sanitizeSQLComment(sc.Name)
			safeType := sanitizeSQLComment(sc.Type)
			qCol := quotePreviewIdentFor(engine, sc.Name)
			tc, ok := tgtMap[strings.ToLower(sc.Name)]
			if !ok {
				nullClause := ""
				if !sc.Nullable {
					nullClause = " NOT NULL"
				}
				defClause := ""
				if strings.TrimSpace(sc.Default) != "" {
					defClause = " DEFAULT " + sanitizeSQLComment(sc.Default)
				}
				diff.ColumnDiffs = append(diff.ColumnDiffs, fmt.Sprintf("+ %s.%s (%s)", safeTbl, safeCol, safeType))
				sqlLines = append(sqlLines, fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s%s%s;", qTbl, qCol, safeType, nullClause, defClause))
				continue
			}
			if !strings.EqualFold(sc.Type, tc.Type) {
				safeTgtType := sanitizeSQLComment(tc.Type)
				diff.ColumnDiffs = append(diff.ColumnDiffs, fmt.Sprintf("~ %s.%s type: %s -> %s", safeTbl, safeCol, safeTgtType, safeType))
				sqlLines = append(sqlLines, fmt.Sprintf("-- Column type mismatch on %s.%s: target=%s source=%s", safeTbl, safeCol, safeTgtType, safeType))
			}
			if sc.Nullable != tc.Nullable {
				diff.ColumnDiffs = append(diff.ColumnDiffs, fmt.Sprintf("~ %s.%s nullable: %t -> %t", safeTbl, safeCol, tc.Nullable, sc.Nullable))
				sqlLines = append(sqlLines, fmt.Sprintf("-- Nullability mismatch on %s.%s: target nullable=%t source nullable=%t", safeTbl, safeCol, tc.Nullable, sc.Nullable))
			}
			if strings.TrimSpace(sc.Default) != strings.TrimSpace(tc.Default) {
				diff.ColumnDiffs = append(diff.ColumnDiffs, fmt.Sprintf("~ %s.%s default: %q -> %q", safeTbl, safeCol, sanitizeSQLComment(tc.Default), sanitizeSQLComment(sc.Default)))
				sqlLines = append(sqlLines, fmt.Sprintf("-- Default mismatch on %s.%s: target=%q source=%q", safeTbl, safeCol, sanitizeSQLComment(tc.Default), sanitizeSQLComment(sc.Default)))
			}
			if sc.PrimaryKey != tc.PrimaryKey {
				diff.ColumnDiffs = append(diff.ColumnDiffs, fmt.Sprintf("~ %s.%s primaryKey: %t -> %t", safeTbl, safeCol, tc.PrimaryKey, sc.PrimaryKey))
				sqlLines = append(sqlLines, fmt.Sprintf("-- Primary key mismatch on %s.%s: target pk=%t source pk=%t", safeTbl, safeCol, tc.PrimaryKey, sc.PrimaryKey))
			}
		}
		for _, tc := range tgtCols {
			if _, ok := srcMap[strings.ToLower(tc.Name)]; !ok {
				safeCol := sanitizeSQLComment(tc.Name)
				qCol := quotePreviewIdentFor(engine, tc.Name)
				diff.ColumnDiffs = append(diff.ColumnDiffs, fmt.Sprintf("- %s.%s (%s)", safeTbl, safeCol, sanitizeSQLComment(tc.Type)))
				sqlLines = append(sqlLines, fmt.Sprintf("-- Column %s exists in target only: ALTER TABLE %s DROP COLUMN %s;", safeCol, qTbl, qCol))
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
