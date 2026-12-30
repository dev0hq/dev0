package app

import (
	"testing"

	"github.com/dev0hq/dev0/internal/mcpcore"
)

func TestInProcessMCPMatchesCoreCatalogParity(t *testing.T) {
	appTools := mcpTools()
	coreTools := mcpcore.AllTools()
	if len(appTools) != len(coreTools) {
		t.Fatalf("tool count mismatch: app=%d core=%d", len(appTools), len(coreTools))
	}
	for i := range coreTools {
		if appTools[i].Name != coreTools[i].Name || appTools[i].mutating != coreTools[i].Mutating {
			t.Fatalf("tool[%d] mismatch: app=%+v core=%+v", i, appTools[i], coreTools[i])
		}
	}

	coreRes := mcpcore.AllResources()
	var a App
	appRes := a.listAllMCPResources()
	if len(appRes) != len(coreRes) {
		t.Fatalf("resource count mismatch: app=%d core=%d", len(appRes), len(coreRes))
	}
	for i := range coreRes {
		if appRes[i].URI != coreRes[i].URI {
			t.Fatalf("resource[%d] mismatch: app=%q core=%q", i, appRes[i].URI, coreRes[i].URI)
		}
	}

	appPrompts := mcpPrompts()
	corePrompts := mcpcore.AllPrompts()
	if len(appPrompts) != len(corePrompts) {
		t.Fatalf("prompt count mismatch: app=%d core=%d", len(appPrompts), len(corePrompts))
	}
	for i := range corePrompts {
		if appPrompts[i].Name != corePrompts[i].Name {
			t.Fatalf("prompt[%d] mismatch: app=%q core=%q", i, appPrompts[i].Name, corePrompts[i].Name)
		}
	}
}
