package httpclient

import (
	"context"
	"crypto/tls"
	"encoding/binary"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/netguard"
)

type grpcTransportKey struct {
	scheme     string
	host       string
	skipVerify bool
}

var (
	grpcTransportMu    sync.Mutex
	grpcTransportPool  = make(map[grpcTransportKey]*http.Transport)
	grpcTransportOrder []grpcTransportKey
)

// RedactGRPCMetadata scrubs secret header/metadata values using sensitive key checks and redact.
func RedactGRPCMetadata(md map[string]string, redact func(string) string) map[string]string {
	out := make(map[string]string, len(md))
	for k, v := range md {
		ck := strings.TrimSpace(k)
		if ck == "" {
			continue
		}
		lk := strings.ToLower(ck)
		if IsSecretVarName(ck) || sensitiveTrafficHeaders[lk] {
			out[ck] = "[REDACTED]"
			continue
		}
		if redact != nil {
			out[ck] = redact(v)
		} else {
			out[ck] = v
		}
	}
	return out
}

// NormalizeGRPCTarget validates and normalizes a gRPC endpoint URL with SSRF-aware loopback detection.
func NormalizeGRPCTarget(raw string, plaintext bool) (*url.URL, bool, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, false, fmt.Errorf("gRPC target is required")
	}
	if strings.ContainsAny(trimmed, "\r\n\x00 \t") {
		return nil, false, fmt.Errorf("gRPC target contains invalid characters")
	}
	if !strings.Contains(trimmed, "://") {
		if plaintext {
			trimmed = "http://" + trimmed
		} else {
			trimmed = "https://" + trimmed
		}
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return nil, false, fmt.Errorf("invalid gRPC target: %w", err)
	}
	switch strings.ToLower(u.Scheme) {
	case "grpcs":
		u.Scheme = "https"
	case "grpc":
		u.Scheme = "http"
	case "https", "http":
	default:
		return nil, false, fmt.Errorf("unsupported gRPC scheme %q (use grpc, grpcs, http, or https)", u.Scheme)
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "" {
		return nil, false, fmt.Errorf("gRPC target host is required")
	}
	if u.User != nil {
		return nil, false, fmt.Errorf("gRPC target must not embed credentials in URL")
	}
	u.Path = ""
	u.RawQuery = ""
	u.Fragment = ""
	local := netguard.IsLoopbackHost(host) || strings.HasSuffix(host, ".test")
	if u.Scheme == "http" && !local {
		return nil, false, fmt.Errorf("plaintext gRPC (h2c) is restricted to loopback and *.test hosts; use grpcs:// for %q", host)
	}
	return u, local, nil
}

func getPooledGRPCTransport(u *url.URL, local, skipVerify bool) (*http.Transport, error) {
	if skipVerify && !local {
		return nil, fmt.Errorf("skipVerify is only allowed for loopback and *.test gRPC targets")
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	key := grpcTransportKey{
		scheme:     strings.ToLower(u.Scheme),
		host:       host,
		skipVerify: skipVerify,
	}
	grpcTransportMu.Lock()
	defer grpcTransportMu.Unlock()
	if tr, ok := grpcTransportPool[key]; ok {
		return tr, nil
	}

	var protos http.Protocols
	if key.scheme == "http" {
		protos.SetUnencryptedHTTP2(true)
	} else {
		protos.SetHTTP2(true)
	}
	tlsCfg := &tls.Config{
		MinVersion: tls.VersionTLS12,
		NextProtos: []string{"h2"},
	}
	if skipVerify {
		tlsCfg.InsecureSkipVerify = true
	}
	tr := &http.Transport{
		DialContext:         newLocalAwareDialContext(host, 10*time.Second, 30*time.Second),
		TLSClientConfig:     tlsCfg,
		Protocols:           &protos,
		MaxIdleConnsPerHost: 4,
		IdleConnTimeout:     60 * time.Second,
	}
	if len(grpcTransportPool) >= maxGRPCTransportPool && len(grpcTransportOrder) > 0 {
		evict := grpcTransportOrder[0]
		grpcTransportOrder = grpcTransportOrder[1:]
		if old := grpcTransportPool[evict]; old != nil {
			old.CloseIdleConnections()
		}
		delete(grpcTransportPool, evict)
	}
	grpcTransportPool[key] = tr
	grpcTransportOrder = append(grpcTransportOrder, key)
	return tr, nil
}

func newGRPCClient(ctx context.Context, u *url.URL, local, skipVerify bool, timeout time.Duration) (*http.Client, error) {
	_ = ctx
	tr, err := getPooledGRPCTransport(u, local, skipVerify)
	if err != nil {
		return nil, err
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: tr,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return fmt.Errorf("gRPC client refuses HTTP redirects")
		},
	}, nil
}

// EncodeGRPCFrame wraps payload in a 5-byte gRPC length-prefixed message frame.
func EncodeGRPCFrame(compressed bool, payload []byte) ([]byte, error) {
	if len(payload) > MaxGRPCMessageBytes {
		return nil, fmt.Errorf("gRPC request payload exceeds %d bytes", MaxGRPCMessageBytes)
	}
	out := make([]byte, 5+len(payload))
	if compressed {
		out[0] = 1
	}
	binary.BigEndian.PutUint32(out[1:5], uint32(len(payload)))
	copy(out[5:], payload)
	return out, nil
}

// DecodeGRPCFrame parses one 5-byte gRPC length-prefixed frame from raw.
func DecodeGRPCFrame(raw []byte) (compressed bool, payload []byte, rest []byte, err error) {
	if len(raw) < 5 {
		return false, nil, nil, fmt.Errorf("incomplete gRPC frame header (%d bytes)", len(raw))
	}
	compressed = raw[0] != 0
	n := binary.BigEndian.Uint32(raw[1:5])
	if int(n) > MaxGRPCMessageBytes {
		return false, nil, nil, fmt.Errorf("gRPC frame length %d exceeds cap %d", n, MaxGRPCMessageBytes)
	}
	if len(raw) < 5+int(n) {
		return false, nil, nil, fmt.Errorf("truncated gRPC frame body (need %d, got %d)", n, len(raw)-5)
	}
	if compressed {
		return true, nil, nil, fmt.Errorf("compressed gRPC frames are not supported in identity mode")
	}
	return false, raw[5 : 5+int(n)], raw[5+int(n):], nil
}

func validateGRPCMetadata(md map[string]string) (http.Header, error) {
	h := make(http.Header, len(md)+3)
	h.Set("Content-Type", "application/grpc")
	h.Set("TE", "trailers")
	h.Set("User-Agent", "dev0-grpc/1.0")
	for k, v := range md {
		ck := strings.TrimSpace(k)
		if ck == "" {
			continue
		}
		lk := strings.ToLower(ck)
		if strings.HasPrefix(lk, ":") || lk == "content-type" || lk == "te" || lk == "host" || lk == "content-length" {
			return nil, fmt.Errorf("reserved gRPC metadata key %q is not allowed", ck)
		}
		if strings.ContainsAny(ck, "\r\n\x00") || strings.ContainsAny(v, "\r\n\x00") {
			return nil, fmt.Errorf("gRPC metadata %q contains invalid control characters", ck)
		}
		h.Set(lk, v)
	}
	return h, nil
}

func grpcTimeoutDuration(sec int) time.Duration {
	if sec <= 0 {
		return defaultGRPCTimeoutSec * time.Second
	}
	if sec > maxGRPCTimeoutSec {
		return maxGRPCTimeoutSec * time.Second
	}
	return time.Duration(sec) * time.Second
}

func grpcStatusName(code int) string {
	names := []string{
		"OK", "CANCELLED", "UNKNOWN", "INVALID_ARGUMENT", "DEADLINE_EXCEEDED",
		"NOT_FOUND", "ALREADY_EXISTS", "PERMISSION_DENIED", "RESOURCE_EXHAUSTED",
		"FAILED_PRECONDITION", "ABORTED", "OUT_OF_RANGE", "UNIMPLEMENTED",
		"INTERNAL", "UNAVAILABLE", "DATA_LOSS", "UNAUTHENTICATED",
	}
	if code >= 0 && code < len(names) {
		return names[code]
	}
	return fmt.Sprintf("CODE_%d", code)
}

func parseGRPCStatus(h http.Header) (int, string) {
	rawCode := strings.TrimSpace(h.Get("Grpc-Status"))
	code := 0
	if rawCode != "" {
		if parsed, err := strconv.Atoi(rawCode); err == nil {
			code = parsed
		}
	}
	msg := h.Get("Grpc-Message")
	if msg != "" {
		if unescaped, err := url.PathUnescape(msg); err == nil {
			msg = unescaped
		}
	}
	return code, msg
}

func headerToMap(h http.Header, redact func(string) string) map[string]string {
	raw := make(map[string]string, len(h))
	for k, vals := range h {
		raw[k] = strings.Join(vals, ", ")
	}
	return RedactGRPCMetadata(raw, redact)
}

func grpcStatusFromResponse(hdrs, trailers http.Header) (int, string) {
	if trailers.Get("Grpc-Status") != "" {
		return parseGRPCStatus(trailers)
	}
	return parseGRPCStatus(hdrs)
}
