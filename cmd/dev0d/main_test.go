package main

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/daemon"
)

func buildDev0dBinary(t *testing.T) string {
	t.Helper()
	name := "dev0d"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	outPath := filepath.Join(t.TempDir(), name)
	cmd := exec.Command("go", "build", "-o", outPath, ".")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build dev0d: %v\n%s", err, string(out))
	}
	return outPath
}

func testSocketEndpoint(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		return fmt.Sprintf(`\\.\pipe\dev0-test-%d`, time.Now().UnixNano())
	}
	return filepath.Join(t.TempDir(), "dev0d.sock")
}

func TestDev0dVersionAndFallbackVersion(t *testing.T) {
	if version != "7.0.0-dev" {
		t.Fatalf("expected fallback version 7.0.0-dev, got %q", version)
	}
	bin := buildDev0dBinary(t)
	out, err := exec.Command(bin, "-version").CombinedOutput()
	if err != nil {
		t.Fatalf("dev0d -version failed: %v\n%s", err, string(out))
	}
	want := fmt.Sprintf("dev0d 7.0.0-dev (ipc v%d)", daemon.ProtocolVersion)
	if strings.TrimSpace(string(out)) != want {
		t.Fatalf("unexpected -version output: got %q, want %q", strings.TrimSpace(string(out)), want)
	}
}

func TestDev0dTransportConfigFlags(t *testing.T) {
	bin := buildDev0dBinary(t)

	// Valid custom endpoint prints cleanly with -print-endpoint.
	ep := testSocketEndpoint(t)
	out, err := exec.Command(bin, "-socket", ep, "-print-endpoint").CombinedOutput()
	if err != nil {
		t.Fatalf("dev0d -print-endpoint failed: %v\n%s", err, string(out))
	}
	if strings.TrimSpace(string(out)) != ep {
		t.Fatalf("unexpected endpoint output: got %q, want %q", strings.TrimSpace(string(out)), ep)
	}

	// Default endpoint matches daemon.DefaultEndpoint().
	wantDefault, err := daemon.DefaultEndpoint()
	if err != nil {
		t.Fatalf("daemon.DefaultEndpoint: %v", err)
	}
	defOut, err := exec.Command(bin, "-print-endpoint").CombinedOutput()
	if err != nil {
		t.Fatalf("dev0d default -print-endpoint failed: %v\n%s", err, string(defOut))
	}
	if strings.TrimSpace(string(defOut)) != wantDefault {
		t.Fatalf("default endpoint mismatch: got %q, want %q", strings.TrimSpace(string(defOut)), wantDefault)
	}

	// Invalid TCP-style socket endpoint must be rejected.
	if badOut, err := exec.Command(bin, "-socket", "tcp://127.0.0.1:9999", "-print-endpoint").CombinedOutput(); err == nil {
		t.Fatalf("expected invalid TCP socket endpoint to fail, got output: %s", string(badOut))
	}
}

func TestDev0dGracefulShutdownViaIPC(t *testing.T) {
	bin := buildDev0dBinary(t)
	ep := testSocketEndpoint(t)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, bin, "-no-services", "-socket", ep)
	if err := cmd.Start(); err != nil {
		t.Fatalf("start dev0d: %v", err)
	}

	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
	}()

	client := daemon.NewClient(ep, 2*time.Second)
	var ready bool
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		pingCtx, pingCancel := context.WithTimeout(ctx, 500*time.Millisecond)
		err := client.Ping(pingCtx)
		pingCancel()
		if err == nil {
			ready = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !ready {
		cancel()
		<-done
		t.Fatalf("dev0d did not respond to ping on %s in time", ep)
	}

	st, err := client.Status(ctx)
	if err != nil {
		cancel()
		<-done
		t.Fatalf("client.Status failed: %v", err)
	}
	if st.Version != "7.0.0-dev" {
		cancel()
		<-done
		t.Fatalf("expected status version 7.0.0-dev, got %q", st.Version)
	}

	if err := client.Shutdown(ctx); err != nil {
		cancel()
		<-done
		t.Fatalf("client.Shutdown RPC failed: %v", err)
	}

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("dev0d exited with error after graceful shutdown: %v", err)
		}
	case <-time.After(5 * time.Second):
		cancel()
		<-done
		t.Fatal("dev0d did not exit gracefully within 5s after daemon.shutdown RPC")
	}
}
