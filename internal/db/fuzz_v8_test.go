package db

import (
	"strings"
	"testing"
)

func FuzzCronScheduleField(f *testing.F) {
	seeds := []struct {
		expr string
		val  int
	}{
		{"*", 0},
		{"*/15", 30},
		{"5/10", 15},
		{"0-30/5", 20},
		{"1,3,5,7", 5},
		{"0 2 * * *", 2},
		{"5/10 0-23/2 1-28 * 1-5", 10},
		{"*/0", 0},
		{"999-1", 0},
		{"-1", 0},
		{"1,,2", 2},
		{"", 0},
	}
	for _, s := range seeds {
		f.Add(s.expr, s.val)
	}

	f.Fuzz(func(t *testing.T, field string, val int) {
		if len(field) > 256 {
			return
		}
		valid := validCronField(field, 0, 59)
		// matchCronField assumes callers pass in-range calendar fields (e.g. t.Minute());
		// fast-path "*" intentionally returns true without re-checking bounds.
		matched := matchCronField(field, val, 0, 59)
		if valid && matched && field != "*" && (val < 0 || val > 59) {
			t.Fatalf("matchCronField(%q, %d, 0, 59) matched out-of-range value", field, val)
		}
		_ = ValidateBackupScheduleCron(field)
	})
}

func FuzzExportRowsSanitize(f *testing.F) {
	seeds := []struct {
		col string
		c1  string
		c2  string
	}{
		{"name", "alice", "=SUM(A1:A2)"},
		{"=col", "+1+1", "-2-2"},
		{"@hdr", "@HYPERLINK(\"http://evil\")", "-42.5"},
		{"\ttab", "\rcr", "line1\nline2\t\\slash"},
		{"md", "a|b", "  =cmd|' /C calc'!A0"},
		{"", "", ""},
		{"a\x00b", "\v+cmd", "\f@calc"},
	}
	for _, s := range seeds {
		f.Add(s.col, s.c1, s.c2)
	}

	f.Fuzz(func(t *testing.T, col, c1, c2 string) {
		if len(col)+len(c1)+len(c2) > 8<<10 {
			return
		}
		san := sanitizeCSVCell(c1)
		if len(c1) > 0 {
			switch c1[0] {
			case '=', '+', '@', '\t', '\r':
				if !strings.HasPrefix(san, "'") {
					t.Fatalf("sanitizeCSVCell(%q) = %q missing formula prefix", c1, san)
				}
			}
		}

		cols := []string{col, "val"}
		rows := [][]any{{c1, c2}, {nil, 123}}
		tsv := formatRowsTSV(cols, rows)
		if strings.Count(tsv, "\n") != len(rows) {
			t.Fatalf("formatRowsTSV emitted unexpected newline count for %d rows", len(rows))
		}
		_ = formatRowsMarkdown(cols, rows)
	})
}
