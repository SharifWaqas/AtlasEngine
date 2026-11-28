package main

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/lib/pq"
)

func testPostgres(t *testing.T) (context.Context, *PostgresStore, *PostgresStore) {
	t.Helper()
	dsn := os.Getenv("ATLAS_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("ATLAS_TEST_DATABASE_URL is required for live PostgreSQL tests")
	}
	u, err := url.Parse(dsn)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		t.Fatal("ATLAS_TEST_DATABASE_URL must be a PostgreSQL connection URL")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	admin, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Close() })
	schema := pq.QuoteIdentifier("atlas_test_" + uid())
	if _, err := admin.ExecContext(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal("create isolated schema:", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := admin.ExecContext(cleanupCtx, "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Error("drop isolated schema:", err)
		}
	})
	params := u.Query()
	params.Set("search_path", schema)
	u.RawQuery = params.Encode()
	// Open two separate pools concurrently to test migration serialization as well as claiming.
	var wait sync.WaitGroup
	var stores [2]*PostgresStore
	var openErrors [2]error
	for i := range stores {
		wait.Add(1)
		go func() {
			defer wait.Done()
			stores[i], openErrors[i] = NewPostgres(ctx, u.String())
		}()
	}
	wait.Wait()
	for i, store := range stores {
		if store != nil {
			t.Cleanup(func() { store.Close() })
		}
		if openErrors[i] != nil {
			t.Error("start coordinator store:", openErrors[i])
		}
	}
	if t.Failed() {
		t.FailNow()
	}
	return ctx, stores[0], stores[1]
}

func TestPostgresConcurrentSubmissionAndClaim(t *testing.T) {
	ctx, first, second := testPostgres(t)
	stores := []*PostgresStore{first, second}
	input := Job{Key: "same-key", Payload: "hello", Priority: 5}
	const contenders = 24
	type submission struct {
		job     Job
		created bool
		err     error
	}
	submissions := make(chan submission, contenders)
	for i := 0; i < contenders; i++ {
		go func() {
			job, created, err := stores[i%len(stores)].Submit(ctx, input)
			submissions <- submission{job, created, err}
		}()
	}
	var id string
	var inserted int
	for i := 0; i < contenders; i++ {
		out := <-submissions
		if id == "" {
			id = out.job.ID
		}
		if out.err != nil || out.job.ID != id || out.job.ID == "" {
			t.Errorf("submit got ID %q and error %v, expected %q", out.job.ID, out.err, id)
		}
		if out.created {
			inserted++
		}
	}
	if inserted != 1 {
		t.Fatalf("inserted %d jobs, expected one", inserted)
	}
	input.Payload = "different"
	if _, _, err := second.Submit(ctx, input); !errors.Is(err, ErrConflict) {
		t.Fatalf("idempotency conflict: %v", err)
	}
	claims := make(chan Job, contenders)
	for i := 0; i < contenders; i++ {
		go func() {
			job, err := stores[i%len(stores)].Claim(ctx, Capability{})
			if err != nil {
				t.Error("claim:", err)
			}
			claims <- job
		}()
	}
	var winners []Job
	for i := 0; i < contenders; i++ {
		if job := <-claims; job.ID != "" {
			winners = append(winners, job)
		}
	}
	if len(winners) != 1 || winners[0].ID != id || winners[0].Attempts != 1 || winners[0].Token == "" {
		t.Fatalf("unexpected claims: %+v", winners)
	}
	result, err := second.Finish(ctx, id, FinishRequest{Token: winners[0].Token, Result: "verified"})
	if err != nil || result.State != "done" {
		t.Fatalf("finish through second coordinator: %+v, %v", result, err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	stored, err := second.Get(ctx, id)
	if err != nil || stored.State != "done" || stored.Result != "verified" || stored.Token != "" {
		t.Fatalf("read persisted result: %+v, %v", stored, err)
	}
}

func TestPostgresFencingAndRecovery(t *testing.T) {
	ctx, first, second := testPostgres(t)
	job, _, err := first.Submit(ctx, Job{Key: "recover"})
	if err != nil {
		t.Fatal(err)
	}
	claim := func(store *PostgresStore, wantAttempt int) Job {
		t.Helper()
		claimed, err := store.Claim(ctx, Capability{WorkerID: "stable-worker"})
		if err != nil {
			t.Fatal(err)
		}
		if wantAttempt == 0 && claimed.ID != "" || wantAttempt > 0 && (claimed.ID != job.ID || claimed.Attempts != wantAttempt) {
			t.Fatalf("claim expecting attempt %d: %+v", wantAttempt, claimed)
		}
		return claimed
	}
	setJobTimes := func(statement string) {
		t.Helper()
		if _, err := first.db.ExecContext(ctx, statement, job.ID); err != nil {
			t.Fatal(err)
		}
	}
	start := claim(first, 1)
	claim(second, 0)
	setJobTimes(`UPDATE atlas_jobs SET lease_until = clock_timestamp() + interval '3 seconds' WHERE id = $1`)
	shortened, err := second.Get(ctx, job.ID)
	if err != nil {
		t.Fatal(err)
	}
	renewed, err := second.Renew(ctx, job.ID, start.Token)
	if err != nil || !renewed.Lease.After(shortened.Lease) {
		t.Fatalf("renew did not extend lease: %+v, %v", renewed, err)
	}
	setJobTimes(`UPDATE atlas_jobs SET lease_until = clock_timestamp() - interval '2 seconds' WHERE id = $1`)
	if _, err := first.Renew(ctx, job.ID, start.Token); !errors.Is(err, ErrStaleLease) {
		t.Fatalf("expired token renewed: %v", err)
	}
	if recovered, err := second.ReapExpired(ctx); err != nil || recovered != 1 {
		t.Fatalf("recovered %d leases, error %v", recovered, err)
	}
	retry := claim(second, 2)
	if start.Token == retry.Token {
		t.Fatal("retry reused the expired token")
	}
	if _, err := first.Finish(ctx, job.ID, FinishRequest{Token: start.Token, Result: "stale"}); !errors.Is(err, ErrStaleLease) {
		t.Fatalf("stale token was accepted: %v", err)
	}
	failed, err := first.Finish(ctx, job.ID, FinishRequest{Token: retry.Token, Failed: true})
	if err != nil || failed.State != "queued" || failed.Available.IsZero() {
		t.Fatalf("failure did not delay retry: %+v, %v", failed, err)
	}
	claim(first, 0)
	setJobTimes(`UPDATE atlas_jobs SET available_at = clock_timestamp() - interval '1 second' WHERE id = $1`)
	claim(first, 3)
	setJobTimes(`UPDATE atlas_jobs SET lease_until = clock_timestamp() - interval '1 second' WHERE id = $1`)
	if recovered, err := second.ReapExpired(ctx); err != nil || recovered != 1 {
		t.Fatalf("recovered %d final leases, error %v", recovered, err)
	}
	terminal, err := second.Get(ctx, job.ID)
	if err != nil || terminal.State != "dead" || terminal.Attempts != 3 || terminal.Token != "" {
		t.Fatalf("exhausted job was not dead: %+v, %v", terminal, err)
	}
	claim(second, 0)
	stats, err := first.Stats(ctx)
	if err != nil || stats.Attempts != 3 || stats.States["dead"] != 1 {
		t.Fatalf("incorrect queue stats: %+v, %v", stats, err)
	}
}

func TestPostgresOptimalPlacement(t *testing.T) {
	t.Setenv("ATLAS_SCHEDULER", "optimal")
	ctx, first, second := testPostgres(t)
	flexible := Capability{WorkerID: "flexible", MemoryMB: 512}
	constrained := Capability{WorkerID: "constrained", MemoryMB: 128}
	for _, worker := range []Capability{flexible, constrained} {
		if job, err := first.Claim(ctx, worker); err != nil || job.ID != "" {
			t.Fatalf("register worker: %+v, %v", job, err)
		}
	}
	high, _, err := first.Submit(ctx, Job{Key: "high", Priority: 10, MemoryMB: 128})
	if err != nil {
		t.Fatal(err)
	}
	large, _, err := second.Submit(ctx, Job{Key: "large", MemoryMB: 512})
	if err != nil {
		t.Fatal(err)
	}
	job, err := first.Claim(ctx, flexible)
	if err != nil || job.ID != large.ID {
		t.Fatalf("flexible worker should take large job: %+v, %v", job, err)
	}
	job, err = second.Claim(ctx, constrained)
	if err != nil || job.ID != high.ID {
		t.Fatalf("constrained worker should take high-priority job: %+v, %v", job, err)
	}
}
