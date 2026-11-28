package main

import (
	"cmp"
	"fmt"
	"math/bits"
	"slices"
)

const (
	maxScheduleJobs    = 128
	maxScheduleWorkers = 32
)

type schedulerPolicy string

const (
	schedulerFIFO    schedulerPolicy = "fifo"
	schedulerGreedy  schedulerPolicy = "greedy"
	schedulerOptimal schedulerPolicy = "optimal"
)

func parseSchedulerPolicy(value string) (schedulerPolicy, error) {
	switch policy := schedulerPolicy(value); policy {
	case "":
		return schedulerOptimal, nil
	case schedulerFIFO, schedulerGreedy, schedulerOptimal:
		return policy, nil
	default:
		return "", fmt.Errorf("scheduler must be fifo, greedy, or optimal")
	}
}

type schedulerWorker struct {
	ID         string
	Capability Capability
}

type scheduledPair struct {
	WorkerID string
	JobID    string
}

// planSchedule expects ready jobs and idle workers in poll order. Within the
// bounded snapshot, optimal maximizes assignment count, then total priority.
// Equal-priority jobs are considered oldest first.
func planSchedule(jobs []Job, workers []schedulerWorker, policy schedulerPolicy) []scheduledPair {
	if len(jobs) == 0 || len(workers) == 0 {
		return nil
	}
	workers = workers[:min(len(workers), maxScheduleWorkers)]
	rankedJobs := make([]int, len(jobs))
	for i := range rankedJobs {
		rankedJobs[i] = i
	}
	slices.SortFunc(rankedJobs, func(i, j int) int {
		left, right := jobs[i], jobs[j]
		if policy != schedulerFIFO && left.Priority != right.Priority {
			return cmp.Compare(right.Priority, left.Priority)
		}
		if order := left.Created.Compare(right.Created); order != 0 {
			return order
		}
		return cmp.Compare(left.ID, right.ID)
	})
	rankedJobs = rankedJobs[:min(len(rankedJobs), maxScheduleJobs)]
	if policy != schedulerOptimal || uniformCapabilities(workers) {
		return firstFit(jobs, workers, rankedJobs)
	}

	// Queue order resolves equal costs in the jobs. Trying dedicated and
	// smaller workers first tends to leave flexible workers available.
	workerOrder := make([]int, len(workers))
	for i := range workerOrder {
		workerOrder[i] = i
	}
	slices.SortStableFunc(workerOrder, func(i, j int) int {
		left, right := workers[i].Capability, workers[j].Capability
		if (left.Kind == "") != (right.Kind == "") {
			return cmp.Compare(len(right.Kind), len(left.Kind))
		}
		if (left.MemoryMB == 0) != (right.MemoryMB == 0) {
			return cmp.Compare(right.MemoryMB, left.MemoryMB)
		}
		return cmp.Compare(left.MemoryMB, right.MemoryMB)
	})
	// Each job's bitset records compatibility in preferred worker order.
	edges := make([]uint32, len(rankedJobs))
	for rankedIndex, jobIndex := range rankedJobs {
		for rank, workerIndex := range workerOrder {
			if eligible(jobs[jobIndex], workers[workerIndex].Capability) {
				edges[rankedIndex] |= uint32(1) << rank
			}
		}
	}

	owner := make([]int, len(workers))
	visited := make([]int, len(workers))
	for i := range owner {
		owner[i] = -1
	}
	var augment func(job, visit int) bool
	augment = func(job, visit int) bool {
		for candidates := edges[job]; candidates != 0; candidates &= candidates - 1 {
			worker := workerOrder[bits.TrailingZeros32(candidates)]
			if visited[worker] == visit {
				continue
			}
			visited[worker] = visit
			if owner[worker] == -1 || augment(owner[worker], visit) {
				owner[worker] = job
				return true
			}
		}
		return false
	}
	// Matchable job sets form a transversal matroid. Greedy selection by
	// descending weight, with augmenting paths to preserve feasibility,
	// constructs a maximum-weight basis. Every basis has maximum size.
	count := 0
	for i := range rankedJobs {
		if augment(i, i+1) {
			count++
			if count == len(workers) {
				break
			}
		}
	}

	pairs := make([]scheduledPair, 0, count)
	for worker, job := range owner {
		if job >= 0 {
			pairs = append(pairs, scheduledPair{WorkerID: workers[worker].ID, JobID: jobs[rankedJobs[job]].ID})
		}
	}
	return pairs
}

func uniformCapabilities(workers []schedulerWorker) bool {
	first := workers[0].Capability
	for _, worker := range workers[1:] {
		if worker.Capability.Kind != first.Kind || worker.Capability.MemoryMB != first.MemoryMB {
			return false
		}
	}
	return true
}

func firstFit(jobs []Job, workers []schedulerWorker, rankedJobs []int) []scheduledPair {
	pairs := make([]scheduledPair, 0, min(len(workers), len(rankedJobs)))
	claimed := make([]bool, len(rankedJobs))
	for _, worker := range workers {
		for rank, jobIndex := range rankedJobs {
			if !claimed[rank] && eligible(jobs[jobIndex], worker.Capability) {
				claimed[rank] = true
				pairs = append(pairs, scheduledPair{WorkerID: worker.ID, JobID: jobs[jobIndex].ID})
				break
			}
		}
	}
	return pairs
}
