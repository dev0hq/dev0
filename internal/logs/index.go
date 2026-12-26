package logs

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultSessionIndexMaxBytes caps the in-memory rotating session log index at 25 MiB.
	DefaultSessionIndexMaxBytes int64 = 25 << 20
	// DefaultSessionIndexMaxEntries caps total indexed entries per session.
	DefaultSessionIndexMaxEntries = 50000
	maxQueryV2Limit               = 5000
)

// QueryV2Options configures structured predicate and time-range log queries.
type QueryV2Options struct {
	Query    string `json:"query,omitempty"`
	Source   string `json:"source,omitempty"`
	Level    string `json:"level,omitempty"`
	MinLevel string `json:"minLevel,omitempty"`
	Since    string `json:"since,omitempty"`
	Limit    int    `json:"limit,omitempty"`
}

type levelPredicate struct {
	op   string // =, !=, >=, >, <=, <
	rank int
}

type fieldPredicate struct {
	key    string
	val    string
	negate bool
}

// ParsedQuery represents a compiled QueryLogsV2 predicate expression.
type ParsedQuery struct {
	SinceUnixMilli int64
	Sources        []string
	ExcludeSources []string
	Levels         []levelPredicate
	Fields         []fieldPredicate
	Terms          []string
	NegateTerms    []string
	Regexes        []*regexp.Regexp
	NegateRegexes  []*regexp.Regexp
}

// ParseDurationOrTime parses relative lookbacks like "15m", "1h30m", "2d" or RFC3339 timestamps.
func ParseDurationOrTime(raw string, now time.Time) (int64, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, nil
	}
	if strings.HasSuffix(strings.ToLower(s), "d") && len(s) > 1 {
		daysStr := strings.TrimSuffix(strings.ToLower(s), "d")
		if days, err := strconv.ParseFloat(daysStr, 64); err == nil && days >= 0 && days <= 365 {
			return now.Add(-time.Duration(days * float64(24*time.Hour))).UnixMilli(), nil
		}
	}
	if d, err := time.ParseDuration(s); err == nil {
		if d < 0 {
			return 0, fmt.Errorf("since duration must be positive (got %q)", raw)
		}
		return now.Add(-d).UnixMilli(), nil
	}
	if ms := parseTimestampUnixMilli(s); ms > 0 {
		return ms, nil
	}
	return 0, fmt.Errorf("invalid since value %q (use e.g. 15m, 1h, 2d, or RFC3339 timestamp)", raw)
}

func tokenizeQuery(raw string) []string {
	var tokens []string
	var cur strings.Builder
	inQuote := byte(0)
	escaped := false
	flush := func() {
		if cur.Len() > 0 {
			tokens = append(tokens, cur.String())
			cur.Reset()
		}
	}
	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		if escaped {
			cur.WriteByte(ch)
			escaped = false
			continue
		}
		if ch == '\\' && inQuote != 0 {
			escaped = true
			continue
		}
		if inQuote != 0 {
			if ch == inQuote {
				inQuote = 0
			} else {
				cur.WriteByte(ch)
			}
			continue
		}
		if ch == '"' || ch == '\'' {
			inQuote = ch
			continue
		}
		if ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' {
			flush()
			continue
		}
		cur.WriteByte(ch)
	}
	flush()
	return tokens
}

func parseLevelPredicate(val string) (levelPredicate, error) {
	v := strings.TrimSpace(val)
	op := "="
	for _, prefix := range []string{">=", "<=", "!=", ">", "<", "="} {
		if strings.HasPrefix(v, prefix) {
			op = prefix
			v = strings.TrimSpace(strings.TrimPrefix(v, prefix))
			break
		}
	}
	if v == "" {
		return levelPredicate{}, fmt.Errorf("invalid level predicate %q", val)
	}
	low := strings.ToLower(v)
	switch low {
	case "debug", "trace", "info", "ok", "success", "warn", "warning", "notice", "err", "error", "crit", "critical", "alert", "emerg", "fatal":
		return levelPredicate{op: op, rank: levelRank(low)}, nil
	default:
		return levelPredicate{}, fmt.Errorf("unknown log level %q", v)
	}
}

func matchLevelPredicate(p levelPredicate, entryLevel string) bool {
	r := levelRank(entryLevel)
	switch p.op {
	case "=":
		return r == p.rank
	case "!=":
		return r != p.rank
	case ">=":
		return r >= p.rank
	case ">":
		return r > p.rank
	case "<=":
		return r <= p.rank
	case "<":
		return r < p.rank
	default:
		return true
	}
}

// ParseQueryPredicates compiles a structured QueryLogsV2 string (e.g. `since:15m level:>=warn source:nginx status:500`).
func ParseQueryPredicates(raw string, now time.Time) (ParsedQuery, error) {
	var pq ParsedQuery
	for _, tok := range tokenizeQuery(raw) {
		if tok == "" {
			continue
		}
		negate := false
		if strings.HasPrefix(tok, "-") && len(tok) > 1 {
			negate = true
			tok = tok[1:]
		}
		if strings.HasPrefix(tok, "/") && strings.HasSuffix(tok, "/") && len(tok) > 2 {
			pat := tok[1 : len(tok)-1]
			if len(pat) > maxSearchRegexBytes {
				return ParsedQuery{}, fmt.Errorf("search regex exceeds %d byte limit", maxSearchRegexBytes)
			}
			re, err := regexp.Compile("(?i)" + pat)
			if err != nil {
				return ParsedQuery{}, fmt.Errorf("invalid search regex: %w", err)
			}
			if negate {
				pq.NegateRegexes = append(pq.NegateRegexes, re)
			} else {
				pq.Regexes = append(pq.Regexes, re)
			}
			continue
		}
		if colon := strings.IndexByte(tok, ':'); colon > 0 && colon < len(tok)-1 {
			key := strings.ToLower(strings.TrimSpace(tok[:colon]))
			val := strings.TrimSpace(tok[colon+1:])
			switch key {
			case "since":
				if negate {
					return ParsedQuery{}, fmt.Errorf("since: predicate cannot be negated")
				}
				ms, err := ParseDurationOrTime(val, now)
				if err != nil {
					return ParsedQuery{}, err
				}
				if ms > pq.SinceUnixMilli {
					pq.SinceUnixMilli = ms
				}
				continue
			case "source", "src":
				for _, part := range strings.Split(val, ",") {
					p := strings.TrimSpace(part)
					if p == "" || strings.EqualFold(p, "all") {
						continue
					}
					if negate {
						pq.ExcludeSources = append(pq.ExcludeSources, strings.ToLower(p))
					} else {
						pq.Sources = append(pq.Sources, strings.ToLower(p))
					}
				}
				continue
			case "level", "lvl", "severity":
				lp, err := parseLevelPredicate(val)
				if err != nil {
					return ParsedQuery{}, err
				}
				if negate {
					switch lp.op {
					case "=":
						lp.op = "!="
					case "!=":
						lp.op = "="
					case ">=":
						lp.op = "<"
					case ">":
						lp.op = "<="
					case "<=":
						lp.op = ">"
					case "<":
						lp.op = ">="
					}
				}
				pq.Levels = append(pq.Levels, lp)
				continue
			default:
				if isFieldKey(key) {
					pq.Fields = append(pq.Fields, fieldPredicate{key: key, val: strings.ToLower(val), negate: negate})
					continue
				}
			}
		}
		if negate {
			pq.NegateTerms = append(pq.NegateTerms, strings.ToLower(tok))
		} else {
			pq.Terms = append(pq.Terms, strings.ToLower(tok))
		}
	}
	return pq, nil
}

func isFieldKey(k string) bool {
	if k == "" || len(k) > 64 {
		return false
	}
	for i := 0; i < len(k); i++ {
		c := k[i]
		ok := (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '-' || c == '.'
		if !ok {
			return false
		}
	}
	return true
}

func (pq ParsedQuery) Matches(e Entry) bool {
	if pq.SinceUnixMilli > 0 {
		ts := entryTimestampMilli(e)
		if ts <= 0 || ts < pq.SinceUnixMilli {
			return false
		}
	}
	if len(pq.Sources) > 0 {
		src := strings.ToLower(strings.TrimSpace(e.Source))
		matched := false
		for _, want := range pq.Sources {
			if src == want || strings.HasPrefix(src, want+":") {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	if len(pq.ExcludeSources) > 0 {
		src := strings.ToLower(strings.TrimSpace(e.Source))
		for _, ex := range pq.ExcludeSources {
			if src == ex || strings.HasPrefix(src, ex+":") {
				return false
			}
		}
	}
	for _, lp := range pq.Levels {
		if !matchLevelPredicate(lp, e.Level) {
			return false
		}
	}
	for _, fp := range pq.Fields {
		hit := matchFieldPredicate(e, fp.key, fp.val)
		if fp.negate && hit {
			return false
		}
		if !fp.negate && !hit {
			return false
		}
	}
	if len(pq.Terms) > 0 || len(pq.NegateTerms) > 0 {
		lowRaw := strings.ToLower(e.Raw)
		lowMsg := strings.ToLower(e.Message)
		lowDet := strings.ToLower(e.Details)
		for _, term := range pq.Terms {
			if !strings.Contains(lowRaw, term) && !strings.Contains(lowMsg, term) && !strings.Contains(lowDet, term) && !fieldsContain(e.Fields, term) {
				return false
			}
		}
		for _, neg := range pq.NegateTerms {
			if strings.Contains(lowRaw, neg) || strings.Contains(lowMsg, neg) || strings.Contains(lowDet, neg) || fieldsContain(e.Fields, neg) {
				return false
			}
		}
	}
	for _, re := range pq.Regexes {
		if !re.MatchString(e.Raw) && !re.MatchString(e.Message) && (e.Details == "" || !re.MatchString(e.Details)) {
			return false
		}
	}
	for _, re := range pq.NegateRegexes {
		if re.MatchString(e.Raw) || re.MatchString(e.Message) || (e.Details != "" && re.MatchString(e.Details)) {
			return false
		}
	}
	return true
}

func matchFieldPredicate(e Entry, key, wantVal string) bool {
	for k, v := range e.Fields {
		if strings.EqualFold(k, key) && strings.ToLower(strings.TrimSpace(v)) == wantVal {
			return true
		}
	}
	lowRaw := strings.ToLower(e.Raw)
	if strings.Contains(lowRaw, key+"="+wantVal) || strings.Contains(lowRaw, `"`+key+`":"`+wantVal+`"`) || strings.Contains(lowRaw, `"`+key+`":`+wantVal) {
		return true
	}
	if e.Details != "" {
		lowDet := strings.ToLower(e.Details)
		if strings.Contains(lowDet, `"`+key+`": "`+wantVal+`"`) || strings.Contains(lowDet, `"`+key+`": `+wantVal) {
			return true
		}
	}
	return false
}

func fieldsContain(fields map[string]string, term string) bool {
	for k, v := range fields {
		if strings.Contains(strings.ToLower(k), term) || strings.Contains(strings.ToLower(v), term) {
			return true
		}
	}
	return false
}

type indexedRecord struct {
	entry Entry
	bytes int64
}

func estimateEntryBytes(e Entry) int64 {
	n := int64(128 + len(e.TS) + len(e.Source) + len(e.Level) + len(e.Message) + len(e.Raw) + len(e.Details) + len(e.Fingerprint))
	for k, v := range e.Fields {
		n += int64(len(k) + len(v) + 16)
	}
	return n
}

// SessionIndex is a bounded, rotating in-memory session log store capped by total byte size (default 25 MiB)
// and maximum entry count, supporting QueryLogsV2 time-range and structured predicate queries.
type SessionIndex struct {
	mu         sync.RWMutex
	maxBytes   int64
	maxEntries int
	totalBytes int64
	records    []indexedRecord
	nowFn      func() time.Time
}

// NewSessionIndex constructs a rotating session log index with the given byte cap (defaults to 25 MiB).
func NewSessionIndex(maxBytes int64) *SessionIndex {
	if maxBytes <= 0 {
		maxBytes = DefaultSessionIndexMaxBytes
	}
	return &SessionIndex{
		maxBytes:   maxBytes,
		maxEntries: DefaultSessionIndexMaxEntries,
		nowFn:      time.Now,
	}
}

// Add appends a structured log Entry into the rotating index, evicting oldest entries to stay within cap.
func (s *SessionIndex) Add(e Entry) {
	if s == nil {
		return
	}
	rec := indexedRecord{entry: e, bytes: estimateEntryBytes(e)}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.records = append(s.records, rec)
	s.totalBytes += rec.bytes
	drop := 0
	for drop < len(s.records)-1 && (s.totalBytes > s.maxBytes || len(s.records)-drop > s.maxEntries) {
		s.totalBytes -= s.records[drop].bytes
		drop++
	}
	if drop > 0 {
		remaining := len(s.records) - drop
		copy(s.records, s.records[drop:])
		clear(s.records[remaining:])
		s.records = s.records[:remaining]
	}
}

// Clear removes all indexed entries and frees backing memory.
func (s *SessionIndex) Clear() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.records = nil
	s.totalBytes = 0
	s.mu.Unlock()
}

// Stats returns the current entry count and estimated memory footprint in bytes.
func (s *SessionIndex) Stats() (count int, bytes int64) {
	if s == nil {
		return 0, 0
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.records), s.totalBytes
}

// QueryV2 evaluates structured predicate queries (`since:15m level:>=warn source:nginx status:500`)
// combined with optional explicit source, level, minLevel, since, and limit options.
func (s *SessionIndex) QueryV2(opts QueryV2Options) ([]Entry, error) {
	if s == nil {
		return []Entry{}, nil
	}
	now := time.Now()
	s.mu.RLock()
	if s.nowFn != nil {
		now = s.nowFn()
	}
	s.mu.RUnlock()

	pq, err := ParseQueryPredicates(opts.Query, now)
	if err != nil {
		return nil, err
	}
	if src := strings.TrimSpace(opts.Source); src != "" && !strings.EqualFold(src, "all") {
		pq.Sources = append(pq.Sources, strings.ToLower(src))
	}
	if lvl := strings.TrimSpace(opts.Level); lvl != "" && !strings.EqualFold(lvl, "all") {
		lp, lerr := parseLevelPredicate(lvl)
		if lerr != nil {
			return nil, lerr
		}
		pq.Levels = append(pq.Levels, lp)
	}
	if minLvl := strings.TrimSpace(opts.MinLevel); minLvl != "" && !strings.EqualFold(minLvl, "all") {
		lp, lerr := parseLevelPredicate(">=" + minLvl)
		if lerr != nil {
			return nil, lerr
		}
		pq.Levels = append(pq.Levels, lp)
	}
	if since := strings.TrimSpace(opts.Since); since != "" {
		ms, serr := ParseDurationOrTime(since, now)
		if serr != nil {
			return nil, serr
		}
		if ms > pq.SinceUnixMilli {
			pq.SinceUnixMilli = ms
		}
	}
	limit := opts.Limit
	if limit <= 0 {
		limit = 200
	}
	if limit > maxQueryV2Limit {
		limit = maxQueryV2Limit
	}

	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Entry, 0, min(limit, len(s.records)))
	for i := len(s.records) - 1; i >= 0 && len(out) < limit; i-- {
		e := s.records[i].entry
		if pq.Matches(e) {
			out = append(out, e)
		}
	}
	return out, nil
}
