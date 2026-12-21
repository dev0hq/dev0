package config

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/crypto/scrypt"

	"github.com/dev0hq/dev0/internal/fsutil"
)

const (
	vaultMagic           = "DEV0VLT\x00"
	vaultVersion    byte = 1
	vaultSaltLen         = 16
	vaultNonceLen        = 12
	vaultTagLen          = 16
	vaultKeyLen          = 32
	vaultScryptN         = 32768
	vaultScryptR         = 8
	vaultScryptP         = 1
	vaultMinPassLen      = 12
	vaultHeaderLen       = len(vaultMagic) + 1 + vaultSaltLen + vaultNonceLen
	vaultMinBlobLen      = vaultHeaderLen + vaultTagLen

	// MaxVaultBytes enforces a strict 1 MiB cap on encrypted .dev0.vault payloads.
	MaxVaultBytes = 1 << 20
	// WorkspaceVaultFilename is the encrypted team secrets bundle stored alongside .dev0.json.
	WorkspaceVaultFilename = ".dev0.vault"
)

// EncryptVault seals a workspace secret map into a binary .dev0.vault envelope
// using scrypt key derivation and AES-256-GCM with the header authenticated as AAD.
// Plaintext secrets are never written to disk and derived keys are zeroed on return.
func EncryptVault(passphrase string, secrets map[string]string) ([]byte, error) {
	if len(passphrase) < vaultMinPassLen {
		return nil, fmt.Errorf("vault passphrase must be at least %d characters", vaultMinPassLen)
	}
	clean := make(map[string]string, len(secrets))
	for k, v := range secrets {
		if k == "" || strings.ContainsAny(k, "\x00\r\n") {
			return nil, fmt.Errorf("invalid vault secret key %q", k)
		}
		clean[k] = v
	}

	plain, err := json.Marshal(clean)
	if err != nil {
		return nil, fmt.Errorf("marshal vault secrets: %w", err)
	}
	defer clear(plain)
	if len(plain) > MaxVaultBytes-vaultMinBlobLen {
		return nil, fmt.Errorf("vault plaintext exceeds %d byte limit", MaxVaultBytes-vaultMinBlobLen)
	}

	salt := make([]byte, vaultSaltLen)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return nil, fmt.Errorf("generate vault salt: %w", err)
	}
	nonce := make([]byte, vaultNonceLen)
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, fmt.Errorf("generate vault nonce: %w", err)
	}

	key, err := scrypt.Key([]byte(passphrase), salt, vaultScryptN, vaultScryptR, vaultScryptP, vaultKeyLen)
	if err != nil {
		return nil, fmt.Errorf("derive vault key: %w", err)
	}
	defer clear(key)

	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("create vault cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("create vault gcm: %w", err)
	}

	out := make([]byte, vaultHeaderLen, vaultHeaderLen+len(plain)+vaultTagLen)
	copy(out, vaultMagic)
	out[len(vaultMagic)] = vaultVersion
	copy(out[len(vaultMagic)+1:], salt)
	copy(out[len(vaultMagic)+1+vaultSaltLen:], nonce)

	// Authenticate the header (magic, version, salt, nonce) as GCM AAD.
	out = gcm.Seal(out, nonce, plain, out[:vaultHeaderLen])
	if len(out) > MaxVaultBytes {
		return nil, fmt.Errorf("vault exceeds %d MiB limit", MaxVaultBytes>>20)
	}
	return out, nil
}

// DecryptVault validates the envelope header and decrypts a .dev0.vault bundle.
// Size, magic, version, and passphrase checks run before invoking scrypt.
func DecryptVault(passphrase string, blob []byte) (map[string]string, error) {
	if len(passphrase) < vaultMinPassLen {
		return nil, fmt.Errorf("vault passphrase must be at least %d characters", vaultMinPassLen)
	}
	if len(blob) > MaxVaultBytes {
		return nil, fmt.Errorf("vault exceeds %d MiB limit", MaxVaultBytes>>20)
	}
	if len(blob) < vaultMinBlobLen {
		return nil, fmt.Errorf("invalid vault format: truncated envelope")
	}
	if !bytes.Equal(blob[:len(vaultMagic)], []byte(vaultMagic)) {
		return nil, fmt.Errorf("invalid vault format: bad magic header")
	}
	if blob[len(vaultMagic)] != vaultVersion {
		return nil, fmt.Errorf("unsupported vault version %d", blob[len(vaultMagic)])
	}

	header := blob[:vaultHeaderLen]
	saltStart := len(vaultMagic) + 1
	salt := blob[saltStart : saltStart+vaultSaltLen]
	nonceStart := saltStart + vaultSaltLen
	nonce := blob[nonceStart : nonceStart+vaultNonceLen]
	ciphertext := blob[vaultHeaderLen:]

	key, err := scrypt.Key([]byte(passphrase), salt, vaultScryptN, vaultScryptR, vaultScryptP, vaultKeyLen)
	if err != nil {
		return nil, fmt.Errorf("derive vault key: %w", err)
	}
	defer clear(key)

	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("create vault cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("create vault gcm: %w", err)
	}
	if len(nonce) != gcm.NonceSize() {
		return nil, fmt.Errorf("invalid vault nonce length %d", len(nonce))
	}

	plain, err := gcm.Open(nil, nonce, ciphertext, header)
	if err != nil {
		return nil, fmt.Errorf("vault decryption failed (wrong passphrase or corrupted file)")
	}
	defer clear(plain)

	var secrets map[string]string
	if err := json.Unmarshal(plain, &secrets); err != nil {
		return nil, fmt.Errorf("invalid vault payload: %w", err)
	}
	if secrets == nil {
		return nil, fmt.Errorf("invalid vault payload: expected object")
	}
	return secrets, nil
}

// SaveVaultFile encrypts secrets and writes them atomically with mode 0600.
func SaveVaultFile(path, passphrase string, secrets map[string]string) error {
	blob, err := EncryptVault(passphrase, secrets)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return fsutil.WriteAtomicTemp(dir, ".dev0.vault-*.tmp", path, blob, 0o600)
}

// InspectVaultFile checks whether <projectDir>/.dev0.vault exists as a regular non-symlink file
// without reading or decrypting its contents.
func InspectVaultFile(projectDir string) (exists bool, sizeBytes int64, err error) {
	p := filepath.Join(projectDir, WorkspaceVaultFilename)
	info, lerr := os.Lstat(p)
	if lerr != nil {
		if os.IsNotExist(lerr) {
			return false, 0, nil
		}
		return false, 0, lerr
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return false, 0, fmt.Errorf("refusing symlinked %s", WorkspaceVaultFilename)
	}
	if !info.Mode().IsRegular() {
		return false, 0, fmt.Errorf("%s must be a regular file", WorkspaceVaultFilename)
	}
	return true, info.Size(), nil
}

// LoadVaultFile reads a regular non-symlink vault file (capped at 1 MiB) and decrypts it.
func LoadVaultFile(path, passphrase string) (map[string]string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("vault file %s must be a regular non-symlink file", path)
	}
	blob, err := fsutil.ReadFileCapped(path, MaxVaultBytes)
	if err != nil {
		return nil, err
	}
	return DecryptVault(passphrase, blob)
}
