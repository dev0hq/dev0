package store

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestLogFilterPresetsIdempotentMigrationAndCRUD(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "presets.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	if err := db.MigrateLogFilterPresets(); err != nil {
		t.Fatalf("MigrateLogFilterPresets first: %v", err)
	}
	if err := db.MigrateLogFilterPresets(); err != nil {
		t.Fatalf("MigrateLogFilterPresets second (idempotent): %v", err)
	}

	if _, err := db.SaveLogFilterPreset(LogFilterPreset{Name: "   "}); err == nil {
		t.Fatal("expected empty preset name rejected")
	}

	longName := strings.Repeat("x", 100)
	saved, err := db.SaveLogFilterPreset(LogFilterPreset{
		Name:     longName,
		MinLevel: "warn",
		Search:   "timeout",
	})
	if err != nil {
		t.Fatalf("SaveLogFilterPreset: %v", err)
	}
	if saved.ID == "" || len(saved.Name) != 80 || saved.Source != "all" || saved.Level != "all" || saved.CreatedAt == "" {
		t.Fatalf("unexpected normalized preset: %+v", saved)
	}

	// Update existing preset by ID.
	updated, err := db.SaveLogFilterPreset(LogFilterPreset{
		ID:       saved.ID,
		Name:     "Proxy Errors",
		Source:   "proxy",
		Level:    "err",
		MinLevel: "err",
		Search:   "502",
	})
	if err != nil {
		t.Fatalf("update SaveLogFilterPreset: %v", err)
	}
	if updated.ID != saved.ID || updated.Name != "Proxy Errors" || updated.Source != "proxy" {
		t.Fatalf("unexpected updated preset: %+v", updated)
	}

	// Second preset to verify name ordering.
	if _, err := db.SaveLogFilterPreset(LogFilterPreset{Name: "API Warnings", Source: "php"}); err != nil {
		t.Fatalf("save second preset: %v", err)
	}

	list, err := db.ListLogFilterPresets()
	if err != nil {
		t.Fatalf("ListLogFilterPresets: %v", err)
	}
	if len(list) != 2 || list[0].Name != "API Warnings" || list[1].Name != "Proxy Errors" {
		t.Fatalf("unexpected preset list ordering: %+v", list)
	}

	if err := db.DeleteLogFilterPreset(saved.ID); err != nil {
		t.Fatalf("DeleteLogFilterPreset: %v", err)
	}
	after, err := db.ListLogFilterPresets()
	if err != nil {
		t.Fatalf("ListLogFilterPresets after delete: %v", err)
	}
	if len(after) != 1 || after[0].Name != "API Warnings" {
		t.Fatalf("unexpected preset list after delete: %+v", after)
	}
}
