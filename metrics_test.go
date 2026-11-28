package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrometheusRoutesUseBoundedLabels(t *testing.T) {
	q, err := load(filepath.Join(t.TempDir(), "jobs.json"))
	if err != nil {
		t.Fatal(err)
	}
	h := routes(q)
	for i := 0; i < 3; i++ {
		request := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/jobs/private-id-%d", i), nil)
		h.ServeHTTP(httptest.NewRecorder(), request)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/prometheus", nil))
	body := w.Body.String()
	for _, line := range []string{
		`atlas_http_requests_total{method="GET",route="/jobs/{id}",status="404"} 3`,
		`atlas_http_request_duration_seconds_bucket{method="GET",route="/jobs/{id}",le="+Inf"} 3`,
		`atlas_http_request_duration_seconds_count{method="GET",route="/jobs/{id}"} 3`,
	} {
		if !strings.Contains(body, line) {
			t.Fatalf("missing %q in %s", line, body)
		}
	}
	if strings.Contains(body, "private-id") {
		t.Fatalf("metrics exposed a job id")
	}
}
