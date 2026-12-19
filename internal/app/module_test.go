package app

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/store"
)

type fakeModule struct {
	manifest ModuleManifest
	inited   bool
	started  bool
	closed   bool
	migrated bool
	data     string
}

func (f *fakeModule) Manifest() ModuleManifest { return f.manifest }
func (f *fakeModule) Init(deps Deps) error {
	f.inited = true
	return nil
}
func (f *fakeModule) Close() error {
	f.closed = true
	return nil
}
func (f *fakeModule) Migrations() []store.Migration {
	f.migrated = true
	return []store.Migration{
		{Version: 1, DDL: `CREATE TABLE IF NOT EXISTS fake_mod_items (id TEXT PRIMARY KEY, val TEXT NOT NULL);`},
	}
}
func (f *fakeModule) Start(ctx context.Context) {
	f.started = true
}
func (f *fakeModule) Bootstrap(ctx context.Context) any {
	return map[string]any{"ok": true, "id": f.manifest.ID}
}
func (f *fakeModule) ProfileKey() string { return f.manifest.ID + "Items" }
func (f *fakeModule) ExportProfile() (any, error) {
	return []string{f.data}, nil
}
func (f *fakeModule) ImportProfile(raw json.RawMessage) error {
	var items []string
	if err := json.Unmarshal(raw, &items); err != nil {
		return err
	}
	if len(items) > 0 {
		f.data = items[0]
	}
	return nil
}
func (f *fakeModule) CLICommands() []CLICommand {
	return []CLICommand{{
		Name:    "fake",
		Summary: "Fake test command",
		Run: func(args []string) (any, error) {
			return map[string]any{"args": args}, nil
		},
	}}
}
func (f *fakeModule) OnConfigChanged(prev, next config.Config) {}

func TestModuleHostLifecycleAndCapabilities(t *testing.T) {
	a, _ := newTestApp(t)
	host := NewModuleHost(Deps{
		DB:      a.db,
		Secrets: a.secrets,
		Config:  a.getConfig,
		Log:     func(src, lvl, msg string) { a.logBuf.Append(src, lvl, msg) },
	})

	enabledMod := &fakeModule{
		manifest: ModuleManifest{ID: "alpha", Label: "Alpha", Order: 20, DefaultEnabled: true},
		data:     "saved-value",
	}
	disabledMod := &fakeModule{
		manifest: ModuleManifest{ID: "beta", Label: "Beta", Order: 10, DefaultEnabled: true},
	}
	reqMod := &fakeModule{
		manifest: ModuleManifest{ID: "settings", Label: "Settings", Order: 99, Required: true},
	}

	if err := host.Register(enabledMod); err != nil {
		t.Fatalf("Register alpha: %v", err)
	}
	if err := host.Register(disabledMod); err != nil {
		t.Fatalf("Register beta: %v", err)
	}
	if err := host.Register(reqMod); err != nil {
		t.Fatalf("Register settings: %v", err)
	}
	if err := host.Register(enabledMod); err == nil {
		t.Fatal("expected duplicate ID registration to fail")
	}

	manifests := host.Manifests()
	if len(manifests) != 3 || manifests[0].ID != "beta" || manifests[1].ID != "alpha" || manifests[2].ID != "settings" {
		t.Fatalf("unexpected manifest ordering: %+v", manifests)
	}

	if err := host.InitEnabled([]string{"alpha"}); err != nil {
		t.Fatalf("InitEnabled: %v", err)
	}
	if !enabledMod.inited || !enabledMod.migrated {
		t.Fatal("expected alpha to migrate and init")
	}
	if !reqMod.inited {
		t.Fatal("expected required module to init even when omitted from enabled list")
	}
	if disabledMod.inited || disabledMod.migrated {
		t.Fatal("expected disabled beta module to skip migrate and init")
	}

	// Verify module_migrations table recorded alpha v1.
	var count int
	if err := a.db.SQL().QueryRow(`SELECT COUNT(1) FROM module_migrations WHERE module_id = 'alpha' AND version = 1`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("expected alpha migration v1 recorded, got count=%d err=%v", count, err)
	}

	// Verify idempotent module migration re-run.
	if err := a.db.ApplyModuleMigrations("alpha", enabledMod.Migrations()); err != nil {
		t.Fatalf("expected idempotent ApplyModuleMigrations: %v", err)
	}

	host.StartEnabled(context.Background())
	if !enabledMod.started || disabledMod.started {
		t.Fatalf("unexpected StartEnabled state: alpha=%v beta=%v", enabledMod.started, disabledMod.started)
	}

	boot := host.BootstrapEnabled(context.Background())
	if _, ok := boot["alpha"]; !ok {
		t.Fatal("expected alpha bootstrap payload")
	}
	if _, ok := boot["beta"]; ok {
		t.Fatal("did not expect disabled beta bootstrap payload")
	}

	// Profile export & import round-trip.
	sections, err := host.ExportProfileSections()
	if err != nil {
		t.Fatalf("ExportProfileSections: %v", err)
	}
	rawSection, err := json.Marshal(sections["alphaItems"])
	if err != nil {
		t.Fatal(err)
	}
	enabledMod.data = ""
	if err := host.ImportProfileSections(map[string]json.RawMessage{"alphaItems": rawSection, "unknown": json.RawMessage(`123`)}); err != nil {
		t.Fatalf("ImportProfileSections: %v", err)
	}
	if enabledMod.data != "saved-value" {
		t.Fatalf("expected imported profile value, got %q", enabledMod.data)
	}

	// CLI dispatch works without editing main.go.
	res, ok, err := host.RunCLI("fake", []string{"--flag"})
	if !ok || err != nil || res == nil {
		t.Fatalf("expected fake CLI command to run: ok=%v err=%v res=%v", ok, err, res)
	}

	// Reconcile dynamically enables beta and disables alpha.
	if err := host.Reconcile([]string{"beta"}); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	if !enabledMod.closed || host.IsActive("alpha") {
		t.Fatal("expected alpha to be closed and inactive")
	}
	if !disabledMod.inited || !disabledMod.started || !host.IsActive("beta") {
		t.Fatal("expected beta to activate and start dynamically")
	}

	host.CloseAll()
	if !disabledMod.closed || !reqMod.closed {
		t.Fatal("expected CloseAll to close remaining active modules")
	}
}

func TestModuleDisabledErrorWrapping(t *testing.T) {
	err := moduleDisabledError("redis")
	if !errors.Is(err, ErrModuleDisabled) {
		t.Fatalf("expected errors.Is(ErrModuleDisabled), got %v", err)
	}
}

type barrierBootstrapModule struct {
	id    string
	ready chan struct{}
	wait  chan struct{}
}

func (b *barrierBootstrapModule) Manifest() ModuleManifest {
	return ModuleManifest{ID: b.id, Label: b.id, DefaultEnabled: true}
}
func (b *barrierBootstrapModule) Init(Deps) error { return nil }
func (b *barrierBootstrapModule) Close() error    { return nil }
func (b *barrierBootstrapModule) Bootstrap(context.Context) any {
	close(b.ready)
	select {
	case <-b.wait:
		return b.id
	case <-time.After(2 * time.Second):
		return "timeout"
	}
}

func TestBootstrapEnabledRunsConcurrently(t *testing.T) {
	host := NewModuleHost(Deps{})
	m1 := &barrierBootstrapModule{id: "b1", ready: make(chan struct{}), wait: make(chan struct{})}
	m2 := &barrierBootstrapModule{id: "b2", ready: make(chan struct{}), wait: make(chan struct{})}
	// Cross-wire: each waits for the other to enter Bootstrap.
	m1.wait = m2.ready
	m2.wait = m1.ready

	if err := host.Register(m1); err != nil {
		t.Fatal(err)
	}
	if err := host.Register(m2); err != nil {
		t.Fatal(err)
	}
	if err := host.InitEnabled([]string{"b1", "b2"}); err != nil {
		t.Fatal(err)
	}
	got := host.BootstrapEnabled(context.Background())
	if got["b1"] != "b1" || got["b2"] != "b2" {
		t.Fatalf("expected concurrent bootstrap payloads, got %+v", got)
	}
}

func TestSaveConfigValidatesAndServicesOverridesPersist(t *testing.T) {
	a, _ := newTestApp(t)
	bad := a.getConfig()
	bad.FontSize = 42
	if _, err := a.SaveConfig(bad); err == nil {
		t.Fatal("expected SaveConfig to reject fontSize=42")
	}
	bad = a.getConfig()
	bad.BindAddress = "0.0.0.0"
	if _, err := a.SaveConfig(bad); err == nil {
		t.Fatal("expected SaveConfig to reject 0.0.0.0 bindAddress")
	}

	m, ok := a.host.Get("services")
	if !ok {
		t.Fatal("services module not registered")
	}
	sm, ok := m.(*ServicesModule)
	if !ok {
		t.Fatalf("unexpected services module type %T", m)
	}
	var _ ConfigAware = sm
	if err := sm.SetPortOverride("redis", 6388); err != nil {
		t.Fatalf("SetPortOverride: %v", err)
	}
	reloaded, err := config.Load(a.paths)
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	if reloaded.ServicePorts["redis"] != 6388 {
		t.Fatalf("expected persisted redis port override 6388, got %+v", reloaded.ServicePorts)
	}
	a.setCachedUpdateRelease("1.1.0", "Release notes")
	st := a.GetUpdateStatus()
	if st.LatestVersion != "1.1.0" || st.Notes != "Release notes" {
		t.Fatalf("expected cached update metadata in GetUpdateStatus, got %+v", st)
	}
}
