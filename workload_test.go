package main

import (
	"encoding/json"

	"path/filepath"
	"testing"
)

func TestInference(t *testing.T) {
	result, e := execute(Job{Kind: "inference", Payload: "[1,2,3]"})
	if e != nil {
		t.Fatal(e)
	}
	var r struct {
		Probability float64
		Class       bool
	}
	if json.Unmarshal([]byte(result), &r) != nil || !r.Class || r.Probability < 0.8 {
		t.Fatal(result)
	}
	if _, e = execute(Job{Kind: "inference", Payload: "[]"}); e == nil {
		t.Fatal("invalid features accepted")
	}
}
func TestResourceRouting(t *testing.T) {
	s, _ := load(filepath.Join(t.TempDir(), "jobs.json"))
	srv := startHTTPTest(t, s.routes())

	c := srv.Client()
	for _, j := range []map[string]any{{"key": "large", "memory_mb": 4096, "priority": 10, "kind": "inference"}, {"key": "small", "memory_mb": 128, "kind": "hash"}} {
		_, status, e := post(c, srv.URL+"/jobs", j)
		if e != nil || status != 201 {
			t.Fatal(status, e)
		}
	}
	b, status, e := post(c, srv.URL+"/claim", Capability{MemoryMB: 256, Kind: "hash"})
	var j Job
	json.Unmarshal(b, &j)
	if e != nil || status != 200 || j.Key != "small" {
		t.Fatal(string(b), status, e)
	}
	b, _, _ = post(c, srv.URL+"/claim", Capability{MemoryMB: 8192, Kind: "inference"})
	json.Unmarshal(b, &j)
	if j.Key != "large" {
		t.Fatal(string(b))
	}
}
