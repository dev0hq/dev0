package config

import "testing"

func TestConfigCloneDeepCopiesSlicesAndMaps(t *testing.T) {
	orig := Config{
		WWWRoots:       []string{`D:\www`},
		EnabledModules: []string{"services", "sites"},
		CustomEditors:  []EditorConfig{{ID: "code", Name: "VS Code", Args: []string{"--wait"}}},
		Profiles:       []StackProfile{{Name: "php83", EnabledServices: []string{"nginx", "php"}}},
		Keybindings:    map[string]string{"palette": "Ctrl+K"},
		Hooks:          map[string]string{"onStart": "echo hi"},
	}

	cloned := orig.Clone()
	cloned.WWWRoots[0] = `C:\other`
	cloned.EnabledModules[0] = "logs"
	cloned.CustomEditors[0].Args[0] = "--new-window"
	cloned.Profiles[0].EnabledServices[0] = "apache"
	cloned.Keybindings["palette"] = "Ctrl+P"
	cloned.Hooks["onStart"] = "echo bye"

	if orig.WWWRoots[0] != `D:\www` {
		t.Fatalf("WWWRoots mutated: %v", orig.WWWRoots)
	}
	if orig.EnabledModules[0] != "services" {
		t.Fatalf("EnabledModules mutated: %v", orig.EnabledModules)
	}
	if orig.CustomEditors[0].Args[0] != "--wait" {
		t.Fatalf("CustomEditors.Args mutated: %v", orig.CustomEditors[0].Args)
	}
	if orig.Profiles[0].EnabledServices[0] != "nginx" {
		t.Fatalf("Profiles.EnabledServices mutated: %v", orig.Profiles[0].EnabledServices)
	}
	if orig.Keybindings["palette"] != "Ctrl+K" {
		t.Fatalf("Keybindings mutated: %v", orig.Keybindings)
	}
	if orig.Hooks["onStart"] != "echo hi" {
		t.Fatalf("Hooks mutated: %v", orig.Hooks)
	}
}
