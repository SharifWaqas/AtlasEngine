package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"strconv"
	"time"
)

func runCoordinator(ctx context.Context) error {
	var q Queue
	if dsn := os.Getenv("DATABASE_URL"); dsn != "" {
		startup, cancel := context.WithTimeout(ctx, 15*time.Second)
		store, err := NewPostgres(startup, dsn)
		cancel()
		if err != nil {
			return err
		}
		defer store.Close()
		q = store
		log.Print("queue=postgres")
	} else {
		path := os.Getenv("ATLAS_STATE")
		if path == "" {
			path = "jobs.json"
		}
		store, err := load(path)
		if err != nil {
			return err
		}
		q = store
		log.Print("queue=json")
	}
	return serveCoordinator(ctx, q)
}

func serveCoordinator(ctx context.Context, q Queue) error {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return fmt.Errorf("PORT must be between 1 and 65535")
	}
	host := os.Getenv("BIND_HOST")
	if host == "" {
		host = "127.0.0.1"
	}
	if queue, ok := q.(interface {
		ReapExpired(context.Context) (int64, error)
	}); ok {
		maintenance, stop := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() {
			defer close(done)
			ticker := time.NewTicker(time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-maintenance.Done():
					return
				case <-ticker.C:
					reapCtx, cancel := context.WithTimeout(maintenance, 2*time.Second)
					_, err := queue.ReapExpired(reapCtx)
					cancel()
					if err != nil && maintenance.Err() == nil {
						log.Printf("lease recovery failed: %v", err)
					}
				}
			}
		}()
		defer func() {
			stop()
			<-done
		}()
	}
	server := &http.Server{
		Addr:              net.JoinHostPort(host, port),
		Handler:           authenticatedRoutes(q, os.Getenv("ATLAS_API_TOKEN")),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	serveErr := make(chan error, 1)
	go func() {
		log.Printf("coordinator listen=%s", server.Addr)
		serveErr <- server.ListenAndServe()
	}()
	select {
	case err := <-serveErr:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdown); err != nil {
			_ = server.Close()
			return err
		}
		if err := <-serveErr; !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	}
}
