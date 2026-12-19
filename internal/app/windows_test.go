package app

import "testing"

func TestParseSSHCtxMenuData(t *testing.T) {
	hostID, winName := parseSSHCtxMenuData(`{"hostId":"prod-1","window":"module-ssh-prod-1"}`)
	if hostID != "prod-1" || winName != "module-ssh-prod-1" {
		t.Fatalf("unexpected JSON parse: hostId=%q window=%q", hostID, winName)
	}

	hostID, winName = parseSSHCtxMenuData(`{"hostId":"dev-1","window":""}`)
	if hostID != "dev-1" || winName != "main" {
		t.Fatalf("expected blank window to default to main, got hostId=%q window=%q", hostID, winName)
	}

	hostID, winName = parseSSHCtxMenuData("legacy-host")
	if hostID != "legacy-host" || winName != "main" {
		t.Fatalf("unexpected legacy parse: hostId=%q window=%q", hostID, winName)
	}

	hostID, winName = parseSSHCtxMenuData("   ")
	if hostID != "" || winName != "main" {
		t.Fatalf("expected empty hostId for blank input, got hostId=%q window=%q", hostID, winName)
	}
}

func TestWindowControlGuards(t *testing.T) {
	a, _ := newTestApp(t)

	if err := a.WindowControl("main", "bogus"); err == nil {
		t.Fatal("expected unsupported action error for main window")
	}
	if err := a.WindowControl("module-database-conn1", "minimize"); err == nil {
		t.Fatal("expected unavailable error when desktop runtime is absent")
	}
	if err := a.WindowControl("other-window", "close"); err == nil {
		t.Fatal("expected error for disallowed window target")
	}
	if got := a.resolveWindow("module-ssh-default"); got != nil {
		t.Fatalf("expected nil window without runtime, got %v", got)
	}
}
