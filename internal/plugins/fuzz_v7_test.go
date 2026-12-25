package plugins

import (
	"encoding/json"
	"testing"
)

func FuzzPluginMCPToolArgs(f *testing.F) {
	f.Add("db.schema.inspect", "Inspect table schema", `{"table":"users","limit":10}`, "read:sites", `{"scope":"sites"}`)
	f.Add("INVALID TOOL", "desc", `{`, "ui:tab", `{"scope":"logs"}`)
	f.Add("", "", `[]`, "", ``)
	f.Add("ext.format", "line1\x00line2", `{"a":{"b":[1,2,3]}}`, "mcp:tool", `{"scope":"services","filter":"a"}`)
	f.Add("a.b_c-1", "ok", `null`, "read:logs", `{"scope":"../../etc"}`)

	f.Fuzz(func(t *testing.T, name, desc, rawArgs, capName, rawQuery string) {
		var args map[string]any
		_ = json.Unmarshal([]byte(rawArgs), &args)

		spec := PluginMCPToolSpec{
			Name:        name,
			Description: desc,
			InputSchema: args,
		}
		_ = spec.Validate()

		tab := PluginTabSpec{
			ID:    name,
			Title: desc,
			Route: "/" + name,
		}
		_ = ValidateTabCapability([]string{capName}, tab)

		_, _, _ = AuthorizeHostQuery([]string{capName}, json.RawMessage(rawQuery))
	})
}
