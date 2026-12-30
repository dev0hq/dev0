package plugins

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	// EnvPluginSessionToken is the environment variable name used to pass a short-lived,
	// capability-scoped session token to a supervised plugin process (zero ambient keyring access).
	// #nosec G101 -- environment variable name, not a credential.
	EnvPluginSessionToken = "DEV0_PLUGIN_SESSION_TOKEN"

	// DefaultSessionTokenTTL is the default lifetime for a plugin session token.
	DefaultSessionTokenTTL = 5 * time.Minute
	// MaxSessionTokenTTL is the hard upper bound on a plugin session token lifetime.
	MaxSessionTokenTTL = 15 * time.Minute

	sessionTokenPrefix = "d0pt1."
)

var (
	// ErrSessionTokenInvalid indicates a malformed or tampered plugin session token.
	ErrSessionTokenInvalid = errors.New("invalid plugin session token")
	// ErrSessionTokenExpired indicates a plugin session token is past its expiry timestamp.
	ErrSessionTokenExpired = errors.New("plugin session token expired")
	// ErrSessionTokenRevoked indicates a plugin session token has been revoked.
	ErrSessionTokenRevoked = errors.New("plugin session token revoked")
	// ErrSessionTokenPluginMismatch indicates the token belongs to a different plugin ID.
	ErrSessionTokenPluginMismatch = errors.New("plugin session token does not match plugin id")
	// ErrSessionTokenCapabilityDenied indicates the token does not grant the requested capability.
	ErrSessionTokenCapabilityDenied = errors.New("plugin session token does not grant required capability")
)

// SessionToken captures the signed claims of a short-lived, capability-scoped plugin token.
type SessionToken struct {
	TokenID      string   `json:"tid"`
	PluginID     string   `json:"pid"`
	Capabilities []string `json:"caps"`
	IssuedAt     int64    `json:"iat"`
	ExpiresAt    int64    `json:"exp"`
	Nonce        string   `json:"nonce"`
}

// SessionTokenInfo exposes non-secret metadata about a plugin's active or revoked session token.
// Raw token strings and nonces are intentionally excluded.
type SessionTokenInfo struct {
	TokenID      string   `json:"tokenId"`
	IssuedAt     string   `json:"issuedAt"`
	ExpiresAt    string   `json:"expiresAt"`
	Capabilities []string `json:"capabilities,omitempty"`
	Revoked      bool     `json:"revoked"`
	TTLSeconds   int64    `json:"ttlSeconds"`
}

// SessionTokenManager issues, verifies, and revokes ephemeral HMAC-SHA256 plugin session tokens
// using an in-memory CSPRNG secret. It never reads or writes the OS keyring or disk.
type SessionTokenManager struct {
	key        [32]byte
	defaultTTL time.Duration
	maxTTL     time.Duration
	nowFn      func() time.Time

	mu      sync.Mutex
	revoked map[string]int64            // tokenID -> expiresAt Unix seconds
	byPlug  map[string]map[string]int64 // pluginID -> tokenID -> expiresAt
}

// NewSessionTokenManager creates a token manager backed by a fresh CSPRNG ephemeral key.
func NewSessionTokenManager(defaultTTL, maxTTL time.Duration) (*SessionTokenManager, error) {
	if maxTTL <= 0 || maxTTL > MaxSessionTokenTTL {
		maxTTL = MaxSessionTokenTTL
	}
	if defaultTTL <= 0 || defaultTTL > maxTTL {
		defaultTTL = min(DefaultSessionTokenTTL, maxTTL)
	}
	var key [32]byte
	if _, err := rand.Read(key[:]); err != nil {
		return nil, fmt.Errorf("generate ephemeral session token key: %w", err)
	}
	return &SessionTokenManager{
		key:        key,
		defaultTTL: defaultTTL,
		maxTTL:     maxTTL,
		nowFn:      time.Now,
		revoked:    make(map[string]int64),
		byPlug:     make(map[string]map[string]int64),
	}, nil
}

// Issue mints a short-lived, capability-scoped session token bound exclusively to pluginID.
func (m *SessionTokenManager) Issue(pluginID string, caps []string, ttl time.Duration) (string, SessionToken, error) {
	if m == nil {
		return "", SessionToken{}, errors.New("session token manager is nil")
	}
	if err := ValidateID(pluginID); err != nil {
		return "", SessionToken{}, err
	}
	dedup := make([]string, 0, len(caps))
	seen := make(map[string]struct{}, len(caps))
	for _, c := range caps {
		if _, ok := allowedCapabilities[c]; !ok {
			return "", SessionToken{}, fmt.Errorf("plugin %q requested disallowed capability %q for session token", pluginID, c)
		}
		if _, dup := seen[c]; dup {
			continue
		}
		seen[c] = struct{}{}
		dedup = append(dedup, c)
	}
	sort.Strings(dedup)

	if ttl <= 0 {
		ttl = m.defaultTTL
	}
	if ttl > m.maxTTL {
		ttl = m.maxTTL
	}

	var tidBytes [16]byte
	var nonceBytes [16]byte
	if _, err := rand.Read(tidBytes[:]); err != nil {
		return "", SessionToken{}, fmt.Errorf("generate token id: %w", err)
	}
	if _, err := rand.Read(nonceBytes[:]); err != nil {
		return "", SessionToken{}, fmt.Errorf("generate token nonce: %w", err)
	}

	now := m.nowFn().UTC()
	claims := SessionToken{
		TokenID:      hex.EncodeToString(tidBytes[:]),
		PluginID:     pluginID,
		Capabilities: dedup,
		IssuedAt:     now.Unix(),
		ExpiresAt:    now.Add(ttl).Unix(),
		Nonce:        hex.EncodeToString(nonceBytes[:]),
	}
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", SessionToken{}, fmt.Errorf("marshal session token claims: %w", err)
	}
	payloadB64 := base64.RawURLEncoding.EncodeToString(payload)
	sig := m.signPayload(payloadB64)
	encoded := sessionTokenPrefix + payloadB64 + "." + base64.RawURLEncoding.EncodeToString(sig)

	m.mu.Lock()
	m.pruneExpiredLocked(now.Unix())
	if m.byPlug[pluginID] == nil {
		m.byPlug[pluginID] = make(map[string]int64)
	}
	m.byPlug[pluginID][claims.TokenID] = claims.ExpiresAt
	m.mu.Unlock()

	return encoded, claims, nil
}

// Verify checks token authenticity, expiry, revocation, plugin binding, and optional requiredCap.
func (m *SessionTokenManager) Verify(encodedToken, expectedPluginID, requiredCap string) (SessionToken, error) {
	if m == nil {
		return SessionToken{}, ErrSessionTokenInvalid
	}
	if !strings.HasPrefix(encodedToken, sessionTokenPrefix) {
		return SessionToken{}, ErrSessionTokenInvalid
	}
	rest := strings.TrimPrefix(encodedToken, sessionTokenPrefix)
	payloadB64, sigB64, ok := strings.Cut(rest, ".")
	if !ok || payloadB64 == "" || sigB64 == "" || strings.Contains(sigB64, ".") {
		return SessionToken{}, ErrSessionTokenInvalid
	}
	gotSig, err := base64.RawURLEncoding.DecodeString(sigB64)
	if err != nil {
		return SessionToken{}, ErrSessionTokenInvalid
	}
	wantSig := m.signPayload(payloadB64)
	if !hmac.Equal(gotSig, wantSig) {
		return SessionToken{}, ErrSessionTokenInvalid
	}
	rawClaims, err := base64.RawURLEncoding.DecodeString(payloadB64)
	if err != nil {
		return SessionToken{}, ErrSessionTokenInvalid
	}
	var claims SessionToken
	if err := json.Unmarshal(rawClaims, &claims); err != nil {
		return SessionToken{}, ErrSessionTokenInvalid
	}
	nowUnix := m.nowFn().UTC().Unix()
	if claims.TokenID == "" || claims.ExpiresAt <= nowUnix {
		return SessionToken{}, ErrSessionTokenExpired
	}
	m.mu.Lock()
	_, isRevoked := m.revoked[claims.TokenID]
	m.mu.Unlock()
	if isRevoked {
		return SessionToken{}, ErrSessionTokenRevoked
	}
	if expectedPluginID != "" && claims.PluginID != expectedPluginID {
		return SessionToken{}, ErrSessionTokenPluginMismatch
	}
	if requiredCap != "" && !slices.Contains(claims.Capabilities, requiredCap) {
		return SessionToken{}, fmt.Errorf("%w: %s", ErrSessionTokenCapabilityDenied, requiredCap)
	}
	return claims, nil
}

// Revoke immediately invalidates a single token ID until it naturally expires.
func (m *SessionTokenManager) Revoke(tokenID string) {
	if m == nil || strings.TrimSpace(tokenID) == "" {
		return
	}
	nowUnix := m.nowFn().UTC().Unix()
	m.mu.Lock()
	m.pruneExpiredLocked(nowUnix)
	m.revoked[tokenID] = nowUnix + int64(m.maxTTL/time.Second) + 60
	m.mu.Unlock()
}

// RevokePlugin invalidates every active session token previously issued to pluginID.
func (m *SessionTokenManager) RevokePlugin(pluginID string) {
	if m == nil || strings.TrimSpace(pluginID) == "" {
		return
	}
	nowUnix := m.nowFn().UTC().Unix()
	m.mu.Lock()
	m.pruneExpiredLocked(nowUnix)
	for tid, exp := range m.byPlug[pluginID] {
		m.revoked[tid] = exp
	}
	delete(m.byPlug, pluginID)
	m.mu.Unlock()
}

func (m *SessionTokenManager) signPayload(payloadB64 string) []byte {
	mac := hmac.New(sha256.New, m.key[:])
	_, _ = mac.Write([]byte(sessionTokenPrefix + payloadB64))
	return mac.Sum(nil)
}

func (m *SessionTokenManager) pruneExpiredLocked(nowUnix int64) {
	for tid, exp := range m.revoked {
		if exp <= nowUnix {
			delete(m.revoked, tid)
		}
	}
	for pid, tokens := range m.byPlug {
		for tid, exp := range tokens {
			if exp <= nowUnix {
				delete(tokens, tid)
			}
		}
		if len(tokens) == 0 {
			delete(m.byPlug, pid)
		}
	}
}
