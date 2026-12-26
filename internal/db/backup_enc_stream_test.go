package db

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEncryptDecryptBackupStreamMultiChunkRoundTrip(t *testing.T) {
	// Generate > 5 chunks of incompressible pseudo-random bytes so multi-chunk nonce/AAD sequencing is exercised.
	plain := make([]byte, 5*1024+321)
	if _, err := rand.Read(plain); err != nil {
		t.Fatalf("rand.Read: %v", err)
	}
	pass := "stream-v2-strong-passphrase"

	var enc bytes.Buffer
	written, err := EncryptBackupStreamWithChunkSize(bytes.NewReader(plain), &enc, pass, 1024)
	if err != nil {
		t.Fatalf("EncryptBackupStreamWithChunkSize: %v", err)
	}
	if written != int64(len(plain)) {
		t.Fatalf("expected written=%d got %d", len(plain), written)
	}
	if !bytes.HasPrefix(enc.Bytes(), []byte(encStreamMagic)) {
		t.Fatalf("expected DEV0ENC2 magic header, got %q", enc.Bytes()[:8])
	}

	var dec bytes.Buffer
	gotN, err := DecryptBackupStream(bytes.NewReader(enc.Bytes()), &dec, pass)
	if err != nil {
		t.Fatalf("DecryptBackupStream: %v", err)
	}
	if gotN != int64(len(plain)) || !bytes.Equal(dec.Bytes(), plain) {
		t.Fatalf("stream round-trip mismatch: gotN=%d want=%d", gotN, len(plain))
	}

	// Empty plaintext & exact chunk-size multiple round-trips.
	for _, size := range []int{0, 1024, 2048} {
		sample := bytes.Repeat([]byte("A"), size)
		var e, d bytes.Buffer
		if _, err := EncryptBackupStreamWithChunkSize(bytes.NewReader(sample), &e, pass, 1024); err != nil {
			t.Fatalf("size=%d encrypt: %v", size, err)
		}
		if _, err := DecryptBackupStream(bytes.NewReader(e.Bytes()), &d, pass); err != nil {
			t.Fatalf("size=%d decrypt: %v", size, err)
		}
		if !bytes.Equal(d.Bytes(), sample) {
			t.Fatalf("size=%d mismatch", size)
		}
	}
}

func TestDecryptBackupStreamCorruptedChunksAndTampering(t *testing.T) {
	plain := bytes.Repeat([]byte("row_data_0123456789abcdef\n"), 200) // ~5.2 KiB -> 6 chunks at 1 KiB
	pass := "tamper-check-pass"

	var enc bytes.Buffer
	if _, err := EncryptBackupStreamWithChunkSize(bytes.NewReader(plain), &enc, pass, 1024); err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	raw := enc.Bytes()

	// 1. Wrong passphrase fails immediately on chunk 0.
	var out bytes.Buffer
	if _, err := DecryptBackupStream(bytes.NewReader(raw), &out, "wrong"); err == nil {
		t.Fatal("expected error for wrong passphrase")
	}

	// 2. Corrupted byte inside header AAD (salt) fails auth.
	badHeader := bytes.Clone(raw)
	badHeader[len(encStreamMagic)] ^= 0x40
	if _, err := DecryptBackupStream(bytes.NewReader(badHeader), &bytes.Buffer{}, pass); err == nil {
		t.Fatal("expected error for tampered header salt")
	}

	// 3. Corrupted byte inside chunk 0 ciphertext fails auth.
	badChunk0 := bytes.Clone(raw)
	badChunk0[encStreamHeaderLen+encStreamRecordPrefixLen+10] ^= 0xFF
	if _, err := DecryptBackupStream(bytes.NewReader(badChunk0), &bytes.Buffer{}, pass); err == nil {
		t.Fatal("expected error for corrupted chunk 0")
	}

	// 4. Corrupted byte inside a middle chunk (chunk 2) fails with chunk index.
	chunk0Len := encStreamRecordPrefixLen + 1024 + encBackupTagLen
	badChunk2 := bytes.Clone(raw)
	badChunk2[encStreamHeaderLen+2*chunk0Len+encStreamRecordPrefixLen+5] ^= 0x01
	if _, err := DecryptBackupStream(bytes.NewReader(badChunk2), &bytes.Buffer{}, pass); err == nil || !strings.Contains(err.Error(), "chunk 2") {
		t.Fatalf("expected chunk 2 auth failure, got %v", err)
	}

	// 5. Truncated stream before final chunk fails.
	truncated := bytes.Clone(raw[:encStreamHeaderLen+chunk0Len])
	if _, err := DecryptBackupStream(bytes.NewReader(truncated), &bytes.Buffer{}, pass); err == nil {
		t.Fatal("expected error for truncated stream")
	}

	// 6. Trailing bytes appended after final chunk fail.
	trailing := append(bytes.Clone(raw), 0x00)
	if _, err := DecryptBackupStream(bytes.NewReader(trailing), &bytes.Buffer{}, pass); err == nil {
		t.Fatal("expected error for trailing data after final chunk")
	}

	// 7. Crafted chunk size exceeding header chunkSize fails before read.
	badLen := bytes.Clone(raw)
	binary.BigEndian.PutUint32(badLen[encStreamHeaderLen+1:], 99999)
	if _, err := DecryptBackupStream(bytes.NewReader(badLen), &bytes.Buffer{}, pass); err == nil {
		t.Fatal("expected error for oversize chunk length")
	}
}

func TestDecryptBackupStreamV1BackwardCompatAndFileDetect(t *testing.T) {
	dir := t.TempDir()
	pass := "compat-passphrase"
	plain := []byte("CREATE TABLE legacy (id INT);\nINSERT INTO legacy VALUES (1);\n")

	// Legacy DEV0ENC1 file decrypts via DecryptBackupStream & ReadEncryptedBackupStreamFile.
	v1Path := filepath.Join(dir, "legacy.sql.gz.enc")
	if err := os.WriteFile(v1Path, encryptTestDEV0ENC1(t, plain, pass), 0o600); err != nil {
		t.Fatalf("write legacy DEV0ENC1 fixture: %v", err)
	}
	info1, err := DetectEncryptedBackupFormat(v1Path)
	if err != nil || info1.Format != encBackupMagic {
		t.Fatalf("DetectEncryptedBackupFormat v1: info=%+v err=%v", info1, err)
	}
	var out1 bytes.Buffer
	if _, err := ReadEncryptedBackupStreamFile(v1Path, &out1, pass); err != nil {
		t.Fatalf("ReadEncryptedBackupStreamFile v1: %v", err)
	}
	if !bytes.Equal(out1.Bytes(), plain) {
		t.Fatalf("v1 compat mismatch: got %q", out1.Bytes())
	}

	// DEV0ENC2 atomic file write/detect/read.
	v2Path := filepath.Join(dir, "stream.sql.gz.enc")
	if _, err := WriteEncryptedBackupStreamFileWithChunkSize(v2Path, bytes.NewReader(plain), pass, 1024); err != nil {
		t.Fatalf("WriteEncryptedBackupStreamFileWithChunkSize: %v", err)
	}
	st, err := os.Stat(v2Path)
	if err != nil {
		t.Fatalf("stat v2: %v", err)
	}
	info2, err := DetectEncryptedBackupFormat(v2Path)
	if err != nil || info2.Format != encStreamMagic || info2.ChunkSize != 1024 || info2.SizeBytes != st.Size() {
		t.Fatalf("DetectEncryptedBackupFormat v2: info=%+v err=%v", info2, err)
	}
	var out2 bytes.Buffer
	if _, err := ReadEncryptedBackupStreamFile(v2Path, &out2, pass); err != nil {
		t.Fatalf("ReadEncryptedBackupStreamFile v2: %v", err)
	}
	if !bytes.Equal(out2.Bytes(), plain) {
		t.Fatalf("v2 mismatch: got %q", out2.Bytes())
	}

	// ReadEncryptedBackupFile also transparently dispatches DEV0ENC2.
	gotBytes, err := ReadEncryptedBackupFile(v2Path, pass)
	if err != nil || !bytes.Equal(gotBytes, plain) {
		t.Fatalf("ReadEncryptedBackupFile v2 dispatch: err=%v got=%q", err, gotBytes)
	}
}
