package redisx

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/dev0hq/dev0/internal/store"
)

func TestComputePrefixMemEstimate(t *testing.T) {
	// Full scan -> exact
	est, avg, exact, note := computePrefixMemEstimate("*", 10, 1000, 10, false)
	if est != 1000 || avg != 100 || !exact || note != "" {
		t.Fatalf("unexpected exact estimate: est=%d avg=%d exact=%v note=%q", est, avg, exact, note)
	}
	// Truncated "*" -> extrapolated from DBSIZE
	est, avg, exact, note = computePrefixMemEstimate("*", 100, 10000, 1000, true)
	if est != 100000 || avg != 100 || exact || note == "" {
		t.Fatalf("unexpected extrapolated estimate: est=%d avg=%d exact=%v note=%q", est, avg, exact, note)
	}
	// Truncated filtered pattern -> honest sampled subset
	est, avg, exact, note = computePrefixMemEstimate("session:*", 100, 5000, 1000, true)
	if est != 5000 || avg != 50 || exact || !strings.Contains(note, "subset") {
		t.Fatalf("unexpected filtered estimate: est=%d avg=%d exact=%v note=%q", est, avg, exact, note)
	}
}

func TestAnalyzePrefixMemoryFiltered(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var (
		wg          sync.WaitGroup
		mu          sync.Mutex
		lastPattern string
	)
	writeBulk := func(w *bufio.Writer, s string) {
		_, _ = fmt.Fprintf(w, "$%d\r\n%s\r\n", len(s), s)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			nc, aerr := ln.Accept()
			if aerr != nil {
				return
			}
			wg.Add(1)
			go func(c net.Conn) {
				defer wg.Done()
				defer func() { _ = c.Close() }()
				r := bufio.NewReader(c)
				w := bufio.NewWriter(c)
				for {
					args, rerr := readRESPCommand(r)
					if rerr != nil || len(args) == 0 {
						return
					}
					switch strings.ToUpper(args[0]) {
					case "HELLO":
						_, _ = fmt.Fprint(w, "-ERR unknown command 'HELLO'\r\n")
					case "CLIENT", "PING":
						_, _ = fmt.Fprint(w, "+OK\r\n")
					case "DBSIZE":
						_, _ = fmt.Fprint(w, ":500\r\n")
					case "SCAN":
						for i := 1; i+1 < len(args); i++ {
							if strings.EqualFold(args[i], "MATCH") {
								mu.Lock()
								lastPattern = args[i+1]
								mu.Unlock()
							}
						}
						_, _ = fmt.Fprint(w, "*2\r\n")
						writeBulk(w, "0")
						_, _ = fmt.Fprint(w, "*2\r\n")
						writeBulk(w, "sess:user:1")
						writeBulk(w, "sess:user:2")
					case "MEMORY":
						_, _ = fmt.Fprint(w, ":256\r\n")
					default:
						_, _ = fmt.Fprint(w, "+OK\r\n")
					}
					if err := w.Flush(); err != nil {
						return
					}
				}
			}(nc)
		}
	}()
	defer func() {
		_ = ln.Close()
		wg.Wait()
	}()

	_, portStr, _ := net.SplitHostPort(ln.Addr().String())
	port, _ := strconv.Atoi(portStr)
	conn := store.DBConnection{ID: "pm-1", Label: "local", Engine: "redis", Host: "127.0.0.1", Port: port, Env: "local"}

	c := NewClient(nil)
	defer c.ClosePools()

	report, err := c.AnalyzePrefixMemoryFiltered(context.Background(), conn, "", ":", "sess:*", 9999)
	if err != nil {
		t.Fatalf("AnalyzePrefixMemoryFiltered: %v", err)
	}
	mu.Lock()
	gotPat := lastPattern
	mu.Unlock()
	if gotPat != "sess:*" {
		t.Fatalf("expected MATCH sess:*, got %q", gotPat)
	}
	if report.SampledKeys != 2 || report.SampledBytes != 512 || report.TotalDBKeys != 500 || report.EstimatedTotalBytes != 512 || !report.EstimatedExact {
		t.Fatalf("unexpected report: %+v", report)
	}
	if report.ScanIterations != 1 || len(report.Nodes) != 1 || report.Nodes[0].Prefix != "sess" {
		t.Fatalf("unexpected tree/iters: %+v", report)
	}
}
