package app

import (
	"fmt"
	"sync"

	"github.com/dev0hq/dev0/internal/httpclient"
	"github.com/dev0hq/dev0/internal/store"
)

var trafficProxies sync.Map

func (m *HTTPModule) trafficProxy() *httpclient.TrafficProxy {
	if v, ok := trafficProxies.Load(m); ok {
		return v.(*httpclient.TrafficProxy)
	}
	tp := httpclient.NewTrafficProxy(store.Redact)
	tp.SetOnRecord(func(ex httpclient.CapturedExchange) {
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
