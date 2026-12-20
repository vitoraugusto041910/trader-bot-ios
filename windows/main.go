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

	engine := NewEngine()
	url, srv, err := startHTTPServer(engine, *port)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to start local server: %v\n", err)
		os.Exit(1)
	}

	runWindow(url, engine)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
}
