package main

import (
	"math/rand"
	"slices"
	"strconv"
	"testing"
	"time"
)

func TestOptimizerReassignsFlexibleWorker(t *testing.T) {
	workers := []schedulerWorker{
		{ID: "medium", Capability: Capability{MemoryMB: 128}},
		{ID: "large", Capability: Capability{MemoryMB: 512}},
	}
	jobs := []Job{
		{ID: "small", MemoryMB: 128, Priority: 10},
		{ID: "large", MemoryMB: 512, Priority: 9},
	}
	want := []scheduledPair{{WorkerID: "medium", JobID: "small"}, {WorkerID: "large", JobID: "large"}}
	if got := planSchedule(jobs, workers, schedulerOptimal); !slices.Equal(got, want) {
		t.Fatalf("optimal = %v, want %v", got, want)
	}

	workers[0] = schedulerWorker{ID: "flexible", Capability: Capability{MemoryMB: 128}}
	workers[1] = schedulerWorker{ID: "hash-only", Capability: Capability{Kind: "hash", MemoryMB: 512}}
	jobs[0].Kind = "hash"
	jobs[1] = Job{ID: "inference", Kind: "inference", MemoryMB: 128, Priority: 9}
	if got := planSchedule(jobs, workers, schedulerGreedy); !slices.Equal(got, []scheduledPair{{WorkerID: "flexible", JobID: "small"}}) {
		t.Fatalf("greedy = %v", got)
	}
	want = []scheduledPair{{WorkerID: "flexible", JobID: "inference"}, {WorkerID: "hash-only", JobID: "small"}}
	if got := planSchedule(jobs, workers, schedulerOptimal); !slices.Equal(got, want) {
		t.Fatalf("optimal = %v, want %v", got, want)
	}
}

func TestOptimizerAugmentsOccupiedWorkers(t *testing.T) {
	workers := []schedulerWorker{
		{ID: "small", Capability: Capability{MemoryMB: 128}},
		{ID: "inference", Capability: Capability{Kind: "inference", MemoryMB: 512}},
	}
	jobs := []Job{
		{ID: "inference", Kind: "inference", MemoryMB: 64, Priority: 10},
		{ID: "large", Kind: "inference", MemoryMB: 512, Priority: 9},
	}
	want := []scheduledPair{{WorkerID: "small", JobID: "inference"}, {WorkerID: "inference", JobID: "large"}}
	if got := planSchedule(jobs, workers, schedulerOptimal); !slices.Equal(got, want) {
		t.Fatalf("optimal = %v, want %v", got, want)
	}
	// With only the single generic slot, priority beats age.
	jobs[0].Created = time.Unix(0, 0)
	jobs[1] = Job{ID: "hash", Kind: "hash", Priority: 9, Created: time.Unix(-100, 0)}
	if got := planSchedule(jobs, workers[:1], schedulerOptimal); len(got) != 1 || got[0].JobID != "inference" {
		t.Fatalf("optimal single slot = %v", got)
	}
	if got := planSchedule(jobs, workers[:1], schedulerFIFO); len(got) != 1 || got[0].JobID != "hash" {
		t.Fatalf("FIFO single slot = %v", got)
	}
}

func TestOptimizerMatchesExhaustiveSearch(t *testing.T) {
	rng := rand.New(rand.NewSource(42))
	kinds := []string{"", "hash", "inference"}
	for trial := 0; trial < 200; trial++ {
		jobCount, workerCount := 1+rng.Intn(7), 1+rng.Intn(5)
		jobs := make([]Job, jobCount)
		for i := range jobs {
			jobs[i] = Job{
				ID:       strconv.Itoa(i),
				Kind:     kinds[rng.Intn(len(kinds))],
				MemoryMB: 64 * rng.Intn(4),
				Priority: rng.Intn(11) - 5,
			}
		}
		workers := make([]schedulerWorker, workerCount)
		for i := range workers {
			workers[i] = schedulerWorker{
				ID: strconv.Itoa(i),
				Capability: Capability{
					Kind:     kinds[rng.Intn(len(kinds))],
					MemoryMB: 64 * rng.Intn(4),
				},
			}
		}

		pairs := planSchedule(jobs, workers, schedulerOptimal)
		assignedJobs, assignedWorkers := map[int]bool{}, map[int]bool{}
		score := 0
		for _, pair := range pairs {
			job, jobErr := strconv.Atoi(pair.JobID)
			worker, workerErr := strconv.Atoi(pair.WorkerID)
			if jobErr != nil || workerErr != nil || job >= jobCount || worker >= workerCount ||
				assignedJobs[job] || assignedWorkers[worker] || !eligible(jobs[job], workers[worker].Capability) {
				t.Fatalf("trial %d has invalid assignment %v", trial, pair)
			}
			assignedJobs[job], assignedWorkers[worker] = true, true
			score += jobs[job].Priority
		}
		count, wantScore := exhaustiveSchedule(jobs, workers, 0)
		if len(pairs) != count || score != wantScore {
			t.Fatalf("trial %d got %d assignments (priority %d), want %d (priority %d)", trial, len(pairs), score, count, wantScore)
		}
	}
}

func exhaustiveSchedule(jobs []Job, workers []schedulerWorker, used uint) (int, int) {
	if len(jobs) == 0 || len(workers) == 0 {
		return 0, 0
	}
	bestCount, bestScore := exhaustiveSchedule(jobs[1:], workers, used)
	for i, worker := range workers {
		flag := uint(1) << i
		if used&flag == 0 && eligible(jobs[0], worker.Capability) {
			count, score := exhaustiveSchedule(jobs[1:], workers, used|flag)
			count++
			score += jobs[0].Priority
			if count > bestCount || (count == bestCount && score > bestScore) {
				bestCount, bestScore = count, score
			}
		}
	}
	return bestCount, bestScore
}
