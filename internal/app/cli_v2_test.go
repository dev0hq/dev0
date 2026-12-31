package app

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
)

func TestCLIParseArgs(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		wantSub  string
		wantArgs []string
		wantJSON bool
	}{
		{
			name:     "empty",
			args:     nil,
			wantSub:  "",
			wantArgs: nil,
			wantJSON: false,
		},
		{
			name:     "only json flag",
			args:     []string{"--json"},
			wantSub:  "",
			wantArgs: nil,
			wantJSON: true,
		},
		{
			name:     "subcommand only",
			args:     []string{"status"},
			wantSub:  "status",
			wantArgs: []string{},
			wantJSON: false,
		},
		{
			name:     "json flag before subcommand",
			args:     []string{"--json", "attach", "sess-1"},
			wantSub:  "attach",
			wantArgs: []string{"sess-1"},
			wantJSON: true,
		},
		{
			name:     "json flag between args",
			args:     []string{"top", "--json", "--watch"},
			wantSub:  "top",
			wantArgs: []string{"--watch"},
			wantJSON: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sub, subArgs, jsonFlag := ParseCLIArgs(tc.args)
			if sub != tc.wantSub {
				t.Fatalf("sub = %q, want %q", sub, tc.wantSub)
			}
			if !reflect.DeepEqual(subArgs, tc.wantArgs) {
				t.Fatalf("subArgs = %#v, want %#v", subArgs, tc.wantArgs)
			}
			if jsonFlag != tc.wantJSON {
				t.Fatalf("jsonFlag = %v, want %v", jsonFlag, tc.wantJSON)
			}
		})
	}
}

func TestCLIShouldSuppressEnvelopeOnInteractiveTTY(t *testing.T) {
	if !ShouldSuppressCLIEnvelope("attach", []string{"s1"}, false, true) {
		t.Fatal("expected attach <id> on TTY without --json to suppress envelope")
	}
	if ShouldSuppressCLIEnvelope("attach", []string{"s1"}, true, true) {
		t.Fatal("expected attach <id> with --json to emit envelope")
	}
	if ShouldSuppressCLIEnvelope("attach", []string{"s1"}, false, false) {
		t.Fatal("expected attach <id> non-TTY to emit envelope")
	}
	if ShouldSuppressCLIEnvelope("attach", []string{"--list"}, false, true) {
		t.Fatal("expected attach --list to emit envelope")
	}
	if !ShouldSuppressCLIEnvelope("top", []string{"--watch"}, false, true) {
		t.Fatal("expected top --watch on TTY without --json to suppress envelope")
	}
	if ShouldSuppressCLIEnvelope("top", []string{"--watch"}, true, true) {
		t.Fatal("expected top --watch with --json to emit envelope")
	}
	if ShouldSuppressCLIEnvelope("status", nil, false, true) {
		t.Fatal("expected status to emit envelope")
	}
}

func TestCLIFormatResponse(t *testing.T) {
	t.Run("v6 success", func(t *testing.T) {
		stdout, stderr, code := FormatCLIResponse("status", map[string]any{"running": 2}, nil)
		if code != 0 || stderr != "" {
			t.Fatalf("code=%d stderr=%q, want 0 and empty", code, stderr)
		}
		var env CLIEnvelope
		if err := json.Unmarshal(stdout, &env); err != nil {
			t.Fatalf("invalid json: %v (%s)", err, stdout)
		}
		if !env.OK || env.Version != CLIVersion || env.Command != "status" || env.Error != "" {
			t.Fatalf("unexpected envelope: %+v", env)
		}
		data, ok := env.Data.(map[string]any)
		if !ok || data["running"] != float64(2) {
			t.Fatalf("unexpected data: %#v", env.Data)
		}
	})

	t.Run("v6 preserves empty slice data", func(t *testing.T) {
		stdout, _, code := FormatCLIResponse("list", []string{}, nil)
		if code != 0 {
			t.Fatalf("code=%d, want 0", code)
		}
		if !strings.Contains(string(stdout), `"data": []`) {
			t.Fatalf("expected empty slice in stdout, got: %s", stdout)
		}
	})

	t.Run("v6 error includes report data", func(t *testing.T) {
		report := CLIConfigValidationReport{Valid: false, Path: `C:\dev0\config.json`, SchemaVersion: 99, Error: "unsupported"}
		stdout, stderr, code := FormatCLIResponse("config", report, errors.New("unsupported"))
		if code != 1 || stderr != "" {
			t.Fatalf("code=%d stderr=%q, want 1 and empty", code, stderr)
		}
		var env CLIEnvelope
		if err := json.Unmarshal(stdout, &env); err != nil {
			t.Fatalf("invalid json: %v", err)
		}
		if env.OK || env.Version != CLIVersion || env.Command != "config" || env.Error != "unsupported" {
			t.Fatalf("unexpected envelope: %+v", env)
		}
		data, ok := env.Data.(map[string]any)
		if !ok || data["valid"] != false || data["schemaVersion"] != float64(99) {
			t.Fatalf("unexpected data: %#v", env.Data)
		}
	})

	t.Run("v6 marshal error returns envelope", func(t *testing.T) {
		stdout, stderr, code := FormatCLIResponse("bad", make(chan int), nil)
		if code != 1 || stderr != "" {
			t.Fatalf("code=%d stderr=%q, want 1 and empty", code, stderr)
		}
		var env CLIEnvelope
		if err := json.Unmarshal(stdout, &env); err != nil {
			t.Fatalf("invalid fallback json: %v", err)
		}
		if env.OK || env.Version != CLIVersion || !strings.Contains(env.Error, "marshal cli response") {
			t.Fatalf("unexpected fallback envelope: %+v", env)
		}
	})
}

func newCLITestApp(t *testing.T) *App {
	t.Helper()
	paths, err := config.ResolvePaths(t.TempDir())
	if err != nil {
		t.Fatalf("ResolvePaths: %v", err)
	}
	return &App{
		paths: paths,
		cfg:   config.Defaults(paths),
	}
}

func TestCLIConfigRegisteredAndPath(t *testing.T) {
	a := newCLITestApp(t)
	found := false
	for _, cmd := range a.coreCLICommands() {
		if cmd.Name == "config" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected 'config' in coreCLICommands()")
	}

	res, ok, err := a.runCoreCLI("config", []string{"path"})
	if !ok || err != nil {
		t.Fatalf("runCoreCLI(config path): ok=%v err=%v", ok, err)
	}
	got, isPaths := res.(config.Paths)
	if !isPaths {
		t.Fatalf("expected config.Paths, got %T", res)
	}
	if got.ConfigFile != a.paths.ConfigFile || got.BaseDir != a.paths.BaseDir {
		t.Fatalf("unexpected paths: %+v (want %+v)", got, a.paths)
	}
}

func TestCLIConfigValidate(t *testing.T) {
	t.Run("missing file fails without creating file", func(t *testing.T) {
		a := newCLITestApp(t)
		res, ok, err := a.runCoreCLI("config", []string{"validate"})
		if !ok || err == nil {
			t.Fatalf("expected error for missing file, got ok=%v err=%v", ok, err)
		}
		report := res.(CLIConfigValidationReport)
		if report.Valid || report.Path != a.paths.ConfigFile || report.Error == "" {
			t.Fatalf("unexpected report: %+v", report)
		}
		if _, statErr := os.Stat(a.paths.ConfigFile); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("expected missing config file not to be created, statErr=%v", statErr)
		}
	})

	for _, tc := range []struct {
		ver int
		raw string
	}{
		{0, `{"theme":"dark","density":"compact","bindAddress":"127.0.0.1"}`},
		{1, `{"schemaVersion":1,"theme":"dark"}`},
		{2, `{"schemaVersion":2,"ui":{"theme":"dark"}}`},
		{3, `{"schemaVersion":3,"ui":{"theme":"dark"}}`},
		{4, `{"schemaVersion":4,"ui":{"theme":"dark"}}`},
		{5, `{"schemaVersion":5,"ui":{"theme":"dark"}}`},
		{6, `{"schemaVersion":6,"ui":{"theme":"dark"}}`},
		{7, `{"schemaVersion":7,"ui":{"theme":"dark"}}`},
	} {
		t.Run("legacy rejected without mutation", func(t *testing.T) {
			a := newCLITestApp(t)
			if err := os.MkdirAll(filepath.Dir(a.paths.ConfigFile), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(a.paths.ConfigFile, []byte(tc.raw), 0o600); err != nil {
				t.Fatal(err)
			}
			res, ok, err := a.runCoreCLI("config", []string{"validate"})
			if !ok || err == nil {
				t.Fatalf("v%d expected error, got ok=%v err=%v", tc.ver, ok, err)
			}
			report := res.(CLIConfigValidationReport)
			if report.Valid || report.SchemaVersion != tc.ver || !strings.Contains(report.Error, "upgrade via v11.x") {
				t.Fatalf("v%d unexpected report: %+v", tc.ver, report)
			}
		})
	}

	for _, tc := range []struct {
		name        string
		raw         string
		wantVer     int
		wantMigrate bool
	}{
		{"valid v8 needs migrate", `{"schemaVersion":8,"ui":{"theme":"dark"}}`, 8, true},
		{"valid v9 needs migrate", `{"schemaVersion":9,"ui":{"theme":"dark"}}`, 9, true},
		{"valid v10 needs migrate", `{"schemaVersion":10,"ui":{"theme":"dark"}}`, 10, true},
		{"valid v11 current", `{"schemaVersion":11,"ui":{"theme":"dark"}}`, 11, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newCLITestApp(t)
			if err := os.WriteFile(a.paths.ConfigFile, []byte(tc.raw), 0o600); err != nil {
				t.Fatal(err)
			}
			res, ok, err := a.runCoreCLI("config", []string{"validate"})
			if !ok || err != nil {
				t.Fatalf("unexpected error: ok=%v err=%v", ok, err)
			}
			report := res.(CLIConfigValidationReport)
			if !report.Valid || report.SchemaVersion != tc.wantVer || report.NeedsMigrate != tc.wantMigrate || report.Error != "" {
				t.Fatalf("unexpected report: %+v", report)
			}
		})
	}
}
