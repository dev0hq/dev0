package config

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestVaultRoundTrip(t *testing.T) {
	const pass = "correct-horse-battery-staple"
	secrets := map[string]string{
		"DB_PASSWORD": "super-secret-value-123",
		"API_TOKEN":   "tok_live_abc123",
	}

	blob1, err := EncryptVault(pass, secrets)
	if err != nil {
		t.Fatalf("EncryptVault: %v", err)
	}
	blob2, err := EncryptVault(pass, secrets)
	if err != nil {
		t.Fatalf("EncryptVault 2: %v", err)
	}
	if bytes.Equal(blob1, blob2) {
		t.Fatal("expected unique salt/nonce per encryption")
	}
	if bytes.Contains(blob1, []byte("super-secret-value-123")) || bytes.Contains(blob1, []byte("DB_PASSWORD")) {
		t.Fatal("plaintext secret leaked into vault blob")
	}

	got, err := DecryptVault(pass, blob1)
	if err != nil {
		t.Fatalf("DecryptVault: %v", err)
	}
	if len(got) != len(secrets) || got["DB_PASSWORD"] != secrets["DB_PASSWORD"] || got["API_TOKEN"] != secrets["API_TOKEN"] {
		t.Fatalf("round-trip mismatch: %+v", got)
	}

	// Nil map round-trips to empty non-nil map.
	emptyBlob, err := EncryptVault(pass, nil)
	if err != nil {
		t.Fatalf("EncryptVault empty: %v", err)
	}
	emptyGot, err := DecryptVault(pass, emptyBlob)
	if err != nil || emptyGot == nil || len(emptyGot) != 0 {
		t.Fatalf("unexpected empty vault result: %+v (%v)", emptyGot, err)
	}
}

func TestVaultRejectsInvalidInputs(t *testing.T) {
	const pass = "strong-vault-passphrase"

	if _, err := EncryptVault("short", map[string]string{"A": "1"}); err == nil {
		t.Fatal("expected short passphrase error on encrypt")
	}
	if _, err := EncryptVault(pass, map[string]string{"": "1"}); err == nil {
		t.Fatal("expected empty key error")
	}
	if _, err := EncryptVault(pass, map[string]string{"BAD\nKEY": "1"}); err == nil {
		t.Fatal("expected newline key error")
	}

	blob, err := EncryptVault(pass, map[string]string{"K": "V"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecryptVault("short", blob); err == nil {
		t.Fatal("expected short passphrase error on decrypt")
	}
	if _, err := DecryptVault("wrong-passphrase-value", blob); err == nil {
		t.Fatal("expected wrong passphrase error")
	}
	if _, err := DecryptVault(pass, blob[:vaultMinBlobLen-1]); err == nil {
		t.Fatal("expected truncated blob error")
	}
	if _, err := DecryptVault(pass, make([]byte, MaxVaultBytes+1)); err == nil {
		t.Fatal("expected oversized blob error")
	}

	// Bad magic
	badMagic := append([]byte(nil), blob...)
	badMagic[0] ^= 0xff
	if _, err := DecryptVault(pass, badMagic); err == nil {
		t.Fatal("expected bad magic error")
	}
	// Bad version
	badVer := append([]byte(nil), blob...)
	badVer[len(vaultMagic)] = 99
	if _, err := DecryptVault(pass, badVer); err == nil {
		t.Fatal("expected bad version error")
	}
	// Tampered ciphertext
	tampered := append([]byte(nil), blob...)
	tampered[len(tampered)-1] ^= 0x01
	if _, err := DecryptVault(pass, tampered); err == nil {
		t.Fatal("expected tampered ciphertext error")
	}
	// Tampered salt (authenticated via AAD and changes derived key)
	badSalt := append([]byte(nil), blob...)
	badSalt[len(vaultMagic)+1] ^= 0x01
	if _, err := DecryptVault(pass, badSalt); err == nil {
		t.Fatal("expected tampered salt error")
	}
}

func TestVaultFileNoPlaintextOnDisk(t *testing.T) {
	const pass = "file-vault-passphrase-2026"
	path := filepath.Join(t.TempDir(), ".dev0.vault")
	secrets := map[string]string{"STRIPE_SECRET": "sk_test_never_plaintext"}

	if err := SaveVaultFile(path, pass, secrets); err != nil {
		t.Fatalf("SaveVaultFile: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte("sk_test_never_plaintext")) || bytes.Contains(raw, []byte("STRIPE_SECRET")) {
		t.Fatal("plaintext secret written to disk")
	}
	got, err := LoadVaultFile(path, pass)
	if err != nil {
		t.Fatalf("LoadVaultFile: %v", err)
	}
	if got["STRIPE_SECRET"] != "sk_test_never_plaintext" {
		t.Fatalf("unexpected secret: %+v", got)
	}
}

func FuzzVaultEnvelope(f *testing.F) {
	f.Add("correct-horse-battery-staple", []byte{})
	f.Add("short", []byte("DEV0VLT\x00\x01"))
	f.Add("correct-horse-battery-staple", []byte("DEV0VLT\x00\x02"+string(make([]byte, 64))))
	f.Add("correct-horse-battery-staple", []byte("BADMAGIC\x01"+string(make([]byte, 64))))
	if sample, err := EncryptVault("correct-horse-battery-staple", map[string]string{"A": "B"}); err == nil {
		f.Add("correct-horse-battery-staple", sample)
	}
	f.Fuzz(func(_ *testing.T, passphrase string, blob []byte) {
		_, _ = DecryptVault(passphrase, blob)
	})
}
