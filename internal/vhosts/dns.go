package vhosts

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/dev0hq/dev0/internal/config"
)

const (
	// DefaultDNSPort is the default non-elevated loopback DNS responder port.
	DefaultDNSPort = 5353

	maxDNSPacketBytes      = 512
	maxDNSCompressionJumps = 16
	dnsHeaderLen           = 12

	dnsTypeA    = 1
	dnsTypeAAAA = 28
	dnsClassIN  = 1

	dnsFlagQR     = 1 << 15
	dnsFlagAA     = 1 << 10
	dnsFlagRD     = 1 << 8
	dnsOpcodeMask = 0x7800

	dnsRcodeNoError     = 0
	dnsRcodeFormatError = 1
	dnsRcodeNameError   = 3 // NXDOMAIN

	dnsResponseTTL = 60
)

var (
	loopbackIPv4 = [4]byte{127, 0, 0, 1}
	loopbackIPv6 = [16]byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1}
)

// DNSStatus reports the current state of the wildcard loopback DNS responder.
type DNSStatus struct {
	Running    bool   `json:"running"`
	ListenAddr string `json:"listenAddr"`
	Port       int    `json:"port"`
	TLD        string `json:"tld"`
	Queries    uint64 `json:"queries"`
}

// ValidateDNSPort ensures the DNS listener port is either 53 (explicit elevated usage)
// or an unprivileged port in 1024-65535 (default 5353).
func ValidateDNSPort(port int) error {
	if port == 53 || (port >= 1024 && port <= 65535) {
		return nil
	}
	return fmt.Errorf("invalid DNS port %d (use 53 or 1024-65535; default is %d)", port, DefaultDNSPort)
}

// DNSServer is a lightweight, non-elevated RFC 1035 UDP DNS responder bound strictly to a loopback IP.
type DNSServer struct {
	mu         sync.RWMutex
	bindAddr   string
	port       int
	tld        string
	domains    map[string]struct{}
	conn       net.PacketConn
	listenAddr string
	running    bool
	cancel     context.CancelFunc
	wg         sync.WaitGroup
	queries    atomic.Uint64
}

// NewDNSServer creates a loopback DNS responder bound to 127.0.0.1 for tld and optional domains/aliases.
func NewDNSServer(port int, tld string, domains []string) (*DNSServer, error) {
	return NewDNSServerWithBind("127.0.0.1", port, tld, domains)
}

// NewDNSServerWithBind creates a loopback DNS responder bound strictly to bindAddr (127.0.0.1 or ::1).
func NewDNSServerWithBind(bindAddr string, port int, tld string, domains []string) (*DNSServer, error) {
	if port == 0 {
		port = DefaultDNSPort
	}
	if err := ValidateDNSPort(port); err != nil {
		return nil, err
	}
	validBind := "127.0.0.1"
	if strings.TrimSpace(bindAddr) != "" {
		vb, err := config.ValidateLoopbackBindAddress(bindAddr)
		if err != nil {
			return nil, fmt.Errorf("invalid DNS bind address: %w", err)
		}
		validBind = vb
	}
	cleanTLD := normalizeTLD(tld)
	s := &DNSServer{
		bindAddr: validBind,
		port:     port,
		tld:      cleanTLD,
		domains:  buildDomainSet(domains),
	}
	return s, nil
}

// SetBindAddress updates the validated loopback bind address used on subsequent Start calls.
func (s *DNSServer) SetBindAddress(bindAddr string) error {
	validBind, err := config.ValidateLoopbackBindAddress(bindAddr)
	if err != nil {
		return fmt.Errorf("invalid DNS bind address: %w", err)
	}
	s.mu.Lock()
	s.bindAddr = validBind
	s.mu.Unlock()
	return nil
}

func normalizeTLD(raw string) string {
	t := strings.TrimSuffix(strings.TrimPrefix(strings.ToLower(strings.TrimSpace(raw)), "."), ".")
	if t == "" {
		return "test"
	}
	return t
}

func buildDomainSet(domains []string) map[string]struct{} {
	set := make(map[string]struct{}, len(domains))
	for _, raw := range domains {
		clean := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(raw)), ".")
		if clean == "" {
			continue
		}
		if ValidateAlias(clean) == nil {
			set[clean] = struct{}{}
		}
	}
	return set
}

// SetDomains updates the registered site/alias domains without restarting the listener.
func (s *DNSServer) SetDomains(domains []string) {
	s.mu.Lock()
	s.domains = buildDomainSet(domains)
	s.mu.Unlock()
}

// SetTLD updates the wildcard local TLD without restarting the listener.
func (s *DNSServer) SetTLD(tld string) {
	s.mu.Lock()
	s.tld = normalizeTLD(tld)
	s.mu.Unlock()
}

// Start binds UDP <bindAddr>:<port> (strictly loopback) and serves DNS queries until ctx is cancelled or Stop is called.
func (s *DNSServer) Start(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return nil
	}
	bindAddr := s.bindAddr
	if bindAddr == "" {
		bindAddr = "127.0.0.1"
	}
	validBind, bErr := config.ValidateLoopbackBindAddress(bindAddr)
	if bErr != nil {
		s.mu.Unlock()
		return fmt.Errorf("invalid DNS bind address: %w", bErr)
	}
	network := "udp4"
	if strings.Contains(validBind, ":") {
		network = "udp6"
	}
	addr := net.JoinHostPort(validBind, strconv.Itoa(s.port))
	var lc net.ListenConfig
	conn, err := lc.ListenPacket(ctx, network, addr)
	if err != nil {
		s.mu.Unlock()
		return fmt.Errorf("listen loopback DNS on %s: %w", addr, err)
	}
	s.startLocked(ctx, conn)
	s.mu.Unlock()
	return nil
}

func (s *DNSServer) startLocked(ctx context.Context, conn net.PacketConn) {
	serveCtx, cancel := context.WithCancel(ctx)
	s.conn = conn
	s.listenAddr = conn.LocalAddr().String()
	s.running = true
	s.cancel = cancel

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		<-serveCtx.Done()
		_ = conn.Close()
	}()

	s.wg.Add(1)
	go s.serve(serveCtx, conn)
}

func (s *DNSServer) serve(ctx context.Context, conn net.PacketConn) {
	defer s.wg.Done()
	defer func() {
		s.mu.Lock()
		if s.conn == conn {
			s.conn = nil
			s.running = false
			s.cancel = nil
		}
		s.mu.Unlock()
		_ = conn.Close()
	}()

	buf := make([]byte, maxDNSPacketBytes+1)
	for {
		n, peer, err := conn.ReadFrom(buf)
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return
			}
			continue
		}
		if n < dnsHeaderLen || n > maxDNSPacketBytes {
			continue
		}
		s.queries.Add(1)
		s.mu.RLock()
		tld := s.tld
		domains := s.domains
		s.mu.RUnlock()

		resp, ok := handleDNSQuery(buf[:n], tld, domains)
		if !ok || len(resp) > maxDNSPacketBytes {
			continue
		}
		_, _ = conn.WriteTo(resp, peer)
	}
}

// Stop shuts down the DNS listener cleanly and waits for goroutines to exit.
func (s *DNSServer) Stop() error {
	s.mu.Lock()
	cancel := s.cancel
	conn := s.conn
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if conn != nil {
		_ = conn.Close()
	}
	s.wg.Wait()
	return nil
}

// Status returns a snapshot of the DNS responder state.
func (s *DNSServer) Status() DNSStatus {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return DNSStatus{
		Running:    s.running,
		ListenAddr: s.listenAddr,
		Port:       s.port,
		TLD:        s.tld,
		Queries:    s.queries.Load(),
	}
}

func matchesLocalDomain(name, tld string, domains map[string]struct{}) bool {
	if name == "" {
		return false
	}
	if tld != "" && (name == tld || strings.HasSuffix(name, "."+tld)) {
		return true
	}
	if _, ok := domains[name]; ok {
		return true
	}
	for d := range domains {
		if strings.HasSuffix(name, "."+d) {
			return true
		}
	}
	return false
}

// parseDNSName decodes an RFC 1035 domain name starting at offset.
// It rejects compression pointer loops, forward jumps, out-of-bounds lengths,
// and names longer than 253 bytes. Returns the lowercased name (without trailing dot)
// and the byte offset immediately after the name in the original wire message.
func parseDNSName(msg []byte, offset int) (string, int, error) {
	if offset < 0 || offset >= len(msg) {
		return "", 0, errors.New("dns name offset out of bounds")
	}
	var b strings.Builder
	cur := offset
	nextOffset := 0
	jumped := false
	jumps := 0
	visited := make(map[int]struct{})

	for {
		if cur >= len(msg) {
			return "", 0, errors.New("truncated dns name")
		}
		length := int(msg[cur])
		if length == 0 {
			if !jumped {
				nextOffset = cur + 1
			}
			break
		}
		switch length & 0xC0 {
		case 0xC0:
			if cur+1 >= len(msg) {
				return "", 0, errors.New("truncated dns compression pointer")
			}
			ptr := int(binary.BigEndian.Uint16(msg[cur:cur+2]) & 0x3FFF)
			if ptr >= len(msg) || ptr >= cur {
				return "", 0, errors.New("invalid dns compression pointer")
			}
			if _, seen := visited[cur]; seen {
				return "", 0, errors.New("dns compression pointer loop")
			}
			visited[cur] = struct{}{}
			jumps++
			if jumps > maxDNSCompressionJumps {
				return "", 0, errors.New("too many dns compression jumps")
			}
			if !jumped {
				nextOffset = cur + 2
				jumped = true
			}
			cur = ptr
			continue
		case 0x00:
			if length > 63 {
				return "", 0, errors.New("dns label too long")
			}
			cur++
			if cur+length > len(msg) {
				return "", 0, errors.New("truncated dns label")
			}
			if b.Len() > 0 {
				b.WriteByte('.')
			}
			if b.Len()+length > 253 {
				return "", 0, errors.New("dns name exceeds 253 bytes")
			}
			for _, c := range msg[cur : cur+length] {
				if c >= 'A' && c <= 'Z' {
					c += 'a' - 'A'
				}
				b.WriteByte(c)
			}
			cur += length
		default:
			return "", 0, errors.New("unsupported dns label type")
		}
	}
	return b.String(), nextOffset, nil
}

func buildHeaderResponse(query []byte, rcode uint16, ancount uint16, questionEnd int) []byte {
	flags := binary.BigEndian.Uint16(query[2:4])
	respFlags := dnsFlagQR | dnsFlagAA | (flags & dnsFlagRD) | (rcode & 0x000F)
	resp := make([]byte, dnsHeaderLen, maxDNSPacketBytes)
	copy(resp[0:2], query[0:2])
	binary.BigEndian.PutUint16(resp[2:4], respFlags)
	if questionEnd > dnsHeaderLen && questionEnd <= len(query) {
		binary.BigEndian.PutUint16(resp[4:6], 1)
		resp = append(resp, query[dnsHeaderLen:questionEnd]...)
	}
	binary.BigEndian.PutUint16(resp[6:8], ancount)
	return resp
}

func handleDNSQuery(query []byte, tld string, domains map[string]struct{}) ([]byte, bool) {
	if len(query) < dnsHeaderLen || len(query) > maxDNSPacketBytes {
		return nil, false
	}
	flags := binary.BigEndian.Uint16(query[2:4])
	if flags&dnsFlagQR != 0 {
		// Ignore response packets.
		return nil, false
	}
	if flags&dnsOpcodeMask != 0 {
		return buildHeaderResponse(query, dnsRcodeFormatError, 0, dnsHeaderLen), true
	}
	qdcount := binary.BigEndian.Uint16(query[4:6])
	if qdcount != 1 {
		return buildHeaderResponse(query, dnsRcodeFormatError, 0, dnsHeaderLen), true
	}
	name, afterName, err := parseDNSName(query, dnsHeaderLen)
	if err != nil || afterName+4 > len(query) {
		return buildHeaderResponse(query, dnsRcodeFormatError, 0, dnsHeaderLen), true
	}
	qtype := binary.BigEndian.Uint16(query[afterName : afterName+2])
	qclass := binary.BigEndian.Uint16(query[afterName+2 : afterName+4])
	questionEnd := afterName + 4

	if !matchesLocalDomain(name, tld, domains) {
		return buildHeaderResponse(query, dnsRcodeNameError, 0, questionEnd), true
	}

	if qclass != dnsClassIN {
		return buildHeaderResponse(query, dnsRcodeNoError, 0, questionEnd), true
	}

	switch qtype {
	case dnsTypeA:
		resp := buildHeaderResponse(query, dnsRcodeNoError, 1, questionEnd)
		resp = append(resp, 0xC0, 0x0C) // pointer to question QNAME at offset 12
		resp = binary.BigEndian.AppendUint16(resp, dnsTypeA)
		resp = binary.BigEndian.AppendUint16(resp, dnsClassIN)
		resp = binary.BigEndian.AppendUint32(resp, dnsResponseTTL)
		resp = binary.BigEndian.AppendUint16(resp, 4)
		resp = append(resp, loopbackIPv4[:]...)
		if len(resp) > maxDNSPacketBytes {
			return nil, false
		}
		return resp, true
	case dnsTypeAAAA:
		resp := buildHeaderResponse(query, dnsRcodeNoError, 1, questionEnd)
		resp = append(resp, 0xC0, 0x0C) // pointer to question QNAME at offset 12
		resp = binary.BigEndian.AppendUint16(resp, dnsTypeAAAA)
		resp = binary.BigEndian.AppendUint16(resp, dnsClassIN)
		resp = binary.BigEndian.AppendUint32(resp, dnsResponseTTL)
		resp = binary.BigEndian.AppendUint16(resp, 16)
		resp = append(resp, loopbackIPv6[:]...)
		if len(resp) > maxDNSPacketBytes {
			return nil, false
		}
		return resp, true
	default:
		// NODATA for non-A/AAAA queries on matching local domains.
		return buildHeaderResponse(query, dnsRcodeNoError, 0, questionEnd), true
	}
}
