package main

import (
	"context"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestAuthenticationAndLeasePrivacy(t *testing.T) {
	q, err := load(filepath.Join(t.TempDir(), "jobs.json"))
	if err != nil {
		t.Fatal(err)
	}
	h := authenticatedRoutes(q, "demo-secret")
	call := func(method, path, token, body string, status int) string {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s returned %d, want %d: %s", method, path, w.Code, status, w.Body)
		}
		return w.Body.String()
	}
	call("GET", "/readyz", "", "", 200)
	call("POST", "/jobs", "", `{"key":"private"}`, 401)
	call("GET", "/metrics", "wrong", "", 401)
	job, _, err := q.Submit(context.Background(), Job{Key: "private"})
	if err != nil {
		t.Fatal(err)
	}
	claim := call("POST", "/claim", "demo-secret", "{}", 200)
	if !strings.Contains(claim, `"token":`) {
		t.Fatal("claim must return a fencing token")
	}
	for _, reply := range []string{
		call("GET", "/jobs/"+job.ID, "demo-secret", "", 200),
		call("POST", "/jobs", "demo-secret", `{"key":"private"}`, 200),
	} {
		if strings.Contains(reply, `"token":`) {
			t.Fatal("job lookup disclosed a fencing token")
		}
	}
}
