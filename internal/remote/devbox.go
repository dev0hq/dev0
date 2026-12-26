package remote

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	// DevboxSchemaVersion is the current canonical Devbox schema version (v5 includes canonical env in trust hash).
	DevboxSchemaVersion = 5

	SupervisorSystemd       = "systemd"
	SupervisorSupervisord   = "supervisord"
	SupervisorDockerCompose = "docker-compose"
	SupervisorPM2           = "pm2"

	maxDevboxIDLen    = 64
	maxDevboxNameLen  = 128
	maxHostLen        = 253
	maxUserLen        = 64
	maxSSHHostIDLen   = 128
	maxFingerprintLen = 128
)

var (
	devboxIDRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)
	hostNameRe = regexp.MustCompile(`^[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?(?:\.[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?)*$`)
	sshUserRe  = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)
	envNameRe  = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,31}$`)
)

// Devbox describes a declarative remote SSH development environment (v4 canonical schema).
// Credentials (passwords, private keys, tokens) are never stored on Devbox.
type Devbox struct {
	SchemaVersion      int          `json:"schemaVersion,omitempty"`
	ID                 string       `json:"id"`
	Name               string       `json:"name"`
	Host               string       `json:"host"`
	Port               int          `json:"port"`
	User               string       `json:"user"`
	Env                string       `json:"env,omitempty"`
	Supervisor         string       `json:"supervisor"`
	SSHHostID          string       `json:"sshHostId,omitempty"`
	SSHHostFingerprint string       `json:"sshHostFingerprint,omitempty"`
	Services           []string     `json:"services"`
	Tunnels            []TunnelSpec `json:"tunnels"`
	UpdatedAt          string       `json:"updatedAt,omitempty"`
}

// TrustRecord persists user approval for a devbox ID pinned to an exact spec SHA-256.
type TrustRecord struct {
	ID         string `json:"id"`
	SpecSHA256 string `json:"specSha256"`
	ApprovedAt string `json:"approvedAt"`
}

// TrustStatus reports whether a devbox currently passes fail-closed trust verification.
type TrustStatus struct {
	ID             string `json:"id"`
	Trusted        bool   `json:"trusted"`
	Reason         string `json:"reason,omitempty"`
	CurrentSHA256  string `json:"currentSha256,omitempty"`
	ApprovedSHA256 string `json:"approvedSha256,omitempty"`
	ApprovedAt     string `json:"approvedAt,omitempty"`
}

// TrustBackend stores and retrieves TrustRecord entries keyed by devbox ID.
type TrustBackend interface {
	Get(id string) (TrustRecord, bool, error)
	Put(rec TrustRecord) error
	Delete(id string) error
}

// TrustStore validates devboxes against pinned SHA-256 hashes of their canonical spec.
// Verification is strictly fail-closed: any missing record, backend error, validation
// error, or hash drift invalidates trust.
type TrustStore struct {
	backend TrustBackend
}

// NewTrustStore constructs a TrustStore backed by backend. A nil backend fails closed.
func NewTrustStore(backend TrustBackend) *TrustStore {
	return &TrustStore{backend: backend}
}

// HasControlChars reports whether s contains ASCII control characters (0x00-0x1F or 0x7F).
func HasControlChars(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

// NormalizeSupervisor trims and lowercases a supervisor name.
func NormalizeSupervisor(sup string) string {
	return strings.ToLower(strings.TrimSpace(sup))
}

// ValidateSupervisor ensures sup is a supported remote process supervisor.
func ValidateSupervisor(sup string) (string, error) {
	norm := NormalizeSupervisor(sup)
	switch norm {
	case SupervisorSystemd, SupervisorSupervisord, SupervisorDockerCompose, SupervisorPM2:
		return norm, nil
	default:
		return "", fmt.Errorf("unsupported supervisor %q (use %q, %q, %q, or %q)", sup, SupervisorSystemd, SupervisorSupervisord, SupervisorDockerCompose, SupervisorPM2)
	}
}

// ValidateHost ensures host is a valid IP literal or RFC 1123 hostname without control chars.
func ValidateHost(host string) (string, error) {
	if HasControlChars(host) {
		return "", errors.New("host contains control characters")
	}
	h := strings.TrimSpace(host)
	if h == "" {
		return "", errors.New("host is required")
	}
	if len(h) > maxHostLen {
		return "", fmt.Errorf("host exceeds %d characters", maxHostLen)
	}
	if strings.HasPrefix(h, "-") {
		return "", errors.New("host cannot start with '-'")
	}
	if strings.ContainsAny(h, " \t\r\n/\\:@?#'\"`;|&$()") {
		return "", fmt.Errorf("host %q contains invalid characters", h)
	}
	bare := strings.TrimPrefix(strings.TrimSuffix(h, "]"), "[")
	if ip := net.ParseIP(bare); ip != nil {
		return strings.ToLower(ip.String()), nil
	}
	if !hostNameRe.MatchString(h) {
		return "", fmt.Errorf("invalid hostname %q", h)
	}
	return strings.ToLower(h), nil
}

// ValidatePort verifies port is within TCP port range 1..65535.
func ValidatePort(port int) error {
	if port < 1 || port > 65535 {
		return fmt.Errorf("port %d out of range (1-65535)", port)
	}
	return nil
}

// ValidateUser verifies an SSH username contains only safe identifier characters.
func ValidateUser(user string) (string, error) {
	if HasControlChars(user) {
		return "", errors.New("user contains control characters")
	}
	u := strings.TrimSpace(user)
	if u == "" {
		return "", errors.New("user is required")
	}
	if len(u) > maxUserLen {
		return "", fmt.Errorf("user exceeds %d characters", maxUserLen)
	}
	if !sshUserRe.MatchString(u) {
		return "", fmt.Errorf("invalid SSH user %q", u)
	}
	return u, nil
}

// NormalizeDevbox validates and normalizes all fields on d.
func NormalizeDevbox(d Devbox) (Devbox, error) {
	if HasControlChars(d.ID) || HasControlChars(d.Name) || HasControlChars(d.Env) || HasControlChars(d.SSHHostID) || HasControlChars(d.SSHHostFingerprint) {
		return Devbox{}, errors.New("devbox metadata contains control characters")
	}
	if d.SchemaVersion <= 0 {
		d.SchemaVersion = DevboxSchemaVersion
	}
	d.ID = strings.TrimSpace(d.ID)
	if d.ID == "" {
		return Devbox{}, errors.New("devbox id is required")
	}
	if len(d.ID) > maxDevboxIDLen || !devboxIDRe.MatchString(d.ID) {
		return Devbox{}, fmt.Errorf("invalid devbox id %q", d.ID)
	}
	d.Name = strings.TrimSpace(d.Name)
	if d.Name == "" {
		d.Name = d.ID
	}
	if len(d.Name) > maxDevboxNameLen {
		return Devbox{}, fmt.Errorf("devbox name exceeds %d characters", maxDevboxNameLen)
	}
	host, err := ValidateHost(d.Host)
	if err != nil {
		return Devbox{}, err
	}
	d.Host = host

	if err := ValidatePort(d.Port); err != nil {
		return Devbox{}, fmt.Errorf("SSH %w", err)
	}
	user, err := ValidateUser(d.User)
	if err != nil {
		return Devbox{}, err
	}
	d.User = user

	d.Env = strings.ToLower(strings.TrimSpace(d.Env))
	if d.Env == "" {
		d.Env = "dev"
	}
	if !envNameRe.MatchString(d.Env) {
		return Devbox{}, fmt.Errorf("invalid environment name %q", d.Env)
	}

	sup, err := ValidateSupervisor(d.Supervisor)
	if err != nil {
		return Devbox{}, err
	}
	d.Supervisor = sup

	d.SSHHostID = strings.TrimSpace(d.SSHHostID)
	if len(d.SSHHostID) > maxSSHHostIDLen || strings.ContainsAny(d.SSHHostID, " \t") {
		return Devbox{}, fmt.Errorf("invalid sshHostId %q", d.SSHHostID)
	}
	d.SSHHostFingerprint = strings.TrimSpace(d.SSHHostFingerprint)
	if len(d.SSHHostFingerprint) > maxFingerprintLen || strings.ContainsAny(d.SSHHostFingerprint, " \t") {
		return Devbox{}, fmt.Errorf("invalid sshHostFingerprint %q", d.SSHHostFingerprint)
	}

	seenSvc := make(map[string]struct{}, len(d.Services))
	normSvc := make([]string, 0, len(d.Services))
	for _, raw := range d.Services {
		unit, serr := ValidateServiceName(raw)
		if serr != nil {
			return Devbox{}, serr
		}
		if _, dup := seenSvc[unit]; dup {
			continue
		}
		seenSvc[unit] = struct{}{}
		normSvc = append(normSvc, unit)
	}
	sort.Strings(normSvc)
	d.Services = normSvc

	normTunnels := make([]TunnelSpec, 0, len(d.Tunnels))
	for _, raw := range d.Tunnels {
		t, terr := NormalizeTunnelSpec(raw)
		if terr != nil {
			return Devbox{}, terr
		}
		normTunnels = append(normTunnels, t)
	}
	d.Tunnels = normTunnels
	return d, nil
}

// ValidateDevbox validates d and returns an error if any field is invalid or unsafe.
func ValidateDevbox(d Devbox) error {
	_, err := NormalizeDevbox(d)
	return err
}

// CanonicalSpec builds the deterministic canonical string representation used for trust pinning:
// v5:<sshHostId>:<sshHostFingerprint>:<host>:<port>:<user>:<env>:<supervisor>:<services>:<tunnels>
// Including sshHostFingerprint and env ensures host key rotation or env escalation immediately invalidates trust.
func CanonicalSpec(d Devbox) (string, error) {
	norm, err := NormalizeDevbox(d)
	if err != nil {
		return "", err
	}
	svcPart := strings.Join(norm.Services, ",")
	tunPart := CanonicalTunnelsString(norm.Tunnels)
	return fmt.Sprintf("v5:%s:%s:%s:%d:%s:%s:%s:%s:%s",
		norm.SSHHostID, norm.SSHHostFingerprint,
		norm.Host, norm.Port, norm.User, norm.Env, norm.Supervisor, svcPart, tunPart), nil
}

// MigrateDevboxV3ToV4 upgrades a legacy v3 Devbox (with inline host/port/user) to canonical v4
// by resolving its SSHHostID and optional SSH host key fingerprint through resolver.
// Returns the upgraded Devbox and true if any v3->v4 migration mutation occurred.
func MigrateDevboxV3ToV4(d Devbox, resolver func(host string, port int, user string) (sshHostID, fingerprint string, ok bool)) (Devbox, bool) {
	changed := false
	if d.SchemaVersion < DevboxSchemaVersion {
		d.SchemaVersion = DevboxSchemaVersion
		changed = true
	}
	if strings.TrimSpace(d.SSHHostID) == "" && resolver != nil && strings.TrimSpace(d.Host) != "" {
		port := d.Port
		if port <= 0 {
			port = 22
		}
		if hostID, fp, ok := resolver(strings.TrimSpace(d.Host), port, strings.TrimSpace(d.User)); ok && strings.TrimSpace(hostID) != "" {
			d.SSHHostID = strings.TrimSpace(hostID)
			if strings.TrimSpace(fp) != "" {
				d.SSHHostFingerprint = strings.TrimSpace(fp)
			}
			changed = true
		}
	}
	return d, changed
}

// SpecSHA256 returns the lowercase hex SHA-256 digest of d's canonical remote spec.
func SpecSHA256(d Devbox) (string, error) {
	spec, err := CanonicalSpec(d)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(spec))
	return hex.EncodeToString(sum[:]), nil
}

// Trust validates d and records approval pinned to its exact canonical spec SHA-256.
func (s *TrustStore) Trust(d Devbox) (TrustRecord, error) {
	if s == nil || s.backend == nil {
		return TrustRecord{}, errors.New("remote trust store unavailable")
	}
	norm, err := NormalizeDevbox(d)
	if err != nil {
		return TrustRecord{}, err
	}
	sha, err := SpecSHA256(norm)
	if err != nil {
		return TrustRecord{}, err
	}
	rec := TrustRecord{
		ID:         norm.ID,
		SpecSHA256: sha,
		ApprovedAt: time.Now().UTC().Format(time.RFC3339),
	}
	if err := s.backend.Put(rec); err != nil {
		return TrustRecord{}, fmt.Errorf("persist remote trust: %w", err)
	}
	return rec, nil
}

// Verify checks whether d matches a pinned trust record in the backend (fail-closed).
func (s *TrustStore) Verify(d Devbox) (TrustStatus, error) {
	norm, err := NormalizeDevbox(d)
	if err != nil {
		return TrustStatus{ID: strings.TrimSpace(d.ID), Trusted: false, Reason: err.Error()}, err
	}
	status := TrustStatus{ID: norm.ID, Trusted: false}
	if s == nil || s.backend == nil {
		status.Reason = "remote trust store unavailable"
		return status, nil
	}
	currentSHA, err := SpecSHA256(norm)
	if err != nil {
		status.Reason = err.Error()
		return status, nil
	}
	status.CurrentSHA256 = currentSHA

	rec, found, err := s.backend.Get(norm.ID)
	if err != nil {
		status.Reason = fmt.Sprintf("read remote trust record failed: %v", err)
		return status, nil
	}
	if !found {
		status.Reason = "remote devbox is not trusted"
		return status, nil
	}
	approvedSHA := strings.ToLower(strings.TrimSpace(rec.SpecSHA256))
	status.ApprovedSHA256 = approvedSHA
	status.ApprovedAt = rec.ApprovedAt
	if approvedSHA == "" || subtle.ConstantTimeCompare([]byte(approvedSHA), []byte(currentSHA)) != 1 {
		status.Reason = "remote devbox spec sha256 changed since approval"
		return status, nil
	}
	status.Trusted = true
	return status, nil
}

// RequireTrusted fails closed unless d passes trust verification.
func (s *TrustStore) RequireTrusted(d Devbox) (TrustStatus, error) {
	status, err := s.Verify(d)
	if err != nil {
		return status, err
	}
	if !status.Trusted {
		reason := status.Reason
		if reason == "" {
			reason = "remote devbox is not trusted"
		}
		return status, fmt.Errorf("remote execution blocked: %s", reason)
	}
	return status, nil
}

// Revoke removes any saved trust approval for the given devbox ID.
func (s *TrustStore) Revoke(id string) error {
	if s == nil || s.backend == nil {
		return errors.New("remote trust store unavailable")
	}
	clean := strings.TrimSpace(id)
	if clean == "" || HasControlChars(clean) || !devboxIDRe.MatchString(clean) {
		return fmt.Errorf("invalid devbox id %q", id)
	}
	if err := s.backend.Delete(clean); err != nil {
		return fmt.Errorf("revoke remote trust: %w", err)
	}
	return nil
}

// MemoryTrustBackend is a concurrency-safe in-memory TrustBackend for tests.
type MemoryTrustBackend struct {
	mu      sync.RWMutex
	records map[string]TrustRecord
}

// NewMemoryTrustBackend constructs an empty in-memory TrustBackend.
func NewMemoryTrustBackend() *MemoryTrustBackend {
	return &MemoryTrustBackend{records: make(map[string]TrustRecord)}
}

func (m *MemoryTrustBackend) Get(id string) (TrustRecord, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	rec, ok := m.records[id]
	return rec, ok, nil
}

func (m *MemoryTrustBackend) Put(rec TrustRecord) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.records[rec.ID] = rec
	return nil
}

func (m *MemoryTrustBackend) Delete(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.records, id)
	return nil
}
