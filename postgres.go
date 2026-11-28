package main

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/lib/pq"
)

//go:embed migrations/001_queue.sql
var queueSchema string

//go:embed migrations/002_workers.sql
var workerSchema string

const jobColumns = "id, idempotency_key, payload, kind, memory_mb, state, priority, attempts, lease_token, lease_until, result, available_at, created_at"

type PostgresStore struct {
	db     *sql.DB
	policy schedulerPolicy
}

func NewPostgres(ctx context.Context, dsn string) (*PostgresStore, error) {
	policy, err := parseSchedulerPolicy(os.Getenv("ATLAS_SCHEDULER"))
	if err != nil {
		return nil, err
	}
	connector, err := pq.NewConnector(dsn)
	if err != nil {
		return nil, errors.New("invalid PostgreSQL connection configuration")
	}
	db := sql.OpenDB(connector)
	db.SetMaxOpenConns(16)
	db.SetMaxIdleConns(8)
	store := &PostgresStore{db: db, policy: policy}
	if err := store.migrate(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("initialize PostgreSQL queue: %w", err)
	}
	return store, nil
}

func (s *PostgresStore) migrate(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Concurrent coordinators serialize schema changes, while job claims use row locks.
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(527137021)`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS atlas_schema_migrations (version int PRIMARY KEY)`); err != nil {
		return err
	}
	for index, schema := range []string{queueSchema, workerSchema} {
		version := index + 1
		var applied bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM atlas_schema_migrations WHERE version = $1)`, version).Scan(&applied); err != nil {
			return err
		}
		if applied {
			continue
		}
		if _, err := tx.ExecContext(ctx, schema); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO atlas_schema_migrations (version) VALUES ($1)`, version); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *PostgresStore) Close() error                    { return s.db.Close() }
func (s *PostgresStore) Ready(ctx context.Context) error { return s.db.PingContext(ctx) }

type jobScanner interface{ Scan(...any) error }

func scanJob(row jobScanner) (Job, error) {
	var job Job
	var lease, available sql.NullTime
	err := row.Scan(&job.ID, &job.Key, &job.Payload, &job.Kind, &job.MemoryMB, &job.State, &job.Priority,
		&job.Attempts, &job.Token, &lease, &job.Result, &available, &job.Created)
	job.Lease = lease.Time.UTC()
	job.Available = available.Time.UTC()
	job.Created = job.Created.UTC()
	return job, err
}

func (s *PostgresStore) Submit(ctx context.Context, requested Job) (Job, bool, error) {
	if len(requested.Key) > 1024 || hasNUL(requested.Key, requested.Payload, requested.Kind) {
		return Job{}, false, ErrInvalidText
	}
	job, err := scanJob(s.db.QueryRowContext(ctx, `
		INSERT INTO atlas_jobs (id, idempotency_key, payload, kind, memory_mb, state, priority)
		VALUES ($1, $2, $3, $4, $5, 'queued', $6)
		ON CONFLICT (idempotency_key) DO NOTHING RETURNING `+jobColumns,
		uid(), requested.Key, requested.Payload, requested.Kind, requested.MemoryMB, requested.Priority))
	if !errors.Is(err, sql.ErrNoRows) {
		return job, err == nil, err
	}
	// A fresh statement can see the winning insert after ON CONFLICT waits for it.
	job, err = scanJob(s.db.QueryRowContext(ctx, `SELECT `+jobColumns+` FROM atlas_jobs WHERE idempotency_key = $1`, requested.Key))
	if err != nil {
		return Job{}, false, err
	}
	if !sameSubmission(job, requested) {
		return Job{}, false, ErrConflict
	}
	return job, false, nil
}

func (s *PostgresStore) Get(ctx context.Context, id string) (Job, error) {
	if hasNUL(id) {
		return Job{}, ErrInvalidText
	}
	job, err := scanJob(s.db.QueryRowContext(ctx, `SELECT `+jobColumns+` FROM atlas_jobs WHERE id = $1`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Job{}, ErrNotFound
	}
	return job, err
}

func (s *PostgresStore) Claim(ctx context.Context, capability Capability) (Job, error) {
	if hasNUL(capability.WorkerID, capability.Kind) {
		return Job{}, ErrInvalidText
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Job{}, err
	}
	defer tx.Rollback()
	var decision optimizerDecision
	if capability.WorkerID != "" {
		busy, err := registerAndCheckWorker(ctx, tx, capability)
		if err != nil {
			return Job{}, err
		}
		if busy {
			return Job{}, tx.Commit()
		}
		if s.policy == schedulerOptimal {
			decision, err = optimizeClaim(ctx, tx, capability)
			if err != nil {
				return Job{}, err
			}
			if decision.wait {
				return Job{}, tx.Commit()
			}
		}
	}
	job, err := s.claimOne(ctx, tx, capability, decision)
	if errors.Is(err, sql.ErrNoRows) && decision.jobID != "" {
		// The chosen row can be claimed or locked by a concurrent poll.
		job, err = s.claimOne(ctx, tx, capability, optimizerDecision{})
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return Job{}, err
	}
	if err := tx.Commit(); err != nil {
		return Job{}, err
	}
	return job, nil
}

func registerAndCheckWorker(ctx context.Context, tx *sql.Tx, capability Capability) (bool, error) {
	// This row lock serializes overlapping claim requests with the same worker identity.
	_, err := tx.ExecContext(ctx, `
		INSERT INTO atlas_workers (id, kind, memory_mb, last_seen_at)
		VALUES ($1, $2, $3, clock_timestamp())
		ON CONFLICT (id) DO UPDATE SET kind = $2, memory_mb = $3, last_seen_at = clock_timestamp()
	`, capability.WorkerID, capability.Kind, capability.MemoryMB)
	if err != nil {
		return false, err
	}
	var busy bool
	err = tx.QueryRowContext(ctx, `
		SELECT EXISTS (SELECT 1 FROM atlas_jobs WHERE worker_id = $1 AND state = 'running')
	`, capability.WorkerID).Scan(&busy)
	return busy, err
}

func (s *PostgresStore) claimOne(ctx context.Context, tx *sql.Tx, capability Capability, decision optimizerDecision) (Job, error) {
	order := "priority DESC, created_at, id"
	if s.policy == schedulerFIFO {
		order = "created_at, id"
	}
	return scanJob(tx.QueryRowContext(ctx, `
		UPDATE atlas_jobs
		SET state = 'running', attempts = attempts + 1, lease_token = $3, worker_id = $5,
			lease_until = clock_timestamp() + make_interval(secs => $4)
		WHERE id = (
			SELECT id FROM atlas_jobs
			WHERE state = 'queued' AND (available_at IS NULL OR available_at <= statement_timestamp())
				AND ($1::bigint = 0 OR memory_mb <= $1)
				AND ($2::text = '' OR kind = $2 OR (kind = '' AND $2 = 'hash'))
				AND ($6::text = '' OR id = $6)
				AND (COALESCE(cardinality($7::text[]), 0) = 0 OR id <> ALL($7::text[]))
			ORDER BY `+order+` LIMIT 1 FOR UPDATE SKIP LOCKED
		) RETURNING `+jobColumns, capability.MemoryMB, capability.Kind, uid(), leaseDuration.Seconds(),
		capability.WorkerID, decision.jobID, pq.Array(decision.excludeIDs)))
}

func (s *PostgresStore) ReapExpired(ctx context.Context) (int64, error) {
	result, err := s.db.ExecContext(ctx, `
		UPDATE atlas_jobs
		SET state = CASE WHEN attempts >= 3 THEN 'dead' ELSE 'queued' END,
			available_at = CASE WHEN attempts < 3 THEN lease_until + make_interval(secs => attempts) END,
			lease_token = '', lease_until = NULL
		WHERE id IN (
			SELECT id FROM atlas_jobs WHERE state = 'running' AND lease_until <= statement_timestamp()
			ORDER BY lease_until, id LIMIT 100 FOR UPDATE SKIP LOCKED
		)`)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

func (s *PostgresStore) Finish(ctx context.Context, id string, request FinishRequest) (Job, error) {
	if hasNUL(request.Result) {
		return Job{}, ErrInvalidText
	}
	return s.updateLease(ctx, id, request.Token, `
		UPDATE atlas_jobs SET lease_token = '', lease_until = NULL,
			state = CASE WHEN NOT $3::boolean THEN 'done' WHEN attempts >= 3 THEN 'dead' ELSE 'queued' END,
			result = CASE WHEN $3 THEN result ELSE $4 END,
			available_at = CASE WHEN $3 AND attempts < 3 THEN clock_timestamp() + make_interval(secs => attempts) END
		WHERE id = $1 AND state = 'running' AND lease_token = $2 AND lease_until > clock_timestamp()
		RETURNING `+jobColumns, request.Failed, request.Result)
}

func (s *PostgresStore) Renew(ctx context.Context, id, token string) (Job, error) {
	return s.updateLease(ctx, id, token, `
		UPDATE atlas_jobs SET lease_until = clock_timestamp() + make_interval(secs => $3)
		WHERE id = $1 AND state = 'running' AND lease_token = $2 AND lease_until > clock_timestamp()
		RETURNING `+jobColumns, leaseDuration.Seconds())
}

func (s *PostgresStore) updateLease(ctx context.Context, id, token, query string, args ...any) (Job, error) {
	if hasNUL(id, token) {
		return Job{}, ErrInvalidText
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Job{}, err
	}
	defer tx.Rollback()
	// Check the deadline after acquiring the row lock, including when a concurrent claim held it.
	var lockedID string
	if err := tx.QueryRowContext(ctx, `SELECT id FROM atlas_jobs WHERE id = $1 FOR UPDATE`, id).Scan(&lockedID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Job{}, ErrNotFound
		}
		return Job{}, err
	}
	job, err := scanJob(tx.QueryRowContext(ctx, query, append([]any{lockedID, token}, args...)...))
	if errors.Is(err, sql.ErrNoRows) {
		return Job{}, ErrStaleLease
	}
	if err != nil {
		return Job{}, err
	}
	if err := tx.Commit(); err != nil {
		return Job{}, err
	}
	return job, nil
}

func hasNUL(values ...string) bool {
	for _, value := range values {
		if strings.IndexByte(value, 0) >= 0 {
			return true
		}
	}
	return false
}

func (s *PostgresStore) Stats(ctx context.Context) (QueueStats, error) {
	stats := emptyStats()
	rows, err := s.db.QueryContext(ctx, `SELECT state, count(*), sum(attempts) FROM atlas_jobs GROUP BY state`)
	if err != nil {
		return QueueStats{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var state string
		var count, attempts int
		if err := rows.Scan(&state, &count, &attempts); err != nil {
			return QueueStats{}, err
		}
		stats.States[state] = count
		stats.Attempts += attempts
	}
	if err := rows.Err(); err != nil {
		return QueueStats{}, err
	}
	rows.Close()
	err = s.db.QueryRowContext(ctx, `
		SELECT count(*) FROM (
			SELECT id FROM atlas_workers WHERE last_seen_at > statement_timestamp() - interval '5 seconds'
			UNION
			SELECT worker_id FROM atlas_jobs
			WHERE state = 'running' AND worker_id <> '' AND lease_until > statement_timestamp()
		) AS active_workers
	`).Scan(&stats.Workers)
	return stats, err
}
