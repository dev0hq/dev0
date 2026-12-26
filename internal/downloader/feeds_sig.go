package downloader

import (
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// RuntimeFeedPublicKeyBase64 can be injected at release build time via:
// -ldflags "-X github.com/dev0hq/dev0/internal/downloader.RuntimeFeedPublicKeyBase64=<base64>"
// When set, all runtime-feeds/*.json manifests MUST carry a valid detached Ed25519 signature
// at <feedURL>.sig (fail closed).
var RuntimeFeedPublicKeyBase64 = ""

// ParseEd25519PublicKey decodes a base64-encoded raw 32-byte Ed25519 public key or PKIX DER/PEM.
// Empty input returns (nil, nil). Any non-empty invalid input fails closed with an error.
func ParseEd25519PublicKey(keyB64 string) (ed25519.PublicKey, error) {
	trimmed := strings.TrimSpace(keyB64)
	if trimmed == "" {
		return nil, nil
	}
	raw, err := base64.StdEncoding.DecodeString(trimmed)
	if err != nil {
		return nil, fmt.Errorf("invalid runtime feed public key base64: %w", err)
	}
	if len(raw) == ed25519.PublicKeySize {
		return ed25519.PublicKey(raw), nil
	}
	der := raw
	if block, _ := pem.Decode(raw); block != nil {
		der = block.Bytes
	}
	pubAny, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return nil, fmt.Errorf("expected 32-byte Ed25519 key or PKIX DER/PEM: %w", err)
	}
	pub, ok := pubAny.(ed25519.PublicKey)
	if !ok {
		return nil, fmt.Errorf("expected Ed25519 public key, got %T", pubAny)
	}
	return pub, nil
}

// VerifyRuntimeFeedSignature checks a detached Ed25519 signature (base64 or hex) over raw feedBytes.
// Fails closed on nil key, empty/malformed signature, wrong signature length, or invalid signature.
func VerifyRuntimeFeedSignature(feedBytes []byte, sigText string, pub ed25519.PublicKey) error {
	if len(pub) != ed25519.PublicKeySize {
		return errors.New("runtime feed signature verification requires a valid 32-byte Ed25519 public key")
	}
	clean := strings.TrimSpace(sigText)
	if clean == "" {
		return errors.New("missing runtime feed Ed25519 signature")
	}
	sig, err := decodeFeedSignature(clean)
	if err != nil {
		return fmt.Errorf("invalid runtime feed signature encoding: %w", err)
	}
	if len(sig) != ed25519.SignatureSize {
		return fmt.Errorf("invalid runtime feed Ed25519 signature length: got %d, want %d", len(sig), ed25519.SignatureSize)
	}
	if !ed25519.Verify(pub, feedBytes, sig) {
		return errors.New("runtime feed Ed25519 signature verification failed")
	}
	return nil
}

func decodeFeedSignature(raw string) ([]byte, error) {
	if len(raw) == ed25519.SignatureSize*2 {
		if b, err := hex.DecodeString(raw); err == nil {
			return b, nil
		}
	}
	if b, err := base64.StdEncoding.DecodeString(raw); err == nil {
		return b, nil
	}
	if b, err := base64.RawStdEncoding.DecodeString(raw); err == nil {
		return b, nil
	}
	return nil, errors.New("expected base64 or hex Ed25519 signature")
}

// fetchManifestFeedSigned fetches a runtime manifest feed and enforces Ed25519 signature
// verification whenever requireSig is true or len(pubKey) > 0.
func fetchManifestFeedSigned(client *http.Client, feedURL, sigURL string, pubKey ed25519.PublicKey, requireSig bool, serviceID, goos, goarch, pageURL string, allowedHosts ...string) (ReleaseAsset, error) {
	osName, archName, err := normalizeReleasePlatform(goos, goarch)
	if err != nil {
		return ReleaseAsset{}, err
	}
	if _, err := validateHTTPSURL(feedURL, false, allowedHosts...); err != nil {
		return ReleaseAsset{}, fmt.Errorf("invalid manifest feed URL for %s: %w", serviceID, err)
	}
	if requireSig && len(pubKey) != ed25519.PublicKeySize {
		return ReleaseAsset{}, fmt.Errorf("signed runtime feed verification required for %s but no valid Ed25519 public key is configured", serviceID)
	}
	raw, err := fetchTextCapped(client, feedURL, 1<<20, "dev0-desktop")
	if err != nil {
		return ReleaseAsset{}, fmt.Errorf("fetch %s manifest feed: %w", serviceID, err)
	}
	if requireSig || len(pubKey) > 0 {
		resolvedSigURL := strings.TrimSpace(sigURL)
		if resolvedSigURL == "" {
			resolvedSigURL = feedURL + ".sig"
		}
		if _, err := validateHTTPSURL(resolvedSigURL, false, allowedHosts...); err != nil {
			return ReleaseAsset{}, fmt.Errorf("invalid manifest feed signature URL for %s: %w", serviceID, err)
		}
		sigRaw, err := fetchTextCapped(client, resolvedSigURL, 4<<10, "dev0-desktop")
		if err != nil {
			return ReleaseAsset{}, fmt.Errorf("fetch %s manifest feed signature: %w", serviceID, err)
		}
		if err := VerifyRuntimeFeedSignature([]byte(raw), sigRaw, pubKey); err != nil {
			return ReleaseAsset{}, fmt.Errorf("%s manifest feed rejected: %w", serviceID, err)
		}
	}
	var manifest RuntimeFeedManifest
	if err := json.Unmarshal([]byte(raw), &manifest); err != nil {
		return ReleaseAsset{}, fmt.Errorf("decode %s manifest feed: %w", serviceID, err)
	}
	for _, rel := range manifest.Releases {
		if !strings.EqualFold(rel.OS, osName) || !strings.EqualFold(rel.Arch, archName) {
			continue
		}
		ver := strings.TrimPrefix(strings.TrimSpace(rel.Version), "v")
		if ver == "" || strings.Contains(ver, "..") || strings.ContainsAny(ver, `/\`) {
			return ReleaseAsset{}, fmt.Errorf("invalid %s release version %q in manifest feed", serviceID, rel.Version)
		}
		if _, err := validateHTTPSURL(rel.URL, false, allowedHosts...); err != nil {
			return ReleaseAsset{}, fmt.Errorf("invalid %s asset URL in manifest feed: %w", serviceID, err)
		}
		sum, err := parseSHA256Hex(rel.SHA256)
		if err != nil {
			return ReleaseAsset{}, fmt.Errorf("missing or invalid SHA-256 checksum for %s %s (%s/%s): %w", serviceID, ver, osName, archName, err)
		}
		return ReleaseAsset{
			ServiceID: serviceID,
			Version:   ver,
			OS:        osName,
			Arch:      archName,
			URL:       strings.TrimSpace(rel.URL),
			SHA256:    sum,
			PageURL:   pageURL,
		}, nil
	}
	return ReleaseAsset{}, fmt.Errorf("no verified %s release found for %s/%s in manifest feed", serviceID, osName, archName)
}
