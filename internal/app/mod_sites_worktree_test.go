package app

import (
	"database/sql"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/store"
	"github.com/dev0hq/dev0/internal/vhosts"
)

func initTestGitRepoForWorktree(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir repo: %v", err)
	}
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}
	run("init")
	run("config", "user.email", "dev@example.com")
	run("config", "user.name", "Dev")
	run("config", "commit.gpgsign", "false")
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<h1>home</h1>"), 0o644); err != nil {
		t.Fatalf("write index: %v", err)
	}
	run("add", ".")
	run("commit", "-m", "init")
}

func openTestSitesModule(t *testing.T) (*SitesModule, *store.DB, string, string) {
	t.Helper()
	baseDir := t.TempDir()
	wwwRoot := filepath.Join(baseDir, "www")
	certsDir := filepath.Join(baseDir, "certs")
	if err := os.MkdirAll(wwwRoot, 0o755); err != nil {
		t.Fatalf("mkdir www: %v", err)
	}
	if err := os.MkdirAll(certsDir, 0o755); err != nil {
		t.Fatalf("mkdir certs: %v", err)
	}
	dbPath := filepath.Join(baseDir, "dev0.sqlite")
	metaDB, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = metaDB.Close() })

	mod := NewSitesModule()
	if err := mod.Init(Deps{
		Paths: config.Paths{BaseDir: baseDir, CertsDir: certsDir},
		Config: func() config.Config {
			return config.Config{TLD: "test", WWWRoots: []string{wwwRoot}, BindAddress: "127.0.0.1"}
		},
		DB:      metaDB,
		Secrets: newMemSecrets(),
		Log:     func(string, string, string) {},
	}); err != nil {
		t.Fatalf("mod.Init: %v", err)
	}
	t.Cleanup(func() { _ = mod.Close() })
	return mod, metaDB, wwwRoot, certsDir
}

func TestWorktreeStackProvisionListTeardownAndCLI(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available in PATH")
	}
	vhosts.InvalidateSitesCache()
	t.Cleanup(vhosts.InvalidateSitesCache)

	mod, _, wwwRoot, certsDir := openTestSitesModule(t)
	repoDir := filepath.Join(wwwRoot, "myapp")
	initTestGitRepoForWorktree(t, repoDir)

	// Seed parent SQLite DB and .env (not committed to git).
	sqlitePath := filepath.Join(repoDir, "app.sqlite")
	sdb, err := sql.Open("sqlite", "file:"+filepath.ToSlash(sqlitePath))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if _, err := sdb.Exec(`CREATE TABLE posts (id INTEGER PRIMARY KEY); INSERT INTO posts (id) VALUES (1), (2);`); err != nil {
		_ = sdb.Close()
		t.Fatalf("seed posts: %v", err)
	}
	_ = sdb.Close()
	if _, err := vhosts.WriteEnv(repoDir, "APP_URL=http://myapp.test\nDB_CONNECTION=sqlite\nDB_DATABASE=app.sqlite\nKEEP=yes\n"); err != nil {
		t.Fatalf("WriteEnv: %v", err)
	}

	// Provision via CLI verb `worktree up`.
	var wtCmd CLICommand
	found := false
	for _, c := range mod.CLICommands() {
		if c.Name == "worktree" {
			wtCmd = c
			found = true
			break
		}
	}
	if !found {
		t.Fatal("expected worktree command in SitesModule.CLICommands()")
	}

	res, err := wtCmd.Run([]string{"up", "myapp.test", "feat/login", "--clone-db", "--tls"})
	if err != nil {
		t.Fatalf("worktree up: %v", err)
	}
	stack, ok := res.(store.WorktreeStack)
	if !ok {
		t.Fatalf("expected store.WorktreeStack, got %T", res)
	}
	if stack.Domain != "feat-login.myapp.test" {
		t.Fatalf("unexpected domain %q", stack.Domain)
	}
	if !stack.TLSEnabled || stack.CertFile == "" || stack.KeyFile == "" {
		t.Fatalf("expected leaf TLS cert provisioned, got %+v", stack)
	}
	if _, err := os.Stat(stack.CertFile); err != nil {
		t.Fatalf("cert file missing: %v", err)
	}
	if stack.ClonedDBPath == "" {
		t.Fatal("expected cloned SQLite path")
	}
	if _, err := os.Stat(stack.ClonedDBPath); err != nil {
		t.Fatalf("cloned SQLite file missing: %v", err)
	}

	// Verify .env rewritten inside worktree.
	envRaw, err := os.ReadFile(filepath.Join(stack.WorktreePath, ".env"))
	if err != nil {
		t.Fatalf("read worktree .env: %v", err)
	}
	envStr := string(envRaw)
	for _, want := range []string{"APP_URL=https://feat-login.myapp.test", "REDIS_PREFIX=feat_login_", "KEEP=yes", "DB_DATABASE="} {
		if !strings.Contains(envStr, want) {
			t.Errorf("worktree .env missing %q:\n%s", want, envStr)
		}
	}

	// List via CLI.
	listRes, err := wtCmd.Run([]string{"list", "myapp.test"})
	if err != nil {
		t.Fatalf("worktree list: %v", err)
	}
	stacks := listRes.([]store.WorktreeStack)
	if len(stacks) != 1 || stacks[0].ID != stack.ID {
		t.Fatalf("unexpected worktree list: %+v", stacks)
	}

	// Non-forced teardown refuses to discard the untracked .env and keeps the cloned DB intact.
	if _, err := wtCmd.Run([]string{"down", "myapp.test", "feat/login"}); err == nil {
		t.Fatal("expected non-forced teardown to fail while untracked .env exists")
	}
	if _, err := os.Stat(stack.ClonedDBPath); err != nil {
		t.Fatalf("expected cloned SQLite preserved after failed non-forced teardown, err=%v", err)
	}

	// Forced teardown via CLI `worktree down --force` removes worktree, cloned DB, cert, and record.
	if _, err := wtCmd.Run([]string{"down", "myapp.test", "feat/login", "--force"}); err != nil {
		t.Fatalf("worktree down --force: %v", err)
	}
	if _, err := os.Stat(stack.ClonedDBPath); !os.IsNotExist(err) {
		t.Fatalf("expected cloned SQLite removed on teardown, err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(certsDir, stack.Domain+".crt")); !os.IsNotExist(err) {
		t.Fatalf("expected leaf cert removed on teardown, err=%v", err)
	}
	after, err := mod.api.ListWorktreeStacks("")
	if err != nil {
		t.Fatalf("ListWorktreeStacks after teardown: %v", err)
	}
	if len(after) != 0 {
		t.Fatalf("expected 0 stacks after teardown, got %d", len(after))
	}
}

func TestWorktreeStackRefusesProdDBClone(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available in PATH")
	}
	vhosts.InvalidateSitesCache()
	t.Cleanup(vhosts.InvalidateSitesCache)

	baseDir := t.TempDir()
	wwwRoot := filepath.Join(baseDir, "www")
	certsDir := filepath.Join(baseDir, "certs")
	if err := os.MkdirAll(wwwRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(certsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	repoDir := filepath.Join(wwwRoot, "prodapp")
	initTestGitRepoForWorktree(t, repoDir)

	metaDB, err := store.Open(filepath.Join(baseDir, "dev0.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = metaDB.Close() }()

	mod := NewSitesModule()
	if err := mod.Init(Deps{
		Paths:   config.Paths{BaseDir: baseDir, CertsDir: certsDir},
		Config:  func() config.Config { return config.Config{TLD: "test", WWWRoots: []string{wwwRoot}} },
		DB:      metaDB,
		Secrets: newMemSecrets(),
		Log:     func(string, string, string) {},
		ResolveConn: func(id string) (store.DBConnection, string, error) {
			return store.DBConnection{
				ID:           id,
				Label:        "live-prod",
				Engine:       "postgres",
				DatabaseName: "app_prod",
				Env:          "production",
			}, "super-secret", nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = mod.Close() }()

	_, err = mod.api.ProvisionWorktreeStack(WorktreeStackRequest{
		Site:     "prodapp.test",
		Branch:   "feat/safe-guard",
		CloneDB:  true,
		DBConnID: "conn-prod",
	})
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "production") {
		t.Fatalf("expected fail-closed production refusal, got err=%v", err)
	}
}

func TestWorktreeStackCLIArgValidation(t *testing.T) {
	if _, err := parseWorktreeUpArgs([]string{"only-site"}); err == nil {
		t.Error("expected usage error for missing branch")
	}
	if _, err := parseWorktreeUpArgs([]string{"site", "branch", "--bogus"}); err == nil {
		t.Error("expected unknown flag error")
	}
	if _, _, _, err := parseWorktreeDownArgs(nil); err == nil {
		t.Error("expected usage error for empty down args")
	}
	if got := sanitizeCloneDBName("my-app", "feat/very-long-branch-name-exceeding-normal-limits-1234567890"); len(got) > maxDBIdentLen {
		t.Errorf("sanitizeCloneDBName exceeded %d chars: %q (%d)", maxDBIdentLen, got, len(got))
	}
}

func TestWorktreeStackRollsBackWorktreeWhenCloneDatabaseFails(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available in PATH")
	}
	vhosts.InvalidateSitesCache()
	t.Cleanup(vhosts.InvalidateSitesCache)

	baseDir := t.TempDir()
	wwwRoot := filepath.Join(baseDir, "www")
	certsDir := filepath.Join(baseDir, "certs")
	if err := os.MkdirAll(wwwRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(certsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	repoDir := filepath.Join(wwwRoot, "rollbackapp")
	initTestGitRepoForWorktree(t, repoDir)

	missingSQLite := filepath.Join(baseDir, "does-not-exist.sqlite")
	metaDB, err := store.Open(filepath.Join(baseDir, "dev0.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = metaDB.Close() }()

	mod := NewSitesModule()
	if err := mod.Init(Deps{
		Paths:   config.Paths{BaseDir: baseDir, CertsDir: certsDir},
		Config:  func() config.Config { return config.Config{TLD: "test", WWWRoots: []string{wwwRoot}} },
		DB:      metaDB,
		Secrets: newMemSecrets(),
		Log:     func(string, string, string) {},
		ResolveConn: func(id string) (store.DBConnection, string, error) {
			return store.DBConnection{
				ID:       id,
				Label:    "missing-sqlite",
				Engine:   "sqlite",
				FilePath: missingSQLite,
				Env:      "local",
			}, "", nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = mod.Close() }()

	_, err = mod.api.ProvisionWorktreeStack(WorktreeStackRequest{
		Site:     "rollbackapp.test",
		Branch:   "feat/clone-fail",
		CloneDB:  true,
		DBConnID: "conn-missing",
	})
	if err == nil {
		t.Fatal("expected ProvisionWorktreeStack to fail when CloneDatabase fails")
	}

	expectedWT := filepath.Join(wwwRoot, "rollbackapp-feat-clone-fail")
	if _, serr := os.Stat(expectedWT); !os.IsNotExist(serr) {
		t.Fatalf("expected worktree %s to be rolled back on CloneDatabase failure, stat err=%v", expectedWT, serr)
	}
}
