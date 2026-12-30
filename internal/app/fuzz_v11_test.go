package app

import (
	"encoding/json"
	"testing"
)

func FuzzOTLPTraceExport(f *testing.F) {
	f.Add(`{"summary":{"id":"tr-1","requestId":"req-1","method":"GET","url":"https://app.test/?token=secret","host":"app.test","statusCode":200,"durationMs":45,"startedAtMs":1700000000000},"reqHeaders":{"Authorization":"Bearer tok_123"},"sqlQueries":[{"id":"q1","timestampMs":1700000000010,"query":"SELECT * FROM users","durationMs":12}],"redisCommands":[{"id":"r1","timestampMs":1700000000020,"command":"AUTH mypass","durationMs":2}],"logs":[{"id":1,"tsUnixMilli":1700000000025,"source":"php","level":"error","message":"boom"}],"emails":[{"id":"m1","subject":"Welcome","created":"2023-11-14T22:13:20Z"}]}`, "AUTH secret123", 4096)
	f.Add(`{"summary":{"id":"tr-2","method":"POST","statusCode":500,"durationMs":0,"startedAtMs":0}}`, "CONFIG SET requirepass hunter2", 512)
	f.Add(`{"summary":{"id":"tr-3"},"redisCommands":[{"id":"r1","command":"ACL SETUSER bob on >p@ss +get"}]}`, "ACL SETUSER a >pw", 16384)
	f.Add(`{bad json`, "", 0)

	f.Fuzz(func(t *testing.T, rawDetail, redisCmd string, maxBytes int) {
		if len(rawDetail) > 32768 || len(redisCmd) > 1024 {
			return
		}
		_ = redactTraceRedisCommand(redisCmd)
		_ = hexHashID(redisCmd, 8)

		var detail RequestTraceDetail
		if err := json.Unmarshal([]byte(rawDetail), &detail); err != nil {
			return
		}

		otlpBytes, err := FormatTraceOTLPJSON(detail)
		if err != nil {
			t.Fatalf("FormatTraceOTLPJSON failed: %v", err)
		}
		var otlpObj map[string]any
		if err := json.Unmarshal(otlpBytes, &otlpObj); err != nil {
			t.Fatalf("FormatTraceOTLPJSON emitted invalid JSON: %v", err)
		}
		if _, ok := otlpObj["resourceSpans"]; !ok {
			t.Fatalf("FormatTraceOTLPJSON missing resourceSpans")
		}

		chromeBytes, err := FormatTraceChromeJSON(detail)
		if err != nil {
			t.Fatalf("FormatTraceChromeJSON failed: %v", err)
		}
		var chromeObj map[string]any
		if err := json.Unmarshal(chromeBytes, &chromeObj); err != nil {
			t.Fatalf("FormatTraceChromeJSON emitted invalid JSON: %v", err)
		}
		if _, ok := chromeObj["traceEvents"]; !ok {
			t.Fatalf("FormatTraceChromeJSON missing traceEvents")
		}

		if maxBytes >= 1024 && maxBytes <= maxTraceBundleBytes {
			if capped, cErr := marshalCappedTrace(detail, maxBytes, FormatTraceOTLPJSON); cErr == nil && len(capped) > maxBytes {
				t.Fatalf("marshalCappedTrace exceeded maxBytes: %d > %d", len(capped), maxBytes)
			}
			if capped, cErr := marshalCappedTrace(detail, maxBytes, FormatTraceChromeJSON); cErr == nil && len(capped) > maxBytes {
				t.Fatalf("marshalCappedTrace(chrome) exceeded maxBytes: %d > %d", len(capped), maxBytes)
			}
		}
	})
}
