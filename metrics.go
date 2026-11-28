package main

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

var latencyBuckets = [...]float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10}

type routeKey struct{ method, route string }
type statusKey struct {
	routeKey
	status int
}

type routeLatency struct {
	count   uint64
	sum     float64
	buckets [len(latencyBuckets)]uint64
}

type httpMetrics struct {
	sync.Mutex
	requests map[statusKey]uint64
	latency  map[routeKey]routeLatency
}

func newHTTPMetrics() *httpMetrics {
	return &httpMetrics{
		requests: make(map[statusKey]uint64),
		latency:  make(map[routeKey]routeLatency),
	}
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (m *httpMetrics) instrument(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/prometheus" {
			next.ServeHTTP(w, r)
			return
		}
		start := time.Now()
		status := &statusWriter{ResponseWriter: w}
		next.ServeHTTP(status, r)
		if status.status == 0 {
			status.status = http.StatusOK
		}
		method := r.Method
		switch method {
		case "GET", "POST", "HEAD":
		default:
			method = "other"
		}
		_, route, _ := strings.Cut(r.Pattern, " ")
		if route == "" {
			route = "unmatched"
		}
		m.observe(routeKey{method, route}, status.status, time.Since(start).Seconds())
	})
}

func (m *httpMetrics) observe(key routeKey, status int, seconds float64) {
	m.Lock()
	defer m.Unlock()
	m.requests[statusKey{key, status}]++
	series := m.latency[key]
	series.count++
	series.sum += seconds
	for i, upper := range latencyBuckets {
		if seconds <= upper {
			series.buckets[i]++
		}
	}
	m.latency[key] = series
}

func (m *httpMetrics) write(w io.Writer) {
	var counts, histograms strings.Builder
	m.Lock()
	for key, count := range m.requests {
		fmt.Fprintf(&counts, "atlas_http_requests_total{method=%q,route=%q,status=%q} %d\n", key.method, key.route, fmt.Sprint(key.status), count)
	}
	for key, series := range m.latency {
		for i, upper := range latencyBuckets {
			fmt.Fprintf(&histograms, "atlas_http_request_duration_seconds_bucket{method=%q,route=%q,le=%q} %d\n", key.method, key.route, fmt.Sprint(upper), series.buckets[i])
		}
		fmt.Fprintf(&histograms, "atlas_http_request_duration_seconds_bucket{method=%q,route=%q,le=\"+Inf\"} %d\n", key.method, key.route, series.count)
		fmt.Fprintf(&histograms, "atlas_http_request_duration_seconds_count{method=%q,route=%q} %d\n", key.method, key.route, series.count)
		fmt.Fprintf(&histograms, "atlas_http_request_duration_seconds_sum{method=%q,route=%q} %g\n", key.method, key.route, series.sum)
	}
	m.Unlock()
	fmt.Fprintln(w, "# TYPE atlas_http_requests_total counter")
	fmt.Fprint(w, counts.String())
	fmt.Fprintln(w, "# TYPE atlas_http_request_duration_seconds histogram")
	fmt.Fprint(w, histograms.String())
}
