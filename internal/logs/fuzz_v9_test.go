package logs

import (
	"strings"
	"testing"
)

func FuzzLogExportSanitize(f *testing.F) {
	f.Add("=SUM(A1:A2)", "password=supersecret", "api_key", "sk-1234567890", "csv", "level:err")
	f.Add("+cmd|' /C calc'!A0", "Bearer eyJhbGciOiJIUzI1NiJ9.aaa.bbb", "db_pass", "hunter2", "jsonl", "source:app")
	f.Add("  -1+1", "plain line\nwith newline", "user", "alice", "log", "")
	f.Add("@HYPERLINK(\"http://evil\")", "", "token", "tok_abc", "csv", "since:1h")
	f.Add("\t\r\n=1", "normal ok", "note", "=formula", "ndjson", "invalid::syntax[")
	f.Add("", "", "", "", "unknown", "")

	f.Fuzz(func(t *testing.T, msg, details, fk, fv, format, query string) {
		if len(msg)+len(details)+len(fk)+len(fv)+len(query) > 16<<10 {
			return
		}
		cell := NeutralizeCSVCell(msg)
		if len(msg) > 0 {
			switch msg[0] {
			case '=', '+', '-', '@', '\t', '\r', '\n':
				if !strings.HasPrefix(cell, "'") {
					t.Fatalf("NeutralizeCSVCell(%q) = %q missing leading quote", msg, cell)
				}
			}
		}
		entry := Entry{
			TS:      "2026-01-01T00:00:00Z",
			Source:  "app",
			Level:   "err",
			Message: msg,
			Details: details,
			Raw:     msg,
			Fields:  map[string]string{fk: fv},
		}
		entries := []Entry{entry}
		_, _ = ExportJSONL(entries)
		_, _ = ExportCSV(entries)
		_ = ExportPlain(entries)
		_, _, _ = ExportFiltered(entries, QueryV2Options{Query: query, Limit: 10}, format)
	})
}
