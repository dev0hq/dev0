package plugins

import (
	"context"
	"encoding/json"
	"os/exec"
	"strings"
	"sync"
	"testing"
)

func TestSupervisorDoesNotDowngradeV4OrV5OnInboundEvents(t *testing.T) {
	// Verify v6/v7/v8 negotiation and no downgrade.
	for _, proto := range []int{ProtocolVersionV6, ProtocolVersionV7, ProtocolVersionV8} {
		t.Run("proto", func(t *testing.T) {
			var (
				mu    sync.Mutex
				panel PluginPanelSchema
				tab   PluginTabSpec
				logs  []string
			)
			sup := NewSupervisor(SupervisorConfig{
				Redact: func(s string) string { return s },
				OnLog: func(_, _, msg string) {
					mu.Lock()
					logs = append(logs, msg)
					mu.Unlock()
				},
				OnHostQuery: func(_ context.Context, _ string, _ HostQueryRequest) (any, error) {
					return []map[string]string{{"domain": "app.test"}}, nil
				},
				OnPanelUpdate: func(_ string, s PluginPanelSchema) {
					mu.Lock()
					panel = s
					mu.Unlock()
				},
				OnTabUpdate: func(_ string, spec PluginTabSpec) {
					mu.Lock()
					tab = spec
					mu.Unlock()
				},
			})
			mp := &managedPlugin{
				plugin: DiscoveredPlugin{
					Manifest: PluginManifest{
						ID:              "p-ver",
						Name:            "Versioned",
						Version:         "1.0.0",
						ProtocolVersion: proto,
						Capabilities:    []string{CapReadSites, CapUIPanel, CapUITab},
					},
				},
				cmd:             &exec.Cmd{},
				stderr:          newRedactingWriter("p-ver", defaultMaxStderrBytes, func(s string) string { return s }, nil),
				state:           StateRunning,
				protocolVersion: proto,
			}
			sup.plugins[mp.plugin.Manifest.ID] = mp

			// 1. host.query must not downgrade protocolVersion.
			_, rpcErr := sup.handleInboundRequest(context.Background(), mp, RPCRequest{
				ID:     1,
				Method: MethodHostQuery,
				Params: json.RawMessage(`{"scope":"sites"}`),
			})
			if rpcErr != nil {
				t.Fatalf("handleInboundRequest host.query (v%d): %+v", proto, rpcErr)
			}
			if st, _ := sup.Status(mp.plugin.Manifest.ID); st.ProtocolVersion != proto {
				t.Fatalf("host.query downgraded v%d plugin to v%d", proto, st.ProtocolVersion)
			}

			// 2. ui.panel.update must not downgrade protocolVersion.
			sup.handleInboundNotification(mp, MethodUIPanelUpdate, json.RawMessage(`{"title":"Status","cards":[{"id":"c1","label":"Sites","value":"1","tone":"ok"}]}`))
			if st, _ := sup.Status(mp.plugin.Manifest.ID); st.ProtocolVersion != proto {
				t.Fatalf("ui.panel.update downgraded v%d plugin to v%d", proto, st.ProtocolVersion)
			}
			mu.Lock()
			gotPanel := panel
			mu.Unlock()
			if gotPanel.Title != "Status" {
				t.Fatalf("expected panel callback title=Status, got %+v", gotPanel)
			}

			// 3. ui.tab.update must validate, store, notify, and not downgrade v5.
			sup.handleInboundNotification(mp, MethodUITabUpdate, json.RawMessage(`{"id":"overview","title":"Overview","route":"/overview","order":10}`))
			if st, _ := sup.Status(mp.plugin.Manifest.ID); st.ProtocolVersion != proto {
				t.Fatalf("ui.tab.update altered v%d plugin version to v%d", proto, st.ProtocolVersion)
			}
			cachedTab, ok := sup.LatestTabSpec(mp.plugin.Manifest.ID)
			if !ok || cachedTab.ID != "overview" || cachedTab.Route != "/overview" {
				t.Fatalf("unexpected cached tab: ok=%v tab=%+v", ok, cachedTab)
			}
			mu.Lock()
			gotTab := tab
			mu.Unlock()
			if gotTab.ID != "overview" {
				t.Fatalf("expected tab callback id=overview, got %+v", gotTab)
			}
		})
	}
}

func TestSupervisorUITabUpdateValidationAndCapabilityCheck(t *testing.T) {
	var (
		mu       sync.Mutex
		logs     []string
		callback bool
	)
	sup := NewSupervisor(SupervisorConfig{
		OnLog: func(_, _, msg string) {
			mu.Lock()
			logs = append(logs, msg)
			mu.Unlock()
		},
		OnTabUpdate: func(_ string, _ PluginTabSpec) {
			mu.Lock()
			callback = true
			mu.Unlock()
		},
	})

	// Missing ui:tab capability must be rejected.
	mpNoCap := &managedPlugin{
		plugin: DiscoveredPlugin{
			Manifest: PluginManifest{
				ID:              "no-tab-cap",
				ProtocolVersion: ProtocolVersionV4,
				Capabilities:    []string{CapReadSites},
			},
		},
		cmd:             &exec.Cmd{},
		stderr:          newRedactingWriter("no-tab-cap", defaultMaxStderrBytes, func(s string) string { return s }, nil),
		state:           StateRunning,
		protocolVersion: ProtocolVersionV4,
	}
	sup.plugins[mpNoCap.plugin.Manifest.ID] = mpNoCap
	sup.handleInboundNotification(mpNoCap, MethodUITabUpdate, json.RawMessage(`{"id":"t1","title":"Tab"}`))
	if _, ok := sup.LatestTabSpec(mpNoCap.plugin.Manifest.ID); ok {
		t.Fatal("expected ui.tab.update without ui:tab capability to be rejected")
	}

	// Invalid traversal route must be rejected even with ui:tab capability.
	mpBad := &managedPlugin{
		plugin: DiscoveredPlugin{
			Manifest: PluginManifest{
				ID:              "bad-tab",
				ProtocolVersion: ProtocolVersionV3,
				Capabilities:    []string{CapUITab},
			},
		},
		cmd:             &exec.Cmd{},
		stderr:          newRedactingWriter("bad-tab", defaultMaxStderrBytes, func(s string) string { return s }, nil),
		state:           StateRunning,
		protocolVersion: ProtocolVersionV3,
	}
	sup.plugins[mpBad.plugin.Manifest.ID] = mpBad
	sup.handleInboundNotification(mpBad, MethodUITabUpdate, json.RawMessage(`{"id":"t1","title":"Tab","route":"../escape"}`))
	if _, ok := sup.LatestTabSpec(mpBad.plugin.Manifest.ID); ok {
		t.Fatal("expected invalid ui.tab.update route to be rejected")
	}
	sup.handleInboundNotification(mpBad, MethodUITabUpdate, json.RawMessage(`{invalid`))
	if _, ok := sup.LatestTabSpec(mpBad.plugin.Manifest.ID); ok {
		t.Fatal("expected malformed ui.tab.update JSON to be rejected")
	}

	// Valid ui.tab.update on a v3-initial plugin bumps protocolVersion to v6.
	sup.handleInboundNotification(mpBad, MethodUITabUpdate, json.RawMessage(`{"id":"valid-tab","title":"Valid Tab"}`))
	if st, _ := sup.Status(mpBad.plugin.Manifest.ID); st.ProtocolVersion != ProtocolVersionV6 {
		t.Fatalf("expected valid ui.tab.update to bump v3 -> v6, got v%d", st.ProtocolVersion)
	}
	mu.Lock()
	defer mu.Unlock()
	if !callback {
		t.Fatal("expected OnTabUpdate callback for valid tab")
	}
	if len(logs) < 3 {
		t.Fatalf("expected rejection warning logs, got %v", logs)
	}
	joined := strings.Join(logs, "\n")
	if !strings.Contains(joined, "ui:tab capability not granted") {
		t.Fatalf("expected capability warning in logs, got %q", joined)
	}
}
