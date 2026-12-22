package ssh

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"

	xssh "golang.org/x/crypto/ssh"
)

const (
	// KeyTypeSKEd25519 is the OpenSSH FIDO2/U2F Ed25519 security key algorithm identifier.
	KeyTypeSKEd25519 = "sk-ssh-ed25519@openssh.com"
	// KeyTypeSKECDSA is the OpenSSH FIDO2/U2F ECDSA P-256 security key algorithm identifier.
	KeyTypeSKECDSA = "sk-ecdsa-sha2-nistp256@openssh.com"
	// KeyTypeSKEd25519Cert is the OpenSSH certificate variant for FIDO2 Ed25519 keys.
	KeyTypeSKEd25519Cert = "sk-ssh-ed25519-cert-v01@openssh.com"
	// KeyTypeSKECDSACert is the OpenSSH certificate variant for FIDO2 ECDSA keys.
	KeyTypeSKECDSACert = "sk-ecdsa-sha2-nistp256-cert-v01@openssh.com"

	// AuthTypeFIDO2 designates hardware security key authentication backed by an SSH agent.
	AuthTypeFIDO2 = "fido2"
)

// KeyInfo describes an inspected SSH key file (public or private), including FIDO2 metadata.
type KeyInfo struct {
	Path          string `json:"path,omitempty"`
	KeyType       string `json:"keyType"`
	Fingerprint   string `json:"fingerprint,omitempty"`
	Comment       string `json:"comment,omitempty"`
	Application   string `json:"application,omitempty"`
	IsFIDO2       bool   `json:"isFido2"`
	RequiresTouch bool   `json:"requiresTouch"`
}

// IsFIDO2KeyType reports whether keyType is an OpenSSH FIDO2 hardware security key algorithm.
func IsFIDO2KeyType(keyType string) bool {
	switch strings.TrimSpace(keyType) {
	case KeyTypeSKEd25519, KeyTypeSKECDSA, KeyTypeSKEd25519Cert, KeyTypeSKECDSACert:
		return true
	default:
		return false
	}
}

// InspectPublicKey parses an OpenSSH authorized_keys / .pub line (including sk-* FIDO2 keys).
func InspectPublicKey(raw []byte) (KeyInfo, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return KeyInfo{}, errors.New("empty SSH public key")
	}
	pub, comment, _, _, err := xssh.ParseAuthorizedKey(trimmed)
	if err != nil {
		return KeyInfo{}, fmt.Errorf("parse SSH public key: %w", err)
	}
	kt := pub.Type()
	info := KeyInfo{
		KeyType:       kt,
		Fingerprint:   xssh.FingerprintSHA256(pub),
		Comment:       strings.TrimSpace(comment),
		IsFIDO2:       IsFIDO2KeyType(kt),
		RequiresTouch: IsFIDO2KeyType(kt),
	}
	if info.IsFIDO2 {
		info.Application = extractFIDO2Application(pub.Marshal())
	}
	return info, nil
}

// extractFIDO2Application reads the trailing SSH string application identifier (typically "ssh:")
// from a marshaled sk-ssh-ed25519@openssh.com or sk-ecdsa-sha2-nistp256@openssh.com wire blob.
func extractFIDO2Application(wire []byte) string {
	readStr := func(b []byte) ([]byte, []byte, bool) {
		if len(b) < 4 {
			return nil, nil, false
		}
		n := binary.BigEndian.Uint32(b[:4])
		b = b[4:]
		if uint64(n) > uint64(len(b)) {
			return nil, nil, false
		}
		return b[:n], b[n:], true
	}
	kt, rest, ok := readStr(wire)
	if !ok {
		return ""
	}
	switch string(kt) {
	case KeyTypeSKEd25519:
		// keytype | pk(32) | application
		_, rest, ok = readStr(rest)
		if !ok {
			return ""
		}
		app, _, ok := readStr(rest)
		if !ok {
			return ""
		}
		return string(app)
	case KeyTypeSKECDSA:
		// keytype | curve | q | application
		_, rest, ok = readStr(rest)
		if !ok {
			return ""
		}
		_, rest, ok = readStr(rest)
		if !ok {
			return ""
		}
		app, _, ok := readStr(rest)
		if !ok {
			return ""
		}
		return string(app)
	default:
		return ""
	}
}

// InspectPrivateKeyBytes detects key type metadata from an OpenSSH private key PEM blob,
// specifically recognizing FIDO2 sk-* hardware key handles whose private material lives on the token.
func InspectPrivateKeyBytes(raw []byte) (KeyInfo, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return KeyInfo{}, errors.New("empty SSH key")
	}
	// If caller passed a .pub file directly, parse as public key.
	if !bytes.HasPrefix(trimmed, []byte("-----BEGIN ")) {
		return InspectPublicKey(trimmed)
	}
	block, _ := pem.Decode(trimmed)
	if block == nil {
		return KeyInfo{}, errors.New("invalid PEM SSH key")
	}
	if block.Type == "OPENSSH PRIVATE KEY" {
		if info, ok := parseOpenSSHPrivatePublicSection(block.Bytes); ok {
			return info, nil
		}
	}
	signer, err := xssh.ParsePrivateKey(trimmed)
	if err == nil {
		pub := signer.PublicKey()
		kt := pub.Type()
		return KeyInfo{
			KeyType:       kt,
			Fingerprint:   xssh.FingerprintSHA256(pub),
			IsFIDO2:       IsFIDO2KeyType(kt),
			RequiresTouch: IsFIDO2KeyType(kt),
		}, nil
	}
	// Encrypted non-FIDO2 private keys still fail ParsePrivateKey with PassphraseMissingError.
	var ppErr *xssh.PassphraseMissingError
	if errors.As(err, &ppErr) && ppErr.PublicKey != nil {
		pub := ppErr.PublicKey
		kt := pub.Type()
		return KeyInfo{
			KeyType:       kt,
			Fingerprint:   xssh.FingerprintSHA256(pub),
			IsFIDO2:       IsFIDO2KeyType(kt),
			RequiresTouch: IsFIDO2KeyType(kt),
		}, nil
	}
	return KeyInfo{}, fmt.Errorf("inspect SSH private key: %w", err)
}

// parseOpenSSHPrivatePublicSection extracts the unencrypted public key section from an
// openssh-key-v1 private key file (which is always stored in the clear even for encrypted or FIDO2 keys).
func parseOpenSSHPrivatePublicSection(blob []byte) (KeyInfo, bool) {
	const magic = "openssh-key-v1\x00"
	if !bytes.HasPrefix(blob, []byte(magic)) {
		return KeyInfo{}, false
	}
	rest := blob[len(magic):]
	readStr := func(b []byte) ([]byte, []byte, bool) {
		if len(b) < 4 {
			return nil, nil, false
		}
		n := binary.BigEndian.Uint32(b[:4])
		b = b[4:]
		if uint64(n) > uint64(len(b)) {
			return nil, nil, false
		}
		return b[:n], b[n:], true
	}
	// ciphername, kdfname, kdfoptions
	for i := 0; i < 3; i++ {
		var ok bool
		_, rest, ok = readStr(rest)
		if !ok {
			return KeyInfo{}, false
		}
	}
	if len(rest) < 4 {
		return KeyInfo{}, false
	}
	numKeys := binary.BigEndian.Uint32(rest[:4])
	rest = rest[4:]
	if numKeys < 1 {
		return KeyInfo{}, false
	}
	pubBlob, _, ok := readStr(rest)
	if !ok || len(pubBlob) == 0 {
		return KeyInfo{}, false
	}
	pub, err := xssh.ParsePublicKey(pubBlob)
	if err != nil {
		return KeyInfo{}, false
	}
	kt := pub.Type()
	info := KeyInfo{
		KeyType:       kt,
		Fingerprint:   xssh.FingerprintSHA256(pub),
		IsFIDO2:       IsFIDO2KeyType(kt),
		RequiresTouch: IsFIDO2KeyType(kt),
	}
	if info.IsFIDO2 {
		info.Application = extractFIDO2Application(pubBlob)
	}
	return info, true
}

// InspectKeyFile reads keyPath (bounded to 64 KiB) and inspects its key type and FIDO2 status.
// If keyPath is a private key without a comment, it also checks a sibling .pub file for comment metadata.
func InspectKeyFile(keyPath string) (KeyInfo, error) {
	clean := strings.TrimSpace(keyPath)
	if clean == "" {
		return KeyInfo{}, errors.New("SSH key path is required")
	}
	raw, err := readBoundedSSHKey(clean)
	if err != nil {
		return KeyInfo{}, err
	}
	info, err := InspectPrivateKeyBytes(raw)
	if err != nil {
		// Fallback to sibling .pub if private key format is unrecognized (e.g. legacy encrypted PEM).
		if pubRaw, perr := readBoundedSSHKey(clean + ".pub"); perr == nil {
			if pubInfo, piErr := InspectPublicKey(pubRaw); piErr == nil {
				pubInfo.Path = clean
				return pubInfo, nil
			}
		}
		return KeyInfo{}, err
	}
	info.Path = clean
	if info.Comment == "" && !strings.HasSuffix(strings.ToLower(clean), ".pub") {
		if pubRaw, perr := readBoundedSSHKey(clean + ".pub"); perr == nil {
			if pubInfo, piErr := InspectPublicKey(pubRaw); piErr == nil && pubInfo.Comment != "" {
				info.Comment = pubInfo.Comment
			}
		}
	}
	return info, nil
}

// FormatFIDO2AuthorizedLine formats a wire-encoded FIDO2 public key line for tests or inspection.
func FormatFIDO2AuthorizedLine(keyType string, wireBlob []byte, comment string) string {
	line := keyType + " " + base64.StdEncoding.EncodeToString(wireBlob)
	if c := strings.TrimSpace(comment); c != "" {
		line += " " + c
	}
	return line
}
