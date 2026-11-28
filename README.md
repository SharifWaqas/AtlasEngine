# AtlasEngine

[![AtlasEngine CI](https://github.com/SharifWaqas/AtlasEngine/actions/workflows/test.yml/badge.svg?branch=main)](https://github.com/SharifWaqas/AtlasEngine/actions/workflows/test.yml)

AtlasEngine is a distributed job execution platform built in Go. A coordinator accepts jobs over HTTP, PostgreSQL stores the queue, and independent workers claim jobs and run SHA-256 hashing or batched CPU inference. The project explores how to recover work after a worker crashes and how to match jobs to workers with different capabilities.

## How it works

```mermaid
flowchart TD
    Client["Job client"] -->|Submit and query| Coordinator["Go coordinator"]
    Coordinator <-->|Queue transactions| Database["PostgreSQL"]
    Workers["Worker processes"] -->|Claim, renew, and complete| Coordinator
```

- **Durable queue.** Replaying a submission with the same key and inputs returns the original job. Workers claim jobs in PostgreSQL transactions.
- **Crash recovery.** Workers renew leases while they run. Expired jobs can be retried, and a stale attempt cannot overwrite a newer result. Retries can execute a job more than once.
- **Resource-aware scheduling.** The scheduler matches jobs to workers by declared workload kind and memory. It maximizes the number of assignments in a bounded snapshot, then total job priority. FIFO and greedy policies are available for comparison.

## Run locally

Start Docker with Compose and run this from the repository root.

```sh
docker compose up --build --wait --scale worker=3
```

Submit a hash job from PowerShell and read its state.

```powershell
$baseUrl = 'http://localhost:8080'
$headers = @{ Authorization = 'Bearer atlas-local-demo-token' }
$body = @{ key = 'readme-demo'; payload = 'hello'; priority = 5 } | ConvertTo-Json
$job = Invoke-RestMethod "$baseUrl/jobs" -Method Post -Headers $headers -ContentType 'application/json' -Body $body
Invoke-RestMethod "$baseUrl/jobs/$($job.id)" -Headers $headers
```

In Bash or Zsh, use the following commands. Replace `JOB_ID` with the `id` from the first response.

```sh
curl -fsS http://localhost:8080/jobs \
  -H 'Authorization: Bearer atlas-local-demo-token' \
  -H 'Content-Type: application/json' \
  --data '{"key":"readme-demo","payload":"hello","priority":5}'

curl -fsS http://localhost:8080/jobs/JOB_ID \
  -H 'Authorization: Bearer atlas-local-demo-token'
```

Repeat the status request until `state` is `done`. The `result` field contains the SHA-256 digest of `hello`. To try batch inference, submit a job with `kind` set to `inference` and use the payload example in the [model card](docs/model-card.md).

Open [Grafana](http://localhost:3000) with the local demo credentials `atlas` / `atlas-local-demo-admin` to see queue and worker metrics. [Prometheus](http://localhost:9090) is also available. Run `docker compose down` to stop the stack and keep the named volumes.

## Verified results

| Check | Result |
| --- | --- |
| Local end-to-end load | 100 of 100 jobs completed with zero errors or timeouts. With three workers and client concurrency of 16, the run measured **96.55 jobs/sec** and **359 ms p95 completion latency**. |
| Heterogeneous scheduling simulation | The optimal scheduler assigned all 32 jobs in the first round. FIFO and greedy each assigned 16 in that round. |
| GitHub Actions | Go race tests with PostgreSQL, Docker Compose release checks, and CloudFormation lint passed. |

[Benchmark methodology](docs/benchmarks.md) · [Passing GitHub Actions run](https://github.com/SharifWaqas/AtlasEngine/actions/runs/46102412799)

To reproduce the Compose release checks, run `python scripts/release_check.py --compose` with Python 3.10+, Go, and Docker running. The script starts an isolated stack, tests PostgreSQL integration and worker crash recovery, checks Prometheus and Grafana, runs the 100-job load test, and removes the temporary stack.

For a source-only demo, install Go 1.23 or newer. Run `go run .` in one terminal and `go run . worker` in another. The coordinator uses a local JSON queue by default. Run `go test ./...` and `go vet ./...` for the basic Go checks.

## Project guides

- [Architecture, API reference, and operations](docs/operations.md)
- [Iris model and batch inference payloads](docs/model-card.md)
- [AWS ECS deployment configuration](infra/aws/README.md)
