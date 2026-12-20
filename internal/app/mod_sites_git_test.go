package app

import (
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
)

func TestSitesTunnelTokenRPCs(t *testing.T) {
	sec := newMemSecrets()
	var logged []string
	m := NewSitesModule()
	if err := m.Init(Deps{
		Config:  func() config.Config { return config.Config{TLD: "test", WWWRoots: []string{t.TempDir()}} },
		Secrets: sec,
		Log: func(source, level, msg string) {
			logged = append(logged, source+":"+level+":"+msg)
		},
	}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	defer func() { _ = m.Close() }()

	const secret = "tok_secret_value_never_log_123"
	if has, err := m.api.HasTunnelToken("zrok"); err != nil || has {
		t.Fatalf("expected no token initially, got has=%v err=%v", has, err)
	}
	if err := m.api.SetTunnelToken("unknown-provider", secret); err == nil {
		t.Fatal("expected unknown provider rejection")
	}
	if err := m.api.SetTunnelToken("zrok", "   "); err == nil {
		t.Fatal("expected empty token rejection")
	}
	if err := m.api.SetTunnelToken("zrok", "bad\ntoken"); err == nil {
		t.Fatal("expected newline token rejection")
	}
	if err := m.api.SetTunnelToken("zrok", secret); err != nil {
		t.Fatalf("SetTunnelToken: %v", err)
	}
	if has, err := m.api.HasTunnelToken("zrok"); err != nil || !has {
		t.Fatalf("expected has=true after SetTunnelToken, got has=%v err=%v", has, err)
	}
	for _, entry := range logged {
		if strings.Contains(entry, secret) {
			t.Fatalf("secret leaked into log: %s", entry)
		}
	}
	if err := m.api.DeleteTunnelToken("zrok"); err != nil {
		t.Fatalf("DeleteTunnelToken: %v", err)
	}
	if has, err := m.api.HasTunnelToken("zrok"); err != nil || has {
		t.Fatalf("expected has=false after DeleteTunnelToken, got has=%v err=%v", has, err)
	}
}

func TestSitesGitWriteRPCsRejectOutsideWWWRoots(t *testing.T) {
	allowedRoot := t.TempDir()
	outsideDir := t.TempDir()
	m := NewSitesModule()
	if err := m.Init(Deps{
		Config:  func() config.Config { return config.Config{TLD: "test", WWWRoots: []string{allowedRoot}} },
		Secrets: newMemSecrets(),
		Log:     func(string, string, string) {},
	}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	defer func() { _ = m.Close() }()

	if err := m.api.GitStageFiles(outsideDir, []string{"a.txt"}); err == nil {
		t.Error("expected GitStageFiles to reject outside dir")
	}
	if err := m.api.GitUnstageFiles(outsideDir, []string{"a.txt"}); err == nil {
		t.Error("expected GitUnstageFiles to reject outside dir")
	}
	if _, err := m.api.GitCommit(outsideDir, "msg"); err == nil {
		t.Error("expected GitCommit to reject outside dir")
	}
	if err := m.api.GitPush(outsideDir, "origin", "main", false); err == nil {
		t.Error("expected GitPush to reject outside dir")
	}
	if err := m.api.GitFetch(outsideDir, "origin"); err == nil {
		t.Error("expected GitFetch to reject outside dir")
	}
	if err := m.api.GitDeleteBranch(outsideDir, "feat", false); err == nil {
		t.Error("expected GitDeleteBranch to reject outside dir")
	}
	if _, err := m.api.GitListWorktrees(outsideDir); err == nil {
		t.Error("expected GitListWorktrees to reject outside dir")
	}
	if err := m.api.GitRemoveWorktree(allowedRoot, outsideDir, false); err == nil {
		t.Error("expected GitRemoveWorktree to reject outside wtPath")
	}
}
