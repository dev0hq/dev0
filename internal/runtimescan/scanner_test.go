package runtimescan

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
)

func TestScanAllResolvesPathAndManaged(t *testing.T) {
	dir1 := t.TempDir()
	dir2 := t.TempDir()
	exe1 := filepath.Join(dir1, "faketool.exe")
	cmd1 := filepath.Join(dir1, "faketool.cmd")
	exe2 := filepath.Join(dir2, "faketool.exe")
	if err := os.WriteFile(exe1, []byte("MZ"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cmd1, []byte("@echo hi"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe2, []byte("MZ"), 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", dir1+string(os.PathListSeparator)+dir2)
	t.Setenv("PATHEXT", ".EXE;.CMD")

	sc := NewScanner(filepath.Join(t.TempDir(), "runtimes"))
	res := sc.ScanAll([]config.ServiceManifest{
		{ID: "ft", BinaryNames: []string{"faketool.exe"}},
		{ID: "empty", BinaryNames: []string{"doesnotexist-xyz"}},
	})
	if len(res["ft"]) != 1 || !strings.EqualFold(res["ft"][0].Path, exe1) {
		t.Fatalf("expected PATH lookup to resolve %q, got %+v", exe1, res["ft"])
	}
	if len(res["empty"]) != 0 {
		t.Fatalf("expected no matches for missing binary, got %+v", res["empty"])
	}
}
