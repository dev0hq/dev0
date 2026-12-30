package daemon

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"testing"
)

func FuzzIPCv9CreditFlow(f *testing.F) {
	f.Add(10, 0, 16, 4, []byte(`{"v":10,"type":"request","id":"1","method":"ipc.v10.status"}`))
	f.Add(9, 10, 1, 10000, []byte(`{"v":10,"type":"request","id":"2","method":"stream.credit","params":{"streamId":"s1","credits":32}}`))
	f.Add(8, 9, -5, -1, []byte(`{"v":10,"type":"request","id":"3","method":"mcp.hub.v5.status"}`))
	f.Add(0, 10, 64, 0, []byte(`{"v":8,"type":"request","id":"4","method":"ping"}`))
	f.Add(99, 99, 5000, 10, []byte(`not-json`))

	f.Fuzz(func(t *testing.T, curVer, incVer, initial, grant int, rawJSON []byte) {
		if len(rawJSON) > 8192 {
			return
		}
		gotValid := ValidateIPCv9Version(incVer)
		wantValid := incVer >= MinProtocolVersion && incVer <= ProtocolVersion
		if gotValid != wantValid {
			t.Fatalf("ValidateIPCv9Version(%d) = %v, want %v", incVer, gotValid, wantValid)
		}
		_, _ = NegotiateConnVersion(curVer, incVer)

		fc := NewStreamFlowController(initial)
		if avail := fc.Available(); avail < 1 || avail > maxStreamCredits {
			t.Fatalf("NewStreamFlowController(%d).Available() = %d out of bounds [1..%d]", initial, avail, maxStreamCredits)
		}
		avail, err := fc.Grant(grant)
		if grant <= 0 {
			if err == nil {
				t.Fatalf("Grant(%d) unexpectedly succeeded", grant)
			}
		} else if err != nil {
			t.Fatalf("Grant(%d) failed on open stream: %v", grant, err)
		} else if avail < 0 || avail > maxStreamCredits {
			t.Fatalf("Grant(%d) produced out-of-bounds credits %d", grant, avail)
		}

		ctx, cancel := context.WithCancel(context.Background())
		before := fc.Available()
		if err := fc.Acquire(ctx); err != nil {
			t.Fatalf("Acquire failed with %d available credits: %v", before, err)
		}
		if fc.Available() != before-1 {
			t.Fatalf("Acquire did not decrement credits: before=%d after=%d", before, fc.Available())
		}
		cancel()

		fc.Close()
		if _, err := fc.Grant(1); !errors.Is(err, ErrStreamClosed) {
			t.Fatalf("Grant after Close returned %v, want ErrStreamClosed", err)
		}
		if err := fc.Acquire(context.Background()); !errors.Is(err, ErrStreamClosed) {
			t.Fatalf("Acquire after Close returned %v, want ErrStreamClosed", err)
		}

		var buf bytes.Buffer
		var hdr [4]byte
		binary.BigEndian.PutUint32(hdr[:], uint32(len(rawJSON))) //nolint:gosec // bounded to 8192
		buf.Write(hdr[:])
		buf.Write(rawJSON)
		if fr, dErr := DecodeFrame(&buf); dErr == nil {
			if !ValidateIPCv9Version(fr.Version) {
				t.Fatalf("DecodeFrame accepted unsupported IPC v9 version %d", fr.Version)
			}
			var out bytes.Buffer
			if eErr := EncodeFrame(&out, fr); eErr != nil {
				t.Fatalf("EncodeFrame failed on valid frame: %v", eErr)
			}
		}
	})
}
