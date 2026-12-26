package logs

import (
	"encoding/csv"
	"encoding/json"
	"strings"
	"testing"
)

func TestNeutralizeCSVCell(t *testing.T) {
	cases := map[string]string{
		"=CMD|' /C calc'!A0": "'=CMD|' /C calc'!A0",
		"+1+1":               "'+1+1",
		"-2+2":               "'-2+2",
		"@SUM(1+1)":          "'@SUM(1+1)",
		"\tfoo":              "'\tfoo",
		"\rbar":              "'\rbar",
		"\nbaz":              "'\nbaz",
		"\n=1+1":             "'\n=1+1",
		"  \n+1":             "'  \n+1",
		"  =1+1":             "'  =1+1",
		"normal":             "normal",
		"":                   "",
	}
	for in, want := range cases {
		if got := NeutralizeCSVCell(in); got != want {
			t.Errorf("NeutralizeCSVCell(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestExportFilteredJSONLAndCSVRedacted(t *testing.T) {
	entries := []Entry{
		{
			TS:      "2026-12-26T10:00:00Z",
			Source:  "nginx",
			Level:   "err",
			Message: "=HYPERLINK(\"http://evil\") api_key=sk_live_1234567890abcdef1234",
			Raw:     "err api_key=sk_live_1234567890abcdef1234",
			Details: "Authorization: Bearer super-secret-jwt-token",
			Fields:  map[string]string{"token": "mysecretvalue"},
		},
		{
			TS:      "2026-12-26T10:01:00Z",
			Source:  "php",
			Level:   "info",
			Message: "healthy",
			Raw:     "healthy",
		},
	}

	// JSONL filtered to err
	jsonlBytes, count, err := ExportFiltered(entries, QueryV2Options{MinLevel: "warn"}, "jsonl")
	if err != nil {
		t.Fatalf("ExportFiltered jsonl: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected 1 match, got %d", count)
	}
	outJSONL := string(jsonlBytes)
	if strings.Contains(outJSONL, "sk_live_") || strings.Contains(outJSONL, "super-secret-jwt-token") || strings.Contains(outJSONL, "mysecretvalue") {
		t.Fatalf("secret leaked in JSONL export: %s", outJSONL)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(outJSONL)), &decoded); err != nil {
		t.Fatalf("invalid JSONL output: %v (%s)", err, outJSONL)
	}

	// CSV filtered to err with formula neutralization and secret redaction
	csvBytes, count, err := ExportFiltered(entries, QueryV2Options{Source: "nginx"}, "csv")
	if err != nil {
		t.Fatalf("ExportFiltered csv: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected 1 csv match, got %d", count)
	}
	rows, err := csv.NewReader(strings.NewReader(string(csvBytes))).ReadAll()
	if err != nil {
		t.Fatalf("parse CSV: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("expected header + 1 row, got %d", len(rows))
	}
	msgCell := rows[1][3]
	if !strings.HasPrefix(msgCell, "'=") {
		t.Fatalf("expected CSV formula neutralized with leading quote, got %q", msgCell)
	}
	if strings.Contains(msgCell, "sk_live_") || strings.Contains(rows[1][4], "super-secret-jwt-token") || strings.Contains(rows[1][5], "mysecretvalue") {
		t.Fatalf("secret leaked in CSV export: %+v", rows[1])
	}
}
