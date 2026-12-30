package db

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"time"
)

// MySQL/MariaDB binlog event types (subset needed for pure-Go CDC).
const (
	MySQLEventQuery        byte = 2
	MySQLEventRotate       byte = 4
	MySQLEventFormatDesc   byte = 15
	MySQLEventXID          byte = 16
	MySQLEventTableMap     byte = 19
	MySQLEventWriteRowsV1  byte = 23
	MySQLEventUpdateRowsV1 byte = 24
	MySQLEventDeleteRowsV1 byte = 25
	MySQLEventHeartbeat    byte = 27
	MySQLEventWriteRowsV2  byte = 30
	MySQLEventUpdateRowsV2 byte = 31
	MySQLEventDeleteRowsV2 byte = 32
)

// MySQL wire column types handled by the pure-Go row-event decoder.
const (
	mysqlTypeTiny       byte = 1
	mysqlTypeShort      byte = 2
	mysqlTypeLong       byte = 3
	mysqlTypeFloat      byte = 4
	mysqlTypeDouble     byte = 5
	mysqlTypeLongLong   byte = 8
	mysqlTypeInt24      byte = 9
	mysqlTypeVarchar    byte = 15
	mysqlTypeBit        byte = 16
	mysqlTypeJSON       byte = 245
	mysqlTypeNewDecimal byte = 246
	mysqlTypeTinyBlob   byte = 249
	mysqlTypeMediumBlob byte = 250
	mysqlTypeLongBlob   byte = 251
	mysqlTypeBlob       byte = 252
	mysqlTypeVarString  byte = 253
	mysqlTypeString     byte = 254
)

const (
	mysqlBinlogHeaderLen = 19
	mysqlMaxPacketBytes  = 16 << 20
)

// MySQLBinlogHeader represents the standard 19-byte MySQL/MariaDB binlog v4 event header.
type MySQLBinlogHeader struct {
	Timestamp uint32
	EventType byte
	ServerID  uint32
	EventSize uint32
	LogPos    uint32
	Flags     uint16
}

// MySQLTableMap caches schema/table column metadata from TABLE_MAP_EVENT (19).
type MySQLTableMap struct {
	TableID     uint64
	Schema      string
	Table       string
	ColumnTypes []byte
	Metadata    []uint16
}

func (tm MySQLTableMap) fullName() string {
	if tm.Schema == "" {
		return tm.Table
	}
	return tm.Schema + "." + tm.Table
}

// MySQLBinlogDecoder decodes MySQL/MariaDB binlog v4 packets and row events without CGO or external drivers.
type MySQLBinlogDecoder struct {
	Engine        string // mysql | mariadb
	tables        map[uint64]MySQLTableMap
	checksumLen   int
	lastFile      string
	lastPos       uint32
	lastXID       uint64
	redactSecrets bool
	seq           uint64
}

// NewMySQLBinlogDecoder creates a stateful pure-Go binlog decoder.
func NewMySQLBinlogDecoder(engine string, redactSecrets bool) *MySQLBinlogDecoder {
	eng := "mysql"
	if engine == "mariadb" {
		eng = "mariadb"
	}
	return &MySQLBinlogDecoder{
		Engine:        eng,
		tables:        make(map[uint64]MySQLTableMap),
		redactSecrets: redactSecrets,
	}
}

// LastPosition returns the most recently observed binlog filename and position.
func (d *MySQLBinlogDecoder) LastPosition() (string, uint32) { return d.lastFile, d.lastPos }

// ParsePacket decodes a raw MySQL replication stream packet payload (prefixed by OK 0x00, ERR 0xFF, or EOF 0xFE).
func (d *MySQLBinlogDecoder) ParsePacket(payload []byte) ([]CDCEvent, bool /* eof */, error) {
	if len(payload) == 0 {
		return nil, false, fmt.Errorf("empty mysql binlog packet")
	}
	switch payload[0] {
	case 0xFE:
		return nil, true, nil
	case 0xFF:
		if len(payload) < 3 {
			return nil, false, fmt.Errorf("truncated mysql binlog error packet")
		}
		errCode := binary.LittleEndian.Uint16(payload[1:3])
		msgStart := 3
		if len(payload) >= 9 && payload[3] == '#' {
			msgStart = 9
		}
		errMsg := string(payload[msgStart:])
		rawErr := fmt.Errorf("mysql binlog error %d: %s", errCode, errMsg)
		if errCode == 1227 || errCode == 1045 || errCode == 1381 || errCode == 1593 || IsCDCPrivilegeError(rawErr) {
			return nil, false, fmt.Errorf("%w: %w", ErrCDCPrivilegeDenied, rawErr)
		}
		return nil, false, rawErr
	case 0x00:
		evs, err := d.ParseEvent(payload[1:])
		return evs, false, err
	default:
		return nil, false, fmt.Errorf("unexpected mysql binlog packet marker 0x%02x", payload[0])
	}
}

// ParseEvent decodes a single raw binlog v4 event (starting at the 19-byte header).
func (d *MySQLBinlogDecoder) ParseEvent(event []byte) ([]CDCEvent, error) {
	if len(event) < mysqlBinlogHeaderLen {
		return nil, fmt.Errorf("truncated mysql binlog header (%d bytes)", len(event))
	}
	if len(event) > mysqlMaxPacketBytes {
		return nil, fmt.Errorf("mysql binlog event exceeds %d MiB cap", mysqlMaxPacketBytes>>20)
	}
	hdr := MySQLBinlogHeader{
		Timestamp: binary.LittleEndian.Uint32(event[0:4]),
		EventType: event[4],
		ServerID:  binary.LittleEndian.Uint32(event[5:9]),
		EventSize: binary.LittleEndian.Uint32(event[9:13]),
		LogPos:    binary.LittleEndian.Uint32(event[13:17]),
		Flags:     binary.LittleEndian.Uint16(event[17:19]),
	}
	if int(hdr.EventSize) < mysqlBinlogHeaderLen || int(hdr.EventSize) > len(event) {
		return nil, fmt.Errorf("invalid mysql binlog event size %d (have %d)", hdr.EventSize, len(event))
	}
	if hdr.LogPos > 0 {
		d.lastPos = hdr.LogPos
	}
	body := event[mysqlBinlogHeaderLen:hdr.EventSize]
	if hdr.EventType == MySQLEventFormatDesc {
		return nil, d.parseFormatDesc(body)
	}
	if d.checksumLen > 0 && len(body) >= d.checksumLen {
		body = body[:len(body)-d.checksumLen]
	}
	switch hdr.EventType {
	case MySQLEventRotate:
		return nil, d.parseRotate(body)
	case MySQLEventXID:
		if len(body) >= 8 {
			d.lastXID = binary.LittleEndian.Uint64(body[0:8])
		}
		return nil, nil
	case MySQLEventHeartbeat:
		return nil, nil
	case MySQLEventQuery:
		return d.parseQuery(hdr, body)
	case MySQLEventTableMap:
		return nil, d.parseTableMap(body)
	case MySQLEventWriteRowsV1, MySQLEventWriteRowsV2:
		return d.parseRowsEvent(hdr, body, "insert", hdr.EventType == MySQLEventWriteRowsV2)
	case MySQLEventUpdateRowsV1, MySQLEventUpdateRowsV2:
		return d.parseRowsEvent(hdr, body, "update", hdr.EventType == MySQLEventUpdateRowsV2)
	case MySQLEventDeleteRowsV1, MySQLEventDeleteRowsV2:
		return d.parseRowsEvent(hdr, body, "delete", hdr.EventType == MySQLEventDeleteRowsV2)
	default:
		return nil, nil
	}
}

func (d *MySQLBinlogDecoder) parseFormatDesc(body []byte) error {
	// v4 FDE header: binlog_ver(2) + server_ver(50) + create_ts(4) + header_len(1) + type_header_lens(...) + [checksum_alg(1) + crc(4)]
	if len(body) < 57 {
		return fmt.Errorf("truncated mysql FORMAT_DESCRIPTION_EVENT")
	}
	if len(body) >= 62 {
		alg := body[len(body)-5]
		if alg == 1 {
			d.checksumLen = 4
		} else {
			d.checksumLen = 0
		}
	}
	return nil
}

func (d *MySQLBinlogDecoder) parseRotate(body []byte) error {
	if len(body) < 8 {
		return fmt.Errorf("truncated mysql ROTATE_EVENT")
	}
	pos64 := binary.LittleEndian.Uint64(body[0:8])
	if pos64 <= math.MaxUint32 {
		d.lastPos = uint32(pos64) //nolint:gosec // bounded by MaxUint32 check
	}
	d.lastFile = string(body[8:])
	return nil
}

func (d *MySQLBinlogDecoder) parseQuery(hdr MySQLBinlogHeader, body []byte) ([]CDCEvent, error) {
	if len(body) < 13 {
		return nil, fmt.Errorf("truncated mysql QUERY_EVENT")
	}
	schemaLen := int(body[8])
	statusVarsLen := int(binary.LittleEndian.Uint16(body[11:13]))
	pos := 13 + statusVarsLen
	if pos+schemaLen+1 > len(body) {
		return nil, fmt.Errorf("truncated mysql QUERY_EVENT schema/query")
	}
	schema := string(body[pos : pos+schemaLen])
	pos += schemaLen + 1 // skip null terminator
	query := string(body[pos:])
	if query == "BEGIN" || query == "COMMIT" || query == "" {
		return nil, nil
	}
	d.seq++
	return []CDCEvent{{
		ID:           fmt.Sprintf("my-%d-%d", hdr.LogPos, d.seq),
		Seq:          d.seq,
		Engine:       d.Engine,
		Table:        schema,
		Op:           "query",
		Row:          map[string]any{"query": query},
		CapturedAtMs: int64(hdr.Timestamp) * 1000,
		Source:       "mysql_binlog",
	}}, nil
}

func readMySQLTableID(body []byte) (uint64, error) {
	if len(body) < 6 {
		return 0, fmt.Errorf("truncated mysql table id")
	}
	var b [8]byte
	copy(b[:6], body[:6])
	return binary.LittleEndian.Uint64(b[:]), nil
}

func readMySQLLenEncUint(b []byte, pos int) (uint64, int, error) {
	if pos >= len(b) {
		return 0, pos, fmt.Errorf("truncated mysql lenenc int")
	}
	first := b[pos]
	pos++
	switch first {
	case 0xFC:
		if pos+2 > len(b) {
			return 0, pos, fmt.Errorf("truncated mysql lenenc2")
		}
		return uint64(binary.LittleEndian.Uint16(b[pos : pos+2])), pos + 2, nil
	case 0xFD:
		if pos+3 > len(b) {
			return 0, pos, fmt.Errorf("truncated mysql lenenc3")
		}
		return uint64(b[pos]) | uint64(b[pos+1])<<8 | uint64(b[pos+2])<<16, pos + 3, nil
	case 0xFE:
		if pos+8 > len(b) {
			return 0, pos, fmt.Errorf("truncated mysql lenenc8")
		}
		return binary.LittleEndian.Uint64(b[pos : pos+8]), pos + 8, nil
	default:
		return uint64(first), pos, nil
	}
}

func (d *MySQLBinlogDecoder) parseTableMap(body []byte) error {
	if len(body) < 10 {
		return fmt.Errorf("truncated mysql TABLE_MAP_EVENT")
	}
	tableID, err := readMySQLTableID(body)
	if err != nil {
		return err
	}
	pos := 8 // 6-byte table_id + 2-byte flags
	schemaLen := int(body[pos])
	pos++
	if pos+schemaLen+1 > len(body) {
		return fmt.Errorf("truncated mysql TABLE_MAP schema")
	}
	schema := string(body[pos : pos+schemaLen])
	pos += schemaLen + 1
	if pos >= len(body) {
		return fmt.Errorf("truncated mysql TABLE_MAP table len")
	}
	tableLen := int(body[pos])
	pos++
	if pos+tableLen+1 > len(body) {
		return fmt.Errorf("truncated mysql TABLE_MAP table name")
	}
	table := string(body[pos : pos+tableLen])
	pos += tableLen + 1
	colCountU, pos, err := readMySQLLenEncUint(body, pos)
	if err != nil {
		return err
	}
	if colCountU > uint64(maxAnalyticsColumns*4) {
		return fmt.Errorf("mysql TABLE_MAP column count %d exceeds cap", colCountU)
	}
	colCount := int(colCountU) //nolint:gosec // bounded above
	if pos+colCount > len(body) {
		return fmt.Errorf("truncated mysql TABLE_MAP column types")
	}
	colTypes := make([]byte, colCount)
	copy(colTypes, body[pos:pos+colCount])
	pos += colCount

	meta := make([]uint16, colCount)
	if pos < len(body) {
		metaLenU, mpos, merr := readMySQLLenEncUint(body, pos)
		if merr == nil && mpos+int(metaLenU) <= len(body) { //nolint:gosec // checked against len(body)
			metaBytes := body[mpos : mpos+int(metaLenU)] //nolint:gosec // checked above
			mp := 0
			for i, ct := range colTypes {
				switch ct {
				case mysqlTypeVarchar, mysqlTypeVarString, mysqlTypeNewDecimal, mysqlTypeString, mysqlTypeBit:
					if mp+2 <= len(metaBytes) {
						meta[i] = binary.LittleEndian.Uint16(metaBytes[mp : mp+2])
						mp += 2
					}
				case mysqlTypeBlob, mysqlTypeTinyBlob, mysqlTypeMediumBlob, mysqlTypeLongBlob, mysqlTypeJSON, mysqlTypeFloat, mysqlTypeDouble:
					if mp+1 <= len(metaBytes) {
						meta[i] = uint16(metaBytes[mp])
						mp++
					}
				}
			}
		}
	}
	d.tables[tableID] = MySQLTableMap{
		TableID:     tableID,
		Schema:      schema,
		Table:       table,
		ColumnTypes: colTypes,
		Metadata:    meta,
	}
	return nil
}

func (d *MySQLBinlogDecoder) parseRowsEvent(hdr MySQLBinlogHeader, body []byte, op string, isV2 bool) ([]CDCEvent, error) {
	if len(body) < 10 {
		return nil, fmt.Errorf("truncated mysql rows event")
	}
	tableID, err := readMySQLTableID(body)
	if err != nil {
		return nil, err
	}
	tm, ok := d.tables[tableID]
	if !ok {
		return nil, fmt.Errorf("unknown mysql table_id %d", tableID)
	}
	pos := 8 // table_id(6) + flags(2)
	if isV2 {
		if pos+2 > len(body) {
			return nil, fmt.Errorf("truncated mysql v2 extra data length")
		}
		extraLen := int(binary.LittleEndian.Uint16(body[pos : pos+2]))
		if extraLen < 2 || pos+extraLen > len(body) {
			return nil, fmt.Errorf("invalid mysql v2 extra data length %d", extraLen)
		}
		pos += extraLen
	}
	colCountU, pos, err := readMySQLLenEncUint(body, pos)
	if err != nil {
		return nil, err
	}
	if colCountU > uint64(len(tm.ColumnTypes)) {
		return nil, fmt.Errorf("mysql rows event column count %d exceeds table map %d", colCountU, len(tm.ColumnTypes))
	}
	colCount := int(colCountU) //nolint:gosec // bounded by len(tm.ColumnTypes)
	bitmapLen := (colCount + 7) / 8
	if pos+bitmapLen > len(body) {
		return nil, fmt.Errorf("truncated mysql columns-present bitmap")
	}
	presentBefore := body[pos : pos+bitmapLen]
	pos += bitmapLen
	var presentAfter []byte
	if op == "update" {
		if pos+bitmapLen > len(body) {
			return nil, fmt.Errorf("truncated mysql update after-image bitmap")
		}
		presentAfter = body[pos : pos+bitmapLen]
		pos += bitmapLen
	}

	out := make([]CDCEvent, 0)
	for pos < len(body) {
		var (
			before map[string]any
			after  map[string]any
		)
		if op == "insert" {
			after, pos, err = decodeMySQLRowImage(tm, colCount, presentBefore, body, pos)
		} else {
			before, pos, err = decodeMySQLRowImage(tm, colCount, presentBefore, body, pos)
		}
		if err != nil {
			return out, err
		}
		if op == "update" {
			after, pos, err = decodeMySQLRowImage(tm, colCount, presentAfter, body, pos)
			if err != nil {
				return out, err
			}
		}
		if d.redactSecrets {
			if before != nil {
				before = redactCDCRow(before)
			}
			if after != nil {
				after = redactCDCRow(after)
			}
		}
		d.seq++
		out = append(out, CDCEvent{
			ID:           fmt.Sprintf("my-%d-%d", hdr.LogPos, d.seq),
			Seq:          d.seq,
			Engine:       d.Engine,
			Table:        tm.fullName(),
			Op:           op,
			Before:       before,
			Row:          after,
			CapturedAtMs: int64(hdr.Timestamp) * 1000,
			Source:       "mysql_binlog",
		})
	}
	return out, nil
}

func bitmapSet(bm []byte, idx int) bool {
	return (bm[idx/8]>>(idx%8))&1 != 0
}

func decodeMySQLRowImage(tm MySQLTableMap, colCount int, present []byte, body []byte, pos int) (map[string]any, int, error) {
	active := 0
	for i := range colCount {
		if bitmapSet(present, i) {
			active++
		}
	}
	nullLen := (active + 7) / 8
	if pos+nullLen > len(body) {
		return nil, pos, fmt.Errorf("truncated mysql row null bitmap")
	}
	nullBM := body[pos : pos+nullLen]
	pos += nullLen

	row := make(map[string]any, colCount)
	bitIdx := 0
	for i := range colCount {
		if !bitmapSet(present, i) {
			continue
		}
		colName := fmt.Sprintf("col%d", i+1)
		if bitmapSet(nullBM, bitIdx) {
			row[colName] = nil
			bitIdx++
			continue
		}
		bitIdx++
		var meta uint16
		if i < len(tm.Metadata) {
			meta = tm.Metadata[i]
		}
		val, nextPos, err := decodeMySQLCell(tm.ColumnTypes[i], meta, body, pos)
		if err != nil {
			return nil, nextPos, err
		}
		row[colName] = val
		pos = nextPos
	}
	return row, pos, nil
}

func decodeMySQLCell(colType byte, meta uint16, body []byte, pos int) (any, int, error) {
	switch colType {
	case mysqlTypeTiny:
		if pos+1 > len(body) {
			return nil, pos, io.ErrUnexpectedEOF
		}
		return int64(int8(body[pos])), pos + 1, nil //nolint:gosec // intentional signed int8
	case mysqlTypeShort:
		if pos+2 > len(body) {
			return nil, pos, io.ErrUnexpectedEOF
		}
		return int64(int16(binary.LittleEndian.Uint16(body[pos : pos+2]))), pos + 2, nil //nolint:gosec // intentional signed int16
	case mysqlTypeInt24:
		if pos+3 > len(body) {
			return nil, pos, io.ErrUnexpectedEOF
		}
		v := int32(body[pos]) | int32(body[pos+1])<<8 | int32(body[pos+2])<<16
		if v&0x800000 != 0 {
			v |= -16777216
		}
		return int64(v), pos + 3, nil
	case mysqlTypeLong:
		if pos+4 > len(body) {
			return nil, pos, io.ErrUnexpectedEOF
		}
		return int64(int32(binary.LittleEndian.Uint32(body[pos : pos+4]))), pos + 4, nil //nolint:gosec // intentional signed int32
	case mysqlTypeLongLong:
		if pos+8 > len(body) {
			return nil, pos, io.ErrUnexpectedEOF
		}
		return int64(binary.LittleEndian.Uint64(body[pos : pos+8])), pos + 8, nil //nolint:gosec // intentional signed int64
	case mysqlTypeFloat:
		if pos+4 > len(body) {
			return nil, pos, io.ErrUnexpectedEOF
		}
		return float64(math.Float32frombits(binary.LittleEndian.Uint32(body[pos : pos+4]))), pos + 4, nil
	case mysqlTypeDouble:
		if pos+8 > len(body) {
			return nil, pos, io.ErrUnexpectedEOF
		}
		return math.Float64frombits(binary.LittleEndian.Uint64(body[pos : pos+8])), pos + 8, nil
	case mysqlTypeVarchar, mysqlTypeVarString, mysqlTypeString:
		var ln int
		if meta < 256 {
			if pos+1 > len(body) {
				return nil, pos, io.ErrUnexpectedEOF
			}
			ln = int(body[pos])
			pos++
		} else {
			if pos+2 > len(body) {
				return nil, pos, io.ErrUnexpectedEOF
			}
			ln = int(binary.LittleEndian.Uint16(body[pos : pos+2]))
			pos += 2
		}
		if pos+ln > len(body) {
			return nil, pos, io.ErrUnexpectedEOF
		}
		return string(body[pos : pos+ln]), pos + ln, nil
	case mysqlTypeBlob, mysqlTypeTinyBlob, mysqlTypeMediumBlob, mysqlTypeLongBlob, mysqlTypeJSON:
		lenBytes := int(meta)
		if lenBytes < 1 || lenBytes > 4 {
			lenBytes = 2
		}
		if pos+lenBytes > len(body) {
			return nil, pos, io.ErrUnexpectedEOF
		}
		ln := 0
		for i := range lenBytes {
			ln |= int(body[pos+i]) << (8 * i)
		}
		pos += lenBytes
		if ln < 0 || pos+ln > len(body) {
			return nil, pos, io.ErrUnexpectedEOF
		}
		return string(body[pos : pos+ln]), pos + ln, nil
	default:
		return nil, pos, fmt.Errorf("unsupported mysql binlog column type %d", colType)
	}
}

// BuildMySQLBinlogDumpPacket builds a COM_BINLOG_DUMP (0x12) wire packet body (with 4-byte MySQL header).
func BuildMySQLBinlogDumpPacket(binlogFile string, pos uint32, flags uint16, serverID uint32) []byte {
	payloadLen := 1 + 4 + 2 + 4 + len(binlogFile)
	out := make([]byte, 4+payloadLen)
	out[0] = byte(payloadLen & 0xff)
	out[1] = byte((payloadLen >> 8) & 0xff)
	out[2] = byte((payloadLen >> 16) & 0xff)
	out[3] = 0 // sequence 0
	out[4] = 0x12
	binary.LittleEndian.PutUint32(out[5:9], pos)
	binary.LittleEndian.PutUint16(out[9:11], flags)
	binary.LittleEndian.PutUint32(out[11:15], serverID)
	copy(out[15:], binlogFile)
	return out
}

// ReadMySQLBinlogStream reads length-prefixed MySQL binlog wire packets from r until EOF, cancel, or error.
func ReadMySQLBinlogStream(ctx context.Context, r io.Reader, dec *MySQLBinlogDecoder, onEvent func(CDCEvent) error) error {
	if r == nil || dec == nil || onEvent == nil {
		return fmt.Errorf("reader, decoder, and callback are required")
	}
	var hdr [4]byte
	for {
		if err := ctx.Err(); err != nil {
			return nil
		}
		if _, err := io.ReadFull(r, hdr[:]); err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return nil
			}
			return err
		}
		pktLen := int(hdr[0]) | int(hdr[1])<<8 | int(hdr[2])<<16
		if pktLen < 0 || pktLen > mysqlMaxPacketBytes {
			return fmt.Errorf("mysql binlog packet length %d exceeds cap", pktLen)
		}
		payload := make([]byte, pktLen)
		if _, err := io.ReadFull(r, payload); err != nil {
			return err
		}
		evs, eof, err := dec.ParsePacket(payload)
		if err != nil {
			return err
		}
		if eof {
			return nil
		}
		for _, ev := range evs {
			if ev.CapturedAtMs <= 0 {
				ev.CapturedAtMs = time.Now().UnixMilli()
			}
			if err := onEvent(ev); err != nil {
				return err
			}
		}
	}
}
