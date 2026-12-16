# NotifyRelay Configuration

NotifyRelay reads process configuration when `notifyd serve` starts. Command-line flags override environment variables. Invalid values stop startup with a field-specific error.

## Process Settings

| Environment | Flag | Default | Description |
|---|---|---|---|
| `APP_BIND` | `--bind` | `0.0.0.0:8080` | HTTP listen address. |
| `APP_DATA_DIR` | `--data-dir` | `./data` | Directory containing the database, WAL/SHM, backups, and generated master key. |
| `APP_LOG_LEVEL` | `--log-level` | `info` | `debug`, `info`, `warn`, or `error`. |
| `APP_LOG_FORMAT` | `--log-format` | `json` | Only structured JSON is supported. |
| `APP_MASTER_KEY` | `--master-key` | generated file | Base64-encoded 32-byte key. Prefer the restricted `/data/master.key` file or a secret manager. |
| `APP_SETUP_TOKEN` | `--setup-token` | empty | Required for first setup when binding beyond loopback. Generate a unique random value and remove it after setup. |
| `APP_METRICS_TOKEN` | `--metrics-token` | empty | Optional Bearer token required to access `/metrics`. When empty, protect `/metrics` at the reverse proxy or network layer. |
| `APP_TIMEZONE` | `--timezone` | `Asia/Shanghai` | IANA timezone used by templates and initial UI settings. Timezone data is embedded in the binary. |
| `APP_ALLOW_PRIVATE_WEBHOOK_TARGETS` | `--allow-private-webhook-targets` | `false` | Allows webhook targets resolving to private/special IP space. Keep disabled unless the network boundary is controlled. |

`APP_MASTER_KEY`, `APP_SETUP_TOKEN`, and `APP_METRICS_TOKEN` are secrets. Do not commit them, place them in image layers, print them in logs, or reuse the examples in `.env.example`. Losing the master key makes encrypted channel secrets unrecoverable. Database backups do not contain it.

## Runtime Settings

Administrators manage these settings from the application. Changes take effect without restarting the service:

```json
{
  "retention": { "completed_days": 7, "dead_days": 30, "audit_days": 90 },
  "queue": { "max_pending_deliveries": 200000, "max_open_digest_buckets": 10000 },
  "storage": {
    "max_database_bytes": 5368709120,
    "min_free_disk_bytes": 2147483648,
    "min_free_disk_percent": 10
  },
  "outbound": {
    "allow_private_webhooks": false,
     "use_outbound_proxy": false,
    "proxy_url": ""
  },
  "ui": { "timezone": "Asia/Shanghai" }
}
```

Storage thresholds activate ingest protection and readiness failure; they are not advisory limits. When enabled, the outbound HTTP proxy is used by HTTP notification providers and Generic Webhook. It does not bypass Generic Webhook private-target protection.

## Container Setup

Start with `.env.example`, set a freshly generated `APP_SETUP_TOKEN`, and pin `NOTIFYRELAY_VERSION`. The Compose file uses a named volume and publishes port 8080 on the host loopback address for a same-host proxy; it does not include TLS. Place it behind a controlled HTTPS proxy and prevent untrusted clients from connecting directly to the backend port. The proxy must overwrite `Host`, `X-Forwarded-Proto`, and `X-Forwarded-For`; the last header must contain one client IP rather than a proxy chain.

## Cloudflare Turnstile

管理员可在“系统设置 > 登录安全”中动态启用 Cloudflare Turnstile。启用后，普通管理员登录必须完成挑战；首次初始化和已有会话不受影响。服务端验证请求使用全局出站 HTTP 代理设置，Cloudflare 验证服务不可达时登录会被拒绝。

Site Key 会公开给登录页。Secret Key 不通过 API、审计或日志回显，但按当前存储策略以明文写入 SQLite `app_settings`，因此数据库和备份的读取者可以获得该密钥。
