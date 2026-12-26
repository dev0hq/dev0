package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/httpclient"
	"github.com/dev0hq/dev0/internal/proxy"
	"github.com/dev0hq/dev0/internal/store"
)

var trafficProxies sync.Map

func (m *HTTPModule) trafficProxy() *httpclient.TrafficProxy {
	if v, ok := trafficProxies.Load(m); ok {
		return v.(*httpclient.TrafficProxy)
	}
	tp := httpclient.NewTrafficProxy(store.Redact)
	tp.SetOnRecord(func(ex httpclient.CapturedExchange) {
		m.recordTraceForExchange(ex)
		m.mu.RLock()
		deps := m.deps
		m.mu.RUnlock()
		Publish(deps.Bus, "http:traffic-captured", ex)
		if deps.EventsEmit != nil {
			deps.EventsEmit("http:traffic-captured", ex)
		}
	})
	actual, _ := trafficProxies.LoadOrStore(m, tp)
	return actual.(*httpclient.TrafficProxy)
}

func stopTrafficProxyForModule(m *HTTPModule) {
	if v, ok := trafficProxies.LoadAndDelete(m); ok {
		_ = v.(*httpclient.TrafficProxy).Stop()
	}
}

func flattenHTTPHeaders(h http.Header) map[string]string {
	if len(h) == 0 {
		return nil
	}
	out := make(map[string]string, len(h))
	for k, vals := range h {
		out[k] = strings.Join(vals, ", ")
	}
	return out
}

// RecordCapturedExchange records a captured HTTP exchange into the TrafficProxy ring buffer
// (redacting sensitive headers/bodies) and emits http:traffic-captured via EventBus/Wails.
func (m *HTTPModule) RecordCapturedExchange(ex httpclient.CapturedExchange) {
	if m == nil {
		return
	}
	if _, _, err := m.server(); err != nil {
		return
	}
	m.trafficProxy().Record(ex)
}

// RecordProxyTap converts a native proxy TapEvent into a redacted CapturedExchange,
// stores it in TrafficProxy, and emits http:traffic-captured via EventBus/Wails.
// Its signature matches proxy.TapFunc directly: proxySrv.SetTap(httpMod.RecordProxyTap).
func (m *HTTPModule) RecordProxyTap(ev proxy.TapEvent) {
	if m == nil {
		return
	}
	if _, _, err := m.server(); err != nil {
		return
	}
	host := strings.TrimSpace(ev.Host)
	if host == "" {
		host = strings.TrimSpace(ev.RouteDomain)
	}
	displayURL := ev.URL
	if host != "" && !strings.HasPrefix(strings.ToLower(displayURL), "http://") && !strings.HasPrefix(strings.ToLower(displayURL), "https://") {
		scheme := "http"
		if ev.ReqHeaders != nil && strings.EqualFold(ev.ReqHeaders.Get("X-Forwarded-Proto"), "https") {
			scheme = "https"
		}
		if displayURL == "" || displayURL[0] != '/' {
			displayURL = "/" + displayURL
		}
		displayURL = scheme + "://" + host + displayURL
	}
	capturedAt := ""
	if !ev.CapturedAt.IsZero() {
		capturedAt = ev.CapturedAt.UTC().Format(time.RFC3339Nano)
	}
	m.trafficProxy().Record(httpclient.CapturedExchange{
		Method:      ev.Method,
		URL:         displayURL,
		Host:        host,
		StatusCode:  ev.StatusCode,
		DurationMs:  ev.DurationMs,
		ReqHeaders:  flattenHTTPHeaders(ev.ReqHeaders),
		ReqBody:     string(ev.ReqBody),
		RespHeaders: flattenHTTPHeaders(ev.RespHeaders),
		RespBody:    string(ev.RespBody),
		CapturedAt:  capturedAt,
		Truncated:   ev.Truncated,
	})
}

// ConsumeDaemonProxyTap ingests a daemon.ProxyTapEvent received over dev0d IPC v6
// (`proxy:tap`) into TrafficProxy so HttpCapturePane and RequestTraceDrawer observe
// daemon-owned proxy traffic using the exact same redaction and EventBus pipeline.
func (m *HTTPModule) ConsumeDaemonProxyTap(ev daemon.ProxyTapEvent) {
	if m == nil {
		return
	}
	if _, _, err := m.server(); err != nil {
		return
	}
	host := strings.TrimSpace(ev.Host)
	if host == "" {
		host = strings.TrimSpace(ev.RouteDomain)
	}
	displayURL := ev.URL
	if host != "" && !strings.HasPrefix(strings.ToLower(displayURL), "http://") && !strings.HasPrefix(strings.ToLower(displayURL), "https://") {
		scheme := "http"
		for k, v := range ev.ReqHeaders {
			if strings.EqualFold(k, "X-Forwarded-Proto") && strings.EqualFold(v, "https") {
				scheme = "https"
				break
			}
		}
		if displayURL == "" || displayURL[0] != '/' {
			displayURL = "/" + displayURL
		}
		displayURL = scheme + "://" + host + displayURL
	}
	m.trafficProxy().Record(httpclient.CapturedExchange{
		Method:      ev.Method,
		URL:         displayURL,
		Host:        host,
		StatusCode:  ev.StatusCode,
		DurationMs:  ev.DurationMs,
		ReqHeaders:  ev.ReqHeaders,
		ReqBody:     ev.ReqBody,
		RespHeaders: ev.RespHeaders,
		RespBody:    ev.RespBody,
		CapturedAt:  ev.CapturedAt,
		Truncated:   ev.Truncated,
	})
}

// ConsumeDaemonProxyTapFrame decodes a raw IPC proxy:tap event payload and records it.
func (m *HTTPModule) ConsumeDaemonProxyTapFrame(raw json.RawMessage) error {
	if len(raw) == 0 {
		return fmt.Errorf("empty proxy tap payload")
	}
	var ev daemon.ProxyTapEvent
	if err := json.Unmarshal(raw, &ev); err != nil {
		return fmt.Errorf("decode proxy tap event: %w", err)
	}
	m.ConsumeDaemonProxyTap(ev)
	return nil
}

// StartTrafficProxy starts the opt-in loopback HTTP traffic inspector targeting targetURL.
func (api *HTTPAPI) StartTrafficProxy(targetURL string) (httpclient.TrafficProxyStatus, error) {
	_, deps, err := api.m.server()
	if err != nil {
		return httpclient.TrafficProxyStatus{}, err
	}
	tp := api.m.trafficProxy()
	if err := tp.Start("127.0.0.1:0", targetURL); err != nil {
		return httpclient.TrafficProxyStatus{}, err
	}
	st := tp.Status()
	if deps.Log != nil {
		deps.Log("traffic", "ok", fmt.Sprintf("listening on http://%s -> %s", st.ListenAddr, st.TargetURL))
	}
	return st, nil
}

// StopTrafficProxy stops the loopback HTTP traffic inspector if it is running.
func (api *HTTPAPI) StopTrafficProxy() error {
	_, deps, err := api.m.server()
	if err != nil {
		return err
	}
	if err := api.m.trafficProxy().Stop(); err != nil {
		return err
	}
	if deps.Log != nil {
		deps.Log("traffic", "info", "stopped traffic proxy")
	}
	return nil
}

// TrafficProxyStatus returns the live status of the loopback HTTP traffic inspector.
func (api *HTTPAPI) TrafficProxyStatus() httpclient.TrafficProxyStatus {
	if _, _, err := api.m.server(); err != nil {
		return httpclient.TrafficProxyStatus{}
	}
	return api.m.trafficProxy().Status()
}

// ListCapturedTraffic returns up to limit captured exchanges (newest first).
func (api *HTTPAPI) ListCapturedTraffic(limit int) []httpclient.CapturedExchange {
	if _, _, err := api.m.server(); err != nil {
		return []httpclient.CapturedExchange{}
	}
	return api.m.trafficProxy().List(limit)
}

// ClearCapturedTraffic clears all captured exchanges from the in-memory ring buffer.
func (api *HTTPAPI) ClearCapturedTraffic() {
	if _, _, err := api.m.server(); err != nil {
		return
	}
	api.m.trafficProxy().Clear()
}
