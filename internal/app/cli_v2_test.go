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
		name       string
		args       []string
		wantSub    string
		wantArgs   []string
		wantLegacy bool
	}{
		{
			name:       "empty",
			args:       nil,
			wantSub:    "",
			wantArgs:   nil,
			wantLegacy: false,
		},
		{
			name:       "only legacy flag",
			args:       []string{"--legacy-json"},
			wantSub:    "",
			wantArgs:   nil,
			wantLegacy: true,
		},
		{
			name:       "subcommand only",
			args:       []string{"status"},
			wantSub:    "status",
			wantArgs:   []string{},
			wantLegacy: false,
		},
		{
			name:       "legacy flag before subcommand",
			args:       []string{"--legacy-json", "config", "validate"},
			wantSub:    "config",
			wantArgs:   []string{"validate"},
			wantLegacy: true,
		},
		{
			name:       "legacy flag between args",
			args:       []string{"config", "--legacy-json", "validate"},
			wantSub:    "config",
			wantArgs:   []string{"validate"},
			wantLegacy: true,
		},
		{
			name:       "legacy flag at end and repeated",
			args:       []string{"run", "--legacy-json", "mysite", "build", "--legacy-json"},
			wantSub:    "run",
			wantArgs:   []string{"mysite", "build"},
			wantLegacy: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sub, subArgs, legacy := ParseCLIArgs(tc.args)
			if sub != tc.wantSub {
				t.Fatalf("sub = %q, want %q", sub, tc.wantSub)
			}
			if !reflect.DeepEqual(subArgs, tc.wantArgs) {
				t.Fatalf("subArgs = %#v, want %#v", subArgs, tc.wantArgs)
			}
			if legacy != tc.wantLegacy {
				t.Fatalf("legacyJSON = %v, want %v", legacy, tc.wantLegacy)
			}
		})
	}
}

func TestCLIFormatResponse(t *testing.T) {
	t.Run("v2 success", func(t *testing.T) {
		stdout, stderr, code := FormatCLIResponse("status", map[string]any{"running": 2}, nil, false)
		if code != 0 || stderr != "" {
			t.Fatalf("code=%d stderr=%q, want 0 and empty", code, stderr)
		}
		var env CLIEnvelope
		if err := json.Unmarshal(stdout, &env); err != nil {
			t.Fatalf("invalid json: %v (%s)", err, stdout)
		}
		if !env.OK || env.Version != 2 || env.Command != "status" || env.Error != "" {
			t.Fatalf("unexpected envelope: %+v", env)
		}
		data, ok := env.Data.(map[string]any)
		if !ok || data["running"] != float64(2) {
			t.Fatalf("unexpected data: %#v", env.Data)
		}
	})

	t.Run("v2 preserves empty slice data", func(t *testing.T) {
		stdout, _, code := FormatCLIResponse("list", []string{}, nil, false)
		if code != 0 {
			t.Fatalf("code=%d, want 0", code)
		}
		if !strings.Contains(string(stdout), `"data": []`) {
			t.Fatalf("expected empty slice in stdout, got: %s", stdout)
		}
	})

	t.Run("v2 error includes report data", func(t *testing.T) {
		report := CLIConfigValidationReport{Valid: false, Path: `C:\dev0\config.json`, SchemaVersion: 99, Error: "unsupported"}
		stdout, stderr, code := FormatCLIResponse("config", report, errors.New("unsupported"), false)
		if code != 1 || stderr != "" {
			t.Fatalf("code=%d stderr=%q, want 1 and empty", code, stderr)
		}
		var env CLIEnvelope
		if err := json.Unmarshal(stdout, &env); err != nil {
			t.Fatalf("invalid json: %v", err)
		}
		if env.OK || env.Version != 2 || env.Command != "config" || env.Error != "unsupported" {
			t.Fatalf("unexpected envelope: %+v", env)
		}
		data, ok := env.Data.(map[string]any)
		if !ok || data["valid"] != false || data["schemaVersion"] != float64(99) {
			t.Fatalf("unexpected data: %#v", env.Data)
		}
	})

	t.Run("v2 marshal error returns envelope", func(t *testing.T) {
		stdout, stderr, code := FormatCLIResponse("bad", make(chan int), nil, false)
		if code != 1 || stderr != "" {
			t.Fatalf("code=%d stderr=%q, want 1 and empty", code, stderr)
		}
		var env CLIEnvelope
		if err := json.Unmarshal(stdout, &env); err != nil {
			t.Fatalf("invalid fallback json: %v", err)
		}
		if env.OK || env.Version != 2 || !strings.Contains(env.Error, "marshal cli response") {
			t.Fatalf("unexpected fallback envelope: %+v", env)
		}
	})

	t.Run("legacy success", func(t *testing.T) {
		stdout, stderr, code := FormatCLIResponse("status", map[string]any{"ok": "yes"}, nil, true)
		if code != 0 || stderr != legacyJSONDeprecationWarning {
			t.Fatalf("code=%d stderr=%q, want 0 and %q", code, stderr, legacyJSONDeprecationWarning)
		}
		var got map[string]any
		if err := json.Unmarshal(stdout, &got); err != nil {
			t.Fatalf("invalid legacy json: %v", err)
		}
		if _, hasVersion := got["version"]; hasVersion {
			t.Fatalf("legacy output must not wrap in v2 envelope: %s", stdout)
		}
		if got["ok"] != "yes" {
			t.Fatalf("unexpected legacy data: %#v", got)
		}
	})

	t.Run("legacy error", func(t *testing.T) {
		stdout, stderr, code := FormatCLIResponse("status", nil, errors.New("boom"), true)
		if code != 1 || len(stdout) != 0 {
			t.Fatalf("code=%d stdout=%q, want 1 and empty", code, stdout)
		}
		want := legacyJSONDeprecationWarning + "status error: boom\n"
		if stderr != want {
			t.Fatalf("stderr = %q, want %q", stderr, want)
		}
	})

	t.Run("legacy error empty command", func(t *testing.T) {
		stdout, stderr, code := FormatCLIResponse("", nil, errors.New("init boom"), true)
		if code != 1 || len(stdout) != 0 {
			t.Fatalf("code=%d stdout=%q, want 1 and empty", code, stdout)
		}
		want := legacyJSONDeprecationWarning + "error: init boom\n"
		if stderr != want {
			t.Fatalf("stderr = %q, want %q", stderr, want)
		}
	})

	t.Run("legacy marshal error", func(t *testing.T) {
		stdout, stderr, code := FormatCLIResponse("bad", make(chan int), nil, true)
		if code != 1 || len(stdout) != 0 || !strings.HasPrefix(stderr, legacyJSONDeprecationWarning+"bad error: ") {
			t.Fatalf("unexpected result: code=%d stdout=%q stderr=%q", code, stdout, stderr)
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

	if _, ok, err := a.runCoreCLI("config", nil); !ok || err == nil {
		t.Fatalf("expected error for missing config subcommand, got ok=%v err=%v", ok, err)
	}
	if _, ok, err := a.runCoreCLI("config", []string{"unknown"}); !ok || err == nil {
		t.Fatalf("expected error for unknown config subcommand, got ok=%v err=%v", ok, err)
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

	t.Run("valid v1 config is read-only and never migrated or backed up", func(t *testing.T) {
		a := newCLITestApp(t)
		if err := os.MkdirAll(filepath.Dir(a.paths.ConfigFile), 0o755); err != nil {
			t.Fatal(err)
		}
		orig := `{"theme":"dark","density":"compact","bindAddress":"127.0.0.1"}`
		if err := os.WriteFile(a.paths.ConfigFile, []byte(orig), 0o600); err != nil {
			t.Fatal(err)
		}
		res, ok, err := a.runCoreCLI("config", []string{"validate"})
		if !ok || err != nil {
			t.Fatalf("unexpected error: ok=%v err=%v", ok, err)
		}
		report := res.(CLIConfigValidationReport)
		if !report.Valid || report.SchemaVersion != 0 || !report.NeedsMigrate || report.Error != "" || report.Path != a.paths.ConfigFile {
			t.Fatalf("unexpected report: %+v", report)
		}
		after, readErr := os.ReadFile(a.paths.ConfigFile)
		if readErr != nil {
			t.Fatal(readErr)
		}
		if string(after) != orig {
			t.Fatalf("config validate mutated v1 file:\ngot:  %s\nwant: %s", after, orig)
		}
		entries, dirErr := os.ReadDir(filepath.Dir(a.paths.ConfigFile))
		if dirErr != nil {
			t.Fatal(dirErr)
		}
		for _, e := range entries {
			if strings.Contains(e.Name(), ".bak") {
				t.Fatalf("config validate must not create backup files, found %s", e.Name())
			}
		}
	})

	t.Run("valid explicit schemaVersion 1 config is read-only", func(t *testing.T) {
		a := newCLITestApp(t)
		orig := `{"schemaVersion":1,"theme":"dark","density":"compact","bindAddress":"127.0.0.1"}`
		if err := os.WriteFile(a.paths.ConfigFile, []byte(orig), 0o600); err != nil {
			t.Fatal(err)
		}
		res, ok, err := a.runCoreCLI("config", []string{"validate"})
		if !ok || err != nil {
			t.Fatalf("unexpected error: ok=%v err=%v", ok, err)
		}
		report := res.(CLIConfigValidationReport)
		if !report.Valid || report.SchemaVersion != 1 || !report.NeedsMigrate || report.Error != "" {
			t.Fatalf("unexpected report: %+v", report)
		}
		after, readErr := os.ReadFile(a.paths.ConfigFile)
		if readErr != nil {
			t.Fatal(readErr)
		}
		if string(after) != orig {
			t.Fatalf("config validate mutated explicit v1 file:\ngot:  %s\nwant: %s", after, orig)
		}
		entries, dirErr := os.ReadDir(filepath.Dir(a.paths.ConfigFile))
		if dirErr != nil {
			t.Fatal(dirErr)
		}
		for _, e := range entries {
			if strings.Contains(e.Name(), ".bak") {
				t.Fatalf("config validate must not create backup files, found %s", e.Name())
			}
		}
	})

	t.Run("valid v2 config", func(t *testing.T) {
		a := newCLITestApp(t)
		if err := os.WriteFile(a.paths.ConfigFile, []byte(`{"schemaVersion":2,"ui":{"theme":"dark"}}`), 0o600); err != nil {
			t.Fatal(err)
		}
		res, ok, err := a.runCoreCLI("config", []string{"validate"})
		if !ok || err != nil {
			t.Fatalf("unexpected error: ok=%v err=%v", ok, err)
		}
		report := res.(CLIConfigValidationReport)
		if !report.Valid || report.SchemaVersion != 2 || report.Error != "" {
			t.Fatalf("unexpected report: %+v", report)
		}
	})

	t.Run("malformed json", func(t *testing.T) {
		a := newCLITestApp(t)
		if err := os.WriteFile(a.paths.ConfigFile, []byte(`{invalid`), 0o600); err != nil {
			t.Fatal(err)
		}
		res, ok, err := a.runCoreCLI("config", []string{"validate"})
		if !ok || err == nil {
			t.Fatalf("expected error, got ok=%v err=%v", ok, err)
		}
		report := res.(CLIConfigValidationReport)
		if report.Valid || report.Error == "" {
			t.Fatalf("unexpected report: %+v", report)
		}
	})

	t.Run("null json rejected", func(t *testing.T) {
		a := newCLITestApp(t)
		if err := os.WriteFile(a.paths.ConfigFile, []byte(`null`), 0o600); err != nil {
			t.Fatal(err)
		}
		res, ok, err := a.runCoreCLI("config", []string{"validate"})
		if !ok || err == nil {
			t.Fatalf("expected error, got ok=%v err=%v", ok, err)
		}
		if res.(CLIConfigValidationReport).Valid {
			t.Fatalf("expected valid=false")
		}
	})

	t.Run("unsupported schemaVersion", func(t *testing.T) {
		for _, tc := range []struct {
			raw     string
			want    int
			wantMsg string
		}{
			{`{"schemaVersion":99}`, 99, "unsupported config schemaVersion"},
			{`{"schemaVersion":-1}`, -1, "invalid config schemaVersion"},
		} {
			a := newCLITestApp(t)
			if err := os.WriteFile(a.paths.ConfigFile, []byte(tc.raw), 0o600); err != nil {
				t.Fatal(err)
			}
			res, ok, err := a.runCoreCLI("config", []string{"validate"})
			if !ok || err == nil {
				t.Fatalf("expected error for %s, got ok=%v err=%v", tc.raw, ok, err)
			}
			report := res.(CLIConfigValidationReport)
			if report.Valid || report.SchemaVersion != tc.want || !strings.Contains(report.Error, tc.wantMsg) {
				t.Fatalf("unexpected report for %s: %+v", tc.raw, report)
			}
		}
	})

	t.Run("non-integer schemaVersion", func(t *testing.T) {
		a := newCLITestApp(t)
		if err := os.WriteFile(a.paths.ConfigFile, []byte(`{"schemaVersion":"two"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		res, ok, err := a.runCoreCLI("config", []string{"validate"})
		if !ok || err == nil {
			t.Fatalf("expected error, got ok=%v err=%v", ok, err)
		}
		if res.(CLIConfigValidationReport).Valid {
			t.Fatalf("expected valid=false")
		}
	})

	t.Run("invalid v1 field caught before normalize", func(t *testing.T) {
		a := newCLITestApp(t)
		orig := `{"theme":"neon","bindAddress":"0.0.0.0"}`
		if err := os.WriteFile(a.paths.ConfigFile, []byte(orig), 0o600); err != nil {
			t.Fatal(err)
		}
		res, ok, err := a.runCoreCLI("config", []string{"validate"})
		if !ok || err == nil {
			t.Fatalf("expected error for invalid v1 fields, got ok=%v err=%v", ok, err)
		}
		report := res.(CLIConfigValidationReport)
		if report.Valid || report.SchemaVersion != 0 || !report.NeedsMigrate || report.Error == "" {
			t.Fatalf("unexpected report: %+v", report)
		}
		after, readErr := os.ReadFile(a.paths.ConfigFile)
		if readErr != nil {
			t.Fatal(readErr)
		}
		if string(after) != orig {
			t.Fatalf("config validate mutated invalid v1 file:\ngot:  %s\nwant: %s", after, orig)
		}
	})
}
