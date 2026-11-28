# AtlasEngine architecture and operations

## Execution path

```mermaid
flowchart TD
    Client["Job client"] -->|Submit or query| API["Coordinator replicas"]
    API <-->|Transactions| Postgres["Shared PostgreSQL queue"]
    Worker["Independent workers"] -->|Claim, renew, finish| API
    Worker -->|Run one job per process| Models["Hash and CPU inference"]
    Prom["Prometheus"] -->|Scrape| API
    Grafana["Grafana"] -->|Query| Prom
```

The coordinator validates idempotent submission and uses PostgreSQL as the source of truth. Workers pull jobs against an HTTP endpoint and can run independently of coordinator lifetimes. A worker process advertises kind and memory, claims one job, runs it, and reports a result with its lease token. Coordinator replicas share queue state and make no correctness decision from a local cache.

## API

| Request | Body and response |
| --- | --- |
| `POST /jobs` | `key`, `payload`, optional `kind`, `priority`, `memory_mb`. Returns 201 for a new job, 200 for identical replay, 409 for a key conflict |
| `GET /jobs/{id}` | Returns the job or 404. States are `queued`, `running`, `done`, and `dead` |
| `POST /claim` | Optional `kind`, `memory_mb`, `worker_id`. Returns one leased job including its fencing token, or JSON `null` |
| `POST /jobs/{id}/renew` | `token`. Returns 409 when the attempt is stale |
| `POST /jobs/{id}/finish` | `token`, `result`, `failed`. Returns 409 when the attempt is stale |
| `GET /healthz` | Process liveness |
| `GET /readyz` | Queue reachability |
| `GET /prometheus` | Prometheus metrics |
| `GET /metrics` | JSON job states |

With `ATLAS_API_TOKEN` set, send an `Authorization: Bearer <token>` header to job/control routes and the legacy JSON metrics endpoint. Readiness, liveness, and Prometheus remain accessible to infrastructure on the private network. Use TLS at a trusted ingress for clients that connect across trust boundaries. This API is single-tenant.

PostgreSQL job keys are limited to 1,024 bytes. PostgreSQL text fields reject embedded NUL bytes. Queue state metrics scan stored jobs, so monitor scrape latency as history accumulates.

## Durability and fault model

PostgreSQL guarantees one accepted claim per attempt through row locks and `SKIP LOCKED`. Idempotency protects submission through the unique key and input comparison. Completion and renewal require the current token and database clock to show a live lease. Renewal extends the lease while execution and result delivery proceed. A PostgreSQL reaper runs each second and recovers up to 100 expired claims per pass. Failed jobs wait one second after attempt one and two seconds after attempt two. Crash retry delay starts at lease expiration. Exhausted attempts are marked dead. Because writes check tokens after acquiring a row lock, an old worker cannot replace a result when it wakes up after another claim.

Execution is **at least once when retries are needed**. The queue commits at most one successful terminal result. A worker can compute the same job multiple times. The sample workloads have no external side effects. Side-effectful workloads would require idempotent external APIs or an outbox and idempotent consumer.

The database should be backed up and have appropriate durability/availability for the deployment. Restore an intact snapshot as a database operation. JSON mode is compatible with the existing snapshot and immediate retry behavior, and supports one coordinator against that file. Switching storage modes does not copy records automatically.

## Scheduling

Set `ATLAS_SCHEDULER` to `optimal` (default), `greedy`, or `fifo` in the PostgreSQL coordinator. Anonymous claims and uniform fleets use the direct compatible path. For a snapshot of up to 128 eligible ready jobs and 32 worker slots, the optimizer uses augmenting paths on a job/worker bipartite graph. Edges require compatible declared kind and memory. It maximizes assignments first, then total priority with age and stable IDs as deterministic tie-breaks. A coordinator claims only the requester's assignment, with a transactional row lock. Worker IDs are independent per process, and a named worker has at most one running attempt. Overlapping polls and new arrivals can change the next snapshot. Unreachable workers age out of planner consideration after two seconds. Resource declarations are placement hints. Container sizing and memory enforcement are separate deployment concerns.

## Troubleshooting

| Symptom | Check |
| --- | --- |
| Jobs stay queued | Worker logs, capabilities, `available`, and API reachability. A job lacking an eligible worker stays queued |
| Jobs become dead | Worker errors and attempt count. Submit fixed input under a new key |
| Readiness is 503 | PostgreSQL network, credentials, connection pool and health |
| Coordinator restart interrupts control calls | Retry submissions with identical keys. Workers tolerate transport failures under their lease deadline |
| Dashboard is empty | Prometheus target health and Grafana data source configuration |
| Poll traffic grows with fleet size | Worker logs and request latency. Capacity planning should include idle poll and renewal load |

The lease is five seconds. Workers try to renew every quarter lease and bound execution and result delivery to a 30-second attempt. Each supplied workload has bounded computation. Worker heartbeats, retry timing, and the in-process work deadlines are tuned for short deterministic jobs. For prolonged production tasks, load-test the chosen concurrency, workload timeout, memory limits, and database pool. The queue has no automatic history retention or worker registry cleanup. Arrange archival and idempotency retention before deploying at sustained high volume.

[PostgreSQL row locking](https://www.postgresql.org/docs/current/sql-select.html) · [Prometheus exposition format](https://prometheus.io/docs/instrumenting/exposition_formats/)
