package workspace

import (
	"crypto/subtle"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/config"
)

// TrustRecord persists user approval for a canonical workspace path and exact manifest SHA-256.
type TrustRecord struct {
	Path           string `json:"path"`
	ManifestSHA256 string `json:"manifestSha256"`
	ApprovedAt     string `json:"approvedAt"`
}

// TrustStatus reports whether a workspace currently passes fail-closed trust verification.
type TrustStatus struct {
	Path           string `json:"path"`
	Trusted        bool   `json:"trusted"`
	Reason         string `json:"reason,omitempty"`
	CurrentSHA256  string `json:"currentSha256,omitempty"`
	ApprovedSHA256 string `json:"approvedSha256,omitempty"`
	ApprovedAt     string `json:"approvedAt,omitempty"`
}

// TrustBackend stores and retrieves TrustRecord entries keyed by canonical workspace path.
type TrustBackend interface {
	Get(canonicalPath string) (TrustRecord, bool, error)
	Put(rec TrustRecord) error
	Delete(canonicalPath string) error
}

// TrustStore validates workspace directories against pinned manifest SHA-256 hashes.
// Verification is strictly fail-closed: any missing record, read error, or hash mismatch
// invalidates trust.
type TrustStore struct {
	backend TrustBackend
}

// NewTrustStore creates a TrustStore backed by backend. A nil backend fails closed.
func NewTrustStore(backend TrustBackend) *TrustStore {
	return &TrustStore{backend: backend}
}

// CanonicalProjectPath validates and normalizes a local project directory path.
func CanonicalProjectPath(dir string) (string, error) {
	trimmed := strings.TrimSpace(dir)
	if trimmed == "" {
		return "", errors.New("workspace path is empty")
	}
	if strings.ContainsAny(trimmed, "\x00\r\n") {
		return "", errors.New("workspace path contains control characters")
	}
	if strings.HasPrefix(trimmed, `\\`) || strings.HasPrefix(trimmed, `//`) {
		return "", errors.New("workspace path cannot be a network path")
	}
	abs, err := filepath.Abs(trimmed)
	if err != nil {
		return "", fmt.Errorf("resolve workspace path: %w", err)
	}
	abs = filepath.Clean(abs)
	info, err := os.Lstat(abs)
	if err != nil {
		return "", fmt.Errorf("stat workspace path: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("workspace path cannot be a symlink")
	}
	if !info.IsDir() {
		return "", errors.New("workspace path is not a directory")
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("canonicalize workspace path: %w", err)
	}
	resolved = filepath.Clean(resolved)
	if runtime.GOOS == "windows" {
		resolved = strings.ToLower(resolved)
	}
	return resolved, nil
}

// Verify checks whether projectDir is trusted and its .dev0.json SHA-256 matches approval.
// Any error or hash difference results in Trusted=false.
func (s *TrustStore) Verify(projectDir string) (TrustStatus, error) {
	canon, err := CanonicalProjectPath(projectDir)
	if err != nil {
		return TrustStatus{Trusted: false, Reason: err.Error()}, err
	}
	status := TrustStatus{Path: canon, Trusted: false}
	if s == nil || s.backend == nil {
		status.Reason = "trust store unavailable"
		return status, nil
	}
	currentSHA, err := config.ManifestSHA256(canon)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			status.Reason = "no .dev0.json manifest present"
			return status, nil
		}
		status.Reason = err.Error()
		return status, nil
	}
	currentSHA = strings.ToLower(strings.TrimSpace(currentSHA))
	status.CurrentSHA256 = currentSHA

	rec, found, err := s.backend.Get(canon)
	if err != nil {
		status.Reason = fmt.Sprintf("read trust record failed: %v", err)
		return status, nil
	}
	if !found {
		status.Reason = "workspace is not trusted"
		return status, nil
	}
	approvedSHA := strings.ToLower(strings.TrimSpace(rec.ManifestSHA256))
	status.ApprovedSHA256 = approvedSHA
	status.ApprovedAt = rec.ApprovedAt
	if approvedSHA == "" || subtle.ConstantTimeCompare([]byte(approvedSHA), []byte(currentSHA)) != 1 {
		status.Reason = "manifest sha256 changed since approval"
		return status, nil
	}
	status.Trusted = true
	return status, nil
}

// Trust validates projectDir's manifest and records approval pinned to its exact SHA-256.
func (s *TrustStore) Trust(projectDir string) (TrustRecord, error) {
	if s == nil || s.backend == nil {
		return TrustRecord{}, errors.New("trust store unavailable")
	}
	canon, err := CanonicalProjectPath(projectDir)
	if err != nil {
		return TrustRecord{}, err
	}
	manifest, _, err := config.LoadWorkspaceManifest(canon)
	if err != nil {
		return TrustRecord{}, err
	}
	if manifest == nil {
		return TrustRecord{}, errors.New("no .dev0.json manifest found to trust")
	}
	sha, err := config.ManifestSHA256(canon)
	if err != nil {
		return TrustRecord{}, err
	}
	rec := TrustRecord{
		Path:           canon,
		ManifestSHA256: strings.ToLower(strings.TrimSpace(sha)),
		ApprovedAt:     time.Now().UTC().Format(time.RFC3339),
	}
	if err := s.backend.Put(rec); err != nil {
		return TrustRecord{}, fmt.Errorf("persist workspace trust: %w", err)
	}
	return rec, nil
}

// Revoke removes any saved trust approval for projectDir.
func (s *TrustStore) Revoke(projectDir string) error {
	if s == nil || s.backend == nil {
		return errors.New("trust store unavailable")
	}
	canon, err := CanonicalProjectPath(projectDir)
	if err != nil {
		return err
	}
	if err := s.backend.Delete(canon); err != nil {
		return fmt.Errorf("revoke workspace trust: %w", err)
	}
	return nil
}

// MemoryTrustBackend is an in-memory TrustBackend safe for concurrent use in tests.
type MemoryTrustBackend struct {
	mu      sync.RWMutex
	records map[string]TrustRecord
}

// NewMemoryTrustBackend constructs an empty in-memory trust backend.
func NewMemoryTrustBackend() *MemoryTrustBackend {
	return &MemoryTrustBackend{records: make(map[string]TrustRecord)}
}

func (m *MemoryTrustBackend) Get(canonicalPath string) (TrustRecord, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	rec, ok := m.records[canonicalPath]
	return rec, ok, nil
}

func (m *MemoryTrustBackend) Put(rec TrustRecord) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.records[rec.Path] = rec
	return nil
}

func (m *MemoryTrustBackend) Delete(canonicalPath string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.records, canonicalPath)
	return nil
}
