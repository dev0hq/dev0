package config

import (
	"encoding/json"
	"testing"
)

func FuzzWorkspaceManifestV7(f *testing.F) {
	seeds := [][]byte{
		[]byte(`{}`),
		[]byte(`{"schemaVersion":7,"name":"app","domain":"app.test","worktree":{"baseDir":"../wt","domainSuffix":".wt.test","cloneDb":true,"redisPrefix":"wt_{{slug}}:","postCreate":["composer install"],"preTeardown":["php artisan cache:clear"],"promptOnPrClose":true}}`),
		[]byte(`{"schemaVersion":7,"name":"bad-glob","worktree":{"redisPrefix":"wt_*"}}`),
		[]byte(`{"schemaVersion":7,"name":"bad-hook","worktree":{"preTeardown":["echo ok\u0000bad"]}}`),
		[]byte(`{"schemaVersion":6,"name":"v6-app","overlays":{"staging":{"services":["redis"]}},"queriesDir":".dev0/queries"}`),
		[]byte(`{"schemaVersion":5,"name":"v5-app","proxy":{"engine":"native"}}`),
		[]byte(`{"schemaVersion":4,"name":"v4-app","runtimes":{"php":"8.4"}}`),
		[]byte(`{"schemaVersion":3,"name":"legacy"}`),
		[]byte(`{"schemaVersion":8,"name":"future"}`),
		[]byte(`null`),
		[]byte(`{`),
	}
	for _, s := range seeds {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 64<<10 {
			return
		}
		m, _, err := ParseWorkspaceManifestV7(data)
		if err != nil {
			return
		}
		if m.SchemaVersion != WorkspaceSchemaVersionV7 {
			t.Fatalf("ParseWorkspaceManifestV7 returned schemaVersion %d, want %d", m.SchemaVersion, WorkspaceSchemaVersionV7)
		}
		if verr := m.Validate(); verr != nil {
			t.Fatalf("validated v7 manifest failed re-validation: %v", verr)
		}
		if v6 := m.ToV6(); v6 != nil {
			_ = AdaptWorkspaceManifestV6(*v6)
		}
		if out, merr := json.Marshal(m); merr == nil {
			if _, needsMig, rerr := ParseWorkspaceManifestV7(out); rerr != nil {
				t.Fatalf("v7 manifest round-trip failed: %v", rerr)
			} else if needsMig {
				t.Fatalf("canonical v7 manifest unexpectedly reported needsMigration=true")
			}
		}
	})
}
