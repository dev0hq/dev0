package app

import (
	"testing"

	"github.com/dev0hq/dev0/internal/config"
)

func TestApplyStackProfileNative(t *testing.T) {
	current := config.Defaults(config.Paths{})
	current.WebServer = "nginx"
	current.Proxy.Engine = "nginx"
	current.Profiles = []config.StackProfile{
		{
			Name:          "native-go",
			ActivePHP:     "8.4",
			DefaultEditor: "vscode",
			WebServer:     "native",
		},
		{
			Name:      "unsupported-server",
			WebServer: "iis",
		},
	}

	mod := NewSettingsModule()
	if err := mod.Init(Deps{
		Config: func() config.Config { return current.Clone() },
		SaveConfig: func(next config.Config) (config.Config, error) {
			current = next.Clone()
			return current, nil
		},
		Log: func(_, _, _ string) {},
	}); err != nil {
		t.Fatalf("Init: %v", err)
	}

	saved, err := mod.api.ApplyStackProfile("native-go")
	if err != nil {
		t.Fatalf("ApplyStackProfile(native-go): %v", err)
	}
	if saved.WebServer != "native" || saved.Proxy.Engine != "native" {
		t.Fatalf("expected native webServer and proxy.engine, got webServer=%q proxy.engine=%q", saved.WebServer, saved.Proxy.Engine)
	}

	// Unsupported web server value must not overwrite the existing valid engine.
	saved, err = mod.api.ApplyStackProfile("unsupported-server")
	if err != nil {
		t.Fatalf("ApplyStackProfile(unsupported-server): %v", err)
	}
	if saved.WebServer != "native" || saved.Proxy.Engine != "native" {
		t.Fatalf("expected unsupported web server ignored, got webServer=%q proxy.engine=%q", saved.WebServer, saved.Proxy.Engine)
	}
}
