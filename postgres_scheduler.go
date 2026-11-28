package main

import (
	"cmp"
	"context"
	"database/sql"
	"slices"

	"github.com/lib/pq"
)

// Only peers that polled recently are considered potential idle slots.
// The requested worker has already registered in the claim transaction.
const optimizerPresenceSeconds = 2.0

type optimizerDecision struct {
	jobID      string
	excludeIDs []string
	wait       bool
}

func optimizeClaim(ctx context.Context, tx *sql.Tx, requester Capability) (optimizerDecision, error) {
	workers, err := optimizerWorkers(ctx, tx, requester)
	if err != nil {
		return optimizerDecision{}, err
	}
	if uniformCapabilities(workers) {
		return optimizerDecision{}, nil
	}
	jobs, err := optimizerJobs(ctx, tx, workers)
	if err != nil {
		return optimizerDecision{}, err
	}
	for _, pair := range planSchedule(jobs, workers, schedulerOptimal) {
		if pair.WorkerID == requester.WorkerID {
			return optimizerDecision{jobID: pair.JobID}, nil
		}
	}
	if len(jobs) < maxScheduleJobs {
		return optimizerDecision{wait: true}, nil
	}
	// The window was full. A worker with no planned edge may still
	// claim a job outside the snapshot without preempting a peer.
	exclude := make([]string, len(jobs))
	for i, job := range jobs {
		exclude[i] = job.ID
	}
	return optimizerDecision{excludeIDs: exclude}, nil
}

func optimizerWorkers(ctx context.Context, tx *sql.Tx, requester Capability) ([]schedulerWorker, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT w.id, w.kind, w.memory_mb
		FROM atlas_workers w
		WHERE w.id <> $1 AND w.last_seen_at > statement_timestamp() - make_interval(secs => $2)
			AND NOT EXISTS (
				SELECT 1 FROM atlas_jobs j
				WHERE j.state = 'running' AND j.worker_id = w.id AND j.lease_until > statement_timestamp()
			)
		ORDER BY w.last_seen_at DESC, w.id LIMIT $3`,
		requester.WorkerID, optimizerPresenceSeconds, maxScheduleWorkers-1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	workers := []schedulerWorker{{ID: requester.WorkerID, Capability: requester}}
	for rows.Next() {
		var worker schedulerWorker
		if err := rows.Scan(&worker.ID, &worker.Capability.Kind, &worker.Capability.MemoryMB); err != nil {
			return nil, err
		}
		workers = append(workers, worker)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	slices.SortFunc(workers, func(a, b schedulerWorker) int { return cmp.Compare(a.ID, b.ID) })
	return workers, nil
}

func optimizerJobs(ctx context.Context, tx *sql.Tx, workers []schedulerWorker) ([]Job, error) {
	kinds := make([]string, len(workers))
	memory := make([]int64, len(workers))
	for i, worker := range workers {
		kinds[i], memory[i] = worker.Capability.Kind, int64(worker.Capability.MemoryMB)
	}
	rows, err := tx.QueryContext(ctx, `
		SELECT j.id, j.kind, j.memory_mb, j.priority, j.created_at FROM atlas_jobs j
		WHERE j.state = 'queued' AND (j.available_at IS NULL OR j.available_at <= statement_timestamp())
			AND EXISTS (
				SELECT 1 FROM unnest($1::text[], $2::bigint[]) AS slot(kind, memory_mb)
				WHERE (slot.memory_mb = 0 OR j.memory_mb <= slot.memory_mb)
					AND (slot.kind = '' OR j.kind = slot.kind OR (j.kind = '' AND slot.kind = 'hash'))
			)
		ORDER BY j.priority DESC, j.created_at, j.id LIMIT $3`,
		pq.Array(kinds), pq.Array(memory), maxScheduleJobs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	jobs := make([]Job, 0)
	for rows.Next() {
		var job Job
		if err := rows.Scan(&job.ID, &job.Kind, &job.MemoryMB, &job.Priority, &job.Created); err != nil {
			return nil, err
		}
		jobs = append(jobs, job)
	}
	return jobs, rows.Err()
}
