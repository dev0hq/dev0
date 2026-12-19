package winproc

import (
	"os/exec"
	"sync"
	"testing"
)

func TestCappedBuffer(t *testing.T) {
	b := NewCappedBuffer(5)
	if _, err := b.Write([]byte("abc")); err != nil {
		t.Fatal(err)
	}
	if b.Truncated() {
		t.Fatal("unexpected truncation")
	}
	if _, err := b.Write([]byte("defgh")); err != nil {
		t.Fatal(err)
	}
	if !b.Truncated() {
		t.Fatal("expected truncation")
	}
	if got := b.String(); got != "abcde" {
		t.Fatalf("expected abcde, got %q", got)
	}
	if got := string(b.Bytes()); got != "abcde" {
		t.Fatalf("expected abcde bytes, got %q", got)
	}

	var wg sync.WaitGroup
	cb := NewCappedBuffer(1024)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 10 {
				_, _ = cb.Write([]byte("0123456789"))
			}
		}()
	}
	wg.Wait()
	if len(cb.Bytes()) != 800 {
		t.Fatalf("expected 800 bytes, got %d", len(cb.Bytes()))
	}
}

func TestCappedBufferZeroLimit(t *testing.T) {
	b := NewCappedBuffer(0)
	if _, err := b.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	if !b.Truncated() || b.String() != "" {
		t.Fatalf("expected empty truncated buffer, got %q truncated=%v", b.String(), b.Truncated())
	}
}

func TestConfigureHiddenAndJobObject(t *testing.T) {
	cmd := exec.Command("echo", "ok")
	ConfigureHiddenWindow(cmd)
	ConfigureHiddenProcessGroup(cmd)
	job, err := NewJobObject()
	if err != nil {
		t.Fatalf("NewJobObject: %v", err)
	}
	if err := job.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	// Double close must be safe.
	if err := job.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}
