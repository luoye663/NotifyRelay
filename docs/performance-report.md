# Stage 14 Performance, Stability, and Fault Report

## Verdict

Stage 14 is **not fully accepted**. The 30-minute atomic batch test, backlog protection, Kill-9 recovery, injected disk protection, WAL long-reader drill, and a 30-minute short soak produced usable evidence. The authoritative 10-minute single-request run did not sustain 300 req/s or meet the 100ms p95 target. The 30-minute digest run preserved every 202 and exact accepted-message counts, but returned 3,641 explicit window-boundary conflicts. The required 24-hour soak was not run, and the short soak is insufficient to clear memory-growth risk.

No migration was changed. SQLite remained WAL, `synchronous=FULL` (`2`), and `foreign_keys=ON` (`1`) in every queried database. No real Provider or external network endpoint was used.

## Environment

Collected at `2026-08-02T02:29:31+08:00`, implementation base commit `afd69b9ab3c19f0408e95e4f54bf69732de505fb`.

| Item | Value |
| --- | --- |
| OS / kernel | Ubuntu 22.04.5 LTS under WSL2; Linux 6.6.87.2, x86_64 |
| CPU | AMD Ryzen 9 5950X, 16 cores / 32 logical CPUs |
| RAM / swap | 31.3 GiB RAM, 8 GiB swap |
| Filesystem | `/dev/sdd`, ext4, virtual 1 TiB disk, `rw,relatime,discard,data=ordered` |
| Space before / after | 894 GiB free (7% used) / 888 GiB free (8% used) |
| Toolchain | Go 1.26.5; Node 22.22.3; pnpm 11.5.1 |

Node is below the repository's Node 24 target. Every pnpm build emitted the expected engine warning. Hostname and user were intentionally not recorded. WSL wall time stepped backwards during several runs; durations and rates below use Go monotonic elapsed time, while ISO timestamps and timestamp-derived sample slopes are subject to that clock issue.

## Harness

`notifyload` now records bounded logarithmic request-latency histograms (5% bucket width), p50/p95/p99/max/mean, actual request and message rates, accepted/verified/errors, HTTP status, stable error code, and Retry-After classifications. `--verify=all` remains the default and spools IDs to a temporary file before bounded-worker API verification; `sample` is explicit and reports its mode. JSON reports contain no token, password, or secret.

`notifybench` provides fixed SQLite counts, process/Go resource sampling, JSONL trend analysis, PASSIVE checkpoint, and held read transactions without an external `sqlite3` binary. Repository scripts create a fresh `/tmp/opencode` data directory per scenario, sample resources, clean processes, and retain only out-of-repository evidence. Harness bootstrap can explicitly configure Fake rate/concurrency, channel enabled state, and a test-only pending threshold; production defaults are unchanged.

## Load Results

| Scenario / command | Target / actual duration | Requests / messages / errors | Actual rate | Request p95 | Busy | DB / peak WAL | CPU / RSS / FD / goroutine | Conclusion |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Single final: `CONCURRENCY=128 perf-stage14.sh single 10m` | 600s / 601.42s | 111,944 / 111,944 / 0; all 111,944 verified | 186.1 req/s | 1205.95ms | 0 | 136.9MB / 5.8MB | 969.5 CPU-s; 253MB final RSS; load/verify peak FD 146 and goroutine 274, both 18 after | **FAIL** 300 req/s and p95; persistence passed |
| Single baseline with active Fake | 600s / 600.54s | 72,355 / 72,355 / 0; all verified | 120.5 req/s | 580.08ms | 0 | 94.0MB / 4.6MB | 680.2 CPU-s; about 166MB final RSS; FD 18 / goroutine 48 | **FAIL**; Fake Complete writes worsen single-writer contention |
| Atomic batch: `perf-stage14.sh batch 30m` | 1800s / 1807.22s | 1,079 / 539,500 / 0; all verified | 298.5 msg/s, 0.597 req/s | 3889.31ms; mean 1118.87ms/request | 0 | 650.2MB / 9.9MB | 1991.8 CPU-s; 239MB final RSS; FD 18 / goroutine 18 | **PASS** throughput, atomicity, persistence; test threshold 1,000,000 |
| Digest: `CONCURRENCY=128 perf-stage14.sh digest 30m` | 1800s / 1800.01s | 539,967 / 536,326 accepted / 3,641 errors; all 202 verified | 298.0 accepted msg/s | 24.33ms | 0 | 454.0MB / 6.2MB | sampled RSS about 21MB to 81MB; FD 23-27 / goroutine 25-34 late | **PARTIAL** exact accepted counts and drained queue; 409 boundary errors |
| Low limit: `perf-stage14.sh low-limit 2m` | 120s / 120.00s | 35,997 / 113 accepted / 35,884 protected | 300 attempted req/s | 6.84ms | 0 | 0.41MB / 3.4MB | about 32MB RSS; FD 18 / goroutine 16 final | **PASS** backlog/oldest/warning/protection |
| Short soak: `RATE=5 perf-stage14.sh soak 30m` | 1800s / 1800.01s | 8,999 / 8,999 / 0; all verified | 5.0 msg/s | 16.47ms | 0 | 15.1MB / 4.2MB | 71.6 CPU-s; sampled RSS 21-161MB, 66.6MB last; FD 18 / goroutine 16 final | **PARTIAL** only 30m; 24h not run |

Single and batch used a disabled Fake Channel to isolate durable ingestion from Provider completion writes. The JSON records `bootstrap_channel_enabled=false` and `bootstrap_max_pending=1000000`; this threshold was needed because the batch scenario intentionally accumulated 540,003 pending deliveries. A 2-minute, concurrency-128 single trial reached 298.9 req/s but p95 was 307.63ms and verification was explicitly `sample=10000`; it is tuning evidence only and does not replace the failed 10-minute result.

The final single database contained 112,448 messages (111,944 load + 503 bootstrap IDs + one digest bootstrap message), 112,447 deliveries, zero attempts, and no duplicate-delivery message. The batch database contained 540,004 messages and 540,003 pending deliveries. All fixed queries reported FULL/FK/WAL.

## Digest Accounting

The full digest database had 344 actual wall-clock windows, affected by the documented WSL clock step. All 344 buckets were flushed and no queue item remained pending:

| Raw assigned | Stored | Dropped | Outputs | Output state |
| ---: | ---: | ---: | ---: | --- |
| 536,327 | 34,400 | 501,927 | 344 | 344 succeeded |

`536327 = 34400 + 501927`. The extra one raw item is the bootstrap digest check. Deliveries and attempts were both 846: 502 bootstrap immediate deliveries plus 344 digest outputs, all succeeded. The 3,641 failed requests were all HTTP 409 `DIGEST_WINDOW_CLOSED`: commands prepared near a five-second boundary sometimes waited behind the writer until the Flusher had claimed that window. They were never returned as 202 and are excluded from bucket totals. This is a real behavior limitation, not a lost-message result.

## Backlog Protection

The low-limit database used Fake `0.1 msg/s`, burst/concurrency 1, and an isolated pending threshold of 100. It reached 101 pending with oldest age 114.6s. Dashboard returned `queue.backlog.warning` / `QUEUE_BACKLOG`. Thereafter 35,884 requests returned HTTP 503 `INGEST_PROTECTED`, all with `Retry-After: 1`; the 113 prior 202 IDs were all verified. The next scenario used a new database and default settings, so the injected threshold did not leak into another run.

## Kill-9 Drill

`perf-stage14-kill9.sh` enables fault points only when `NOTIFYRELAY_HARNESS=1` and names one of `ingest`, `claim`, `send`, or `complete`. The process was SIGKILLed after the signal file appeared, restarted without hooks, and Claim/Send/Complete waited 95 seconds for the unchanged production 60-second lease and 30-second recovery loop.

| Point | 202 accepted / verified | Transport errors | Final deliveries | Attempts | Lost 202 | Duplicate logical delivery |
| --- | ---: | ---: | --- | --- | ---: | ---: |
| Ingest, after commit before response | 448 / 448 | 2 | 449 succeeded | 449 success | 0 | 0 |
| Claim, after claim commit | 449 / 449 | 1 | 449 succeeded | 2 abandoned + 449 success | 0 | 0 |
| Send, before Provider call | 448 / 448 | 1 | 448 succeeded | 2 abandoned + 448 success | 0 | 0 |
| Complete, after completion commit | 450 / 450 | 0 | 450 succeeded | 1 abandoned + 450 success | 0 | 0 |

The Ingest database has one more committed message than returned 202 because SIGKILL occurred after commit but before the response; this is allowed and is not a false 202. Real Providers remain at-least-once at the Send/Complete boundary: a remote service may accept a request before local Complete commits, so replay can duplicate externally unless that Provider supports idempotency. The Fake drill cannot prove exactly-once delivery at a real remote endpoint.

## Disk And WAL

Disk-full behavior used an injected `DiskProbe`; the host disk was never filled. A critical snapshot made readiness return 503 and made Ingest return `ErrProtected`. A focused HTTP test verified the public mapping is HTTP 503 `INGEST_PROTECTED` with `Retry-After: 1`.

During the WAL drill, a read transaction established a snapshot at 2,948 messages while writes continued. PASSIVE checkpoint while held reported 30,272 log frames but only 530 checkpointed. In the settled rerun it reported 32,322 / 588 while held, then 69,404 / 69,404 immediately after reader release, and 845 / 845 after load completion. The 60-second writer load produced 17,998/17,998 verified 202 responses with zero busy errors. No data was deleted.

## Stability And Capacity

The 30-minute soak produced 181 nominal 10-second samples. WSL clock movement makes timestamp regression duration 1,708s rather than the monotonic 1,800s load duration. In the second half, FD slope was 0/h and goroutine slope was -1.09/h. RSS moved from about 51.5MB to 66.6MB with a noisy regression of +65.5MB/h; startup/GC peaks reached 161MB and final metrics scrape was 96.7MB. This does not prove a leak, but it also does not clear memory stability. The required 24-hour soak remains unexecuted.

Observed immediate-message storage was about 1.2KB per message+delivery: 540,003 pending deliveries used a 650MB database. At 300 msg/s with no delivery drain, the production default 200,000 pending guard is reached in about 11 minutes. A 5GiB DB limit would be later, so pending protection is the practical first boundary. Digest storage was about 454MB for 536K raw messages with 34.4K retained samples.

Production recommendations:

1. Do not claim 300 req/s sustained single-message capacity on this WSL/ext4 virtual disk. Prefer atomic batch ingestion where clients can use it.
2. Investigate growth-dependent single-ingest cost, especially FTS maintenance and per-command savepoints, using a native Linux SSD before changing the allowed 5ms/200 writer defaults.
3. Keep FULL, foreign keys, WAL, and commit-before-202 unchanged. No stage-14 result justifies weakening them.
4. Size `max_pending_deliveries` from measured Provider drain rate and alert well before the hard guard. Raising it increases disk and recovery time; the one-million setting was test-only.
5. Resolve or explicitly document digest boundary conflicts before advertising error-free 300 msg/s digest ingestion.
6. Run the supplied 24-hour soak on production-like storage and require stable post-GC RSS, goroutine, and FD slopes before completing stage 14.

## Evidence Location

Large logs, databases, JSONL samples, and generated results remain under `/tmp/opencode/notifyrelay-stage14-*` and are intentionally not committed. Reproducible entry points are:

```bash
./scripts/perf-stage14.sh single 10m
./scripts/perf-stage14.sh batch 30m
CONCURRENCY=128 ./scripts/perf-stage14.sh digest 30m
./scripts/perf-stage14.sh low-limit 2m
RATE=5 ./scripts/perf-stage14.sh soak 24h
./scripts/perf-stage14-wal.sh 90s
./scripts/perf-stage14-kill9.sh
```
