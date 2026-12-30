package mcpcore

import (
	"strconv"
	"strings"
	"testing"
)

func TestCatalogCountsAndKnownURIs(t *testing.T) {
	tools := AllTools()
	if len(tools) != 23 {
		t.Fatalf("expected 23 built-in tools, got %d", len(tools))
	}
	if spec, ok := LookupTool("db_write_query"); !ok || !spec.Mutating {
		t.Fatalf("expected db_write_query mutating tool, got spec=%+v ok=%v", spec, ok)
	}
	if spec, ok := LookupTool("db_query"); !ok || spec.Mutating {
		t.Fatalf("expected db_query read-only tool, got spec=%+v ok=%v", spec, ok)
	}
	if len(AllResources()) != 6 {
		t.Fatalf("expected 6 resources, got %d", len(AllResources()))
	}
	if len(AllPrompts()) != 5 {
		t.Fatalf("expected 5 prompts, got %d", len(AllPrompts()))
	}
	for _, uri := range []string{"dev0://sites", "dev0://services", "dev0://logs/recent", "dev0://topology", "dev0://workspace/active", "dev0://site/app.test/env"} {
		if !IsKnownResourceURI(uri) {
			t.Fatalf("expected known resource URI %q", uri)
		}
	}
	for _, bad := range []string{"", "dev0://unknown", "dev0://site/../env", "dev0://site/a/b/env"} {
		if IsKnownResourceURI(bad) {
			t.Fatalf("expected unknown/invalid resource URI %q", bad)
		}
	}
}

func TestWantsSSEResponseQualityWeights(t *testing.T) {
	cases := []struct {
		accept string
		want   bool
	}{
		{"", false},
		{"application/json", false},
		{"text/event-stream", true},
		{"application/json, text/event-stream", false},
		{"text/event-stream, application/json", true},
		{"text/event-stream;q=0.5, application/json;q=0.9", false},
		{"application/json;q=0.4, text/event-stream;q=0.9", true},
		{"text/event-stream;q=0, application/json;q=0.1", false},
		{"text/event-stream;q=0", false},
		{"text/event-stream; charset=utf-8; q=0.8, application/json; q=0.5", true},
		{"text/event-stream;q=invalid", false},
		{"*/*", false},
	}
	for _, tc := range cases {
		if got := WantsSSEResponse(tc.accept); got != tc.want {
			t.Errorf("WantsSSEResponse(%q) = %v, want %v", tc.accept, got, tc.want)
		}
	}
}

func TestSSEReplayRingAndFormat(t *testing.T) {
	ring := NewSSEReplayRing(3)
	for i := 1; i <= 5; i++ {
		ring.Append("message", []byte(`{"n":`+strconv.Itoa(i)+`}`))
	}
	// Bounded ring keeps only events 3, 4, 5.
	got := ring.Since("1")
	if len(got) != 3 || got[0].ID != "3" || got[2].ID != "5" {
		t.Fatalf("expected bounded replay [3,4,5], got %+v", got)
	}
	got2 := ring.Since("4")
	if len(got2) != 1 || got2[0].ID != "5" {
		t.Fatalf("expected replay [5], got %+v", got2)
	}
	if len(ring.Since("5")) != 0 || len(ring.Since("")) != 0 || len(ring.Since("abc")) != 0 {
		t.Fatal("expected empty replay for latest, empty, or invalid Last-Event-ID")
	}
	frame := string(FormatSSEMessage(got2[0]))
	if !strings.Contains(frame, "event: message\n") || !strings.Contains(frame, "id: 5\n") || !strings.Contains(frame, "data: {\"n\":5}\n\n") {
		t.Fatalf("unexpected SSE frame: %q", frame)
	}
}

func TestResourceSubTracker(t *testing.T) {
	tr := NewResourceSubTracker()
	// Session with no explicit subscribe/unsubscribe stays unfiltered.
	if !tr.ShouldDeliver("passive", "dev0://sites") {
		t.Fatal("passive session should remain unfiltered")
	}
	if err := tr.Subscribe("s1", "dev0://sites"); err != nil {
		t.Fatal(err)
	}
	if !tr.ShouldDeliver("s1", "dev0://sites") {
		t.Fatal("s1 should receive subscribed uri")
	}
	if tr.ShouldDeliver("s1", "dev0://services") {
		t.Fatal("s1 must not receive unsubscribed uri")
	}
	if err := tr.Unsubscribe("s1", "dev0://sites"); err != nil {
		t.Fatal(err)
	}
	if tr.ShouldDeliver("s1", "dev0://sites") {
		t.Fatal("s1 must not receive uri after unsubscribe")
	}
	tr.DeleteSession("s1")
	if !tr.ShouldDeliver("s1", "dev0://sites") {
		t.Fatal("deleted session state should reset")
	}
}

func TestResourceSubTrackerStatelessPerConnKeys(t *testing.T) {
	tr := NewResourceSubTracker()
	k1, s1 := tr.ResolveConnKey("")
	k2, s2 := tr.ResolveConnKey("")
	if !s1 || !s2 || !IsStatelessSubKey(k1) || !IsStatelessSubKey(k2) {
		t.Fatalf("expected stateless keys, got k1=%q(%v) k2=%q(%v)", k1, s1, k2, s2)
	}
	if k1 == k2 {
		t.Fatalf("expected distinct per-connection keys, both %q", k1)
	}
	if named, isStateless := tr.ResolveConnKey("sess-abc"); isStateless || named != "sess-abc" {
		t.Fatalf("expected explicit session preserved, got %q (%v)", named, isStateless)
	}
	// Subscribing on "" or k1 must NOT affect k2.
	if err := tr.Subscribe("", "dev0://sites"); err != nil {
		t.Fatal(err)
	}
	if err := tr.Subscribe(k1, "dev0://services"); err != nil {
		t.Fatal(err)
	}
	if !tr.ShouldDeliver(k1, "dev0://services") || tr.ShouldDeliver(k1, "dev0://sites") {
		t.Fatal("k1 should only receive its own subscribed URI")
	}
	if !tr.ShouldDeliver(k2, "dev0://sites") || !tr.ShouldDeliver(k2, "dev0://services") {
		t.Fatal("k2 must remain isolated from '' and k1")
	}
	tr.DeleteSession(k1)
	tr.DeleteSession("")
	if tr.SessionCount() != 0 {
		t.Fatalf("expected 0 remaining sessions after cleanup, got %d", tr.SessionCount())
	}
}
