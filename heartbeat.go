package main

import (
	"context"
	"log"
	"net/http"
	"net/url"
	"time"
)

func (w workerRunner) finish(ctx context.Context, job Job, claimStart time.Time) {
	workLimit, cancelWork := context.WithTimeout(ctx, 30*time.Second)
	defer cancelWork()
	workCtx, stop := context.WithCancel(workLimit)
	defer stop()
	path := "/jobs/" + url.PathEscape(job.ID)
	heartbeatDone := make(chan struct{})
	go func() {
		defer close(heartbeatDone)
		defer stop()
		w.heartbeat(workCtx, path, job.Token, claimStart.Add(leaseDuration), leaseDuration)
	}()
	defer func() {
		stop()
		<-heartbeatDone
	}()

	// The bundled executors are bounded and side-effect free.
	result, workErr := execute(job)
	request := FinishRequest{Token: job.Token, Result: result, Failed: workErr != nil}
	for workCtx.Err() == nil {
		_, status, err := w.post(workCtx, path+"/finish", request)
		if !retryWorkerRequest(status, err) {
			log.Printf("job=%s attempt=%d finish_status=%d work_error=%v", job.ID, job.Attempts, status, workErr)
			return
		}
		waitWorker(workCtx, 200*time.Millisecond)
	}
	log.Printf("job=%s attempt=%d completion unconfirmed", job.ID, job.Attempts)
}

func (w workerRunner) heartbeat(ctx context.Context, path, token string, deadline time.Time, duration time.Duration) {
	interval := duration / 4
	delay := interval
	for {
		remaining := time.Until(deadline)
		if remaining <= 0 || !waitWorker(ctx, min(delay, remaining)) {
			return
		}
		start := time.Now()
		if !start.Before(deadline) {
			return
		}
		requestCtx, cancel := context.WithDeadline(ctx, deadline)
		_, status, err := w.post(requestCtx, path+"/renew", struct{ Token string }{token})
		cancel()
		switch {
		case err == nil && status == http.StatusOK:
			// The server updates the lease after the request starts.
			deadline = start.Add(duration)
			delay = interval
		case retryWorkerRequest(status, err):
			delay = min(200*time.Millisecond, interval)
		default:
			return
		}
	}
}

func retryWorkerRequest(status int, err error) bool {
	return err != nil || status == http.StatusTooManyRequests || status >= 500
}
