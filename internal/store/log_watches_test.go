package store

import (
	"fmt"
	"path/filepath"
	"testing"
)

func TestLogWatchSetsPersistenceAndCap(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "watches.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	if err := db.SaveLogWatchSet("ws-a", []LogWatchItem{
		{Path: "/logs/a.log", Parser: "nginx"},
		{Path: "/logs/a.log", Parser: "plain"}, // duplicate ignored
		{Path: "/logs/b.log", Parser: ""},
	}); err != nil {
		t.Fatalf("SaveLogWatchSet: %v", err)
	}

	items, err := db.ListLogWatchSets("ws-a")
	if err != nil {
		t.Fatalf("ListLogWatchSets: %v", err)
	}
	if len(items) != 2 || items[0].Parser != "nginx" || items[1].Parser != "auto" {
		t.Fatalf("unexpected items: %+v", items)
	}

	// Scoped per workspace
	other, err := db.ListLogWatchSets("ws-b")
	if err != nil || len(other) != 0 {
		t.Fatalf("expected empty ws-b, got %+v (%v)", other, err)
	}

	if err := db.DeleteLogWatchItem("ws-a", "/logs/a.log"); err != nil {
		t.Fatalf("DeleteLogWatchItem: %v", err)
	}
	items, _ = db.ListLogWatchSets("ws-a")
	if len(items) != 1 || items[0].Path != "/logs/b.log" {
		t.Fatalf("unexpected items after delete: %+v", items)
	}

	// Cap at 16
	many := make([]LogWatchItem, 0, 25)
	for i := 0; i < 25; i++ {
		many = append(many, LogWatchItem{Path: fmt.Sprintf("/logs/f-%02d.log", i)})
	}
	if err := db.SaveLogWatchSet("ws-cap", many); err != nil {
		t.Fatalf("SaveLogWatchSet cap: %v", err)
	}
	capped, _ := db.ListLogWatchSets("ws-cap")
	if len(capped) != maxLogWatchItemsPerWorkspace {
		t.Fatalf("expected %d capped items, got %d", maxLogWatchItemsPerWorkspace, len(capped))
	}
}
