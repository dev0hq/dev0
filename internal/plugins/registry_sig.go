package plugins

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

const (
	// RegistrySignatureAlgorithm identifies the supported Ed25519 signature scheme for RegistryIndex documents.
	RegistrySignatureAlgorithm = "ed25519"
)

var (
	// ErrRegistrySignatureMissing is returned when a registry index is unsigned or a bare array.
	ErrRegistrySignatureMissing = errors.New("registry index signature is missing")
	// ErrRegistrySignatureInvalid is returned when a registry index Ed25519 signature fails verification.
	ErrRegistrySignatureInvalid = errors.New("registry index signature verification failed")
	// ErrRegistryKeyMismatch is returned when a registry index key differs from its TOFU-pinned Ed25519 key.
	ErrRegistryKeyMismatch = errors.New("registry index public key does not match TOFU pin")
)

// ParseEd25519PublicKey decodes a 32-byte Ed25519 public key encoded as hex or base64 (standard or raw).
func ParseEd25519PublicKey(encoded string) (ed25519.PublicKey, error) {
	trimmed := strings.TrimSpace(encoded)
	if trimmed == "" {
		return nil, fmt.Errorf("%w: empty public key", ErrRegistrySignatureInvalid)
	}
	if len(trimmed) == ed25519.PublicKeySize*2 {
		if raw, err := hex.DecodeString(trimmed); err == nil && len(raw) == ed25519.PublicKeySize {
			return ed25519.PublicKey(raw), nil
		}
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if raw, err := enc.DecodeString(trimmed); err == nil && len(raw) == ed25519.PublicKeySize {
			return ed25519.PublicKey(raw), nil
		}
	}
	return nil, fmt.Errorf("%w: invalid Ed25519 public key encoding", ErrRegistrySignatureInvalid)
}

func decodeEd25519Signature(encoded string) ([]byte, error) {
	trimmed := strings.TrimSpace(encoded)
	if trimmed == "" {
		return nil, ErrRegistrySignatureMissing
	}
	if len(trimmed) == ed25519.SignatureSize*2 {
		if raw, err := hex.DecodeString(trimmed); err == nil && len(raw) == ed25519.SignatureSize {
			return raw, nil
		}
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if raw, err := enc.DecodeString(trimmed); err == nil && len(raw) == ed25519.SignatureSize {
			return raw, nil
		}
	}
	return nil, fmt.Errorf("%w: invalid Ed25519 signature encoding", ErrRegistrySignatureInvalid)
}

// CanonicalRegistryIndexBytes returns the deterministic JSON payload signed by Ed25519 (excluding Signature).
func CanonicalRegistryIndexBytes(idx RegistryIndex) ([]byte, error) {
	unsigned := idx
	unsigned.Signature = ""
	if unsigned.Entries == nil {
		unsigned.Entries = []RegistryEntry{}
	}
	return json.Marshal(unsigned)
}

// SignRegistryIndex signs idx with priv and populates PublicKey (hex) and Signature (base64).
func SignRegistryIndex(idx RegistryIndex, priv ed25519.PrivateKey) (RegistryIndex, error) {
	if len(priv) != ed25519.PrivateKeySize {
		return RegistryIndex{}, fmt.Errorf("invalid Ed25519 private key length %d", len(priv))
	}
	pub, ok := priv.Public().(ed25519.PublicKey)
	if !ok || len(pub) != ed25519.PublicKeySize {
		return RegistryIndex{}, errors.New("derive Ed25519 public key failed")
	}
	if strings.TrimSpace(idx.PublicKey) == "" {
		idx.PublicKey = hex.EncodeToString(pub)
	}
	payload, err := CanonicalRegistryIndexBytes(idx)
	if err != nil {
		return RegistryIndex{}, fmt.Errorf("canonicalize registry index: %w", err)
	}
	sig := ed25519.Sign(priv, payload)
	idx.Signature = base64.StdEncoding.EncodeToString(sig)
	return idx, nil
}

// VerifyRegistrySignature verifies an Ed25519 signature on a raw RegistryIndex JSON payload.
// In v10.0.0 signature verification against a pinned Ed25519 key is mandatory with no unsigned fallback.
func VerifyRegistrySignature(raw []byte, pinnedPubKey []byte) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return fmt.Errorf("%w: empty registry payload", ErrRegistrySignatureInvalid)
	}
	if len(pinnedPubKey) != ed25519.PublicKeySize {
		return fmt.Errorf("%w: pinned Ed25519 public key must be %d bytes", ErrRegistrySignatureInvalid, ed25519.PublicKeySize)
	}
	if trimmed[0] != '{' {
		return fmt.Errorf("%w: bare entry array cannot carry an Ed25519 signature", ErrRegistrySignatureMissing)
	}

	var idx RegistryIndex
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&idx); err != nil {
		return fmt.Errorf("%w: decode index: %w", ErrRegistrySignatureInvalid, err)
	}
	if err := ensureEOF(dec); err != nil {
		return fmt.Errorf("%w: %w", ErrRegistrySignatureInvalid, err)
	}

	sigStr := strings.TrimSpace(idx.Signature)
	if sigStr == "" {
		return ErrRegistrySignatureMissing
	}

	sigBytes, err := decodeEd25519Signature(sigStr)
	if err != nil {
		return err
	}

	verifyKey := ed25519.PublicKey(pinnedPubKey)
	if strings.TrimSpace(idx.PublicKey) != "" {
		embedded, perr := ParseEd25519PublicKey(idx.PublicKey)
		if perr != nil {
			return perr
		}
		if subtle.ConstantTimeCompare(embedded, verifyKey) != 1 {
			return fmt.Errorf("%w: embedded public key does not match pinned key", ErrRegistrySignatureInvalid)
		}
	}

	payload, err := CanonicalRegistryIndexBytes(idx)
	if err != nil {
		return fmt.Errorf("%w: canonicalize index: %w", ErrRegistrySignatureInvalid, err)
	}
	if !ed25519.Verify(verifyKey, payload, sigBytes) {
		return ErrRegistrySignatureInvalid
	}
	return nil
}

// RegistryPinStore tracks TOFU-pinned Ed25519 public keys keyed by registry identifier or URL.
type RegistryPinStore interface {
	LookupPin(registryID string) (ed25519.PublicKey, bool, error)
	SavePin(registryID string, pub ed25519.PublicKey) error
}

// VerifyOrPinRegistrySignature verifies raw using an existing TOFU pin for registryID, or on first
// use verifies the index signature against its embedded Ed25519 key and records that pin in store.
// Unsigned indexes, bare arrays, missing embedded keys on first use, and key rotations fail closed.
func VerifyOrPinRegistrySignature(raw []byte, registryID string, store RegistryPinStore) (ed25519.PublicKey, error) {
	if store == nil {
		return nil, fmt.Errorf("%w: TOFU pin store is required when no explicit pin is provided", ErrRegistrySignatureInvalid)
	}
	id := strings.TrimSpace(registryID)
	if id == "" {
		return nil, fmt.Errorf("%w: registry identifier is required for TOFU pinning", ErrRegistrySignatureInvalid)
	}
	pinned, ok, err := store.LookupPin(id)
	if err != nil {
		return nil, fmt.Errorf("lookup registry TOFU pin: %w", err)
	}
	if ok {
		if err := VerifyRegistrySignature(raw, pinned); err != nil {
			if errors.Is(err, ErrRegistrySignatureInvalid) && strings.Contains(err.Error(), "does not match pinned key") {
				return nil, fmt.Errorf("%w: %s", ErrRegistryKeyMismatch, id)
			}
			return nil, err
		}
		return pinned, nil
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, fmt.Errorf("%w: bare entry array cannot carry an Ed25519 signature", ErrRegistrySignatureMissing)
	}
	var idx RegistryIndex
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&idx); err != nil {
		return nil, fmt.Errorf("%w: decode index: %w", ErrRegistrySignatureInvalid, err)
	}
	if err := ensureEOF(dec); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrRegistrySignatureInvalid, err)
	}
	if strings.TrimSpace(idx.Signature) == "" {
		return nil, ErrRegistrySignatureMissing
	}
	embedded, err := ParseEd25519PublicKey(idx.PublicKey)
	if err != nil {
		return nil, fmt.Errorf("%w: first-use TOFU requires an embedded Ed25519 public key: %w", ErrRegistrySignatureInvalid, err)
	}
	if err := VerifyRegistrySignature(trimmed, embedded); err != nil {
		return nil, err
	}
	if err := store.SavePin(id, embedded); err != nil {
		return nil, fmt.Errorf("save registry TOFU pin: %w", err)
	}
	return embedded, nil
}

// FetchSignedRegistryIndex downloads a remote registry index, enforces fail-closed Ed25519 signature
// verification against pinnedPubKey, and parses entries using the same pinned key.
func FetchSignedRegistryIndex(ctx context.Context, indexURL string, pinnedPubKey []byte) ([]RegistryEntry, error) {
	data, err := fetchRegistryBytes(ctx, indexURL, MaxRegistryIndexBytes)
	if err != nil {
		return nil, fmt.Errorf("fetch registry index: %w", err)
	}
	if err := VerifyRegistrySignature(data, pinnedPubKey); err != nil {
		return nil, err
	}
	return ParseRegistryIndexJSONPinned(data, pinnedPubKey)
}

// FetchRegistryIndexWithTOFU downloads a registry index and verifies it using an existing TOFU pin
// in store, or on first use verifies the embedded Ed25519 signature and pins that key in store.
// Unsigned indexes, bare arrays, missing embedded keys on first use, and key rotations fail closed.
func FetchRegistryIndexWithTOFU(ctx context.Context, indexURL string, store RegistryPinStore) ([]RegistryEntry, ed25519.PublicKey, error) {
	data, err := fetchRegistryBytes(ctx, indexURL, MaxRegistryIndexBytes)
	if err != nil {
		return nil, nil, fmt.Errorf("fetch registry index: %w", err)
	}
	pub, err := VerifyOrPinRegistrySignature(data, strings.TrimSpace(indexURL), store)
	if err != nil {
		return nil, nil, err
	}
	entries, err := ParseRegistryIndexJSONPinned(data, pub)
	if err != nil {
		return nil, nil, err
	}
	return entries, pub, nil
}
