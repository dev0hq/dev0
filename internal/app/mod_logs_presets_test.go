package app

import (
	"testing"
)

func TestLogsAPIFilterPresetsCRUD(t *testing.T) {
	a, _ := newTestApp(t)
	logsAPI := testMod[*LogsModule](t, a, "logs").api

	initial, err := logsAPI.ListLogFilterPresets()
	if err != nil {
		t.Fatalf("initial ListLogFilterPresets: %v", err)
	}
	if len(initial) != 0 {
		t.Fatalf("expected 0 presets initially, got %d", len(initial))
	}

	created, err := logsAPI.SaveLogFilterPreset(LogFilterPreset{
		Name:     "DB Errors",
		Source:   "db",
		MinLevel: "err",
		Search:   "deadlock",
	})
	if err != nil {
		t.Fatalf("SaveLogFilterPreset: %v", err)
	}
	if created.ID == "" || created.Level != "all" {
		t.Fatalf("unexpected created preset: %+v", created)
	}

	list, err := logsAPI.ListLogFilterPresets()
	if err != nil {
		t.Fatalf("ListLogFilterPresets: %v", err)
	}
	if len(list) != 1 || list[0].ID != created.ID || list[0].Search != "deadlock" {
		t.Fatalf("unexpected listed presets: %+v", list)
	}

	if err := logsAPI.DeleteLogFilterPreset(created.ID); err != nil {
		t.Fatalf("DeleteLogFilterPreset: %v", err)
	}
	after, err := logsAPI.ListLogFilterPresets()
	if err != nil {
		t.Fatalf("ListLogFilterPresets after delete: %v", err)
	}
	if len(after) != 0 {
		t.Fatalf("expected 0 presets after delete, got %d", len(after))
	}
}
