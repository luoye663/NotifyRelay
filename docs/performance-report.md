# Stage 14 Performance, Stability, and Fault Report

## Verdict

Stage 14 interactive acceptance **passes**. The final 10-minute single-message run sustained 299.97 req/s with 26.83ms p95, the authoritative 10-minute digest run sustained 299.98 msg/s with exact bucket accounting, and the 5-minute atomic batch run sustained 299.82 msg/s. Every accepted ID in those runs was verified. SQLite busy errors and request errors were zero.

**24h未执行，按用户明确要求豁免。** The existing 30-minute soak is retained as supporting evidence, not as a substitute for long-term stability. Long-term RSS behavior remains a residual risk.

Real Providers and external network endpoints were not used. SQLite remained WAL, `synchronous=FULL` (`2`), and `foreign_keys=ON` (`1`). Migrations `0001` and `0002` were not modified.

## Environment

Evidence was collected on Ubuntu 22.04.5 LTS under WSL2, Linux 6.6.87.2 x86_64, an AMD Ryzen 9 5950X, 31.3 GiB RAM, and an ext4 virtual disk. Toolchains were Go 1.26.5, Node 22.22.3, and pnpm 11.5.1. Node is below the repository's Node 24 target, so pnpm emitted the expected engine warning.

The WSL wall clock stepped backwards during some tests. Durations and rates use Go monotonic elapsed time. Production uses `clock.System{}`; the temporary process-wide stable clock experiment was removed because it would ignore legitimate NTP and host-suspend wall-clock movement. Digest ClaimGrace is the only production boundary mitigation.

## Final Results

| Scenario | Target / actual | Accepted / verified | Errors / busy | Actual rate | p95 | Result |
| --- | ---: | ---: | ---: | ---: | ---: | --- |
| Single, concurrency 128, verify all | 600s / 600.023s | 179,990 / 179,990 | 0 / 0 | 299.972 req/s | 26.826ms | PASS |
| Digest, concurrency 128, verify all | 600s / 600.008s | 179,993 / 179,993 | 0 / 0 | 299.984 msg/s | 20.018ms | PASS |
| Atomic batch 500, verify all | 300s / 300.177s | 90,000 / 90,000 | 0 / 0 | 299.824 msg/s | 323.011ms/request | PASS |
| Digest post-change smoke | 120s / 120.018s | 35,999 / 35,999 | 0 / 0 | 299.947 msg/s | 26.826ms | PASS |
| Atomic batch post-change smoke | 120s / 120.222s | 36,000 / 36,000 | 0 / 0 | 299.447 msg/s | 188.858ms/request | PASS |

Single and batch intentionally disabled the Fake Channel to isolate durable ingestion and used a test-only pending threshold of 1,000,000. Production defaults were unchanged. Digest enabled only the local Fake Provider.

The final single database contained 180,494 messages and 180,493 deliveries, including bootstrap fixtures. Pending/retry actual and counter were both 180,493. There were no duplicate-delivery messages. Writer metrics recorded 180,495 accepted messages over 33,698 write transactions, 5.356 messages/transaction, 7.028ms mean write duration, and 245.62 process CPU-seconds.

## Pending Counter

The previous protection query counted every `pending`/`retry` delivery. On a migrated schema-2 database with 540,003 matching rows, the covering-index scan was about 33ms warm and 1022.77ms cold:

```text
SEARCH deliveries USING COVERING INDEX idx_deliveries_dead (status=?)
```

Migration `0003_delivery_pending_counter.sql` creates one durable singleton counter initialized from existing rows. INSERT, status UPDATE, and DELETE triggers maintain it for every transition. The post-migration primary-key lookup was about 0.01ms and returned exactly 540,003:

```text
SEARCH delivery_queue_counters USING INTEGER PRIMARY KEY (rowid=?)
```

The hard limit is read and enforced inside the same write transaction as message persistence. Atomic 500 rollback, exact-boundary concurrency, claim to processing, retry return, terminal completion, RetryNow, replay, cancel, cascade deletion, retention deletion, and transaction rollback tests all preserve `counter = count(status IN ('pending','retry'))`.

The existing global `idx_deliveries_due` and channel `idx_deliveries_channel_due` indexes are retained. EXPLAIN tests require normal Claim to use the channel index. `0003` additionally adds a partial message-expiry index and a partial test-delivery due index.

## Single Profile

The initial stage-14 single run failed at 237.16 req/s and 899.90ms p95 despite the O(1) pending counter. It accepted and verified all 142,411 IDs with zero errors. Its 6,280 writer transactions averaged 22.76 messages and 89.54ms each.

A subsequent full CPU profile identified queue polling, not ingest persistence, as the remaining bottleneck:

| Profile path | Cumulative CPU | Profile share |
| --- | ---: | ---: |
| `QueueStore.ClaimDue` | 421.34s | 71.53% |
| `cancelExpired` | 120.85s | 20.52% |
| `IngestStore.Persist` | 58.73s | 9.97% |
| SQLite prepare/parser | 19.13s | 3.25% |
| FTS savepoint/flush | 11.05s | 1.88% |

The test disabled its Fake Channel, but Claim polled every 50ms. The SQL predicate `(channel enabled OR delivery kind=test)` repeatedly scanned the growing normal pending queue to prove no test delivery was due. The expiry join could also be reordered from the delivery side.

Claim now reads enabled/archive/block state once in its write transaction. Enabled channels use the normal channel-due index. Disabled channels use a tiny partial `kind='test'` due index, preserving test-delivery behavior without scanning normal backlog. Expiry cancellation uses `messages.expires_at_ms` first with a forced CROSS JOIN order. A post-fix profile no longer showed Claim or expiry cancellation in its top 35 cumulative nodes.

Per-command savepoints remain because they implement command isolation. Transaction-scoped prepared message, delivery, and counter statements remain. Profiling did not justify changing that isolation structure or weakening FTS search behavior.

## Settings And Batching

Management Settings are cached in process after the first successful database read. First load and UpdateSettings share one mutex, so a concurrent old read cannot overwrite an update. A successful API update refreshes the cache before returning and invalidates the dashboard cache. A 32-worker concurrent test produces one store read and verifies that the next Settings call immediately sees the update.

Writer protection and persistence previously invoked Settings twice per writer transaction. They now use the in-process value after warmup.

The 2-minute BatchWait comparison used the same 300 req/s, concurrency-128, verify-all scenario:

| Wait | Accepted / verified | Rate | p95 | Transactions | Messages/tx | Mean write | CPU |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 5ms | 36,000 / 36,000 | 299.921/s | 34.238ms | 8,216 | 4.443 | 8.966ms | 74.47s |
| 10ms | 35,999 / 35,999 | 299.894/s | 37.748ms | 5,849 | 6.241 | 9.747ms | 72.81s |

The authoritative allowed maximum of 10ms reduces transactions by 28.8% and CPU by 2.2%, while remaining below the 100ms p95 target. It is the selected production value and does not exceed the specification limit.

## Digest Boundary

Automatic Claim waits until `window_end + 1s`. Commands whose Created time is strictly before the stored WindowEnd can commit during that grace. Commands with `Created >= WindowEnd` are rejected. Manual close seals immediately and is not delayed by ClaimGrace. Tests cover all four states and ensure a bucket is claimed once.

The authoritative digest database had 121 flushed buckets and exact accounting:

```text
179994 total = 12100 stored + 167894 dropped
121 outputs = 121 succeeded
pending/retry actual = counter = 0
```

One post-change System-clock smoke encountered 76 explicit 409 conflicts while the WSL wall clock moved backwards about 2.54 seconds during a 120-second monotonic run. Every one of its 35,920 accepted IDs verified and all bucket accounting was exact. A repeated 2-minute System-clock smoke passed with 35,999/35,999 and zero errors. This environment event is retained as residual timing risk; production time semantics were not changed to make the benchmark pass.

## Fault Regressions

Low-limit protection ran for 40.004s. It accepted and verified 104 messages, then returned 11,895 HTTP 503 responses, all `Retry-After: 1`. Pending/retry actual and counter stopped exactly at 100 and Dashboard emitted `QUEUE_BACKLOG`.

Kill-9 recovery results:

| Fault point | Accepted / verified | Final succeeded | Abandoned attempts | Counter | Duplicate logical delivery |
| --- | ---: | ---: | ---: | ---: | ---: |
| Ingest | 448 / 448 | 449 | 0 | 0 | 0 |
| Claim | 450 / 450 | 450 | 1 | 0 | 0 |
| Send | 449 / 449 | 449 | 2 | 0 | 0 |
| Complete | 449 / 449 | 449 | 1 | 0 | 0 |

The extra committed Ingest message is the allowed commit-before-response SIGKILL case, not a false 202. Real Providers remain at-least-once across the remote-send/local-complete boundary.

The 60.028s WAL long-reader drill accepted and verified 17,998 messages. While held, PASSIVE checkpoint reported 34,401 log frames and 57 checkpointed. A release-time race reported one busy checkpoint result; after settling, checkpoint was 858/858. Ingest itself recorded no busy error and its counter matched 17,998.

Disk-full behavior used an injected DiskProbe; the host disk was not filled. Critical storage made readiness fail and Ingest return HTTP 503 `INGEST_PROTECTED` with `Retry-After: 1`.

## Historical Runs

Earlier stage-14 runs are retained for comparison:

| Scenario | Result | Key observation |
| --- | --- | --- |
| Single with active Fake, 10m | FAIL, 120.5 req/s | Provider Complete writes contended with ingestion |
| Single isolated, 10m | FAIL, 186.1 req/s, p95 1205.95ms | Growth-dependent pending scan before `0003` |
| Atomic batch, 30m | PASS, 539,500 verified, 298.5 msg/s | Durable atomic batching already met throughput |
| Digest, 30m | PARTIAL, 536,326 verified, 3,641 explicit 409 | No loss, but pre-grace boundary race |
| Short soak, 30m | PARTIAL, 8,999 verified at 5 msg/s | FD/goroutine stable; RSS inconclusive |

The retained 30-minute soak had second-half FD slope 0/h and goroutine slope -1.09/h. RSS moved from 51.5MB to 66.6MB with a noisy +65.5MB/h regression. The final 10-minute single run's second-half RSS slope was about +2.4MB/h, but neither duration clears long-term memory behavior.

## Capacity

The final single database used 219,852,800 bytes for 180,493 immediate deliveries plus bootstrap data, about 1.2KB per message/delivery. At 300 msg/s with no drain, the production default 200,000 pending guard is reached in roughly 11 minutes. The pending guard is expected to engage before the default 5GiB database limit.

Digest used 153,083,904 bytes for 179,994 assigned items while retaining 12,100 samples. Operators should size pending limits from measured Provider drain rate and alert before the hard guard. Raising the limit increases disk use and recovery time.

## Evidence

Committed, scrubbed JSON evidence:

- [`performance-results/pending-profile.json`](performance-results/pending-profile.json)
- [`performance-results/single-profile.json`](performance-results/single-profile.json)
- [`performance-results/single-10m.json`](performance-results/single-10m.json)
- [`performance-results/digest-10m.json`](performance-results/digest-10m.json)
- [`performance-results/batch-5m.json`](performance-results/batch-5m.json)
- [`performance-results/post-change-smoke.json`](performance-results/post-change-smoke.json)
- [`performance-results/fault-regressions.json`](performance-results/fault-regressions.json)
- [`performance-results/soak-30m.json`](performance-results/soak-30m.json)

Large databases, keys, logs, raw JSONL, and CPU profiles are not committed. The small JSON evidence records hashes where raw-source traceability is useful; it contains no token, password, master key, hostname, or user identity.
