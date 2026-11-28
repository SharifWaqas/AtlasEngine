package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (roundTrip roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return roundTrip(req)
}

func TestLoadRetriesWithTheSameKeysAndReportsOutcomes(t *testing.T) {
	var mu sync.Mutex
	submissions := make(map[string]int)
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.Method == http.MethodPost {
			var input jobRequest
			if err := json.NewDecoder(req.Body).Decode(&input); err != nil {
				return nil, err
			}
			mu.Lock()
			submissions[input.Key]++
			attempt := submissions[input.Key]
			mu.Unlock()
			if attempt == 1 {
				return jsonResponse(http.StatusServiceUnavailable, nil)
			}
			return jsonResponse(http.StatusCreated, job{ID: input.Key})
		}
		id := req.URL.Path[strings.LastIndex(req.URL.Path, "/")+1:]
		switch {
		case strings.HasSuffix(id, "-0"):
			return jsonResponse(http.StatusOK, job{ID: id, State: "done", Attempts: 1, Result: `{"probability":0.8,"class":true}`})
		case strings.HasSuffix(id, "-1"):
			return jsonResponse(http.StatusOK, job{ID: id, State: "dead", Attempts: 3})
		default:
			return jsonResponse(http.StatusOK, job{ID: id, State: "done", Attempts: 1, Result: "incorrect hash"})
		}
	})}
	var problems bytes.Buffer
	cfg := config{baseURL: "http://atlas.local", jobs: 3, concurrency: 2, inferencePercent: 34, timeout: time.Second, pollInterval: time.Millisecond}
	summary := run(cfg, client, "unit", &problems)
	if summary.Completed != 1 || summary.Dead != 1 || summary.Errors != 1 || summary.TimedOut != 0 || summary.ObservedAttempts != 5 {
		t.Fatalf("wrong report: %+v, %s", summary, problems.String())
	}
	for index := range cfg.jobs {
		if key := fmt.Sprintf("load-unit-%d", index); submissions[key] != 2 {
			t.Errorf("expected two submissions with the same key %s, got %d", key, submissions[key])
		}
	}
}

func TestLoadCountsUnsubmittedJobsAtDeadline(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		<-req.Context().Done()
		return nil, req.Context().Err()
	})}
	cfg := config{baseURL: "http://atlas.local", jobs: 40, concurrency: 2, inferencePercent: 30, timeout: 10 * time.Millisecond, pollInterval: time.Millisecond}
	summary := run(cfg, client, "unit", io.Discard)
	if summary.Completed != 0 || summary.Dead != 0 || summary.Errors != 0 || summary.TimedOut != cfg.jobs {
		t.Fatalf("wrong report: %+v", summary)
	}
}

func jsonResponse(status int, body any) (*http.Response, error) {
	writer := httptest.NewRecorder()
	writer.WriteHeader(status)
	if body != nil {
		if err := json.NewEncoder(writer).Encode(body); err != nil {
			return nil, err
		}
	}
	return writer.Result(), nil
}
