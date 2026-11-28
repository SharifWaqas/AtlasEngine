# AtlasEngine

AtlasEngine is a Go job execution platform with a PostgreSQL queue, independently scalable HTTP workers, and CPU inference. It demonstrates concurrent job claiming, failure recovery, and resource-aware scheduling.

## Run the stack

Install Go 1.23+ for local builds and Docker with Compose for the full stack.

```powershell
docker compose up --build --wait --scale worker=3
$headers = @{ Authorization = 'Bearer atlas-local-demo-token' }
$body = @{ key = "demo-$([guid]::NewGuid())"; payload = 'hello'; priority = 5 } | ConvertTo-Json
$job = Invoke-RestMethod http://localhost:8080/jobs -Method Post -Headers $headers -ContentType application/json -Body $body
Invoke-RestMethod "http://localhost:8080/jobs/$($job.id)" -Headers $headers
```

Query the job again if it is queued or running. Its result is the SHA-256 digest of its payload. Open [Prometheus](http://localhost:9090) or [Grafana](http://localhost:3000). Grafana's local credentials are `atlas` / `atlas-local-demo-admin`. `docker compose down` stops the stack and retains the named volumes.

For a standalone demo, open two PowerShell terminals in the project folder. Run `.\bin\atlas.exe` in the first and `.\bin\atlas.exe worker` in the second. The Windows release archive includes this executable. With a source checkout and Go installed, use `go run .` and `go run . worker` instead. The standalone coordinator defaults to a JSON snapshot. Use `DATABASE_URL` to select PostgreSQL or `ATLAS_STATE` to choose a JSON snapshot path.

## Run inference

```powershell
$modelInput = @{ model = 'iris-v1'; features = @(@(5.1,3.5,1.4,0.2), @(6.9,3.1,5.4,2.1)) } | ConvertTo-Json -Compress -Depth 4
$body = @{ key = "iris-$([guid]::NewGuid())"; kind = 'inference'; memory_mb = 128; payload = $modelInput } | ConvertTo-Json -Compress
$job = Invoke-RestMethod http://localhost:8080/jobs -Method Post -Headers $headers -ContentType application/json -Body $body
Invoke-RestMethod "http://localhost:8080/jobs/$($job.id)" -Headers $headers
```

The result field contains JSON with predictions and three class probabilities per row. The existing three-feature array still selects the original binary classifier. See the [model card](docs/model-card.md).

## Validate and explore

| Task | Command or guide |
| --- | --- |
| Local tests and lint | `go test -count=1 ./...` and `go vet ./...` |
| Full release check | `python scripts/release_check.py --compose` with Python 3.10+, Go, and Docker running |
| PostgreSQL integration | Set `ATLAS_TEST_DATABASE_URL` to an isolated PostgreSQL database, then run `go test -race -count=1 ./...` |
| Network HTTP tests | Set `ATLAS_TEST_NETWORK=1` to use real loopback listeners |
| Scheduling comparison | [Benchmark methodology and results](docs/benchmarks.md) |
| Queue guarantees and operations | [Architecture and runbook](docs/operations.md) |
| Load test | Set `ATLAS_API_TOKEN` to the stack token, then run `go run ./cmd/atlasload -jobs 100 -concurrency 16` |
| Worker crash and coordinator replacement | Set `ATLAS_TEST_CHAOS=1` and `ATLAS_TEST_DATABASE_URL`, then run `go test -run '^TestChaosWorkerCrashAndCoordinatorRestart$' -v` |
| AWS configuration | [Private ECS deployment](infra/aws/README.md) |
| Verification history | [Development status](DEVELOPMENT_STATUS.md) |

The Compose credentials are for private local development. AWS configuration expects a private VPC and database, Secrets Manager values, and a preconfigured deployment environment.

The release check starts a temporary Compose project on automatically assigned loopback ports, runs PostgreSQL integration and worker-crash tests, verifies the metrics and Grafana dashboard, runs a 100-job load check, and removes its temporary services and volumes.
