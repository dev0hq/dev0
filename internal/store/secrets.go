package store

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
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
	urlAuthRe  = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://[^/\s:@]+):([^/\s@]+)@`)
	authHdrRe  = regexp.MustCompile(`(?i)(\bAuthorization["']?\s*:\s*["']?(?:Bearer|Basic)\s+)[^\r\n"',;]+`)
	privTokRe  = regexp.MustCompile(`(?i)(\bPRIVATE-TOKEN["']?\s*:\s*["']?)[^\r\n"',;]+`)
	cookieRe   = regexp.MustCompile(`(?i)(\bCookie["']?\s*:\s*)[^\r\n"']+`)
	jsonKVRe   = regexp.MustCompile(`(?i)("(?:password|passwd|secret|token|api[_-]?key|access[_-]?token|refresh[_-]?token|client[_-]?secret|private[_-]?key|authorization|private-token|cookie)"\s*:\s*)"(?:\\.|[^"\\])*"`)
	quotedKVRe = regexp.MustCompile(`(?i)(\b(?:password|passwd|secret|token|api[_-]?key|access[_-]?token|refresh[_-]?token|client[_-]?secret)\s*[:=]\s*)(?:"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*')`)
	plainKVRe  = regexp.MustCompile(`(?i)(\b(?:password|passwd|secret|token|api[_-]?key|access[_-]?token|refresh[_-]?token|client[_-]?secret)\s*[:=]\s*)[^\s,;'"&]+`)
)

var secretRules = []redactRule{
	{re: pemBlockRe, repl: func(string) string { return "[REDACTED]" }},
	{re: regexp.MustCompile(`gh[pousr]_[A-Za-z0-9_]{20,}`), repl: func(string) string { return "[REDACTED]" }},
	{re: regexp.MustCompile(`github_pat_[A-Za-z0-9_]{20,}`), repl: func(string) string { return "[REDACTED]" }},
	{re: regexp.MustCompile(`glpat-[A-Za-z0-9\-_]{16,}`), repl: func(string) string { return "[REDACTED]" }},
	{re: regexp.MustCompile(`glrt-[A-Za-z0-9\-_]{16,}`), repl: func(string) string { return "[REDACTED]" }},
	{re: regexp.MustCompile(`gloas-[A-Za-z0-9\-_]{16,}`), repl: func(string) string { return "[REDACTED]" }},
	{re: regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`), repl: func(string) string { return "[REDACTED]" }},
}

// Redact scrubs common tokens, PATs, PEM private keys, URL credentials, auth headers, and key=value secrets.
func Redact(input string) string {
	out := input
	for _, r := range secretRules {
		out = r.re.ReplaceAllStringFunc(out, r.repl)
	}
	out = urlAuthRe.ReplaceAllString(out, "${1}:[REDACTED]@")
	out = jsonKVRe.ReplaceAllString(out, `${1}"[REDACTED]"`)
	out = authHdrRe.ReplaceAllString(out, "${1}[REDACTED]")
	out = privTokRe.ReplaceAllString(out, "${1}[REDACTED]")
	out = cookieRe.ReplaceAllString(out, "${1}[REDACTED]")
	out = quotedKVRe.ReplaceAllString(out, "${1}[REDACTED]")
	out = plainKVRe.ReplaceAllString(out, "${1}[REDACTED]")
	return out
}
