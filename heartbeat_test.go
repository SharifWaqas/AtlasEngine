package main

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

func TestWorkerHeartbeatRetriesTransientAndStopsOnFence(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	var calls atomic.Int32
	server := startHTTPTest(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/jobs/test/renew" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		switch calls.Add(1) {
		case 1:
			w.WriteHeader(http.StatusServiceUnavailable)
		case 2:
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusConflict)
		}
	}))
	runner := workerRunner{client: server.Client(), baseURL: server.URL}
	duration := 300 * time.Millisecond
	runner.heartbeat(ctx, "/jobs/test", "test-token", time.Now().Add(duration), duration)
	if calls.Load() != 3 || ctx.Err() != nil {
		t.Fatalf("heartbeat calls=%d context=%v", calls.Load(), ctx.Err())
	}
}
