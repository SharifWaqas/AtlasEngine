CREATE TABLE atlas_workers (
    id text PRIMARY KEY,
    kind text NOT NULL,
    memory_mb bigint NOT NULL CHECK (memory_mb >= 0),
    last_seen_at timestamptz NOT NULL
);
CREATE INDEX atlas_workers_seen_idx ON atlas_workers (last_seen_at);
ALTER TABLE atlas_jobs ADD COLUMN worker_id text NOT NULL DEFAULT '';
CREATE UNIQUE INDEX atlas_jobs_worker_slot_idx ON atlas_jobs (worker_id)
    WHERE state = 'running' AND worker_id <> '';
CREATE INDEX atlas_jobs_fifo_idx ON atlas_jobs (created_at, id) WHERE state = 'queued';
