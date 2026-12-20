package logs

import "testing"

func FuzzLogParsers(f *testing.F) {
	f.Add(`{"level":"error","msg":"boom","token":"secret"}`)
	f.Add(`[2026-12-20 10:00:01] local.ERROR: Undefined variable $x`)
	f.Add(`2026/12/20 10:00:01 [error] 123#0: *1 connect() failed`)
	f.Add(`plain line with 550e8400-e29b-41d4-a716-446655440000`)
	f.Fuzz(func(_ *testing.T, line string) {
		e := parseAuto("fuzz", line)
		_ = ComputeFingerprint(e.Source, e.Level, e.Message, e.Details)
	})
}
