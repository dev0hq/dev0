package config

import "testing"

func FuzzServiceManifestValidate(f *testing.F) {
	f.Add("nginx", "nginx.exe", 80)
	f.Add("../evil", "cmd.exe", -1)
	f.Add("custom-1", "mybin.exe", 8080)
	f.Fuzz(func(_ *testing.T, id, bin string, port int) {
		m := ServiceManifest{
			ID:           id,
			Name:         id,
			BinaryNames:  []string{bin},
			DefaultPorts: []int{port},
		}
		_ = m.Validate()
	})
}
