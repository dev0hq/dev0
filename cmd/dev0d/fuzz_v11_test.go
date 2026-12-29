package main

import (
	"bufio"
	"bytes"
	"strings"
	"testing"
)

func FuzzRESP2Parser(f *testing.F) {
	f.Add([]byte("+OK\r\n"), "GET user:1")
	f.Add([]byte("-ERR unknown command\r\n"), "FLUSHALL")
	f.Add([]byte(":42\r\n"), "AUTH secretpass")
	f.Add([]byte("$5\r\nhello\r\n"), `[0 127.0.0.1:6379] "SET" "api_key" "supersecret"`)
	f.Add([]byte("$-1\r\n"), `HELLO 3 AUTH user pass`)
	f.Add([]byte("*2\r\n$3\r\nfoo\r\n$3\r\nbar\r\n"), `ACL SETUSER alice on >s3cr3t +get`)
	f.Add([]byte("*-1\r\n"), `CONFIG SET requirepass mysecret`)
	f.Add([]byte("$999999999\r\nx"), `SLOWLOG GET 5`)
	f.Add([]byte("*1\r\n*1\r\n*1\r\n*1\r\n*1\r\n*1\r\n*1\r\n*1\r\n*1\r\n+deep\r\n"), `MEMORY USAGE k`)
	f.Add([]byte{}, `"unterminated`)

	f.Fuzz(func(t *testing.T, wire []byte, cmdLine string) {
		if len(wire) > 16384 || len(cmdLine) > 4096 {
			return
		}
		_, _ = readRESPValue(bufio.NewReader(bytes.NewReader(wire)), 0)

		if args, err := tokenizeRESPCommand(cmdLine); err == nil {
			_ = validateRedisCmd(args, true, true)
			_ = validateRedisCmd(args, true, false)
			_ = validateRedisCmd(args, false, true)
			if len(args) > 0 && len(args) <= 16 {
				var buf bytes.Buffer
				if wErr := writeRESPCommand(&buf, args); wErr == nil {
					if !strings.HasPrefix(buf.String(), "*") {
						t.Fatalf("writeRESPCommand produced non-array prefix: %q", buf.String())
					}
				}
			}
		}

		sanitized := sanitizeDPMonitorLine(cmdLine)
		const maxSanitized = 2048 + len(" ...[truncated]")
		if len(sanitized) > maxSanitized {
			t.Fatalf("sanitizeDPMonitorLine exceeded cap: %d > %d", len(sanitized), maxSanitized)
		}
	})
}
