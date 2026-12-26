package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dev0hq/dev0/internal/db"
)

func TestDBAPIFileAnalytics(t *testing.T) {
	m := NewDBModule()
	if err := m.Init(Deps{}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	defer func() { _ = m.Close() }()

	csvPath := filepath.Join(t.TempDir(), "events.csv")
	if err := os.WriteFile(csvPath, []byte("kind,count\nok,5\nerr,2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := m.api.InspectAnalyticsFile(csvPath, "csv")
	if err != nil {
		t.Fatalf("InspectAnalyticsFile: %v", err)
	}
	if info.RowCount != 2 {
		t.Fatalf("expected 2 rows, got %+v", info)
	}
	res, err := m.api.RunFileAnalyticsQuery(db.FileAnalyticsRequest{
		Sources: []db.AnalyticsSourceSpec{{Table: "ev", Path: csvPath}},
		SQL:     "SELECT SUM(CAST(count AS INTEGER)) AS total FROM ev",
	})
	if err != nil {
		t.Fatalf("RunFileAnalyticsQuery: %v", err)
	}
	if res.RowCount != 1 || res.Rows[0][0] != int64(7) {
		t.Fatalf("unexpected sum result: %+v", res)
	}
}
