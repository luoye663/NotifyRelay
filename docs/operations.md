# NotifyRelay Operations

## Before Deployment

- Run `notifyd doctor --full --data-dir /data` and confirm WAL, foreign keys, permissions, free space, and `integrity_check=ok`.
- Keep the data directory on local reliable storage with one NotifyRelay instance. Ensure the service user can create, rename, and remove files there.
- Back up `/data/master.key` separately using restricted secret storage. Database backups do not include it.
- Put the service behind HTTPS and confirm `/readyz` before directing ingest traffic to it.

## Health And Metrics

`/healthz` is a pure process liveness check. `/readyz` validates SQLite reads and writes, current migrations, WAL and foreign keys, the writable data directory, active ingest/queue/digest components, and critical disk protection. Provider failures do not fail readiness.

Prometheus scrapes `/metrics`. Alert on sustained non-2xx request rates, ingest depth, retries/dead deliveries, oldest queue age, blocked channels, SQLite busy events, WAL growth, open digest growth, and disk free space. The critical disk threshold is either configured minimum: both `min_free_disk_bytes` (default 2 GiB) and `min_free_disk_percent` (default 10 percent) must remain available.

## Maintenance

The service runs `PRAGMA wal_checkpoint(PASSIVE)` every five minutes and during graceful shutdown. It runs `PRAGMA optimize` daily. It never runs online full `VACUUM`.

Administrators can run checkpoint and integrity check from Settings after entering their password again. Re-auth tokens expire after five minutes, are bound to one session, and are consumed once.

## Backups

Create and verify an online backup while NotifyRelay is running:

```bash
notifyd backup create --data-dir /data --output /secure/notifyrelay-20260801T120000.db
notifyd backup verify /secure/notifyrelay-20260801T120000.db
```

The create command uses SQLite's online `VACUUM INTO` path, refuses overwrite and symlink outputs, removes partial files, and verifies integrity and migrations. The API generates names only under `/data/backups`. Backups contain encrypted channel and proxy values but never `/data/master.key`; store a separate protected copy of that key.

## Restore

1. Stop NotifyRelay and confirm no `notifyd` process is using the data directory.
2. Run `notifyd backup verify PATH`.
3. Preserve the current `notifyrelay.db`, `notifyrelay.db-wal`, and `notifyrelay.db-shm` outside the data directory.
4. Remove stale WAL/SHM only after the service is stopped, then place the verified backup at `/data/notifyrelay.db` with service ownership and mode `0600`.
5. Restore the matching `master.key` separately with mode `0600`.
6. Start NotifyRelay, check `/readyz`, run `notifyd doctor --full --data-dir /data`, and test one Fake channel before restoring traffic.

There is intentionally no online restore API.

## Retention

Every hour the cleaner removes terminal messages in transactions of at most 1000 messages. Defaults are seven days for succeeded/cancelled data, 30 days for dead data, 90 days for audit logs, and immediate cleanup of expired administrator sessions. Pending, retry, processing, active digest, error digest, and leased records are excluded. Changes to retention and queue/storage protection settings are effective without restart.

## Disk Full Runbook

1. Confirm `notifyrelay_disk_free_bytes`, `notifyrelay_db_bytes`, and `notifyrelay_wal_bytes`; check filesystem capacity and inode availability.
2. Keep ingest protection active. Do not delete the live DB, WAL, or SHM files.
3. Remove unrelated files or move old verified backups off the filesystem.
4. Run a PASSIVE checkpoint. If it remains busy, locate long readers rather than forcing a destructive checkpoint.
5. Verify retention settings and run the integrity check after space is recovered.
6. Confirm `/readyz` returns 200 and ingest resumes. Investigate recurring database/WAL growth before increasing thresholds.

## Graceful Shutdown

Send SIGTERM or SIGINT. NotifyRelay marks itself not ready, stops HTTP intake, drains ingest, stops digest and delivery claims, waits for provider calls, flushes authentication activity, stops maintenance, performs a final PASSIVE checkpoint, and then the main process closes SQLite. A timeout leaves durable leases for startup recovery.
