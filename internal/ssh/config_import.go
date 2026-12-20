package ssh

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/dev0hq/dev0/internal/fsutil"
	"github.com/dev0hq/dev0/internal/store"
)

func stripSSHComment(line string) string {
	inQuote := false
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case '"':
			inQuote = !inQuote
		case '#':
			if !inQuote {
				return strings.TrimSpace(line[:i])
			}
		}
	}
	return strings.TrimSpace(line)
}

// ParseSSHConfig parses an OpenSSH config file into candidate SSHHost profiles,
// skipping wildcard Host patterns and Match blocks.
func ParseSSHConfig(path string) ([]store.SSHHost, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("ssh config %s must be a regular non-symlink file", path)
	}
	raw, err := fsutil.ReadFileCapped(path, 256<<10)
	if err != nil {
		return nil, err
	}

	home, _ := os.UserHomeDir()
	expand := func(p string) string {
		if strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
			return filepath.Join(home, p[2:])
		}
		return p
	}

	var (
		out     []store.SSHHost
		current *store.SSHHost
		skip    bool
	)
	flush := func() {
		if current != nil && current.Host != "" && !skip {
			if current.Port <= 0 {
				current.Port = 22
			}
			if current.Label == "" {
				current.Label = current.Host
			}
			if current.AuthType == "" {
				if current.KeyPath != "" {
					current.AuthType = "key"
				} else {
					current.AuthType = "agent"
				}
			}
			if current.Env == "" {
				current.Env = "staging"
			}
			out = append(out, *current)
		}
		current = nil
		skip = false
	}

	for _, rawLine := range strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n") {
		line := stripSSHComment(strings.TrimSpace(rawLine))
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		key := strings.ToLower(fields[0])
		val := strings.Join(fields[1:], " ")
		switch key {
		case "match":
			flush()
			skip = true
		case "host":
			flush()
			alias := fields[1]
			if strings.ContainsAny(alias, "*?!") || len(fields) > 2 {
				skip = true
				continue
			}
			current = &store.SSHHost{
				Label: alias,
				Host:  alias,
				Port:  22,
			}
		case "hostname":
			if current != nil && !skip {
				current.Host = val
			}
		case "port":
			if current != nil && !skip {
				if p, err := strconv.Atoi(val); err == nil && p >= 1 && p <= 65535 {
					current.Port = p
				}
			}
		case "user":
			if current != nil && !skip {
				current.Username = val
			}
		case "identityfile":
			if current != nil && !skip && current.KeyPath == "" {
				current.KeyPath = expand(strings.Trim(val, `"`))
				current.AuthType = "key"
			}
		}
	}
	flush()
	return out, nil
}
