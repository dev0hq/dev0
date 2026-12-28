package app

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/plugins"
)

func setupPluginsTestModule(t *testing.T) (*PluginsModule, string) {
	t.Helper()
	a, _ := newTestApp(t)
	mod := NewPluginsModule()
	if mod.Manifest().DefaultEnabled {
		t.Fatal("expected PluginsModule to be disabled by default")
	}
	if err := a.db.ApplyModuleMigrations(mod.Manifest().ID, mod.Migrations()); err != nil {
		t.Fatalf("ApplyModuleMigrations: %v", err)
	}
	if err := mod.Init(Deps{
		DB:      a.db,
		Paths:   a.paths,
		StopCtx: context.Background(),
		Log:     func(src, lvl, msg string) { a.logBuf.Append(src, lvl, msg) },
	}); err != nil {
		t.Fatalf("PluginsModule.Init: %v", err)
	}
	t.Cleanup(func() { _ = mod.Close() })
	return mod, a.paths.BaseDir
}

func writeTestPluginBinary(t *testing.T, baseDir, id string, caps []string) (string, string, []byte) {
	t.Helper()
	pluginDir := filepath.Join(baseDir, plugins.PluginsDirName, id)
	if err := os.MkdirAll(pluginDir, 0o755); err != nil {
		t.Fatal(err)
	}
	entryName := "plugin-bin"
	if runtime.GOOS == "windows" {
		entryName += ".exe"
	}
	entryPath := filepath.Join(pluginDir, entryName)

	srcDir := t.TempDir()
	src := `package main
import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
)
func main() {
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 0, 4096), 1<<20)
	for sc.Scan() {
		var req struct {
			ID     int64           ` + "`json:\"id\"`" + `
			Method string          ` + "`json:\"method\"`" + `
			Params json.RawMessage ` + "`json:\"params\"`" + `
		}
		if err := json.Unmarshal(sc.Bytes(), &req); err != nil {
			continue
		}
		var result any = map[string]any{"ok": true, "method": req.Method}
		if req.Method == "plugin.hello" {
			result = map[string]any{"protocolVersion": 6, "features": []string{}}
		}
		resp := map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"result":  result,
		}
		b, _ := json.Marshal(resp)
		fmt.Println(string(b))
	}
}
`
	srcFile := filepath.Join(srcDir, "main.go")
	if err := os.WriteFile(srcFile, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "build", "-o", entryPath, srcFile)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build plugin fixture: %v\n%s", err, string(out))
	}

	binBytes, err := os.ReadFile(entryPath)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(binBytes)
	hexSum := hex.EncodeToString(sum[:])

	writePluginManifestFile(t, pluginDir, id, entryName, hexSum, caps)
	return pluginDir, entryPath, binBytes
}

func writePluginManifestFile(t *testing.T, pluginDir, id, entryName, sha string, caps []string) {
	t.Helper()
	m := plugins.PluginManifest{
		ID:           id,
		Name:         "Fixture Plugin",
		Version:      "1.0.0",
		Entry:        entryName,
		SHA256:       sha,
		Capabilities: caps,
	}
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pluginDir, plugins.ManifestFileName), raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestPluginsModuleApprovalLifecycleAndGuards(t *testing.T) {
	mod, baseDir := setupPluginsTestModule(t)

	// Add a declarative Tier A pack.
	packsDir := filepath.Join(baseDir, plugins.PacksDirName)
	if err := os.MkdirAll(packsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	packJSON := `{"id":"demo-pack","name":"Demo Pack","httpTemplates":[{"id":"ping","name":"Ping","method":"GET","url":"http://127.0.0.1:8080/ping"}]}`
	if err := os.WriteFile(filepath.Join(packsDir, "demo.json"), []byte(packJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	packs, err := mod.api.ListPacks()
	if err != nil || len(packs) != 1 || packs[0].ID != "demo-pack" {
		t.Fatalf("ListPacks: packs=%+v err=%v", packs, err)
	}

	caps := []string{plugins.CapReadSites}
	pluginDir, entryPath, binBytes := writeTestPluginBinary(t, baseDir, "fixture-echo", caps)

	list, err := mod.api.ListPlugins()
	if err != nil || len(list) != 1 || list[0].Approved || !list[0].DigestOK {
		t.Fatalf("ListPlugins before approval: list=%+v err=%v", list, err)
	}

	// Refuse start when unapproved.
	if _, err := mod.api.StartPlugin("fixture-echo"); !errors.Is(err, ErrPluginNotApproved) {
		t.Fatalf("expected ErrPluginNotApproved, got %v", err)
	}

	// Approve plugin.
	approval, err := mod.api.ApprovePlugin("fixture-echo")
	if err != nil || approval.ID != "fixture-echo" {
		t.Fatalf("ApprovePlugin: approval=%+v err=%v", approval, err)
	}

	// Tamper binary -> StartPlugin must refuse even though approval row exists.
	tampered := append([]byte(nil), binBytes...)
	tampered[0] ^= 0xAA
	if err := os.WriteFile(entryPath, tampered, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := mod.api.StartPlugin("fixture-echo"); err == nil {
		t.Fatal("expected StartPlugin to refuse tampered binary")
	}

	// Restore binary and add an unapproved capability -> StartPlugin must refuse.
	if err := os.WriteFile(entryPath, binBytes, 0o700); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(binBytes)
	writePluginManifestFile(t, pluginDir, "fixture-echo", filepath.Base(entryPath), hex.EncodeToString(sum[:]), []string{plugins.CapReadSites, plugins.CapDBDriver})
	if _, err := mod.api.StartPlugin("fixture-echo"); err == nil {
		t.Fatal("expected StartPlugin to refuse expanded capabilities")
	}

	// Restore approved manifest -> start, call, stop, revoke.
	writePluginManifestFile(t, pluginDir, "fixture-echo", filepath.Base(entryPath), hex.EncodeToString(sum[:]), caps)
	st, err := mod.api.StartPlugin("fixture-echo")
	if err != nil || st.State != plugins.StateRunning {
		t.Fatalf("StartPlugin approved: st=%+v err=%v", st, err)
	}
	for _, badMethod := range []string{"hello", "plugin.hello", "db.query", "action.", "action.bad method", "action.-bad"} {
		if _, err := mod.api.CallPluginAction("fixture-echo", badMethod, json.RawMessage(`{}`)); err == nil {
			t.Fatalf("expected CallPluginAction to reject non-action method %q", badMethod)
		}
	}
	res, err := mod.api.CallPluginAction("fixture-echo", "action.hello", json.RawMessage(`{"x":1}`))
	if err != nil || !strings.Contains(string(res), `"ok":true`) {
		t.Fatalf("CallPluginAction: res=%s err=%v", string(res), err)
	}
	// Approval drift after Start (digest or capabilities mismatch) must be blocked by checkPluginApproved inside CallPluginAction.
	deps, _, err := mod.state()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := deps.DB.SQL().Exec(`UPDATE plugin_approvals SET sha256 = ? WHERE id = ?`, strings.Repeat("0", 64), "fixture-echo"); err != nil {
		t.Fatal(err)
	}
	if _, err := mod.api.CallPluginAction("fixture-echo", "action.hello", json.RawMessage(`{"x":1}`)); err == nil {
		t.Fatal("expected CallPluginAction to fail closed on approval digest mismatch")
	}
	if _, err := deps.DB.SQL().Exec(`UPDATE plugin_approvals SET sha256 = ? WHERE id = ?`, approval.SHA256, "fixture-echo"); err != nil {
		t.Fatal(err)
	}
	if err := mod.api.StopPlugin("fixture-echo"); err != nil {
		t.Fatalf("StopPlugin: %v", err)
	}

	// CLI subcommands (unified under core `plugin` / `plugins` in CLI v4): list, packs, verify.
	for _, sub := range []string{"list", "packs", "verify"} {
		out, err := mod.runPluginsCLI([]string{sub})
		if err != nil || out == nil {
			t.Fatalf("CLI plugins %s: out=%v err=%v", sub, out, err)
		}
	}

	// Revoke removes approval and blocks restart.
	if err := mod.api.RevokePlugin("fixture-echo"); err != nil {
		t.Fatalf("RevokePlugin: %v", err)
	}
	if _, err := mod.api.StartPlugin("fixture-echo"); !errors.Is(err, ErrPluginNotApproved) {
		t.Fatalf("expected ErrPluginNotApproved after revoke, got %v", err)
	}
}

func TestPluginsModuleDisabledGuard(t *testing.T) {
	mod := NewPluginsModule()
	if _, err := mod.api.ListPacks(); !errors.Is(err, ErrModuleDisabled) {
		t.Fatalf("expected ErrModuleDisabled, got %v", err)
	}
	if _, err := mod.api.StartPlugin("any"); !errors.Is(err, ErrModuleDisabled) {
		t.Fatalf("expected ErrModuleDisabled, got %v", err)
	}
	if _, err := mod.api.QueryPluginDB("any", "SELECT 1"); !errors.Is(err, ErrModuleDisabled) {
		t.Fatalf("expected ErrModuleDisabled, got %v", err)
	}
	if _, err := mod.api.RenderPluginPanel("any"); !errors.Is(err, ErrModuleDisabled) {
		t.Fatalf("expected ErrModuleDisabled, got %v", err)
	}
	if _, err := mod.api.ListPluginRegistry("https://example.com/index.json"); !errors.Is(err, ErrModuleDisabled) {
		t.Fatalf("expected ErrModuleDisabled, got %v", err)
	}
}

func TestPluginsModuleCapabilityBridgesAndRegistry(t *testing.T) {
	a, _ := newTestApp(t)
	safeMode := true
	mod := NewPluginsModule()
	if err := a.db.ApplyModuleMigrations(mod.Manifest().ID, mod.Migrations()); err != nil {
		t.Fatalf("ApplyModuleMigrations: %v", err)
	}
	if err := mod.Init(Deps{
		DB:      a.db,
		Paths:   a.paths,
		StopCtx: context.Background(),
		Config: func() config.Config {
			return config.Config{SafeModeDefault: safeMode}
		},
		Log: func(src, lvl, msg string) { a.logBuf.Append(src, lvl, msg) },
	}); err != nil {
		t.Fatalf("PluginsModule.Init: %v", err)
	}
	t.Cleanup(func() { _ = mod.Close() })

	// Build a plugin supporting db.query and ui.panel (plus a bad HTML test method via flag).
	pluginDir := filepath.Join(a.paths.BaseDir, plugins.PluginsDirName, "cap-fixture")
	if err := os.MkdirAll(pluginDir, 0o755); err != nil {
		t.Fatal(err)
	}
	entryName := "cap-fixture"
	if runtime.GOOS == "windows" {
		entryName += ".exe"
	}
	entryPath := filepath.Join(pluginDir, entryName)
	srcDir := t.TempDir()
	src := `package main
import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
)
func main() {
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 0, 4096), 1<<20)
	for sc.Scan() {
		var req struct {
			ID     int64           ` + "`json:\"id\"`" + `
			Method string          ` + "`json:\"method\"`" + `
			Params json.RawMessage ` + "`json:\"params\"`" + `
		}
		if err := json.Unmarshal(sc.Bytes(), &req); err != nil {
			continue
		}
		var result any = map[string]any{"ok": true}
		if req.Method == "plugin.hello" {
			result = map[string]any{"protocolVersion": 6, "features": []string{}}
		} else if req.Method == "ui.panel" {
			result = map[string]any{
				"title": "Fixture Panel",
				"cards": []map[string]any{{"id": "status", "label": "Status", "value": "OK", "tone": "ok"}},
				"tables": []map[string]any{{"id": "rows", "title": "Items", "columns": []string{"Name"}, "rows": [][]string{{"alpha"}}}},
			}
		} else if req.Method == "db.query" {
			result = map[string]any{"rows": []string{"row1"}}
		}
		b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
		fmt.Println(string(b))
	}
}
`
	srcFile := filepath.Join(srcDir, "main.go")
	if err := os.WriteFile(srcFile, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("go", "build", "-o", entryPath, srcFile).CombinedOutput(); err != nil {
		t.Fatalf("build cap fixture: %v\n%s", err, string(out))
	}
	binBytes, err := os.ReadFile(entryPath)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(binBytes)
	hexSum := hex.EncodeToString(sum[:])

	// First approve WITHOUT db:driver / ui:panel / http:loopback -> all bridges must deny.
	writePluginManifestFile(t, pluginDir, "cap-fixture", entryName, hexSum, []string{plugins.CapReadSites})
	if _, err := mod.api.ApprovePlugin("cap-fixture"); err != nil {
		t.Fatalf("ApprovePlugin minimal: %v", err)
	}
	if _, err := mod.api.QueryPluginDB("cap-fixture", "SELECT 1"); !errors.Is(err, ErrPluginCapabilityDenied) {
		t.Fatalf("expected ErrPluginCapabilityDenied for db.query, got %v", err)
	}
	if _, err := mod.api.RenderPluginPanel("cap-fixture"); !errors.Is(err, ErrPluginCapabilityDenied) {
		t.Fatalf("expected ErrPluginCapabilityDenied for ui.panel, got %v", err)
	}
	if _, err := mod.api.ProxyPluginLoopbackHTTP("cap-fixture", http.MethodGet, "http://127.0.0.1:80/", ""); !errors.Is(err, ErrPluginCapabilityDenied) {
		t.Fatalf("expected ErrPluginCapabilityDenied for http:loopback, got %v", err)
	}

	// Re-approve WITH db:driver, ui:panel, http:loopback and start.
	writePluginManifestFile(t, pluginDir, "cap-fixture", entryName, hexSum, []string{plugins.CapDBDriver, plugins.CapUIPanel, plugins.CapHTTPLoopback})
	if _, err := mod.api.ApprovePlugin("cap-fixture"); err != nil {
		t.Fatalf("ApprovePlugin full caps: %v", err)
	}
	if _, err := mod.api.StartPlugin("cap-fixture"); err != nil {
		t.Fatalf("StartPlugin: %v", err)
	}

	// Safe Mode blocks destructive SQL & NoSQL commands.
	if _, err := mod.api.QueryPluginDB("cap-fixture", "DROP TABLE users"); err == nil {
		t.Fatal("expected Safe Mode to block DROP TABLE")
	}
	if _, err := mod.api.QueryPluginDB("cap-fixture", `{"dropDatabase":1}`); err == nil {
		t.Fatal("expected Safe Mode to block dropDatabase")
	}
	res, err := mod.api.QueryPluginDB("cap-fixture", "SELECT 1")
	if err != nil || !strings.Contains(string(res), "row1") {
		t.Fatalf("QueryPluginDB safe SELECT: res=%s err=%v", string(res), err)
	}
	safeMode = false
	if _, err := mod.api.QueryPluginDB("cap-fixture", "DROP TABLE users"); err != nil {
		t.Fatalf("expected DROP TABLE allowed when safeModeDefault=false, got %v", err)
	}

	// Panel rendering validates strict schema.
	panel, err := mod.api.RenderPluginPanel("cap-fixture")
	if err != nil || panel.Title != "Fixture Panel" || len(panel.Cards) != 1 || len(panel.Tables) != 1 {
		t.Fatalf("RenderPluginPanel: panel=%+v err=%v", panel, err)
	}

	// Loopback HTTP proxy allows loopback and blocks non-loopback.
	regPub, regPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	prevRegKey := plugins.OfficialRegistryPublicKey
	plugins.OfficialRegistryPublicKey = hex.EncodeToString(regPub)
	t.Cleanup(func() { plugins.OfficialRegistryPublicKey = prevRegKey })

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ping":
			_, _ = w.Write([]byte("pong"))
		case "/pack.json":
			_, _ = w.Write([]byte(`{"id":"reg-pack","name":"Reg Pack","version":"1.0.0"}`))
		case "/index.json":
			packSum := sha256.Sum256([]byte(`{"id":"reg-pack","name":"Reg Pack","version":"1.0.0"}`))
			signed, _ := plugins.SignRegistryIndex(plugins.RegistryIndex{
				SchemaVersion: 1,
				Name:          "Test Registry",
				Entries: []plugins.RegistryEntry{{
					ID:          "reg-pack",
					Name:        "Reg Pack",
					Kind:        plugins.RegistryKindPack,
					Version:     "1.0.0",
					DownloadURL: "http://" + r.Host + "/pack.json",
					SHA256:      hex.EncodeToString(packSum[:]),
				}},
			}, regPriv)
			b, _ := json.Marshal(signed)
			_, _ = w.Write(b)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	httpResp, err := mod.api.ProxyPluginLoopbackHTTP("cap-fixture", http.MethodGet, srv.URL+"/ping", "")
	if err != nil || httpResp.Body != "pong" {
		t.Fatalf("ProxyPluginLoopbackHTTP loopback: resp=%+v err=%v", httpResp, err)
	}
	if _, err := mod.api.ProxyPluginLoopbackHTTP("cap-fixture", http.MethodGet, "https://example.com/", ""); err == nil {
		t.Fatal("expected ProxyPluginLoopbackHTTP to block non-loopback URL")
	}

	// Registry list + install without auto-approval.
	regEntries, err := mod.api.ListPluginRegistry(srv.URL + "/index.json")
	if err != nil || len(regEntries) != 1 {
		t.Fatalf("ListPluginRegistry: entries=%+v err=%v", regEntries, err)
	}
	installRes, err := mod.api.InstallFromRegistry(regEntries[0])
	if err != nil || installRes.Approved || installRes.ID != "reg-pack" {
		t.Fatalf("InstallFromRegistry: res=%+v err=%v", installRes, err)
	}
}
