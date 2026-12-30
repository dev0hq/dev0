package db

import (
	"bytes"
	"fmt"
	"io"

	"github.com/klauspost/compress/snappy"
	"github.com/klauspost/compress/zstd"
)

// Exported Parquet compression codec identifiers for WriteParquetBytesWithOptions / WriteParquetFileWithOptions.
const (
	ParquetCodecUncompressed = pqCodecUncompressed
	ParquetCodecSnappy       = pqCodecSnappy
	ParquetCodecZstd         = pqCodecZstd
)

// ParquetWriteOptions configures compression codec and dictionary encoding for Parquet v2 exports.
type ParquetWriteOptions struct {
	Codec      int32
	Dictionary bool
}

// ParseParquetCodec maps a human-readable codec name (uncompressed, snappy, zstd) to its Parquet codec ID.
func ParseParquetCodec(name string) (int32, error) {
	switch name {
	case "", "none", "uncompressed", "UNCOMPRESSED":
		return pqCodecUncompressed, nil
	case "snappy", "SNAPPY":
		return pqCodecSnappy, nil
	case "zstd", "ZSTD":
		return pqCodecZstd, nil
	default:
		return 0, fmt.Errorf("unsupported parquet write codec %q (use uncompressed, snappy, or zstd)", name)
	}
}

func isSupportedParquetCodec(codec int32) bool {
	return codec == pqCodecUncompressed || codec == pqCodecSnappy || codec == pqCodecZstd
}

func compressParquetPage(codec int32, raw []byte) ([]byte, error) {
	switch codec {
	case pqCodecUncompressed:
		return raw, nil
	case pqCodecSnappy:
		return snappy.Encode(nil, raw), nil
	case pqCodecZstd:
		enc, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1))
		if err != nil {
			return nil, fmt.Errorf("init parquet zstd encoder: %w", err)
		}
		out := enc.EncodeAll(raw, make([]byte, 0, len(raw)/2+16))
		if cerr := enc.Close(); cerr != nil {
			return nil, fmt.Errorf("close parquet zstd encoder: %w", cerr)
		}
		return out, nil
	default:
		return nil, fmt.Errorf("parquet compression codec %s is not supported", parquetCodecName(codec))
	}
}

func decompressParquetPage(codec int32, data []byte, expectedUncompressed int) ([]byte, error) {
	if expectedUncompressed < 0 || expectedUncompressed > maxParquetPageBytes {
		return nil, fmt.Errorf("invalid parquet uncompressed page size (%d)", expectedUncompressed)
	}
	switch codec {
	case pqCodecUncompressed:
		return data, nil
	case pqCodecSnappy:
		decLen, err := snappy.DecodedLen(data)
		if err != nil {
			return nil, fmt.Errorf("invalid parquet SNAPPY block length: %w", err)
		}
		if decLen < 0 || decLen > maxParquetPageBytes {
			return nil, fmt.Errorf("parquet SNAPPY uncompressed page %d exceeds %d MiB cap", decLen, maxParquetPageBytes>>20)
		}
		if expectedUncompressed > 0 && decLen != expectedUncompressed {
			return nil, fmt.Errorf("parquet SNAPPY uncompressed length mismatch (%d vs %d)", decLen, expectedUncompressed)
		}
		out, err := snappy.Decode(make([]byte, decLen), data)
		if err != nil {
			return nil, fmt.Errorf("decode parquet SNAPPY page: %w", err)
		}
		return out, nil
	case pqCodecZstd:
		dec, err := zstd.NewReader(bytes.NewReader(data), zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(uint64(maxParquetPageBytes)))
		if err != nil {
			return nil, fmt.Errorf("init parquet ZSTD decoder: %w", err)
		}
		defer dec.Close()
		limit := int64(maxParquetPageBytes)
		if expectedUncompressed > 0 && int64(expectedUncompressed) < limit {
			limit = int64(expectedUncompressed)
		}
		out, err := io.ReadAll(io.LimitReader(dec, limit+1))
		if err != nil {
			return nil, fmt.Errorf("decode parquet ZSTD page: %w", err)
		}
		if int64(len(out)) > limit {
			return nil, fmt.Errorf("parquet ZSTD uncompressed page exceeds limit (%d bytes)", limit)
		}
		if expectedUncompressed > 0 && len(out) != expectedUncompressed {
			return nil, fmt.Errorf("parquet ZSTD uncompressed length mismatch (%d vs %d)", len(out), expectedUncompressed)
		}
		return out, nil
	default:
		return nil, fmt.Errorf("parquet compression codec %s is not supported", parquetCodecName(codec))
	}
}

func writeParquetColumnChunk(out *bytes.Buffer, colName string, chunk [][]any, colIdx int, phys int32, opts ParquetWriteOptions) (pqColChunk, error) {
	chunkLenI32, err := safeInt32(int64(len(chunk)))
	if err != nil {
		return pqColChunk{}, err
	}
	chunkStart := int64(out.Len())
	var (
		dictOffset  int64
		totalUncomp int64
		totalComp   int64
		encodings   []int32
		rawDataBody []byte
		dataEnc     int32
	)
	if opts.Dictionary {
		dictRaw, dictCount, idxBytes, present, derr := encodeDictColumn(chunk, colIdx, phys)
		if derr != nil {
			return pqColChunk{}, derr
		}
		dictComp, cerr := compressParquetPage(opts.Codec, dictRaw)
		if cerr != nil {
			return pqColChunk{}, cerr
		}
		dictUncompI32, err := safeInt32(int64(len(dictRaw)))
		if err != nil {
			return pqColChunk{}, err
		}
		dictCompI32, err := safeInt32(int64(len(dictComp)))
		if err != nil {
			return pqColChunk{}, err
		}
		dictCntI32, err := safeInt32(int64(dictCount))
		if err != nil {
			return pqColChunk{}, err
		}
		var dph tcWriter
		dph.writeI32(1, pqPageDict)
		dph.writeI32(2, dictUncompI32)
		dph.writeI32(3, dictCompI32)
		dph.beginStruct(7)
		dph.writeI32(1, dictCntI32)
		dph.writeI32(2, pqEncPlain)
		dph.endStruct()
		dph.buf.WriteByte(0)

		dictOffset = int64(out.Len())
		out.Write(dph.buf.Bytes())
		out.Write(dictComp)
		totalUncomp += int64(dph.buf.Len() + len(dictRaw))
		totalComp += int64(dph.buf.Len() + len(dictComp))

		defBytes := encodeDefLevelsRLE1(present)
		rawDataBody = append(defBytes, idxBytes...)
		dataEnc = pqEncRLEDict
		encodings = []int32{pqEncRLEDict, pqEncPlain, pqEncRLE}
	} else {
		valBytes, present := encodePlainColumn(chunk, colIdx, phys)
		defBytes := encodeDefLevelsRLE1(present)
		rawDataBody = append(defBytes, valBytes...)
		dataEnc = pqEncPlain
		encodings = []int32{pqEncPlain, pqEncRLE}
	}

	compDataBody, err := compressParquetPage(opts.Codec, rawDataBody)
	if err != nil {
		return pqColChunk{}, err
	}
	uncompI32, err := safeInt32(int64(len(rawDataBody)))
	if err != nil {
		return pqColChunk{}, err
	}
	compI32, err := safeInt32(int64(len(compDataBody)))
	if err != nil {
		return pqColChunk{}, err
	}
	var ph tcWriter
	ph.writeI32(1, pqPageData)
	ph.writeI32(2, uncompI32)
	ph.writeI32(3, compI32)
	ph.beginStruct(5)
	ph.writeI32(1, chunkLenI32)
	ph.writeI32(2, dataEnc)
	ph.writeI32(3, pqEncRLE)
	ph.writeI32(4, pqEncRLE)
	ph.endStruct()
	ph.buf.WriteByte(0)

	dataOffset := int64(out.Len())
	out.Write(ph.buf.Bytes())
	out.Write(compDataBody)
	totalUncomp += int64(ph.buf.Len() + len(rawDataBody))
	totalComp += int64(ph.buf.Len() + len(compDataBody))

	return pqColChunk{
		fileOffset: chunkStart,
		meta: pqColMeta{
			physType:            phys,
			encodings:           encodings,
			pathInSchema:        []string{colName},
			codec:               opts.Codec,
			numValues:           int64(len(chunk)),
			totalUncompressedSz: totalUncomp,
			totalCompressedSz:   totalComp,
			dataPageOffset:      dataOffset,
			dictPageOffset:      dictOffset,
		},
	}, nil
}
