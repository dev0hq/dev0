package httpclient

import (
	"sort"
	"strings"
)

const (
	maxLCSLines  = 400
	maxDiffHunks = 500
)

// ResponseSnapshot captures the comparable fields of an executed HTTP response.
type ResponseSnapshot struct {
	Status     int               `json:"status"`
	StatusText string            `json:"statusText,omitempty"`
	DurationMs int64             `json:"durationMs"`
	Headers    map[string]string `json:"headers"`
	Body       string            `json:"body"`
}

// HeaderDiff describes one header added, removed, or modified between two snapshots.
type HeaderDiff struct {
	Name   string `json:"name"`
	Left   string `json:"left"`
	Right  string `json:"right"`
	Change string `json:"change"` // "added" | "removed" | "modified"
}

// BodyDiffHunk represents one line in a unified-style body diff.
type BodyDiffHunk struct {
	Op      string `json:"op"` // "equal" | "add" | "remove"
	LeftNo  int    `json:"leftNo,omitempty"`
	RightNo int    `json:"rightNo,omitempty"`
	Text    string `json:"text"`
}

// ResponseDiffResult summarizes status, header, and line-level body differences.
type ResponseDiffResult struct {
	LeftStatus      int            `json:"leftStatus"`
	RightStatus     int            `json:"rightStatus"`
	StatusChanged   bool           `json:"statusChanged"`
	DurationDeltaMs int64          `json:"durationDeltaMs"`
	HeaderDiffs     []HeaderDiff   `json:"headerDiffs"`
	BodyHunks       []BodyDiffHunk `json:"bodyHunks"`
	BodyChanged     bool           `json:"bodyChanged"`
	Truncated       bool           `json:"truncated,omitempty"`
}

func normalizeHeadersCI(hdrs map[string]string) map[string]string {
	out := make(map[string]string, len(hdrs))
	for k, v := range hdrs {
		lk := strings.ToLower(strings.TrimSpace(k))
		if lk != "" {
			out[lk] = v
		}
	}
	return out
}

func splitLinesNormalized(s string) []string {
	if s == "" {
		return nil
	}
	normalized := strings.ReplaceAll(s, "\r\n", "\n")
	return strings.Split(normalized, "\n")
}

func diffLinesLCS(left, right []string) ([]BodyDiffHunk, bool) {
	n, m := len(left), len(right)
	dp := make([][]int, n+1)
	for i := range dp {
		dp[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if left[i] == right[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else if dp[i+1][j] >= dp[i][j+1] {
				dp[i][j] = dp[i+1][j]
			} else {
				dp[i][j] = dp[i][j+1]
			}
		}
	}

	var hunks []BodyDiffHunk
	i, j := 0, 0
	truncated := false
	for i < n || j < m {
		if len(hunks) >= maxDiffHunks {
			truncated = true
			break
		}
		if i < n && j < m && left[i] == right[j] {
			hunks = append(hunks, BodyDiffHunk{Op: "equal", LeftNo: i + 1, RightNo: j + 1, Text: left[i]})
			i++
			j++
		} else if i < n && (j == m || dp[i+1][j] >= dp[i][j+1]) {
			hunks = append(hunks, BodyDiffHunk{Op: "remove", LeftNo: i + 1, Text: left[i]})
			i++
		} else {
			hunks = append(hunks, BodyDiffHunk{Op: "add", RightNo: j + 1, Text: right[j]})
			j++
		}
	}
	return hunks, truncated
}

func diffLinesLinear(left, right []string) ([]BodyDiffHunk, bool) {
	maxLen := max(len(left), len(right))
	var hunks []BodyDiffHunk
	truncated := false
	for i := 0; i < maxLen; i++ {
		if len(hunks) >= maxDiffHunks {
			truncated = true
			break
		}
		hasL := i < len(left)
		hasR := i < len(right)
		switch {
		case hasL && hasR && left[i] == right[i]:
			hunks = append(hunks, BodyDiffHunk{Op: "equal", LeftNo: i + 1, RightNo: i + 1, Text: left[i]})
		default:
			if hasL {
				hunks = append(hunks, BodyDiffHunk{Op: "remove", LeftNo: i + 1, Text: left[i]})
			}
			if hasR && len(hunks) < maxDiffHunks {
				hunks = append(hunks, BodyDiffHunk{Op: "add", RightNo: i + 1, Text: right[i]})
			}
		}
	}
	return hunks, truncated
}

// DiffResponses computes status delta, case-insensitive header diffs, and bounded
// line-level body diff hunks between left and right HTTP response snapshots.
func DiffResponses(left, right ResponseSnapshot) ResponseDiffResult {
	res := ResponseDiffResult{
		LeftStatus:      left.Status,
		RightStatus:     right.Status,
		StatusChanged:   left.Status != right.Status,
		DurationDeltaMs: right.DurationMs - left.DurationMs,
		HeaderDiffs:     []HeaderDiff{},
		BodyHunks:       []BodyDiffHunk{},
	}

	lh := normalizeHeadersCI(left.Headers)
	rh := normalizeHeadersCI(right.Headers)
	seen := make(map[string]struct{}, len(lh)+len(rh))
	var keys []string
	for k := range lh {
		seen[k] = struct{}{}
		keys = append(keys, k)
	}
	for k := range rh {
		if _, ok := seen[k]; !ok {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		lv, hasL := lh[k]
		rv, hasR := rh[k]
		switch {
		case !hasL && hasR:
			res.HeaderDiffs = append(res.HeaderDiffs, HeaderDiff{Name: k, Right: rv, Change: "added"})
		case hasL && !hasR:
			res.HeaderDiffs = append(res.HeaderDiffs, HeaderDiff{Name: k, Left: lv, Change: "removed"})
		case lv != rv:
			res.HeaderDiffs = append(res.HeaderDiffs, HeaderDiff{Name: k, Left: lv, Right: rv, Change: "modified"})
		}
	}

	leftLines := splitLinesNormalized(left.Body)
	rightLines := splitLinesNormalized(right.Body)
	res.BodyChanged = strings.ReplaceAll(left.Body, "\r\n", "\n") != strings.ReplaceAll(right.Body, "\r\n", "\n")
	if len(leftLines) == 0 && len(rightLines) == 0 {
		return res
	}
	if len(leftLines) <= maxLCSLines && len(rightLines) <= maxLCSLines {
		res.BodyHunks, res.Truncated = diffLinesLCS(leftLines, rightLines)
	} else {
		res.BodyHunks, res.Truncated = diffLinesLinear(leftLines, rightLines)
	}
	return res
}
