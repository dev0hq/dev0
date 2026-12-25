package vhosts

import (
	"fmt"
	"strings"
)

// EnvRewriteOptions specifies the targeted .env keys to update atomically for a worktree stack.
// Empty fields are left untouched.
type EnvRewriteOptions struct {
	AppURL      string
	DBDatabase  string
	RedisPrefix string
}

// Validate checks that rewrite values do not contain control characters or newlines.
func (o EnvRewriteOptions) Validate() error {
	check := func(name, val string) error {
		for _, r := range val {
			if r < 0x20 || r == 0x7f {
				return fmt.Errorf("invalid %s value: contains control character", name)
			}
		}
		return nil
	}
	if err := check("APP_URL", o.AppURL); err != nil {
		return err
	}
	if err := check("DB_DATABASE", o.DBDatabase); err != nil {
		return err
	}
	if err := check("REDIS_PREFIX", o.RedisPrefix); err != nil {
		return err
	}
	return nil
}

func (o EnvRewriteOptions) updates() map[string]string {
	m := make(map[string]string, 3)
	if o.AppURL != "" {
		m["APP_URL"] = o.AppURL
	}
	if o.DBDatabase != "" {
		m["DB_DATABASE"] = o.DBDatabase
	}
	if o.RedisPrefix != "" {
		m["REDIS_PREFIX"] = o.RedisPrefix
	}
	return m
}

func formatEnvValue(val string) string {
	if strings.ContainsAny(val, " \t#\"'") {
		esc := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
		return `"` + esc.Replace(val) + `"`
	}
	return val
}

// ApplyEnvRewrite updates APP_URL, DB_DATABASE, and optional REDIS_PREFIX in content
// while preserving comments, blank lines, unrelated keys, key order, and line endings.
func ApplyEnvRewrite(content string, opts EnvRewriteOptions) (string, error) {
	if err := opts.Validate(); err != nil {
		return "", err
	}
	updates := opts.updates()
	if len(updates) == 0 {
		return content, nil
	}

	lineEnding := "\n"
	if strings.Contains(content, "\r\n") {
		lineEnding = "\r\n"
	}
	hadTrailingNL := strings.HasSuffix(content, "\n")

	var lines []string
	if content != "" {
		normalized := strings.ReplaceAll(content, "\r\n", "\n")
		normalized = strings.TrimSuffix(normalized, "\n")
		lines = strings.Split(normalized, "\n")
	}

	// Deterministic append order when keys are missing.
	keyOrder := []string{"APP_URL", "DB_DATABASE", "REDIS_PREFIX"}
	seen := make(map[string]bool, len(updates))

	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		prefix := ""
		rest := line
		if strings.HasPrefix(trimmed, "export ") {
			idx := strings.Index(line, "export ")
			prefix = line[:idx+len("export ")]
			rest = line[idx+len("export "):]
		}
		eq := strings.IndexByte(rest, '=')
		if eq <= 0 {
			continue
		}
		rawKey := rest[:eq]
		key := strings.TrimSpace(rawKey)
		newVal, ok := updates[key]
		if !ok {
			continue
		}
		leadingWS := ""
		if !strings.HasPrefix(rawKey, key) {
			trimmedLeft := strings.TrimLeft(rawKey, " \t")
			leadingWS = rawKey[:len(rawKey)-len(trimmedLeft)]
		}
		lines[i] = prefix + leadingWS + key + "=" + formatEnvValue(newVal)
		seen[key] = true
	}

	for _, key := range keyOrder {
		val, ok := updates[key]
		if !ok || seen[key] {
			continue
		}
		lines = append(lines, key+"="+formatEnvValue(val))
	}

	out := strings.Join(lines, lineEnding)
	if hadTrailingNL || len(lines) > 0 {
		out += lineEnding
	}
	return out, nil
}

// RewriteEnv atomically rewrites APP_URL, DB_DATABASE, and optional REDIS_PREFIX in
// <projectDir>/.env using fsutil.WriteAtomicTemp with a 0600 timestamped backup
// (via fsutil.UniqueBackupPath) when overwriting an existing file.
func RewriteEnv(projectDir string, opts EnvRewriteOptions) (string, error) {
	if err := opts.Validate(); err != nil {
		return "", err
	}
	if len(opts.updates()) == 0 {
		return "", nil
	}
	current, err := ReadEnv(projectDir)
	if err != nil {
		return "", err
	}
	next, err := ApplyEnvRewrite(current, opts)
	if err != nil {
		return "", err
	}
	return WriteEnv(projectDir, next)
}
