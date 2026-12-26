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
	// ErrRegistrySignatureMissing is returned when a pinned public key is required but the index is unsigned.
	ErrRegistrySignatureMissing = errors.New("registry index signature is missing")
	// ErrRegistrySignatureInvalid is returned when a registry index Ed25519 signature fails verification.
	ErrRegistrySignatureInvalid = errors.New("registry index signature verification failed")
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
// In v9.0.0 verification is strictly required by default (unsigned indexes are rejected).
func VerifyRegistrySignature(raw []byte, pinnedPubKey []byte) error {
	return VerifyRegistrySignatureWithOptions(raw, pinnedPubKey, false)
}

// VerifyRegistrySignatureWithOptions verifies an Ed25519 signature on raw.
// Unless allowUnsignedDev is explicitly true, every index must be a signed JSON object with a valid
// Ed25519 signature (matching pinnedPubKey when provided, or the embedded publicKey otherwise).
func VerifyRegistrySignatureWithOptions(raw []byte, pinnedPubKey []byte, allowUnsignedDev bool) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return fmt.Errorf("%w: empty registry payload", ErrRegistrySignatureInvalid)
	}
	if len(pinnedPubKey) > 0 && len(pinnedPubKey) != ed25519.PublicKeySize {
		return fmt.Errorf("%w: pinned Ed25519 public key must be %d bytes", ErrRegistrySignatureInvalid, ed25519.PublicKeySize)
	}

	if trimmed[0] != '{' {
		if len(pinnedPubKey) > 0 || !allowUnsignedDev {
			return fmt.Errorf("%w: bare entry array cannot carry an Ed25519 signature", ErrRegistrySignatureMissing)
		}
		return nil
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
	if len(pinnedPubKey) == 0 && sigStr == "" && allowUnsignedDev {
		return nil
	}
	if sigStr == "" {
		return ErrRegistrySignatureMissing
	}

	sigBytes, err := decodeEd25519Signature(sigStr)
	if err != nil {
		return err
	}

	var verifyKey ed25519.PublicKey
	if len(pinnedPubKey) > 0 {
		verifyKey = ed25519.PublicKey(pinnedPubKey)
		if strings.TrimSpace(idx.PublicKey) != "" {
			embedded, perr := ParseEd25519PublicKey(idx.PublicKey)
			if perr != nil {
				return perr
			}
			if subtle.ConstantTimeCompare(embedded, verifyKey) != 1 {
				return fmt.Errorf("%w: embedded public key does not match pinned key", ErrRegistrySignatureInvalid)
			}
		}
	} else {
		embedded, perr := ParseEd25519PublicKey(idx.PublicKey)
		if perr != nil {
			return fmt.Errorf("%w: signed registry index requires a valid publicKey", ErrRegistrySignatureInvalid)
		}
		verifyKey = embedded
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

// FetchSignedRegistryIndex downloads a remote registry index, enforces fail-closed Ed25519 signature
// verification against pinnedPubKey (when provided) or embedded signature, and parses entries.
func FetchSignedRegistryIndex(ctx context.Context, indexURL string, pinnedPubKey []byte) ([]RegistryEntry, error) {
	data, err := fetchRegistryBytes(ctx, indexURL, MaxRegistryIndexBytes)
	if err != nil {
		return nil, fmt.Errorf("fetch registry index: %w", err)
	}
	if err := VerifyRegistrySignature(data, pinnedPubKey); err != nil {
		return nil, err
	}
	return ParseRegistryIndexJSON(data)
}
