package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func TestWorkerExecutesAgainstCoordinator(t *testing.T) {
	q, err := load(filepath.Join(t.TempDir(), "jobs.json"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	job, _, err := q.Submit(ctx, Job{Key: "worker-lifecycle", Payload: "payload"})
	if err != nil {
		t.Fatal(err)
	}
	srv := startHTTPTest(t, q.routes())
	w := workerRunner{
		client: srv.Client(), baseURL: srv.URL,
		capability: Capability{WorkerID: "worker-test", Kind: "hash"},
	}
	done := make(chan error, 1)
	go func() { done <- w.run(ctx) }()
	for ctx.Err() == nil {
		job, err = q.Get(ctx, job.ID)
		if err != nil {
			break
		}
		if job.State == "done" {
			break
		}
		waitWorker(ctx, 10*time.Millisecond)
	}
	cancel()
	if runErr := <-done; runErr != nil {
		t.Fatal(runErr)
	}
	if err != nil || job.State != "done" || job.Attempts != 1 ||
		job.Result != fmt.Sprintf("%x", sha256.Sum256([]byte("payload"))) {
		t.Fatalf("worker did not complete the job: %+v, err=%v", job, err)
	}
}
