package vhosts

import (
	"context"
	"encoding/binary"
	"net"
	"strings"
	"testing"
	"time"
)

func buildTestDNSQuery(id uint16, name string, qtype, qclass uint16) []byte {
	var pkt []byte
	pkt = binary.BigEndian.AppendUint16(pkt, id)
	pkt = binary.BigEndian.AppendUint16(pkt, 0x0100) // RD=1
	pkt = binary.BigEndian.AppendUint16(pkt, 1)      // QDCOUNT=1
	pkt = binary.BigEndian.AppendUint16(pkt, 0)
	pkt = binary.BigEndian.AppendUint16(pkt, 0)
	pkt = binary.BigEndian.AppendUint16(pkt, 0)
	for _, label := range strings.Split(strings.TrimSuffix(name, "."), ".") {
		pkt = append(pkt, byte(len(label)))
		pkt = append(pkt, label...)
	}
	pkt = append(pkt, 0)
	pkt = binary.BigEndian.AppendUint16(pkt, qtype)
	pkt = binary.BigEndian.AppendUint16(pkt, qclass)
	return pkt
}

func TestDNSServerResolvesWildcardAndAliases(t *testing.T) {
	srv, err := NewDNSServer(DefaultDNSPort, "test", []string{"api.custom.local"})
	if err != nil {
		t.Fatalf("NewDNSServer: %v", err)
	}
	conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("ListenPacket: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	srv.mu.Lock()
	srv.startLocked(ctx, conn)
	srv.mu.Unlock()
	defer func() {
		cancel()
		_ = srv.Stop()
	}()

	st := srv.Status()
	if !st.Running || !strings.HasPrefix(st.ListenAddr, "127.0.0.1:") {
		t.Fatalf("unexpected running status: %+v", st)
	}

	client, err := net.DialTimeout("udp4", st.ListenAddr, 2*time.Second)
	if err != nil {
		t.Fatalf("Dial UDP: %v", err)
	}
	defer func() { _ = client.Close() }()

	roundTrip := func(q []byte) []byte {
		t.Helper()
		_ = client.SetDeadline(time.Now().Add(2 * time.Second))
		if _, err := client.Write(q); err != nil {
			t.Fatalf("write query: %v", err)
		}
		buf := make([]byte, maxDNSPacketBytes)
		n, err := client.Read(buf)
		if err != nil {
			t.Fatalf("read response: %v", err)
		}
		return buf[:n]
	}

	// 1. A record for wildcard subdomain under .test -> 127.0.0.1
	respA := roundTrip(buildTestDNSQuery(0x1111, "sub.shop.test", dnsTypeA, dnsClassIN))
	if rcode := binary.BigEndian.Uint16(respA[2:4]) & 0x000F; rcode != dnsRcodeNoError {
		t.Fatalf("expected NOERROR for sub.shop.test A, got rcode=%d", rcode)
	}
	if an := binary.BigEndian.Uint16(respA[6:8]); an != 1 {
		t.Fatalf("expected 1 answer for A query, got %d", an)
	}
	if !net.IP(respA[len(respA)-4:]).Equal(net.IPv4(127, 0, 0, 1)) {
		t.Fatalf("expected 127.0.0.1 answer, got %v", net.IP(respA[len(respA)-4:]))
	}

	// 2. AAAA record for registered alias -> ::1
	respAAAA := roundTrip(buildTestDNSQuery(0x2222, "api.custom.local", dnsTypeAAAA, dnsClassIN))
	if rcode := binary.BigEndian.Uint16(respAAAA[2:4]) & 0x000F; rcode != dnsRcodeNoError {
		t.Fatalf("expected NOERROR for alias AAAA, got rcode=%d", rcode)
	}
	if an := binary.BigEndian.Uint16(respAAAA[6:8]); an != 1 {
		t.Fatalf("expected 1 answer for AAAA query, got %d", an)
	}
	if !net.IP(respAAAA[len(respAAAA)-16:]).Equal(net.IPv6loopback) {
		t.Fatalf("expected ::1 answer, got %v", net.IP(respAAAA[len(respAAAA)-16:]))
	}

	// 3. Exact TLD match -> 127.0.0.1
	respTLD := roundTrip(buildTestDNSQuery(0x3333, "test", dnsTypeA, dnsClassIN))
	if rcode := binary.BigEndian.Uint16(respTLD[2:4]) & 0x000F; rcode != dnsRcodeNoError || binary.BigEndian.Uint16(respTLD[6:8]) != 1 {
		t.Fatalf("expected NOERROR + 1 answer for exact TLD query")
	}

	// 4. Non-matching domain -> NXDOMAIN
	respNX := roundTrip(buildTestDNSQuery(0x4444, "example.com", dnsTypeA, dnsClassIN))
	if rcode := binary.BigEndian.Uint16(respNX[2:4]) & 0x000F; rcode != dnsRcodeNameError {
		t.Fatalf("expected NXDOMAIN for example.com, got rcode=%d", rcode)
	}

	if gotQueries := srv.Status().Queries; gotQueries < 4 {
		t.Fatalf("expected >= 4 counted queries, got %d", gotQueries)
	}

	// Clean shutdown via Stop()
	if err := srv.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if srv.Status().Running {
		t.Fatal("expected DNS server stopped after Stop()")
	}
}

func TestDNSRejectsMalformedPacketsAndPointerLoops(t *testing.T) {
	domains := map[string]struct{}{"app.test": {}}

	// Too short / oversized
	if _, ok := handleDNSQuery([]byte{1, 2, 3}, "test", domains); ok {
		t.Fatal("expected short packet rejected")
	}
	if _, ok := handleDNSQuery(make([]byte, maxDNSPacketBytes+1), "test", domains); ok {
		t.Fatal("expected oversized packet rejected")
	}

	// Compression pointer self-loop at offset 12 -> 0xC00C
	loopPkt := make([]byte, 0, 20)
	loopPkt = binary.BigEndian.AppendUint16(loopPkt, 0x0001)
	loopPkt = binary.BigEndian.AppendUint16(loopPkt, 0x0100)
	loopPkt = binary.BigEndian.AppendUint16(loopPkt, 1) // QDCOUNT=1
	loopPkt = binary.BigEndian.AppendUint16(loopPkt, 0)
	loopPkt = binary.BigEndian.AppendUint16(loopPkt, 0)
	loopPkt = binary.BigEndian.AppendUint16(loopPkt, 0)
	loopPkt = append(loopPkt, 0xC0, 0x0C, 0x00, 0x01, 0x00, 0x01)
	resp, ok := handleDNSQuery(loopPkt, "test", domains)
	if !ok {
		t.Fatal("expected FORMERR response for pointer loop")
	}
	if rcode := binary.BigEndian.Uint16(resp[2:4]) & 0x000F; rcode != dnsRcodeFormatError {
		t.Fatalf("expected FORMERR (1) for pointer loop, got %d", rcode)
	}

	// Forward pointer jump at offset 12 -> 0xC010
	fwdPkt := append([]byte(nil), loopPkt...)
	fwdPkt[12], fwdPkt[13] = 0xC0, 0x10
	respFwd, ok := handleDNSQuery(fwdPkt, "test", domains)
	if !ok || (binary.BigEndian.Uint16(respFwd[2:4])&0x000F) != dnsRcodeFormatError {
		t.Fatalf("expected FORMERR for forward pointer jump")
	}

	// QDCOUNT > 1
	multiQ := buildTestDNSQuery(0x5555, "app.test", dnsTypeA, dnsClassIN)
	binary.BigEndian.PutUint16(multiQ[4:6], 2)
	respMulti, ok := handleDNSQuery(multiQ, "test", domains)
	if !ok || (binary.BigEndian.Uint16(respMulti[2:4])&0x000F) != dnsRcodeFormatError {
		t.Fatalf("expected FORMERR for QDCOUNT > 1")
	}
}

func TestValidateDNSPort(t *testing.T) {
	for _, okPort := range []int{53, 1024, 5353, 65535} {
		if err := ValidateDNSPort(okPort); err != nil {
			t.Fatalf("expected port %d valid, got %v", okPort, err)
		}
	}
	for _, badPort := range []int{-1, 0, 80, 1023, 65536} {
		if err := ValidateDNSPort(badPort); err == nil {
			t.Fatalf("expected port %d rejected", badPort)
		}
	}
}

func TestNewDNSServerWithBindLoopbackValidation(t *testing.T) {
	if _, err := NewDNSServerWithBind("0.0.0.0", DefaultDNSPort, "test", nil); err == nil {
		t.Fatal("expected non-loopback bind address rejected")
	}
	srv, err := NewDNSServerWithBind("::1", DefaultDNSPort, "test", nil)
	if err != nil {
		t.Fatalf("expected ::1 accepted, got %v", err)
	}
	if err := srv.SetBindAddress("127.0.0.1"); err != nil {
		t.Fatalf("SetBindAddress(127.0.0.1): %v", err)
	}
	if err := srv.SetBindAddress("192.168.1.1"); err == nil {
		t.Fatal("expected private LAN IP rejected")
	}
}
