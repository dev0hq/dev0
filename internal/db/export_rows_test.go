package db

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestFormatRowsAllFormats(t *testing.T) {
	cols := []string{"id", "name", "note"}
	rows := [][]any{
		{int64(1), "O'Brien", "line1\nline2\t|pipe"},
		{int64(2), nil, []byte{0xff, 0xfe}},
	}

	// INSERT (MySQL vs Postgres)
	myIns, err := FormatRows("mysql", "users", cols, rows, nil, "insert")
	if err != nil {
		t.Fatalf("insert mysql: %v", err)
	}
	if !strings.Contains(myIns, "INSERT INTO `users` (`id`, `name`, `note`) VALUES (1, 'O''Brien', 'line1\\nline2\t|pipe');") {
		t.Fatalf("unexpected mysql insert:\n%s", myIns)
	}
	if !strings.Contains(myIns, "X'fffe'") {
		t.Fatalf("expected mysql hex literal:\n%s", myIns)
	}

	pgIns, err := FormatRows("postgres", "public.users", cols, rows, nil, "insert")
	if err != nil {
		t.Fatalf("insert postgres: %v", err)
	}
	if !strings.Contains(pgIns, `INSERT INTO "public"."users" ("id", "name", "note") VALUES (1, 'O''Brien', E'line1\nline2`) {
		t.Fatalf("unexpected postgres insert:\n%s", pgIns)
	}
	if !strings.Contains(pgIns, `'\xfffe'`) {
		t.Fatalf("expected postgres bytea literal:\n%s", pgIns)
	}

	// UPDATE
	upd, err := FormatRows("sqlite", "users", cols, rows, []string{"id"}, "update")
	if err != nil {
		t.Fatalf("update sqlite: %v", err)
	}
	if !strings.Contains(upd, `UPDATE "users" SET "name" = 'O''Brien',`) || !strings.Contains(upd, `WHERE "id" = 1;`) {
		t.Fatalf("unexpected update:\n%s", upd)
	}
	if !strings.Contains(upd, `SET "name" = NULL,`) || !strings.Contains(upd, `WHERE "id" = 2;`) {
		t.Fatalf("unexpected second update row:\n%s", upd)
	}

	// UPDATE with NULL PK uses IS NULL
	updNullPK, err := FormatRows("sqlite", "users", []string{"id", "name"}, [][]any{{nil, "ghost"}}, []string{"id"}, "update")
	if err != nil || !strings.Contains(updNullPK, `WHERE "id" IS NULL;`) {
		t.Fatalf("expected IS NULL in PK where clause: %q (%v)", updNullPK, err)
	}

	// TSV
	tsv, err := FormatRows("sqlite", "users", cols, rows, nil, "tsv")
	if err != nil {
		t.Fatalf("tsv: %v", err)
	}
	if !strings.HasPrefix(tsv, "id\tname\tnote\n") || !strings.Contains(tsv, `line1\nline2\t|pipe`) {
		t.Fatalf("unexpected tsv:\n%s", tsv)
	}

	// Markdown
	md, err := FormatRows("sqlite", "users", cols, rows, nil, "markdown")
	if err != nil {
		t.Fatalf("markdown: %v", err)
	}
	if !strings.Contains(md, "| id | name | note |\n| --- | --- | --- |") || !strings.Contains(md, `line1<br>line2	\|pipe`) {
		t.Fatalf("unexpected markdown:\n%s", md)
	}

	// CSV
	csvOut, err := FormatRows("sqlite", "users", cols, [][]any{{1, "=SUM(A1)", "hi"}}, nil, "csv")
	if err != nil {
		t.Fatalf("csv: %v", err)
	}
	if !strings.Contains(csvOut, "'=SUM(A1)") {
		t.Fatalf("expected CSV formula sanitization, got:\n%s", csvOut)
	}

	// JSON
	jsonOut, err := FormatRows("sqlite", "users", cols, rows, nil, "json")
	if err != nil {
		t.Fatalf("json: %v", err)
	}
	var parsed []map[string]any
	if err := json.Unmarshal([]byte(jsonOut), &parsed); err != nil {
		t.Fatalf("invalid JSON output: %v\n%s", err, jsonOut)
	}
	if len(parsed) != 2 || parsed[1]["note"] != "0xfffe" {
		t.Fatalf("unexpected parsed JSON: %+v", parsed)
	}
}

func TestFormatRowsTSVFormulaNeutralization(t *testing.T) {
	cols := []string{"=hdr", "val"}
	rows := [][]any{
		{"=SUM(A1)", "+CMD('calc')"},
		{"-1+1", "@evil"},
		{"\t=TAB", "\r=CR"},
		{"-42", "plain"},
	}
	tsv, err := FormatRows("sqlite", "items", cols, rows, nil, "tsv")
	if err != nil {
		t.Fatalf("tsv: %v", err)
	}
	lines := strings.Split(tsv, "\n")
	if len(lines) != 5 {
		t.Fatalf("expected 5 TSV lines, got %d:\n%s", len(lines), tsv)
	}
	expected := []string{
		"'=hdr\tval",
		"'=SUM(A1)\t'+CMD('calc')",
		"'-1+1\t'@evil",
		`'\t=TAB` + "\t" + `'\r=CR`,
		"-42\tplain",
	}
	for i, w := range expected {
		if lines[i] != w {
			t.Errorf("line %d: got %q, want %q", i, lines[i], w)
		}
	}
}

func TestFormatRowsErrors(t *testing.T) {
	if _, err := FormatRows("sqlite", "users", nil, nil, nil, "json"); err == nil {
		t.Fatal("expected error for empty columns")
	}
	if _, err := FormatRows("sqlite", "users", []string{"id"}, [][]any{{1}}, nil, "xml"); err == nil {
		t.Fatal("expected error for unsupported format")
	}
	if _, err := FormatRows("sqlite", "users", []string{"id"}, [][]any{{1}}, nil, "update"); err == nil {
		t.Fatal("expected error for missing pkCols in update format")
	}
	if _, err := FormatRows("sqlite", "users", []string{"id"}, [][]any{{1}}, []string{"missing"}, "update"); err == nil {
		t.Fatal("expected error for unknown pkCol")
	}
	if _, err := FormatRows("sqlite", "users; DROP TABLE x", []string{"id"}, [][]any{{1}}, nil, "insert"); err == nil {
		t.Fatal("expected error for unsafe table ident")
	}
}
