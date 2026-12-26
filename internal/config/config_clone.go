package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/dev0hq/dev0/internal/fsutil"
)

// ProjectManifest represents an optional per-project .dev0.json file checked into a repo.
type ProjectManifest struct {
	Name       string            `json:"name,omitempty"`
	Domain     string            `json:"domain,omitempty"`
	Runtime    string            `json:"runtime,omitempty"`
	PHPVersion string            `json:"phpVersion,omitempty"`
	Editor     string            `json:"editor,omitempty"`
	ProxyPort  int               `json:"proxyPort,omitempty"`
	DocRoot    string            `json:"docRoot,omitempty"`
	Services   []string          `json:"services,omitempty"`
	Watchers   []WatcherSpec     `json:"watchers,omitempty"`
	LogFiles   []string          `json:"logFiles,omitempty"`
	Env        map[string]string `json:"env,omitempty"`
	Hooks      map[string]string `json:"hooks,omitempty"`
}

// WatcherSpec defines a per-site background command (queue:work, vite dev, air, etc.).
type WatcherSpec struct {
	Name      string `json:"name"`
	Command   string `json:"command"`
	WorkDir   string `json:"workDir,omitempty"`
	AutoStart bool   `json:"autoStart,omitempty"`
}

// LoadProjectManifest loads <projectDir>\.dev0.json if present.
func LoadProjectManifest(projectDir string) (*ProjectManifest, error) {
	path := filepath.Join(projectDir, ".dev0.json")
	data, err := fsutil.ReadFileCapped(path, maxConfigFileBytes)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read project manifest %s: %w", path, err)
	}
	var m ProjectManifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("parse project manifest %s: %w", path, err)
	}
	return &m, nil
}

// Clone returns a deep copy of c so callers cannot mutate shared slices or maps.
func (c Config) Clone() Config {
	out := c
	if c.WWWRoots != nil {
		out.WWWRoots = slices.Clone(c.WWWRoots)
	}
	if c.EnabledModules != nil {
		out.EnabledModules = slices.Clone(c.EnabledModules)
	}
	if c.DisabledModules != nil {
		out.DisabledModules = slices.Clone(c.DisabledModules)
	}
	if c.CustomEditors != nil {
		out.CustomEditors = make([]EditorConfig, len(c.CustomEditors))
		for i, ed := range c.CustomEditors {
			if ed.Args != nil {
				ed.Args = slices.Clone(ed.Args)
			}
			out.CustomEditors[i] = ed
		}
	}
	if c.Profiles != nil {
		out.Profiles = make([]StackProfile, len(c.Profiles))
		for i, p := range c.Profiles {
			if p.EnabledServices != nil {
				p.EnabledServices = slices.Clone(p.EnabledServices)
			}
			if p.ServicePorts != nil {
				p.ServicePorts = make(map[string]int, len(c.Profiles[i].ServicePorts))
				for k, v := range c.Profiles[i].ServicePorts {
					p.ServicePorts[k] = v
				}
			}
			out.Profiles[i] = p
		}
	}
	if c.Keybindings != nil {
		out.Keybindings = make(map[string]string, len(c.Keybindings))
		for k, v := range c.Keybindings {
			out.Keybindings[k] = v
		}
	}
	if c.Hooks != nil {
		out.Hooks = make(map[string]string, len(c.Hooks))
		for k, v := range c.Hooks {
			out.Hooks[k] = v
		}
	}
	if c.ServicePorts != nil {
		out.ServicePorts = make(map[string]int, len(c.ServicePorts))
		for k, v := range c.ServicePorts {
			out.ServicePorts[k] = v
		}
	}
	if c.ServiceBinaries != nil {
		out.ServiceBinaries = make(map[string]string, len(c.ServiceBinaries))
		for k, v := range c.ServiceBinaries {
			out.ServiceBinaries[k] = v
		}
	}
	if c.SiteNodeVersions != nil {
		out.SiteNodeVersions = make(map[string]string, len(c.SiteNodeVersions))
		for k, v := range c.SiteNodeVersions {
			out.SiteNodeVersions[k] = v
		}
	}
	return out
}
