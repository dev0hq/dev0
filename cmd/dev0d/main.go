package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/dev0hq/dev0/internal/daemon"
)

// version is stamped at release time via -ldflags "-X main.version=...".
var version = "3.0.0-dev"

func main() {
	socketPath := flag.String("socket", "", "override per-user IPC endpoint path (Named Pipe on Windows, Unix socket elsewhere)")
	showVersion := flag.Bool("version", false, "print dev0d version and exit")
	printEndpoint := flag.Bool("print-endpoint", false, "print resolved per-user IPC endpoint and exit")
	flag.Parse()

	if *showVersion {
		fmt.Printf("dev0d %s (ipc v%d)\n", version, daemon.ProtocolVersion)
		return
	}

	endpoint := *socketPath
	if endpoint == "" {
		var err error
		endpoint, err = daemon.DefaultEndpoint()
		if err != nil {
			log.Fatalf("dev0d: resolve default endpoint: %v", err)
		}
	}
	if err := daemon.ValidateEndpoint(endpoint); err != nil {
		log.Fatalf("dev0d: %v", err)
	}
	if *printEndpoint {
		fmt.Println(endpoint)
		return
	}

	ln, err := daemon.Listen(endpoint)
	if err != nil {
		log.Fatalf("dev0d: listen %s: %v", endpoint, err)
	}
	defer func() { _ = ln.Close() }()

	srv := daemon.NewServer(daemon.ServerConfig{
		Version:  version,
		Endpoint: endpoint,
	})

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	fmt.Fprintf(os.Stderr, "dev0d %s listening on %s (ipc v%d)\n", version, endpoint, daemon.ProtocolVersion)
	if err := srv.Serve(ctx, ln); err != nil {
		log.Fatalf("dev0d: serve: %v", err)
	}
	fmt.Fprintln(os.Stderr, "dev0d stopped")
}
