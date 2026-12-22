package ssh

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	xssh "golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/dev0hq/dev0/internal/fsutil"
)

func (m *Manager) appendKnownHostsLineLocked(line string) error {
	if err := os.MkdirAll(filepath.Dir(m.knownHostsPath), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(m.knownHostsPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(line + "\n"); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func validateKnownHostsLine(line string) (string, error) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.ContainsAny(trimmed, "\r\n") {
		return "", errors.New("invalid known_hosts entry")
	}
	fields := strings.Fields(trimmed)
	if len(fields) < 3 {
		return "", errors.New("invalid known_hosts entry format")
	}
	if strings.HasPrefix(fields[0], "@") || strings.ContainsAny(fields[0], "*?!,") {
		return "", errors.New("known_hosts markers, wildcards, and multi-host entries are not allowed")
	}
	marker, hosts, _, _, rest, err := xssh.ParseKnownHosts([]byte(trimmed + "\n"))
	if err != nil {
		return "", fmt.Errorf("invalid known_hosts entry: %w", err)
	}
	if marker != "" || len(hosts) != 1 || len(strings.TrimSpace(string(rest))) != 0 {
		return "", errors.New("known_hosts entry must contain exactly one plain host key")
	}
	if strings.ContainsAny(hosts[0], "*?!,") {
		return "", errors.New("known_hosts entry must not contain wildcards or multiple hosts")
	}
	return trimmed, nil
}

func (m *Manager) recordPendingChallenge(line string) string {
	buf := make([]byte, 16)
	_, _ = rand.Read(buf)
	id := hex.EncodeToString(buf)
	now := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.pendingChallenges == nil {
		m.pendingChallenges = make(map[string]pendingChallenge)
	}
	for k, c := range m.pendingChallenges {
		if !now.Before(c.expiresAt) {
			delete(m.pendingChallenges, k)
		}
	}
	for len(m.pendingChallenges) >= maxPendingChallenges {
		var oldestKey string
		var oldestTime time.Time
		first := true
		for k, c := range m.pendingChallenges {
			if first || c.createdAt.Before(oldestTime) {
				oldestKey = k
				oldestTime = c.createdAt
				first = false
			}
		}
		if oldestKey == "" {
			break
		}
		delete(m.pendingChallenges, oldestKey)
	}
	m.pendingChallenges[id] = pendingChallenge{
		line:      line,
		createdAt: now,
		expiresAt: now.Add(pendingChallengeTTL),
	}
	return id
}

// TrustHostChallenge consumes a pending server-generated host key challenge and trusts its known_hosts line.
func (m *Manager) TrustHostChallenge(challengeID string) error {
	id := strings.TrimSpace(challengeID)
	if id == "" {
		return errors.New("host key challenge id required")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	ch, ok := m.pendingChallenges[id]
	if !ok {
		return errors.New("host key challenge not found or already used")
	}
	delete(m.pendingChallenges, id)
	if !time.Now().Before(ch.expiresAt) {
		return errors.New("host key challenge expired")
	}
	return m.appendKnownHostsLineLocked(ch.line)
}

// ReadKnownHosts returns the contents of known_hosts under the manager lock.
func (m *Manager) ReadKnownHosts() (string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	data, err := fsutil.ReadFileCapped(m.knownHostsPath, 2<<20)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// RemoveKnownHostLine removes a single exact entry line from known_hosts under the manager lock.
func (m *Manager) RemoveKnownHostLine(targetLine string) (string, error) {
	want := strings.TrimSpace(targetLine)
	if want == "" {
		return "", errors.New("known_hosts entry required")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	data, err := fsutil.ReadFileCapped(m.knownHostsPath, 2<<20)
	if err != nil {
		return "", err
	}
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	kept := make([]string, 0, len(lines))
	removed := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if !removed && trimmed == want {
			removed = true
			continue
		}
		kept = append(kept, line)
	}
	if !removed {
		return string(data), errors.New("entry not found in known_hosts")
	}
	out := ""
	if len(kept) > 0 {
		out = strings.Join(kept, "\n") + "\n"
	}
	if err := fsutil.WriteAtomicTemp(filepath.Dir(m.knownHostsPath), "known_hosts-*.tmp", m.knownHostsPath, []byte(out), 0o600); err != nil {
		return "", err
	}
	return out, nil
}

// TrustKnownHostsLine validates and appends a single known_hosts line previously returned via ErrHostKeyUnknown.
func (m *Manager) TrustKnownHostsLine(line string) error {
	trimmed, err := validateKnownHostsLine(line)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.appendKnownHostsLineLocked(trimmed)
}

// LookupKnownHostFingerprint returns the SHA-256 fingerprint (SHA256:...) for host:port from knownHostsPath.
// Recognizes standard and FIDO2 (sk-*) public keys. Returns ("", nil) when the host is not yet pinned.
func LookupKnownHostFingerprint(knownHostsPath, host string, port int) (string, error) {
	cleanHost := strings.TrimSpace(host)
	if cleanHost == "" {
		return "", nil
	}
	if port <= 0 {
		port = 22
	}
	data, err := fsutil.ReadFileCapped(knownHostsPath, 2<<20)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		return "", err
	}
	wantNorm := knownhosts.Normalize(net.JoinHostPort(cleanHost, strconv.Itoa(port)))
	wantBare := strings.ToLower(cleanHost)
	rest := data
	for len(rest) > 0 {
		marker, hosts, pubKey, _, next, perr := xssh.ParseKnownHosts(rest)
		if perr != nil {
			// Skip malformed or comment lines safely by advancing past the current line.
			idx := strings.IndexByte(string(rest), '\n')
			if idx < 0 {
				break
			}
			rest = rest[idx+1:]
			continue
		}
		rest = next
		if marker == "revoked" || pubKey == nil {
			continue
		}
		for _, entryHost := range hosts {
			eh := strings.ToLower(strings.TrimSpace(entryHost))
			if eh == strings.ToLower(wantNorm) || (port == 22 && eh == wantBare) {
				return xssh.FingerprintSHA256(pubKey), nil
			}
		}
	}
	return "", nil
}

// HostFingerprint returns the pinned known_hosts SHA-256 fingerprint for host:port under the manager lock.
func (m *Manager) HostFingerprint(host string, port int) (string, error) {
	m.mu.RLock()
	path := m.knownHostsPath
	m.mu.RUnlock()
	return LookupKnownHostFingerprint(path, host, port)
}

func (m *Manager) hostKeyCallback() xssh.HostKeyCallback {
	return func(hostname string, remote net.Addr, key xssh.PublicKey) error {
		m.mu.RLock()
		_, statErr := os.Stat(m.knownHostsPath)
		var (
			cb  xssh.HostKeyCallback
			err error
		)
		if statErr == nil {
			cb, err = knownhosts.New(m.knownHostsPath)
		}
		m.mu.RUnlock()

		if errors.Is(statErr, os.ErrNotExist) {
			line := knownhosts.Line([]string{knownhosts.Normalize(hostname)}, key)
			return &ErrHostKeyUnknown{
				Host:        hostname,
				KeyType:     key.Type(),
				Fingerprint: xssh.FingerprintSHA256(key),
				Authorized:  line,
				ChallengeID: m.recordPendingChallenge(line),
			}
		}
		if statErr != nil {
			return fmt.Errorf("stat known_hosts: %w", statErr)
		}
		if err != nil {
			return fmt.Errorf("load known_hosts: %w", err)
		}
		err = cb(hostname, remote, key)
		if err == nil {
			return nil
		}
		var keyErr *knownhosts.KeyError
		if errors.As(err, &keyErr) && len(keyErr.Want) == 0 {
			line := knownhosts.Line([]string{knownhosts.Normalize(hostname)}, key)
			return &ErrHostKeyUnknown{
				Host:        hostname,
				KeyType:     key.Type(),
				Fingerprint: xssh.FingerprintSHA256(key),
				Authorized:  line,
				ChallengeID: m.recordPendingChallenge(line),
			}
		}
		return fmt.Errorf("HOST KEY CHANGED for %s (got %s): refusing connection", hostname, xssh.FingerprintSHA256(key))
	}
}
