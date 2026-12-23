package db

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestEncryptDecryptBackupBytesRoundTrip(t *testing.T) {
	plain := []byte("INSERT INTO users (id, email) VALUES (1, 'alice@example.com');\n")
	pass := "correct-horse-battery-staple"

	blob, err := EncryptBackupBytes(plain, pass)
	if err != nil {
		t.Fatalf("EncryptBackupBytes: %v", err)
	}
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
	if _, err := EncryptBackupBytes(plain, ""); err == nil {
		t.Fatal("expected error for empty passphrase on encrypt")
	}
	if _, err := EncryptBackupBytes(plain, "   "); err == nil {
		t.Fatal("expected error for whitespace passphrase on encrypt")
	}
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

func TestWriteReadEncryptedBackupFileAtomic(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "dump.sql.gz.enc")
	plain := []byte{0x1f, 0x8b, 0x08, 0x00, 1, 2, 3, 4, 5, 6}
	pass := "s3cr3t-backup-pass"

	if err := WriteEncryptedBackupFile(out, plain, pass); err != nil {
		t.Fatalf("WriteEncryptedBackupFile: %v", err)
	}
	st, err := os.Stat(out)
	if err != nil {
		t.Fatalf("stat encrypted backup: %v", err)
	}
	if st.Size() < int64(encBackupMinLen) {
		t.Fatalf("unexpected encrypted file size: %d", st.Size())
	}

	got, err := ReadEncryptedBackupFile(out, pass)
	if err != nil {
		t.Fatalf("ReadEncryptedBackupFile: %v", err)
	}
	if !bytes.Equal(got, plain) {
		t.Fatalf("file round-trip mismatch")
	}
	if _, err := ReadEncryptedBackupFile(out, "nope"); err == nil {
		t.Fatal("expected error on wrong passphrase")
	}
}
