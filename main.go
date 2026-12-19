package main

import (
	"embed"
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

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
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

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	// Single-purpose elevated helper commands (main GUI never runs as admin).
	if len(os.Args) > 2 && os.Args[1] == "--sync-hosts" {
		paths, err := config.ResolvePaths("")
		if err != nil {
			fmt.Fprintf(os.Stderr, "resolve paths: %v\n", err)
			os.Exit(1)
		}
		payloadPath, ok := isWithinDir(paths.BaseDir, os.Args[2])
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
	if len(os.Args) > 2 && os.Args[1] == "--trust-ca" {
		paths, err := config.ResolvePaths("")
		if err != nil {
			fmt.Fprintf(os.Stderr, "resolve paths: %v\n", err)
			os.Exit(1)
		}
		expectedCA := filepath.Join(paths.CertsDir, "dev0-root-ca.crt")
		caReal, ok := isWithinDir(paths.CertsDir, os.Args[2])
		expectedReal, expOK := isWithinDir(paths.CertsDir, expectedCA)
		if !ok || !expOK || !strings.EqualFold(caReal, expectedReal) {
			fmt.Fprintf(os.Stderr, "trust ca: refusing untrusted certificate path\n")
			os.Exit(1)
		}
		if err := vhosts.TrustLocalCA(caReal); err != nil {
			fmt.Fprintf(os.Stderr, "trust ca: %v\n", err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "--cli" {
		application, err := app.New()
		if err != nil {
			fmt.Fprintf(os.Stderr, "init error: %v\n", err)
			os.Exit(1)
		}
		exitCode := 0
		sub := ""
		if len(os.Args) > 2 {
			sub = os.Args[2]
		}
		switch sub {
		case "sites":
			data, _ := json.MarshalIndent(application.ListSites(), "", "  ")
			fmt.Println(string(data))
		case "doctor":
			data, _ := json.MarshalIndent(application.RunDoctor(), "", "  ")
			fmt.Println(string(data))
		case "vhosts":
			res, err := application.SyncVhostsNow(true)
			if err != nil {
				fmt.Fprintf(os.Stderr, "vhosts error: %v\n", err)
				exitCode = 1
			} else {
				data, _ := json.MarshalIndent(res, "", "  ")
				fmt.Println(string(data))
			}
		default:
			fmt.Println("Usage: dev0.exe --cli [sites|doctor|vhosts]")
		}
		application.Shutdown(nil)
		if exitCode != 0 {
			os.Exit(exitCode)
		}
		return
	}

	application, err := app.New()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to initialize dev0: %v\n", err)
		os.Exit(1)
	}

	err = wails.Run(&options.App{
		Title:            "dev0",
		Width:            1120,
		Height:           660,
		MinWidth:         860,
		MinHeight:        520,
		WindowStartState: options.Normal,
		Frameless:        true,
		AssetServer: &assetserver.Options{
			Assets:     assets,
			Middleware: securityHeadersMiddleware,
		},
		BackgroundColour: &options.RGBA{R: 20, G: 19, B: 17, A: 1},
		OnStartup:        application.Startup,
		OnBeforeClose:    application.BeforeClose,
		OnShutdown:       application.Shutdown,
		Bind: []interface{}{
			application,
		},
		Windows: &windows.Options{
			Theme:                windows.SystemDefault,
			WebviewIsTransparent: false,
			WindowIsTranslucent:  false,
			DisablePinchZoom:     true,
		},
	})
	if err != nil {
		application.Shutdown(nil)
		fmt.Fprintf(os.Stderr, "Wails error: %v\n", err)
		os.Exit(1)
	}
}
