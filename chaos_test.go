package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestAtlasWorkerChild(t *testing.T) {
	address := os.Getenv("ATLAS_CHAOS_CHILD_URL")
	if address == "" {
		t.Skip("helper for the process chaos test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	if err := runWorker(ctx, address); err != nil {
		t.Fatal(err)
	}
}

func TestChaosWorkerCrashAndCoordinatorRestart(t *testing.T) {
	if os.Getenv("ATLAS_TEST_CHAOS") != "1" {
		t.Skip("set ATLAS_TEST_CHAOS=1 and configure an isolated PostgreSQL database")
	}
	ctx, first, second := testPostgres(t)
	q := routes(first)
	finishStarted := make(chan FinishRequest, 1)
	holdFinish := make(chan struct{})
	releaseFinish := sync.OnceFunc(func() { close(holdFinish) })
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/finish") {
			var finish FinishRequest
			if !decode(w, r, &finish) {
				return
			}
			select {
			case finishStarted <- finish:
			default:
			}
			select {
			case <-r.Context().Done():
			case <-holdFinish:
			}
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		q.ServeHTTP(w, r)
	}))
	defer primary.Close()
	defer releaseFinish()

	job, _, err := first.Submit(ctx, Job{Key: "crash-test", Payload: "deterministic payload", Kind: "hash"})
	if err != nil {
		t.Fatal(err)
	}
	worker := startChaosWorker(t, primary.URL)
	var attempted FinishRequest
	select {
	case attempted = <-finishStarted:
	case <-time.After(8 * time.Second):
		t.Fatal("worker did not reach the finish barrier")
	}
	if attempted.Token == "" {
		t.Fatal("worker did not present a fencing token")
	}
	if err := worker.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	releaseFinish()
	primary.Close()

	replacement := httptest.NewServer(routes(second))
	defer replacement.Close()
	startChaosWorker(t, replacement.URL)
	for ctx.Err() == nil {
		if _, err := second.ReapExpired(ctx); err != nil {
			t.Fatal(err)
		}
		job, err = second.Get(ctx, job.ID)
		if err != nil {
			t.Fatal(err)
		}
		if job.State == "done" {
			break
		}
		waitWorker(ctx, 150*time.Millisecond)
	}
	expected := fmt.Sprintf("%x", sha256.Sum256([]byte(job.Payload)))
	if job.State != "done" || job.Attempts != 2 || job.Result != expected {
		t.Fatalf("replacement did not complete the recovered job: %+v", job)
	}
	body, status, err := post(replacement.Client(), replacement.URL+"/jobs/"+job.ID+"/finish",
		FinishRequest{Token: attempted.Token, Result: "stale output"})
	if err != nil || status != http.StatusConflict {
		t.Fatalf("stale completion: HTTP %d, body=%s, err=%v", status, body, err)
	}
	get, err := replacement.Client().Get(replacement.URL + "/jobs/" + job.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer get.Body.Close()
	var persisted Job
	if err := json.NewDecoder(get.Body).Decode(&persisted); err != nil || persisted.Result != expected {
		t.Fatalf("accepted result was not preserved: %+v, %v", persisted, err)
	}
}

func startChaosWorker(t *testing.T, address string) *exec.Cmd {
	t.Helper()
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(path, "-test.run=^TestAtlasWorkerChild$")
	cmd.Env = append(os.Environ(), "ATLAS_CHAOS_CHILD_URL="+address,
		"WORKER_KIND=hash", "WORKER_MEMORY_MB=0", "ATLAS_API_TOKEN=")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	return cmd
}
