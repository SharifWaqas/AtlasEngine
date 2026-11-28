# PostgreSQL queue design

AtlasEngine selects PostgreSQL when `DATABASE_URL` is set. Use a dedicated database or schema. Startup applies embedded, versioned migrations in a transaction protected by a transaction-level advisory lock. A coordinator opens up to 16 database connections.

- The unique idempotency key resolves concurrent submissions. Concurrent replays return the committed job and altered inputs return a conflict.
- The claim transaction locks one eligible queued row with `FOR UPDATE SKIP LOCKED` and increments its attempt while issuing a fresh lease token.
- Renewal and completion acquire the row lock, then check the current attempt token and deadline against the database clock.
- The reaper processes expired rows in bounded batches and uses the same locking pattern. A named worker can have only one running attempt, enforced by a partial unique index.
- The planner reads a bounded candidate snapshot and locks only the current requester's chosen job. Its objective describes the snapshot. Request order, time, and concurrent changes affect actual assignments.

See the [architecture and runbook](operations.md) for details and [development status](../DEVELOPMENT_STATUS.md) for verification.
