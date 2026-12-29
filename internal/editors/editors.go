package editors

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/config"
)

// EditorInfo describes an auto-detected or user-configured IDE/editor.
type EditorInfo struct {
	ID     string   `json:"id"`
	Name   string   `json:"name"`
	Path   string   `json:"path"`
	Args   []string `json:"args"`
	Source string   `json:"source"` // detected | custom
	Found  bool     `json:"found"`
}

type builtinDef struct {
	id    string
	name  string
	cmds  []string
	globs []string
}

func builtinCatalog() []builtinDef {
	local := os.Getenv("LOCALAPPDATA")
	prog := os.Getenv("ProgramFiles")
	if prog == "" {
		prog = `C:\Program Files`
	}
	return []builtinDef{
		{
			id:   "vscode",
			name: "VS Code",
			cmds: []string{"code.exe", "code.cmd", "code"},
			globs: []string{
				filepath.Join(local, `Programs\Microsoft VS Code\Code.exe`),
				filepath.Join(prog, `Microsoft VS Code\Code.exe`),
				filepath.Join(local, `Programs\Microsoft VS Code\bin\code.cmd`),
				filepath.Join(prog, `Microsoft VS Code\bin\code.cmd`),
			},
		},
		{
			id:   "cursor",
			name: "Cursor",
			cmds: []string{"cursor.exe", "cursor.cmd", "cursor"},
			globs: []string{
				filepath.Join(local, `Programs\Cursor\Cursor.exe`),
				filepath.Join(local, `Programs\cursor\resources\app\bin\cursor.cmd`),
			},
		},
		{
			id:   "windsurf",
			name: "Windsurf",
			cmds: []string{"windsurf.exe", "windsurf.cmd", "windsurf"},
			globs: []string{
				filepath.Join(local, `Programs\Windsurf\Windsurf.exe`),
				filepath.Join(local, `Programs\Windsurf\bin\windsurf.cmd`),
			},
		},
		{
			id:   "antigravity",
			name: "Antigravity",
			cmds: []string{"agy.exe", "agy.cmd", "agy"},
			globs: []string{
				filepath.Join(local, `Programs\Antigravity\Antigravity.exe`),
				filepath.Join(local, `Programs\Antigravity\bin\agy.cmd`),
			},
		},
		{
			id:   "phpstorm",
			name: "PhpStorm",
			cmds: []string{"phpstorm64.exe", "phpstorm.cmd", "phpstorm"},
			globs: []string{
				filepath.Join(prog, `JetBrains\PhpStorm*\bin\phpstorm64.exe`),
				filepath.Join(local, `Programs\PhpStorm\bin\phpstorm64.exe`),
			},
		},
		{
			id:   "webstorm",
			name: "WebStorm",
			cmds: []string{"webstorm64.exe", "webstorm.cmd", "webstorm"},
			globs: []string{
				filepath.Join(prog, `JetBrains\WebStorm*\bin\webstorm64.exe`),
			},
		},
		{
			id:   "goland",
			name: "GoLand",
			cmds: []string{"goland64.exe", "goland.cmd", "goland"},
			globs: []string{
				filepath.Join(prog, `JetBrains\GoLand*\bin\goland64.exe`),
			},
		},
		{
			id:   "zed",
			name: "Zed",
			cmds: []string{"zed.exe", "zed"},
			globs: []string{
				filepath.Join(local, `Programs\Zed\bin\zed.exe`),
				filepath.Join(local, `Programs\Zed\Zed.exe`),
			},
		},
		{
			id:   "sublime",
			name: "Sublime Text",
			cmds: []string{"subl.exe", "subl"},
			globs: []string{
				filepath.Join(prog, `Sublime Text\subl.exe`),
				filepath.Join(prog, `Sublime Text 3\subl.exe`),
			},
		},
		{
			id:   "neovim",
			name: "Neovim",
			cmds: []string{"nvim.exe", "nvim"},
		},
	}
}

const detectCacheTTL = 30 * time.Second

var (
	detectMu        sync.Mutex
	detectCached    []EditorInfo
	detectExpiresAt time.Time
)

// ClearEditorCache invalidates the cached auto-detected editor scan results.
func ClearEditorCache() {
	detectMu.Lock()
	detectCached = nil
	detectExpiresAt = time.Time{}
	detectMu.Unlock()
}

func detectedBuiltins() []EditorInfo {
	detectMu.Lock()
	if detectCached != nil && time.Now().Before(detectExpiresAt) {
		out := make([]EditorInfo, len(detectCached))
		copy(out, detectCached)
		detectMu.Unlock()
		return out
	}
	detectMu.Unlock()

	found := make([]EditorInfo, 0, 8)
	for _, def := range builtinCatalog() {
		if path := locateBinary(def.cmds, def.globs); path != "" {
			found = append(found, EditorInfo{
				ID:     def.id,
				Name:   def.name,
				Path:   path,
				Args:   []string{"{{.Path}}"},
				Source: "detected",
				Found:  true,
			})
		}
	}

	detectMu.Lock()
	detectCached = make([]EditorInfo, len(found))
	copy(detectCached, found)
	detectExpiresAt = time.Now().Add(detectCacheTTL)
	detectMu.Unlock()
	return found
}

// DetectEditors scans PATH and common install locations (cached for 30s), then merges user custom editors.
func DetectEditors(custom []config.EditorConfig) []EditorInfo {
	out := make([]EditorInfo, 0, len(custom)+8)
	seen := make(map[string]struct{})

	for _, c := range custom {
		id := strings.ToLower(strings.TrimSpace(c.ID))
		if id == "" || strings.TrimSpace(c.Path) == "" {
			continue
		}
		args := c.Args
		if len(args) == 0 {
			args = []string{"{{.Path}}"}
		}
		info, err := os.Stat(c.Path)
		seen[id] = struct{}{}
		out = append(out, EditorInfo{
			ID:     id,
			Name:   c.Name,
			Path:   filepath.Clean(c.Path),
			Args:   args,
			Source: "custom",
			Found:  err == nil && !info.IsDir(),
		})
	}

	for _, ed := range detectedBuiltins() {
		if _, dup := seen[ed.ID]; dup {
			continue
		}
		seen[ed.ID] = struct{}{}
		ed.Args = append([]string(nil), ed.Args...)
		out = append(out, ed)
	}
	return out
}

// ResolveEditor picks site override -> global default -> first installed editor.
func ResolveEditor(list []EditorInfo, defaultID, siteOverrideID string) *EditorInfo {
	find := func(id string) *EditorInfo {
		clean := strings.ToLower(strings.TrimSpace(id))
		if clean == "" {
			return nil
		}
		for i := range list {
			if list[i].ID == clean && list[i].Found {
				return &list[i]
			}
		}
		return nil
	}
	if ed := find(siteOverrideID); ed != nil {
		return ed
	}
	if ed := find(defaultID); ed != nil {
		return ed
	}
	for i := range list {
		if list[i].Found {
			return &list[i]
		}
	}
	return nil
}

// RenderArgs expands {{.Path}} inside an editor's argument template.
func RenderArgs(tmpl []string, folderPath string) []string {
	if len(tmpl) == 0 {
		return []string{folderPath}
	}
	out := make([]string, len(tmpl))
	for i, arg := range tmpl {
		out[i] = strings.ReplaceAll(arg, "{{.Path}}", folderPath)
	}
	return out
}

func hasCmdMetachars(s string) bool {
	return strings.ContainsAny(s, "&|<>^%!\"\r\n")
}

// LaunchEditor opens folderPath inside the chosen editor process.
func LaunchEditor(editor EditorInfo, folderPath string) error {
	rawFolder := strings.TrimSpace(folderPath)
	if rawFolder == "" {
		return fmt.Errorf("folder path cannot be empty")
	}
	if strings.HasPrefix(rawFolder, "-") {
		return fmt.Errorf("folder path must not start with '-': %s", folderPath)
	}
	cleanFolder := filepath.Clean(rawFolder)
	if strings.HasPrefix(cleanFolder, "-") {
		return fmt.Errorf("folder path must not start with '-': %s", folderPath)
	}
	info, err := os.Stat(cleanFolder)
	if err != nil || !info.IsDir() {
		return fmt.Errorf("folder not accessible: %s", folderPath)
	}
	edPath := strings.TrimSpace(editor.Path)
	if edPath == "" {
		return fmt.Errorf("editor %q has no executable path", editor.Name)
	}
	if st, err := os.Stat(edPath); err == nil && st.IsDir() {
		return fmt.Errorf("editor %q path is a directory: %s", editor.Name, edPath)
	}
	args := RenderArgs(editor.Args, cleanFolder)
	ext := strings.ToLower(filepath.Ext(edPath))
	if ext == ".cmd" || ext == ".bat" {
		if hasCmdMetachars(edPath) {
			return fmt.Errorf("refusing .cmd/.bat editor path with shell metacharacters: %s", edPath)
		}
		for _, a := range args {
			if hasCmdMetachars(a) {
				return fmt.Errorf("refusing .cmd/.bat argument with shell metacharacters")
			}
		}
	}
	cmd := exec.CommandContext(context.Background(), edPath, args...)
	cmd.Dir = cleanFolder
	if err := cmd.Start(); err != nil {
		return err
	}
	_ = cmd.Process.Release()
	return nil
}

// MergePathEnv prepends unique directories to PATH inside a copy of env (never mutates global OS PATH).
func MergePathEnv(baseEnv, prependDirs []string) []string {
	seen := make(map[string]struct{})
	var cleanedDirs []string
	for _, d := range prependDirs {
		c := filepath.Clean(strings.TrimSpace(d))
		if c == "" || c == "." {
			continue
		}
		key := strings.ToLower(c)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		cleanedDirs = append(cleanedDirs, c)
	}
	if len(cleanedDirs) == 0 {
		return append([]string(nil), baseEnv...)
	}

	out := make([]string, 0, len(baseEnv)+1)
	pathUpdated := false
	prefix := strings.Join(cleanedDirs, string(os.PathListSeparator))
	for _, kv := range baseEnv {
		eq := strings.IndexByte(kv, '=')
		if eq > 0 && strings.EqualFold(kv[:eq], "PATH") {
			out = append(out, kv[:eq+1]+prefix+string(os.PathListSeparator)+kv[eq+1:])
			pathUpdated = true
			continue
		}
		out = append(out, kv)
	}
	if !pathUpdated {
		out = append(out, "PATH="+prefix)
	}
	return out
}

func locateBinary(cmds, globs []string) string {
	for _, c := range cmds {
		if p, err := exec.LookPath(c); err == nil {
			return filepath.Clean(p)
		}
	}
	for _, g := range globs {
		if strings.TrimSpace(g) == "" {
			continue
		}
		if matches, err := filepath.Glob(g); err == nil && len(matches) > 0 {
			for i := len(matches) - 1; i >= 0; i-- {
				if info, err := os.Stat(matches[i]); err == nil && !info.IsDir() {
					return filepath.Clean(matches[i])
				}
			}
		} else if info, err := os.Stat(g); err == nil && !info.IsDir() {
			return filepath.Clean(g)
		}
	}
	return ""
}
