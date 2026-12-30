package plugins

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"
)

const (
	// FeedSignatureModeEd25519 requires a valid Ed25519 registry index signature.
	FeedSignatureModeEd25519 = "ed25519"
	// FeedSignatureModeCosign requires a valid Cosign/Sigstore bundle signature.
	FeedSignatureModeCosign = "cosign"
	// FeedSignatureModeAnySigned accepts either a valid Ed25519 signature or a valid Cosign bundle.
	FeedSignatureModeAnySigned = "any"
)

var (
	// ErrCosignBundleInvalid is returned when a Cosign/Sigstore bundle fails structural or signature checks.
	ErrCosignBundleInvalid = errors.New("cosign bundle verification failed")
	// ErrCosignKeyMismatch is returned when a bundle's public key does not match the pinned PEM key.
	ErrCosignKeyMismatch = errors.New("cosign public key does not match pinned key")
	// ErrFeedUnsigned is returned when a mandatory signed feed lacks valid Ed25519 or Cosign proof.
	ErrFeedUnsigned = errors.New("signed registry feed verification failed: no valid signature")
)

// CosignBundle represents a minimal pure-Go Cosign/Sigstore verification envelope.
type CosignBundle struct {
	MediaType     string `json:"mediaType,omitempty"`
	Payload       string `json:"payload,omitempty"`
	Signature     string `json:"signature"`
	PublicKey     string `json:"publicKey,omitempty"`
	Certificate   string `json:"certificate,omitempty"`
	RekorLogID    string `json:"rekorLogId,omitempty"`
	RekorLogIndex int64  `json:"rekorLogIndex,omitempty"`
}

// ParsePKIXPublicKeyPEM parses a PEM-encoded PKIX public key (ECDSA P-256 or Ed25519).
func ParsePKIXPublicKeyPEM(pemBytes []byte) (any, error) {
	block, _ := pem.Decode(bytes.TrimSpace(pemBytes))
	if block == nil {
		return nil, fmt.Errorf("%w: invalid PEM public key block", ErrCosignBundleInvalid)
	}
	pub, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("%w: parse PKIX public key: %w", ErrCosignBundleInvalid, err)
	}
	switch k := pub.(type) {
	case *ecdsa.PublicKey, ed25519.PublicKey:
		return k, nil
	default:
		return nil, fmt.Errorf("%w: unsupported public key type %T", ErrCosignBundleInvalid, pub)
	}
}

// VerifyCosignBundle verifies a Cosign/Sigstore bundle signature over payload against pinnedPubKeyPEM.
// Verification is strictly fail-closed: missing signatures, payload mismatches, unsupported key types,
// or mismatched public keys are all rejected.
func VerifyCosignBundle(payload, bundleJSON, pinnedPubKeyPEM []byte) error {
	if len(bytes.TrimSpace(bundleJSON)) == 0 {
		return fmt.Errorf("%w: empty bundle", ErrCosignBundleInvalid)
	}
	if len(bytes.TrimSpace(pinnedPubKeyPEM)) == 0 {
		return fmt.Errorf("%w: pinned public key PEM is required", ErrCosignBundleInvalid)
	}
	pinnedPub, err := ParsePKIXPublicKeyPEM(pinnedPubKeyPEM)
	if err != nil {
		return err
	}
	var bundle CosignBundle
	dec := json.NewDecoder(bytes.NewReader(bytes.TrimSpace(bundleJSON)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&bundle); err != nil {
		return fmt.Errorf("%w: decode bundle: %w", ErrCosignBundleInvalid, err)
	}
	if err := ensureEOF(dec); err != nil {
		return fmt.Errorf("%w: %w", ErrCosignBundleInvalid, err)
	}
	sigB64 := strings.TrimSpace(bundle.Signature)
	if sigB64 == "" {
		return fmt.Errorf("%w: missing signature", ErrCosignBundleInvalid)
	}
	sig, err := base64.StdEncoding.DecodeString(sigB64)
	if err != nil {
		return fmt.Errorf("%w: decode signature: %w", ErrCosignBundleInvalid, err)
	}
	if strings.TrimSpace(bundle.Payload) != "" {
		embeddedPayload, pErr := base64.StdEncoding.DecodeString(strings.TrimSpace(bundle.Payload))
		if pErr != nil {
			return fmt.Errorf("%w: decode embedded payload: %w", ErrCosignBundleInvalid, pErr)
		}
		if subtle.ConstantTimeCompare(embeddedPayload, payload) != 1 {
			return fmt.Errorf("%w: bundle payload does not match feed bytes", ErrCosignBundleInvalid)
		}
	}
	if strings.TrimSpace(bundle.PublicKey) != "" {
		embeddedDER, dErr := pemKeyDER([]byte(bundle.PublicKey))
		if dErr != nil {
			return dErr
		}
		pinnedDER, pErr := pemKeyDER(pinnedPubKeyPEM)
		if pErr != nil {
			return pErr
		}
		if subtle.ConstantTimeCompare(embeddedDER, pinnedDER) != 1 {
			return ErrCosignKeyMismatch
		}
	}

	switch pub := pinnedPub.(type) {
	case *ecdsa.PublicKey:
		digest := sha256.Sum256(payload)
		if !ecdsa.VerifyASN1(pub, digest[:], sig) {
			return ErrCosignBundleInvalid
		}
		return nil
	case ed25519.PublicKey:
		if len(sig) != ed25519.SignatureSize || !ed25519.Verify(pub, payload, sig) {
			return ErrCosignBundleInvalid
		}
		return nil
	default:
		return fmt.Errorf("%w: unsupported key type %T", ErrCosignBundleInvalid, pub)
	}
}

func pemKeyDER(pemBytes []byte) ([]byte, error) {
	block, _ := pem.Decode(bytes.TrimSpace(pemBytes))
	if block == nil {
		return nil, fmt.Errorf("%w: invalid PEM block", ErrCosignBundleInvalid)
	}
	return block.Bytes, nil
}

// VerifyRegistryFeedMandatory enforces fail-closed Ed25519 and/or Cosign signature verification
// on a plugin registry feed with zero unsigned fallback.
func VerifyRegistryFeedMandatory(raw []byte, mode string, pinnedEd25519 []byte, cosignBundle, pinnedCosignPEM []byte) error {
	normMode := strings.ToLower(strings.TrimSpace(mode))
	if normMode == "" {
		normMode = FeedSignatureModeAnySigned
	}
	switch normMode {
	case FeedSignatureModeEd25519:
		return VerifyRegistrySignature(raw, pinnedEd25519)
	case FeedSignatureModeCosign:
		return VerifyCosignBundle(raw, cosignBundle, pinnedCosignPEM)
	case FeedSignatureModeAnySigned:
		var edErr, csErr error
		if len(pinnedEd25519) > 0 {
			edErr = VerifyRegistrySignature(raw, pinnedEd25519)
			if edErr == nil {
				return nil
			}
		}
		if len(cosignBundle) > 0 && len(pinnedCosignPEM) > 0 {
			csErr = VerifyCosignBundle(raw, cosignBundle, pinnedCosignPEM)
			if csErr == nil {
				return nil
			}
		}
		if edErr != nil && csErr != nil {
			return fmt.Errorf("%w (ed25519: %w; cosign: %w)", ErrFeedUnsigned, edErr, csErr)
		}
		if edErr != nil {
			return fmt.Errorf("%w: %w", ErrFeedUnsigned, edErr)
		}
		if csErr != nil {
			return fmt.Errorf("%w: %w", ErrFeedUnsigned, csErr)
		}
		return fmt.Errorf("%w: missing pinned Ed25519 key or Cosign bundle", ErrFeedUnsigned)
	default:
		return fmt.Errorf("%w: unsupported signature mode %q", ErrFeedUnsigned, mode)
	}
}

// FetchRegistryIndexBytes downloads up to MaxRegistryIndexBytes from indexURL for signature verification.
func FetchRegistryIndexBytes(ctx context.Context, indexURL string) ([]byte, error) {
	data, err := fetchRegistryBytes(ctx, indexURL, MaxRegistryIndexBytes)
	if err != nil {
		return nil, fmt.Errorf("fetch registry index: %w", err)
	}
	return data, nil
}

// ParseVerifiedRegistryEntries strictly decodes and validates entries from raw RegistryIndex JSON
// after the caller has already verified its Ed25519, Cosign, or TOFU signature.
func ParseVerifiedRegistryEntries(raw []byte) ([]RegistryEntry, error) {
	if len(raw) > MaxRegistryIndexBytes {
		return nil, fmt.Errorf("registry index exceeds %d byte limit", MaxRegistryIndexBytes)
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, fmt.Errorf("registry index is empty")
	}
	if trimmed[0] != '{' {
		return nil, fmt.Errorf("registry index must be a JSON object")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	var idx RegistryIndex
	if err := dec.Decode(&idx); err != nil {
		return nil, fmt.Errorf("decode registry index: %w", err)
	}
	if err := ensureEOF(dec); err != nil {
		return nil, fmt.Errorf("decode registry index: %w", err)
	}
	if len(idx.Entries) > MaxRegistryEntries {
		return nil, fmt.Errorf("registry index exceeds max entries (%d)", MaxRegistryEntries)
	}
	seen := make(map[string]struct{}, len(idx.Entries))
	out := make([]RegistryEntry, 0, len(idx.Entries))
	for _, e := range idx.Entries {
		e.SHA256 = strings.ToLower(strings.TrimSpace(e.SHA256))
		if err := ValidateRegistryEntry(e); err != nil {
			return nil, err
		}
		key := e.Kind + ":" + e.ID
		if _, dup := seen[key]; dup {
			return nil, fmt.Errorf("duplicate registry entry %s", key)
		}
		seen[key] = struct{}{}
		out = append(out, e)
	}
	return out, nil
}

// ParseCosignRekorIndex extracts the Rekor log index from a verified Cosign bundle JSON, if present.
func ParseCosignRekorIndex(bundleJSON []byte) int64 {
	var b CosignBundle
	if json.Unmarshal(bytes.TrimSpace(bundleJSON), &b) != nil {
		return 0
	}
	return b.RekorLogIndex
}
