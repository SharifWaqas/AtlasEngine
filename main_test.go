package main

import (
	"encoding/json"
	"net/http"

	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestLifecycle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "jobs.json")
	s, _ := load(path)
	srv := startHTTPTest(t, s.routes())

	client := srv.Client()
	call := func(route string, body any, want int) Job {
		t.Helper()
		b, c, e := post(client, srv.URL+route, body)
		if e != nil || c != want {
			t.Fatalf("%s: status=%d error=%v body=%s", route, c, e, b)
		}
		var j Job
		json.Unmarshal(b, &j)
		return j
	}
	low := call("/jobs", map[string]any{"key": "low", "payload": "test"}, 201)
	high := call("/jobs", map[string]any{"key": "high", "priority": 5}, 201)
	if call("/jobs", map[string]any{"key": "low", "payload": "test"}, 200).ID != low.ID {
		t.Fatal("duplicate ID")
	}
	call("/jobs", map[string]any{"key": "low", "payload": "different"}, 409)
	first := call("/claim", nil, 200)
	if first.ID != high.ID {
		t.Fatal("priority ignored")
	}
	s.mu.Lock()
	x := s.jobs[first.ID]
	x.Lease = time.Now().Add(-time.Second)
	s.jobs[x.ID] = x
	s.mu.Unlock()
	second := call("/claim", nil, 200)
	if second.ID != first.ID || second.Token == first.Token || second.Attempts != 2 {
		t.Fatal("recovery failed")
	}
	call("/jobs/"+first.ID+"/finish", map[string]any{"token": first.Token}, 409)
	call("/jobs/"+second.ID+"/finish", map[string]any{"token": second.Token, "result": "ok"}, 200)
	call("/jobs/"+second.ID+"/finish", map[string]any{"token": second.Token}, 409)
	for i := 0; i < 3; i++ {
		j := call("/claim", nil, 200)
		if j.ID != low.ID {
			t.Fatal("wrong job")
		}
		call("/jobs/"+j.ID+"/finish", map[string]any{"token": j.Token, "failed": true}, 200)
	}
	restored, e := load(path)
	if e != nil || restored.jobs[low.ID].State != "dead" || restored.jobs[high.ID].Result != "ok" {
		t.Fatal("persistence failed", e)
	}
}
func TestConcurrentClaim(t *testing.T) {
	s, _ := load(filepath.Join(t.TempDir(), "jobs.json"))
	srv := startHTTPTest(t, s.routes())

	post(srv.Client(), srv.URL+"/jobs", map[string]string{"key": "one"})
	var wg sync.WaitGroup
	ids := make(chan string, 20)
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			b, c, e := post(srv.Client(), srv.URL+"/claim", nil)
			if e != nil || c != http.StatusOK {
				t.Error("claim failed")
				return
			}
			var j Job
			json.Unmarshal(b, &j)
			if j.ID != "" {
				ids <- j.ID
			}
		}()
	}
	wg.Wait()
	close(ids)
	if len(ids) != 1 {
		t.Fatalf("expected one claim, got %d", len(ids))
	}
}

func TestRenewAndMetrics(t *testing.T) {
	s, _ := load(filepath.Join(t.TempDir(), "jobs.json"))
	srv := startHTTPTest(t, s.routes())

	post(srv.Client(), srv.URL+"/jobs", map[string]string{"key": "renew"})
	b, _, _ := post(srv.Client(), srv.URL+"/claim", nil)
	var j Job
	json.Unmarshal(b, &j)
	time.Sleep(10 * time.Millisecond)
	b, c, _ := post(srv.Client(), srv.URL+"/jobs/"+j.ID+"/renew", map[string]string{"token": j.Token})
	var renewed Job
	json.Unmarshal(b, &renewed)
	if c != 200 || !renewed.Lease.After(j.Lease) {
		t.Fatal("renewal failed")
	}
	_, c, _ = post(srv.Client(), srv.URL+"/jobs/"+j.ID+"/renew", map[string]string{"token": "wrong"})
	if c != 409 {
		t.Fatal("invalid token accepted")
	}
	for _, route := range []string{"/healthz", "/prometheus"} {
		r, e := srv.Client().Get(srv.URL + route)
		if e != nil {
			t.Fatal(e)
		}
		r.Body.Close()
		if r.StatusCode != 200 {
			t.Fatal(route)
		}
	}
}
