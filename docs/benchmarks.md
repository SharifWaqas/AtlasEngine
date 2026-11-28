# Scheduling benchmark

Run the simulation and planner microbenchmarks independently.

```powershell
go test -run '^TestSchedulerComparison$' -v -count=1
go test -run '^$' -bench '^BenchmarkSchedulers$' -benchmem -benchtime=500ms -count=3
```

Each simulation starts with 32 jobs. Jobs take one simulated round and workers pull in fixed order. FIFO takes the oldest compatible job, greedy takes the highest-priority compatible job, and optimal computes a bounded matching by cardinality and then priority. The priority-burst fixture has only 16 slots.

| Fixture | Policy | Assigned first round | First-round priority sum | Completion rounds | Mean waiting rounds |
| --- | --- | ---: | ---: | ---: | ---: |
| Homogeneous | All three | 32 | 176 | 1 | 0.00 |
| Heterogeneous | FIFO or greedy | 16 | 160 | 2 | 0.50 |
| Heterogeneous | Optimal | 32 | 176 | 1 | 0.00 |
| Priority burst | FIFO | 16 | 16 | 2 | 0.50 |
| Priority burst | Greedy or optimal | 16 | 160 | 2 | 0.50 |

Planner timings are medians of three 500 ms runs measured on Windows amd64, Go 1.27.2, AMD Ryzen 5 5600H. They measure Go planning only. PostgreSQL calls, worker polling, task execution, and network latency are outside this measurement.

| Fixture | FIFO µs per plan | Greedy µs per plan | Optimal µs per plan |
| --- | ---: | ---: | ---: |
| Homogeneous | 4.136 | 5.403 | 4.941 |
| Heterogeneous | 7.840 | 7.314 | 31.127 |

FIFO and greedy used 1,408 bytes and two allocations per plan. Optimal used the same budget on the homogeneous fixture and 2,304 bytes and six allocations on the heterogeneous fixture. The mixed fleet gains assignments at the cost of extra planning CPU. Measure that tradeoff on your real arrival patterns before choosing a policy.

## End-to-end measurement

The November 27, 2026 release check ran on Windows with Docker Desktop, three workers, and the optimal scheduler. At a client concurrency of 16, all 100 jobs completed in 1.04 seconds. The load runner reported zero dead jobs, timeouts, or errors.

| Completed jobs | Jobs per second | p50 latency | p95 latency | p99 latency |
| ---: | ---: | ---: | ---: | ---: |
| 100 / 100 | 96.55 | 115.90 ms | 358.75 ms | 467.72 ms |

Start the Compose stack, set `ATLAS_API_TOKEN`, and run the same workload with each policy across fresh queues and the same worker mix. Set `ATLAS_SCHEDULER` in the coordinator environment. The load runner checks results and reports completed jobs per second, errors, attempt counts, and p50/p95/p99 completion latency. Its default workload mixes hashing and the lightweight legacy classifier. Record actual results and infrastructure conditions for each run.
