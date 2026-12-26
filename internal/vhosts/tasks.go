package vhosts

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/dev0hq/dev0/internal/fsutil"
)

const (
	maxTaskFileBytes   = 512 << 10 // 512 KiB
	maxDiscoveredTasks = 40
)

var (
	makeTargetRe  = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9_.-]{0,48})\s*:`)
	taskKeyRe     = regexp.MustCompile(`^  ([A-Za-z][A-Za-z0-9_:.-]{0,48})\s*:`)
	safeTaskKeyRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]{0,63}$`)
)

// IsSafeTaskKey reports whether key is safe to pass as a single argument without shell interpretation.
func IsSafeTaskKey(key string) bool {
	return safeTaskKeyRe.MatchString(key)
}

var allowedArtisanTasks = map[string]struct{}{
	"migrate:status": {},
	"route:list":     {},
	"test":           {},
	"optimize:clear": {},
}

// Argv returns the direct executable and argument slice for running t without invoking a shell.
func (t ProjectTask) Argv() ([]string, error) {
	name := strings.TrimSpace(t.Name)
	if !IsSafeTaskKey(name) {
		return nil, fmt.Errorf("unsafe task key %q", t.Name)
	}
	switch t.Source {
	case "npm":
		return []string{"npm", "run", name}, nil
	case "composer":
		return []string{"composer", "run", name}, nil
	case "make":
		return []string{"make", name}, nil
	case "taskfile":
		return []string{"task", name}, nil
	case "artisan":
		if _, ok := allowedArtisanTasks[name]; !ok {
			return nil, fmt.Errorf("unsupported artisan task %q", name)
		}
		return []string{"php", "artisan", name}, nil
	default:
		return nil, fmt.Errorf("unsupported task source %q", t.Source)
	}
}

// ProjectTask describes an auto-discovered runnable script or shortcut inside a local project.
type ProjectTask struct {
	ID          string `json:"id"`
	Source      string `json:"source"` // npm | composer | make | taskfile | artisan
	Name        string `json:"name"`
	Command     string `json:"command"`
	Description string `json:"description,omitempty"`
}

// DiscoverProjectTasks inspects package.json, composer.json, Makefile, Taskfile.yml, and artisan.
func DiscoverProjectTasks(sitePath string) []ProjectTask {
	dir := strings.TrimSpace(sitePath)
	if dir == "" {
		return []ProjectTask{}
	}
	var out []ProjectTask
	add := func(t ProjectTask) {
		if len(out) >= maxDiscoveredTasks {
			return
		}
		if t.ID == "" {
			t.ID = t.Source + ":" + t.Name
		}
		out = append(out, t)
	}

	// package.json scripts
	if raw, err := fsutil.ReadFileCapped(filepath.Join(dir, "package.json"), maxTaskFileBytes); err == nil {
		var pkg struct {
			Scripts map[string]string `json:"scripts"`
		}
		if json.Unmarshal(raw, &pkg) == nil {
			keys := sortedKeys(pkg.Scripts)
			for _, k := range keys {
				if !IsSafeTaskKey(k) {
					continue
				}
				add(ProjectTask{
					Source:      "npm",
					Name:        k,
					Command:     "npm run " + k,
					Description: truncateDesc(pkg.Scripts[k]),
				})
			}
		}
	}

	// composer.json scripts
	if raw, err := fsutil.ReadFileCapped(filepath.Join(dir, "composer.json"), maxTaskFileBytes); err == nil {
		var comp struct {
			Scripts map[string]any `json:"scripts"`
		}
		if json.Unmarshal(raw, &comp) == nil {
			keys := make([]string, 0, len(comp.Scripts))
			for k := range comp.Scripts {
				if !strings.HasPrefix(k, "post-") && !strings.HasPrefix(k, "pre-") {
					keys = append(keys, k)
				}
			}
			sort.Strings(keys)
			for _, k := range keys {
				if !IsSafeTaskKey(k) {
					continue
				}
				add(ProjectTask{
					Source:  "composer",
					Name:    k,
					Command: "composer run " + k,
				})
			}
		}
	}

	// Laravel artisan standard shortcuts
	if info, err := os.Stat(filepath.Join(dir, "artisan")); err == nil && info.Mode().IsRegular() {
		for _, a := range []struct{ name, cmd, desc string }{
			{"migrate:status", "php artisan migrate:status", "Check database migration status"},
			{"route:list", "php artisan route:list", "List registered routes"},
			{"test", "php artisan test", "Run Laravel test suite"},
			{"optimize:clear", "php artisan optimize:clear", "Clear cached config/routes/views"},
		} {
			add(ProjectTask{Source: "artisan", Name: a.name, Command: a.cmd, Description: a.desc})
		}
	}

	// Makefile targets
	if raw, err := fsutil.ReadFileCapped(filepath.Join(dir, "Makefile"), maxTaskFileBytes); err == nil {
		seen := make(map[string]bool)
		for _, line := range strings.Split(string(raw), "\n") {
			line = strings.TrimRight(line, "\r")
			if strings.HasPrefix(line, ".") || strings.HasPrefix(line, "#") {
				continue
			}
			m := makeTargetRe.FindStringSubmatch(line)
			if len(m) < 2 || seen[m[1]] {
				continue
			}
			seen[m[1]] = true
			add(ProjectTask{Source: "make", Name: m[1], Command: "make " + m[1]})
		}
	}

	// Taskfile.yml / Taskfile.yaml tasks
	for _, fname := range []string{"Taskfile.yml", "Taskfile.yaml"} {
		raw, err := fsutil.ReadFileCapped(filepath.Join(dir, fname), maxTaskFileBytes)
		if err != nil {
			continue
		}
		inTasks := false
		seen := make(map[string]bool)
		for _, line := range strings.Split(string(raw), "\n") {
			line = strings.TrimRight(line, "\r")
			trimmed := strings.TrimSpace(line)
			if trimmed == "" || strings.HasPrefix(trimmed, "#") {
				continue
			}
			if !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") {
				inTasks = trimmed == "tasks:"
				continue
			}
			if !inTasks {
				continue
			}
			m := taskKeyRe.FindStringSubmatch(line)
			if len(m) < 2 || seen[m[1]] {
				continue
			}
			seen[m[1]] = true
			add(ProjectTask{Source: "taskfile", Name: m[1], Command: "task " + m[1]})
		}
		break
	}

	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Source != out[j].Source {
			return out[i].Source < out[j].Source
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func truncateDesc(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 80 {
		return s[:80] + "…"
	}
	return s
}
