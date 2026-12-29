package pty

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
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
		if got := DefaultShellID(); got != "powershell" {
			t.Fatalf("expected DefaultShellID()=powershell on windows, got %q", got)
		}
	} else if got := DefaultShellID(); got == "" {
		t.Fatal("expected non-empty DefaultShellID() on POSIX")
	}
}

func TestLocalShellInjectsRuntimeBinDirsAndContainsTimeout(t *testing.T) {
	sh := NewLocalShell()
	customBin := t.TempDir()
	sh.SetRuntimeBinDirs(func() []string { return []string{customBin} })

	pathCmd := "echo $PATH"
	if runtime.GOOS == "windows" {
		pathCmd = "Write-Output $env:PATH"
	}
	res, err := sh.Run(t.TempDir(), pathCmd)
	if err != nil {
		t.Fatalf("Run PATH check failed: %v", err)
	}
	if !strings.Contains(strings.ToLower(res.Output), strings.ToLower(customBin)) {
		t.Fatalf("expected custom runtime bin dir %q in PATH output, got %q", customBin, res.Output)
	}

	// Verify timeout terminates child process trees cleanly without waiting for full sleep duration.
	sh.execTimeout = 600 * time.Millisecond
	marker := filepath.Join(t.TempDir(), "should-not-finish.txt")
	sleepCmd := "sh -c 'sleep 10; echo done > \"" + marker + "\"'"
	if runtime.GOOS == "windows" {
		sleepCmd = `Start-Process -NoNewWindow -Wait powershell -ArgumentList '-NoProfile','-Command','Start-Sleep -Seconds 10; Set-Content -Path "` + marker + `" -Value done'`
	}
	start := time.Now()
	tRes, err := sh.Run(t.TempDir(), sleepCmd)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("Run timeout command returned unexpected error: %v", err)
	}
	if !strings.Contains(tRes.Output, "timed out") || tRes.ExitCode == 0 {
		t.Fatalf("expected timeout notice and non-zero exit code, got %+v", tRes)
	}
	if elapsed > 6*time.Second {
		t.Fatalf("timeout took too long (%s), child process tree may not have been terminated", elapsed)
	}
	if _, statErr := os.Stat(marker); statErr == nil {
		t.Fatalf("expected child process to be killed before writing marker file %q", marker)
	}
}

func TestMaxSessionsAligned(t *testing.T) {
	if MaxSessions != 32 {
		t.Fatalf("MaxSessions = %d, want 32", MaxSessions)
	}
}
