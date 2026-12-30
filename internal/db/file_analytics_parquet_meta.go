package db

import (
	"encoding/binary"
	"fmt"
	"io"
	"os"
)

// --- Parquet Metadata Structs ---

type pqSchemaElem struct {
	hasType       bool
	physType      int32
	hasRep        bool
	repType       int32
	name          string
	hasChildren   bool
	numChildren   int32
	convertedType int32
}

type pqColMeta struct {
	physType            int32
	encodings           []int32
	pathInSchema        []string
	codec               int32
	numValues           int64
	totalUncompressedSz int64
	totalCompressedSz   int64
	dataPageOffset      int64
	dictPageOffset      int64
}

type pqColChunk struct {
	fileOffset int64
	meta       pqColMeta
}

type pqRowGroup struct {
	columns       []pqColChunk
	totalByteSize int64
	numRows       int64
}

type pqFileMeta struct {
	version   int32
	schema    []pqSchemaElem
	numRows   int64
	rowGroups []pqRowGroup
	createdBy string
}

type pqDataPageHeader struct {
	numValues int32
	encoding  int32
	defEnc    int32
	repEnc    int32
}

type pqDataPageHeaderV2 struct {
	numValues     int32
	numNulls      int32
	defByteLength int32
	repByteLength int32
	encoding      int32
	isCompressed  bool
}

type pqDictPageHeader struct {
	numValues int32
	encoding  int32
	isSorted  bool
}

type pqPageHeader struct {
	pageType       int32
	uncompressedSz int32
	compressedSz   int32
	dataV1         pqDataPageHeader
	dict           pqDictPageHeader
	dataV2         pqDataPageHeaderV2
}

func readPQSchemaElem(r *tcReader) (pqSchemaElem, error) {
	var e pqSchemaElem
	r.pushStruct()
	defer r.popStruct()
	for {
		fid, ft, stop, err := r.readFieldHeader()
		if err != nil {
			return e, err
		}
		if stop {
			return e, nil
		}
		switch fid {
		case 1:
			v, err := r.readZigZagI32()
			if err != nil {
				return e, err
			}
			e.hasType, e.physType = true, v
		case 3:
			v, err := r.readZigZagI32()
			if err != nil {
				return e, err
			}
			e.hasRep, e.repType = true, v
		case 4:
			s, err := r.readString()
			if err != nil {
				return e, err
			}
			e.name = s
		case 5:
			v, err := r.readZigZagI32()
			if err != nil {
				return e, err
			}
			e.hasChildren, e.numChildren = true, v
		case 6:
			v, err := r.readZigZagI32()
			if err != nil {
				return e, err
			}
			e.convertedType = v
		default:
			if err := r.skip(ft, 1); err != nil {
				return e, err
			}
		}
	}
}

func readPQColMeta(r *tcReader) (pqColMeta, error) {
	var m pqColMeta
	r.pushStruct()
	defer r.popStruct()
	for {
		fid, ft, stop, err := r.readFieldHeader()
		if err != nil {
			return m, err
		}
		if stop {
			return m, nil
		}
		switch fid {
		case 1:
			v, err := r.readZigZagI32()
			if err != nil {
				return m, err
			}
			m.physType = v
		case 2:
			_, cnt, err := r.readListHeader()
			if err != nil {
				return m, err
			}
			if cnt > maxParquetColEncodings {
				return m, fmt.Errorf("parquet column encodings count %d exceeds cap %d", cnt, maxParquetColEncodings)
			}
			for range cnt {
				v, err := r.readZigZagI32()
				if err != nil {
					return m, err
				}
				m.encodings = append(m.encodings, v)
			}
		case 3:
			_, cnt, err := r.readListHeader()
			if err != nil {
				return m, err
			}
			if cnt > maxParquetSchemaPathDepth {
				return m, fmt.Errorf("parquet path_in_schema depth %d exceeds cap %d", cnt, maxParquetSchemaPathDepth)
			}
			for range cnt {
				s, err := r.readString()
				if err != nil {
					return m, err
				}
				m.pathInSchema = append(m.pathInSchema, s)
			}
		case 4:
			v, err := r.readZigZagI32()
			if err != nil {
				return m, err
			}
			m.codec = v
		case 5:
			m.numValues, err = r.readZigZag()
		case 6:
			m.totalUncompressedSz, err = r.readZigZag()
		case 7:
			m.totalCompressedSz, err = r.readZigZag()
		case 9:
			m.dataPageOffset, err = r.readZigZag()
		case 10:
			m.dictPageOffset, err = r.readZigZag()
		default:
			err = r.skip(ft, 1)
		}
		if err != nil {
			return m, err
		}
	}
}

func readPQFileMeta(data []byte) (pqFileMeta, error) {
	var fm pqFileMeta
	r := &tcReader{data: data}
	for {
		fid, ft, stop, err := r.readFieldHeader()
		if err != nil {
			return fm, err
		}
		if stop {
			return fm, nil
		}
		switch fid {
		case 1:
			v, err := r.readZigZagI32()
			if err != nil {
				return fm, err
			}
			fm.version = v
		case 2:
			_, cnt, err := r.readListHeader()
			if err != nil {
				return fm, err
			}
			if cnt > maxAnalyticsColumns+1 {
				return fm, fmt.Errorf("parquet schema has %d elements (exceeds cap %d)", cnt, maxAnalyticsColumns+1)
			}
			for range cnt {
				e, err := readPQSchemaElem(r)
				if err != nil {
					return fm, err
				}
				fm.schema = append(fm.schema, e)
			}
		case 3:
			fm.numRows, err = r.readZigZag()
		case 4:
			_, cnt, err := r.readListHeader()
			if err != nil {
				return fm, err
			}
			if cnt > maxParquetRowGroups {
				return fm, fmt.Errorf("parquet row group count %d exceeds cap %d", cnt, maxParquetRowGroups)
			}
			for range cnt {
				rg, err := readPQRowGroup(r)
				if err != nil {
					return fm, err
				}
				fm.rowGroups = append(fm.rowGroups, rg)
			}
		case 6:
			fm.createdBy, err = r.readString()
		default:
			err = r.skip(ft, 1)
		}
		if err != nil {
			return fm, err
		}
	}
}

func readPQRowGroup(r *tcReader) (pqRowGroup, error) {
	var rg pqRowGroup
	r.pushStruct()
	defer r.popStruct()
	for {
		fid, ft, stop, err := r.readFieldHeader()
		if err != nil {
			return rg, err
		}
		if stop {
			return rg, nil
		}
		switch fid {
		case 1:
			_, cnt, err := r.readListHeader()
			if err != nil {
				return rg, err
			}
			if cnt > maxAnalyticsColumns {
				return rg, fmt.Errorf("parquet row group column count %d exceeds cap %d", cnt, maxAnalyticsColumns)
			}
			for range cnt {
				cc, err := readPQColChunk(r)
				if err != nil {
					return rg, err
				}
				rg.columns = append(rg.columns, cc)
			}
		case 2:
			rg.totalByteSize, err = r.readZigZag()
		case 3:
			rg.numRows, err = r.readZigZag()
		default:
			err = r.skip(ft, 1)
		}
		if err != nil {
			return rg, err
		}
	}
}

func readPQColChunk(r *tcReader) (pqColChunk, error) {
	var cc pqColChunk
	r.pushStruct()
	defer r.popStruct()
	for {
		fid, ft, stop, err := r.readFieldHeader()
		if err != nil {
			return cc, err
		}
		if stop {
			return cc, nil
		}
		switch fid {
		case 2:
			cc.fileOffset, err = r.readZigZag()
		case 3:
			cc.meta, err = readPQColMeta(r)
		default:
			err = r.skip(ft, 1)
		}
		if err != nil {
			return cc, err
		}
	}
}

func readPQPageHeader(data []byte) (pqPageHeader, int, error) {
	var ph pqPageHeader
	ph.dataV2.isCompressed = true
	r := &tcReader{data: data}
	for {
		fid, ft, stop, err := r.readFieldHeader()
		if err != nil {
			return ph, 0, err
		}
		if stop {
			return ph, r.pos, nil
		}
		switch fid {
		case 1:
			v, err := r.readZigZagI32()
			if err != nil {
				return ph, 0, err
			}
			ph.pageType = v
		case 2:
			v, err := r.readZigZagI32()
			if err != nil {
				return ph, 0, err
			}
			ph.uncompressedSz = v
		case 3:
			v, err := r.readZigZagI32()
			if err != nil {
				return ph, 0, err
			}
			ph.compressedSz = v
		case 5:
			r.pushStruct()
			for {
				sf, st, sstop, serr := r.readFieldHeader()
				if serr != nil {
					return ph, 0, serr
				}
				if sstop {
					break
				}
				switch sf {
				case 1:
					v, err := r.readZigZagI32()
					if err != nil {
						return ph, 0, err
					}
					ph.dataV1.numValues = v
				case 2:
					v, err := r.readZigZagI32()
					if err != nil {
						return ph, 0, err
					}
					ph.dataV1.encoding = v
				case 3:
					v, err := r.readZigZagI32()
					if err != nil {
						return ph, 0, err
					}
					ph.dataV1.defEnc = v
				case 4:
					v, err := r.readZigZagI32()
					if err != nil {
						return ph, 0, err
					}
					ph.dataV1.repEnc = v
				default:
					if err := r.skip(st, 2); err != nil {
						return ph, 0, err
					}
				}
			}
			r.popStruct()
		case 7:
			r.pushStruct()
			for {
				sf, st, sstop, serr := r.readFieldHeader()
				if serr != nil {
					return ph, 0, serr
				}
				if sstop {
					break
				}
				switch sf {
				case 1:
					v, err := r.readZigZagI32()
					if err != nil {
						return ph, 0, err
					}
					ph.dict.numValues = v
				case 2:
					v, err := r.readZigZagI32()
					if err != nil {
						return ph, 0, err
					}
					ph.dict.encoding = v
				case 3:
					ph.dict.isSorted = (st == tcBoolTrue)
				default:
					if err := r.skip(st, 2); err != nil {
						return ph, 0, err
					}
				}
			}
			r.popStruct()
		case 8:
			r.pushStruct()
			for {
				sf, st, sstop, serr := r.readFieldHeader()
				if serr != nil {
					return ph, 0, serr
				}
				if sstop {
					break
				}
				switch sf {
				case 1:
					v, err := r.readZigZagI32()
					if err != nil {
						return ph, 0, err
					}
					ph.dataV2.numValues = v
				case 2:
					v, err := r.readZigZagI32()
					if err != nil {
						return ph, 0, err
					}
					ph.dataV2.numNulls = v
				case 4:
					v, err := r.readZigZagI32()
					if err != nil {
						return ph, 0, err
					}
					ph.dataV2.encoding = v
				case 5:
					v, err := r.readZigZagI32()
					if err != nil {
						return ph, 0, err
					}
					ph.dataV2.defByteLength = v
				case 6:
					v, err := r.readZigZagI32()
					if err != nil {
						return ph, 0, err
					}
					ph.dataV2.repByteLength = v
				case 7:
					ph.dataV2.isCompressed = (st == tcBoolTrue)
				default:
					if err := r.skip(st, 2); err != nil {
						return ph, 0, err
					}
				}
			}
			r.popStruct()
		default:
			if err := r.skip(ft, 1); err != nil {
				return ph, 0, err
			}
		}
	}
}

func openParquetMeta(path string) (*os.File, pqFileMeta, []pqSchemaElem, int64, error) {
	f, err := os.Open(path) //nolint:gosec // G304: path validated by validateAnalyticsFilePath
	if err != nil {
		return nil, pqFileMeta{}, nil, 0, err
	}
	st, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, pqFileMeta{}, nil, 0, err
	}
	sz := st.Size()
	if sz < 12 {
		_ = f.Close()
		return nil, pqFileMeta{}, nil, 0, fmt.Errorf("invalid parquet file: too small (%d bytes)", sz)
	}
	var head [4]byte
	if _, err := io.ReadFull(f, head[:]); err != nil {
		_ = f.Close()
		return nil, pqFileMeta{}, nil, 0, err
	}
	var tail [8]byte
	if _, err := f.ReadAt(tail[:], sz-8); err != nil {
		_ = f.Close()
		return nil, pqFileMeta{}, nil, 0, err
	}
	if string(head[:]) != parquetMagic || string(tail[4:]) != parquetMagic {
		_ = f.Close()
		return nil, pqFileMeta{}, nil, 0, fmt.Errorf("invalid parquet file: missing PAR1 magic bytes")
	}
	footerLen := int64(binary.LittleEndian.Uint32(tail[:4]))
	if footerLen <= 0 || footerLen > maxParquetFooterBytes || footerLen+12 > sz {
		_ = f.Close()
		return nil, pqFileMeta{}, nil, 0, fmt.Errorf("invalid parquet footer length (%d)", footerLen)
	}
	footerBytes := make([]byte, footerLen)
	if _, err := f.ReadAt(footerBytes, sz-8-footerLen); err != nil {
		_ = f.Close()
		return nil, pqFileMeta{}, nil, 0, err
	}
	fm, err := readPQFileMeta(footerBytes)
	if err != nil {
		_ = f.Close()
		return nil, pqFileMeta{}, nil, 0, fmt.Errorf("decode parquet metadata: %w", err)
	}
	if len(fm.schema) < 2 {
		_ = f.Close()
		return nil, pqFileMeta{}, nil, 0, fmt.Errorf("parquet schema has no leaf columns")
	}
	leaves := fm.schema[1:]
	for _, col := range leaves {
		if col.hasChildren && col.numChildren > 0 {
			_ = f.Close()
			return nil, pqFileMeta{}, nil, 0, fmt.Errorf("nested parquet column %q is not supported by pure-Go minimal reader", col.name)
		}
	}
	return f, fm, leaves, sz, nil
}
