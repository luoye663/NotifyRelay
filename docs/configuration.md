# 配置参考

[返回首页](../README.md) · [部署指南](deployment.md) · [通知通道](providers.md) · [安全策略](../SECURITY.md)

## 进程配置

`notifyd serve` 和 `notifyd agent` 启动时读取环境变量，命令行参数优先。修改进程配置后重启服务。Compose 只将所选配置文件中引用的变量传给容器。主节点使用[单进程](../compose.single.yaml)或[同机双进程](../compose.yaml)配置及[环境变量示例](../.env.example)。远端机器使用 [compose.agent.yaml](../compose.agent.yaml)，单独准备 [Agent 的环境文件](deployment.md#独立部署-agent)。

| 环境变量 | 命令行参数 | 默认值 | 用途 |
|---|---|---|---|
| `APP_AGENT_SOCKET` | — | 空 | 面板提供给同机 Agent 的 Unix 套接字路径，父目录须已存在 |
| `AGENT_MASTER` | — | 独立节点必填 | 独立 Agent 的主节点地址，使用 `unix:///绝对路径` 或 `wss://域名/api/agent/v3/connect` |
| `AGENT_JOIN_CODE` | — | 空 | 独立 Agent 首次注册或重新发码时使用，成功后移除 |
| `APP_BIND` | `--bind` | `0.0.0.0:8080` | HTTP 监听地址 |
| `APP_PUSH_ENABLED` | `--push-enabled` | `false` | 推送开关的初始值，保存系统设置后以数据库为准 |
| `APP_PUSH_BIND` | `--push-bind` | `0.0.0.0:26549` | 独立或内嵌 Agent 本机 TCP 监听地址，与 HTTP 分开 |
| `APP_PUSH_WS_BIND` | `--push-ws-bind` | `127.0.0.1:26550` | 独立或内嵌 Agent 的私有 WS 回源监听地址。Compose 在容器内使用 `0.0.0.0:26550` |
| `APP_PUSH_WS_TRUSTED_PROXIES` | `--push-ws-trusted-proxies` | `127.0.0.1/32,::1/128` | 以逗号分隔的直接代理 CIDR，详见[真实来源地址](deployment.md#真实来源地址) |
| `APP_PUSH_MAX_CONNECTIONS` | `--push-max-connections` | `2000` | 主节点限制所有设备会话，Agent 限制本站两端口连接，包含握手中的连接，范围 1 至 1000000，需预留系统文件描述符 |
| `APP_DATA_DIR` | `--data-dir` | `./data` | 面板存储数据库和主密钥。Agent 默认使用独立的 `./agent-data`，容器各自挂载独立的 `/data` |
| `APP_LOG_LEVEL` | `--log-level` | `info` | 可选 `debug`、`info`、`warn`、`error` |
| `APP_LOG_FORMAT` | `--log-format` | `json` | 结构化 JSON 日志 |
| `APP_MASTER_KEY` | `--master-key` | 自动生成文件 | 32 字节随机密钥的 Base64 编码 |
| `APP_SETUP_TOKEN` | `--setup-token` | 空 | 监听非回环地址时首次创建管理员所需的令牌。数据库已有管理员后无法再次初始化 |
| `APP_METRICS_TOKEN` | `--metrics-token` | 空 | 设置后抓取 `/metrics` 需要 Bearer 令牌 |
| `APP_TIMEZONE` | `--timezone` | `Asia/Shanghai` | 初始时区，使用 IANA 时区名称 |
| `APP_ALLOW_PRIVATE_WEBHOOK_TARGETS` | `--allow-private-webhook-targets` | `false` | 机器人和通用 Webhook 的私网访问初始设置 |

Compose 的 `NOTIFYRELAY_VERSION` 选择镜像标签，默认 `latest`。`NOTIFYRELAY_PORT` 指定宿主机回环端口，默认 `8080`。`NOTIFYRELAY_PUSH_PORT` 指定推送的宿主机 TCP 端口，默认 `26549`，容器内固定为 `26549`。`NOTIFYRELAY_WS_PORT` 默认为 `26550`，仅绑定宿主机 `127.0.0.1`。`NOTIFYRELAY_LOG_MAX_SIZE` 和 `NOTIFYRELAY_LOG_MAX_FILES` 分别控制单个日志文件大小和保留数量，默认为 `10m` 和 `5`。修改 `.env` 后在对应目录执行 `docker compose up -d`，远端 Agent 使用 `docker compose -f compose.agent.yaml up -d agent`。

## 清理初始化令牌（可选）

服务根据数据库中是否已有管理员判断能否初始化。创建管理员后，即使保留 `APP_SETUP_TOKEN` 并重启服务，也无法用它在同一数据库中再次创建管理员。服务不会自动生成令牌或改写配置文件。

如果以后用同一份配置启动空数据库，原令牌仍可用于首次初始化。为减少明文留存，建议在下次维护时清理。保留原数据卷和数据库，按部署方式操作。

- **Docker Compose** — 从 `.env` 移除 `APP_SETUP_TOKEN`，下次执行 `docker compose up -d notifyrelay` 时应用。仅编辑文件不会改变当前容器的环境变量。
- **systemd** — 从 `/etc/notifyrelay/notifyrelay.env` 移除该项，下次重启 `notifyrelay` 服务时生效。
- **Docker 命令行** — 下次重建容器时省略 `-e APP_SETUP_TOKEN`。

## 运行时设置

在控制台 **系统设置** 修改，保存后生效。推送公网地址和节点代理在[节点管理](agents.md)中设置。已有的推送开关、时区和私网访问设置优先于进程提供的初始值。下表列出常用字段，容量按字节传入。

| 字段 | 默认值 | 说明 |
|---|---:|---|
| `push_enabled` | `false` | 启停所选的推送线路。关闭会断开当前设备，保留绑定和离线收件箱 |
| `push_tcp_listening`、`push_ws_listening` | `false` | 只读，是否存在已启动对应监听器的在线 Agent |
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

启用 `use_outbound_proxy`，将 `outbound_proxy_url` 设为带主机名的 HTTP 或 HTTPS 代理地址，例如 `http://proxy.example.com:3128`。地址中不能包含用户名或密码。Turnstile 验证使用全局代理。HTTP 投递优先使用节点代理，其次为组代理，最后继承全局设置。节点或组选择直连会停止继承。

`allow_private_webhook_targets` 单独控制通用 Webhook 和机器人通道的私网访问。Telegram 保留独立的地址校验，SMTP 使用邮件协议。代理端也需要限制目标地址，详见[网络部署](../SECURITY.md)。

## Cloudflare Turnstile

在 **系统设置 → 登录安全** 填写 Site Key 和 Secret Key 后启用。普通管理员登录需要通过挑战，首次初始化和已有会话不受影响。启用前请确认服务器能访问 Cloudflare 验证服务，验证服务不可达时登录会被拒绝。

Site Key 提供给登录页面。Secret Key 在 SQLite 的 `app_settings` 中以明文保存，管理接口隐藏其值。请限制数据库及备份的读取权限。
