package db

import (
	"bufio"
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
)

const (
	encStreamMagic            = "DEV0ENC2"
	encStreamNoncePrefixLen   = 8
	encStreamChunkFieldLen    = 4
	encStreamHeaderLen        = len(encStreamMagic) + encBackupSaltLen + encStreamNoncePrefixLen + encStreamChunkFieldLen
	encStreamDefaultChunkSize = 1 << 20  // 1 MiB plaintext per AEAD chunk
	encStreamMinChunkSize     = 1024     // 1 KiB minimum chunk size
	encStreamMaxChunkSize     = 16 << 20 // 16 MiB maximum chunk size
	encStreamFlagMore         = byte(0x00)
	encStreamFlagFinal        = byte(0x01)
	encStreamRecordPrefixLen  = 1 + 4 // flag[1] + plainLenBE[4]
)

// EncryptedBackupHeaderInfo describes an encrypted backup archive without requiring its passphrase.
type EncryptedBackupHeaderInfo struct {
	Format    string `json:"format"` // DEV0ENC1 | DEV0ENC2
	SizeBytes int64  `json:"sizeBytes"`
	ChunkSize int    `json:"chunkSize,omitempty"`
}

func buildStreamChunkNonce(prefix []byte, idx uint32) [encBackupNonce]byte {
	var nonce [encBackupNonce]byte
	copy(nonce[:encStreamNoncePrefixLen], prefix)
	binary.BigEndian.PutUint32(nonce[encStreamNoncePrefixLen:], idx)
	return nonce
}

func buildStreamChunkAAD(header []byte, idx uint32, flag byte) []byte {
	aad := make([]byte, len(header)+4+1)
	copy(aad, header)
	binary.BigEndian.PutUint32(aad[len(header):], idx)
	aad[len(header)+4] = flag
	return aad
}

// DetectEncryptedBackupFormat inspects the 8-byte magic header of path ("DEV0ENC1" or "DEV0ENC2").
func DetectEncryptedBackupFormat(path string) (EncryptedBackupHeaderInfo, error) {
	clean := strings.TrimSpace(path)
	if clean == "" || strings.ContainsAny(clean, "\x00\r\n") {
		return EncryptedBackupHeaderInfo{}, fmt.Errorf("invalid encrypted backup path")
	}
	f, err := os.Open(clean)
	if err != nil {
		return EncryptedBackupHeaderInfo{}, fmt.Errorf("open encrypted backup: %w", err)
	}
	defer func() { _ = f.Close() }()

	st, err := f.Stat()
	if err != nil {
		return EncryptedBackupHeaderInfo{}, fmt.Errorf("stat encrypted backup: %w", err)
	}
	var magic [8]byte
	if _, err := io.ReadFull(f, magic[:]); err != nil {
		return EncryptedBackupHeaderInfo{}, fmt.Errorf("encrypted backup is too short or corrupted")
	}
	switch string(magic[:]) {
	case encBackupMagic:
		return EncryptedBackupHeaderInfo{Format: encBackupMagic, SizeBytes: st.Size()}, nil
	case encStreamMagic:
		var rest [encStreamHeaderLen - 8]byte
		if _, err := io.ReadFull(f, rest[:]); err != nil {
			return EncryptedBackupHeaderInfo{}, fmt.Errorf("encrypted backup header is truncated")
		}
		cs := int(binary.BigEndian.Uint32(rest[encBackupSaltLen+encStreamNoncePrefixLen:]))
		if cs < encStreamMinChunkSize || cs > encStreamMaxChunkSize {
			return EncryptedBackupHeaderInfo{}, fmt.Errorf("invalid DEV0ENC2 chunk size %d", cs)
		}
		return EncryptedBackupHeaderInfo{Format: encStreamMagic, SizeBytes: st.Size(), ChunkSize: cs}, nil
	default:
		return EncryptedBackupHeaderInfo{}, fmt.Errorf("invalid encrypted backup header")
	}
}

// EncryptBackupStream encrypts r into w using chunked AEAD DEV0ENC2 format with constant O(chunkSize) memory.
func EncryptBackupStream(r io.Reader, w io.Writer, passphrase string) (int64, error) {
	return EncryptBackupStreamWithChunkSize(r, w, passphrase, encStreamDefaultChunkSize)
}

// EncryptBackupStreamWithChunkSize encrypts r into w using DEV0ENC2 with a validated plaintext chunk size.
func EncryptBackupStreamWithChunkSize(r io.Reader, w io.Writer, passphrase string, chunkSize int) (int64, error) {
	if r == nil || w == nil {
		return 0, fmt.Errorf("stream reader and writer are required")
	}
	if strings.TrimSpace(passphrase) == "" {
		return 0, fmt.Errorf("backup encryption passphrase is required")
	}
	if chunkSize < encStreamMinChunkSize || chunkSize > encStreamMaxChunkSize {
		return 0, fmt.Errorf("invalid chunk size %d (must be between %d and %d)", chunkSize, encStreamMinChunkSize, encStreamMaxChunkSize)
	}

	var header [encStreamHeaderLen]byte
	copy(header[:len(encStreamMagic)], encStreamMagic)
	salt := header[len(encStreamMagic) : len(encStreamMagic)+encBackupSaltLen]
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return 0, fmt.Errorf("generate backup salt: %w", err)
	}
	noncePrefix := header[len(encStreamMagic)+encBackupSaltLen : len(encStreamMagic)+encBackupSaltLen+encStreamNoncePrefixLen]
	if _, err := io.ReadFull(rand.Reader, noncePrefix); err != nil {
		return 0, fmt.Errorf("generate backup nonce prefix: %w", err)
	}
	binary.BigEndian.PutUint32(header[encStreamHeaderLen-encStreamChunkFieldLen:], uint32(chunkSize))

	key, err := deriveBackupKey(passphrase, salt)
	if err != nil {
		return 0, err
	}
	defer clear(key)

	block, err := aes.NewCipher(key)
	if err != nil {
		return 0, fmt.Errorf("init backup cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return 0, fmt.Errorf("init backup gcm: %w", err)
	}

	if _, err := w.Write(header[:]); err != nil {
		return 0, fmt.Errorf("write backup header: %w", err)
	}

	buf := make([]byte, chunkSize)
	cipherBuf := make([]byte, 0, chunkSize+encBackupTagLen)
	var recPrefix [encStreamRecordPrefixLen]byte
	var total int64
	var idx uint32
	peek := bufio.NewReaderSize(r, chunkSize)

	for {
		n, readErr := io.ReadFull(peek, buf)
		if readErr == io.EOF || readErr == io.ErrUnexpectedEOF {
			// Final chunk (n may be 0 for empty input or exact chunk multiples).
			flag := encStreamFlagFinal
			nonce := buildStreamChunkNonce(noncePrefix, idx)
			aad := buildStreamChunkAAD(header[:], idx, flag)
			ct := gcm.Seal(cipherBuf[:0], nonce[:], buf[:n], aad)
			recPrefix[0] = flag
			binary.BigEndian.PutUint32(recPrefix[1:], uint32(n))
			if _, err := w.Write(recPrefix[:]); err != nil {
				return total, fmt.Errorf("write final chunk header: %w", err)
			}
			if _, err := w.Write(ct); err != nil {
				return total, fmt.Errorf("write final chunk payload: %w", err)
			}
			total += int64(n)
			return total, nil
		}
		if readErr != nil {
			return total, fmt.Errorf("read backup plaintext: %w", readErr)
		}

		// Check whether EOF follows immediately so the last full chunk carries encStreamFlagFinal.
		flag := encStreamFlagMore
		if _, peekErr := peek.Peek(1); peekErr == io.EOF {
			flag = encStreamFlagFinal
		} else if peekErr != nil {
			return total, fmt.Errorf("peek backup plaintext: %w", peekErr)
		}

		nonce := buildStreamChunkNonce(noncePrefix, idx)
		aad := buildStreamChunkAAD(header[:], idx, flag)
		ct := gcm.Seal(cipherBuf[:0], nonce[:], buf[:n], aad)
		recPrefix[0] = flag
		binary.BigEndian.PutUint32(recPrefix[1:], uint32(n))
		if _, err := w.Write(recPrefix[:]); err != nil {
			return total, fmt.Errorf("write chunk %d header: %w", idx, err)
		}
		if _, err := w.Write(ct); err != nil {
			return total, fmt.Errorf("write chunk %d payload: %w", idx, err)
		}
		total += int64(n)
		if flag == encStreamFlagFinal {
			return total, nil
		}
		if idx == math.MaxUint32 {
			return total, fmt.Errorf("encrypted backup exceeded maximum chunk count")
		}
		idx++
	}
}

// DecryptBackupStream dispatches on the 8-byte magic header to decrypt either DEV0ENC2
// (constant-memory streaming chunked AEAD) or legacy DEV0ENC1 (capped backward-compat fallback).
func DecryptBackupStream(r io.Reader, w io.Writer, passphrase string) (int64, error) {
	if r == nil || w == nil {
		return 0, fmt.Errorf("stream reader and writer are required")
	}
	if strings.TrimSpace(passphrase) == "" {
		return 0, fmt.Errorf("backup decryption passphrase is required")
	}
	var magic [8]byte
	if _, err := io.ReadFull(r, magic[:]); err != nil {
		return 0, fmt.Errorf("encrypted backup is too short or corrupted")
	}
	switch string(magic[:]) {
	case encStreamMagic:
		return decryptBackupStreamV2(magic[:], r, w, passphrase)
	case encBackupMagic:
		return decryptBackupStreamV1(magic[:], r, w, passphrase)
	default:
		return 0, fmt.Errorf("invalid encrypted backup header")
	}
}

func decryptBackupStreamV1(magic []byte, r io.Reader, w io.Writer, passphrase string) (int64, error) {
	remCap := int64(encBackupMaxFile - len(magic))
	rest, err := io.ReadAll(io.LimitReader(r, remCap+1))
	if err != nil {
		return 0, fmt.Errorf("read DEV0ENC1 backup: %w", err)
	}
	if int64(len(rest)) > remCap {
		return 0, fmt.Errorf("DEV0ENC1 backup exceeds %d MiB cap", encBackupMaxFile>>20)
	}
	blob := make([]byte, 0, len(magic)+len(rest))
	blob = append(blob, magic...)
	blob = append(blob, rest...)
	plain, err := DecryptBackupBytes(blob, passphrase)
	if err != nil {
		return 0, err
	}
	n, err := w.Write(plain)
	return int64(n), err
}

func decryptBackupStreamV2(magic []byte, r io.Reader, w io.Writer, passphrase string) (int64, error) {
	var header [encStreamHeaderLen]byte
	copy(header[:len(encStreamMagic)], magic)
	if _, err := io.ReadFull(r, header[len(encStreamMagic):]); err != nil {
		return 0, fmt.Errorf("encrypted backup header is truncated")
	}
	salt := header[len(encStreamMagic) : len(encStreamMagic)+encBackupSaltLen]
	noncePrefix := header[len(encStreamMagic)+encBackupSaltLen : len(encStreamMagic)+encBackupSaltLen+encStreamNoncePrefixLen]
	chunkSize := int(binary.BigEndian.Uint32(header[encStreamHeaderLen-encStreamChunkFieldLen:]))
	if chunkSize < encStreamMinChunkSize || chunkSize > encStreamMaxChunkSize {
		return 0, fmt.Errorf("invalid DEV0ENC2 chunk size %d", chunkSize)
	}

	key, err := deriveBackupKey(passphrase, salt)
	if err != nil {
		return 0, err
	}
	defer clear(key)

	block, err := aes.NewCipher(key)
	if err != nil {
		return 0, fmt.Errorf("init backup cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return 0, fmt.Errorf("init backup gcm: %w", err)
	}

	var recPrefix [encStreamRecordPrefixLen]byte
	cipherBuf := make([]byte, chunkSize+encBackupTagLen)
	plainBuf := make([]byte, 0, chunkSize)
	var total int64
	var idx uint32

	for {
		if _, err := io.ReadFull(r, recPrefix[:]); err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return total, fmt.Errorf("encrypted backup is truncated before final chunk %d", idx)
			}
			return total, fmt.Errorf("read chunk %d header: %w", idx, err)
		}
		flag := recPrefix[0]
		if flag != encStreamFlagMore && flag != encStreamFlagFinal {
			return total, fmt.Errorf("invalid chunk %d flag 0x%02x", idx, flag)
		}
		plainLen := binary.BigEndian.Uint32(recPrefix[1:])
		if int(plainLen) > chunkSize {
			return total, fmt.Errorf("chunk %d size %d exceeds header chunk size %d", idx, plainLen, chunkSize)
		}
		ctLen := int(plainLen) + encBackupTagLen
		if _, err := io.ReadFull(r, cipherBuf[:ctLen]); err != nil {
			return total, fmt.Errorf("encrypted backup chunk %d is truncated", idx)
		}

		nonce := buildStreamChunkNonce(noncePrefix, idx)
		aad := buildStreamChunkAAD(header[:], idx, flag)
		plain, err := gcm.Open(plainBuf[:0], nonce[:], cipherBuf[:ctLen], aad)
		if err != nil {
			return total, fmt.Errorf("decrypt backup chunk %d failed: wrong passphrase or corrupted file", idx)
		}
		if len(plain) > 0 {
			if _, err := w.Write(plain); err != nil {
				return total, fmt.Errorf("write decrypted chunk %d: %w", idx, err)
			}
			total += int64(len(plain))
		}
		if flag == encStreamFlagFinal {
			var extra [1]byte
			n, trailErr := r.Read(extra[:])
			if n > 0 || (trailErr != nil && !errors.Is(trailErr, io.EOF)) {
				return total, fmt.Errorf("encrypted backup contains unexpected trailing data after final chunk")
			}
			return total, nil
		}
		if idx == math.MaxUint32 {
			return total, fmt.Errorf("encrypted backup exceeded maximum chunk count")
		}
		idx++
	}
}

// WriteEncryptedBackupStreamFile encrypts r into target as DEV0ENC2 using a same-dir 0600 temp file + atomic rename.
func WriteEncryptedBackupStreamFile(target string, r io.Reader, passphrase string) (int64, error) {
	return WriteEncryptedBackupStreamFileWithChunkSize(target, r, passphrase, encStreamDefaultChunkSize)
}

// WriteEncryptedBackupStreamFileWithChunkSize writes a DEV0ENC2 file atomically with the given chunk size.
func WriteEncryptedBackupStreamFileWithChunkSize(target string, r io.Reader, passphrase string, chunkSize int) (int64, error) {
	clean := strings.TrimSpace(target)
	if clean == "" || strings.ContainsAny(clean, "\x00\r\n") {
		return 0, fmt.Errorf("invalid encrypted backup output path")
	}
	dir := filepath.Dir(clean)
	tmp, err := os.CreateTemp(dir, ".dev0-encbak2-*.tmp")
	if err != nil {
		return 0, fmt.Errorf("create temp encrypted backup: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return 0, fmt.Errorf("chmod temp encrypted backup: %w", err)
	}
	n, err := EncryptBackupStreamWithChunkSize(r, tmp, passphrase, chunkSize)
	if err != nil {
		_ = tmp.Close()
		return 0, err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return 0, fmt.Errorf("sync temp encrypted backup: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return 0, fmt.Errorf("close temp encrypted backup: %w", err)
	}
	if err := os.Rename(tmpName, clean); err != nil {
		return 0, fmt.Errorf("finalize encrypted backup: %w", err)
	}
	cleanup = false
	return n, nil
}

// ReadEncryptedBackupStreamFile opens path and decrypts either DEV0ENC1 or DEV0ENC2 into w.
func ReadEncryptedBackupStreamFile(path string, w io.Writer, passphrase string) (int64, error) {
	clean := strings.TrimSpace(path)
	if clean == "" || strings.ContainsAny(clean, "\x00\r\n") {
		return 0, fmt.Errorf("invalid encrypted backup path")
	}
	f, err := os.Open(clean)
	if err != nil {
		return 0, fmt.Errorf("open encrypted backup: %w", err)
	}
	defer func() { _ = f.Close() }()
	return DecryptBackupStream(f, w, passphrase)
}

func isStreamV2Bytes(blob []byte) bool {
	return len(blob) >= len(encStreamMagic) && bytes.Equal(blob[:len(encStreamMagic)], []byte(encStreamMagic))
}
