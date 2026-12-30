package plugins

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
	"time"
)

func TestVerifyRegistrySignatureFailClosed(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	otherPub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	idx := RegistryIndex{
		SchemaVersion: 2,
		Name:          "Signed Official Registry",
		KeyID:         "dev0-2026",
		Entries: []RegistryEntry{
			{
				ID:          "demo-pack",
				Name:        "Demo Pack",
				Kind:        RegistryKindPack,
				Version:     "1.2.0",
				DownloadURL: "https://example.com/demo-pack.json",
				SHA256:      strings.Repeat("b", 64),
			},
		},
	}

	signed, err := SignRegistryIndex(idx, priv)
	if err != nil {
		t.Fatalf("SignRegistryIndex: %v", err)
	}
	signedBytes, err := json.Marshal(signed)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Valid signature verifies with pinned key, and unpinned self-signed key is rejected.
	if err := VerifyRegistrySignature(signedBytes, pub); err != nil {
		t.Fatalf("VerifyRegistrySignature with pinned key failed: %v", err)
	}
	if err := VerifyRegistrySignature(signedBytes, nil); !errors.Is(err, ErrRegistrySignatureInvalid) {
		t.Fatalf("expected ErrRegistrySignatureInvalid when pinned key is missing, got %v", err)
	}

	// 2. ParseEd25519PublicKey accepts hex and base64.
	parsedPub, err := ParseEd25519PublicKey(signed.PublicKey)
	if err != nil || !ed25519.PublicKey(parsedPub).Equal(pub) {
		t.Fatalf("ParseEd25519PublicKey hex mismatch: err=%v", err)
	}

	// 3. Wrong pinned key MUST fail closed.
	if err := VerifyRegistrySignature(signedBytes, otherPub); !errors.Is(err, ErrRegistrySignatureInvalid) {
		t.Fatalf("expected ErrRegistrySignatureInvalid for wrong pinned key, got %v", err)
	}

	// 4. Tampered entry MUST fail closed (both with pinned key and embedded key).
	tampered := signed
	tampered.Entries = append([]RegistryEntry(nil), signed.Entries...)
	tampered.Entries[0].Version = "9.9.9"
	tamperedBytes, _ := json.Marshal(tampered)
	if err := VerifyRegistrySignature(tamperedBytes, pub); !errors.Is(err, ErrRegistrySignatureInvalid) {
		t.Fatalf("expected ErrRegistrySignatureInvalid for tampered entry (pinned), got %v", err)
	}
	if err := VerifyRegistrySignature(tamperedBytes, nil); !errors.Is(err, ErrRegistrySignatureInvalid) {
		t.Fatalf("expected ErrRegistrySignatureInvalid for tampered entry (unpinned), got %v", err)
	}
	if _, err := ParseRegistryIndexJSONPinned(tamperedBytes, pub); !errors.Is(err, ErrRegistrySignatureInvalid) {
		t.Fatalf("expected ParseRegistryIndexJSONPinned to reject tampered signed index, got %v", err)
	}

	// 5. Unsigned index MUST fail closed when a pinned key is required.
	unsignedBytes, _ := json.Marshal(idx)
	if err := VerifyRegistrySignature(unsignedBytes, pub); !errors.Is(err, ErrRegistrySignatureMissing) {
		t.Fatalf("expected ErrRegistrySignatureMissing for unsigned index with pinned key, got %v", err)
	}

	// 6. Bare array MUST fail closed when a pinned key is required.
	arrBytes, _ := json.Marshal(idx.Entries)
	if err := VerifyRegistrySignature(arrBytes, pub); !errors.Is(err, ErrRegistrySignatureMissing) {
		t.Fatalf("expected ErrRegistrySignatureMissing for bare array with pinned key, got %v", err)
	}

	// 7. FetchSignedRegistryIndex works end-to-end over loopback HTTP.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/tampered.json" {
			_, _ = w.Write(tamperedBytes)
			return
		}
		_, _ = w.Write(signedBytes)
	}))
	defer srv.Close()

	entries, err := FetchSignedRegistryIndex(context.Background(), srv.URL+"/index.json", pub)
	if err != nil || len(entries) != 1 || entries[0].ID != "demo-pack" {
		t.Fatalf("FetchSignedRegistryIndex valid: entries=%+v err=%v", entries, err)
	}
	if _, err := FetchSignedRegistryIndex(context.Background(), srv.URL+"/tampered.json", pub); err == nil {
		t.Fatal("expected FetchSignedRegistryIndex to reject tampered index")
	}
}

func TestPluginProtocolV3BidirectionalHostQueryPanelStreamAndV2Shim(t *testing.T) {
	pluginDir := t.TempDir()
	entryName := "v3-plugin"
	if runtime.GOOS == "windows" {
		entryName += ".exe"
	}
	entryPath := filepath.Join(pluginDir, entryName)
	buildTestV3Plugin(t, entryPath)

	data, err := os.ReadFile(entryPath)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	plugin := DiscoveredPlugin{
		Dir:       pluginDir,
		EntryPath: entryPath,
		Manifest: PluginManifest{
			ID:              "v3-demo",
			Name:            "V3 Demo",
			Version:         "2.0.0",
			ProtocolVersion: ProtocolVersionV8,
			Entry:           entryName,
			SHA256:          hex.EncodeToString(sum[:]),
			Capabilities:    []string{CapReadSites, CapUIPanel},
		},
	}

	panelCh := make(chan PluginPanelSchema, 4)
	sup := NewSupervisor(SupervisorConfig{
		Redact: func(s string) string { return strings.ReplaceAll(s, "SECRET_TOKEN", "[REDACTED]") },
		OnHostQuery: func(_ context.Context, pluginID string, req HostQueryRequest) (any, error) {
			if pluginID != "v3-demo" || req.Scope != "sites" {
				return nil, errors.New("unexpected query")
			}
			return []map[string]string{{"domain": "app.test", "runtime": "php"}}, nil
		},
		OnPanelUpdate: func(pluginID string, schema PluginPanelSchema) {
			if pluginID == "v3-demo" {
				panelCh <- schema
			}
		},
		SandboxLimits: DefaultSandboxLimits(),
		RPCTimeout:    5 * time.Second,
		StopTimeout:   2 * time.Second,
	})
	defer sup.StopAll()

	st, err := sup.Start(context.Background(), plugin)
	if err != nil {
		t.Fatalf("Supervisor.Start v4: %v", err)
	}
	if st.ProtocolVersion != ProtocolVersionV8 {
		t.Fatalf("expected protocolVersion=%d, got %d", ProtocolVersionV8, st.ProtocolVersion)
	}

	// Negotiate Protocol v8 via plugin.hello.
	ver, _, err := sup.NegotiateProtocolV7(context.Background(), plugin.Manifest.ID)
	if err != nil || ver != ProtocolVersionV8 {
		t.Fatalf("NegotiateProtocolV7 v8: ver=%d err=%v", ver, err)
	}

	// Trigger bidirectional host.query (allowed read:sites + denied read:logs) and streaming ui.panel.update.
	raw, err := sup.Call(context.Background(), plugin.Manifest.ID, "run.bidirectional", map[string]string{})
	if err != nil {
		t.Fatalf("run.bidirectional call failed: %v", err)
	}
	var res struct {
		SitesCount int  `json:"sitesCount"`
		LogsDenied bool `json:"logsDenied"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		t.Fatalf("unmarshal bidirectional result: %v (%s)", err, string(raw))
	}
	if res.SitesCount != 1 {
		t.Fatalf("expected host.query sitesCount=1, got %+v", res)
	}
	if !res.LogsDenied {
		t.Fatalf("expected ungranted host.query scope=logs to be denied, got %+v", res)
	}

	select {
	case schema := <-panelCh:
		if schema.Title != "Live V3 Panel" || len(schema.Cards) != 1 || schema.Cards[0].Value != "1" {
			t.Fatalf("unexpected streamed panel schema: %+v", schema)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for streamed ui.panel.update notification")
	}

	cached, ok := sup.LatestPanelSchema(plugin.Manifest.ID)
	if !ok || cached.Title != "Live V3 Panel" {
		t.Fatalf("expected LatestPanelSchema cached, got ok=%v schema=%+v", ok, cached)
	}

	// Verify Protocol v2 adapter shim fallback on legacy plugin returning -32601 to plugin.hello.
	v2Dir := t.TempDir()
	v2Name := "v2-legacy"
	if runtime.GOOS == "windows" {
		v2Name += ".exe"
	}
	v2Path := filepath.Join(v2Dir, v2Name)
	buildTestV2LegacyPlugin(t, v2Path)
	v2Data, _ := os.ReadFile(v2Path)
	v2Sum := sha256.Sum256(v2Data)
	v2Plugin := DiscoveredPlugin{
		Dir:       v2Dir,
		EntryPath: v2Path,
		Manifest: PluginManifest{
			ID:           "v2-legacy",
			Name:         "V2 Legacy",
			Version:      "1.0.0",
			Entry:        v2Name,
			SHA256:       hex.EncodeToString(v2Sum[:]),
			Capabilities: []string{CapReadSites},
		},
	}
	if _, err := sup.Start(context.Background(), v2Plugin); !errors.Is(err, ErrPluginProtocolV7Retired) {
		t.Fatalf("expected Supervisor.Start to fail closed with ErrPluginProtocolV7Retired, got err=%v", err)
	}
	if st, ok := sup.Status(v2Plugin.Manifest.ID); ok && st.State == StateRunning {
		t.Fatalf("expected failed plugin to be stopped and removed, got status=%+v", st)
	}
}

func TestPluginSandboxCreationAndLimits(t *testing.T) {
	sb, err := NewSandbox(SandboxLimits{})
	if err != nil {
		t.Fatalf("NewSandbox: %v", err)
	}
	defer func() { _ = sb.Close() }()
	lim := sb.Limits()
	if lim.MemoryLimitBytes != DefaultPluginMemoryCapBytes || lim.MaxProcesses != DefaultPluginMaxProcesses {
		t.Fatalf("unexpected default sandbox limits: %+v", lim)
	}
}

func buildTestV3Plugin(t *testing.T, outPath string) {
	t.Helper()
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
	write := func(v any) {
		b, _ := json.Marshal(v)
		fmt.Println(string(b))
	}
	readResp := func() map[string]any {
		for sc.Scan() {
			var m map[string]any
			if json.Unmarshal(sc.Bytes(), &m) == nil {
				return m
			}
		}
		return nil
	}
	for sc.Scan() {
		var req struct {
			ID     int64           ` + "`json:\"id\"`" + `
			Method string          ` + "`json:\"method\"`" + `
			Params json.RawMessage ` + "`json:\"params\"`" + `
		}
		if err := json.Unmarshal(sc.Bytes(), &req); err != nil {
			continue
		}
		switch req.Method {
		case "plugin.hello":
			write(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"protocolVersion": 8}})
		case "run.bidirectional":
			// 1. Call host.query for granted scope "sites"
			write(map[string]any{"jsonrpc": "2.0", "id": 100, "method": "host.query", "params": map[string]any{"scope": "sites"}})
			sitesResp := readResp()
			sites, _ := sitesResp["result"].([]any)
			// 2. Call host.query for ungranted scope "logs" -> expect error
			write(map[string]any{"jsonrpc": "2.0", "id": 101, "method": "host.query", "params": map[string]any{"scope": "logs"}})
			logsResp := readResp()
			logsDenied := logsResp["error"] != nil
			// 3. Emit ui.panel.update notification (no id)
			write(map[string]any{
				"jsonrpc": "2.0",
				"method":  "ui.panel.update",
				"params": map[string]any{
					"title": "Live V3 Panel",
					"cards": []map[string]any{{"id": "c1", "label": "Sites", "value": fmt.Sprintf("%d", len(sites)), "tone": "ok"}},
				},
			})
			// 4. Reply to host's run.bidirectional request
			write(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"sitesCount": len(sites), "logsDenied": logsDenied}})
		}
	}
}
`
	srcFile := filepath.Join(srcDir, "main.go")
	if err := os.WriteFile(srcFile, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "build", "-o", outPath, srcFile)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build v3 plugin: %v\n%s", err, string(out))
	}
}

func buildTestV2LegacyPlugin(t *testing.T, outPath string) {
	t.Helper()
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
	for sc.Scan() {
		var req struct {
			ID     int64  ` + "`json:\"id\"`" + `
			Method string ` + "`json:\"method\"`" + `
		}
		if err := json.Unmarshal(sc.Bytes(), &req); err != nil {
			continue
		}
		if req.Method == "plugin.hello" {
			b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": -32601, "message": "method not found"}})
			fmt.Println(string(b))
			continue
		}
		b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"ok": true}})
		fmt.Println(string(b))
	}
}
`
	srcFile := filepath.Join(srcDir, "main.go")
	if err := os.WriteFile(srcFile, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "build", "-o", outPath, srcFile)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build v2 plugin: %v\n%s", err, string(out))
	}
}
