package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/dev0hq/dev0/internal/fsutil"
)

// ServicePresets returns the 5 opt-in service manifests that users can install into services.d/.
// These are intentionally excluded from BuiltInServices() so the default stack stays minimal.
func ServicePresets() []ServiceManifest {
	return []ServiceManifest{
		{
			ID:                 "caddy",
			Name:               "Caddy",
			Category:           "web",
			BinaryNames:        []string{"caddy.exe"},
			DetectGlobs:        []string{},
			DefaultPorts:       []int{8088, 8443},
			ArgsTemplate:       []string{"run", "--config", "{{.ConfigFile}}"},
			LogPaths:           []string{"{{.LogsDir}}/caddy.log"},
			HealthProbe:        "tcp:{{.Port}}",
			Readiness:          &ServiceReadiness{Probe: "tcp:{{.Port}}", IntervalMs: 200, TimeoutSec: 10},
			GracefulStopSignal: "SIGTERM",
			Version:            "2.9",
			Enabled:            true,
			BuiltIn:            false,
		},
		{
			ID:                 "meilisearch",
			Name:               "Meilisearch",
			Category:           "search",
			BinaryNames:        []string{"meilisearch.exe"},
			DetectGlobs:        []string{},
			DefaultPorts:       []int{7700},
			ArgsTemplate:       []string{"--http-addr", "{{.ListenHost}}:{{.Port}}", "--db-path", "{{.DataDir}}"},
			LogPaths:           []string{"{{.LogsDir}}/meilisearch.log"},
			HealthProbe:        "http:http://{{.ListenHost}}:{{.Port}}/health",
			Readiness:          &ServiceReadiness{Probe: "http:http://{{.ListenHost}}:{{.Port}}/health", IntervalMs: 250, TimeoutSec: 15},
			GracefulStopSignal: "SIGTERM",
			Version:            "1.12",
			Enabled:            true,
			BuiltIn:            false,
		},
		{
			ID:                 "minio",
			Name:               "MinIO",
			Category:           "storage",
			BinaryNames:        []string{"minio.exe"},
			DetectGlobs:        []string{},
			DefaultPorts:       []int{9100, 9101},
			ArgsTemplate:       []string{"server", "{{.DataDir}}", "--address", "{{.ListenHost}}:{{.Port}}", "--console-address", "{{.ListenHost}}:{{.Port2}}"},
			LogPaths:           []string{"{{.LogsDir}}/minio.log"},
			HealthProbe:        "http:http://{{.ListenHost}}:{{.Port}}/minio/health/live",
			Readiness:          &ServiceReadiness{Probe: "http:http://{{.ListenHost}}:{{.Port}}/minio/health/live", IntervalMs: 250, TimeoutSec: 15},
			GracefulStopSignal: "SIGTERM",
			Version:            "2025.02",
			Enabled:            true,
			BuiltIn:            false,
		},
		{
			ID:           "mongodb",
			Name:         "MongoDB",
			Category:     "database",
			BinaryNames:  []string{"mongod.exe"},
			DetectGlobs:  []string{`C:\Program Files\MongoDB\Server\*\bin\mongod.exe`},
			DefaultPorts: []int{27017},
			ArgsTemplate: []string{"--dbpath", "{{.DataDir}}", "--bind_ip", "{{.BindAddr}}", "--port", "{{.Port}}", "--logpath", "{{.LogsDir}}/mongodb.log", "--logappend"},
			LogPaths:     []string{"{{.LogsDir}}/mongodb.log"},
			HealthProbe:  "tcp:{{.Port}}",
			Version:      "8.0",
			Enabled:      true,
			BuiltIn:      false,
		},
		{
			ID:           "apache",
			Name:         "Apache HTTPD",
			Category:     "web",
			BinaryNames:  []string{"httpd.exe"},
			DetectGlobs:  []string{`C:\laragon\bin\apache\*\bin\httpd.exe`, `D:\laragon\bin\apache\*\bin\httpd.exe`, `C:\xampp\apache\bin\httpd.exe`},
			DefaultPorts: []int{8080},
			ArgsTemplate: []string{"-f", "{{.ConfigFile}}"},
			LogPaths:     []string{"{{.LogsDir}}/apache-error.log", "{{.LogsDir}}/apache-access.log"},
			HealthProbe:  "tcp:{{.Port}}",
			Version:      "2.4",
			Enabled:      true,
			BuiltIn:      false,
		},
	}
}

// InstallServicePreset validates id against ServicePresets() and atomically writes
// services.d/<id>.json using fsutil.WriteAtomicTemp. It rejects unknown IDs, built-in
// service ID overrides, and any path traversal attempt.
func InstallServicePreset(servicesDir, id string) (ServiceManifest, error) {
	if strings.ContainsAny(id, `/\`) || strings.Contains(id, "..") || strings.ContainsRune(id, '\x00') {
		return ServiceManifest{}, fmt.Errorf("invalid service preset id %q", id)
	}
	cleanID := strings.ToLower(strings.TrimSpace(id))
	if !serviceIDPattern.MatchString(cleanID) {
		return ServiceManifest{}, fmt.Errorf("invalid service preset id %q", id)
	}
	for _, b := range BuiltInServices() {
		if b.ID == cleanID {
			return ServiceManifest{}, fmt.Errorf("cannot install preset %q: overrides built-in service", cleanID)
		}
	}

	var preset ServiceManifest
	found := false
	for _, p := range ServicePresets() {
		if p.ID == cleanID {
			preset = cloneServiceManifest(p)
			found = true
			break
		}
	}
	if !found {
		return ServiceManifest{}, fmt.Errorf("unknown service preset %q", cleanID)
	}
	preset.BuiltIn = false
	if err := preset.Validate(); err != nil {
		return ServiceManifest{}, fmt.Errorf("validate preset %q: %w", cleanID, err)
	}

	absDir, err := filepath.Abs(servicesDir)
	if err != nil {
		return ServiceManifest{}, fmt.Errorf("resolve services.d dir: %w", err)
	}
	if err := os.MkdirAll(absDir, 0o755); err != nil {
		return ServiceManifest{}, fmt.Errorf("create services.d dir %s: %w", absDir, err)
	}
	fileName := preset.ID + ".json"
	dest := filepath.Join(absDir, fileName)
	if filepath.Dir(dest) != absDir || filepath.Base(dest) != fileName {
		return ServiceManifest{}, fmt.Errorf("unsafe preset destination for %q", cleanID)
	}
	if info, lerr := os.Lstat(dest); lerr == nil && info.Mode()&os.ModeSymlink != 0 {
		return ServiceManifest{}, fmt.Errorf("refusing to overwrite symlink %s", fileName)
	} else if lerr != nil && !os.IsNotExist(lerr) {
		return ServiceManifest{}, fmt.Errorf("stat preset destination %s: %w", fileName, lerr)
	}

	data, err := json.MarshalIndent(preset, "", "  ")
	if err != nil {
		return ServiceManifest{}, fmt.Errorf("marshal preset %q: %w", cleanID, err)
	}
	data = append(data, '\n')
	if err := fsutil.WriteAtomicTemp(absDir, preset.ID+".json.tmp-*", dest, data, 0o644); err != nil {
		return ServiceManifest{}, fmt.Errorf("write preset %s: %w", fileName, err)
	}
	return cloneServiceManifest(preset), nil
}
