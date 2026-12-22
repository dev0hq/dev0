package daemon

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func FuzzDaemonIPCFrame(f *testing.F) {
	seeds := [][]byte{
		[]byte(`{"v":4,"type":"request","id":"1","method":"ping"}`),
		[]byte(`{"v":4,"type":"request","id":"abc","method":"subscribe","params":{"topics":["service.*"]}}`),
		[]byte(`{"v":4,"type":"response","id":"1","result":{"pong":true}}`),
		[]byte(`{"v":4,"type":"response","id":"1","error":{"code":"INTERNAL_ERROR","message":"boom"}}`),
		[]byte(`{"v":4,"type":"event","event":"service.started","seq":42,"params":{"id":"nginx"}}`),
		[]byte(`{"v":4,"type":"stream","streamId":"st-1","seq":1,"params":{"chunk":"hi"},"eof":false}`),
		[]byte(`{"v":4,"type":"stream","streamId":"st-1","seq":2,"eof":true}`),
		[]byte(`{"v":3,"type":"request","id":"1","method":"ping"}`),
		[]byte(`{}`),
		[]byte(`not-json`),
		[]byte(""),
	}
	for _, s := range seeds {
		var frame bytes.Buffer
		var hdr [4]byte
		binary.BigEndian.PutUint32(hdr[:], uint32(len(s)))
		frame.Write(hdr[:])
		frame.Write(s)
		f.Add(frame.Bytes())
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		fr, err := DecodeFrame(bytes.NewReader(data))
		if err != nil {
			return
		}
		if err := fr.Validate(); err != nil {
			t.Fatalf("DecodeFrame returned invalid frame: %v (%+v)", err, fr)
		}
		var out bytes.Buffer
		if err := EncodeFrame(&out, fr); err != nil {
			t.Fatalf("EncodeFrame failed on decoded valid frame: %v", err)
		}
		if _, err := DecodeFrame(&out); err != nil {
			t.Fatalf("re-DecodeFrame failed: %v", err)
		}
	})
}
