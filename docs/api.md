# NotifyRelay API

The complete machine-readable contract is [`api/openapi.yaml`](../api/openapi.yaml). All API responses use JSON; unknown `/api` routes return the same JSON error envelope and never the SPA HTML.

## Authentication

Administrator endpoints under `/api/admin/v1` use a same-origin session cookie. Mutating requests require the `X-CSRF-Token` value supplied by setup/login and exposed in the strict same-site CSRF cookie. Sensitive maintenance and backup operations additionally require a short-lived, one-use `X-Reauth-Token`. Revealing encrypted API tokens requires unlocking the password-wrapped token vault via `POST /api/admin/v1/api-tokens/unlock` and sending the resulting short-lived, session-bound `X-Token-Vault-Grant` header to `POST /api/admin/v1/api-tokens/{id}/reveal` (configurable TTL via `token_reveal_ttl_seconds`, default 120s; immediately revocable via `POST /api/admin/v1/api-tokens/lock`).

Ingest endpoints under `/api/v1` use `Authorization: Bearer <token>`. Tokens can carry `messages:send`, `messages:read:self`, `messages:send:direct`, and `messages:send:routes-and-direct` scopes, channel allowlists, a default route key, no-route rejection, and independent rate limits.

The simple `/api/v1/push` endpoint also accepts the Token in its `token` parameter. If both parameter and Bearer credentials are supplied, they must match.

## Envelopes

Successful responses contain `data` and `request_id`. Errors contain `error.code`, a safe `error.message`, optional field `details`, and `request_id`:

```json
{"error":{"code":"VALIDATION_FAILED","message":"消息参数不合法"},"request_id":"01..."}
```

The server also returns `X-Request-ID`. Clients may supply a valid request ID; otherwise NotifyRelay creates one.

## Message Ingest

Submit one message:

```bash
curl --fail-with-body https://notifyrelay.example.com/api/v1/messages \
  -H 'Authorization: Bearer YOUR_TOKEN' \
  -H 'Content-Type: application/json' \
  -H 'Idempotency-Key: deployment-123' \
  --data '{"title":"Deploy complete","content":"api v1 is healthy","level":"success","source":"deploy","route_key":"operations"}'
```

`POST /api/v1/messages` and `POST /api/v1/messages/batch` return `202` only after durable SQLite commit. Single-message `202` responses include a `Location` header pointing to `/api/v1/messages/{id}`. `POST /api/v1/messages` also accepts `Content-Type: text/plain` (the raw body is used as non-empty `content`, while `title`, `route_key`, `level`, `source`, and `content_format` can be passed via URL query parameters or `X-Title` / `X-Route-Key` / `X-Level` / `X-Source` / `X-Content-Format` headers, with query parameters taking precedence; prefer URL query parameters or JSON for non-ASCII titles because intermediaries may reject non-ASCII headers). Batch requests require `Content-Type: application/json` (when provided), `atomic: true`, and 1-500 messages. A single request may use the `Idempotency-Key` header or body `idempotency_key` (if both are supplied, they must match); reuse with different normalized content returns `409`. Idempotency records follow the message retention policy (`completed_days` / `dead_days`). Direct `channel_ids` require direct-send scope and token allowlist permission. Setting `also_apply_routes: true` in the JSON body (or `?also_apply_routes=true` for backward compatibility; conflicting query/body values return `400`) requires the combined direct/routes scope.

For clients that only need the core fields, use the URL-encoded simple endpoint:

```bash
curl --fail-with-body https://notifyrelay.example.com/api/v1/push \
  --data-urlencode 'token=YOUR_TOKEN' \
  --data-urlencode 'title=Deploy complete' \
  --data-urlencode 'content=api v1 is healthy' \
  --data-urlencode 'route_key=operations'
```

`GET /api/v1/push` accepts the same four fields as query parameters. `content` is required and non-empty; `title` and `route_key` are optional, and an omitted route key uses the Token default. Unknown or repeated parameters are rejected. Prefer POST because GET credentials and message content can be retained in browser history and intermediary access logs, URL length is deployment-dependent, and either method can create duplicates when retried.

Messages require non-empty `content` (text or Markdown), accept levels `debug`, `info`, `success`, `warning`, `error`, or `critical`, up to 32 tags, bounded metadata, optional HTTPS/HTTP URL, schedule up to 30 days ahead, and an expiry after the schedule. `GET /api/v1/messages/{id}` requires `messages:read:self`, only exposes messages created by that token, and includes `delivery_summary` counts by delivery status.

Ingest responses include `X-RateLimit-Limit` and `X-RateLimit-Remaining`. Respect `Retry-After` on `429` and `503`. If a batch size exceeds the token's `burst` limit, the request returns `429` with `details.reason="burst_exceeded"` without `Retry-After`. Repeated invalid API token attempts from the same IP are also rate-limited (`429`). A `202` response does not mean provider delivery has completed; inspect status or administrator delivery views.

## Administrator API

The administrator API covers setup/authentication, sessions, API tokens, provider definitions, channels and tests, templates and preview, routing and match tests, messages, deliveries/dead letters/replay, digest buckets, dashboard, settings, audit logs, server-sent events, maintenance, and backups. Pagination cursors are opaque; do not parse or construct them.
