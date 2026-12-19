package config

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"testing"

	"golang.org/x/crypto/scrypt"
)

func TestEncryptDecryptProfile(t *testing.T) {
	plain := []byte(`{"theme":"dark","tld":"test"}`)
	enc, err := EncryptProfile(plain, "correct-horse")
	if err != nil {
		t.Fatal(err)
	}
	dec, err := DecryptProfile(enc, "correct-horse")
	if err != nil || string(dec) != string(plain) {
		t.Fatalf("roundtrip mismatch: %q (%v)", string(dec), err)
	}
	if _, err := DecryptProfile(enc, "wrong-pass"); err == nil {
		t.Fatal("expected decryption failure on wrong passphrase")
	}
	if _, err := EncryptProfile(plain, "short11char"); err == nil {
		t.Fatal("expected EncryptProfile to reject passphrase shorter than 12 chars")
	}
}

func TestDecryptProfileSupportsLegacySixCharPassphrase(t *testing.T) {
	plain := []byte(`{"theme":"light"}`)
	pass := "123456"
	salt := make([]byte, scryptSaltLen)
	_, _ = io.ReadFull(rand.Reader, salt)
	key, err := scrypt.Key([]byte(pass), salt, 32768, 8, 1, 32)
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
	nonce := make([]byte, gcm.NonceSize())
	_, _ = io.ReadFull(rand.Reader, nonce)
	blob, err := json.Marshal(encryptedEnvelope{
		Version: 1,
		Salt:    base64.StdEncoding.EncodeToString(salt),
		Nonce:   base64.StdEncoding.EncodeToString(nonce),
		Payload: base64.StdEncoding.EncodeToString(gcm.Seal(nil, nonce, plain, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecryptProfile(blob, pass)
	if err != nil || string(got) != string(plain) {
		t.Fatalf("legacy 6-char decrypt failed: %q (%v)", string(got), err)
	}
	if _, err := DecryptProfile(blob, "12345"); err == nil {
		t.Fatal("expected DecryptProfile to reject passphrase shorter than 6 chars")
	}
}

func TestDecryptProfileRejectsInvalidEnvelopeBeforeScrypt(t *testing.T) {
	cases := []struct {
		name string
		env  encryptedEnvelope
	}{
		{
			name: "bad version",
			env: encryptedEnvelope{
				Version: 2,
				Salt:    base64.StdEncoding.EncodeToString(make([]byte, 16)),
				Nonce:   base64.StdEncoding.EncodeToString(make([]byte, 12)),
				Payload: base64.StdEncoding.EncodeToString([]byte("x")),
			},
		},
		{
			name: "bad salt",
			env: encryptedEnvelope{
				Version: 1,
				Salt:    base64.StdEncoding.EncodeToString(make([]byte, 8)),
				Nonce:   base64.StdEncoding.EncodeToString(make([]byte, 12)),
				Payload: base64.StdEncoding.EncodeToString([]byte("x")),
			},
		},
		{
			name: "bad nonce",
			env: encryptedEnvelope{
				Version: 1,
				Salt:    base64.StdEncoding.EncodeToString(make([]byte, 16)),
				Nonce:   base64.StdEncoding.EncodeToString(make([]byte, 4)),
				Payload: base64.StdEncoding.EncodeToString([]byte("x")),
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			blob, _ := json.Marshal(tc.env)
			if _, err := DecryptProfile(blob, "correct-horse"); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}
