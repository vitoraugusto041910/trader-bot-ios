//go:build !windows

package main

import (
	"fmt"
	"os"
	"os/signal"
	"syscall"
)

func runWindow(url string, engine *Engine) {
	fmt.Printf("Solana Trader (headless) listening at %s\n", url)
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	<-sigCh
	engine.Shutdown()
}
