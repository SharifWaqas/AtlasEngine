package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type config struct {
	baseURL                                       string
	apiToken                                      string
	jobs, concurrency, inferencePercent, memoryMB int
	timeout, pollInterval                         time.Duration
}

type job struct {
	ID       string `json:"id"`
	State    string `json:"state"`
	Result   string `json:"result"`
	Attempts int    `json:"attempts"`
}

type jobRequest struct {
	Key      string `json:"key"`
	Payload  string `json:"payload"`
	Kind     string `json:"kind"`
	MemoryMB int    `json:"memory_mb"`
	Priority int    `json:"priority"`
}

type outcome struct {
	state    string
	latency  time.Duration
	attempts int
	err      error
}

type report struct {
	Requested               int     `json:"requested"`
	Completed               int     `json:"completed"`
	Dead                    int     `json:"dead"`
	TimedOut                int     `json:"timed_out"`
	Errors                  int     `json:"errors"`
	ObservedAttempts        int     `json:"observed_terminal_attempts"`
	ElapsedSeconds          float64 `json:"elapsed_seconds"`
	SuccessfulJobsPerSecond float64 `json:"successful_jobs_per_second"`
	P50Milliseconds         float64 `json:"p50_ms"`
	P95Milliseconds         float64 `json:"p95_ms"`
	P99Milliseconds         float64 `json:"p99_ms"`
}

func main() {
	var cfg config
	cfg.apiToken = os.Getenv("ATLAS_API_TOKEN")
	flag.StringVar(&cfg.baseURL, "url", "http://127.0.0.1:8080", "coordinator base URL")
	flag.IntVar(&cfg.jobs, "jobs", 100, "number of jobs")
	flag.IntVar(&cfg.concurrency, "concurrency", 16, "maximum concurrent jobs")
	flag.IntVar(&cfg.inferencePercent, "inference-percent", 30, "percentage of jobs using inference")
	flag.IntVar(&cfg.memoryMB, "memory-mb", 128, "declared memory per job")
	flag.DurationVar(&cfg.timeout, "timeout", 45*time.Second, "deadline for entire run")
	flag.DurationVar(&cfg.pollInterval, "poll", 100*time.Millisecond, "poll interval per job")
	flag.Parse()

	if err := cfg.validate(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	var nonce [8]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConnsPerHost = cfg.concurrency
	client := &http.Client{
		Timeout: 4 * time.Second, Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	summary := run(cfg, client, hex.EncodeToString(nonce[:]), os.Stderr)
	transport.CloseIdleConnections()
	if err := json.NewEncoder(os.Stdout).Encode(summary); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if summary.Completed != summary.Requested {
		os.Exit(1)
	}
}

func (cfg config) validate() error {
	target, err := url.Parse(cfg.baseURL)
	if err != nil || (target.Scheme != "http" && target.Scheme != "https") || target.Host == "" || target.RawQuery != "" || target.Fragment != "" {
		return errors.New("url must be an HTTP(S) coordinator base URL")
	}
	if cfg.jobs < 1 || cfg.concurrency < 1 || cfg.concurrency > cfg.jobs || cfg.concurrency > 1000 {
		return errors.New("require 1 <= concurrency <= jobs and concurrency <= 1000")
	}
	if cfg.inferencePercent < 0 || cfg.inferencePercent > 100 || cfg.memoryMB < 0 || cfg.timeout <= 0 || cfg.pollInterval <= 0 {
		return errors.New("require inference-percent between 0 and 100, nonnegative memory, and positive timeout and poll")
	}
	return nil
}

func run(cfg config, client *http.Client, runID string, errorOutput io.Writer) report {
	cfg.baseURL = strings.TrimRight(cfg.baseURL, "/")
	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), cfg.timeout)
	defer cancel()
	results := make(chan outcome, cfg.concurrency)
	var next atomic.Int64
	var workers sync.WaitGroup
	for range cfg.concurrency {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for {
				index := int(next.Add(1) - 1)
				if index >= cfg.jobs || ctx.Err() != nil {
					return
				}
				results <- trackJob(ctx, client, cfg, runID, index)
			}
		}()
	}
	go func() {
		workers.Wait()
		close(results)
	}()

	summary := report{Requested: cfg.jobs}
	var latencies []time.Duration
	for result := range results {
		summary.ObservedAttempts += result.attempts
		switch result.state {
		case "done":
			summary.Completed++
			latencies = append(latencies, result.latency)
		case "dead":
			summary.Dead++
		case "timeout":
			// Include launched and unlaunched work in the deadline count below.
		default:
			summary.Errors++
			if summary.Errors <= 5 {
				fmt.Fprintln(errorOutput, result.err)
			}
		}
	}
	summary.TimedOut = cfg.jobs - summary.Completed - summary.Dead - summary.Errors
	summary.ElapsedSeconds = time.Since(start).Seconds()
	summary.SuccessfulJobsPerSecond = float64(summary.Completed) / summary.ElapsedSeconds
	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	summary.P50Milliseconds = percentile(latencies, 50)
	summary.P95Milliseconds = percentile(latencies, 95)
	summary.P99Milliseconds = percentile(latencies, 99)
	return summary
}

func percentile(sorted []time.Duration, percent int) float64 {
	if len(sorted) == 0 {
		return 0
	}
	index := (len(sorted)*percent+99)/100 - 1
	return float64(sorted[index]) / float64(time.Millisecond)
}

func trackJob(ctx context.Context, client *http.Client, cfg config, runID string, index int) outcome {
	start := time.Now()
	key := "load-" + runID + "-" + strconv.Itoa(index)
	input := jobRequest{Key: key, Payload: key, Kind: "hash", MemoryMB: cfg.memoryMB, Priority: index % 5}
	if index%100*37%100 < cfg.inferencePercent {
		input.Kind = "inference"
		input.Payload = "[1,2,3]"
	}
	var submitted job
	for {
		status, retry, err := request(ctx, client, http.MethodPost, cfg.baseURL+"/jobs", cfg.apiToken, &input, &submitted)
		if err == nil && (status == http.StatusCreated || status == http.StatusOK) && submitted.ID != "" {
			break
		}
		if ctx.Err() != nil {
			return outcome{state: "timeout"}
		}
		if !retry {
			return outcome{err: fmt.Errorf("%s submission returned HTTP %d: %v", key, status, err)}
		}
		if !wait(ctx, cfg.pollInterval) {
			return outcome{state: "timeout"}
		}
	}
	for {
		var observed job
		status, retry, err := request(ctx, client, http.MethodGet, cfg.baseURL+"/jobs/"+url.PathEscape(submitted.ID), cfg.apiToken, nil, &observed)
		if ctx.Err() != nil {
			return outcome{state: "timeout"}
		}
		if err == nil && status == http.StatusOK {
			switch observed.State {
			case "done":
				if err := validateResult(input, observed.Result); err != nil {
					return outcome{attempts: observed.Attempts, err: fmt.Errorf("%s: %w", key, err)}
				}
				return outcome{state: "done", attempts: observed.Attempts, latency: time.Since(start)}
			case "dead":
				return outcome{state: "dead", attempts: observed.Attempts}
			case "queued", "running":
			default:
				return outcome{err: fmt.Errorf("%s: unknown state %q", key, observed.State)}
			}
		} else if !retry {
			return outcome{err: fmt.Errorf("%s poll returned HTTP %d: %v", key, status, err)}
		}
		if !wait(ctx, cfg.pollInterval) {
			return outcome{state: "timeout"}
		}
	}
}

func request(ctx context.Context, client *http.Client, method, target, token string, body *jobRequest, output *job) (int, bool, error) {
	var payload io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return 0, false, err
		}
		payload = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, payload)
	if err != nil {
		return 0, false, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := client.Do(req)
	if err != nil {
		return 0, true, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusCreated {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
		return res.StatusCode, res.StatusCode >= 500 || res.StatusCode == http.StatusTooManyRequests, nil
	}
	err = json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(output)
	return res.StatusCode, false, err
}

func validateResult(input jobRequest, result string) error {
	if input.Kind == "hash" {
		sum := sha256.Sum256([]byte(input.Payload))
		if result != hex.EncodeToString(sum[:]) {
			return errors.New("unexpected hash")
		}
		return nil
	}
	var output struct {
		Probability *float64 `json:"probability"`
		Class       *bool    `json:"class"`
	}
	if err := json.Unmarshal([]byte(result), &output); err != nil || output.Probability == nil ||
		output.Class == nil || *output.Probability < 0 || *output.Probability > 1 || *output.Class != (*output.Probability >= 0.5) {
		return errors.New("invalid inference prediction")
	}
	return nil
}

func wait(ctx context.Context, interval time.Duration) bool {
	timer := time.NewTimer(interval)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
