# AtlasEngine development status

Updated November 27, 2026.

## Milestones

| # | Area | Implementation and verification |
| --- | --- | --- |
| 1 | Persistent queue | PostgreSQL migrations, unique submission keys, and transactional claims implemented. Standalone SQL smoke and networked PostgreSQL integration tests passed. |
| 2 | Distributed workers | Independent, cancellable workers advertise capabilities and process one leased job at a time. Worker lifecycle test passed against the HTTP handlers. |
| 3 | Fault tolerance | Fenced completion, renewal heartbeats, bounded delivery retries, delayed PostgreSQL job retries, and lease reaping implemented. Heartbeat tests and standalone SQL smoke passed. |
| 4 | Resource scheduling | Bounded bipartite matching integrated into PostgreSQL claims. The planner matched exhaustive search across 200 seeded cases, and the live placement test passed. |
| 5 | Comparative benchmark | FIFO, greedy, and optimal simulation and CPU benchmarks executed. See [benchmarks](docs/benchmarks.md). |
| 6 | Inference | Legacy classifier and versioned batched Iris CPU inference implemented. The model refit and workload tests passed. Held-out result was 29/30. |
| 7 | Monitoring | Prometheus queue and worker metrics, HTTP latency/request metrics, alerts, and provisioned Grafana dashboard. HTTP instrumentation and live monitoring smoke checks passed. |
| 8 | Docker Compose | PostgreSQL, coordinator, scalable workers, Prometheus, and Grafana started successfully in the isolated release stack. |
| 9 | CI/CD | GitHub Actions defines race and PostgreSQL tests, Compose smoke and load checks, CloudFormation lint, and gated AWS deploy. No remote workflow run was observed. |
| 10 | AWS | CloudFormation configures private ECS/Fargate services, service discovery, ECR and logs. Deployment inputs include existing VPC, PostgreSQL and secrets. No AWS resources were deployed. |
| 11 | Load and chaos | The live worker crash recovery and stale completion fencing checks passed. The live load test completed all 100 jobs. See [benchmarks](docs/benchmarks.md#end-to-end-measurement). |
| 12 | Documentation | README, architecture, operations, benchmarks, model card, and AWS bootstrap instructions are in the project. |

## Decisions

- Retain the original JSON mode and tests for single-coordinator local use. Select PostgreSQL through `DATABASE_URL`. Queue modes have independent storage.
- Keep the runtime in Go. The pinned, vendored lib/pq driver builds offline. Its module and go.mod hashes match published checksums.
- Commit at most one terminal successful result. A job may run more than once following lease loss. Bundled workloads are deterministic and side-effect free.
- Use database time for authoritative lease checks, one active job per named worker, and snapshot-limited matching. Polling order and concurrent changes can affect live placement.
- Default to loopback listeners for local development. AWS uses private networking and secret injection. No deployment was initiated.

## Recorded checks

- `go test -race -count=1 -v ./...` and `go vet ./...` passed on Windows with Go 1.27.2. Offline tests used an in-process HTTP transport because the sandbox rejects loopback client connections. Tests requiring PostgreSQL and the process chaos test were explicitly skipped here.
- A fresh PostgreSQL 18.3 standalone backend applied both migrations and exercised submission deduplication, worker registration, optimizer candidate retrieval, active-worker count, claim, renewal, lease recovery, and rejection of a stale completion. The persisted job reached `done` with the result from attempt two. Concurrent database sessions and the Go-driver path require the integration suite.
- `docker compose config -q` passed, the smoke test script passed syntax validation, and the staged Grafana/infra configuration parsed. The Docker engine was unavailable.
- Release review fixed Compose scheduler selection and PostgreSQL TCP readiness. The release-check script runs Go, Prometheus, PostgreSQL integration, crash recovery, Grafana, and load checks in a disposable Compose project. Its offline race and vet checks passed, and the generated Compose configuration validated with ephemeral ports.
- Windows amd64 executables and a Linux amd64 coordinator build compiled with CGO disabled. The Windows executables are included in the release archive.
- On November 27, `python scripts/release_check.py --compose` passed on Windows with Docker Desktop. The isolated stack passed Prometheus configuration validation, PostgreSQL integration, worker crash recovery, the Compose smoke test, and the 100-job load test. Compose then removed the temporary stack.

## Remaining verification

Obtain a GitHub Actions result after importing the project into a repository. An AWS deployment would require an authorized account, an existing VPC and PostgreSQL database, and the documented secrets and roles.
