package main

import (
	"bytes"

	"crypto/rand"
	"encoding/hex"
	"encoding/json"

	"io"

	"maps"
	"net/http"
	"os"
	"path/filepath"

	"sync"
	"time"
)

type Job struct {
	Kind      string    `json:"kind,omitempty"`
	MemoryMB  int       `json:"memory_mb,omitempty"`
	ID        string    `json:"id"`
	Key       string    `json:"key"`
	Payload   string    `json:"payload"`
	State     string    `json:"state"`
	Priority  int       `json:"priority"`
	Attempts  int       `json:"attempts"`
	Token     string    `json:"token,omitempty"`
	Lease     time.Time `json:"lease"`
	Result    string    `json:"result,omitempty"`
	Available time.Time `json:"available"`
	Created   time.Time `json:"created"`
}
type Store struct {
	mu   sync.Mutex
	path string
	jobs map[string]Job
}

func uid() string {
	b := make([]byte, 16)
	if _, e := rand.Read(b); e != nil {
		panic(e)
	}
	return hex.EncodeToString(b)
}
func load(path string) (*Store, error) {
	s := &Store{path: path, jobs: map[string]Job{}}
	b, e := os.ReadFile(path)
	if os.IsNotExist(e) {
		return s, nil
	}
	if e != nil {
		return nil, e
	}
	e = json.Unmarshal(b, &s.jobs)
	return s, e
}

// Transactions copy the current state, then publish only after durable file replacement.
func (s *Store) tx(f func(map[string]Job) (any, int)) (any, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := make(map[string]Job, len(s.jobs))
	for k, v := range s.jobs {
		next[k] = v
	}
	v, status := f(next)
	if status >= 400 {
		return v, status
	}
	if maps.Equal(next, s.jobs) {
		return v, status
	}
	b, e := json.Marshal(next)
	if e != nil {
		return "encode failed", 500
	}
	tmp, e := os.CreateTemp(filepath.Dir(s.path), "atlas-*")
	if e != nil {
		return "storage failed", 500
	}
	name := tmp.Name()
	defer os.Remove(name)
	_, e = tmp.Write(b)
	if e == nil {
		e = tmp.Sync()
	}
	ce := tmp.Close()
	if e == nil {
		e = ce
	}
	if e == nil {
		e = os.Rename(name, s.path)
	}
	if e != nil {
		return "storage failed", 500
	}
	s.jobs = next
	return v, status
}
func post(client *http.Client, url string, body any) ([]byte, int, error) {
	b, _ := json.Marshal(body)
	r, e := client.Post(url, "application/json", bytes.NewReader(b))
	if e != nil {
		return nil, 0, e
	}
	defer r.Body.Close()
	out, e := io.ReadAll(r.Body)
	return out, r.StatusCode, e
}
