package daemon

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestIPCv11ConstantsAndNegotiation(t *testing.T) {
	if ProtocolVersion != 11 || MinProtocolVersion != 10 {
		t.Fatalf("unexpected IPC v11 constants: ProtocolVersion=%d MinProtocolVersion=%d", ProtocolVersion, MinProtocolVersion)
	}
	if got, err := NegotiateProtocolVersion(0); err != nil || got != 11 {
		t.Fatalf("NegotiateProtocolVersion(0) = (%d, %v), want (11, nil)", got, err)
	}
	for _, okVer := range []int{10, 11} {
		got, err := NegotiateProtocolVersion(okVer)
		if err != nil || got != okVer {
			t.Fatalf("NegotiateProtocolVersion(%d) = (%d, %v), want (%d, nil)", okVer, got, err, okVer)
		}
		if !ValidateIPCv11Version(okVer) {
			t.Fatalf("ValidateIPCv11Version(%d) = false, want true", okVer)
		}
	}
	for _, old := range []int{-1, 1, 5, 7, 8, 9} {
		_, err := NegotiateProtocolVersion(old)
		if err == nil || !strings.Contains(strings.ToLower(err.Error()), "upgrade via dev0 v11.x") {
			t.Fatalf("expected upgrade-via-v11.x error for v%d, got %v", old, err)
		}
		if ValidateIPCv11Version(old) {
			t.Fatalf("ValidateIPCv11Version(%d) = true, want false", old)
		}
	}
	if _, err := NegotiateProtocolVersion(12); err == nil {
		t.Fatal("expected error for future IPC version 12")
	}
}

func TestRegisterIPCv11Handlers(t *testing.T) {
	ep := testEndpoint(t, "v11status")
	ln, err := Listen(ep)
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	srv := NewServer(ServerConfig{Version: "12.0.0-test", Endpoint: ep})
	if err := RegisterIPCv10Handlers(srv, IPCv10Deps{}); err != nil {
		t.Fatalf("RegisterIPCv10Handlers: %v", err)
	}
	if err := RegisterIPCv11Handlers(srv, IPCv11Deps{}); err != nil {
		t.Fatalf("RegisterIPCv11Handlers: %v", err)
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
	var st IPCv11Status
	if err := client.Call(ctx, "ipc.v11.status", nil, &st); err != nil {
		t.Fatalf("ipc.v11.status: %v", err)
	}
	if st.ProtocolVersion != 11 || st.MinProtocolVersion != 10 || !st.LegacyIPCv9Retired || !st.MandatoryStreamCredits {
		t.Fatalf("unexpected ipc.v11.status: %+v", st)
	}
	if st.PluginProtocolMin != 8 || st.PluginProtocolCurrent != 10 || st.SchemaVersion != 11 || st.CLIVersion != 6 {
		t.Fatalf("unexpected ipc.v11.status floors: %+v", st)
	}

	var caps struct {
		ProtocolVersion    int      `json:"protocolVersion"`
		MinProtocolVersion int      `json:"minProtocolVersion"`
		Capabilities       []string `json:"capabilities"`
	}
	if err := client.Call(ctx, "ipc.v11.capabilities", nil, &caps); err != nil {
		t.Fatalf("ipc.v11.capabilities: %v", err)
	}
	if caps.ProtocolVersion != 11 || caps.MinProtocolVersion != 10 || len(caps.Capabilities) < 5 {
		t.Fatalf("unexpected ipc.v11.capabilities: %+v", caps)
	}

	hasV10, hasV11 := false, false
	for _, c := range srv.Capabilities() {
		if c == "ipc.v8" || c == "ipc.v9" {
			t.Fatalf("retired capability %q must not be advertised", c)
		}
		if c == "ipc.v10" {
			hasV10 = true
		}
		if c == "ipc.v11" {
			hasV11 = true
		}
	}
	if !hasV10 || !hasV11 {
		t.Fatalf("expected ipc.v10 and ipc.v11 in server capabilities, got %v", srv.Capabilities())
	}
}
