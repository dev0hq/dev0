package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/plugins"
	"github.com/dev0hq/dev0/internal/store"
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
		case "plugin.hello":
			result = map[string]any{"protocolVersion": 5, "features": []string{"ui:tab", "formatter:sql", "formatter:redis", "mcp:tool"}}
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
		ProtocolVersion: plugins.ProtocolVersionV5,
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

func writeV5TestPlugin(t *testing.T, baseDir, id string, caps []string) {
	t.Helper()
	pluginDir := filepath.Join(baseDir, plugins.PluginsDirName, id)
	if err := os.MkdirAll(pluginDir, 0o755); err != nil {
		t.Fatal(err)
	}
	entryName := "plugin-v5"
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
		case "plugin.hello":
			result = map[string]any{"protocolVersion": 6, "features": []string{"log:parser", "db:driver:stream"}}
		case "log.parse":
			var p struct {
				Source string   ` + "`json:\"source\"`" + `
				Lines  []string ` + "`json:\"lines\"`" + `
			}
			_ = json.Unmarshal(req.Params, &p)
			entries := make([]map[string]any, len(p.Lines))
			for i, l := range p.Lines {
				entries[i] = map[string]any{
					"timestamp": "2026-12-26T00:00:00Z",
					"level":     "error",
					"message":   "v5:" + l,
					"fields":    map[string]string{"password": "secret-pw"},
				}
			}
			result = map[string]any{"entries": entries}
		case "db.query.stream":
			var p struct {
				StreamID string ` + "`json:\"streamId\"`" + `
			}
			_ = json.Unmarshal(req.Params, &p)
			for _, notif := range []map[string]any{
				{"jsonrpc": "2.0", "method": "db.query.stream.chunk", "params": map[string]any{"streamId": p.StreamID, "columns": []string{"id", "name"}, "rows": [][]any{{1, "alice"}, {2, "bob"}}, "seq": 1}},
				{"jsonrpc": "2.0", "method": "db.query.stream.chunk", "params": map[string]any{"streamId": p.StreamID, "columns": []string{"id", "name"}, "rows": [][]any{{3, "carol"}}, "seq": 2, "done": true}},
				{"jsonrpc": "2.0", "method": "db.query.stream.end", "params": map[string]any{"streamId": p.StreamID, "totalRows": 3}},
			} {
				nb, _ := json.Marshal(notif)
				fmt.Println(string(nb))
			}
			result = map[string]any{"streamId": p.StreamID, "accepted": true}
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
		t.Fatalf("build v5 plugin: %v\n%s", err, string(out))
	}
	bin, err := os.ReadFile(entryPath)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(bin)
	manifest := plugins.PluginManifest{
		ID:              id,
		Name:            "V5 Test Plugin",
		Version:         "1.0.0",
		ProtocolVersion: plugins.ProtocolVersionV6,
		Entry:           entryName,
		SHA256:          hex.EncodeToString(sum[:]),
		Capabilities:    caps,
	}
	mb, _ := json.MarshalIndent(manifest, "", "  ")
	if err := os.WriteFile(filepath.Join(pluginDir, plugins.ManifestFileName), mb, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestWave1PluginV5LogsDBStreamAndCLIV3(t *testing.T) {
	a, _ := newTestApp(t)
	pm := testMod[*PluginsModule](t, a, "plugins")
	lm := testMod[*LogsModule](t, a, "logs")
	dm := testMod[*DBModule](t, a, "database")

	if err := a.db.ApplyModuleMigrations(pm.Manifest().ID, pm.Migrations()); err != nil {
		t.Fatal(err)
	}
	if err := pm.Init(a.host.deps); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pm.Close() })

	writeV5TestPlugin(t, a.paths.BaseDir, "v5-demo", []string{plugins.CapLogParser, plugins.CapDBDriverStream})
	if _, err := pm.api.ApprovePlugin("v5-demo"); err != nil {
		t.Fatalf("ApprovePlugin: %v", err)
	}
	st, err := pm.api.StartPlugin("v5-demo")
	if err != nil {
		t.Fatalf("StartPlugin: %v", err)
	}
	t.Cleanup(func() { _ = pm.api.StopPlugin("v5-demo") })
	if st.ProtocolVersion != plugins.ProtocolVersionV6 || !slices.Contains(st.Features, "log:parser") {
		t.Fatalf("expected Start to negotiate v6 and features, got %+v", st)
	}

	// Logs integration: ListLogParsers + TailLogFile via plugin:v5-demo.
	parsers := lm.api.ListLogParsers()
	if !slices.Contains(parsers, "plugin:v5-demo") {
		t.Fatalf("expected plugin:v5-demo in ListLogParsers(), got %v", parsers)
	}
	logFile := filepath.Join(a.paths.LogsDir, "sample.log")
	if err := os.WriteFile(logFile, []byte("hello token=ghp_1234567890abcdef1234567890abcdef1234\nsecond line\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	parsedEntries, err := lm.api.TailLogFile(logFile, "plugin:v5-demo", 10)
	if err != nil {
		t.Fatalf("TailLogFile plugin:v5-demo: %v", err)
	}
	if len(parsedEntries) != 2 || !strings.HasPrefix(parsedEntries[0].Message, "v5:") || parsedEntries[0].Level != "err" {
		t.Fatalf("unexpected plugin-parsed log entries: %+v", parsedEntries)
	}
	if strings.Contains(parsedEntries[0].Message, "ghp_1234567890abcdef1234567890abcdef1234") || parsedEntries[0].Fields["password"] != "[REDACTED]" {
		t.Fatalf("expected redacted plugin log entry, got %+v", parsedEntries[0])
	}

	// DB stream integration: Safe Mode + confirmProd + streaming chunks.
	prodConn := store.DBConnection{
		ID:     "prod-db-1",
		Label:  "Prod DB",
		Engine: "sqlite",
		Host:   filepath.Join(t.TempDir(), "prod.sqlite"),
		Env:    "prod-us",
	}
	if err := a.db.SaveDBConnection(prodConn); err != nil {
		t.Fatal(err)
	}
	if _, err := dm.api.StreamDBQueryViaPlugin("v5-demo", "", "DROP TABLE users", 10, 100, false); err == nil {
		t.Fatal("expected Safe Mode to block DROP TABLE in StreamDBQueryViaPlugin")
	}
	if _, err := dm.api.StreamDBQueryViaPlugin("v5-demo", "prod-db-1", "SELECT 1", 10, 100, false); err == nil {
		t.Fatal("expected prod-us connection to require confirmProd=true")
	}
	streamRes, err := dm.api.StreamDBQueryViaPlugin("v5-demo", "prod-db-1", "SELECT id, name FROM users", 10, 100, true)
	if err != nil {
		t.Fatalf("StreamDBQueryViaPlugin: %v", err)
	}
	if streamRes.TotalRows != 3 || len(streamRes.Chunks) != 2 || !slices.Equal(streamRes.Columns, []string{"id", "name"}) {
		t.Fatalf("unexpected stream result: %+v", streamRes)
	}

	// CLI v3: plugin list & negotiate.
	pList, ok, err := a.RunCLI("plugin", []string{"list"})
	if !ok || err != nil {
		t.Fatalf("CLI plugin list: ok=%v err=%v", ok, err)
	}
	if infos, isList := pList.([]PluginInfo); !isList || len(infos) != 1 || infos[0].Manifest.ID != "v5-demo" {
		t.Fatalf("unexpected CLI plugin list result: %#v", pList)
	}
	negRes, ok, err := a.RunCLI("plugin", []string{"negotiate", "v5-demo"})
	if !ok || err != nil {
		t.Fatalf("CLI plugin negotiate: ok=%v err=%v", ok, err)
	}
	if neg, isNeg := negRes.(PluginNegotiationResult); !isNeg || neg.ProtocolVersion != 6 || !slices.Contains(neg.Features, "db:driver:stream") {
		t.Fatalf("unexpected CLI plugin negotiate result: %#v", negRes)
	}
	if _, ok, err := a.RunCLI("plugin", []string{"negotiate"}); !ok || err == nil {
		t.Fatal("expected CLI plugin negotiate without id to fail")
	}

	// CLI v3: daemon status/proxy/tunnels/jobs against live mock IPC server.
	ep := testAttachEndpoint(t)
	ln, err := daemon.Listen(ep)
	if err != nil {
		t.Fatalf("daemon.Listen: %v", err)
	}
	srv := daemon.NewServer(daemon.ServerConfig{Version: AppVersion, Endpoint: ep})
	_ = srv.Register("proxy.status", func(context.Context, json.RawMessage) (any, error) {
		return daemon.ProxyOwnerStatus{Owned: true, Running: true, Routes: 2}, nil
	})
	_ = srv.Register("tunnel.list", func(context.Context, json.RawMessage) (any, error) {
		return []daemon.TunnelRecord{{ID: "t1", HostID: "h1", State: "up"}}, nil
	})
	_ = srv.Register("jobs.list", func(context.Context, json.RawMessage) (any, error) {
		return []daemon.ScheduledJob{{ID: "j1", Name: "nightly", Schedule: "0 2 * * *", Enabled: true}}, nil
	})
	_ = srv.Register("jobs.history", func(context.Context, json.RawMessage) (any, error) {
		return []daemon.JobHistoryEntry{}, nil
	})
	_ = srv.Register("mcp.status", func(context.Context, json.RawMessage) (any, error) {
		return map[string]any{"running": false}, nil
	})
	_ = srv.Register("db.pool.list", func(context.Context, json.RawMessage) (any, error) {
		return []any{}, nil
	})
	_ = srv.Register("window.list", func(context.Context, json.RawMessage) (any, error) {
		return []any{}, nil
	})
	_ = srv.Register("pty.list", func(context.Context, json.RawMessage) (any, error) {
		return []any{}, nil
	})
	srvCtx, srvCancel := context.WithCancel(context.Background())
	defer srvCancel()
	srvDone := make(chan error, 1)
	go func() { srvDone <- srv.Serve(srvCtx, ln) }()

	for _, sub := range []string{"status", "proxy", "tunnels", "jobs", "mcp", "pools", "windows", "pty"} {
		res, ok, err := a.RunCLI("daemon", []string{sub, "--socket", ep})
		if !ok || err != nil {
			t.Fatalf("CLI daemon %s: ok=%v err=%v", sub, ok, err)
		}
		stdout, stderr, code := FormatCLIResponse("daemon", res, err)
		if code != 0 || stderr != "" {
			t.Fatalf("FormatCLIResponse daemon %s: code=%d stderr=%q", sub, code, stderr)
		}
		var env CLIEnvelope
		if jErr := json.Unmarshal(stdout, &env); jErr != nil || !env.OK || env.Version != CLIVersion {
			t.Fatalf("invalid CLI v4 envelope for daemon %s: %s (err=%v)", sub, string(stdout), jErr)
		}
	}
	if _, ok, err := a.RunCLI("daemon", []string{"bogus"}); !ok || err == nil {
		t.Fatal("expected unknown daemon subcommand error")
	}
	// Verify flat aliases remain registered.
	var foundStatus, foundDaemon, foundPlugin bool
	for _, cmd := range a.coreCLICommands() {
		switch cmd.Name {
		case "status":
			foundStatus = true
		case CLIDaemonCommandName:
			foundDaemon = true
		case CLIPluginCommandName:
			foundPlugin = true
		}
	}
	if !foundStatus || !foundDaemon || !foundPlugin {
		t.Fatalf("expected status, daemon, and plugin registered in coreCLICommands()")
	}

	srvCancel()
	<-srvDone //nolint:errcheck
}
