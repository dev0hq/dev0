package httpclient

import "testing"

func FuzzParseInsomniaExport(f *testing.F) {
	f.Add(`{"_type":"export","__export_format":4,"resources":[{"_id":"wrk_1","_type":"workspace","name":"Demo"},{"_id":"fld_1","_type":"request_group","parentId":"wrk_1","name":"Users"},{"_id":"req_1","_type":"request","parentId":"fld_1","name":"List","method":"GET","url":"{{ _.base_url }}/users","headers":[{"name":"Accept","value":"application/json"}]},{"_id":"env_1","_type":"environment","parentId":"wrk_1","name":"Base","data":{"base_url":"http://api.test"}}]}`)
	f.Add(`{"_type":"export","__export_format":4,"resources":[{"_id":"req_1","_type":"request","name":"Cycle","parentId":"fld_1"},{"_id":"fld_1","_type":"request_group","parentId":"fld_2","name":"A"},{"_id":"fld_2","_type":"request_group","parentId":"fld_1","name":"B"}]}`)
	f.Add(`{"_type":"export","__export_format":3,"resources":[]}`)
	f.Add(`{}`)
	f.Add(``)
	f.Add(`{"resources":`)
	f.Add(`[[[[[[[[`)

	f.Fuzz(func(t *testing.T, raw string) {
		col, err := ParseInsomniaExport(raw)
		if err != nil {
			return
		}
		_, _ = ExportInsomniaV4(col)
	})
}
