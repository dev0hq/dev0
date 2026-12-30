package db

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgproto3"
)

// CDCMode identifies how a CDC feed is currently capturing changes.
type CDCMode string

const (
	CDCModeLogical      CDCMode = "logical"
	CDCModeTrigger      CDCMode = "trigger"
	CDCModePoll         CDCMode = "poll"
	CDCModePollFallback CDCMode = "poll_fallback"
)

// ErrCDCPrivilegeDenied marks errors indicating the DB lacks logical replication, binlog, or trigger privileges.
var ErrCDCPrivilegeDenied = errors.New("cdc privilege denied")

// IsCDCPrivilegeError reports whether err indicates missing replication, binlog, or trigger privileges.
func IsCDCPrivilegeError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrCDCPrivilegeDenied) {
		return true
	}
	msg := strings.ToLower(err.Error())
	for _, needle := range []string{
		"42501",
		"permission denied",
		"must be superuser",
		"replication role",
		"logical replication",
		"wal_level",
		"not permitted",
		"access denied",
		"1227",
		"1045",
		"1381",
		"binary logging",
		"binlog is not open",
		"readonly",
		"read-only",
		"attempt to write a readonly database",
		"unable to open database file",
	} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}

var (
	pgIdentRe    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,62}$`)
	pgEpochTime  = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	maxPGPayload = 16 << 20
)

// FormatPGLSN formats a 64-bit PostgreSQL WAL LSN as X/Y.
func FormatPGLSN(lsn uint64) string {
	return fmt.Sprintf("%X/%X", uint32(lsn>>32), uint32(lsn)) //nolint:gosec // intentional upper/lower 32-bit split
}

// ParsePGLSN parses a PostgreSQL WAL LSN string (X/Y).
func ParsePGLSN(s string) (uint64, error) {
	parts := strings.Split(strings.TrimSpace(s), "/")
	if len(parts) != 2 {
		return 0, fmt.Errorf("invalid postgres LSN %q", s)
	}
	hi, err := strconv.ParseUint(parts[0], 16, 32)
	if err != nil {
		return 0, fmt.Errorf("invalid postgres LSN high part %q: %w", s, err)
	}
	lo, err := strconv.ParseUint(parts[1], 16, 32)
	if err != nil {
		return 0, fmt.Errorf("invalid postgres LSN low part %q: %w", s, err)
	}
	return (hi << 32) | lo, nil
}

// PGOutputColumn describes a single column from a pgoutput Relation ('R') message.
type PGOutputColumn struct {
	Flags   byte
	Name    string
	TypeOID uint32
	TypeMod int32
}

// PGOutputRelation holds table schema metadata announced by a pgoutput Relation ('R') message.
type PGOutputRelation struct {
	ID              uint32
	Namespace       string
	Name            string
	ReplicaIdentity byte
	Columns         []PGOutputColumn
}

func (r PGOutputRelation) fullTableName() string {
	if r.Namespace == "" || r.Namespace == "public" {
		return r.Name
	}
	return r.Namespace + "." + r.Name
}

// PGXLogData represents a decoded PostgreSQL CopyData XLogData ('w') frame.
type PGXLogData struct {
	WALStart   uint64
	WALEnd     uint64
	ServerTime time.Time
	Data       []byte
}

// PGKeepalive represents a decoded PostgreSQL PrimaryKeepalive ('k') frame.
type PGKeepalive struct {
	WALEnd         uint64
	ServerTime     time.Time
	ReplyRequested bool
}

// DecodePGXLogData decodes a PostgreSQL CopyData XLogData ('w') message.
func DecodePGXLogData(raw []byte) (PGXLogData, error) {
	if len(raw) < 25 || raw[0] != 'w' {
		return PGXLogData{}, fmt.Errorf("invalid postgres XLogData frame")
	}
	if len(raw) > maxPGPayload {
		return PGXLogData{}, fmt.Errorf("postgres XLogData frame exceeds %d MiB cap", maxPGPayload>>20)
	}
	walStart := binary.BigEndian.Uint64(raw[1:9])
	walEnd := binary.BigEndian.Uint64(raw[9:17])
	tsMicros := int64(binary.BigEndian.Uint64(raw[17:25])) //nolint:gosec // intentional signed PG timestamp
	return PGXLogData{
		WALStart:   walStart,
		WALEnd:     walEnd,
		ServerTime: pgEpochTime.Add(time.Duration(tsMicros) * time.Microsecond),
		Data:       raw[25:],
	}, nil
}

// DecodePGKeepalive decodes a PostgreSQL CopyData PrimaryKeepalive ('k') message.
func DecodePGKeepalive(raw []byte) (PGKeepalive, error) {
	if len(raw) < 18 || raw[0] != 'k' {
		return PGKeepalive{}, fmt.Errorf("invalid postgres keepalive frame")
	}
	walEnd := binary.BigEndian.Uint64(raw[1:9])
	tsMicros := int64(binary.BigEndian.Uint64(raw[9:17])) //nolint:gosec // intentional signed PG timestamp
	return PGKeepalive{
		WALEnd:         walEnd,
		ServerTime:     pgEpochTime.Add(time.Duration(tsMicros) * time.Microsecond),
		ReplyRequested: raw[17] != 0,
	}, nil
}

// EncodePGStandbyStatusUpdate encodes a 34-byte PostgreSQL StandbyStatusUpdate ('r') CopyData frame.
func EncodePGStandbyStatusUpdate(lsn uint64, now time.Time) []byte {
	var buf [34]byte
	buf[0] = 'r'
	binary.BigEndian.PutUint64(buf[1:9], lsn)
	binary.BigEndian.PutUint64(buf[9:17], lsn)
	binary.BigEndian.PutUint64(buf[17:25], lsn)
	ts := uint64(now.UTC().Sub(pgEpochTime).Microseconds()) //nolint:gosec // PG protocol timestamp encoding
	binary.BigEndian.PutUint64(buf[25:33], ts)
	buf[33] = 0
	return buf[:]
}

// PGOutputDecoder decodes PostgreSQL pgoutput v1 binary logical replication messages into CDCEvents.
type PGOutputDecoder struct {
	relations     map[uint32]PGOutputRelation
	redactSecrets bool
	lastXID       uint32
	lastLSN       uint64
	seq           uint64
}

// NewPGOutputDecoder creates a new pgoutput v1 decoder (redactSecrets defaults to fail-closed when enabled).
func NewPGOutputDecoder(redactSecrets bool) *PGOutputDecoder {
	return &PGOutputDecoder{
		relations:     make(map[uint32]PGOutputRelation),
		redactSecrets: redactSecrets,
	}
}

// LastLSN returns the most recently observed commit/WAL LSN.
func (d *PGOutputDecoder) LastLSN() uint64 { return d.lastLSN }

// DecodeMessage parses a single pgoutput message payload (starting with the 1-byte tag).
func (d *PGOutputDecoder) DecodeMessage(msg []byte) ([]CDCEvent, error) {
	if len(msg) == 0 {
		return nil, fmt.Errorf("empty pgoutput message")
	}
	if len(msg) > maxPGPayload {
		return nil, fmt.Errorf("pgoutput message exceeds %d MiB cap", maxPGPayload>>20)
	}
	tag := msg[0]
	body := msg[1:]
	switch tag {
	case 'B': // Begin
		if len(body) < 20 {
			return nil, fmt.Errorf("truncated pgoutput Begin message")
		}
		d.lastLSN = binary.BigEndian.Uint64(body[0:8])
		d.lastXID = binary.BigEndian.Uint32(body[16:20])
		return nil, nil
	case 'C': // Commit
		if len(body) < 25 {
			return nil, fmt.Errorf("truncated pgoutput Commit message")
		}
		d.lastLSN = binary.BigEndian.Uint64(body[9:17])
		return nil, nil
	case 'R': // Relation
		rel, err := decodePGRelation(body)
		if err != nil {
			return nil, err
		}
		d.relations[rel.ID] = rel
		return nil, nil
	case 'I': // Insert
		ev, err := d.decodePGInsert(body)
		if err != nil {
			return nil, err
		}
		return []CDCEvent{ev}, nil
	case 'U': // Update
		ev, err := d.decodePGUpdate(body)
		if err != nil {
			return nil, err
		}
		return []CDCEvent{ev}, nil
	case 'D': // Delete
		ev, err := d.decodePGDelete(body)
		if err != nil {
			return nil, err
		}
		return []CDCEvent{ev}, nil
	case 'T': // Truncate
		return d.decodePGTruncate(body)
	case 'Y', 'O', 'M': // Type, Origin, Message
		return nil, nil
	default:
		return nil, fmt.Errorf("unsupported pgoutput message tag %q (0x%02x)", tag, tag)
	}
}

func readPGCString(b []byte, pos int) (string, int, error) {
	if pos < 0 || pos >= len(b) {
		return "", pos, fmt.Errorf("truncated pgoutput string")
	}
	for i := pos; i < len(b); i++ {
		if b[i] == 0 {
			return string(b[pos:i]), i + 1, nil
		}
	}
	return "", pos, fmt.Errorf("unterminated pgoutput cstring")
}

func decodePGRelation(body []byte) (PGOutputRelation, error) {
	if len(body) < 7 {
		return PGOutputRelation{}, fmt.Errorf("truncated pgoutput Relation header")
	}
	rel := PGOutputRelation{ID: binary.BigEndian.Uint32(body[0:4])}
	pos := 4
	var err error
	rel.Namespace, pos, err = readPGCString(body, pos)
	if err != nil {
		return PGOutputRelation{}, err
	}
	rel.Name, pos, err = readPGCString(body, pos)
	if err != nil {
		return PGOutputRelation{}, err
	}
	if pos+3 > len(body) {
		return PGOutputRelation{}, fmt.Errorf("truncated pgoutput Relation replica identity")
	}
	rel.ReplicaIdentity = body[pos]
	pos++
	colCount := int(binary.BigEndian.Uint16(body[pos : pos+2]))
	pos += 2
	if colCount > maxAnalyticsColumns*4 {
		return PGOutputRelation{}, fmt.Errorf("pgoutput Relation column count %d exceeds cap", colCount)
	}
	rel.Columns = make([]PGOutputColumn, 0, colCount)
	for range colCount {
		if pos >= len(body) {
			return PGOutputRelation{}, fmt.Errorf("truncated pgoutput Relation column flags")
		}
		col := PGOutputColumn{Flags: body[pos]}
		pos++
		col.Name, pos, err = readPGCString(body, pos)
		if err != nil {
			return PGOutputRelation{}, err
		}
		if pos+8 > len(body) {
			return PGOutputRelation{}, fmt.Errorf("truncated pgoutput Relation column metadata")
		}
		col.TypeOID = binary.BigEndian.Uint32(body[pos : pos+4])
		col.TypeMod = int32(binary.BigEndian.Uint32(body[pos+4 : pos+8])) //nolint:gosec // intentional signed type modifier
		pos += 8
		rel.Columns = append(rel.Columns, col)
	}
	return rel, nil
}

func (d *PGOutputDecoder) decodePGTuple(rel PGOutputRelation, body []byte, pos int) (map[string]any, string, int, error) {
	if pos+2 > len(body) {
		return nil, "", pos, fmt.Errorf("truncated pgoutput tuple column count")
	}
	nCols := int(binary.BigEndian.Uint16(body[pos : pos+2]))
	pos += 2
	if nCols > maxAnalyticsColumns*4 {
		return nil, "", pos, fmt.Errorf("pgoutput tuple column count %d exceeds cap", nCols)
	}
	row := make(map[string]any, nCols)
	var pk string
	for i := range nCols {
		if pos >= len(body) {
			return nil, "", pos, fmt.Errorf("truncated pgoutput tuple kind byte")
		}
		kind := body[pos]
		pos++
		colName := fmt.Sprintf("col%d", i+1)
		isKey := false
		if i < len(rel.Columns) {
			colName = rel.Columns[i].Name
			isKey = rel.Columns[i].Flags&1 != 0
		}
		switch kind {
		case 'n':
			row[colName] = nil
		case 'u':
			row[colName] = "[UNCHANGED_TOAST]"
		case 't', 'b':
			if pos+4 > len(body) {
				return nil, "", pos, fmt.Errorf("truncated pgoutput tuple value length")
			}
			lnU := uint64(binary.BigEndian.Uint32(body[pos : pos+4]))
			pos += 4
			if avail := len(body) - pos; avail < 0 || lnU > uint64(avail) { //nolint:gosec // avail >= 0 guarded
				return nil, "", pos, fmt.Errorf("pgoutput tuple value length out of bounds")
			}
			ln := int(lnU) //nolint:gosec // bounded by len(body)-pos
			valBytes := body[pos : pos+ln]
			pos += ln
			var val string
			if kind == 'b' {
				val = hex.EncodeToString(valBytes)
			} else {
				val = string(valBytes)
			}
			row[colName] = val
			if isKey && pk == "" {
				pk = val
			}
		default:
			return nil, "", pos, fmt.Errorf("unknown pgoutput tuple value kind 0x%02x", kind)
		}
	}
	if d.redactSecrets {
		row = redactCDCRow(row)
	}
	return row, pk, pos, nil
}

func (d *PGOutputDecoder) nextEvent(rel PGOutputRelation, op, pk string, before, after map[string]any) CDCEvent {
	d.seq++
	return CDCEvent{
		ID:           fmt.Sprintf("pg-%d-%d", d.lastXID, d.seq),
		Seq:          d.seq,
		Engine:       "postgres",
		Table:        rel.fullTableName(),
		Op:           op,
		PK:           pk,
		Before:       before,
		Row:          after,
		CapturedAtMs: time.Now().UnixMilli(),
		Source:       "postgres_pgoutput",
	}
}

func (d *PGOutputDecoder) decodePGInsert(body []byte) (CDCEvent, error) {
	if len(body) < 5 {
		return CDCEvent{}, fmt.Errorf("truncated pgoutput Insert message")
	}
	relID := binary.BigEndian.Uint32(body[0:4])
	rel, ok := d.relations[relID]
	if !ok {
		return CDCEvent{}, fmt.Errorf("unknown pgoutput relation id %d", relID)
	}
	if body[4] != 'N' {
		return CDCEvent{}, fmt.Errorf("expected 'N' tuple in pgoutput Insert, got 0x%02x", body[4])
	}
	row, pk, _, err := d.decodePGTuple(rel, body, 5)
	if err != nil {
		return CDCEvent{}, err
	}
	return d.nextEvent(rel, "insert", pk, nil, row), nil
}

func (d *PGOutputDecoder) decodePGUpdate(body []byte) (CDCEvent, error) {
	if len(body) < 5 {
		return CDCEvent{}, fmt.Errorf("truncated pgoutput Update message")
	}
	relID := binary.BigEndian.Uint32(body[0:4])
	rel, ok := d.relations[relID]
	if !ok {
		return CDCEvent{}, fmt.Errorf("unknown pgoutput relation id %d", relID)
	}
	pos := 4
	var (
		before map[string]any
		pk     string
		err    error
	)
	if body[pos] == 'K' || body[pos] == 'O' {
		pos++
		before, pk, pos, err = d.decodePGTuple(rel, body, pos)
		if err != nil {
			return CDCEvent{}, err
		}
	}
	if pos >= len(body) || body[pos] != 'N' {
		return CDCEvent{}, fmt.Errorf("expected 'N' tuple in pgoutput Update")
	}
	pos++
	after, afterPK, _, err := d.decodePGTuple(rel, body, pos)
	if err != nil {
		return CDCEvent{}, err
	}
	if afterPK != "" {
		pk = afterPK
	}
	return d.nextEvent(rel, "update", pk, before, after), nil
}

func (d *PGOutputDecoder) decodePGDelete(body []byte) (CDCEvent, error) {
	if len(body) < 5 {
		return CDCEvent{}, fmt.Errorf("truncated pgoutput Delete message")
	}
	relID := binary.BigEndian.Uint32(body[0:4])
	rel, ok := d.relations[relID]
	if !ok {
		return CDCEvent{}, fmt.Errorf("unknown pgoutput relation id %d", relID)
	}
	if body[4] != 'K' && body[4] != 'O' {
		return CDCEvent{}, fmt.Errorf("expected 'K' or 'O' tuple in pgoutput Delete, got 0x%02x", body[4])
	}
	before, pk, _, err := d.decodePGTuple(rel, body, 5)
	if err != nil {
		return CDCEvent{}, err
	}
	return d.nextEvent(rel, "delete", pk, before, nil), nil
}

func (d *PGOutputDecoder) decodePGTruncate(body []byte) ([]CDCEvent, error) {
	if len(body) < 5 {
		return nil, fmt.Errorf("truncated pgoutput Truncate message")
	}
	nRels := int(binary.BigEndian.Uint32(body[0:4]))
	if nRels < 0 || nRels > maxAnalyticsColumns {
		return nil, fmt.Errorf("pgoutput Truncate relation count %d exceeds cap", nRels)
	}
	pos := 5 // skip option flags byte
	if pos+nRels*4 > len(body) {
		return nil, fmt.Errorf("truncated pgoutput Truncate relation ids")
	}
	out := make([]CDCEvent, 0, nRels)
	for range nRels {
		relID := binary.BigEndian.Uint32(body[pos : pos+4])
		pos += 4
		if rel, ok := d.relations[relID]; ok {
			out = append(out, d.nextEvent(rel, "truncate", "", nil, nil))
		}
	}
	return out, nil
}

func ensureReplicationConnParam(connString string) (string, error) {
	trimmed := strings.TrimSpace(connString)
	if trimmed == "" {
		return "", fmt.Errorf("postgres connection string is required")
	}
	if strings.HasPrefix(trimmed, "postgres://") || strings.HasPrefix(trimmed, "postgresql://") {
		u, err := url.Parse(trimmed)
		if err != nil {
			return "", fmt.Errorf("invalid postgres URL: %w", err)
		}
		q := u.Query()
		if q.Get("replication") == "" {
			q.Set("replication", "database")
			u.RawQuery = q.Encode()
		}
		return u.String(), nil
	}
	if !strings.Contains(strings.ToLower(trimmed), "replication=") {
		return trimmed + " replication=database", nil
	}
	return trimmed, nil
}

// StartPostgresLogicalReplication opens a pgx/v5/pgconn logical replication stream using pgoutput v1.
// Privilege errors are wrapped with ErrCDCPrivilegeDenied so callers can fall back to polling CDC.
func StartPostgresLogicalReplication(
	ctx context.Context,
	connString, slotName, publication string,
	startLSN uint64,
	redactSecrets bool,
	onEvent func(CDCEvent) error,
) error {
	if !pgIdentRe.MatchString(slotName) {
		return fmt.Errorf("invalid postgres replication slot name %q", slotName)
	}
	if !pgIdentRe.MatchString(publication) {
		return fmt.Errorf("invalid postgres publication name %q", publication)
	}
	if onEvent == nil {
		return fmt.Errorf("CDC event callback is required")
	}
	repConnStr, err := ensureReplicationConnParam(connString)
	if err != nil {
		return err
	}
	pgConn, err := pgconn.Connect(ctx, repConnStr)
	if err != nil {
		if IsCDCPrivilegeError(err) {
			return fmt.Errorf("%w: %w", ErrCDCPrivilegeDenied, err)
		}
		return fmt.Errorf("connect postgres replication: %w", err)
	}
	defer func() { _ = pgConn.Close(context.Background()) }()

	query := fmt.Sprintf(
		`START_REPLICATION SLOT "%s" LOGICAL %s (proto_version '1', publication_names '%s')`,
		slotName, FormatPGLSN(startLSN), publication,
	)
	fe := pgConn.Frontend()
	fe.Send(&pgproto3.Query{String: query})
	if err := fe.Flush(); err != nil {
		return fmt.Errorf("send START_REPLICATION: %w", err)
	}
	dec := NewPGOutputDecoder(redactSecrets)
	for {
		if err := ctx.Err(); err != nil {
			return nil
		}
		msg, err := pgConn.ReceiveMessage(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			if IsCDCPrivilegeError(err) {
				return fmt.Errorf("%w: %w", ErrCDCPrivilegeDenied, err)
			}
			return fmt.Errorf("receive postgres replication message: %w", err)
		}
		switch m := msg.(type) {
		case *pgproto3.CopyBothResponse:
			continue
		case *pgproto3.ErrorResponse:
			errMsg := fmt.Errorf("postgres replication error %s: %s", m.Code, m.Message)
			if m.Code == "42501" || IsCDCPrivilegeError(errMsg) {
				return fmt.Errorf("%w: %w", ErrCDCPrivilegeDenied, errMsg)
			}
			return errMsg
		case *pgproto3.CopyDone:
			return nil
		case *pgproto3.CopyData:
			if len(m.Data) == 0 {
				continue
			}
			switch m.Data[0] {
			case 'w':
				xlog, xerr := DecodePGXLogData(m.Data)
				if xerr != nil {
					return xerr
				}
				evs, derr := dec.DecodeMessage(xlog.Data)
				if derr != nil {
					return derr
				}
				for _, ev := range evs {
					if err := onEvent(ev); err != nil {
						return err
					}
				}
			case 'k':
				ka, kerr := DecodePGKeepalive(m.Data)
				if kerr != nil {
					return kerr
				}
				if ka.ReplyRequested {
					statusLSN := dec.LastLSN()
					if ka.WALEnd > statusLSN {
						statusLSN = ka.WALEnd
					}
					fe.Send(&pgproto3.CopyData{Data: EncodePGStandbyStatusUpdate(statusLSN, time.Now())})
					if err := fe.Flush(); err != nil {
						return fmt.Errorf("send standby status update: %w", err)
					}
				}
			}
		}
	}
}
