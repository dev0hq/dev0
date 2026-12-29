package app

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/nodemgr"
	"github.com/dev0hq/dev0/internal/phpmgr"
	"github.com/dev0hq/dev0/internal/store"
	"github.com/dev0hq/dev0/internal/vhosts"
)

func envValue(env []string, key string) (string, bool) {
	for _, entry := range env {
		k, v, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		if runtime.GOOS == "windows" {
			if strings.EqualFold(k, key) {
				return v, true
			}
		} else if k == key {
			return v, true
		}
	}
	return "", false
}

func TestBuildTerminalEnvPerSitePathAndTrustedWorkspaceEnv(t *testing.T) {
	origScanNode := scanNodeVersions
	t.Cleanup(func() { scanNodeVersions = origScanNode })

	tmp := t.TempDir()
	siteDir := filepath.Join(tmp, "www", "shop")
	subDir := filepath.Join(siteDir, "src")
	php83Dir := filepath.Join(tmp, "runtimes", "php-8.3")
	php84Dir := filepath.Join(tmp, "runtimes", "php-8.4")
	node20Dir := filepath.Join(tmp, "runtimes", "node-20")
	node22Dir := filepath.Join(tmp, "runtimes", "node-22")
	globalDir := filepath.Join(tmp, "runtimes", "global")
	for _, d := range []string{subDir, php83Dir, php84Dir, node20Dir, node22Dir, globalDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	if err := os.WriteFile(filepath.Join(siteDir, ".nvmrc"), []byte("20.11\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	manifestJSON := `{"schemaVersion":8,"name":"shop","domain":"shop.test","runtimes":{"php":"8.3"},"env":{"APP_MODE":"staging"}}`
	if err := os.WriteFile(filepath.Join(siteDir, config.WorkspaceManifestFilename), []byte(manifestJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	if isSafeInjectedEnvKey("PATH") || isSafeInjectedEnvKey("LD_PRELOAD") {
		t.Fatal("dangerous env keys must be rejected by isSafeInjectedEnvKey")
	}

	scanNodeVersions = func(_ string) []nodemgr.NodeVersion {
		return []nodemgr.NodeVersion{
			{Version: "22.5.0", Dir: node22Dir, NodeExe: filepath.Join(node22Dir, "node")},
			{Version: "20.11.1", Dir: node20Dir, NodeExe: filepath.Join(node20Dir, "node")},
		}
	}

	db, err := store.Open(filepath.Join(tmp, "test.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer func() { _ = db.Close() }()

	wsMod := NewWorkspacesModule()
	if err := db.ApplyModuleMigrations(wsMod.Manifest().ID, wsMod.Migrations()); err != nil {
		t.Fatal(err)
	}

	cfg := config.Defaults(config.Paths{BaseDir: tmp, RuntimesDir: filepath.Join(tmp, "runtimes")})
	cfg.ActivePHP = "8.4"
	cfg.SiteNodeVersions = map[string]string{}

	deps := Deps{
		DB:     db,
		Paths:  config.Paths{BaseDir: tmp, RuntimesDir: filepath.Join(tmp, "runtimes")},
		Config: func() config.Config { return cfg },
		ListSites: func() []vhosts.Site {
			return []vhosts.Site{{ID: "site-1", Name: "shop", Domain: "shop.test", Path: siteDir}}
		},
		ListPHPVersions: func() []phpmgr.PHPVersion {
			return []phpmgr.PHPVersion{
				{Version: "8.4.1", Dir: php84Dir, PHPExe: filepath.Join(php84Dir, "php")},
				{Version: "8.3.12", Dir: php83Dir, PHPExe: filepath.Join(php83Dir, "php")},
			}
		},
		RuntimeBinDirs: func() []string { return []string{globalDir} },
	}
	if err := wsMod.Init(deps); err != nil {
		t.Fatal(err)
	}

	// 1. Untrusted workspace: per-site PHP + .nvmrc Node + DEV0_SITE/DEV0_DOMAIN present,
	//    but untrusted .dev0.json env MUST NOT be injected.
	envUntrusted := buildTerminalEnvForDeps(deps, subDir)
	pathVal, ok := envValue(envUntrusted, "PATH")
	if !ok {
		t.Fatal("missing PATH in built env")
	}
	idxPHP := strings.Index(strings.ToLower(pathVal), strings.ToLower(php83Dir))
	idxNode := strings.Index(strings.ToLower(pathVal), strings.ToLower(node20Dir))
	idxGlobal := strings.Index(strings.ToLower(pathVal), strings.ToLower(globalDir))
	if idxPHP < 0 || idxNode < 0 || idxGlobal < 0 || idxPHP >= idxGlobal || idxNode >= idxGlobal {
		t.Fatalf("expected site php-8.3 and node-20 ahead of global dir in PATH=%q", pathVal)
	}
	if got, _ := envValue(envUntrusted, "DEV0_SITE"); got != "shop" {
		t.Fatalf("DEV0_SITE = %q, want shop", got)
	}
	if got, _ := envValue(envUntrusted, "DEV0_DOMAIN"); got != "shop.test" {
		t.Fatalf("DEV0_DOMAIN = %q, want shop.test", got)
	}
	if _, leaked := envValue(envUntrusted, "APP_MODE"); leaked {
		t.Fatal("untrusted .dev0.json env var APP_MODE must not be injected")
	}

	// 2. SiteNodeVersions override takes precedence over .nvmrc, and trusted workspace injects .dev0.json env
	//    while still blocking unsafe PATH override inside manifest.env.
	cfg.SiteNodeVersions["shop.test"] = "22"
	if _, err := wsMod.api.TrustWorkspace(siteDir); err != nil {
		t.Fatalf("TrustWorkspace: %v", err)
	}
	envTrusted := buildTerminalEnvForDeps(deps, subDir)
	pathTrusted, _ := envValue(envTrusted, "PATH")
	if !strings.Contains(strings.ToLower(pathTrusted), strings.ToLower(node22Dir)) {
		t.Fatalf("expected SiteNodeVersions node-22 dir in PATH=%q", pathTrusted)
	}
	if strings.Contains(pathTrusted, `C:\evil`) {
		t.Fatalf("manifest env must not overwrite PATH: %q", pathTrusted)
	}
	if got, _ := envValue(envTrusted, "APP_MODE"); got != "staging" {
		t.Fatalf("trusted .dev0.json APP_MODE = %q, want staging", got)
	}

	// 3. Verify LocalShell.Run receives the exact per-site env via TerminalModule.
	tm := NewTerminalModule()
	if err := tm.Init(deps); err != nil {
		t.Fatalf("TerminalModule.Init: %v", err)
	}
	defer func() { _ = tm.Close() }()

	cmd := "echo $DEV0_DOMAIN-$APP_MODE"
	if runtime.GOOS == "windows" {
		cmd = "Write-Output \"$env:DEV0_DOMAIN-$env:APP_MODE\""
	}
	res, err := tm.api.RunLocalCommand(siteDir, cmd)
	if err != nil {
		t.Fatalf("RunLocalCommand: %v", err)
	}
	if !strings.Contains(res.Output, "shop.test-staging") {
		t.Fatalf("expected RunLocalCommand output to contain shop.test-staging, got %q (exit=%d)", res.Output, res.ExitCode)
	}
}

func TestBuildTerminalEnvV9WorkspaceActiveOverlay(t *testing.T) {
	tmp := t.TempDir()
	siteDir := filepath.Join(tmp, "www", "prodapp")
	if err := os.MkdirAll(siteDir, 0o755); err != nil {
		t.Fatal(err)
	}
	v9Manifest := `{"schemaVersion":9,"name":"prodapp","activeOverlay":"prod","overlays":{"prod":{"env":"production"}}}`
	if err := os.WriteFile(filepath.Join(siteDir, config.WorkspaceManifestFilename), []byte(v9Manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults(config.Paths{BaseDir: tmp, RuntimesDir: filepath.Join(tmp, "runtimes")})
	cfg.ActiveOverlay = ""
	deps := Deps{
		Paths:  config.Paths{BaseDir: tmp, RuntimesDir: filepath.Join(tmp, "runtimes")},
		Config: func() config.Config { return cfg },
		ListSites: func() []vhosts.Site {
			return []vhosts.Site{{ID: "s-prod", Name: "prodapp", Domain: "prodapp.test", Path: siteDir}}
		},
	}
	env := buildTerminalEnvForDeps(deps, siteDir)
	if got, _ := envValue(env, "DEV0_OVERLAY"); got != "prod" {
		t.Fatalf("DEV0_OVERLAY = %q, want prod", got)
	}
	if got, _ := envValue(env, "DEV0_OVERLAY_ENV"); got != "production" {
		t.Fatalf("DEV0_OVERLAY_ENV = %q, want production", got)
	}
	if got, _ := envValue(env, "DEV0_SAFE_MODE"); got != "1" {
		t.Fatalf("DEV0_SAFE_MODE = %q, want 1", got)
	}
}
