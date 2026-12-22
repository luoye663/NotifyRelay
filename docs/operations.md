# NotifyRelay Operations

## Before Deployment

- Run `notifyd doctor --full --data-dir /data` and confirm WAL, foreign keys, permissions, free space, and `integrity_check=ok`.
- Keep the data directory on local reliable storage with one NotifyRelay instance. Ensure the service user can create, rename, and remove files there.
- Back up `/data/master.key` separately using restricted secret storage. Database backups do not include it.
- Put the service behind HTTPS and confirm `/readyz` before directing ingest traffic to it.
- Verify the release with `sha256sum -c dist/SHA256SUMS` and record `notifyd version` output. It includes the version, commit, build time, Go runtime, and SQLite version.

## Container Deployment

`docker compose up -d` starts the GHCR image with the persistent `notifyrelay-data` named volume and publishes HTTP on host loopback port 8080 by default. Set a random `APP_SETUP_TOKEN` before first setup and pin `NOTIFYRELAY_VERSION` to an exact production version. The Compose stack does not include TLS; put it behind a controlled same-host HTTPS reverse proxy and keep the backend port inaccessible to untrusted clients.

The image runs as non-root UID/GID `65532`. A named volume is initialized with usable ownership by the image runtime. For a host bind mount, create an empty local directory, assign it to `65532:65532`, and restrict access before startup. Never place the active database on NFS or a shared multi-writer volume, and never run two NotifyRelay containers against one data directory.

The container health check runs `notifyd healthcheck` against the process-only `/healthz` endpoint. It does not open SQLite or run an integrity check. `/readyz` remains the traffic readiness endpoint, while `notifyd doctor` is reserved for operator diagnostics. NotifyRelay accepts a valid single-value `X-Forwarded-Proto` and a single-IP `X-Forwarded-For`, so the reverse proxy must overwrite both headers. Do not expose port 8080 directly to the public internet.

## Upgrades

1. Create and verify a database backup, and separately verify access to the matching master key.
2. Pull or build the new image and verify its SHA-256/release provenance.
3. Stop the old container cleanly. Keep the persistent data volume intact.
4. Start one new container; forward-only migrations run during database open.
5. Confirm `/readyz`, `notifyd doctor --full --data-dir /data`, the reported version, and a Fake channel test before restoring traffic.

Downgrades are not supported after a newer migration has been applied. Restore a pre-upgrade database and its matching master key instead.

## Health And Metrics

`/healthz` is a pure process liveness check. `/readyz` validates SQLite reads and writes, current migrations, WAL and foreign keys, the writable data directory, active ingest/queue/digest components, and critical storage protection. Provider failures do not fail readiness.

Prometheus scrapes `/metrics`. Alert on sustained non-2xx request rates, ingest depth, retries/dead deliveries, oldest queue age, blocked channels, SQLite busy events, WAL growth, open digest growth, and disk free space. Critical storage protection activates when DB plus WAL reaches `max_database_bytes`, either free-space minimum is crossed, or the filesystem probe fails. Ingest, readiness, Dashboard, logs, and `system.warning` use the same cached snapshot and rule.

When the queue grows, compare the `stage` series of `notifyrelay_queue_stage_duration_seconds`. Each `claim` observation covers a standalone claim transaction, including empty polls. Each `send` observation covers one provider call including configuration and payload decoding. Each `complete` observation covers one result batch, including any tasks claimed in the same transaction and any fallback to individual writes. A combined transaction contributes only to `complete`. Claim and completion times include waiting for SQLite's write connection. Use `notifyrelay_deliveries_total` for delivery throughput because batch sizes vary.

To avoid exposing `/metrics` publicly through a reverse proxy, either restrict `location = /metrics` to internal IPs at the proxy or set `APP_METRICS_TOKEN` (`--metrics-token`) so `/metrics` requires `Authorization: Bearer <token>` (supported natively in Prometheus via `authorization.credentials` / `authorization.credentials_file`).

## Maintenance

The service runs `PRAGMA wal_checkpoint(PASSIVE)` every five minutes and during graceful shutdown. It runs `PRAGMA optimize` daily. It never runs online full `VACUUM`.

Administrators can run checkpoint and integrity check from Settings after entering their password again. Re-auth tokens expire after five minutes, are bound to one session, and are consumed once.

## Backups

Create and verify an online backup while NotifyRelay is running:

```bash
notifyd backup create --data-dir /data --output /secure/notifyrelay-20260801T120000.db
notifyd backup verify /secure/notifyrelay-20260801T120000.db
```

The create command uses SQLite's online `VACUUM INTO` path, refuses overwrite and symlink outputs, removes partial files, forces every backup file to mode `0600`, and verifies integrity and migrations. The API generates names only under `/data/backups` and secures that directory to mode `0700`; CLI output files are `0600` without changing an existing user-selected parent directory. Backups contain message bodies, audit data, encrypted configuration, and authentication hashes, but never `/data/master.key`; store the backup and a separate protected copy of the master key as independent sensitive assets.

## Restore

1. Stop NotifyRelay and confirm no `notifyd` process is using the data directory.
2. Run `notifyd backup verify PATH`.
3. Preserve the current `notifyrelay.db`, `notifyrelay.db-wal`, and `notifyrelay.db-shm` outside the data directory.
4. Remove stale WAL/SHM only after the service is stopped, then place the verified backup at `/data/notifyrelay.db` with service ownership and mode `0600`.
5. Restore the matching `master.key` separately with mode `0600`.
6. Start NotifyRelay, check `/readyz`, run `notifyd doctor --full --data-dir /data`, and test one Fake channel before restoring traffic.

There is intentionally no online restore API.

## Retention

Every hour the cleaner removes terminal messages in transactions of at most 1000 messages. Defaults are seven days for succeeded/cancelled data, 30 days for dead data, 90 days for audit logs, and immediate cleanup of expired administrator sessions. Flushed digest history with any dead output uses 30 days; successful or cancelled digest history uses seven days. Pure digest source messages are removed only after every linked bucket reaches a terminal state and its retention expires. Pending, retry, processing, open/processing/error digest, samples, and active leases are excluded. Normal, channel-test, system-digest output, and idempotency records follow the same terminal outcome policy. Changes to retention and queue/storage protection settings are effective without restart.

## Disk Full Runbook

1. Confirm `notifyrelay_disk_free_bytes`, `notifyrelay_db_bytes`, and `notifyrelay_wal_bytes`; check filesystem capacity and inode availability.
2. Keep ingest protection active. Do not delete the live DB, WAL, or SHM files.
3. Remove unrelated files or move old verified backups off the filesystem.
4. Run a PASSIVE checkpoint. If it remains busy, locate long readers rather than forcing a destructive checkpoint.
5. Verify retention settings and run the integrity check after space is recovered.
6. Confirm `/readyz` returns 200 and ingest resumes. Investigate recurring database/WAL growth before increasing thresholds.

## Graceful Shutdown

Send SIGTERM or SIGINT. NotifyRelay marks itself not ready, stops HTTP intake, drains ingest, stops digest and delivery claims, waits for provider calls, flushes authentication activity, stops maintenance, performs a final PASSIVE checkpoint, and then the main process closes SQLite. A timeout leaves durable leases for startup recovery.
