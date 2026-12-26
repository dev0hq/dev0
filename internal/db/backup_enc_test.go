package db

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// encryptTestDEV0ENC1 constructs legacy DEV0ENC1 blobs solely for backward-compatible decrypt/restore tests.
func encryptTestDEV0ENC1(t *testing.T, plain []byte, passphrase string) []byte {
	t.Helper()
	salt := make([]byte, encBackupSaltLen)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		t.Fatal(err)
	}
	nonce := make([]byte, encBackupNonce)
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		t.Fatal(err)
	}
	key, err := deriveBackupKey(passphrase, salt)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	aadLen := len(encBackupMagic) + encBackupSaltLen
	out := make([]byte, aadLen+encBackupNonce, aadLen+encBackupNonce+len(plain)+encBackupTagLen)
	copy(out, encBackupMagic)
	copy(out[len(encBackupMagic):], salt)
	copy(out[aadLen:], nonce)
	return append(out, gcm.Seal(nil, nonce, plain, out[:aadLen])...)
}

func TestDecryptLegacyDEV0ENC1BytesRoundTrip(t *testing.T) {
	plain := []byte("INSERT INTO users (id, email) VALUES (1, 'alice@example.com');\n")
	pass := "correct-horse-battery-staple"

	blob := encryptTestDEV0ENC1(t, plain, pass)
	if !bytes.HasPrefix(blob, []byte(encBackupMagic)) {
		t.Fatalf("expected DEV0ENC1 prefix, got %q", blob[:8])
	}
	if bytes.Contains(blob, plain) {
		t.Fatal("encrypted blob must not contain plaintext")
	}

	got, err := DecryptBackupBytes(blob, pass)
	if err != nil {
		t.Fatalf("DecryptBackupBytes: %v", err)
	}
	if !bytes.Equal(got, plain) {
		t.Fatalf("round-trip mismatch: got %q want %q", got, plain)
	}

	// Wrong passphrase fails.
	if _, err := DecryptBackupBytes(blob, "wrong-passphrase"); err == nil {
		t.Fatal("expected error with wrong passphrase")
	}

	// Tampered ciphertext fails.
	tampered := bytes.Clone(blob)
	tampered[len(tampered)-1] ^= 0xFF
	if _, err := DecryptBackupBytes(tampered, pass); err == nil {
		t.Fatal("expected error on tampered ciphertext")
	}

	// Tampered salt (AAD) fails.
	tamperedSalt := bytes.Clone(blob)
	tamperedSalt[len(encBackupMagic)] ^= 0x01
	if _, err := DecryptBackupBytes(tamperedSalt, pass); err == nil {
		t.Fatal("expected error on tampered salt")
	}

	// Empty passphrase / short / wrong magic fail.
	if _, err := DecryptBackupBytes(blob, ""); err == nil {
		t.Fatal("expected error for empty passphrase on decrypt")
	}
	if _, err := DecryptBackupBytes([]byte("DEV0ENC1tiny"), pass); err == nil {
		t.Fatal("expected error for short blob")
	}
	badMagic := bytes.Clone(blob)
	badMagic[0] = 'X'
	if _, err := DecryptBackupBytes(badMagic, pass); err == nil {
		t.Fatal("expected error for wrong magic header")
	}
}

func TestReadEncryptedBackupFileSupportsV1AndV2(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "dump.sql.gz.enc")
	plain := []byte{0x1f, 0x8b, 0x08, 0x00, 1, 2, 3, 4, 5, 6}
	pass := "s3cr3t-backup-pass"

	// Legacy v1 restore still works.
	if err := os.WriteFile(out, encryptTestDEV0ENC1(t, plain, pass), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := ReadEncryptedBackupFile(out, pass)
	if err != nil {
		t.Fatalf("ReadEncryptedBackupFile v1: %v", err)
	}
	if !bytes.Equal(got, plain) {
		t.Fatalf("file round-trip mismatch")
	}
	if _, err := ReadEncryptedBackupFile(out, "nope"); err == nil {
		t.Fatal("expected error on wrong passphrase")
	}

	// New writes use DEV0ENC2.
	outV2 := filepath.Join(dir, "dump-v2.sql.gz.enc")
	if _, err := WriteEncryptedBackupStreamFile(outV2, bytes.NewReader(plain), pass); err != nil {
		t.Fatalf("WriteEncryptedBackupStreamFile: %v", err)
	}
	info, err := DetectEncryptedBackupFormat(outV2)
	if err != nil || info.Format != encStreamMagic {
		t.Fatalf("expected DEV0ENC2 format, got info=%+v err=%v", info, err)
	}
	gotV2, err := ReadEncryptedBackupFile(outV2, pass)
	if err != nil || !bytes.Equal(gotV2, plain) {
		t.Fatalf("ReadEncryptedBackupFile v2 mismatch: err=%v", err)
	}
}
