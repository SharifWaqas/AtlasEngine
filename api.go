package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
)

func reply(w http.ResponseWriter, v any, status int) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if json.NewDecoder(r.Body).Decode(v) != nil {
		reply(w, "invalid JSON", http.StatusBadRequest)
		return false
	}
	return true
}

func queueError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrNotFound):
		reply(w, ErrNotFound.Error(), http.StatusNotFound)
	case errors.Is(err, ErrConflict):
		reply(w, ErrConflict.Error(), http.StatusConflict)
	case errors.Is(err, ErrStaleLease):
		reply(w, ErrStaleLease.Error(), http.StatusConflict)
	case errors.Is(err, ErrInvalidText):
		reply(w, ErrInvalidText.Error(), http.StatusBadRequest)
	default:
		reply(w, "queue unavailable", http.StatusServiceUnavailable)
	}
}

func sendJob(w http.ResponseWriter, job Job, err error, status int) {
	switch {
	case err != nil:
		queueError(w, err)
	case job.ID == "":
		reply(w, nil, status)
	default:
		reply(w, job, status)
	}
}

func (s *Store) routes() http.Handler { return routes(s) }

func routes(q Queue) http.Handler {
	return authenticatedRoutes(q, "")
}

func authenticatedRoutes(q Queue, token string) http.Handler {
	metrics := newHTTPMetrics()
	m := http.NewServeMux()
	m.HandleFunc("POST /jobs", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Key, Payload string
			Kind         string
			MemoryMB     int `json:"memory_mb"`
			Priority     int
		}
		if !decode(w, r, &in) {
			return
		}
		if in.MemoryMB < 0 || (in.Kind != "" && in.Kind != "hash" && in.Kind != "inference") {
			reply(w, "invalid workload requirements", http.StatusBadRequest)
			return
		}
		if in.Key == "" {
			reply(w, "key required", http.StatusBadRequest)
			return
		}
		job, created, err := q.Submit(r.Context(), Job{
			Kind: in.Kind, MemoryMB: in.MemoryMB, Key: in.Key, Payload: in.Payload, Priority: in.Priority,
		})
		status := http.StatusOK
		if created {
			status = http.StatusCreated
		}
		job.Token = ""
		sendJob(w, job, err, status)
	})
	m.HandleFunc("GET /jobs/{id}", func(w http.ResponseWriter, r *http.Request) {
		job, err := q.Get(r.Context(), r.PathValue("id"))
		job.Token = ""
		sendJob(w, job, err, http.StatusOK)
	})
	m.HandleFunc("POST /claim", func(w http.ResponseWriter, r *http.Request) {
		var capability Capability
		if !decode(w, r, &capability) {
			return
		}
		if capability.MemoryMB < 0 || len(capability.WorkerID) > 128 {
			reply(w, "invalid capacity", http.StatusBadRequest)
			return
		}
		job, err := q.Claim(r.Context(), capability)
		sendJob(w, job, err, http.StatusOK)
	})
	m.HandleFunc("POST /jobs/{id}/finish", func(w http.ResponseWriter, r *http.Request) {
		var in FinishRequest
		if !decode(w, r, &in) {
			return
		}
		job, err := q.Finish(r.Context(), r.PathValue("id"), in)
		sendJob(w, job, err, http.StatusOK)
	})
	m.HandleFunc("POST /jobs/{id}/renew", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Token string }
		if !decode(w, r, &in) {
			return
		}
		job, err := q.Renew(r.Context(), r.PathValue("id"), in.Token)
		sendJob(w, job, err, http.StatusOK)
	})
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		reply(w, map[string]string{"status": "ok"}, http.StatusOK)
	})
	m.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if err := q.Ready(r.Context()); err != nil {
			queueError(w, err)
			return
		}
		reply(w, map[string]string{"status": "ready"}, http.StatusOK)
	})
	m.HandleFunc("GET /prometheus", func(w http.ResponseWriter, r *http.Request) {
		stats, err := q.Stats(r.Context())
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		fmt.Fprintln(w, "# TYPE atlas_queue_up gauge")
		if err != nil {
			fmt.Fprintln(w, "atlas_queue_up 0")
			metrics.write(w)
			return
		}
		fmt.Fprintln(w, "atlas_queue_up 1")
		fmt.Fprintln(w, "# TYPE atlas_jobs gauge")
		for _, state := range []string{"queued", "running", "done", "dead"} {
			fmt.Fprintf(w, "atlas_jobs{state=%q} %d\n", state, stats.States[state])
		}
		fmt.Fprintf(w, "# TYPE atlas_job_attempts_total counter\natlas_job_attempts_total %d\n", stats.Attempts)
		fmt.Fprintf(w, "# TYPE atlas_workers gauge\natlas_workers{state=\"active\"} %d\n", stats.Workers)
		metrics.write(w)
	})
	m.HandleFunc("GET /metrics", func(w http.ResponseWriter, r *http.Request) {
		stats, err := q.Stats(r.Context())
		if err != nil {
			queueError(w, err)
			return
		}
		reply(w, stats.States, http.StatusOK)
	})
	return metrics.instrument(authenticate(token, m))
}
