//go:build !windows

package ports

import "testing"

func TestParseProcNetTCP(t *testing.T) {
	sample := `  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 0100007F:0050 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 12345 1 0000000000000000 100 0 0 10 0
   1: 0100007F:1F90 0100007F:D430 01 00000000:00000000 00:00000000 00000000   100        0 99999 1 0000000000000000 100 0 0 10 0
   2: 00000000000000000000000000000000:01BB 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 54321 1 0000000000000000 100 0 0 10 0
   3: 00000000:0CEA 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 0 1 0000000000000000 100 0 0 10 0
`
	got := parseProcNetTCP(sample)
	if got["12345"] != 80 {
		t.Fatalf("expected inode 12345 -> port 80, got %d", got["12345"])
	}
	if got["54321"] != 443 {
		t.Fatalf("expected inode 54321 -> port 443, got %d", got["54321"])
	}
	if _, exists := got["99999"]; exists {
		t.Fatal("expected ESTABLISHED socket 99999 to be ignored")
	}
	if _, exists := got["0"]; exists {
		t.Fatal("expected zero inode to be ignored")
	}
}

func TestParseSocketInodeLink(t *testing.T) {
	if inode, ok := parseSocketInodeLink("socket:[67890]"); !ok || inode != "67890" {
		t.Fatalf("unexpected parse: inode=%q ok=%v", inode, ok)
	}
	for _, bad := range []string{"pipe:[123]", "socket:[]", "/dev/null", ""} {
		if _, ok := parseSocketInodeLink(bad); ok {
			t.Fatalf("expected %q to fail", bad)
		}
	}
}

func TestMergePortInodes(t *testing.T) {
	owners := mergePortInodes(
		map[string]int{"100": 80, "200": 443, "300": 3306},
		map[string]int{"100": 1111, "200": 2222},
	)
	if owners[80] != 1111 || owners[443] != 2222 {
		t.Fatalf("unexpected owners: %+v", owners)
	}
	if _, exists := owners[3306]; exists {
		t.Fatal("expected unmatched inode 300 to be omitted")
	}
}

func TestParseLsofOutput(t *testing.T) {
	sample := `p1234
cnginx
f7
TST=LISTEN
n127.0.0.1:80
f8
n[::1]:443
p5678
cmysqld
f10
n*:3306
n*:3306
`
	got := parseLsofOutput(sample)
	if got[80] != 1234 || got[443] != 1234 || got[3306] != 5678 {
		t.Fatalf("unexpected lsof owners: %+v", got)
	}
	if len(got) != 3 {
		t.Fatalf("expected 3 entries, got %d", len(got))
	}
}
