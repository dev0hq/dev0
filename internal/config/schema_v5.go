package config

import (
	"fmt"
	"regexp"
	"strings"
)

// WindowSyncConfig configures multi-window live state synchronization across dev0 windows and dev0d.
// Retained here for shared type compatibility (schemaVersion 5 direct migration retired in v10.0.0).
type WindowSyncConfig struct {
	Enabled             bool `json:"enabled"`
	SyncActiveWorkspace bool `json:"syncActiveWorkspace"`
}

var overlayNamePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)

func validateConfigV5(cfg Config) error {
	ov := strings.TrimSpace(cfg.ActiveOverlay)
	if ov != "" {
		if hasControlChars(ov) || !overlayNamePattern.MatchString(ov) {
			return fmt.Errorf("invalid activeOverlay %q", cfg.ActiveOverlay)
		}
	}
	return nil
}

func normalizeConfigV5(cfg *Config) {
	if cfg == nil {
		return
	}
	ov := strings.TrimSpace(cfg.ActiveOverlay)
	if ov != "" && (hasControlChars(ov) || !overlayNamePattern.MatchString(ov)) {
		ov = ""
	}
	cfg.ActiveOverlay = ov
}
