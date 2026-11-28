package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) == 0 || (args[0] == "coordinator" && len(args) == 1) {
		return runCoordinator(ctx)
	}
	if args[0] != "worker" || len(args) > 2 {
		return fmt.Errorf("usage: atlas [coordinator | worker [coordinator-url]]")
	}
	url := "http://localhost:8080"
	if len(args) == 2 {
		url = args[1]
	}
	return runWorker(ctx, url)
}
