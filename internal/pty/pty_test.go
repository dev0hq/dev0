package pty

import (
	"runtime"
	"strings"
	"testing"
)

func TestRunRejectsUNCAndRedactsHistory(t *testing.T) {
	sh := NewLocalShell()
	for _, bad := range []string{`\\server\share\dir`, `//server/share/dir`, `\\.\pipe\foo`} {
		if _, err := sh.Run(bad, "echo hi"); err == nil {
			t.Fatalf("expected UNC/device workDir %q rejected", bad)
		}
	}

	cmd := "echo password=supersecretval"
	if _, err := sh.Run(t.TempDir(), cmd); err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	hist := sh.history
	if len(hist) != 1 {
		t.Fatalf("expected 1 history item, got %d", len(hist))
	}
	if strings.Contains(hist[0].Command, "supersecretval") || strings.Contains(hist[0].Output, "supersecretval") {
		t.Fatalf("expected history redacted, got cmd=%q out=%q", hist[0].Command, hist[0].Output)
	}
	summaries := sh.HistorySummaries()
	if len(summaries) != 1 || summaries[0].Output != "" || strings.Contains(summaries[0].Command, "supersecretval") {
		t.Fatalf("unexpected summaries: %+v", summaries)
	}
	if runtime.GOOS == "windows" {
		ps := resolvePowerShellPath()
		if !strings.HasSuffix(strings.ToLower(ps), `\system32\windowspowershell\v1.0\powershell.exe`) {
			t.Fatalf("unexpected resolved PowerShell path: %q", ps)
		}
		shells1 := AvailableShells()
		if len(shells1) == 0 {
			t.Fatal("expected at least one shell option")
		}
		origID := shells1[0].ID
		shells1[0].ID = "mutated"
		shells2 := AvailableShells()
		if shells2[0].ID != origID {
			t.Fatalf("expected cached AvailableShells clone, got %q want %q", shells2[0].ID, origID)
		}
	}
}
