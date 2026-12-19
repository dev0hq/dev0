package config

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"

	"golang.org/x/crypto/scrypt"
)

type encryptedEnvelope struct {
	Version int    `json:"version"`
	Salt    string `json:"salt"`
	Nonce   string `json:"nonce"`
	Payload string `json:"payload"`
}

const (
	minEncryptPassphraseLen = 12
	minDecryptPassphraseLen = minEncryptPassphraseLen
	maxEncryptedBlobBytes   = 4 << 20 // 4 MiB
	scryptSaltLen           = 16
	expectedGCMNonceLen     = 12
)

// EncryptProfile encrypts JSON bytes with AES-256-GCM using a key derived via scrypt.
func EncryptProfile(plainJSON []byte, passphrase string) ([]byte, error) {
	if len(passphrase) < minEncryptPassphraseLen {
		return nil, fmt.Errorf("passphrase must be at least %d characters", minEncryptPassphraseLen)
	}
	salt := make([]byte, 16)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return nil, err
	}
	key, err := scrypt.Key([]byte(passphrase), salt, 32768, 8, 1, 32)
	if err != nil {
		return nil, err
	}
	defer clear(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	sealed := gcm.Seal(nil, nonce, plainJSON, nil)
	env := encryptedEnvelope{
		Version: 1,
		Salt:    base64.StdEncoding.EncodeToString(salt),
		Nonce:   base64.StdEncoding.EncodeToString(nonce),
		Payload: base64.StdEncoding.EncodeToString(sealed),
	}
	return json.MarshalIndent(env, "", "  ")
}

// DecryptProfile verifies the passphrase and decrypts an AES-256-GCM .dev0profile envelope.
func DecryptProfile(blob []byte, passphrase string) ([]byte, error) {
	if len(passphrase) < minDecryptPassphraseLen {
		return nil, fmt.Errorf("passphrase must be at least %d characters", minDecryptPassphraseLen)
	}
	if len(blob) > maxEncryptedBlobBytes {
		return nil, fmt.Errorf("profile exceeds %d MiB limit", maxEncryptedBlobBytes>>20)
	}
	var env encryptedEnvelope
	if err := json.Unmarshal(blob, &env); err != nil {
		return nil, fmt.Errorf("invalid profile format: %w", err)
	}
	if env.Version != 1 {
		return nil, fmt.Errorf("unsupported profile version %d", env.Version)
	}
	salt, err := base64.StdEncoding.DecodeString(env.Salt)
	if err != nil {
		return nil, err
	}
	if len(salt) != scryptSaltLen {
		return nil, fmt.Errorf("invalid salt length %d", len(salt))
	}
	nonce, err := base64.StdEncoding.DecodeString(env.Nonce)
	if err != nil {
		return nil, err
	}
	if len(nonce) != expectedGCMNonceLen {
		return nil, fmt.Errorf("invalid nonce length %d", len(nonce))
	}
	sealed, err := base64.StdEncoding.DecodeString(env.Payload)
	if err != nil {
		return nil, err
	}
	key, err := scrypt.Key([]byte(passphrase), salt, 32768, 8, 1, 32)
	if err != nil {
		return nil, err
	}
	defer clear(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(nonce) != gcm.NonceSize() {
		return nil, fmt.Errorf("invalid nonce length %d", len(nonce))
	}
	plain, err := gcm.Open(nil, nonce, sealed, nil)
	if err != nil {
		return nil, fmt.Errorf("decryption failed (wrong passphrase or corrupted file)")
	}
	return plain, nil
}
