# NotifyRelay Providers

Provider configuration is schema-driven. The authenticated `GET /api/admin/v1/provider-types` endpoint is the authoritative source for fields, defaults, visibility rules, validation, supported formats, and limits for the running version. Secret fields are write-only, encrypted at rest, and returned only as masked state. On update, omit a secret or leave it blank to retain the current value.

## Built-in Providers

| Type | Required connection fields | Formats | Notes |
|---|---|---|---|
| `telegram` | `bot_token`, `chat_id` | text, HTML, Markdown | Supports topic ID, parse mode, notification/content protection, and configurable HTTPS API base URL. |
| `smtp` | `host`, `port`, `security`, `from_address`, `to` | text, HTML | Supports TLS, STARTTLS, or explicit plain mode. Plain mode rejects credentials. Password is optional for unauthenticated SMTP. |
| `dingtalk_robot` | `webhook_url` | text, Markdown | Optional signing secret and mention fields. |
| `feishu_robot` | `webhook_url` | text, post, card | Optional signing secret and locale. |
| `wecom_robot` | `webhook_url` | text, Markdown, Markdown V2 | Supports user/mobile mentions. |
| `generic_webhook` | `url`, `method`, `content_type`, `body_template` | text, Markdown, JSON | Supports secret headers/auth, optional HMAC-SHA256 signature, response status/body matching, and bounded timeout. |
| `fake` | `mode` | text, HTML, Markdown | Deterministic test provider; never contacts an external system. |

Each channel has independent `rate_per_second`, `burst`, `max_concurrency`, `timeout_ms`, and `max_attempts` values initialized from provider defaults. A channel must be enabled before workers claim its deliveries.

## Network Safety

HTTP providers resolve and validate every destination and redirect. Loopback, private, link-local, multicast, unspecified, and metadata-style targets are rejected by default. `APP_ALLOW_PRIVATE_WEBHOOK_TARGETS` affects robot and Generic Webhook targets globally. When enabled in system settings, the global outbound HTTP proxy is used by every HTTP provider. SMTP enforces bounded operations and TLS 1.2 or newer for encrypted modes.

## Failure Classification

Rate limits and transient network/5xx failures retry with bounded backoff; `Retry-After` is honored where supported. Authentication errors, invalid payloads, and permanent provider business errors go dead after classification. Provider response excerpts are bounded and secrets are redacted. Use channel tests and channel health before enabling production routing.
