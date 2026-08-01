# Security Policy

## Reporting a Vulnerability

Do not open a public issue for a suspected vulnerability or include credentials, message content, database files, backups, or exploit details in public channels.

Until the project publishes a dedicated reporting endpoint, the operator or repository owner must replace `<SECURITY_REPORT_URL>` with a private, access-controlled issue form or security advisory URL before offering a public deployment. Submit the affected version, impact, reproduction steps, and a minimal redacted proof to that private channel. Do not send live secrets.

The expected initial acknowledgement is within 3 business days. Triage status should be provided within 7 business days, followed by coordinated remediation and disclosure timing based on severity. These are response targets, not a guarantee from an unstaffed deployment.

## Supported Versions

Security fixes are made on the current `v1` development line and the latest released `v1.x` version when releases exist. Older snapshots and locally modified builds are unsupported unless their operator backports the fix.

## Secret Handling

- Generate `APP_MASTER_KEY` from 32 random bytes and provide it as Base64, or protect the generated `data/master.key` file. Never commit or log it.
- Back up the SQLite database and master key separately through access-controlled channels. A database backup contains message data, audit history, authentication hashes, and encrypted provider configuration. The key is required to recover encrypted channel secrets.
- Keep the data directory private to the service account. API-created backup directories are mode `0700` and backup files are mode `0600`; independently supplied CLI parent directories remain the operator's responsibility.
- Webhook URLs, bot tokens, SMTP passwords, API tokens, session cookies, setup tokens, re-auth tokens, proxy URLs, and signing secrets must not be placed in logs, issue reports, metrics labels, or audit summaries. Rotate a secret immediately if exposure is suspected.
- Treat response excerpts and template previews as potentially sensitive administrator data even though known credentials are redacted.

## Network Deployment

Terminate TLS at NotifyRelay or at a controlled reverse proxy. Plain HTTP does not receive HSTS and must not be exposed to untrusted networks. Configure `APP_PUBLIC_BASE_URL` to the exact external HTTPS origin when a reverse proxy is used.

Forwarded client IP and protocol headers are ignored by default. Add only immediate, operator-controlled proxy IP addresses or CIDRs to `APP_TRUSTED_PROXIES`. NotifyRelay walks `X-Forwarded-For` from the trusted edge toward the client; do not trust a broad application or user network range.

Generic webhook targets are DNS-resolved and every answer is checked before sending and again at direct dial. Redirect targets are checked on every hop, and sensitive headers are removed across origins. Private targets are disabled by default. Enabling them permits only loopback, RFC1918, and IPv6 ULA destinations; metadata, link-local, CGNAT, multicast, unspecified, and reserved ranges remain blocked.

When an administrator enables Generic webhook delivery through an outbound proxy, NotifyRelay validates the destination URL and its current DNS answers before each request and redirect. The proxy performs the final destination DNS resolution and connection, so DNS pinning at dial time cannot be enforced by NotifyRelay in proxy mode. Use only a trusted egress proxy that independently enforces destination and metadata restrictions.

## Logging and Diagnostics

Production logs record bounded operational identifiers, controlled status values, and request paths without query strings or bodies. Authorization, Cookie, and Set-Cookie values are never intentionally logged. Sensitive structured keys, credential patterns, URL path tokens, and sensitive query values pass through the common redactor. Panic recovery records a stack but does not dump the HTTP request.

API errors use stable public codes and do not include SQL, local file paths, stack traces, outbound URLs, or provider credentials. Metrics use controlled low-cardinality labels and never message content or secrets.
