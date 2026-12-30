package db

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func buildPGCString(b *bytes.Buffer, s string) {
	b.WriteString(s)
	b.WriteByte(0)
}

func buildPGRelationMsg(relID uint32, ns, name string, cols []PGOutputColumn) []byte {
	var b bytes.Buffer
	b.WriteByte('R')
	_ = binary.Write(&b, binary.BigEndian, relID)
	buildPGCString(&b, ns)
	buildPGCString(&b, name)
	b.WriteByte('d') // replica identity default
	_ = binary.Write(&b, binary.BigEndian, uint16(len(cols)))
	for _, c := range cols {
		b.WriteByte(c.Flags)
		buildPGCString(&b, c.Name)
		_ = binary.Write(&b, binary.BigEndian, c.TypeOID)
		_ = binary.Write(&b, binary.BigEndian, c.TypeMod)
	}
	return b.Bytes()
}

func buildPGTuple(vals []string, nullIdx int) []byte {
	var b bytes.Buffer
	_ = binary.Write(&b, binary.BigEndian, uint16(len(vals)))
	for i, v := range vals {
		if i == nullIdx {
			b.WriteByte('n')
			continue
		}
		b.WriteByte('t')
		_ = binary.Write(&b, binary.BigEndian, uint32(len(v)))
		b.WriteString(v)
	}
	return b.Bytes()
}

func TestPGOutputDecoderFullLifecycleAndRedaction(t *testing.T) {
	dec := NewPGOutputDecoder(true)

	// Begin
	var begin bytes.Buffer
	begin.WriteByte('B')
	_ = binary.Write(&begin, binary.BigEndian, uint64(0x100000002))
	_ = binary.Write(&begin, binary.BigEndian, uint64(123456))
	_ = binary.Write(&begin, binary.BigEndian, uint32(99))
	if evs, err := dec.DecodeMessage(begin.Bytes()); err != nil || len(evs) != 0 {
		t.Fatalf("Begin decode failed: evs=%v err=%v", evs, err)
	}
	if dec.LastLSN() != 0x100000002 {
		t.Fatalf("unexpected LSN: %X", dec.LastLSN())
	}

	// Relation
	relMsg := buildPGRelationMsg(16384, "public", "users", []PGOutputColumn{
		{Flags: 1, Name: "id", TypeOID: 23},
		{Flags: 0, Name: "email", TypeOID: 25},
		{Flags: 0, Name: "password", TypeOID: 25},
	})
	if evs, err := dec.DecodeMessage(relMsg); err != nil || len(evs) != 0 {
		t.Fatalf("Relation decode failed: evs=%v err=%v", evs, err)
	}

	// Insert
	var ins bytes.Buffer
	ins.WriteByte('I')
	_ = binary.Write(&ins, binary.BigEndian, uint32(16384))
	ins.WriteByte('N')
	ins.Write(buildPGTuple([]string{"42", "a@b.test", "hunter2"}, -1))
	evs, err := dec.DecodeMessage(ins.Bytes())
	if err != nil || len(evs) != 1 {
		t.Fatalf("Insert decode failed: evs=%+v err=%v", evs, err)
	}
	if evs[0].Op != "insert" || evs[0].Table != "users" || evs[0].PK != "42" || evs[0].Source != "postgres_pgoutput" {
		t.Fatalf("unexpected insert event: %+v", evs[0])
	}
	if evs[0].Row["password"] != "[REDACTED]" {
		t.Fatalf("expected password redacted, got %+v", evs[0].Row)
	}

	// Update with old key + new tuple
	var upd bytes.Buffer
	upd.WriteByte('U')
	_ = binary.Write(&upd, binary.BigEndian, uint32(16384))
	upd.WriteByte('K')
	upd.Write(buildPGTuple([]string{"42", "old@b.test", "pw1"}, 2))
	upd.WriteByte('N')
	upd.Write(buildPGTuple([]string{"42", "new@b.test", "pw2"}, -1))
	evs, err = dec.DecodeMessage(upd.Bytes())
	if err != nil || len(evs) != 1 || evs[0].Op != "update" || evs[0].Before["email"] != "old@b.test" || evs[0].Row["email"] != "new@b.test" {
		t.Fatalf("unexpected update event: evs=%+v err=%v", evs, err)
	}
	if evs[0].Row["password"] != "[REDACTED]" {
		t.Fatalf("expected updated password redacted")
	}

	// Delete
	var del bytes.Buffer
	del.WriteByte('D')
	_ = binary.Write(&del, binary.BigEndian, uint32(16384))
	del.WriteByte('K')
	del.Write(buildPGTuple([]string{"42", "new@b.test", "pw2"}, -1))
	evs, err = dec.DecodeMessage(del.Bytes())
	if err != nil || len(evs) != 1 || evs[0].Op != "delete" || evs[0].PK != "42" {
		t.Fatalf("unexpected delete event: evs=%+v err=%v", evs, err)
	}

	// XLogData, Keepalive, StandbyStatusUpdate
	var xlog bytes.Buffer
	xlog.WriteByte('w')
	_ = binary.Write(&xlog, binary.BigEndian, uint64(0x10))
	_ = binary.Write(&xlog, binary.BigEndian, uint64(0x20))
	_ = binary.Write(&xlog, binary.BigEndian, uint64(1000))
	xlog.Write(ins.Bytes())
	xd, err := DecodePGXLogData(xlog.Bytes())
	if err != nil || xd.WALStart != 0x10 || xd.WALEnd != 0x20 || len(xd.Data) != ins.Len() {
		t.Fatalf("DecodePGXLogData failed: %+v err=%v", xd, err)
	}

	var ka bytes.Buffer
	ka.WriteByte('k')
	_ = binary.Write(&ka, binary.BigEndian, uint64(0x30))
	_ = binary.Write(&ka, binary.BigEndian, uint64(5000))
	ka.WriteByte(1)
	kParsed, err := DecodePGKeepalive(ka.Bytes())
	if err != nil || kParsed.WALEnd != 0x30 || !kParsed.ReplyRequested {
		t.Fatalf("DecodePGKeepalive failed: %+v err=%v", kParsed, err)
	}
	standby := EncodePGStandbyStatusUpdate(0x30, time.Now())
	if len(standby) != 34 || standby[0] != 'r' || binary.BigEndian.Uint64(standby[1:9]) != 0x30 {
		t.Fatalf("unexpected standby frame: %x", standby)
	}

	// Truncated payloads fail cleanly without panic.
	for _, bad := range [][]byte{{}, {'B'}, {'C', 1}, {'R', 1, 2}, {'I', 1}, {'U', 1}, {'D', 1}} {
		if _, err := dec.DecodeMessage(bad); err == nil {
			t.Errorf("expected error for truncated pgoutput tag %x", bad)
		}
	}
	if _, err := ParsePGLSN("bad"); err == nil {
		t.Fatal("expected ParsePGLSN error")
	}
	if lsn, err := ParsePGLSN("1/2A"); err != nil || FormatPGLSN(lsn) != "1/2A" {
		t.Fatalf("LSN round-trip mismatch: %X err=%v", lsn, err)
	}
}

func buildMySQLBinlogEvent(evType byte, logPos uint32, body []byte) []byte {
	total := mysqlBinlogHeaderLen + len(body)
	var b bytes.Buffer
	_ = binary.Write(&b, binary.LittleEndian, uint32(1700000000))
	b.WriteByte(evType)
	_ = binary.Write(&b, binary.LittleEndian, uint32(1))
	_ = binary.Write(&b, binary.LittleEndian, uint32(total))
	_ = binary.Write(&b, binary.LittleEndian, logPos)
	_ = binary.Write(&b, binary.LittleEndian, uint16(0))
	b.Write(body)
	return b.Bytes()
}

func wrapMySQLWirePacket(payload []byte) []byte {
	out := make([]byte, 4+len(payload))
	out[0] = byte(len(payload))
	out[1] = byte(len(payload) >> 8)
	out[2] = byte(len(payload) >> 16)
	out[3] = 1
	copy(out[4:], payload)
	return out
}

func TestMySQLBinlogDecoderAndPrivilegeError(t *testing.T) {
	dec := NewMySQLBinlogDecoder("mysql", true)

	// FORMAT_DESCRIPTION_EVENT with CRC32 checksum (alg=1 + 4-byte CRC).
	fde := make([]byte, 62)
	binary.LittleEndian.PutUint16(fde[0:2], 4)
	fde[56] = 19
	fde[len(fde)-5] = 1
	if _, err := dec.ParseEvent(buildMySQLBinlogEvent(MySQLEventFormatDesc, 120, fde)); err != nil {
		t.Fatalf("FDE failed: %v", err)
	}

	// ROTATE_EVENT (with trailing 4-byte CRC)
	var rot bytes.Buffer
	_ = binary.Write(&rot, binary.LittleEndian, uint64(4))
	rot.WriteString("mysql-bin.000002")
	rot.Write(make([]byte, 4))
	if _, err := dec.ParseEvent(buildMySQLBinlogEvent(MySQLEventRotate, 150, rot.Bytes())); err != nil {
		t.Fatalf("Rotate failed: %v", err)
	}
	if file, pos := dec.LastPosition(); file != "mysql-bin.000002" || pos != 4 {
		t.Fatalf("unexpected binlog position: %s:%d", file, pos)
	}

	// TABLE_MAP_EVENT: table_id=7, schema="app", table="users", cols=[LONG, VARCHAR(255)]
	var tm bytes.Buffer
	tm.Write([]byte{7, 0, 0, 0, 0, 0})
	_ = binary.Write(&tm, binary.LittleEndian, uint16(0))
	tm.WriteByte(3)
	tm.WriteString("app")
	tm.WriteByte(0)
	tm.WriteByte(5)
	tm.WriteString("users")
	tm.WriteByte(0)
	tm.WriteByte(2)
	tm.Write([]byte{mysqlTypeLong, mysqlTypeVarchar})
	tm.WriteByte(2)
	_ = binary.Write(&tm, binary.LittleEndian, uint16(255))
	tm.Write(make([]byte, 4)) // CRC32
	if _, err := dec.ParseEvent(buildMySQLBinlogEvent(MySQLEventTableMap, 200, tm.Bytes())); err != nil {
		t.Fatalf("TableMap failed: %v", err)
	}

	// WRITE_ROWS_EVENTv2: row (id=99, name="alice")
	var wr bytes.Buffer
	wr.Write([]byte{7, 0, 0, 0, 0, 0})
	_ = binary.Write(&wr, binary.LittleEndian, uint16(0))
	_ = binary.Write(&wr, binary.LittleEndian, uint16(2)) // extraLen=2 (no extra bytes)
	wr.WriteByte(2)                                       // colCount
	wr.WriteByte(0x03)                                    // present bitmap: both cols
	wr.WriteByte(0x00)                                    // null bitmap: none null
	_ = binary.Write(&wr, binary.LittleEndian, int32(99))
	wr.WriteByte(5)
	wr.WriteString("alice")
	wr.Write(make([]byte, 4)) // CRC32

	stream := bytes.NewBuffer(wrapMySQLWirePacket(append([]byte{0x00}, buildMySQLBinlogEvent(MySQLEventWriteRowsV2, 260, wr.Bytes())...)))
	var got []CDCEvent
	if err := ReadMySQLBinlogStream(context.Background(), stream, dec, func(ev CDCEvent) error {
		got = append(got, ev)
		return nil
	}); err != nil {
		t.Fatalf("ReadMySQLBinlogStream failed: %v", err)
	}
	if len(got) != 1 || got[0].Op != "insert" || got[0].Table != "app.users" || got[0].Row["col1"] != int64(99) || got[0].Row["col2"] != "alice" {
		t.Fatalf("unexpected decoded mysql row event: %+v", got)
	}

	// ERR packet with errno 1227 (ER_SPECIFIC_ACCESS_DENIED_ERROR) must wrap ErrCDCPrivilegeDenied.
	var errPkt bytes.Buffer
	errPkt.WriteByte(0xFF)
	_ = binary.Write(&errPkt, binary.LittleEndian, uint16(1227))
	errPkt.WriteString("#42000Access denied; you need the REPLICATION SLAVE privilege")
	_, _, err := dec.ParsePacket(errPkt.Bytes())
	if !errors.Is(err, ErrCDCPrivilegeDenied) || !IsCDCPrivilegeError(err) {
		t.Fatalf("expected ErrCDCPrivilegeDenied for mysql errno 1227, got %v", err)
	}

	// COM_BINLOG_DUMP packet header sanity check.
	dumpPkt := BuildMySQLBinlogDumpPacket("mysql-bin.000002", 4, 0, 1001)
	if dumpPkt[4] != 0x12 || !strings.HasSuffix(string(dumpPkt), "mysql-bin.000002") {
		t.Fatalf("unexpected COM_BINLOG_DUMP packet: %x", dumpPkt)
	}
}

func TestSQLiteTriggersWALAndHybridFallback(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "trig.sqlite")
	h, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	h.SetMaxOpenConns(1)
	defer func() { _ = h.Close() }()

	if _, err := h.Exec(`PRAGMA journal_mode = WAL;
		CREATE TABLE orders (id INTEGER PRIMARY KEY, item TEXT, api_key TEXT);`); err != nil {
		t.Fatal(err)
	}
	walState, err := InspectSQLiteWALState(context.Background(), h, dbPath)
	if err != nil {
		t.Fatalf("InspectSQLiteWALState: %v", err)
	}
	if walState.JournalMode != "wal" {
		t.Fatalf("expected wal journal mode, got %+v", walState)
	}

	hybrid, err := NewCDCHybridFeed(CDCHybridConfig{
		CDCSourceSpec: CDCSourceSpec{
			SessionID: "s1",
			Engine:    "sqlite",
			Table:     "orders",
			PKColumn:  "id",
		},
	}, h, nil)
	if err != nil {
		t.Fatalf("NewCDCHybridFeed: %v", err)
	}
	mode, err := hybrid.Activate(context.Background(), nil)
	if err != nil || mode != CDCModeTrigger {
		t.Fatalf("expected trigger mode, got mode=%q err=%v", mode, err)
	}

	if _, err := h.Exec(`INSERT INTO orders (id, item, api_key) VALUES (1, 'book', 'sk_live_1');
		UPDATE orders SET item = 'pen' WHERE id = 1;
		DELETE FROM orders WHERE id = 1;`); err != nil {
		t.Fatal(err)
	}
	evs, err := hybrid.PollOnce(context.Background())
	if err != nil {
		t.Fatalf("PollOnce trigger: %v", err)
	}
	if len(evs) != 3 || evs[0].Op != "insert" || evs[1].Op != "update" || evs[2].Op != "delete" {
		t.Fatalf("expected insert/update/delete trigger events, got %+v", evs)
	}
	if evs[0].Source != "sqlite_trigger" {
		t.Fatalf("unexpected source: %+v", evs[0])
	}
	if evs[0].Row != nil && evs[0].Row["api_key"] != "[REDACTED]" {
		t.Fatalf("expected secret redacted on hydrated trigger row: %+v", evs[0].Row)
	}

	if err := DropSQLiteCDCTriggers(context.Background(), h, "orders"); err != nil {
		t.Fatalf("DropSQLiteCDCTriggers: %v", err)
	}

	// Verify graceful fallback to polling CDC on simulated Postgres replication privilege error.
	pgHybrid, err := NewCDCHybridFeed(CDCHybridConfig{
		CDCSourceSpec: CDCSourceSpec{
			SessionID: "pg-fb",
			Engine:    "postgres",
			Table:     "orders",
			PKColumn:  "id",
		},
	}, h, nil)
	if err != nil {
		t.Fatalf("NewCDCHybridFeed postgres: %v", err)
	}
	fbMode, err := pgHybrid.Activate(context.Background(), func(_ context.Context) error {
		return fmt.Errorf("ERROR: permission denied for replication (SQLSTATE 42501)")
	})
	if err != nil || fbMode != CDCModePollFallback {
		t.Fatalf("expected poll_fallback on privilege error, got mode=%q err=%v", fbMode, err)
	}
	st := pgHybrid.Status()
	if st.Mode != CDCModePollFallback || !strings.Contains(st.FallbackReason, "42501") {
		t.Fatalf("unexpected hybrid fallback status: %+v", st)
	}
}
