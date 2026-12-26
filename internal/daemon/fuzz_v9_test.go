package daemon

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"testing"
)

func FuzzDaemonIPCv8(f *testing.F) {
	seeds := [][]byte{
		[]byte(`{"v":8,"type":"request","id":"1","method":"dataplane.status"}`),
		[]byte(`{"v":8,"type":"request","id":"2","method":"dataplane.pool.attach","params":{"poolId":"p1","consumerId":"win-1"}}`),
		[]byte(`{"v":8,"type":"request","id":"3","method":"dataplane.stream.register","params":{"id":"s1","poolId":"p1","connId":"c1","kind":"monitor","consumerId":"win-1"}}`),
		[]byte(`{"v":8,"type":"request","id":"4","method":"stream.credit","params":{"streamId":"st-1","credits":16}}`),
		[]byte(`{"v":8,"type":"request","id":"5","method":"daemon.config.reload"}`),
		[]byte(`{"v":8,"type":"request","id":"6","method":"mcp.hub.v4.status"}`),
		[]byte(`{"v":8,"type":"request","id":"7","method":"mcp.approval.resolve","params":{"id":"apr-1","approve":true}}`),
		[]byte(`{"v":7,"type":"request","id":"8","method":"window.list"}`),
		[]byte(`{"v":6,"type":"request","id":"9","method":"ping"}`),
		[]byte(`{"v":9,"type":"request","id":"10","method":"ping"}`),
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
		if !ValidateIPCv8Version(fr.Version) {
			t.Fatalf("DecodeFrame accepted unsupported IPC v8 version %d", fr.Version)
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
			case "dataplane.pool.attach", "dataplane.pool.detach":
				var req struct {
					PoolID     string `json:"poolId"`
					ConsumerID string `json:"consumerId"`
				}
				_ = json.Unmarshal(fr.Params, &req)
			case "dataplane.stream.register":
				var req DataPlaneStreamEntry
				_ = json.Unmarshal(fr.Params, &req)
			case "stream.credit":
				var req struct {
					StreamID string `json:"streamId"`
					Credits  int    `json:"credits"`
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
