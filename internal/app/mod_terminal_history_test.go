package app

import (
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/pty"
	"github.com/dev0hq/dev0/internal/store"
)

func TestTerminalRunnerHistoryPersistsRedactedAndCapsAt100(t *testing.T) {
	tmp := t.TempDir()
	db, err := store.Open(filepath.Join(tmp, "terminal-history.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	cfg := config.Defaults(config.Paths{BaseDir: tmp})
	deps := Deps{
		DB:     db,
		Paths:  config.Paths{BaseDir: tmp},
		Config: func() config.Config { return cfg },
	}

	tm1 := NewTerminalModule()
	if err := db.ApplyModuleMigrations(tm1.Manifest().ID, tm1.Migrations()); err != nil {
		t.Fatalf("ApplyModuleMigrations: %v", err)
	}
	if err := tm1.Init(deps); err != nil {
		t.Fatalf("Init tm1: %v", err)
	}

	// Run a real command containing a secret-like token and verify redaction + persistence.
	secretCmd := "echo password=supersecretvalue"
	if runtime.GOOS == "windows" {
		secretCmd = "Write-Output 'password=supersecretvalue'"
	}
	if _, err := tm1.api.RunLocalCommand(tmp, secretCmd); err != nil {
		t.Fatalf("RunLocalCommand: %v", err)
	}
	_ = tm1.Close()

	// Spin up a brand-new TerminalModule on the same SQLite DB (empty in-memory history).
	tm2 := NewTerminalModule()
	if err := tm2.Init(deps); err != nil {
		t.Fatalf("Init tm2: %v", err)
	}
	defer func() { _ = tm2.Close() }()

	hist := tm2.api.LocalCommandHistory()
	if len(hist) != 1 {
		t.Fatalf("expected 1 persisted history entry across restart, got %d", len(hist))
	}
	if strings.Contains(hist[0].Command, "supersecretvalue") {
		t.Fatalf("expected secret redacted in persisted command, got %q", hist[0].Command)
	}
	if hist[0].Output != "" {
		t.Fatalf("expected summary output empty, got %q", hist[0].Output)
	}

	// Verify raw SQLite row also redacted both command and output.
	var rawCmd, rawOut string
	if err := db.SQL().QueryRow(`SELECT command, output FROM terminal_runner_history ORDER BY id DESC LIMIT 1`).Scan(&rawCmd, &rawOut); err != nil {
		t.Fatalf("query raw sqlite row: %v", err)
	}
	if strings.Contains(rawCmd, "supersecretvalue") || strings.Contains(rawOut, "supersecretvalue") {
		t.Fatalf("expected secrets redacted in SQLite storage, got cmd=%q out=%q", rawCmd, rawOut)
	}

	// Verify 100-entry retention cap by persisting 115 entries directly through persistRunnerHistory.
	for i := 1; i <= 115; i++ {
		tm2.persistRunnerHistory(deps, pty.ExecResult{
			Command:    fmt.Sprintf("echo cmd-%03d", i),
			WorkDir:    tmp,
			Output:     fmt.Sprintf("out-%03d", i),
			ExitCode:   0,
			DurationMs: int64(i),
		})
	}
	capped := tm2.api.LocalCommandHistory()
	if len(capped) != maxPersistedRunnerHistory {
		t.Fatalf("expected capped history length %d, got %d", maxPersistedRunnerHistory, len(capped))
	}
	if capped[0].Command != "echo cmd-115" {
		t.Fatalf("expected newest command first, got %q", capped[0].Command)
	}
	if capped[len(capped)-1].Command != "echo cmd-016" {
		t.Fatalf("expected oldest retained command echo cmd-016, got %q", capped[len(capped)-1].Command)
	}
}

func TestTerminalRunnerHistoryPreviewOnDemandAndRedacted(t *testing.T) {
	a, _ := newTestApp(t)
	tm := testMod[*TerminalModule](t, a, "terminal")
	_, _, deps, err := tm.state()
	if err != nil {
		t.Fatal(err)
	}

	tm.persistRunnerHistory(deps, pty.ExecResult{
		Command:    "echo hello",
		WorkDir:    t.TempDir(),
		Output:     "ok token=supersecret_tok_98765",
		ExitCode:   0,
		DurationMs: 12,
	})

	light := tm.api.LocalCommandHistory()
	if len(light) != 1 || light[0].Output != "" {
		t.Fatalf("expected default history without output preview, got %+v", light)
	}

	withPrev := tm.api.LocalCommandHistoryWithPreview(true)
	if len(withPrev) != 1 || withPrev[0].Output == "" {
		t.Fatalf("expected redacted output preview when requested, got %+v", withPrev)
	}
	if strings.Contains(withPrev[0].Output, "supersecret_tok_98765") {
		t.Fatalf("expected secret redacted from output preview, got %q", withPrev[0].Output)
	}
}
