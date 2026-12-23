package httpclient

import (
	"fmt"
	"strings"
	"testing"
)

func TestDiffResponses(t *testing.T) {
	left := ResponseSnapshot{
		Status:     200,
		DurationMs: 42,
		Headers: map[string]string{
			"Content-Type": "application/json",
			"X-Removed":    "old",
			"X-Shared":     "same",
		},
		Body: "line1\nline2\nline3",
	}
	right := ResponseSnapshot{
		Status:     201,
		DurationMs: 95,
		Headers: map[string]string{
			"content-type": "text/plain",
			"X-Added":      "new",
			"x-shared":     "same",
		},
		Body: "line1\nline2-mod\nline3\nline4",
	}

	diff := DiffResponses(left, right)
	if !diff.StatusChanged || diff.LeftStatus != 200 || diff.RightStatus != 201 || diff.DurationDeltaMs != 53 {
		t.Fatalf("unexpected status/duration diff: %+v", diff)
	}
	if len(diff.HeaderDiffs) != 3 {
		t.Fatalf("expected 3 header diffs (added/modified/removed), got %+v", diff.HeaderDiffs)
	}
	if diff.HeaderDiffs[0].Name != "content-type" || diff.HeaderDiffs[0].Change != "modified" {
		t.Fatalf("unexpected first header diff: %+v", diff.HeaderDiffs[0])
	}
	if diff.HeaderDiffs[1].Name != "x-added" || diff.HeaderDiffs[1].Change != "added" {
		t.Fatalf("unexpected second header diff: %+v", diff.HeaderDiffs[1])
	}
	if diff.HeaderDiffs[2].Name != "x-removed" || diff.HeaderDiffs[2].Change != "removed" {
		t.Fatalf("unexpected third header diff: %+v", diff.HeaderDiffs[2])
	}
	if !diff.BodyChanged || len(diff.BodyHunks) == 0 {
		t.Fatalf("expected body diff hunks, got %+v", diff)
	}

	// Large bodies fall back to bounded linear diff and set Truncated.
	var lb, rb strings.Builder
	for i := 0; i < 600; i++ {
		fmt.Fprintf(&lb, "left-%d\n", i)
		fmt.Fprintf(&rb, "right-%d\n", i)
	}
	bigDiff := DiffResponses(ResponseSnapshot{Body: lb.String()}, ResponseSnapshot{Body: rb.String()})
	if !bigDiff.Truncated || len(bigDiff.BodyHunks) > maxDiffHunks {
		t.Fatalf("expected truncated diff <= %d hunks, got truncated=%v len=%d", maxDiffHunks, bigDiff.Truncated, len(bigDiff.BodyHunks))
	}
}
