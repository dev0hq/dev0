package app

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/dev0hq/dev0/internal/plugins"
)

func TestCLIV6ProtocolFloorAndHelpers(t *testing.T) {
	a, _ := newTestApp(t)

	res, ok, err := a.RunCLIV6Command("protocol-floor", nil)
	if !ok || err != nil {
		t.Fatalf("protocol-floor: ok=%v err=%v", ok, err)
	}
	stdout, _, code := FormatCLIV6Response("protocol-floor", res, err)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d: %s", code, string(stdout))
	}
	var env CLIEnvelope
	if err := json.Unmarshal(stdout, &env); err != nil || !env.OK || env.Version != CLIVersionV6 {
		t.Fatalf("unexpected CLI v6 envelope: %s (err=%v)", string(stdout), err)
	}
	floor, ok := res.(CLIV6ProtocolFloor)
	if !ok || floor.IPCProtocolVersion != 10 || floor.IPCMinProtocolVersion != 9 || floor.PluginProtocolVersion != 9 || floor.ConfigSchemaVersion != 10 {
		t.Fatalf("unexpected protocol floor: %+v", res)
	}

	// schema-validate workspace v9 (needsMigrate=true) and v6 (error).
	dir := t.TempDir()
	wsV9 := filepath.Join(dir, ".dev0.json")
	if err := os.WriteFile(wsV9, []byte(`{"schemaVersion":9,"name":"demo","domain":"demo.test"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	wsRes, ok, err := a.RunCLIV6Command("schema-validate", []string{"--path", wsV9})
	if !ok || err != nil {
		t.Fatalf("schema-validate v9 workspace: ok=%v err=%v", ok, err)
	}
	if m, _ := wsRes.(map[string]any); m["valid"] != true || m["needsMigrate"] != true {
		t.Fatalf("unexpected workspace validate result: %+v", wsRes)
	}

	// plugin-verify-sig with real Ed25519 signed feed.
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	idx, err := plugins.SignRegistryIndex(plugins.RegistryIndex{Name: "official", Entries: []plugins.RegistryEntry{}}, priv)
	if err != nil {
		t.Fatal(err)
	}
	feedBytes, _ := json.Marshal(idx)
	feedPath := filepath.Join(dir, "index.json")
	if err := os.WriteFile(feedPath, feedBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	sigRes, ok, err := a.RunCLIV6Command("plugin-verify-sig", []string{
		"--feed", feedPath,
		"--ed25519-key", hex.EncodeToString(pub),
		"--mode", plugins.FeedSignatureModeEd25519,
	})
	if !ok || err != nil {
		t.Fatalf("plugin-verify-sig: ok=%v err=%v", ok, err)
	}
	if m, _ := sigRes.(map[string]any); m["verified"] != true {
		t.Fatalf("expected verified=true, got %+v", sigRes)
	}
}

func TestCLIV6RegisteredAndDispatched(t *testing.T) {
	a, _ := newTestApp(t)
	if CLIVersion != 6 || CLIVersionV6 != 6 {
		t.Fatalf("CLIVersion=%d CLIVersionV6=%d, want 6", CLIVersion, CLIVersionV6)
	}
	registered := make(map[string]bool)
	for _, cmd := range a.CLICommands() {
		registered[cmd.Name] = true
	}
	for _, name := range []string{"protocol-floor", "schema-validate", "plugin-verify-sig"} {
		if !registered[name] {
			t.Fatalf("expected %q registered in App.CLICommands()", name)
		}
	}
	res, found, err := a.RunCLI("protocol-floor", nil)
	if !found || err != nil {
		t.Fatalf("RunCLI protocol-floor failed: found=%v err=%v", found, err)
	}
	if _, ok := res.(CLIV6ProtocolFloor); !ok {
		t.Fatalf("unexpected RunCLI protocol-floor result: %T", res)
	}
}

func TestInProcessBypassesDaemonRouting(t *testing.T) {
	a, _ := newTestApp(t)
	cfg := a.getConfig()
	cfg.Daemon.Enabled = true
	cfg.Daemon.OwnMCP = true
	cfg.Daemon.OwnDataPlane = true
	a.cfgMu.Lock()
	a.cfg = cfg
	a.cfgMu.Unlock()

	if !a.useDaemonMCP() {
		t.Fatal("expected useDaemonMCP()=true when inProcess=false")
	}
	a.inProcess = true
	if a.useDaemonMCP() {
		t.Fatal("expected useDaemonMCP()=false when inProcess=true")
	}

	deps := Deps{Config: a.getConfig, InProcess: false}
	dbMod := &DBModule{}
	redisMod := &RedisModule{}
	if _, ok := dbMod.daemonDataPlaneEndpoint(deps); !ok {
		t.Fatal("expected DB daemonDataPlaneEndpoint()=true when InProcess=false")
	}
	if _, ok := redisMod.daemonDataPlaneEndpoint(deps); !ok {
		t.Fatal("expected Redis daemonDataPlaneEndpoint()=true when InProcess=false")
	}
	deps.InProcess = true
	if _, ok := dbMod.daemonDataPlaneEndpoint(deps); ok {
		t.Fatal("expected DB daemonDataPlaneEndpoint()=false when InProcess=true")
	}
	if _, ok := redisMod.daemonDataPlaneEndpoint(deps); ok {
		t.Fatal("expected Redis daemonDataPlaneEndpoint()=false when InProcess=true")
	}
}
