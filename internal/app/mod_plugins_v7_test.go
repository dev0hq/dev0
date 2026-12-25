package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/plugins"
)

func writeV4TestPlugin(t *testing.T, baseDir, id string, caps []string) {
	t.Helper()
	pluginDir := filepath.Join(baseDir, plugins.PluginsDirName, id)
	if err := os.MkdirAll(pluginDir, 0o755); err != nil {
		t.Fatal(err)
	}
	entryName := "plugin-v4"
	if runtime.GOOS == "windows" {
		entryName += ".exe"
	}
	entryPath := filepath.Join(pluginDir, entryName)

	src := `package main
import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"strings"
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
		var result any
		switch req.Method {
		case "ui.tabs.list":
			result = map[string]any{"tabs": []map[string]any{
				{"id": "good-tab", "title": "Good Tab", "route": "/good", "order": 1},
				{"id": "bad-tab", "title": "Bad Tab", "route": "/../escape", "order": 2},
			}}
		case "formatter.sql":
			var p struct{ SQL string ` + "`json:\"sql\"`" + ` }
			_ = json.Unmarshal(req.Params, &p)
			result = map[string]string{"formatted": strings.ToUpper(strings.TrimSpace(p.SQL)) + ";"}
		case "formatter.redis":
			var p struct{ Value string ` + "`json:\"value\"`" + ` }
			_ = json.Unmarshal(req.Params, &p)
			result = map[string]string{"formatted": "REDIS:" + p.Value}
		case "mcp.tools.list":
			result = map[string]any{"tools": []map[string]any{
				{"name": "demo.read", "description": "Read demo", "readOnly": true},
				{"name": "demo.write", "description": "Mutate demo", "readOnly": false},
			}}
		case "mcp.tools.call":
			var p struct {
				Name      string         ` + "`json:\"name\"`" + `
				Arguments map[string]any ` + "`json:\"arguments\"`" + `
			}
			_ = json.Unmarshal(req.Params, &p)
			result = map[string]any{"tool": p.Name, "ok": true}
		default:
			result = map[string]any{"ok": true}
		}
		b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
		fmt.Println(string(b))
	}
}
`
	srcFile := filepath.Join(t.TempDir(), "main.go")
	if err := os.WriteFile(srcFile, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "build", "-o", entryPath, srcFile)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build v4 plugin: %v\n%s", err, string(out))
	}
	bin, err := os.ReadFile(entryPath)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(bin)
	manifest := plugins.PluginManifest{
		ID:              id,
		Name:            "V4 Test Plugin",
		Version:         "1.0.0",
		ProtocolVersion: plugins.ProtocolVersionV4,
		Entry:           entryName,
		SHA256:          hex.EncodeToString(sum[:]),
		Capabilities:    caps,
	}
	mb, _ := json.MarshalIndent(manifest, "", "  ")
	if err := os.WriteFile(filepath.Join(pluginDir, plugins.ManifestFileName), mb, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestPluginsV7ProtocolV4RuntimeWiring(t *testing.T) {
	mod, baseDir := setupPluginsTestModule(t)
	caps := []string{plugins.CapUITab, plugins.CapFormatterSQL, plugins.CapFormatterRedis, plugins.CapMCPTool}
	writeV4TestPlugin(t, baseDir, "v4-demo", caps)

	// Unapproved plugin must fail.
	if _, err := mod.api.FormatSQLWithPlugin("v4-demo", "select 1"); err == nil {
		t.Fatal("expected unapproved plugin rejected")
	}

	if _, err := mod.api.ApprovePlugin("v4-demo"); err != nil {
		t.Fatalf("ApprovePlugin: %v", err)
	}
	if _, err := mod.api.StartPlugin("v4-demo"); err != nil {
		t.Fatalf("StartPlugin: %v", err)
	}
	t.Cleanup(func() { _ = mod.api.StopPlugin("v4-demo") })

	// Tabs: valid tab kept, traversal tab dropped.
	tabs, err := mod.api.ListPluginTabs()
	if err != nil {
		t.Fatalf("ListPluginTabs: %v", err)
	}
	if len(tabs) != 1 || tabs[0].ID != "good-tab" || tabs[0].PluginID != "v4-demo" {
		t.Fatalf("unexpected tabs: %+v", tabs)
	}

	// Formatters.
	sqlOut, err := mod.api.FormatSQLWithPlugin("v4-demo", "select 1")
	if err != nil || sqlOut != "SELECT 1;" {
		t.Fatalf("FormatSQLWithPlugin: out=%q err=%v", sqlOut, err)
	}
	redisOut, err := mod.api.FormatRedisWithPlugin("v4-demo", "hello")
	if err != nil || redisOut != "REDIS:hello" {
		t.Fatalf("FormatRedisWithPlugin: out=%q err=%v", redisOut, err)
	}

	// MCP tools listing.
	tools, err := mod.api.ListPluginMCPTools("")
	if err != nil || len(tools) != 2 {
		t.Fatalf("ListPluginMCPTools: tools=%+v err=%v", tools, err)
	}

	// Read-only tool allowed in read-only mode.
	raw, err := mod.api.CallPluginMCPTool("v4-demo", "demo.read", map[string]any{"token": "ghp_1234567890abcdef1234567890abcdef1234"}, MCPModeReadOnly)
	if err != nil || !strings.Contains(string(raw), `"ok":true`) {
		t.Fatalf("CallPluginMCPTool read: raw=%s err=%v", string(raw), err)
	}

	// Mutating tool blocked in read-only mode.
	if _, err := mod.api.CallPluginMCPTool("v4-demo", "demo.write", map[string]any{"k": "v"}, MCPModeReadOnly); err == nil {
		t.Fatal("expected mutating tool blocked in read-only mode")
	}

	// Mutating tool in interactive-write mode fails closed without approver.
	if _, err := mod.api.CallPluginMCPTool("v4-demo", "demo.write", map[string]any{"k": "v"}, MCPModeInteractiveWrite); !errors.Is(err, ErrMCPNoGUIApprover) {
		t.Fatalf("expected ErrMCPNoGUIApprover, got %v", err)
	}

	// Undeclared tool rejected.
	if _, err := mod.api.CallPluginMCPTool("v4-demo", "demo.unknown", nil, MCPModeInteractiveWrite); err == nil {
		t.Fatal("expected undeclared tool rejected")
	}

	// Mutating tool denied when approver rejects.
	setPluginMCPWriteApprover(mod, func(_ string, _ json.RawMessage) error {
		return errors.New("denied by test")
	})
	t.Cleanup(func() { setPluginMCPWriteApprover(mod, nil) })
	if _, err := mod.api.CallPluginMCPTool("v4-demo", "demo.write", map[string]any{"k": "v"}, MCPModeInteractiveWrite); err == nil {
		t.Fatal("expected rejected write tool to return error")
	}

	// Mutating tool succeeds when approver approves.
	setPluginMCPWriteApprover(mod, func(_ string, _ json.RawMessage) error {
		return nil
	})
	wraw, err := mod.api.CallPluginMCPTool("v4-demo", "demo.write", map[string]any{"secret": "supersecret"}, MCPModeInteractiveWrite)
	if err != nil || !strings.Contains(string(wraw), `"demo.write"`) {
		t.Fatalf("CallPluginMCPTool approved write: raw=%s err=%v", string(wraw), err)
	}

	// Verify SQLite audit ring persisted redacted entries.
	deps, _, _ := mod.state()
	audit, err := loadMCPAuditEntriesSQL(deps.DB, 50)
	if err != nil {
		t.Fatalf("loadMCPAuditEntriesSQL: %v", err)
	}
	if len(audit) < 5 {
		t.Fatalf("expected at least 5 audit entries, got %d", len(audit))
	}
	for _, entry := range audit {
		if strings.Contains(entry.Summary, "ghp_1234567890abcdef1234567890abcdef1234") || strings.Contains(entry.Summary, "supersecret") {
			t.Fatalf("audit entry leaked secret: %+v", entry)
		}
	}
}
