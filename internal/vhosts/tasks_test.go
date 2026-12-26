package vhosts

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDiscoverProjectTasks(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"scripts":{"dev":"vite","build":"vite build"}}`), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "composer.json"), []byte(`{"scripts":{"test":"phpunit","post-autoload-dump":"ignore"}}`), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "artisan"), []byte("#!/usr/bin/env php\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "Makefile"), []byte(".PHONY: test\ntest:\n\tgo test ./...\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "Taskfile.yml"), []byte("version: '3'\ntasks:\n  lint:\n    cmds:\n      - echo lint\n"), 0o644)

	tasks := DiscoverProjectTasks(dir)
	found := make(map[string]bool)
	for _, tk := range tasks {
		found[tk.ID] = true
	}
	for _, want := range []string{"npm:dev", "npm:build", "composer:test", "artisan:route:list", "make:test", "taskfile:lint"} {
		if !found[want] {
			t.Fatalf("expected task %q in %+v", want, tasks)
		}
	}
	if found["composer:post-autoload-dump"] {
		t.Fatalf("expected lifecycle hook skipped")
	}

	// Verify unsafe script keys containing shell metacharacters or leading dashes are dropped.
	_ = os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"scripts":{"safe:build":"vite","bad&calc":"x","bad;id":"x","bad$(whoami)":"x","--eval":"x"}}`), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "composer.json"), []byte(`{"scripts":{"ok_task":"phpunit","evil|cmd":"x","space key":"x"}}`), 0o644)
	filtered := DiscoverProjectTasks(dir)
	filteredIDs := make(map[string]ProjectTask, len(filtered))
	for _, tk := range filtered {
		filteredIDs[tk.ID] = tk
	}
	for _, bad := range []string{"npm:bad&calc", "npm:bad;id", "npm:bad$(whoami)", "npm:--eval", "composer:evil|cmd", "composer:space key"} {
		if _, exists := filteredIDs[bad]; exists {
			t.Fatalf("expected unsafe task key %q to be filtered out", bad)
		}
	}
	argv, err := filteredIDs["npm:safe:build"].Argv()
	if err != nil || len(argv) != 3 || argv[0] != "npm" || argv[1] != "run" || argv[2] != "safe:build" {
		t.Fatalf("unexpected npm Argv: argv=%v err=%v", argv, err)
	}
	if _, err := (ProjectTask{Source: "npm", Name: "bad&calc"}).Argv(); err == nil {
		t.Fatal("expected Argv to reject unsafe task name")
	}
	if _, err := (ProjectTask{Source: "artisan", Name: "tinker"}).Argv(); err == nil {
		t.Fatal("expected Argv to reject non-allowlisted artisan command")
	}
}
