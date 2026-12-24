# 配置参考

[返回首页](../README.md) · [部署指南](deployment.md) · [通知通道](providers.md) · [安全策略](../SECURITY.md)

## 进程配置

`notifyd serve` 启动时读取环境变量，命令行参数优先。修改进程配置后重启服务。Compose 使用[环境变量示例](../.env.example)，只有 [compose.yaml](../compose.yaml) 中引用的变量会影响容器。

| 环境变量 | 命令行参数 | 默认值 | 用途 |
|---|---|---|---|
| `APP_BIND` | `--bind` | `0.0.0.0:8080` | HTTP 监听地址 |
| `APP_PUSH_ENABLED` | `--push-enabled` | `false` | 推送开关的初始值，保存系统设置后以数据库为准 |
| `APP_PUSH_BIND` | `--push-bind` | `0.0.0.0:26549` | 本机 TCP 监听地址，与 HTTP 分开 |
| `APP_PUSH_WS_BIND` | `--push-ws-bind` | `127.0.0.1:26550` | 私有 WS 回源监听地址。Compose 在容器内使用 `0.0.0.0:26550` |
| `APP_PUSH_WS_TRUSTED_PROXIES` | `--push-ws-trusted-proxies` | `127.0.0.1/32,::1/128` | 以逗号分隔的直接代理 CIDR，详见[真实来源地址](deployment.md#真实来源地址) |
| `APP_PUSH_PUBLIC_ADDR` | `--push-public-addr` | 空 | 客户端连接地址的初始值，初始启用时必填，如 `push.example.org:26549` |
| `APP_PUSH_MAX_CONNECTIONS` | `--push-max-connections` | `2000` | 两端口共享，包含握手中的连接，范围 1 至 1000000，需预留系统文件描述符 |
| `APP_DATA_DIR` | `--data-dir` | `./data` | 数据库、备份和生成的主密钥所在目录，容器内为 `/data` |
| `APP_LOG_LEVEL` | `--log-level` | `info` | 可选 `debug`、`info`、`warn`、`error` |
| `APP_LOG_FORMAT` | `--log-format` | `json` | 结构化 JSON 日志 |
| `APP_MASTER_KEY` | `--master-key` | 自动生成文件 | 32 字节随机密钥的 Base64 编码 |
| `APP_SETUP_TOKEN` | `--setup-token` | 空 | 监听非回环地址时首次创建管理员所需的令牌 |
| `APP_METRICS_TOKEN` | `--metrics-token` | 空 | 设置后抓取 `/metrics` 需要 Bearer 令牌 |
| `APP_TIMEZONE` | `--timezone` | `Asia/Shanghai` | 初始时区，使用 IANA 时区名称 |
| `APP_ALLOW_PRIVATE_WEBHOOK_TARGETS` | `--allow-private-webhook-targets` | `false` | 机器人和通用 Webhook 的私网访问初始设置 |

Compose 的 `NOTIFYRELAY_VERSION` 选择镜像标签，默认 `latest`。`NOTIFYRELAY_PORT` 指定宿主机回环端口，默认 `8080`。`NOTIFYRELAY_PUSH_PORT` 指定推送的宿主机 TCP 端口，默认 `26549`，容器内固定为 `26549`。`NOTIFYRELAY_WS_PORT` 默认为 `26550`，仅绑定宿主机 `127.0.0.1`。`NOTIFYRELAY_LOG_MAX_SIZE` 和 `NOTIFYRELAY_LOG_MAX_FILES` 分别控制单个日志文件大小和保留数量，默认为 `10m` 和 `5`。修改 `.env` 后执行 `docker compose up -d --force-recreate`。

## 运行时设置

在控制台 **系统设置** 修改，保存后生效。已有的推送开关、客户端连接地址、时区和私网访问设置优先于进程提供的初始值。下表列出常用字段，容量按字节传入。

| 字段 | 默认值 | 说明 |
|---|---:|---|
| `push_enabled` | `false` | 启停所选的推送线路。关闭会断开当前设备，保留绑定和离线收件箱 |
| `push_transport_mode` | `tcp` | `tcp` 仅直连，`wss` 仅 WebSocket 回源，`auto` 同时开启，手机择一连接 |
| `push_wss_url` | 空 | WSS 和自动模式启用时必填，如 `wss://push.example.org/v2/push`。路径固定，不带用户信息、查询串或片段 |
| `push_wss_inner_tls` | `true` | 在 WSS 隧道内验证源站指纹并加密业务。改为关闭时 PUT 必须附带 `confirm_wss_proxy_access: true`，该确认字段不会保存 |
| `push_wss_max_heartbeat` | `60` | WSS 心跳上限，30 至 1200 秒，应低于代理链最短空闲超时 |
| `push_ws_bind` | `127.0.0.1:26550` | 只读，进程的 WS 监听地址 |
| `push_tcp_listening`、`push_ws_listening` | `false` | 只读，两个端口各自的实际状态 |
| `push_public_addr` | 空 | 手机可达的主机和端口，例如 `push.example.org:26549` 或 `[2001:db8::1]:26549`。TCP 和自动模式启用时必填，用于配对码及更新码 |
| `push_bind` | `0.0.0.0:26549` | 只读，进程配置指定的监听地址 |
| `push_listening` | `false` | 只读，当前进程是否正在监听推送端口 |
| `completed_days` | 7 | 成功或取消记录保留天数 |
| `dead_days` | 30 | 死信记录保留天数 |
| `audit_days` | 90 | 审计记录保留天数 |
| `max_pending_deliveries` | 200000 | 待处理与等待重试的任务上限 |
| `max_open_digest_buckets` | 10000 | 同时打开的摘要桶上限 |
| `max_database_bytes` | 5368709120 | 数据库与 WAL 合计上限，5 GiB |
| `min_free_disk_bytes` | 2147483648 | 磁盘最少可用空间，2 GiB |
| `min_free_disk_percent` | 10 | 磁盘最少可用百分比 |
| `token_reveal_ttl_seconds` | 120 | 解锁令牌查看权限的有效秒数 |

存储阈值触发时，系统限制接入并使 `/readyz` 返回未就绪。处理方法见[运维指南](operations.md)。还可在系统设置中调整 `retry_policy`、运行指标采样间隔和历史保留时间。

## 出站代理与私网目标

启用 `use_outbound_proxy`，将 `outbound_proxy_url` 设为带主机名的 HTTP 或 HTTPS 代理地址，例如 `http://proxy.example.com:3128`。地址中不能包含用户名或密码。保存后 HTTP 通道和 Turnstile 验证请求使用该代理。

`allow_private_webhook_targets` 单独控制通用 Webhook 和机器人通道的私网访问。Telegram 保留独立的地址校验，SMTP 使用邮件协议。代理端也需要限制目标地址，详见[网络部署](../SECURITY.md)。

## Cloudflare Turnstile

在 **系统设置 → 登录安全** 填写 Site Key 和 Secret Key 后启用。普通管理员登录需要通过挑战，首次初始化和已有会话不受影响。启用前请确认服务器能访问 Cloudflare 验证服务，验证服务不可达时登录会被拒绝。

Site Key 提供给登录页面。Secret Key 在 SQLite 的 `app_settings` 中以明文保存，管理接口隐藏其值。请限制数据库及备份的读取权限。
