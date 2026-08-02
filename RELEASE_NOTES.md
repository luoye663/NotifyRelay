# NotifyRelay v0.1.0 Release Notes

NotifyRelay v0.1.0 is the first V1 release. It provides a self-hosted, single-process notification relay with a Vue administration console embedded in one static Go binary.

## Highlights

- Durable SQLite ingestion with WAL, `synchronous=FULL`, foreign keys, idempotent single and atomic batch APIs, routing, templates, digest aggregation, and queue protection.
- Per-channel scheduling, rate and concurrency limits, leases, retry and `Retry-After` handling, circuit breaking, dead letters, cancellation, and replay.
- Telegram, SMTP, DingTalk, Feishu, WeCom, and Generic Webhook providers, plus a deterministic Fake provider for local validation. Provider contract tests use local fixtures and do not require external services.
- Encrypted channel secrets, one-time API Token display, Argon2id administrator passwords, session/CSRF/origin protection, SSRF controls, trusted-proxy validation, security headers, audit records, and log redaction.
- Dashboard, message and delivery history, digest and dead-letter operations, channel/template/route/token management, settings, metrics, health checks, retention, online backup and offline restore procedures.
- Reproducible static binaries with SHA-256 checksums, embedded production web assets, a non-root distroless container, Docker Compose, and optional Caddy deployment.

## Deployment Notes

- Read `README.md` and the documents under `docs/` before deployment. Put the administration UI behind HTTPS and do not expose its direct HTTP listener publicly.
- Use one NotifyRelay process per local reliable data directory. Shared multi-writer storage and in-place downgrades are unsupported.
- Back up `master.key` separately from database backups. A database backup cannot decrypt channel secrets without its matching key.
- Existing databases migrate forward automatically through migrations 0001, 0002, and 0003. Create and verify a backup before upgrading.
- The release toolchain targets Go 1.26.x, Node.js 24 LTS, and pnpm 11.5.1. The production Docker build uses Node.js 24.

## Validation And Known Risks

- The committed performance report records verified 300 msg/s single, digest, and atomic-batch workloads with no accepted-message loss or SQLite busy errors. SIGKILL recovery, WAL readers, queue limits, and storage protection were also exercised.
- A real 30-minute soak accepted and verified 8,999 messages. File descriptors and goroutines were stable, but RSS was noisy and inconclusive.
- **A 24-hour soak was not run and is explicitly exempted from this release acceptance. It must not be interpreted as passed. Long-term RSS behavior remains a residual risk.**
- Provider delivery is at-least-once across the remote-send/local-complete crash boundary, so a crash at that point can produce a duplicate remote notification.
- The Go module path remains `github.com/yourname/notifyrelay` until the final repository location is assigned.
- Host-side frontend validation in the recorded acceptance environment used Node.js 22.22.3 and emitted the expected engine warning. Node.js 24 production frontend builds were validated in Docker.
