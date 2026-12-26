package workspace

import (
	"testing"

	"github.com/dev0hq/dev0/internal/config"
)

func FuzzWorkspaceManifest(f *testing.F) {
	f.Add([]byte(`{}`))
	f.Add([]byte(`null`))
	f.Add([]byte(`[]`))
	f.Add([]byte(`{"name":"legacy","phpVersion":"8.3","services":["nginx"]}`))
	f.Add([]byte(`{"schemaVersion":4,"name":"app","domain":"app.test","runtimes":{"php":"8.4","node":"22","composer":"2.8"},"services":["postgres"],"tasks":[{"name":"dev","command":"npm run dev"}],"database":{"engine":"postgres","name":"app"},"routes":[{"path":"/api","proxyPass":"http://127.0.0.1:8080"}],"env":{"APP_ENV":"local"},"logFiles":["storage/logs/app.log"]}`))
	f.Add([]byte(`{"schemaVersion":3,"name":"v3-app","proxy":{"engine":"native"}}`))
	f.Add([]byte(`{"schemaVersion":99}`))
	f.Add([]byte(`{"schemaVersion":4,"docRoot":"../../etc"}`))
	f.Add([]byte(`{"schemaVersion":4,"env":{"PATH":"/evil"}}`))
	f.Add([]byte(`{"schemaVersion":4,"name":"bad\u0000name"}`))

	f.Fuzz(func(_ *testing.T, data []byte) {
		_, _, _ = config.ParseWorkspaceManifestV7(data)
	})
}
