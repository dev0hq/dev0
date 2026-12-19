package editors

import (
	"os"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
)

func TestResolveEditorAndRenderArgs(t *testing.T) {
	list := []EditorInfo{
		{ID: "vscode", Name: "VS Code", Path: `C:\VSCode\code.cmd`, Found: true},
		{ID: "phpstorm", Name: "PhpStorm", Path: `C:\PhpStorm\phpstorm64.exe`, Found: true},
		{ID: "missing", Name: "Missing", Path: `C:\nope.exe`, Found: false},
	}
	if ed := ResolveEditor(list, "vscode", "phpstorm"); ed == nil || ed.ID != "phpstorm" {
		t.Fatalf("expected site override phpstorm, got %+v", ed)
	}
	if ed := ResolveEditor(list, "phpstorm", "missing"); ed == nil || ed.ID != "phpstorm" {
		t.Fatalf("expected fallback to default phpstorm, got %+v", ed)
	}
	args := RenderArgs([]string{"--reuse-window", "{{.Path}}"}, `D:\www\app`)
	if len(args) != 2 || args[0] != "--reuse-window" || args[1] != `D:\www\app` {
		t.Fatalf("unexpected args: %+v", args)
	}
}

func TestMergePathEnv(t *testing.T) {
	base := []string{"FOO=bar", "Path=C:\\Windows\\System32"}
	merged := MergePathEnv(base, []string{`C:\php83`, `C:\php83`, `C:\node`})
	var gotPath string
	for _, kv := range merged {
		if strings.HasPrefix(strings.ToUpper(kv), "PATH=") {
			gotPath = kv[5:]
		}
	}
	wantPrefix := `C:\php83` + string(os.PathListSeparator) + `C:\node` + string(os.PathListSeparator)
	if !strings.HasPrefix(gotPath, wantPrefix) {
		t.Fatalf("expected prefix %q, got %q", wantPrefix, gotPath)
	}
}

func TestDetectEditorsIncludesCustom(t *testing.T) {
	tmp := t.TempDir()
	fakeExe := tmp + `\myeditor.exe`
	if err := os.WriteFile(fakeExe, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	list := DetectEditors([]config.EditorConfig{{ID: "myide", Name: "My IDE", Path: fakeExe}})
	found := false
	for _, ed := range list {
		if ed.ID == "myide" && ed.Source == "custom" && ed.Found {
			found = true
		}
	}
	if !found {
		t.Fatalf("custom editor missing from %+v", list)
	}
	dirEd := DetectEditors([]config.EditorConfig{{ID: "diride", Name: "Dir", Path: tmp}})
	for _, ed := range dirEd {
		if ed.ID == "diride" && ed.Found {
			t.Fatalf("expected directory custom editor path to be Found=false")
		}
	}
}

func TestLaunchEditorSecurityChecks(t *testing.T) {
	dir := t.TempDir()
	if err := LaunchEditor(EditorInfo{ID: "x", Name: "X", Path: `C:\nope.exe`}, "-flag"); err == nil {
		t.Fatal("expected leading '-' folder rejection")
	}
	evilDir := dir + `\a&b`
	if err := os.MkdirAll(evilDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := LaunchEditor(EditorInfo{ID: "code", Name: "Code", Path: `C:\VSCode\code.cmd`}, evilDir); err == nil {
		t.Fatal("expected cmd metacharacter rejection for .cmd shim")
	}
	if err := LaunchEditor(EditorInfo{ID: "code", Name: "Code", Path: `C:\VSCode\code.cmd`, Args: []string{"{{.Path}}", "foo|bar"}}, dir); err == nil {
		t.Fatal("expected cmd metacharacter rejection in args for .cmd shim")
	}
	if err := OpenStackShell(`\\server\share\proj`, nil, nil); err == nil {
		t.Fatal("expected UNC folder rejection in OpenStackShell")
	}
}
