package db

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"fmt"
	"strings"

	"github.com/dev0hq/dev0/internal/fsutil"

	"golang.org/x/crypto/scrypt"
)

const (
	encBackupMagic   = "DEV0ENC1"
	encBackupSaltLen = 16
	encBackupNonce   = 12
	encBackupKeyLen  = 32
	encBackupTagLen  = 16
	encBackupMinLen  = len(encBackupMagic) + encBackupSaltLen + encBackupNonce + encBackupTagLen
	encBackupMaxFile = 128 << 20 // 128 MiB encrypted backup cap

	encScryptN = 32768
	encScryptR = 8
	encScryptP = 1
)

func deriveBackupKey(passphrase string, salt []byte) ([]byte, error) {
	if strings.TrimSpace(passphrase) == "" {
		return nil, fmt.Errorf("backup encryption passphrase is required")
	}
	key, err := scrypt.Key([]byte(passphrase), salt, encScryptN, encScryptR, encScryptP, encBackupKeyLen)
	if err != nil {
		return nil, fmt.Errorf("derive backup encryption key: %w", err)
	}
	return key, nil
}

// DecryptBackupBytes validates the legacy DEV0ENC1 envelope and decrypts it for backward-compatible restores.
// All new encrypted backup writes use DEV0ENC2 streaming chunked AEAD via EncryptBackupStream / WriteEncryptedBackupStreamFile.
func DecryptBackupBytes(blob []byte, passphrase string) ([]byte, error) {
	if strings.TrimSpace(passphrase) == "" {
		return nil, fmt.Errorf("backup decryption passphrase is required")
	}
	if len(blob) < encBackupMinLen {
		return nil, fmt.Errorf("encrypted backup is too short or corrupted")
	}
	if !bytes.Equal(blob[:len(encBackupMagic)], []byte(encBackupMagic)) {
		return nil, fmt.Errorf("invalid encrypted backup header")
	}
	aadLen := len(encBackupMagic) + encBackupSaltLen
	salt := blob[len(encBackupMagic):aadLen]
	nonce := blob[aadLen : aadLen+encBackupNonce]
	ciphertext := blob[aadLen+encBackupNonce:]

	key, err := deriveBackupKey(passphrase, salt)
	if err != nil {
		return nil, err
	}
	defer clear(key)

	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("init backup cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("init backup gcm: %w", err)
	}
	plain, err := gcm.Open(nil, nonce, ciphertext, blob[:aadLen])
	if err != nil {
		return nil, fmt.Errorf("decrypt backup failed: wrong passphrase or corrupted file")
	}
	return plain, nil
}

// ReadEncryptedBackupFile reads a capped encrypted backup file (DEV0ENC1 or DEV0ENC2) from disk and decrypts it.
func ReadEncryptedBackupFile(path, passphrase string) ([]byte, error) {
	clean := strings.TrimSpace(path)
	if clean == "" || strings.ContainsAny(clean, "\x00\r\n") {
		return nil, fmt.Errorf("invalid encrypted backup path")
	}
	blob, err := fsutil.ReadFileCapped(clean, encBackupMaxFile)
	if err != nil {
		return nil, fmt.Errorf("read encrypted backup: %w", err)
	}
	if isStreamV2Bytes(blob) {
		var out bytes.Buffer
		if _, err := DecryptBackupStream(bytes.NewReader(blob), &out, passphrase); err != nil {
			return nil, err
		}
		return out.Bytes(), nil
	}
	return DecryptBackupBytes(blob, passphrase)
}
