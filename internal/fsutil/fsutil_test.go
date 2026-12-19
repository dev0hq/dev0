package fsutil

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestReadFileCapped(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "sample.txt")
	if err := os.WriteFile(p, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := ReadFileCapped(p, 5)
	if err != nil || string(got) != "hello" {
		t.Fatalf("expected hello, got %q err=%v", got, err)
	}
	if _, err := ReadFileCapped(p, 4); err == nil {
		t.Fatal("expected size limit error")
	}
}

func TestReadDirCapped(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"a", "b", "c"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := ReadDirCapped(dir, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("expected 2 entries, got %d", len(entries))
	}
}

func TestWriteAtomicTemp(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "out.txt")
	if err := WriteAtomicTemp(dir, ".out-*.tmp", target, []byte("payload"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(target)
	if err != nil || string(got) != "payload" {
		t.Fatalf("unexpected content %q err=%v", got, err)
	}
}

func TestUniqueBackupPathAndPrune(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "app.ini")
	if err := os.WriteFile(base, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	first := UniqueBackupPath(base)
	if err := os.WriteFile(first, []byte("1"), 0o644); err != nil {
		t.Fatal(err)
	}
	second := UniqueBackupPath(base)
	if second == first {
		t.Fatalf("expected non-colliding backup path, got %q", second)
	}

	now := time.Now()
	for i, name := range []string{"app.ini.bak-1", "app.ini.bak-2", "app.ini.bak-3"} {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("b"), 0o644); err != nil {
			t.Fatal(err)
		}
		ts := now.Add(time.Duration(i) * time.Minute)
		_ = os.Chtimes(p, ts, ts)
	}
	PruneBackups(dir, "app.ini.bak-", 2)
	remaining, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	bakCount := 0
	for _, e := range remaining {
		if e.Name() == "app.ini.bak-1" {
			t.Fatal("expected oldest backup app.ini.bak-1 to be pruned")
		}
		if len(e.Name()) > 12 && e.Name()[:12] == "app.ini.bak-" {
			bakCount++
		}
	}
	if bakCount != 2 {
		t.Fatalf("expected 2 backups remaining, got %d", bakCount)
	}
}
