package plugins

import (
	"encoding/json"
	"testing"
)

func FuzzPluginLogParse(f *testing.F) {
	seeds := []struct {
		id      string
		name    string
		pattern string
		payload string
	}{
		{"laravel-log", "Laravel Log", `^\[(?P<ts>[^\]]+)\]\s+(?P<level>\w+):\s+(?P<msg>.*)$`, `{"entries":[{"timestamp":"2026-01-01T00:00:00Z","level":"ERROR","message":"boom","fields":{"k":"v"}}]}`},
		{"bad-regex", "Bad", `[unclosed`, `{"entries":[]}`},
		{"empty", "", "", `{}`},
		{"ctrl-name", "bad\nname", `.*`, `{"entries":"wrong"}`},
		{"oversize", "ok", `(\d+)+`, `{"entries":[{"message":"hello"}]}`},
	}
	for _, s := range seeds {
		f.Add(s.id, s.name, s.pattern, s.payload)
	}

	f.Fuzz(func(t *testing.T, id, name, pattern, payload string) {
		if len(id)+len(name)+len(pattern)+len(payload) > 32<<10 {
			return
		}
		lp := LogParser{
			ID:           id,
			Name:         name,
			Source:       "app.log",
			Pattern:      pattern,
			LevelGroup:   "level",
			MessageGroup: "msg",
		}
		_ = validateLogParser(lp)

		var req LogParseRequest
		_ = json.Unmarshal([]byte(payload), &req)

		var res struct {
			Entries []ParsedLogLine `json:"entries"`
		}
		if err := json.Unmarshal([]byte(payload), &res); err == nil {
			_, _ = json.Marshal(res)
		}
	})
}
