package main

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/dev0hq/dev0/internal/app"
	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/vhosts"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"
	"golang.org/x/term"
)

const (
	appCSP = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self' data:; connect-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'"

	maxHostsSyncPayloadBytes = 1 << 20 // 1 MiB
)

func securityHeadersMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", appCSP)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

func isWithinDir(baseDir, candidate string) (string, bool) {
	baseAbs, err := filepath.Abs(baseDir)
	if err != nil {
		return "", false
	}
	if resolved, err := filepath.EvalSymlinks(baseAbs); err == nil {
		baseAbs = resolved
	}
	candAbs, err := filepath.Abs(candidate)
	if err != nil {
		return "", false
	}
	if info, err := os.Lstat(candAbs); err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return "", false
	}
	candReal, err := filepath.EvalSymlinks(candAbs)
	if err != nil {
		return "", false
	}
	rel, err := filepath.Rel(strings.ToLower(filepath.Clean(baseAbs)), strings.ToLower(filepath.Clean(candReal)))
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", false
	}
	return candReal, true
}

//go:embed build/windows/icon.ico
var appIcon []byte

func extractInProcessFlag(args []string) (inProcess bool, rest []string) {
	rest = make([]string, 0, len(args))
	for _, arg := range args {
		if arg == "--in-process" {
			inProcess = true
			continue
		}
		rest = append(rest, arg)
	}
	return inProcess, rest
}

func main() {
	inProcess, cliArgs := extractInProcessFlag(os.Args[1:])
	// Single-purpose elevated helper commands (main GUI never runs as admin).
	if len(cliArgs) > 1 && cliArgs[0] == "--sync-hosts" {
		paths, err := config.ResolvePaths("")
		if err != nil {
			fmt.Fprintf(os.Stderr, "resolve paths: %v\n", err)
			os.Exit(1)
		}
		payloadPath, ok := isWithinDir(paths.BaseDir, cliArgs[1])
		if !ok {
			fmt.Fprintf(os.Stderr, "sync hosts: payload path must be a regular file inside %s\n", paths.BaseDir)
			os.Exit(1)
		}
		baseName := strings.ToLower(filepath.Base(payloadPath))
		if strings.HasPrefix(baseName, "hosts-sync-") && strings.HasSuffix(baseName, ".json") {
			defer func() { _ = os.Remove(payloadPath) }()
		}
		f, err := os.Open(payloadPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "read sync payload: %v\n", err)
			os.Exit(1)
		}
		raw, err := io.ReadAll(io.LimitReader(f, maxHostsSyncPayloadBytes+1))
		_ = f.Close()
		if err != nil {
			fmt.Fprintf(os.Stderr, "read sync payload: %v\n", err)
			os.Exit(1)
		}
		if len(raw) > maxHostsSyncPayloadBytes {
			fmt.Fprintf(os.Stderr, "sync payload exceeds %d byte limit\n", maxHostsSyncPayloadBytes)
			os.Exit(1)
		}
		var payload struct {
			Domains     []string `json:"domains"`
			BindAddress string   `json:"bindAddress"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil {
			fmt.Fprintf(os.Stderr, "parse sync payload: %v\n", err)
			os.Exit(1)
		}
		bindAddr, err := config.ValidateLoopbackBindAddress(payload.BindAddress)
		if err != nil {
			fmt.Fprintf(os.Stderr, "sync hosts: invalid bindAddress: %v\n", err)
			os.Exit(1)
		}
		if err := vhosts.SyncHostsFile(vhosts.DefaultWindowsHostsPath(), payload.Domains, bindAddr); err != nil {
			fmt.Fprintf(os.Stderr, "sync hosts: %v\n", err)
			os.Exit(1)
		}
		return
	}
	if len(cliArgs) > 0 && cliArgs[0] == "--cli" {
		sub, subArgs, jsonFlag := app.ParseCLIArgs(cliArgs[1:])
		writeCLI := func(stdout []byte, stderr string) {
			if len(stdout) > 0 {
				_, _ = os.Stdout.Write(stdout)
			}
			if stderr != "" {
				fmt.Fprint(os.Stderr, stderr)
			}
		}
		isTTY := term.IsTerminal(int(os.Stdout.Fd()))
		suppressEnvelope := app.ShouldSuppressCLIEnvelope(sub, subArgs, jsonFlag, isTTY)
		appCLI, err := app.NewWithOptions(app.AppOptions{InProcess: inProcess})
		if err != nil {
			stdout, stderr, code := app.FormatCLIResponse(sub, nil, fmt.Errorf("init error: %w", err))
			writeCLI(stdout, stderr)
			os.Exit(code)
		}
		exitCode := 0
		if res, ok, err := appCLI.RunCLI(sub, subArgs); ok {
			if suppressEnvelope {
				if err != nil {
					fmt.Fprintf(os.Stderr, "%v\n", err)
					exitCode = 1
				}
			} else {
				var stdout []byte
				var stderr string
				stdout, stderr, exitCode = app.FormatCLIResponse(sub, res, err)
				writeCLI(stdout, stderr)
			}
		} else {
			names := make([]string, 0)
			for _, cmd := range appCLI.CLICommands() {
				names = append(names, cmd.Name)
			}
			usage := fmt.Sprintf("Usage: dev0.exe --cli [--json] [%s]", strings.Join(names, "|"))
			msg := usage
			if sub != "" {
				msg = fmt.Sprintf("unknown command %q; %s", sub, usage)
			}
			var stdout []byte
			var stderr string
			stdout, stderr, exitCode = app.FormatCLIResponse(sub, map[string]any{"commands": names}, fmt.Errorf("%s", msg))
			writeCLI(stdout, stderr)
		}
		appCLI.Shutdown()
		if exitCode != 0 {
			os.Exit(exitCode)
		}
		return
	}
	if len(cliArgs) > 0 && cliArgs[0] == "--mcp" {
		allowFlag := false
		for _, arg := range cliArgs[1:] {
			if arg == "--allow" {
				allowFlag = true
			}
		}
		appMCP, err := app.NewWithOptions(app.AppOptions{InProcess: inProcess})
		if err != nil {
			fmt.Fprintf(os.Stderr, "init error: %v\n", err)
			os.Exit(1)
		}
		defer appMCP.Shutdown()
		if !appMCP.IsMCPEnabled() && !allowFlag {
			fmt.Fprintln(os.Stderr, "MCP bridge is disabled by default (opt-in). Enable \"mcp\": { \"enabled\": true } in Settings or pass --allow: dev0.exe --mcp --allow")
			os.Exit(2)
		}
		if err := appMCP.ServeMCP(os.Stdin, os.Stdout); err != nil {
			fmt.Fprintf(os.Stderr, "mcp error: %v\n", err)
			os.Exit(1)
		}
		return
	}

	if exe, exeErr := os.Executable(); exeErr == nil {
		_, _ = app.CleanupOrphanedBackupExecutables(filepath.Dir(exe))
	}
	var appSvc *app.App
	instanceKey, err := app.LoadOrCreateInstanceKey()
	if err != nil {
		app.ReportFatalStartupError("Failed to initialize single-instance key", err)
		os.Exit(1)
	}
	assetFS, err := loadEmbeddedAssets(assetsArchive)
	if err != nil {
		app.ReportFatalStartupError("Failed to load embedded UI assets", err)
		os.Exit(1)
	}
	wailsApp := application.New(application.Options{
		Name:        "dev0",
		Description: "Local stack, SSH & database workbench",
		Icon:        appIcon,
		Logger:      app.NewWailsLogger(func() *app.App { return appSvc }),
		Assets: application.AssetOptions{
			Handler:    application.AssetFileServerFS(assetFS),
			Middleware: securityHeadersMiddleware,
		},
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID:      "com.dev0hq.dev0",
			ExitCode:      0,
			EncryptionKey: instanceKey,
			OnSecondInstanceLaunch: func(data application.SecondInstanceData) {
				if appSvc != nil {
					appSvc.HandleSecondInstance(data)
				}
			},
		},
		PanicHandler: app.WriteCrashReport,
		WarningHandler: func(msg string) {
			if appSvc != nil {
				appSvc.LogSystem("warn", msg)
			}
		},
		ErrorHandler: func(err error) {
			if appSvc != nil && err != nil {
				appSvc.LogSystem("err", err.Error())
			}
		},
		ShouldQuit: func() bool {
			if !app.HasCriticalOps() {
				return true
			}
			if appSvc != nil {
				appSvc.LogSystem("warn", "closing requested while a database import or dump is in progress")
				return appSvc.ConfirmQuitWithCriticalOps()
			}
			return false
		},
		OnShutdown: func() {
			if appSvc != nil {
				appSvc.Shutdown()
			}
		},
		PostShutdown: func() {
			// Framework teardown finished cleanly.
		},
		Server: application.ServerOptions{
			Host: "127.0.0.1",
			Port: 18080,
		},
		Windows: application.WindowsOptions{
			DisableQuitOnLastWindowClosed: true,
		},
	})

	appSvc, err = app.NewWithOptions(app.AppOptions{InProcess: inProcess})
	if err != nil {
		app.ReportFatalStartupError("Failed to initialize dev0", err)
		os.Exit(1)
	}
	appSvc.SetIconBytes(appIcon)
	for _, svc := range appSvc.Services() {
		wailsApp.RegisterService(svc)
	}
	notifSvc := notifications.New()
	wailsApp.RegisterService(application.NewService(notifSvc))
	appSvc.AttachNotifier(notifSvc)
	appSvc.RegisterStreams(wailsApp)

	bgType := application.BackgroundTypeSolid
	winOpts := application.WindowsWindow{
		Theme:                  application.SystemDefault,
		NonClientRegionSupport: true,
	}
	if appSvc.GetConfig().TranslucentBackdrop {
		bgType = application.BackgroundTypeTranslucent
		winOpts.BackdropType = application.Mica
	}
	cfg := appSvc.GetConfig()
	bgColour := application.NewRGB(20, 19, 17)
	if cfg.Theme == config.ThemeLight {
		bgColour = application.NewRGB(243, 240, 234)
	}
	mainWin := wailsApp.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:             "main",
		Title:            "dev0",
		Width:            1120,
		Height:           660,
		MinWidth:         860,
		MinHeight:        520,
		StartState:       application.WindowStateNormal,
		Frameless:        true,
		EnableFileDrop:   true,
		Hidden:           appSvc.StartMinimized(),
		BackgroundType:   bgType,
		BackgroundColour: bgColour,
		Windows:          winOpts,
	})

	appSvc.AttachWails(wailsApp, mainWin)
	appSvc.PrepareTray()

	mainWin.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if appSvc.BeforeClose() {
			e.Cancel()
		}
	})

	wailsApp.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(_ *application.ApplicationEvent) {
		appSvc.Startup()
	})

	if err := wailsApp.Run(); err != nil {
		appSvc.Shutdown()
		app.ReportFatalStartupError("Wails error", err)
		os.Exit(1)
	}
}
