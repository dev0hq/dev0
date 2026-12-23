package app

import (
	"path/filepath"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/store"
)

func TestWindowSyncV6ListAndBroadcast(t *testing.T) {
	p, err := config.ResolvePaths(filepath.Join(t.TempDir(), "dev0"))
	if err != nil {
		t.Fatal(err)
	}
	if err := p.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults(p)
	db, err := store.Open(p.Database)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	a, err := newAppWithDepsOptions(p, cfg, db, newMemSecrets(), nil, AppOptions{InProcess: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.host.CloseAll() })

	a.registerOpenWindow(daemon.WindowRecord{
		WindowID: "module-database-default",
		ModuleID: "database",
		TargetID: "default",
		Title:    "dev0 — Database",
	})
	wins := a.shellAPI.ListOpenWindows()
	if len(wins) < 2 {
		t.Fatalf("expected main + popped database window, got %+v", wins)
	}

	hub := a.ensureWindowHub()
	ch, cancel, err := hub.Subscribe("module-database-default")
	if err != nil {
		t.Fatal(err)
	}
	defer cancel()

	res, err := a.shellAPI.BroadcastWindowSync("workspace.changed", `{"path":"C:/app","token":"secret123456"}`)
	if err != nil || res.Delivered != 1 || res.Seq == 0 {
		t.Fatalf("BroadcastWindowSync got=%+v err=%v", res, err)
	}
	select {
	case msg := <-ch:
		if msg.Topic != "workspace.changed" {
			t.Fatalf("unexpected topic: %s", msg.Topic)
		}
	default:
		t.Fatal("expected broadcast delivered to subscribed window")
	}

	if _, err := a.shellAPI.BroadcastWindowSync("", "x"); err == nil {
		t.Fatal("expected empty topic error")
	}
}
