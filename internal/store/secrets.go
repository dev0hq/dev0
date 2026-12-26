package store

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/zalando/go-keyring"
)

const defaultKeyringService = "dev0"

// SecretStore isolates credentials (SSH passphrases, DB passwords, GitHub/GitLab PATs)
// away from SQLite and config.json.
type SecretStore interface {
	Set(key, secret string) error
	Get(key string) (string, error)
	Delete(key string) error
}

// KeyringStore stores secrets inside the OS keyring (Windows Credential Manager).
type KeyringStore struct {
	service string
}

// NewKeyringStore returns a SecretStore backed by Windows Credential Manager.
func NewKeyringStore(service string) *KeyringStore {
	if strings.TrimSpace(service) == "" {
		service = defaultKeyringService
	}
	return &KeyringStore{service: service}
}

func (k *KeyringStore) Set(key, secret string) error {
	if strings.TrimSpace(key) == "" {
		return errors.New("secret key cannot be empty")
	}
	return keyring.Set(k.service, key, secret)
}

func (k *KeyringStore) Get(key string) (string, error) {
	return keyring.Get(k.service, key)
}

func (k *KeyringStore) Delete(key string) error {
	return keyring.Delete(k.service, key)
}

// IsSecretNotFound reports whether err indicates a missing entry rather than a keyring failure.
func IsSecretNotFound(err error) bool {
	return errors.Is(err, keyring.ErrNotFound) || errors.Is(err, os.ErrNotExist)
}

// NewSecretRef generates an opaque non-secret reference ID suitable for storing in SQLite.
func NewSecretRef(prefix string) (string, error) {
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate secret ref: %w", err)
	}
	clean := strings.Trim(strings.ToLower(prefix), "-_")
	if clean == "" {
		clean = "sec"
	}
	return clean + "_" + hex.EncodeToString(buf), nil
}

type redactRule struct {
	re   *regexp.Regexp
	repl func(string) string
}

var (
	pemBlockRe = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----(?:.*?-----END [A-Z0-9 ]*PRIVATE KEY-----|.*)`)
	urlAuthRe  = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://[^/\s:@]*):([^/\s@]+)@`)
	authHdrRe  = regexp.MustCompile(`(?i)(\bAuthorization["']?\s*:\s*["']?(?:Bearer|Basic|Token|Api[-]?Key)\s+)[^\r\n"',;]+`)
	privTokRe  = regexp.MustCompile(`(?i)(\bPRIVATE-TOKEN["']?\s*:\s*["']?)[^\r\n"',;]+`)
	xAPIKeyRe  = regexp.MustCompile(`(?i)(\bX-Api-Key["']?\s*:\s*["']?)[^\r\n"',;]+`)
	cookieRe   = regexp.MustCompile(`(?i)(\bCookie["']?\s*:\s*["']?)[^\r\n"']+`)
	jsonKVRe   = regexp.MustCompile(`(?i)("(?:[a-z0-9_-]*(?:password|passwd|pwd|secret|token|api[_-]?key)|(?:[a-z0-9_-]*[_-])?pass|requirepass|masterauth|db_pass|private[_-]?key|authorization|private-token|(?:set-)?cookie)"\s*:\s*)"(?:\\.|[^"\\])*"`)
	quotedKVRe = regexp.MustCompile(`(?i)(\b(?:[a-z0-9_-]*(?:password|passwd|pwd|db_pass|secret|token|api[_-]?key)|(?:[a-z0-9_-]*[_-])?pass|requirepass|masterauth)\s*[:=]\s*)(?:"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*')`)
	plainKVRe  = regexp.MustCompile(`(?i)(\b(?:[a-z0-9_-]*(?:password|passwd|pwd|db_pass|secret|token|api[_-]?key)|(?:[a-z0-9_-]*[_-])?pass|requirepass|masterauth)\s*[:=]\s*)[^\s,;'"&]+`)
)

var secretRules = []redactRule{
	{re: pemBlockRe, repl: func(string) string { return "[REDACTED]" }},
	{re: regexp.MustCompile(`gh[pousr]_[A-Za-z0-9_]{20,}`), repl: func(string) string { return "[REDACTED]" }},
	{re: regexp.MustCompile(`github_pat_[A-Za-z0-9_]{20,}`), repl: func(string) string { return "[REDACTED]" }},
	{re: regexp.MustCompile(`glpat-[A-Za-z0-9\-_]{16,}`), repl: func(string) string { return "[REDACTED]" }},
	{re: regexp.MustCompile(`glrt-[A-Za-z0-9\-_]{16,}`), repl: func(string) string { return "[REDACTED]" }},
	{re: regexp.MustCompile(`gloas-[A-Za-z0-9\-_]{16,}`), repl: func(string) string { return "[REDACTED]" }},
	{re: regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`), repl: func(string) string { return "[REDACTED]" }},
	{re: regexp.MustCompile(`\bxox[baprs]-[A-Za-z0-9\-]{10,}`), repl: func(string) string { return "[REDACTED]" }},
	{re: regexp.MustCompile(`\b(?:sk|rk)_live_[A-Za-z0-9]{16,}`), repl: func(string) string { return "[REDACTED]" }},
	{re: regexp.MustCompile(`\bsk-ant-[A-Za-z0-9\-_]{10,}`), repl: func(string) string { return "[REDACTED]" }},
	{re: regexp.MustCompile(`\bsk-[A-Za-z0-9\-_]{20,}`), repl: func(string) string { return "[REDACTED]" }},
	{re: regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\b`), repl: func(string) string { return "[REDACTED]" }},
}

func eqFoldByte(b, lower byte) bool {
	if b >= 'A' && b <= 'Z' {
		b += 'a' - 'A'
	}
	return b == lower
}

func matchFoldAt(s string, i int, lower string) bool {
	if i+len(lower) > len(s) {
		return false
	}
	for j := 0; j < len(lower); j++ {
		if !eqFoldByte(s[i+j], lower[j]) {
			return false
		}
	}
	return true
}

func isWordByte(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_'
}

func hasSlackPrefixToken(s string) bool {
	// Matches \bxox[baprs]-[A-Za-z0-9\-]{10,} (minimum length 15).
	for i := 0; i+15 <= len(s); i++ {
		if s[i] == 'x' && s[i+1] == 'o' && s[i+2] == 'x' && s[i+4] == '-' {
			if i > 0 && isWordByte(s[i-1]) {
				continue
			}
			switch s[i+3] {
			case 'b', 'a', 'p', 'r', 's':
				return true
			}
		}
	}
	return false
}

func hasSKDashToken(s string) bool {
	// Matches \bsk-ant-[A-Za-z0-9\-_]{10,} (min 17) or \bsk-[A-Za-z0-9\-_]{20,} (min 23).
	for i := 0; i+17 <= len(s); i++ {
		if s[i] == 's' && s[i+1] == 'k' && s[i+2] == '-' {
			if i > 0 && isWordByte(s[i-1]) {
				continue
			}
			return true
		}
	}
	return false
}

func hasGHPrefixToken(s string) bool {
	// Matches gh[pousr]_[A-Za-z0-9_]{20,} (minimum length 24).
	for i := 0; i+24 <= len(s); i++ {
		if s[i] == 'g' && s[i+1] == 'h' && s[i+3] == '_' {
			switch s[i+2] {
			case 'p', 'o', 'u', 's', 'r':
				return true
			}
		}
	}
	return false
}

func hasSensitiveKeywordCI(s string, hasColon bool) bool {
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b >= 'A' && b <= 'Z' {
			b += 'a' - 'A'
		}
		switch b {
		case 'd':
			if matchFoldAt(s, i, "db_pass") {
				return true
			}
		case 'm':
			if matchFoldAt(s, i, "masterauth") {
				return true
			}
		case 'r':
			if matchFoldAt(s, i, "requirepass") {
				return true
			}
		case 'p':
			if matchFoldAt(s, i, "passw") || matchFoldAt(s, i, "pwd") {
				return true
			}
			if matchFoldAt(s, i, "pass") && (i == 0 || s[i-1] == '_' || s[i-1] == '-' || !isWordByte(s[i-1])) {
				return true
			}
			if hasColon && matchFoldAt(s, i, "private") {
				if i+10 <= len(s) {
					next := s[i+7]
					if next == '_' || next == '-' {
						if matchFoldAt(s, i+8, "key") || matchFoldAt(s, i+8, "token") {
							return true
						}
					} else if matchFoldAt(s, i+7, "key") {
						return true
					}
				}
			}
		case 's':
			if matchFoldAt(s, i, "secret") {
				return true
			}
		case 't':
			if matchFoldAt(s, i, "token") {
				return true
			}
		case 'a':
			if matchFoldAt(s, i, "api") {
				if i+6 <= len(s) {
					next := s[i+3]
					if next == '_' || next == '-' {
						if matchFoldAt(s, i+4, "key") {
							return true
						}
					} else if matchFoldAt(s, i+3, "key") {
						return true
					}
				}
			}
			if hasColon && matchFoldAt(s, i, "authorization") {
				return true
			}
		case 'c':
			if hasColon && matchFoldAt(s, i, "cookie") {
				return true
			}
		}
	}
	return false
}

// mayContainSecret is a zero-alloc conservative pre-filter for every regex in Redact.
// It returns false only when no rule can possibly match input.
func mayContainSecret(s string) bool {
	// Shortest possible match across all rules is 7 bytes ("token=x").
	if len(s) < 7 {
		return false
	}
	var hasColon, hasEq, hasAt, hasDash, hasUnder, hasFoldUnicode bool
	var dotCount int
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '.':
			dotCount++
		case ':':
			hasColon = true
		case '=':
			hasEq = true
		case '@':
			hasAt = true
		case '-':
			hasDash = true
		case '_':
			hasUnder = true
		case 'A':
			// \b(?:AKIA|ASIA)[0-9A-Z]{16}\b (minimum length 20).
			if i+20 <= len(s) && (s[i+1] == 'K' || s[i+1] == 'S') && s[i+2] == 'I' && s[i+3] == 'A' {
				ok := true
				for j := 4; j < 20; j++ {
					c := s[i+j]
					if (c < '0' || c > '9') && (c < 'A' || c > 'Z') {
						ok = false
						break
					}
				}
				if ok {
					return true
				}
			}
		case 0xC5:
			// UTF-8 Latin small letter long s (U+017F) folds with ASCII 's'/'S' under (?i).
			if i+1 < len(s) && s[i+1] == 0xBF {
				hasFoldUnicode = true
			}
		case 0xE2:
			// UTF-8 Kelvin sign (U+212A) folds with ASCII 'k'/'K' under (?i).
			if i+2 < len(s) && s[i+1] == 0x84 && s[i+2] == 0xAA {
				hasFoldUnicode = true
			}
		}
	}
	if hasDash {
		if strings.Contains(s, "-----BEGIN ") ||
			strings.Contains(s, "glpat-") ||
			strings.Contains(s, "glrt-") ||
			strings.Contains(s, "gloas-") ||
			hasSlackPrefixToken(s) ||
			hasSKDashToken(s) {
			return true
		}
	}
	if hasUnder {
		if strings.Contains(s, "github_pat_") ||
			strings.Contains(s, "sk_live_") ||
			strings.Contains(s, "rk_live_") ||
			hasGHPrefixToken(s) {
			return true
		}
	}
	if dotCount >= 2 && strings.Contains(s, "eyJ") {
		return true
	}
	if hasColon && hasAt && strings.Contains(s, "://") {
		return true
	}
	if hasColon || hasEq {
		if hasFoldUnicode {
			return true
		}
		return hasSensitiveKeywordCI(s, hasColon)
	}
	return false
}

// Redact scrubs common tokens, PATs, PEM private keys, URL credentials, auth headers, and key=value secrets.
func Redact(input string) string {
	if !mayContainSecret(input) {
		return input
	}
	out := input
	for _, r := range secretRules {
		out = r.re.ReplaceAllStringFunc(out, r.repl)
	}
	out = urlAuthRe.ReplaceAllString(out, "${1}:[REDACTED]@")
	out = jsonKVRe.ReplaceAllString(out, `${1}"[REDACTED]"`)
	out = authHdrRe.ReplaceAllString(out, "${1}[REDACTED]")
	out = privTokRe.ReplaceAllString(out, "${1}[REDACTED]")
	out = xAPIKeyRe.ReplaceAllString(out, "${1}[REDACTED]")
	out = cookieRe.ReplaceAllString(out, "${1}[REDACTED]")
	out = quotedKVRe.ReplaceAllString(out, "${1}[REDACTED]")
	out = plainKVRe.ReplaceAllString(out, "${1}[REDACTED]")
	return out
}
