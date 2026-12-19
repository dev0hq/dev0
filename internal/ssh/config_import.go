package ssh

import (
	"bufio"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/dev0hq/dev0/internal/store"
)

// ParseSSHConfig parses an OpenSSH config file into candidate SSHHost profiles,
// skipping wildcard Host patterns and Match blocks.
func ParseSSHConfig(path string) ([]store.SSHHost, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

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

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if idx := strings.IndexByte(line, '#'); idx > 0 {
			line = strings.TrimSpace(line[:idx])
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
		case "proxyjump":
			if current != nil && !skip && !strings.EqualFold(val, "none") {
				current.Folder = "jump:" + val
			}
		}
	}
	flush()
	return out, scanner.Err()
}
