CREATE TABLE atlas_jobs (
    id text PRIMARY KEY,
    idempotency_key text NOT NULL UNIQUE,
    payload text NOT NULL,
    kind text NOT NULL,
    memory_mb bigint NOT NULL CHECK (memory_mb >= 0),
    state text NOT NULL CHECK (state IN ('queued', 'running', 'done', 'dead')),
    priority bigint NOT NULL,
    attempts integer NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    lease_token text NOT NULL DEFAULT '',
    lease_until timestamptz,
    result text NOT NULL DEFAULT '',
    available_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CHECK ((state = 'running') = (lease_token <> '')),
    CHECK (state <> 'running' OR lease_until IS NOT NULL)
);

CREATE INDEX atlas_jobs_queued_idx
    ON atlas_jobs (priority DESC, created_at, id) WHERE state = 'queued';
CREATE INDEX atlas_jobs_leases_idx
    ON atlas_jobs (lease_until, id) WHERE state = 'running';
