package daemon

import (
	"bytes"
	"encoding/json"
	"testing"
)

func FuzzPTYMuxFrame(f *testing.F) {
	seeds := [][]byte{
		[]byte(`{"v":6,"type":"request","id":"1","method":"pty.create","params":{"id":"pty-1","shell":"pwsh","cols":120,"rows":32}}`),
		[]byte(`{"v":6,"type":"request","id":"2","method":"pty.attach","params":{"id":"pty-1","clientId":"c1","cols":80,"rows":24}}`),
		[]byte(`{"v":6,"type":"request","id":"3","method":"pty.write","params":{"id":"pty-1","data":"ls\n"}}`),
		[]byte(`{"v":6,"type":"request","id":"4","method":"pty.write","params":{"id":"pty-1","dataBase64":"bHMK"}}`),
		[]byte(`{"v":6,"type":"request","id":"5","method":"pty.resize","params":{"id":"pty-1","cols":100,"rows":40}}`),
		[]byte(`{"v":6,"type":"event","event":"pty:data","seq":1,"result":{"id":"pty-1","dataBase64":"aGVsbG8="}}`),
		[]byte(`{"v":6,"type":"event","event":"pty:exit","seq":2,"result":{"id":"pty-1","exitCode":0}}`),
		[]byte(`{`),
		[]byte(``),
	}
	for _, s := range seeds {
		f.Add(s, 64)
	}

	f.Fuzz(func(t *testing.T, payload []byte, ringCap int) {
		if len(payload) > 64<<10 {
			return
		}
		if ringCap < 1 || ringCap > 4096 {
			ringCap = 64
		}
		ring := newScrollbackRing(ringCap)
		ring.Write(payload)
		snap := ring.Snapshot()
		if len(snap) != ring.Len() || ring.Len() > ringCap {
			t.Fatalf("scrollbackRing invariant violated: snap=%d len=%d cap=%d", len(snap), ring.Len(), ringCap)
		}

		fr, err := DecodeFramePayload(payload)
		if err != nil {
			return
		}
		switch fr.Method {
		case "pty.create":
			var p PTYCreateParams
			_ = json.Unmarshal(fr.Params, &p)
		case "pty.attach", "pty.detach":
			var p PTYAttachParams
			_ = json.Unmarshal(fr.Params, &p)
		case "pty.write":
			var p PTYWriteParams
			_ = json.Unmarshal(fr.Params, &p)
		case "pty.resize":
			var p PTYResizeParams
			_ = json.Unmarshal(fr.Params, &p)
		}
		if fr.Event == EventPTYData {
			var ev PTYDataEvent
			_ = json.Unmarshal(fr.Result, &ev)
		} else if fr.Event == EventPTYExit {
			var ev PTYExitEvent
			_ = json.Unmarshal(fr.Result, &ev)
		}
		var out bytes.Buffer
		_ = EncodeFrame(&out, fr)
	})
}
