package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

type workerRunner struct {
	client            *http.Client
	baseURL, apiToken string
	capability        Capability
}

func runWorker(ctx context.Context, address string) error {
	u, err := url.Parse(address)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") ||
		u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("worker coordinator URL must be an HTTP or HTTPS base URL")
	}
	capability, err := workerCapability()
	if err != nil {
		return err
	}
	w := workerRunner{
		client: &http.Client{
			Timeout:       2 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		baseURL:    strings.TrimRight(u.String(), "/"),
		apiToken:   os.Getenv("ATLAS_API_TOKEN"),
		capability: capability,
	}
	defer w.client.CloseIdleConnections()
	log.Printf("worker=%s kind=%q memory_mb=%d", capability.WorkerID, capability.Kind, capability.MemoryMB)
	return w.run(ctx)
}

func workerCapability() (Capability, error) {
	capability := Capability{WorkerID: uid(), Kind: os.Getenv("WORKER_KIND")}
	switch capability.Kind {
	case "", "hash", "inference":
	default:
		return Capability{}, fmt.Errorf("WORKER_KIND must be hash, inference, or empty")
	}
	if setting := os.Getenv("WORKER_MEMORY_MB"); setting != "" {
		memory, err := strconv.Atoi(setting)
		if err != nil || memory < 0 {
			return Capability{}, fmt.Errorf("WORKER_MEMORY_MB must be a nonnegative integer")
		}
		capability.MemoryMB = memory
	}
	return capability, nil
}

func (w workerRunner) post(ctx context.Context, path string, input any) ([]byte, int, error) {
	payload, err := json.Marshal(input)
	if err != nil {
		return nil, 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.baseURL+path, bytes.NewReader(payload))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	if w.apiToken != "" {
		req.Header.Set("Authorization", "Bearer "+w.apiToken)
	}
	res, err := w.client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer res.Body.Close()
	const limit = 8 << 20
	body, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if len(body) > limit {
		err = fmt.Errorf("response exceeds %d bytes", limit)
	}
	return body, res.StatusCode, err
}

func (w workerRunner) run(ctx context.Context) error {
	const normalPoll = 300 * time.Millisecond
	delay := normalPoll
	for ctx.Err() == nil {
		claimStart := time.Now()
		body, status, err := w.post(ctx, "/claim", w.capability)
		var job Job
		if status == http.StatusUnauthorized || status == http.StatusForbidden {
			return fmt.Errorf("worker rejected by coordinator (HTTP %d)", status)
		}
		if err != nil || status != http.StatusOK || json.Unmarshal(body, &job) != nil {
			log.Printf("claim worker=%s status=%d error=%v", w.capability.WorkerID, status, err)
			delay = min(delay*2, 3*time.Second)
		} else {
			delay = normalPoll
			if job.ID != "" && job.Token != "" {
				w.finish(ctx, job, claimStart)
				continue
			}
		}
		if !waitWorker(ctx, delay+rand.N(delay/5)) {
			return nil
		}
	}
	return nil
}

func waitWorker(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}
