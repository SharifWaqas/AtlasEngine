package main

import (
	"strconv"
	"testing"
	"time"
)

func schedulingFixture(groups int, heterogeneous bool) ([]Job, []schedulerWorker) {
	jobs := make([]Job, 0, groups*2)
	workers := make([]schedulerWorker, 0, groups*2)
	for i := 0; i < groups*2; i++ {
		job := Job{
			ID:       strconv.Itoa(i),
			Kind:     "hash",
			Priority: 10,
			MemoryMB: 64,
			Created:  time.Unix(int64(i), 0),
		}
		worker := schedulerWorker{ID: strconv.Itoa(i), Capability: Capability{MemoryMB: 512}}
		if i >= groups {
			job.Kind, job.Priority, job.MemoryMB = "inference", 1, 512
			if heterogeneous {
				worker.Capability = Capability{Kind: "hash", MemoryMB: 128}
			}
		}
		jobs, workers = append(jobs, job), append(workers, worker)
	}
	return jobs, workers
}

func BenchmarkSchedulers(b *testing.B) {
	for _, fixture := range []struct {
		name          string
		heterogeneous bool
	}{{"homogeneous", false}, {"heterogeneous", true}} {
		jobs, workers := schedulingFixture(16, fixture.heterogeneous)
		for _, policy := range []schedulerPolicy{schedulerFIFO, schedulerGreedy, schedulerOptimal} {
			b.Run(fixture.name+"/"+string(policy), func(b *testing.B) {
				b.ReportAllocs()
				for i := 0; i < b.N; i++ {
					planSchedule(jobs, workers, policy)
				}
			})
		}
	}
}

// All jobs are ready at round zero and every assignment completes after
// one round. These measurements describe the fixture, not service latency.
func TestSchedulerComparison(t *testing.T) {
	for _, fixture := range []struct {
		name          string
		heterogeneous bool
		priorityBurst bool
	}{
		{name: "homogeneous"},
		{name: "heterogeneous", heterogeneous: true},
		{name: "priority-burst", priorityBurst: true},
	} {
		for _, policy := range []schedulerPolicy{schedulerFIFO, schedulerGreedy, schedulerOptimal} {
			ready, workers := schedulingFixture(16, fixture.heterogeneous)
			if fixture.priorityBurst {
				workers = workers[:16]
				for i := range ready {
					ready[i].Priority = 1
					if i >= 16 {
						ready[i].Priority = 10
					}
				}
			}
			jobsByID := make(map[string]Job, len(ready))
			for _, job := range ready {
				jobsByID[job.ID] = job
			}
			total := len(ready)
			round, waitSum, firstAssigned, firstPriority := 0, 0, 0, 0
			for len(ready) > 0 {
				pairs := planSchedule(ready, workers, policy)
				if len(pairs) == 0 {
					t.Fatalf("%s/%s stalled with %d jobs", fixture.name, policy, len(ready))
				}
				done := make(map[string]bool, len(pairs))
				for _, pair := range pairs {
					done[pair.JobID] = true
					if round == 0 {
						firstPriority += jobsByID[pair.JobID].Priority
					}
				}
				if round == 0 {
					firstAssigned = len(pairs)
				}
				waitSum += round * len(pairs)
				next := ready[:0]
				for _, job := range ready {
					if !done[job.ID] {
						next = append(next, job)
					}
				}
				ready = next
				round++
			}
			t.Logf("%s/%s assigned_round_1=%d/%d first_priority=%d completion_rounds=%d mean_wait_rounds=%.2f",
				fixture.name, policy, firstAssigned, total, firstPriority, round, float64(waitSum)/float64(total))
			wantRounds := 1
			if fixture.priorityBurst || (fixture.heterogeneous && policy != schedulerOptimal) {
				wantRounds = 2
			}
			if round != wantRounds {
				t.Errorf("%s/%s completed in %d rounds, want %d", fixture.name, policy, round, wantRounds)
			}
			if fixture.priorityBurst {
				wantPriority := 160
				if policy == schedulerFIFO {
					wantPriority = 16
				}
				if firstPriority != wantPriority {
					t.Errorf("%s first-round priority %d, want %d", policy, firstPriority, wantPriority)
				}
			}
		}
	}
}
