package daemon

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"testing"
)

func FuzzDaemonIPCv7(f *testing.F) {
	seeds := [][]byte{
		[]byte(`{"v":7,"type":"request","id":"1","method":"mcp.status"}`),
		[]byte(`{"v":7,"type":"request","id":"2","method":"mcp.approver.register","params":{"windowId":"win-1"}}`),
		[]byte(`{"v":7,"type":"request","id":"3","method":"mcp.approver.unregister","params":{"windowId":"win-1"}}`),
		[]byte(`{"v":7,"type":"request","id":"4","method":"mcp.notify","params":{"method":"notifications/tools/list_changed","params":{}}}`),
		[]byte(`{"v":7,"type":"request","id":"5","method":"mcp.approval.pending"}`),
		[]byte(`{"v":7,"type":"request","id":"6","method":"mcp.approval.resolve","params":{"id":"apr-1","approve":true}}`),
		[]byte(`{"v":6,"type":"request","id":"7","method":"window.list"}`),
		[]byte(`{"v":5,"type":"request","id":"8","method":"ping"}`),
		[]byte(`{"v":8,"type":"request","id":"9","method":"ping"}`),
		[]byte(`not-json`),
		[]byte(``),
	}
	for _, s := range seeds {
		var buf bytes.Buffer
		var hdr [4]byte
		binary.BigEndian.PutUint32(hdr[:], uint32(len(s)))
		buf.Write(hdr[:])
		buf.Write(s)
		f.Add(buf.Bytes())
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		fr, err := DecodeFrame(bytes.NewReader(data))
		if err != nil {
			return
		}
		if !ValidateIPCv7Version(fr.Version) {
			t.Fatalf("DecodeFrame accepted unsupported IPC v7 version %d", fr.Version)
		}
		if err := fr.Validate(); err != nil {
			t.Fatalf("DecodeFrame returned invalid frame: %v", err)
		}
		var out bytes.Buffer
		if err := EncodeFrame(&out, fr); err != nil {
			t.Fatalf("EncodeFrame failed on valid frame: %v", err)
		}
		if len(fr.Params) > 0 {
			switch fr.Method {
			case "mcp.approver.register", "mcp.approver.unregister":
				var req struct {
					WindowID string `json:"windowId"`
				}
				_ = json.Unmarshal(fr.Params, &req)
			case "mcp.notify":
				var req struct {
					Method string          `json:"method"`
					Params json.RawMessage `json:"params,omitempty"`
				}
				_ = json.Unmarshal(fr.Params, &req)
			case "mcp.approval.resolve":
				var req struct {
					ID      string `json:"id"`
					Approve bool   `json:"approve"`
				}
				_ = json.Unmarshal(fr.Params, &req)
			}
		}
	})
}
