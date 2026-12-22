package httpclient

import (
	"context"
	"crypto/tls"
	"net/http/httptrace"
	"sync"
	"time"
)

// TimingBreakdown reports per-phase request timing in milliseconds.
type TimingBreakdown struct {
	DNSMs      int64 `json:"dnsMs"`
	TCPMs      int64 `json:"tcpMs"`
	TLSMs      int64 `json:"tlsMs"`
	TTFBMs     int64 `json:"ttfbMs"`
	TransferMs int64 `json:"transferMs"`
	Reused     bool  `json:"reused,omitempty"`
}

type traceRecorder struct {
	mu           sync.Mutex
	dnsStart     time.Time
	dnsDur       time.Duration
	connStart    time.Time
	connDur      time.Duration
	tlsStart     time.Time
	tlsDur       time.Duration
	gotConn      time.Time
	wroteReq     time.Time
	firstByte    time.Time
	reused       bool
	requestStart time.Time
}

func newTraceRecorder(start time.Time) *traceRecorder {
	return &traceRecorder{requestStart: start}
}

func (tr *traceRecorder) withContext(ctx context.Context) context.Context {
	ct := &httptrace.ClientTrace{
		DNSStart: func(_ httptrace.DNSStartInfo) {
			tr.mu.Lock()
			if tr.dnsStart.IsZero() {
				tr.dnsStart = time.Now()
			}
			tr.mu.Unlock()
		},
		DNSDone: func(_ httptrace.DNSDoneInfo) {
			tr.mu.Lock()
			if !tr.dnsStart.IsZero() {
				tr.dnsDur += time.Since(tr.dnsStart)
				tr.dnsStart = time.Time{}
			}
			tr.mu.Unlock()
		},
		ConnectStart: func(_, _ string) {
			tr.mu.Lock()
			if tr.connStart.IsZero() {
				tr.connStart = time.Now()
			}
			tr.mu.Unlock()
		},
		ConnectDone: func(_, _ string, _ error) {
			tr.mu.Lock()
			if !tr.connStart.IsZero() {
				tr.connDur += time.Since(tr.connStart)
				tr.connStart = time.Time{}
			}
			tr.mu.Unlock()
		},
		TLSHandshakeStart: func() {
			tr.mu.Lock()
			if tr.tlsStart.IsZero() {
				tr.tlsStart = time.Now()
			}
			tr.mu.Unlock()
		},
		TLSHandshakeDone: func(_ tls.ConnectionState, _ error) {
			tr.mu.Lock()
			if !tr.tlsStart.IsZero() {
				tr.tlsDur += time.Since(tr.tlsStart)
				tr.tlsStart = time.Time{}
			}
			tr.mu.Unlock()
		},
		GotConn: func(info httptrace.GotConnInfo) {
			tr.mu.Lock()
			tr.gotConn = time.Now()
			tr.reused = info.Reused
			tr.mu.Unlock()
		},
		WroteRequest: func(_ httptrace.WroteRequestInfo) {
			tr.mu.Lock()
			tr.wroteReq = time.Now()
			tr.mu.Unlock()
		},
		GotFirstResponseByte: func() {
			tr.mu.Lock()
			if tr.firstByte.IsZero() {
				tr.firstByte = time.Now()
			}
			tr.mu.Unlock()
		},
	}
	return httptrace.WithClientTrace(ctx, ct)
}

func (tr *traceRecorder) finalize(bodyDone time.Time) *TimingBreakdown {
	tr.mu.Lock()
	defer tr.mu.Unlock()

	var ttfb time.Duration
	if !tr.firstByte.IsZero() {
		anchor := tr.wroteReq
		if anchor.IsZero() {
			anchor = tr.gotConn
		}
		if anchor.IsZero() {
			anchor = tr.requestStart
		}
		if tr.firstByte.After(anchor) {
			ttfb = tr.firstByte.Sub(anchor)
		}
	}

	var transfer time.Duration
	if !tr.firstByte.IsZero() && bodyDone.After(tr.firstByte) {
		transfer = bodyDone.Sub(tr.firstByte)
	}

	return &TimingBreakdown{
		DNSMs:      max(0, tr.dnsDur.Milliseconds()),
		TCPMs:      max(0, tr.connDur.Milliseconds()),
		TLSMs:      max(0, tr.tlsDur.Milliseconds()),
		TTFBMs:     max(0, ttfb.Milliseconds()),
		TransferMs: max(0, transfer.Milliseconds()),
		Reused:     tr.reused,
	}
}
