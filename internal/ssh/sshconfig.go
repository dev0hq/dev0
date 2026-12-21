package ssh

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/dev0hq/dev0/internal/fsutil"
)

// MaxSSHConfigBytes caps the size of ~/.ssh/config read during preview parsing.
const MaxSSHConfigBytes = 1 << 20 // 1 MiB

// SSHConfigHost holds a read-only parsed host entry from OpenSSH config.
type SSHConfigHost struct {
	Alias        string `json:"alias"`
	HostName     string `json:"hostName"`
	User         string `json:"user,omitempty"`
	Port         int    `json:"port"`
	IdentityFile string `json:"identityFile,omitempty"`
	ProxyJump    string `json:"proxyJump,omitempty"`
}

func splitSSHDirective(line string) (string, string, bool) {
	// OpenSSH accepts either whitespace or '=' between keyword and value.
	i := 0
	for i < len(line) && line[i] != ' ' && line[i] != '\t' && line[i] != '=' {
		i++
	}
	if i == 0 || i >= len(line) {
		return "", "", false
	}
	key := strings.ToLower(line[:i])
	rest := strings.TrimLeft(line[i:], " \t")
	if strings.HasPrefix(rest, "=") {
		rest = strings.TrimLeft(rest[1:], " \t")
	}
	rest = strings.TrimSpace(rest)
	if rest == "" {
		return "", "", false
	}
	return key, rest, true
}

// ParseSSHConfigText parses raw OpenSSH config text into read-only SSHConfigHost
// previews, skipping Match blocks and wildcard/negated Host patterns (*, ?, !).
//
// Named ParseSSHConfigText because internal/ssh/config_import.go already exports
// ParseSSHConfig(path string) ([]store.SSHHost, error).
func ParseSSHConfigText(raw string) []SSHConfigHost {
	home, _ := os.UserHomeDir()
	expand := func(p string) string {
		if home != "" && (strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`)) {
			return filepath.Join(home, p[2:])
		}
		return p
	}

	out := make([]SSHConfigHost, 0)
	var current []SSHConfigHost
	skip := false

	flush := func() {
		if !skip {
			for _, h := range current {
				if h.HostName == "" {
					h.HostName = h.Alias
				}
				if h.Port <= 0 {
					h.Port = 22
				}
				out = append(out, h)
			}
		}
		current = nil
		skip = false
	}

	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	for _, rawLine := range strings.Split(normalized, "\n") {
		line := stripSSHComment(strings.TrimSpace(rawLine))
		if line == "" {
			continue
		}
		key, val, ok := splitSSHDirective(line)
		if !ok {
			continue
		}
		switch key {
		case "match":
			flush()
			skip = true
		case "host":
			flush()
			tokens := strings.Fields(val)
			for _, tok := range tokens {
				alias := strings.Trim(tok, `"`)
				if alias == "" || strings.ContainsAny(alias, "*?!") {
					continue
				}
				current = append(current, SSHConfigHost{
					Alias:    alias,
					HostName: alias,
					Port:     22,
				})
			}
			if len(current) == 0 {
				skip = true
			}
		case "hostname":
			if !skip {
				hostVal := strings.Trim(val, `"`)
				for i := range current {
					current[i].HostName = hostVal
				}
			}
		case "user":
			if !skip {
				userVal := strings.Trim(val, `"`)
				for i := range current {
					current[i].User = userVal
				}
			}
		case "port":
			if !skip {
				if p, err := strconv.Atoi(strings.Trim(val, `"`)); err == nil && p >= 1 && p <= 65535 {
					for i := range current {
						current[i].Port = p
					}
				}
			}
		case "identityfile":
			if !skip {
				idPath := expand(strings.Trim(val, `"`))
				for i := range current {
					if current[i].IdentityFile == "" {
						current[i].IdentityFile = idPath
					}
				}
			}
		case "proxyjump":
			if !skip {
				jumpVal := strings.Trim(val, `"`)
				for i := range current {
					current[i].ProxyJump = jumpVal
				}
			}
		}
	}
	flush()
	return out
}

// LoadUserSSHConfig reads ~/.ssh/config as a regular non-symlink file capped at 1 MiB
// and returns parsed host previews without modifying any stored hosts.
func LoadUserSSHConfig() ([]SSHConfigHost, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("resolve home directory: %w", err)
	}
	cfgPath := filepath.Join(home, ".ssh", "config")
	info, err := os.Lstat(cfgPath)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("ssh config %s must be a regular non-symlink file", cfgPath)
	}
	raw, err := fsutil.ReadFileCapped(cfgPath, MaxSSHConfigBytes)
	if err != nil {
		return nil, err
	}
	return ParseSSHConfigText(string(raw)), nil
}
