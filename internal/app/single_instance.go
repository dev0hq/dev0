package app

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/dev0hq/dev0/internal/store"

	"github.com/wailsapp/wails/v3/pkg/application"
)

const singleInstanceKeySecret = "single_instance_key"

func isAllZeroKey(k [32]byte) bool {
	var b byte
	for _, v := range k {
		b |= v
	}
	return b == 0
}

// LoadOrCreateInstanceKey retrieves or creates a 32-byte AES-256-GCM key in Windows Credential
// Manager so Wails v3 SingleInstance IPC payloads are encrypted per installation.
// It never returns an all-zero key.
func LoadOrCreateInstanceKey() ([32]byte, error) {
	var key [32]byte
	secrets := store.NewKeyringStore("dev0")
	if encoded, err := secrets.Get(singleInstanceKeySecret); err == nil && encoded != "" {
		if raw, derr := base64.StdEncoding.DecodeString(encoded); derr == nil && len(raw) == len(key) {
			copy(key[:], raw)
			if !isAllZeroKey(key) {
				return key, nil
			}
		}
	}
	if _, err := rand.Read(key[:]); err != nil {
		return [32]byte{}, fmt.Errorf("generate single-instance key: %w", err)
	}
	if err := secrets.Set(singleInstanceKeySecret, base64.StdEncoding.EncodeToString(key[:])); err != nil {
		fmt.Fprintf(os.Stderr, "warning: could not persist single-instance key in Credential Manager: %v\n", err)
	}
	return key, nil
}

// HandleSecondInstance restores the main window and forwards any validated CLI arguments or paths.
func (a *App) HandleSecondInstance(data application.SecondInstanceData) {
	a.RestoreWindow()
	if len(data.Args) == 0 && strings.TrimSpace(data.WorkingDir) == "" {
		return
	}
	cleanArgs := make([]string, 0, len(data.Args))
	for _, arg := range data.Args {
		trimmed := strings.TrimSpace(arg)
		if trimmed == "" || len(trimmed) > 512 {
			continue
		}
		if strings.HasPrefix(strings.ToLower(trimmed), "dev0://") {
			cleanArgs = append(cleanArgs, trimmed)
			continue
		}
		if filepath.IsAbs(trimmed) {
			cleanArgs = append(cleanArgs, filepath.Clean(trimmed))
		}
	}
	if len(cleanArgs) == 0 {
		return
	}
	a.log("app", "info", "second instance forwarded args")
	a.emitEvent("shell:second-instance", map[string]any{
		"args":       cleanArgs,
		"workingDir": data.WorkingDir,
	})
}
