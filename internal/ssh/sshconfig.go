package ssh

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/dev0hq/dev0/internal/fsutil"
	"github.com/dev0hq/dev0/internal/store"
)

const (
	// MaxSSHConfigBytes caps the total bytes read across ~/.ssh/config and its Includes.
	MaxSSHConfigBytes        = 1 << 20 // 1 MiB
	maxSSHConfigIncludeDepth = 2
	maxSSHConfigIncludeFiles = 32
)

// SSHConfigHost holds a read-only parsed host entry from OpenSSH config.
type SSHConfigHost struct {
	Alias        string `json:"alias"`
	HostName     string `json:"hostName"`
	User         string `json:"user,omitempty"`
	Port         int    `json:"port"`
	IdentityFile string `json:"identityFile,omitempty"`
	ProxyJump    string `json:"proxyJump,omitempty"`
	ProxyCommand string `json:"proxyCommand,omitempty"`
}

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

func splitSSHPatterns(val string) []string {
	var out []string
	var cur strings.Builder
	inQuote := false
	for i := 0; i < len(val); i++ {
		c := val[i]
		switch {
		case c == '"':
			inQuote = !inQuote
		case !inQuote && (c == ' ' || c == '\t'):
			if cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteByte(c)
		}
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

func hasPathTraversalSegment(p string) bool {
	cleaned := strings.ReplaceAll(p, `\`, "/")
	for _, seg := range strings.Split(cleaned, "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

func isWithinBaseDir(baseDir, candidate string) bool {
	rel, err := filepath.Rel(baseDir, candidate)
	if err != nil {
		return false
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return false
	}
	return true
}

func expandSSHHome(p, home string) string {
	if home != "" && (strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`)) {
		return filepath.Join(home, p[2:])
	}
	return p
}

// ParseSSHConfigText parses raw OpenSSH config text into read-only SSHConfigHost
// previews, skipping Match blocks and wildcard/negated Host patterns (*, ?, !).
// Include directives are ignored in raw-text mode because there is no root path.
func ParseSSHConfigText(raw string) []SSHConfigHost {
	home, _ := os.UserHomeDir()
	return parseSSHConfigTextWithIncludes(raw, home, nil)
}

func parseSSHConfigTextWithIncludes(raw, home string, onInclude func(pattern string) []SSHConfigHost) []SSHConfigHost {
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
		case "include":
			if onInclude == nil {
				continue
			}
			flush()
			for _, pat := range splitSSHPatterns(val) {
				if inc := onInclude(pat); len(inc) > 0 {
					out = append(out, inc...)
				}
			}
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
				idPath := expandSSHHome(strings.Trim(val, `"`), home)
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
		case "proxycommand":
			if !skip {
				cmdVal := strings.Trim(val, `"`)
				for i := range current {
					current[i].ProxyCommand = cmdVal
				}
			}
		}
	}
	flush()
	return out
}

type sshConfigLoader struct {
	home           string
	baseDir        string
	remainingBytes int64
	filesRead      int
	visited        map[string]bool
}

func (l *sshConfigLoader) readRegularFile(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("ssh config %s must be a regular non-symlink file", path)
	}
	if l.remainingBytes <= 0 {
		return nil, fmt.Errorf("ssh config exceeds total %d byte limit", MaxSSHConfigBytes)
	}
	raw, err := fsutil.ReadFileCapped(path, l.remainingBytes)
	if err != nil {
		return nil, err
	}
	l.remainingBytes -= int64(len(raw))
	return raw, nil
}

func (l *sshConfigLoader) parseFile(path string, depth int) ([]SSHConfigHost, error) {
	absPath, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	canonKey := filepath.Clean(absPath)
	if l.visited[canonKey] {
		return nil, nil
	}
	if l.filesRead >= maxSSHConfigIncludeFiles {
		return nil, nil
	}
	raw, err := l.readRegularFile(absPath)
	if err != nil {
		return nil, err
	}
	l.visited[canonKey] = true
	l.filesRead++
	defer delete(l.visited, canonKey)

	currentDir := filepath.Dir(absPath)
	return parseSSHConfigTextWithIncludes(string(raw), l.home, func(pattern string) []SSHConfigHost {
		if depth >= maxSSHConfigIncludeDepth || l.filesRead >= maxSSHConfigIncludeFiles || l.remainingBytes <= 0 {
			return nil
		}
		if hasPathTraversalSegment(pattern) {
			return nil
		}
		resolved := expandSSHHome(pattern, l.home)
		if !filepath.IsAbs(resolved) {
			resolved = filepath.Join(currentDir, resolved)
		}
		resolved = filepath.Clean(resolved)
		// Ensure glob directory stays strictly confined under baseDir (e.g. ~/.ssh).
		if !isWithinBaseDir(l.baseDir, resolved) {
			return nil
		}
		matches, gerr := filepath.Glob(resolved)
		if gerr != nil || len(matches) == 0 {
			return nil
		}
		sort.Strings(matches)
		var out []SSHConfigHost
		for _, match := range matches {
			if l.filesRead >= maxSSHConfigIncludeFiles || l.remainingBytes <= 0 {
				break
			}
			cleanMatch, aerr := filepath.Abs(match)
			if aerr != nil || !isWithinBaseDir(l.baseDir, cleanMatch) {
				continue
			}
			// Reject symlinks or directories; also check EvalSymlinks containment for parent dirs.
			if info, lerr := os.Lstat(cleanMatch); lerr != nil || !info.Mode().IsRegular() {
				continue
			}
			if evalMatch, eerr := filepath.EvalSymlinks(cleanMatch); eerr == nil {
				if evalBase, berr := filepath.EvalSymlinks(l.baseDir); berr == nil && !isWithinBaseDir(evalBase, evalMatch) {
					continue
				}
			}
			if hosts, perr := l.parseFile(cleanMatch, depth+1); perr == nil && len(hosts) > 0 {
				out = append(out, hosts...)
			}
		}
		return out
	}), nil
}

// ParseSSHConfigFile parses an OpenSSH config file (with bounded Include expansion
// confined to the config file's directory, cycle detection, and 1 MiB total cap).
func ParseSSHConfigFile(path string) ([]SSHConfigHost, error) {
	absPath, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	home, _ := os.UserHomeDir()
	loader := &sshConfigLoader{
		home:           home,
		baseDir:        filepath.Dir(absPath),
		remainingBytes: MaxSSHConfigBytes,
		visited:        make(map[string]bool),
	}
	return loader.parseFile(absPath, 0)
}

// LoadUserSSHConfig reads ~/.ssh/config as a regular non-symlink file capped at 1 MiB
// (with bounded Include expansion) and returns parsed host previews without modifying stored hosts.
func LoadUserSSHConfig() ([]SSHConfigHost, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("resolve home directory: %w", err)
	}
	cfgPath := filepath.Join(home, ".ssh", "config")
	return ParseSSHConfigFile(cfgPath)
}

// ResolveProxyJumpTarget extracts the immediate jump host alias/hostname from an OpenSSH
// ProxyJump specification (e.g. "user@bastion:2222,hop2" -> "bastion").
func ResolveProxyJumpTarget(proxyJump string) string {
	trimmed := strings.TrimSpace(proxyJump)
	if trimmed == "" || strings.EqualFold(trimmed, "none") {
		return ""
	}
	// OpenSSH ProxyJump supports comma-separated hops; resolve the first hop.
	if idx := strings.IndexByte(trimmed, ','); idx >= 0 {
		trimmed = strings.TrimSpace(trimmed[:idx])
	}
	if at := strings.LastIndexByte(trimmed, '@'); at >= 0 {
		trimmed = trimmed[at+1:]
	}
	// Handle bracketed IPv6 [::1]:2222 or host:port.
	if strings.HasPrefix(trimmed, "[") {
		if end := strings.IndexByte(trimmed, ']'); end > 1 {
			return strings.TrimSpace(trimmed[1:end])
		}
	}
	if colon := strings.LastIndexByte(trimmed, ':'); colon > 0 && strings.Count(trimmed, ":") == 1 {
		trimmed = trimmed[:colon]
	}
	return strings.TrimSpace(trimmed)
}

// ResolveProxyJumpHostID matches a ProxyJump spec against a case-insensitive map of
// host alias/label (or hostname) -> saved SSHHost ID.
func ResolveProxyJumpHostID(proxyJump string, labelToID map[string]string) string {
	target := ResolveProxyJumpTarget(proxyJump)
	if target == "" || len(labelToID) == 0 {
		return ""
	}
	return labelToID[strings.ToLower(target)]
}

// ToStoreSSHHost converts a parsed SSHConfigHost into a store.SSHHost candidate.
func ToStoreSSHHost(h SSHConfigHost) store.SSHHost {
	port := h.Port
	if port <= 0 {
		port = 22
	}
	host := h.HostName
	if host == "" {
		host = h.Alias
	}
	label := h.Alias
	if label == "" {
		label = host
	}
	authType := "agent"
	if h.IdentityFile != "" {
		authType = "key"
	}
	return store.SSHHost{
		Label:    label,
		Host:     host,
		Port:     port,
		Username: h.User,
		AuthType: authType,
		KeyPath:  h.IdentityFile,
		Env:      "staging",
	}
}

// ParseSSHConfig parses an OpenSSH config file into candidate store.SSHHost profiles,
// using the unified sshconfig parser with bounded Include expansion.
func ParseSSHConfig(path string) ([]store.SSHHost, error) {
	entries, err := ParseSSHConfigFile(path)
	if err != nil {
		return nil, err
	}
	out := make([]store.SSHHost, 0, len(entries))
	for _, e := range entries {
		out = append(out, ToStoreSSHHost(e))
	}
	return out, nil
}
