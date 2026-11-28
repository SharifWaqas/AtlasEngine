package main

import (
	"fmt"

	"path/filepath"
	"testing"
)

func BenchmarkSubmit(b *testing.B) {
	s, e := load(filepath.Join(b.TempDir(), "jobs.json"))
	if e != nil {
		b.Fatal(e)
	}
	srv := startHTTPTest(b, s.routes())

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, c, e := post(srv.Client(), srv.URL+"/jobs", map[string]string{"key": fmt.Sprint(i), "payload": "benchmark"})
		if e != nil || c != 201 {
			b.Fatalf("status=%d error=%v", c, e)
		}
	}
}
