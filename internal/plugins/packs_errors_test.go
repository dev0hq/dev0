package plugins

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadPacksDetailedSurfacesPerFileErrors(t *testing.T) {
	base := t.TempDir()
	packsDir := filepath.Join(base, PacksDirName)
	if err := os.MkdirAll(packsDir, 0o755); err != nil {
		t.Fatal(err)
	}

	valid := `{"id":"good-pack","name":"Good Pack","version":"1.0.0","httpTemplates":[{"id":"ping","name":"Ping","method":"GET","url":"http://127.0.0.1:8000/ping"}]}`
	if err := os.WriteFile(filepath.Join(packsDir, "01-good.json"), []byte(valid), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(packsDir, "02-broken.json"), []byte(`{"id":"broken","unknownField":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(packsDir, "03-dup.json"), []byte(valid), 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := LoadPacksDetailed(base)
	if err != nil {
		t.Fatalf("LoadPacksDetailed failed: %v", err)
	}
	if len(res.Packs) != 1 || res.Packs[0].ID != "good-pack" {
		t.Fatalf("expected 1 valid pack, got %+v", res.Packs)
	}
	if len(res.Errors) != 2 {
		t.Fatalf("expected 2 per-file pack errors, got %+v", res.Errors)
	}
	if res.Errors[0].File != "02-broken.json" || !strings.Contains(res.Errors[0].Error, "unknown field") {
		t.Fatalf("unexpected error[0]: %+v", res.Errors[0])
	}
	if res.Errors[1].File != "03-dup.json" || !strings.Contains(res.Errors[1].Error, "duplicate pack id") {
		t.Fatalf("unexpected error[1]: %+v", res.Errors[1])
	}
}
