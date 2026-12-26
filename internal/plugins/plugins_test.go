package plugins

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestLoadPacksValidAndRejectsUnsafe(t *testing.T) {
	base := t.TempDir()
	packsDir := filepath.Join(base, PacksDirName)
	if err := os.MkdirAll(packsDir, 0o755); err != nil {
		t.Fatal(err)
	}

	valid := `{
		"id": "laravel-pack",
		"name": "Laravel Starter Pack",
		"version": "1.0.0",
		"description": "Declarative presets only",
		"serviceManifests": [{
			"id": "meilisearch",
			"name": "Meilisearch",
			"category": "search",
			"binaryNames": ["meilisearch.exe"],
			"defaultPorts": [7700],
			"enabled": true
		}],
		"logParsers": [{
			"id": "laravel-log",
			"name": "Laravel Log",
			"source": "app",
			"pattern": "^\\[(?P<level>[A-Z]+)\\] (?P<msg>.*)$",
			"levelGroup": "level",
			"messageGroup": "msg"
		}],
		"httpTemplates": [{
			"id": "health",
			"name": "Health Check",
			"method": "GET",
			"url": "http://127.0.0.1:8000/up",
			"headers": {"Accept": "application/json"}
		}],
		"scaffolds": [{
			"id": "env-tpl",
			"name": "Env Example",
			"runtime": "php",
			"files": {".env.example": "APP_ENV=local\n"}
		}]
	}`
	if err := os.WriteFile(filepath.Join(packsDir, "laravel.json"), []byte(valid), 0o600); err != nil {
		t.Fatal(err)
	}

	packs, err := LoadPacks(base)
	if err != nil {
		t.Fatalf("LoadPacks valid: %v", err)
	}
	if len(packs) != 1 || packs[0].ID != "laravel-pack" {
		t.Fatalf("unexpected packs: %+v", packs)
	}
	if len(packs[0].ServiceManifests) != 1 || packs[0].ServiceManifests[0].BuiltIn {
		t.Fatalf("expected non-builtin service manifest, got %+v", packs[0].ServiceManifests)
	}

	// Reject oversized pack (> 512 KiB).
	bigDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(bigDir, PacksDirName), 0o755); err != nil {
		t.Fatal(err)
	}
	oversized := bytes.Repeat([]byte("a"), MaxPackFileBytes+10)
	if err := os.WriteFile(filepath.Join(bigDir, PacksDirName, "big.json"), oversized, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadPacks(bigDir); err == nil {
		t.Fatal("expected oversized pack to fail")
	}

	// Reject executable / unknown fields.
	if _, err := ParsePackJSON([]byte(`{"id":"bad","name":"Bad","exec":"cmd.exe"}`)); err == nil {
		t.Fatal("expected unknown executable field to be rejected")
	}

	// Reject path traversal in scaffold files.
	if _, err := ParsePackJSON([]byte(`{"id":"bad","name":"Bad","scaffolds":[{"id":"s1","name":"S","files":{"../evil.txt":"x"}}]}`)); err == nil {
		t.Fatal("expected scaffold path traversal to be rejected")
	}

	// Reject invalid regex in log parser.
	if _, err := ParsePackJSON([]byte(`{"id":"bad","name":"Bad","logParsers":[{"id":"p1","name":"P","pattern":"[unclosed"}]}`)); err == nil {
		t.Fatal("expected invalid regex pattern to be rejected")
	}
}

func TestManifestValidationAndSHA256(t *testing.T) {
	dir := t.TempDir()
	binName := "plugin.bin"
	payload := []byte("deterministic-plugin-binary")
	binPath := filepath.Join(dir, binName)
	if err := os.WriteFile(binPath, payload, 0o700); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(payload)
	hexSum := hex.EncodeToString(sum[:])

	manifest := PluginManifest{
		ID:           "demo-plugin",
		Name:         "Demo Plugin",
		Version:      "0.1.0",
		Entry:        binName,
		SHA256:       hexSum,
		Capabilities: []string{CapReadSites, CapReadLogs},
		Description:  "Read-only demo",
	}
	if err := VerifyPluginBinarySHA256(dir, manifest); err != nil {
		t.Fatalf("VerifyPluginBinarySHA256 valid: %v", err)
	}

	// Tamper 1 byte -> must fail.
	tampered := append([]byte(nil), payload...)
	tampered[0] ^= 0xFF
	if err := os.WriteFile(binPath, tampered, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := VerifyPluginBinarySHA256(dir, manifest); err == nil {
		t.Fatal("expected tampered binary digest check to fail")
	}

	cases := []struct {
		name string
		mod  func(*PluginManifest)
	}{
		{"uppercase id", func(m *PluginManifest) { m.ID = "BadID" }},
		{"unc entry", func(m *PluginManifest) { m.Entry = `\\server\share\plugin.exe` }},
		{"traversal entry", func(m *PluginManifest) { m.Entry = `../escape.exe` }},
		{"absolute entry", func(m *PluginManifest) { m.Entry = `/usr/bin/plugin` }},
		{"bad capability", func(m *PluginManifest) { m.Capabilities = []string{"exec:shell"} }},
		{"duplicate capability", func(m *PluginManifest) { m.Capabilities = []string{CapReadLogs, CapReadLogs} }},
		{"short sha256", func(m *PluginManifest) { m.SHA256 = "abcd" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := manifest
			tc.mod(&m)
			if err := ValidateManifest(m); err == nil {
				t.Fatalf("expected validation failure for %s", tc.name)
			}
		})
	}
}

func TestRPCFramingAndBounds(t *testing.T) {
	frame, err := EncodeRPCFrame(RPCRequest{
		JSONRPC: JSONRPCVersion,
		ID:      7,
		Method:  "ping",
		Params:  json.RawMessage(`{"a":1}`),
	})
	if err != nil {
		t.Fatalf("EncodeRPCFrame: %v", err)
	}
	req, err := ParseRPCRequest(frame)
	if err != nil || req.ID != 7 || req.Method != "ping" {
		t.Fatalf("ParseRPCRequest: req=%+v err=%v", req, err)
	}

	respFrame := []byte(`{"jsonrpc":"2.0","id":7,"result":{"ok":true}}` + "\n")
	resp, err := ParseRPCResponse(respFrame)
	if err != nil || resp.ID == nil || *resp.ID != 7 {
		t.Fatalf("ParseRPCResponse: resp=%+v err=%v", resp, err)
	}

	if _, err := ParseRPCResponse([]byte(`{"jsonrpc":"1.0","id":1,"result":{}}`)); !errors.Is(err, ErrInvalidFrame) {
		t.Fatalf("expected ErrInvalidFrame for wrong version, got %v", err)
	}
	if _, err := ParseRPCResponse([]byte(`{"jsonrpc":"2.0","id":1}`)); !errors.Is(err, ErrInvalidFrame) {
		t.Fatalf("expected ErrInvalidFrame when both result and error missing, got %v", err)
	}
	if _, err := ParseRPCResponse([]byte(`{"jsonrpc":"2.0","id":1,"result":{}} trailing`)); !errors.Is(err, ErrInvalidFrame) {
		t.Fatalf("expected ErrInvalidFrame for trailing bytes, got %v", err)
	}

	oversized := append(bytes.Repeat([]byte("x"), MaxRPCMessageBytes+1), '\n')
	if _, err := ReadBoundedLine(bufio.NewReader(bytes.NewReader(oversized)), MaxRPCMessageBytes); !errors.Is(err, ErrFrameTooLarge) {
		t.Fatalf("expected ErrFrameTooLarge, got %v", err)
	}
}

func TestSupervisorStartCallStopAndRedact(t *testing.T) {
	pluginDir := t.TempDir()
	entryName := "echo-plugin"
	if runtime.GOOS == "windows" {
		entryName += ".exe"
	}
	entryPath := filepath.Join(pluginDir, entryName)
	buildTestEchoPlugin(t, entryPath)

	data, err := os.ReadFile(entryPath)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	plugin := DiscoveredPlugin{
		Dir:       pluginDir,
		EntryPath: entryPath,
		Manifest: PluginManifest{
			ID:           "echo-test",
			Name:         "Echo Test",
			Version:      "1.0.0",
			Entry:        entryName,
			SHA256:       hex.EncodeToString(sum[:]),
			Capabilities: []string{CapReadSites},
		},
	}

	var loggedMu sync.Mutex
	var logged []string
	sup := NewSupervisor(SupervisorConfig{
		Redact: func(s string) string {
			return strings.ReplaceAll(s, "SUPER_SECRET_VALUE", "[REDACTED]")
		},
		OnLog: func(_, _, msg string) {
			loggedMu.Lock()
			logged = append(logged, msg)
			loggedMu.Unlock()
		},
		RPCTimeout:  5 * time.Second,
		StopTimeout: 2 * time.Second,
	})
	defer sup.StopAll()

	// Refuse mismatched digest.
	bad := plugin
	bad.Manifest.SHA256 = strings.Repeat("0", 64)
	if _, err := sup.Start(context.Background(), bad); err == nil {
		t.Fatal("expected Start to reject wrong sha256")
	}

	st, err := sup.Start(context.Background(), plugin)
	if err != nil {
		t.Fatalf("Supervisor.Start: %v", err)
	}
	if st.State != StateRunning || st.PID == 0 {
		t.Fatalf("expected running status with PID, got %+v", st)
	}

	raw, err := sup.Call(context.Background(), plugin.Manifest.ID, "echo", map[string]string{"msg": "hello"})
	if err != nil {
		t.Fatalf("Supervisor.Call: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal echo result: %v", err)
	}
	if got["echo"] != "hello" {
		t.Fatalf("expected echo=hello, got %+v", got)
	}

	if err := sup.Stop(plugin.Manifest.ID); err != nil {
		t.Fatalf("Supervisor.Stop: %v", err)
	}
	after, ok := sup.Status(plugin.Manifest.ID)
	if !ok || after.State == StateRunning {
		t.Fatalf("expected plugin stopped, got ok=%v status=%+v", ok, after)
	}
	if strings.Contains(after.LastStderr, "SUPER_SECRET_VALUE") || !strings.Contains(after.LastStderr, "[REDACTED]") {
		t.Fatalf("expected redacted stderr, got %q", after.LastStderr)
	}
	loggedMu.Lock()
	loggedCopy := append([]string(nil), logged...)
	loggedMu.Unlock()
	if len(loggedCopy) == 0 || strings.Contains(strings.Join(loggedCopy, "\n"), "SUPER_SECRET_VALUE") {
		t.Fatalf("expected redacted log callback entries, got %+v", loggedCopy)
	}
}

func buildTestEchoPlugin(t *testing.T, outPath string) {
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
	fmt.Fprintln(os.Stderr, "token=SUPER_SECRET_VALUE boot complete")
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
		var result any
		if req.Method == "plugin.hello" {
			result = map[string]any{"protocolVersion": 6, "features": []string{}}
		} else {
			var p map[string]string
			_ = json.Unmarshal(req.Params, &p)
			result = map[string]any{"method": req.Method, "echo": p["msg"]}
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
	cmd := exec.Command("go", "build", "-o", outPath, srcFile)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build test plugin: %v\n%s", err, string(out))
	}
}
