package db

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/store"
)

func TestFindDumpToolInExtraDir(t *testing.T) {
	tmp := t.TempDir()
	fake := filepath.Join(tmp, "mysqldump.exe")
	if err := os.WriteFile(fake, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := FindDumpTool("mysql", []string{tmp})
	if err != nil || got != fake {
		t.Fatalf("expected %s, got %s (%v)", fake, got, err)
	}
}

func TestDumpDatabaseGuards(t *testing.T) {
	tmp := t.TempDir()
	fake := filepath.Join(tmp, "mysqldump.exe")
	if err := os.WriteFile(fake, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := DumpDatabase(store.DBConnection{Engine: "mysql", SSHHostID: "ssh1", DatabaseName: "app"}, "", tmp, []string{tmp}); err == nil || !strings.Contains(err.Error(), "SSH") {
		t.Fatalf("expected SSH dump refused, got %v", err)
	}
	if _, err := DumpDatabase(store.DBConnection{Engine: "mysql", Host: "127.0.0.1", DatabaseName: ""}, "", tmp, []string{tmp}); err == nil {
		t.Fatal("expected empty MySQL databaseName refused")
	}
	if _, err := DumpDatabase(store.DBConnection{Engine: "mysql", Host: "--evil", DatabaseName: "app"}, "", tmp, []string{tmp}); err == nil {
		t.Fatal("expected leading-dash host refused")
	}
	if _, err := DumpDatabase(store.DBConnection{Engine: "postgres", Host: "127.0.0.1", DatabaseName: "postgres://evil/db"}, "", tmp, []string{tmp}); err == nil {
		t.Fatal("expected postgres URI databaseName refused")
	}
}
