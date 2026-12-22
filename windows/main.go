package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"
)

func main() {
	port := flag.Int("port", 0, "local HTTP port (0 = ephemeral)")
	flag.Parse()

	desk := NewDesk()
	url, srv, err := startHTTPServer(desk, *port)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to start local server: %v\n", err)
		os.Exit(1)
	}

	runWindow(url, desk)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
}
