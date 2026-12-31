package daemon

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestIPCv10NegotiationRetiresV8AndHandlers(t *testing.T) {
	if ProtocolVersion != 11 || MinProtocolVersion != 10 {
		t.Fatalf("unexpected IPC v11 constants: ProtocolVersion=%d MinProtocolVersion=%d", ProtocolVersion, MinProtocolVersion)
	}
	if got, err := NegotiateProtocolVersion(0); err != nil || got != 11 {
		t.Fatalf("expected 0->11, got=%d err=%v", got, err)
	}
	for _, okVer := range []int{10, 11} {
		got, err := NegotiateProtocolVersion(okVer)
		if err != nil || got != okVer {
			t.Fatalf("expected v%d accepted, got=%d err=%v", okVer, got, err)
		}
		if !ValidateIPCv10Version(okVer) {
			t.Fatalf("ValidateIPCv10Version(%d) = false, want true", okVer)
		}
	}
	for _, old := range []int{9, 8, 7, 6, 5, 4} {
		_, err := NegotiateProtocolVersion(old)
		if err == nil || !strings.Contains(strings.ToLower(err.Error()), "upgrade via dev0 v11.x") {
			t.Fatalf("expected upgrade-via-v11.x error for v%d, got %v", old, err)
		}
		if ValidateIPCv10Version(old) {
			t.Fatalf("ValidateIPCv10Version(%d) = true, want false", old)
		}
	}
	if _, err := NegotiateProtocolVersion(12); err == nil {
		t.Fatal("expected future protocol version 12 rejected")
	}

	ep := testEndpoint(t, "v10status")
	ln, err := Listen(ep)
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(ServerConfig{Version: "12.0.0-test", Endpoint: ep})
	if err := RegisterIPCv10Handlers(srv, IPCv10Deps{}); err != nil {
		t.Fatalf("RegisterIPCv10Handlers: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, ln) }()
	defer func() {
		cancel()
		<-done //nolint:errcheck
	}()

	client := NewClient(ep, time.Second)
	var st IPCv10Status
	if err := client.Call(ctx, "ipc.v10.status", nil, &st); err != nil {
		t.Fatalf("ipc.v10.status: %v", err)
	}
	if st.ProtocolVersion != 11 || st.MinProtocolVersion != 10 || !st.LegacyIPCv8Retired || !st.MandatoryStreamCredits {
		t.Fatalf("unexpected ipc.v10.status: %+v", st)
	}
	if st.PluginProtocolCurrent != 9 || st.PluginProtocolMin != 7 || st.SchemaVersion != 10 || st.CLIVersion != 6 {
		t.Fatalf("unexpected v11 floor metadata: %+v", st)
	}

	var caps struct {
		ProtocolVersion    int      `json:"protocolVersion"`
		MinProtocolVersion int      `json:"minProtocolVersion"`
		Capabilities       []string `json:"capabilities"`
	}
	if err := client.Call(ctx, "ipc.v10.capabilities", nil, &caps); err != nil {
		t.Fatalf("ipc.v10.capabilities: %v", err)
	}
	if caps.ProtocolVersion != 11 || caps.MinProtocolVersion != 10 || len(caps.Capabilities) < 5 {
		t.Fatalf("unexpected ipc.v10.capabilities: %+v", caps)
	}
}
