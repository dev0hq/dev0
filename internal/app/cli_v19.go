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
	"github.com/dev0hq/dev0/internal/fsutil"
	"github.com/dev0hq/dev0/internal/services"
	"github.com/dev0hq/dev0/internal/store"
	"github.com/dev0hq/dev0/internal/vhosts"
	"github.com/dev0hq/dev0/internal/winproc"
)

func (a *App) coreCLICommands() []CLICommand {
	return []CLICommand{
		{Name: "up", Summary: "Start all auto-start local services"},
		{Name: "down", Summary: "Stop all running services and watchers"},
		{Name: "status", Summary: "Show compact JSON status of services, PHP pools, watchers, and sites"},
		{Name: "run", Summary: "Run a discovered site task: run <site> <task>"},
		{Name: "config", Summary: "Inspect or validate configuration: config <path|validate>"},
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
	case "run":
		res, err := a.runCLISiteTask(args)
		return res, true, err
	case "config":
		res, err := a.runCLIConfig(args)
		return res, true, err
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
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "cmd.exe", "/C", chosen.Command)
	cmd.Dir = target.Path
	winproc.ConfigureHiddenProcessGroup(cmd)
	buf := winproc.NewCappedBuffer(64 << 10)
	cmd.Stdout = buf
	cmd.Stderr = buf
	err := cmd.Run()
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

const maxCLIConfigBytes = 4 << 20 // 4 MiB

// CLIConfigValidationReport describes the outcome of `--cli config validate`.
type CLIConfigValidationReport struct {
	Valid         bool   `json:"valid"`
	Path          string `json:"path"`
	SchemaVersion int    `json:"schemaVersion"`
	Error         string `json:"error,omitempty"`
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
	cfgPath := a.paths.ConfigFile
	report := CLIConfigValidationReport{
		Valid: false,
		Path:  cfgPath,
	}
	raw, err := fsutil.ReadFileCapped(cfgPath, maxCLIConfigBytes)
	if err != nil {
		report.Error = fmt.Sprintf("read config: %v", err)
		return report, fmt.Errorf("read config %s: %w", cfgPath, err)
	}
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(raw, &probe); err != nil {
		report.Error = fmt.Sprintf("parse config json: %v", err)
		return report, fmt.Errorf("parse config %s: %w", cfgPath, err)
	}
	if probe == nil {
		err := fmt.Errorf("config %s must be a JSON object", cfgPath)
		report.Error = err.Error()
		return report, err
	}
	schemaVersion := 1
	if svRaw, ok := probe["schemaVersion"]; ok {
		if err := json.Unmarshal(svRaw, &schemaVersion); err != nil {
			report.Error = fmt.Sprintf("invalid schemaVersion: %v", err)
			return report, fmt.Errorf("invalid schemaVersion in %s: %w", cfgPath, err)
		}
		if schemaVersion < 1 || schemaVersion > 2 {
			report.SchemaVersion = schemaVersion
			err := fmt.Errorf("unsupported schemaVersion %d (supported: 1 or 2)", schemaVersion)
			report.Error = err.Error()
			return report, err
		}
	}
	report.SchemaVersion = schemaVersion
	if schemaVersion == 1 {
		var rawCfg config.Config
		if err := json.Unmarshal(raw, &rawCfg); err != nil {
			report.Error = fmt.Sprintf("parse config: %v", err)
			return report, fmt.Errorf("parse config %s: %w", cfgPath, err)
		}
		if err := config.Validate(rawCfg); err != nil {
			report.Error = err.Error()
			return report, err
		}
	}
	loaded, err := config.Load(a.paths)
	if err != nil {
		report.Error = err.Error()
		return report, err
	}
	if err := config.Validate(loaded); err != nil {
		report.Error = err.Error()
		return report, err
	}
	report.Valid = true
	return report, nil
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
