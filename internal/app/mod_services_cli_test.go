package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/phpmgr"
	"github.com/dev0hq/dev0/internal/services"
	"github.com/dev0hq/dev0/internal/store"
)

func TestServicesCLICommandsParity(t *testing.T) {
	base := t.TempDir()
	paths := config.Paths{
		BaseDir:     base,
		ServicesDir: filepath.Join(base, "services.d"),
		LogsDir:     filepath.Join(base, "logs"),
		RuntimesDir: filepath.Join(base, "runtimes"),
		CertsDir:    filepath.Join(base, "certs"),
	}
	for _, d := range []string{paths.ServicesDir, paths.LogsDir, paths.RuntimesDir, paths.CertsDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	db, err := store.Open(filepath.Join(base, "dev0.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	mod := NewServicesModule()
	if err := db.ApplyModuleMigrations("services", mod.Migrations()); err != nil {
		t.Fatalf("ApplyModuleMigrations: %v", err)
	}
	cfg := config.Defaults(paths)
	cfg.BindAddress = "127.0.0.1"
	cfg.RuntimeDir = paths.RuntimesDir

	phpStub := filepath.Join(base, "php-cgi.exe")
	if err := os.WriteFile(phpStub, []byte("stub"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := mod.Init(Deps{
		Paths:  paths,
		DB:     db,
		Config: func() config.Config { return cfg },
		Log:    func(_, _, _ string) {},
		ListPHPVersions: func() []phpmgr.PHPVersion {
			return []phpmgr.PHPVersion{{Version: "8.3", CGIExe: phpStub, Port: 49283}}
		},
	}); err != nil {
		t.Fatalf("ServicesModule.Init: %v", err)
	}
	defer func() { _ = mod.Close() }()
	// Clear manifests so start-all/stop-all test the CLI verb without launching host binaries.
	mod.svcMgr.UpdateManifests(nil)

	cmds := mod.CLICommands()
	if len(cmds) != 1 || cmds[0].Name != "services" {
		t.Fatalf("unexpected CLICommands: %+v", cmds)
	}
	run := cmds[0].Run

	// start-all and stop-all return service status slice cleanly.
	if out, err := run([]string{"start-all"}); err != nil {
		t.Fatalf("services start-all: %v", err)
	} else if _, ok := out.([]services.ServiceStatus); !ok {
		t.Fatalf("expected []ServiceStatus from start-all, got %T", out)
	}
	if out, err := run([]string{"stop-all"}); err != nil {
		t.Fatalf("services stop-all: %v", err)
	} else if _, ok := out.([]services.ServiceStatus); !ok {
		t.Fatalf("expected []ServiceStatus from stop-all, got %T", out)
	}

	// pools list / sync / stop / usage checks.
	if out, err := run([]string{"pools"}); err != nil {
		t.Fatalf("services pools: %v", err)
	} else if list, ok := out.([]services.PHPPoolStatus); !ok || len(list) != 1 || list[0].Version != "8.3" {
		t.Fatalf("unexpected pools output: %#v", out)
	}
	if _, err := run([]string{"pools", "sync"}); err != nil {
		t.Fatalf("services pools sync: %v", err)
	}
	if out, err := run([]string{"pools", "stop", "8.3"}); err != nil {
		t.Fatalf("services pools stop 8.3: %v", err)
	} else if m, ok := out.(map[string]any); !ok || m["ok"] != true {
		t.Fatalf("unexpected pools stop output: %#v", out)
	}
	if _, err := run([]string{"pools", "start"}); err == nil {
		t.Fatal("expected usage error for pools start without version")
	}
	if _, err := run([]string{"pools", "start", "8.3", "notanint"}); err == nil {
		t.Fatal("expected error for invalid workers count")
	}
	if _, err := run([]string{"pools", "bogus"}); err == nil {
		t.Fatal("expected error for unknown pools action")
	}

	// SetPHPPoolWorkers clamps 1..4 cleanly.
	updatedPools, err := mod.api.SetPHPPoolWorkers("8.3", 9)
	if err != nil {
		t.Fatalf("SetPHPPoolWorkers: %v", err)
	}
	if len(updatedPools) != 1 || updatedPools[0].Workers != 4 {
		t.Fatalf("expected clamped workers=4, got %+v", updatedPools)
	}

	// jobs list / runs / run / usage checks.
	saved, err := mod.api.SaveScheduledJob(services.ScheduledJob{
		Name:     "Heartbeat",
		Command:  "echo ok",
		WorkDir:  base,
		Schedule: "* * * * *",
		Enabled:  true,
	})
	if err != nil {
		t.Fatalf("SaveScheduledJob: %v", err)
	}
	if out, err := run([]string{"jobs"}); err != nil {
		t.Fatalf("services jobs: %v", err)
	} else if jobs, ok := out.([]services.ScheduledJob); !ok || len(jobs) != 1 || jobs[0].ID != saved.ID {
		t.Fatalf("unexpected jobs list: %#v", out)
	}
	if out, err := run([]string{"jobs", "runs", saved.ID}); err != nil {
		t.Fatalf("services jobs runs: %v", err)
	} else if _, ok := out.([]services.ScheduledJobRun); !ok {
		t.Fatalf("expected []ScheduledJobRun, got %T", out)
	}
	if _, err := run([]string{"jobs", "run"}); err == nil {
		t.Fatal("expected usage error for jobs run without id")
	}
	if _, err := run([]string{"jobs", "run", "missing-id"}); err == nil {
		t.Fatal("expected not-found error for missing job id")
	}
	if _, err := run([]string{"jobs", "bogus"}); err == nil {
		t.Fatal("expected error for unknown jobs action")
	}
}

type fakeServiceBackend struct {
	statuses []services.ServiceStatus
}

func (f *fakeServiceBackend) IsRemoteDaemon() bool { return true }
func (f *fakeServiceBackend) ListStatuses() []services.ServiceStatus {
	return append([]services.ServiceStatus(nil), f.statuses...)
}
func (f *fakeServiceBackend) Start(string) (services.ServiceStatus, error) {
	return services.ServiceStatus{}, nil
}
func (f *fakeServiceBackend) Stop(string) (services.ServiceStatus, error) {
	return services.ServiceStatus{}, nil
}
func (f *fakeServiceBackend) Restart(string) (services.ServiceStatus, error) {
	return services.ServiceStatus{}, nil
}
func (f *fakeServiceBackend) StartAll() []services.ServiceStatus { return f.ListStatuses() }
func (f *fakeServiceBackend) StopAll() []services.ServiceStatus  { return f.ListStatuses() }

func TestServicesBootstrapMailpitStatusUseActiveBackendAndDeleteGuard(t *testing.T) {
	base := t.TempDir()
	paths := config.Paths{
		BaseDir:     base,
		ServicesDir: filepath.Join(base, "services.d"),
		LogsDir:     filepath.Join(base, "logs"),
		RuntimesDir: filepath.Join(base, "runtimes"),
		CertsDir:    filepath.Join(base, "certs"),
	}
	for _, d := range []string{paths.ServicesDir, paths.LogsDir, paths.RuntimesDir, paths.CertsDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cfg := config.Defaults(paths)
	mod := NewServicesModule()
	if err := mod.Init(Deps{
		Paths:  paths,
		Config: func() config.Config { return cfg },
		Log:    func(_, _, _ string) {},
	}); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = mod.Close() }()

	fake := &fakeServiceBackend{statuses: []services.ServiceStatus{{ID: "mailpit", Status: "running", ActivePort: 18025}}}
	mod.mu.Lock()
	mod.backend = fake
	mod.mu.Unlock()

	boot, ok := mod.Bootstrap(context.Background()).(map[string]any)
	if !ok {
		t.Fatalf("unexpected Bootstrap payload: %T", mod.Bootstrap(context.Background()))
	}
	svcs, ok := boot["services"].([]services.ServiceStatus)
	if !ok || len(svcs) != 1 || svcs[0].ID != "mailpit" || svcs[0].ActivePort != 18025 {
		t.Fatalf("expected Bootstrap to use activeBackend statuses, got %+v", boot["services"])
	}
	running, port := mod.mailpitStatus()
	if !running || port != 18025 {
		t.Fatalf("expected mailpitStatus to use activeBackend (running=true, port=18025), got running=%v port=%d", running, port)
	}

	// MailpitDeleteAll must fail closed when active overlay targets production.
	cfg.ActiveOverlay = "production"
	if err := mod.api.MailpitDeleteAll(); err == nil {
		t.Fatal("expected MailpitDeleteAll blocked when production overlay is active")
	}
}

func TestPrepareServiceStartRespectsNativeProxyEngine(t *testing.T) {
	base := t.TempDir()
	paths := config.Paths{
		BaseDir:     base,
		ServicesDir: filepath.Join(base, "services.d"),
		LogsDir:     filepath.Join(base, "logs"),
		RuntimesDir: filepath.Join(base, "runtimes"),
		CertsDir:    filepath.Join(base, "certs"),
	}
	for _, d := range []string{paths.ServicesDir, paths.LogsDir, paths.RuntimesDir, paths.CertsDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cfg := config.Defaults(paths)
	cfg.Proxy.Engine = "native"
	if got := activeExternalWebEngine(cfg); got != "" {
		t.Fatalf("expected empty activeExternalWebEngine for native proxy, got %q", got)
	}
	cfg.Proxy.Engine = "caddy"
	if got := activeExternalWebEngine(cfg); got != "caddy" {
		t.Fatalf("expected caddy activeExternalWebEngine, got %q", got)
	}
	cfg.Proxy.Engine = "native"

	sitesMod := NewSitesModule()
	svcMod := NewServicesModule()
	deps := Deps{
		Paths:  paths,
		Config: func() config.Config { return cfg },
		Log:    func(_, _, _ string) {},
	}
	host := NewModuleHost(deps)
	deps.Host = host
	if err := host.Register(sitesMod); err != nil {
		t.Fatal(err)
	}
	if err := host.Register(svcMod); err != nil {
		t.Fatal(err)
	}
	if err := sitesMod.Init(deps); err != nil {
		t.Fatal(err)
	}
	if err := svcMod.Init(deps); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = svcMod.Close() }()

	nginxConf := filepath.Join(base, "conf", "nginx", "nginx.conf")
	// Native proxy engine must NOT write stray nginx.conf when preparing non-nginx/empty engine.
	svcMod.prepareServiceStart(activeExternalWebEngine(cfg), deps)
	if _, err := os.Stat(nginxConf); !os.IsNotExist(err) {
		t.Fatalf("expected no stray nginx.conf for native proxy start-all, err=%v", err)
	}

	// Explicitly starting nginx on a native-proxy install MUST prepare nginx.conf and sync nginx vhosts.
	svcMod.prepareServiceStart("nginx", deps)
	if _, err := os.Stat(nginxConf); err != nil {
		t.Fatalf("expected nginx.conf generated on explicit nginx start, err=%v", err)
	}
}
