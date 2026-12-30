package app

import (
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/services"
	"github.com/dev0hq/dev0/internal/store"
	"github.com/dev0hq/dev0/internal/vhosts"
	"github.com/dev0hq/dev0/internal/winproc"
	"github.com/dev0hq/dev0/internal/workspace"
)

func (a *App) coreCLICommands() []CLICommand {
	return []CLICommand{
		{Name: "up", Summary: "Start all auto-start local services"},
		{Name: "down", Summary: "Stop all running services and watchers"},
		{Name: "status", Summary: "Show compact JSON status of services, PHP pools, watchers, and sites"},
		{Name: "top", Summary: "Show live snapshot of services, watchers, memory/CPU, and dev0d status"},
		{Name: "attach", Summary: "Attach to or manage detachable dev0d PTY sessions: attach <session> | --list | --create | --kill <id>"},
		{Name: "run", Summary: "Run a discovered site task: run <site> <task>"},
		{Name: "config", Summary: "Inspect or validate configuration: config <path|validate>"},
		{Name: CLIVaultCommandName, Summary: "Manage .dev0.vault workspace secrets: vault <seal|unseal|status|rotate|lock|diff|delete-key> [flags]"},
		{Name: CLIDaemonCommandName, Summary: "Inspect, reload, or stop dev0d runtime ownership: daemon <status|proxy|tunnels|jobs|mcp|pools|windows|pty|reload|stop> [--socket <endpoint>]"},
		{Name: CLIDBCommandName, Summary: "Run CI database plan drift checks: db plan-check --conn <id> [--queries <file>] [--baseline <file>]"},
		{Name: CLIMailCommandName, Summary: "Inspect or control local Mailpit/SMTP fallback inbox: mail <status|list|search|get|diagnose|audit|links|tags|mark-read|delete|clear|fallback> [...]"},
		{Name: CLIAnalyticsCommandName, Summary: "Run local CSV/JSONL/Parquet file analytics: analytics <inspect|query|export-ndjson|export-parquet> [...]"},
		{Name: CLISchemaCommandName, Summary: "List or export dev0 JSON schemas: schema <list|export> [--name <schema>] [--out <dir>] [--dir <schemasDir>]"},
		{Name: CLIPluginCommandName, Summary: "Manage, inspect, or negotiate plugins (alias: plugins): plugin <list|packs|verify|start|stop|approve|revoke|uninstall|negotiate> [...]"},
		{Name: "protocol-floor", Summary: "Print active CLI, IPC, plugin, config, and workspace protocol/schema floor versions"},
		{Name: "schema-validate", Summary: "Validate a config.json or .dev0.json file against current schema floors: schema-validate --path <file> [--kind auto|config|workspace]"},
		{Name: "plugin-verify-sig", Summary: "Verify a plugin registry feed signature (Ed25519 or Cosign): plugin-verify-sig --feed <file> [--mode any|ed25519|cosign] [...]"},
		{Name: "diag", Summary: "Write a secret-redacted diagnostic .zip bundle: diag [outPath]"},
	}
}

func (a *App) servicesMod() *ServicesModule {
	if a.host == nil {
		return nil
	}
	if modAny, ok := a.host.Get("services"); ok {
		if sm, ok := modAny.(*ServicesModule); ok {
			return sm
		}
	}
	return nil
}

func (a *App) sitesMod() *SitesModule {
	if a.host == nil {
		return nil
	}
	if modAny, ok := a.host.Get("sites"); ok {
		if sm, ok := modAny.(*SitesModule); ok {
			return sm
		}
	}
	return nil
}

func (a *App) runCoreCLI(name string, args []string) (any, bool, error) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "up":
		sm := a.servicesMod()
		if sm == nil {
			return nil, true, moduleDisabledError("services")
		}
		return sm.api.StartAllServices(), true, nil
	case "down":
		sm := a.servicesMod()
		if sm == nil {
			return nil, true, moduleDisabledError("services")
		}
		return sm.api.StopAllServices(), true, nil
	case "status":
		return a.buildCLIStatus(), true, nil
	case "top":
		for _, arg := range args {
			aTrim := strings.ToLower(strings.TrimSpace(arg))
			if aTrim == "--watch" || aTrim == "-w" {
				snap, err := a.runTopWatchCLI(context.Background())
				return snap, true, err
			}
		}
		deps := Deps{Host: a.host}
		if sm := a.servicesMod(); sm != nil {
			deps.ListServiceStatuses = sm.api.ListServices
		}
		snap := BuildTopSnapshot(deps)
		if len(args) > 0 && strings.EqualFold(strings.TrimSpace(args[0]), "--table") {
			return map[string]any{"table": FormatTopTable(snap), "snapshot": snap}, true, nil
		}
		return snap, true, nil
	case "attach":
		res, err := a.runCLIAttach(args)
		return res, true, err
	case "run":
		res, err := a.runCLISiteTask(args)
		return res, true, err
	case "config":
		res, err := a.runCLIConfig(args)
		return res, true, err
	case CLIVaultCommandName:
		res, err := a.DispatchVaultCLI(args)
		return res, true, err
	case CLIDaemonCommandName:
		res, err := a.runCLIDaemon(args)
		return res, true, err
	case CLIDBCommandName:
		if len(args) > 0 && strings.EqualFold(strings.TrimSpace(args[0]), "plan-check") {
			res, err := a.runCLIDBPlanCheck(args[1:])
			return res, true, err
		}
		return nil, false, nil
	case CLIMailCommandName:
		res, err := a.runCLIMail(args)
		return res, true, err
	case CLIAnalyticsCommandName:
		res, err := a.runCLIAnalytics(args)
		return res, true, err
	case CLISchemaCommandName:
		res, err := a.runCLISchema(args)
		return res, true, err
	case CLIPluginCommandName, "plugins":
		res, err := a.runCLIPlugin(args)
		return res, true, err
	case "protocol-floor", "schema-validate", "plugin-verify-sig":
		return a.RunCLIV6Command(name, args)
	case "diag":
		outPath := ""
		if len(args) > 0 {
			outPath = args[0]
		}
		bundlePath, err := a.CreateDiagnosticBundle(outPath)
		return map[string]any{"bundlePath": bundlePath}, true, err
	default:
		return nil, false, nil
	}
}

func (a *App) buildCLIStatus() map[string]any {
	var svcs []services.ServiceStatus
	var pools []services.PHPPoolStatus
	var watchers []services.WatcherStatus
	if sm := a.servicesMod(); sm != nil {
		svcs = sm.api.ListServices()
		pools = sm.api.ListPHPPools()
		watchers = sm.api.ListWatchers()
	}
	siteCount := 0
	if stm := a.sitesMod(); stm != nil {
		siteCount = len(stm.ListSites())
	}
	running := 0
	for _, s := range svcs {
		if s.Status == "running" {
			running++
		}
	}
	return map[string]any{
		"version":         AppVersion,
		"servicesRunning": running,
		"servicesTotal":   len(svcs),
		"sitesCount":      siteCount,
		"services":        svcs,
		"phpPools":        pools,
		"watchers":        watchers,
	}
}

func (a *App) runCLISiteTask(args []string) (any, error) {
	if len(args) < 2 {
		return nil, fmt.Errorf("usage: dev0.exe --cli run <site> <task>")
	}
	siteKey := strings.ToLower(strings.TrimSpace(args[0]))
	taskKey := strings.ToLower(strings.TrimSpace(args[1]))
	stm := a.sitesMod()
	if stm == nil {
		return nil, moduleDisabledError("sites")
	}
	var target *vhosts.Site
	for _, s := range stm.ListSites() {
		if strings.EqualFold(s.Domain, siteKey) || strings.EqualFold(s.Name, siteKey) || strings.EqualFold(strings.TrimSuffix(s.Domain, "."+a.getConfig().TLD), siteKey) {
			cp := s
			target = &cp
			break
		}
	}
	if target == nil {
		return nil, fmt.Errorf("site %q not found", args[0])
	}
	var trustBackend workspace.TrustBackend
	if a.db != nil && a.db.SQL() != nil {
		trustBackend = &sqliteTrustBackend{db: a.db.SQL()}
	}
	trustStatus, trustErr := workspace.NewTrustStore(trustBackend).Verify(target.Path)
	if trustErr != nil || !trustStatus.Trusted {
		reason := trustStatus.Reason
		if reason == "" && trustErr != nil {
			reason = trustErr.Error()
		}
		if reason == "" {
			reason = "workspace is not trusted"
		}
		return nil, fmt.Errorf("refusing to run task in untrusted site %s: %s", target.Domain, reason)
	}
	tasks := vhosts.DiscoverProjectTasks(target.Path)
	var chosen *vhosts.ProjectTask
	for _, tk := range tasks {
		if strings.EqualFold(tk.Name, taskKey) || strings.EqualFold(tk.ID, taskKey) {
			cp := tk
			chosen = &cp
			break
		}
	}
	if chosen == nil {
		return nil, fmt.Errorf("task %q not discovered in %s", args[1], target.Domain)
	}
	argv, err := chosen.Argv()
	if err != nil {
		return nil, fmt.Errorf("refusing unsafe task %q: %w", chosen.ID, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = target.Path
	winproc.ConfigureHiddenProcessGroup(cmd)
	buf := winproc.NewCappedBuffer(64 << 10)
	cmd.Stdout = buf
	cmd.Stderr = buf
	err = cmd.Run()
	exitCode := 0
	if err != nil {
		if cmd.ProcessState != nil {
			exitCode = cmd.ProcessState.ExitCode()
		} else {
			exitCode = 1
		}
	}
	return map[string]any{
		"site":     target.Domain,
		"task":     chosen.ID,
		"command":  chosen.Command,
		"exitCode": exitCode,
		"output":   store.Redact(buf.String()),
	}, err
}

// CLIConfigValidationReport describes the outcome of `--cli config validate`.
type CLIConfigValidationReport struct {
	Valid         bool                       `json:"valid"`
	Path          string                     `json:"path"`
	SchemaVersion int                        `json:"schemaVersion"`
	NeedsMigrate  bool                       `json:"needsMigrate,omitempty"`
	Deprecations  []config.DeprecationNotice `json:"deprecations,omitempty"`
	Error         string                     `json:"error,omitempty"`
}

func (a *App) runCLIConfig(args []string) (any, error) {
	if len(args) == 0 {
		return nil, fmt.Errorf("usage: dev0.exe --cli config <path|validate>")
	}
	switch strings.ToLower(strings.TrimSpace(args[0])) {
	case "path":
		return a.paths, nil
	case "validate":
		return a.validateCLIConfig()
	default:
		return nil, fmt.Errorf("unknown config subcommand %q (use path or validate)", args[0])
	}
}

func (a *App) validateCLIConfig() (CLIConfigValidationReport, error) {
	vr, err := config.ValidateFile(a.paths)
	return CLIConfigValidationReport{
		Valid:         vr.Valid,
		Path:          vr.Path,
		SchemaVersion: vr.SchemaVersion,
		NeedsMigrate:  vr.NeedsMigrate,
		Deprecations:  vr.Deprecations,
		Error:         vr.Error,
	}, err
}

func (a *App) runCLIDaemon(args []string) (any, error) {
	var (
		endpoint string
		pos      []string
	)
	for i := 0; i < len(args); i++ {
		arg := strings.TrimSpace(args[i])
		if arg == "--socket" && i+1 < len(args) {
			i++
			endpoint = strings.TrimSpace(args[i])
			continue
		}
		if strings.HasPrefix(arg, "--socket=") {
			endpoint = strings.TrimSpace(strings.TrimPrefix(arg, "--socket="))
			continue
		}
		if arg != "" {
			pos = append(pos, arg)
		}
	}
	sub := "status"
	if len(pos) > 0 {
		sub = strings.ToLower(pos[0])
	}
	if a.IsInProcessMode() {
		err := fmt.Errorf("daemon %s requires dev0d daemon mode (cannot run with --in-process)", sub)
		if sub == "status" {
			return DaemonOwnershipSnapshot{Reachable: false, Error: err.Error()}, nil
		}
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), daemonListTimeout)
	defer cancel()
	switch sub {
	case "status":
		return GetDaemonOwnershipSnapshot(ctx, endpoint), nil
	case "proxy":
		return QueryDaemonProxyStatus(ctx, endpoint)
	case "tunnels":
		return ListDaemonTunnels(ctx, endpoint)
	case "jobs":
		return ListDaemonJobs(ctx, endpoint)
	case "mcp":
		var out any
		client := daemon.NewClient(endpoint, daemon.DefaultDialTimeout)
		if err := client.Call(ctx, "mcp.hub.v4.status", nil, &out); err != nil {
			if !strings.Contains(strings.ToLower(err.Error()), "unknown method") {
				return nil, err
			}
			if err := client.Call(ctx, "mcp.status", nil, &out); err != nil {
				return nil, err
			}
		}
		return out, nil
	case "pools":
		var out any
		if err := daemon.NewClient(endpoint, daemon.DefaultDialTimeout).Call(ctx, "db.pool.list", nil, &out); err != nil {
			return nil, err
		}
		return out, nil
	case "windows":
		var out any
		if err := daemon.NewClient(endpoint, daemon.DefaultDialTimeout).Call(ctx, "window.list", nil, &out); err != nil {
			return nil, err
		}
		return out, nil
	case "pty":
		return daemon.NewClient(endpoint, daemon.DefaultDialTimeout).ListPTYs(ctx)
	case "reload":
		var out any
		if err := daemon.NewClient(endpoint, daemon.DefaultDialTimeout).Call(ctx, "daemon.config.reload", nil, &out); err != nil {
			return nil, err
		}
		return out, nil
	case "stop":
		if err := daemon.NewClient(endpoint, daemon.DefaultDialTimeout).Shutdown(ctx); err != nil {
			return nil, err
		}
		return map[string]any{"shuttingDown": true, "endpoint": endpoint}, nil
	default:
		return nil, fmt.Errorf("unknown daemon subcommand %q (use status, proxy, tunnels, jobs, mcp, pools, windows, pty, reload, or stop)", sub)
	}
}

func (a *App) runCLIPlugin(args []string) (any, error) {
	if a.host == nil {
		return nil, moduleDisabledError("plugins")
	}
	modAny, ok := a.host.Get("plugins")
	if !ok {
		return nil, moduleDisabledError("plugins")
	}
	pm, ok := modAny.(*PluginsModule)
	if !ok || pm == nil {
		return nil, moduleDisabledError("plugins")
	}
	sub := "list"
	if len(args) > 0 && strings.TrimSpace(args[0]) != "" {
		sub = strings.ToLower(strings.TrimSpace(args[0]))
	}
	if sub == "negotiate" {
		if len(args) < 2 || strings.TrimSpace(args[1]) == "" {
			return nil, fmt.Errorf("usage: dev0 --cli plugin negotiate <id>")
		}
		return pm.api.NegotiatePlugin(args[1])
	}
	return pm.runPluginsCLI(args)
}

// CreateDiagnosticBundle writes a secret-redacted .zip containing doctor, redacted config, services, and recent logs.
func (a *App) CreateDiagnosticBundle(outPath string) (string, error) {
	paths := a.paths
	target := strings.TrimSpace(outPath)
	if target == "" {
		diagDir := filepath.Join(paths.BaseDir, "diagnostics")
		if err := os.MkdirAll(diagDir, 0o755); err != nil {
			return "", err
		}
		target = filepath.Join(diagDir, fmt.Sprintf("dev0-diag-%s.zip", time.Now().Format("20060102-150405")))
	} else {
		clean, err := canonicalPath(target)
		if err != nil {
			return "", err
		}
		target = clean
	}

	tmpFile, err := os.CreateTemp(filepath.Dir(target), "dev0-diag-*.tmp")
	if err != nil {
		return "", err
	}
	tmpName := tmpFile.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	zw := zip.NewWriter(tmpFile)
	writeJSON := func(name string, v any) error {
		w, err := zw.Create(name)
		if err != nil {
			return err
		}
		raw, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			return err
		}
		redacted := store.Redact(string(raw))
		_, err = w.Write([]byte(redacted))
		return err
	}

	if err := writeJSON("config-redacted.json", a.getConfig()); err != nil {
		_ = zw.Close()
		_ = tmpFile.Close()
		return "", err
	}
	if err := writeJSON("status.json", a.buildCLIStatus()); err != nil {
		_ = zw.Close()
		_ = tmpFile.Close()
		return "", err
	}
	if a.runtimeAPI != nil {
		_ = writeJSON("doctor.json", a.runtimeAPI.RunDoctor())
	}
	if a.logBuf != nil {
		_ = writeJSON("logs-recent.json", a.logBuf.Query("all", "all", "", 300))
	}
	if err := zw.Close(); err != nil {
		_ = tmpFile.Close()
		return "", err
	}
	if err := tmpFile.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(tmpName, target); err != nil {
		return "", err
	}
	cleanup = false
	return target, nil
}
