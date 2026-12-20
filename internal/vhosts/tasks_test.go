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
}
