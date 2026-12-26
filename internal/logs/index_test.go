package logs

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestSessionIndexRotationRespectsByteCap(t *testing.T) {
	idx := NewSessionIndex(2048) // 2 KiB cap for deterministic rotation test
	for i := 0; i < 40; i++ {
		idx.Add(Entry{
			ID:          int64(i + 1),
			TS:          "12:00:00",
			TSUnixMilli: time.Now().UnixMilli(),
			Source:      "nginx",
			Level:       "info",
			Message:     fmt.Sprintf("msg-%02d-%s", i, strings.Repeat("x", 120)),
			Raw:         fmt.Sprintf("msg-%02d-%s", i, strings.Repeat("x", 120)),
		})
	}
	count, bytes := idx.Stats()
	if count == 0 || count >= 40 {
		t.Fatalf("expected oldest entries rotated out, got count=%d", count)
	}
	if bytes > 2048 {
		t.Fatalf("expected totalBytes <= 2048, got %d", bytes)
	}
	got, err := idx.QueryV2(QueryV2Options{Limit: 100})
	if err != nil {
		t.Fatalf("QueryV2: %v", err)
	}
	if len(got) != count || !strings.HasPrefix(got[0].Message, "msg-39-") {
		t.Fatalf("expected newest entry msg-39 first, got len=%d first=%q", len(got), got[0].Message)
	}
}

func TestQueryV2StructuredPredicatesAndSince(t *testing.T) {
	fixedNow := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	idx := NewSessionIndex(DefaultSessionIndexMaxBytes)
	idx.nowFn = func() time.Time { return fixedNow }

	idx.Add(Entry{
		ID:          1,
		TS:          fixedNow.Add(-45 * time.Minute).Format(time.RFC3339),
		TSUnixMilli: fixedNow.Add(-45 * time.Minute).UnixMilli(),
		Source:      "nginx",
		Level:       "err",
		Message:     "old timeout",
		Raw:         "old timeout status=500",
		Fields:      map[string]string{"status": "500"},
	})
	idx.Add(Entry{
		ID:          2,
		TS:          fixedNow.Add(-10 * time.Minute).Format(time.RFC3339),
		TSUnixMilli: fixedNow.Add(-10 * time.Minute).UnixMilli(),
		Source:      "nginx",
		Level:       "info",
		Message:     "health ok",
		Raw:         "health ok status=200",
		Fields:      map[string]string{"status": "200"},
	})
	idx.Add(Entry{
		ID:          3,
		TS:          fixedNow.Add(-5 * time.Minute).Format(time.RFC3339),
		TSUnixMilli: fixedNow.Add(-5 * time.Minute).UnixMilli(),
		Source:      "nginx",
		Level:       "warn",
		Message:     "upstream slow",
		Raw:         "upstream slow status=502",
		Fields:      map[string]string{"status": "502"},
	})
	idx.Add(Entry{
		ID:          4,
		TS:          fixedNow.Add(-2 * time.Minute).Format(time.RFC3339),
		TSUnixMilli: fixedNow.Add(-2 * time.Minute).UnixMilli(),
		Source:      "nginx",
		Level:       "err",
		Message:     "upstream fatal timeout",
		Raw:         "upstream fatal timeout status=500",
		Fields:      map[string]string{"status": "500"},
	})
	idx.Add(Entry{
		ID:          5,
		TS:          fixedNow.Add(-1 * time.Minute).Format(time.RFC3339),
		TSUnixMilli: fixedNow.Add(-1 * time.Minute).UnixMilli(),
		Source:      "php",
		Level:       "err",
		Message:     "fatal php exception",
		Raw:         "fatal php exception status=500",
		Fields:      map[string]string{"status": "500"},
	})

	// since:15m level:>=warn source:nginx -> matches entries 4 and 3 (newest first)
	res, err := idx.QueryV2(QueryV2Options{Query: "since:15m level:>=warn source:nginx"})
	if err != nil {
		t.Fatalf("QueryV2: %v", err)
	}
	if len(res) != 2 || res[0].ID != 4 || res[1].ID != 3 {
		t.Fatalf("expected IDs [4, 3], got %+v", res)
	}

	// Add status:500 predicate -> only ID 4
	res, err = idx.QueryV2(QueryV2Options{Query: "since:15m level:>=warn source:nginx status:500"})
	if err != nil {
		t.Fatalf("QueryV2 status:500: %v", err)
	}
	if len(res) != 1 || res[0].ID != 4 {
		t.Fatalf("expected only ID 4, got %+v", res)
	}

	// Regex + negation
	res, err = idx.QueryV2(QueryV2Options{Query: "/fatal/ -source:php"})
	if err != nil {
		t.Fatalf("QueryV2 regex: %v", err)
	}
	if len(res) != 1 || res[0].ID != 4 {
		t.Fatalf("expected only ID 4 for /fatal/ -source:php, got %+v", res)
	}

	// Invalid predicates return errors cleanly.
	if _, err := idx.QueryV2(QueryV2Options{Query: "since:notaduration"}); err == nil {
		t.Fatal("expected error for invalid since predicate")
	}
	if _, err := idx.QueryV2(QueryV2Options{Query: "level:>=bogus"}); err == nil {
		t.Fatal("expected error for invalid level predicate")
	}
	// Negated level comparison (-level:>=warn should exclude warn/err)
	resNegLvl, err := idx.QueryV2(QueryV2Options{Query: "-level:>=warn", Limit: 10})
	if err != nil {
		t.Fatalf("negated level query: %v", err)
	}
	for _, e := range resNegLvl {
		if e.Level == "warn" || e.Level == "err" {
			t.Fatalf("expected -level:>=warn to exclude warn/err, got %+v", e)
		}
	}
	// Negated regex (-/fatal|timeout/)
	resNegRe, err := idx.QueryV2(QueryV2Options{Query: "-/fatal|timeout/", Limit: 10})
	if err != nil {
		t.Fatalf("negated regex query: %v", err)
	}
	for _, e := range resNegRe {
		if strings.Contains(strings.ToLower(e.Raw), "timeout") || strings.Contains(strings.ToLower(e.Raw), "fatal") {
			t.Fatalf("expected negated regex to exclude entry, got %+v", e)
		}
	}
	// Negated since must return an error
	if _, err := idx.QueryV2(QueryV2Options{Query: "-since:15m", Limit: 10}); err == nil {
		t.Fatal("expected -since:15m to return error")
	}
}
