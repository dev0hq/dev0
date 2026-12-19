package registry

import (
	"slices"
	"sync"
	"testing"
)

func TestRegistryLifecycleAndConcurrency(t *testing.T) {
	r := New[int]()
	if err := r.Register("", 1); err == nil {
		t.Fatal("expected empty key rejection")
	}
	if err := r.Register("beta", 2); err != nil {
		t.Fatal(err)
	}
	if err := r.Register("alpha", 1); err != nil {
		t.Fatal(err)
	}
	if got, ok := r.Get("alpha"); !ok || got != 1 {
		t.Fatalf("expected alpha=1, got %d ok=%v", got, ok)
	}
	if _, ok := r.Get("missing"); ok {
		t.Fatal("expected missing key not found")
	}
	if err := r.Register("alpha", 42); err != nil {
		t.Fatal(err)
	}
	if got, ok := r.Get("alpha"); !ok || got != 42 {
		t.Fatalf("expected overwrite alpha=42, got %d ok=%v", got, ok)
	}
	if keys := r.Keys(); !slices.Equal(keys, []string{"alpha", "beta"}) {
		t.Fatalf("unexpected sorted keys: %v", keys)
	}

	var wg sync.WaitGroup
	for i := range 16 {
		wg.Add(1)
		go func(v int) {
			defer wg.Done()
			_ = r.Register("shared", v)
			_, _ = r.Get("shared")
			_ = r.Keys()
		}(i)
	}
	wg.Wait()
}
