package main

import (
	"context"
	"errors"
	"time"
)

var errFileStorage = errors.New("write JSON queue")

func (s *Store) Submit(_ context.Context, input Job) (Job, bool, error) {
	v, status := s.tx(func(jobs map[string]Job) (any, int) {
		for _, job := range jobs {
			if job.Key == input.Key {
				if !sameSubmission(job, input) {
					return Job{}, 409
				}
				return job, 200
			}
		}
		input.ID = uid()
		input.State = "queued"
		input.Created = time.Now()
		jobs[input.ID] = input
		return input, 201
	})
	job, err := fileJob(v, status)
	if status == 409 {
		err = ErrConflict
	}
	return job, status == 201, err
}

func (s *Store) Get(_ context.Context, id string) (Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	job, ok := s.jobs[id]
	if !ok {
		return Job{}, ErrNotFound
	}
	return job, nil
}

func (s *Store) Claim(_ context.Context, capability Capability) (Job, error) {
	v, status := s.tx(func(jobs map[string]Job) (any, int) {
		now := time.Now()
		var best Job
		for id, job := range jobs {
			if job.State == "running" && !now.Before(job.Lease) {
				requeueFileJob(&job)
				jobs[id] = job
			}
			if job.State == "queued" && eligible(job, capability) && !now.Before(job.Available) &&
				(best.ID == "" || priorityBefore(job, best)) {
				best = job
			}
		}
		if best.ID == "" {
			return best, 200
		}
		best.State = "running"
		best.Attempts++
		best.Token = uid()
		best.Lease = now.Add(leaseDuration)
		jobs[best.ID] = best
		return best, 200
	})
	return fileJob(v, status)
}

func requeueFileJob(job *Job) {
	job.Token = ""
	job.State = "queued"
	if job.Attempts >= 3 {
		job.State = "dead"
	}
}

func (s *Store) leasedMutation(id, token string, change func(*Job, time.Time)) (Job, error) {
	v, status := s.tx(func(jobs map[string]Job) (any, int) {
		job, ok := jobs[id]
		if !ok {
			return Job{}, 404
		}
		now := time.Now()
		if job.State != "running" || job.Token != token || !now.Before(job.Lease) {
			return Job{}, 409
		}
		change(&job, now)
		jobs[id] = job
		return job, 200
	})
	return fileJob(v, status)
}

func (s *Store) Finish(_ context.Context, id string, in FinishRequest) (Job, error) {
	return s.leasedMutation(id, in.Token, func(job *Job, now time.Time) {
		if in.Failed {
			requeueFileJob(job)
			if job.State == "queued" {
				job.Available = now
			}
			return
		}
		job.Token = ""
		job.State = "done"
		job.Result = in.Result
	})
}

func (s *Store) Renew(_ context.Context, id, token string) (Job, error) {
	return s.leasedMutation(id, token, func(job *Job, now time.Time) {
		job.Lease = now.Add(leaseDuration)
	})
}

func (s *Store) Stats(context.Context) (QueueStats, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	stats := emptyStats()
	for _, job := range s.jobs {
		stats.States[job.State]++
		stats.Attempts += job.Attempts
	}
	return stats, nil
}

func (s *Store) Ready(context.Context) error { return nil }

func fileJob(v any, status int) (Job, error) {
	switch status {
	case 404:
		return Job{}, ErrNotFound
	case 409:
		return Job{}, ErrStaleLease
	}
	if status >= 500 {
		return Job{}, errFileStorage
	}
	return v.(Job), nil
}
