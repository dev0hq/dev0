package daemon

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"testing"
)

func FuzzDaemonIPCv6(f *testing.F) {
	seeds := [][]byte{
		[]byte(`{"v":6,"type":"request","id":"1","method":"proxy.status"}`),
		[]byte(`{"v":6,"type":"request","id":"2","method":"tunnel.up","params":{"id":"t1","remoteHost":"h","remotePort":3306,"localPort":13306}}`),
		[]byte(`{"v":6,"type":"request","id":"3","method":"jobs.trigger","params":{"jobId":"j1","triggeredBy":"cli"}}`),
		[]byte(`{"v":6,"type":"request","id":"4","method":"window.state.set","params":{"activeModule":"database","activeWorkspace":"D:\\www\\app"}}`),
		[]byte(`{"v":5,"type":"request","id":"5","method":"window.list"}`),
		[]byte(`{"v":4,"type":"request","id":"6","method":"ping"}`),
		[]byte(`{"v":7,"type":"request","id":"7","method":"ping"}`),
		[]byte(`{"v":6,"type":"request","id":"8","method":"tunnel.up","params":"bad"}`),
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
		if !ValidateIPCv6Version(fr.Version) {
			t.Fatalf("DecodeFrame accepted unsupported IPC v6 version %d", fr.Version)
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
			case "tunnel.up":
				var req TunnelUpRequest
				_ = json.Unmarshal(fr.Params, &req)
			case "window.state.set":
				var patch WindowStatePatch
				_ = json.Unmarshal(fr.Params, &patch)
			}
		}
	})
}
