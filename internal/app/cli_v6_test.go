package app

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"

	"github.com/dev0hq/dev0/internal/doctor"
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
	if !ok || floor.IPCProtocolVersion != 11 || floor.IPCMinProtocolVersion != 10 || floor.PluginProtocolVersion != 10 || floor.PluginMinProtocol != 8 || floor.ConfigSchemaVersion != 11 || floor.WorkspaceSchemaMin != 8 {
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

func TestCLIV6DoctorAndEndToEndCommands(t *testing.T) {
	a, _ := newTestApp(t)

	// 1. doctor default + unknown flag rejection + --strict.
	res, found, err := a.RunCLI("doctor", nil)
	if !found || err != nil {
		t.Fatalf("RunCLI doctor failed: found=%v err=%v", found, err)
	}
	rep, ok := res.(doctor.Report)
	if !ok || len(rep.Checks) == 0 {
		t.Fatalf("unexpected doctor report: %#v", res)
	}
	stdout, _, code := FormatCLIResponse("doctor", res, err)
	if code != 0 {
		t.Fatalf("expected exit 0 for default doctor, got %d", code)
	}
	var env CLIEnvelope
	if err := json.Unmarshal(stdout, &env); err != nil || !env.OK || env.Version != CLIVersionV6 {
		t.Fatalf("unexpected doctor envelope: %s (err=%v)", string(stdout), err)
	}
	if _, found, err := a.RunCLI("doctor", []string{"--bogus"}); !found || err == nil {
		t.Fatalf("expected unknown doctor flag rejected, got found=%v err=%v", found, err)
	}
	// --fail-on-err exits 0 when no checks are err, and 1 (preserving report) when config.json fails validation.
	_, found, err = a.RunCLI("doctor", []string{"--fail-on-err"})
	if !found {
		t.Fatal("expected doctor registered")
	}
	if err == nil {
		// Force an error check via retired schemaVersion 6 in config.json.
		if wErr := os.WriteFile(a.paths.ConfigFile, []byte(`{"schemaVersion":6}`), 0o600); wErr != nil {
			t.Fatal(wErr)
		}
		errRes, _, failErr := a.RunCLI("doctor", []string{"--fail-on-err"})
		if failErr == nil {
			t.Fatal("expected --fail-on-err error when schema-floor check is err")
		}
		outErr, _, exitCode := FormatCLIResponse("doctor", errRes, failErr)
		if exitCode != 1 {
			t.Fatalf("expected exit 1, got %d", exitCode)
		}
		var errEnv struct {
			OK      bool          `json:"ok"`
			Version int           `json:"version"`
			Data    doctor.Report `json:"data"`
		}
		if jErr := json.Unmarshal(outErr, &errEnv); jErr != nil || errEnv.OK || errEnv.Version != CLIVersionV6 || len(errEnv.Data.Checks) == 0 {
			t.Fatalf("expected full report preserved in failing doctor envelope: %s (err=%v)", string(outErr), jErr)
		}
	}
	if _, _, sErr := a.RunCLI("doctor", []string{"--strict"}); sErr == nil {
		t.Fatal("expected --strict to fail on warn/err checks in bare temp env")
	}

	// 2. schema-validate (--kind config, --kind workspace, v6 rejection, unknown flag).
	dir := t.TempDir()
	wsV6 := filepath.Join(dir, ".dev0.json")
	if err := os.WriteFile(wsV6, []byte(`{"schemaVersion":6,"name":"old","domain":"old.test"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, found, err := a.RunCLI("schema-validate", []string{"--path", wsV6, "--kind", "workspace"}); !found || err == nil {
		t.Fatalf("expected workspace v6 rejected, got found=%v err=%v", found, err)
	}
	cfgV10 := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfgV10, []byte(`{"schemaVersion":10}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if cfgRes, found, err := a.RunCLI("schema-validate", []string{"--path", cfgV10, "--kind", "config"}); !found || err != nil || cfgRes == nil {
		t.Fatalf("expected config v10 valid, got found=%v res=%+v err=%v", found, cfgRes, err)
	}
	if _, found, err := a.RunCLI("schema-validate", []string{"--nope"}); !found || err == nil {
		t.Fatalf("expected unknown schema-validate flag rejected, got found=%v err=%v", found, err)
	}

	// 3. plugin-verify-sig (Cosign valid & tampered, Ed25519 --mode any, unknown flag).
	ecPriv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ecDER, err := x509.MarshalPKIXPublicKey(&ecPriv.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	ecPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: ecDER})
	pemPath := filepath.Join(dir, "cosign.pub")
	if err := os.WriteFile(pemPath, ecPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	payload := []byte(`{"schemaVersion":2,"name":"official","entries":[]}`)
	digest := sha256.Sum256(payload)
	sig, err := ecdsa.SignASN1(rand.Reader, ecPriv, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	bundleBytes, _ := json.Marshal(plugins.CosignBundle{
		MediaType: "application/vnd.dev.sigstore.bundle+json;version=0.1",
		Payload:   base64.StdEncoding.EncodeToString(payload),
		Signature: base64.StdEncoding.EncodeToString(sig),
		PublicKey: string(ecPEM),
	})
	feedPath := filepath.Join(dir, "cosign-feed.json")
	bundlePath := filepath.Join(dir, "cosign.bundle.json")
	if err := os.WriteFile(feedPath, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bundlePath, bundleBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, found, err := a.RunCLI("plugin-verify-sig", []string{
		"--feed", feedPath,
		"--cosign-bundle", bundlePath,
		"--cosign-key", pemPath,
		"--mode", plugins.FeedSignatureModeCosign,
	}); !found || err != nil {
		t.Fatalf("expected valid cosign verification via RunCLI, got found=%v err=%v", found, err)
	}
	if _, found, err := a.RunCLI("plugin-verify-sig", []string{
		"--feed", feedPath,
		"--cosign-bundle", bundlePath,
		"--cosign-key", pemPath,
		"--mode", plugins.FeedSignatureModeAnySigned,
	}); !found || err != nil {
		t.Fatalf("expected valid cosign verification under mode=any, got found=%v err=%v", found, err)
	}
	tamperedPath := filepath.Join(dir, "tampered-feed.json")
	if err := os.WriteFile(tamperedPath, []byte(`{"schemaVersion":2,"name":"tampered","entries":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, found, err := a.RunCLI("plugin-verify-sig", []string{
		"--feed", tamperedPath,
		"--cosign-bundle", bundlePath,
		"--cosign-key", pemPath,
		"--mode", plugins.FeedSignatureModeCosign,
	}); !found || err == nil {
		t.Fatalf("expected tampered cosign feed rejected, got found=%v err=%v", found, err)
	}
	if _, found, err := a.RunCLI("plugin-verify-sig", []string{"--bad"}); !found || err == nil {
		t.Fatalf("expected unknown plugin-verify-sig flag rejected, got found=%v err=%v", found, err)
	}
}
