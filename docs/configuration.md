# 配置参考

[返回首页](../README.md) · [部署指南](deployment.md) · [通知通道](providers.md) · [安全策略](../SECURITY.md)

NotifyRelay 的配置分为两类：启动时生效的**进程配置**（环境变量 / 命令行参数，修改需重启），以及在控制台实时修改生效的**运行时设置**（保存在所选数据库中）。

## 进程配置

`notifyd serve` 和 `notifyd agent` 启动时读取环境变量，命令行参数优先级更高。Compose 仅将所选 YAML 中引用的变量传入容器，示例见 [.env.example](../.env.example)。

### 常用服务配置

| 环境变量 | 命令行参数 | 默认值 | 用途 |
|---|---|---|---|
| `APP_BIND` | `--bind` | `0.0.0.0:8080` | HTTP 监听地址 |
| `APP_DATA_DIR` | `--data-dir` | `./data` | 主节点数据目录，存放主密钥、备份、升级文件及 SQLite 数据库。Agent 默认 `./agent-data`，容器内为 `/data` |
| `APP_SETUP_TOKEN` | `--setup-token` | 空 | 监听非回环地址时首次创建管理员所需令牌 |
| `APP_TIMEZONE` | `--timezone` | `Asia/Shanghai` | 初始时区（IANA 名称） |
| `APP_LOG_LEVEL` | `--log-level` | `info` | 日志级别：`debug`、`info`、`warn`、`error` |
| `APP_LOG_FORMAT` | `--log-format` | `json` | 结构化 JSON 日志 |
| `APP_METRICS_TOKEN` | `--metrics-token` | 空 | 设置后抓取 `/metrics` 需携带 Bearer 令牌 |
| `APP_MASTER_KEY` | `--master-key` | 自动生成文件 | 32 字节随机主密钥的 Base64 编码 |
| `APP_ALLOW_PRIVATE_WEBHOOK_TARGETS` | `--allow-private-webhook-targets` | `false` | Webhook、群机器人和自建推送服务访问私网的初始开关 |
| `APP_INGEST_MEMORY_BUDGET_MIB` | 无 | 空 | 主服务接入预算，16–4096 MiB，覆盖自动值与控制台设置 |

### 接入内存预算

在「系统设置 → 队列与存储」查看生效预算、估算占用、来源和启动时检测到的限制。Linux 会读取当前进程所在 cgroup v1/v2 及可见父级的最小内存限制。自动预算取该限制的 18.75%、Go 运行时软限制 `GOMEMLIMIT` 的 25% 和 256 MiB 中的最小值。计算时忽略无限制的项。两项都没有已知限制时默认 48 MiB，检测失败会单独标注。

没有检测到外部限制时，可在控制台填写 16–4096 MiB 或恢复自动。保存后新请求使用新额度，已接收请求继续处理。有外部限制或环境变量覆盖时该项只读。可在部署环境设置 `APP_INGEST_MEMORY_BUDGET_MIB=64` 并重启主服务。使用 Compose 时修改 `.env` 后运行 `docker compose up -d` 重新创建主服务。清除覆盖后重新按上述规则选择预算。

预算包含请求解码、排队中的消息、路由展开和渲染后的载荷估算。为数据库、投递和其他服务开销预留额外内存。`/metrics` 提供 `notifyrelay_ingest_memory_budget_bytes`、`notifyrelay_ingest_memory_used_bytes` 和 `notifyrelay_ingest_memory_rejected_total`。

### 数据库

每个主节点选择一个后端。`serve`、`doctor`、`migrate` 与 `backup create` 读取同一组环境变量。`--data-dir` 优先于 `APP_DATA_DIR`。独立 Agent 无需数据库配置。切换驱动会打开另一份数据，已有 SQLite 实例升级时请保持原设置。

| 环境变量 | 默认值 | 用途 |
|---|---|---|
| `APP_DB_DRIVER` | `sqlite` | 可选 `postgres`，使用 PostgreSQL 16 或更高版本 |
| `APP_DATABASE_URL` 或 `APP_DATABASE_URL_FILE` | 空 | PostgreSQL 业务连接 URL 或存放 URL 的文件路径，二选一 |
| `APP_DATABASE_MAINTENANCE_URL` 或 `APP_DATABASE_MAINTENANCE_URL_FILE` | 使用业务连接 | 迁移、授权、备份和恢复。主机、端口与数据库名必须和业务连接一致 |
| `APP_DB_MAX_OPEN_CONNS` | `20` | PostgreSQL 业务池最大连接数，至少 1。主服务锁和维护连接另计 |
| `APP_DB_MAX_IDLE_CONNS` | `20` | 未设置时取 20 和最大连接数中的较小值。允许 0 至最大连接数，0 表示不保留空闲连接 |

连接串仅通过环境变量或文件提供。远程连接需要 `sslmode=verify-full`。详见 [PostgreSQL 部署与恢复](postgresql.md)。

### Docker Compose 变量

在 `.env` 中配置以下变量，修改后执行 `docker compose up -d`（远端 Agent 执行 `docker compose -f compose.agent.yaml up -d agent`）生效：

| 变量 | 默认值 | 用途 |
|---|---|---|
| `NOTIFYRELAY_VERSION` | `latest` | 镜像标签 |
| `NOTIFYRELAY_POSTGRES_IMAGE` | 标准标签追加 `-pg16` | 使用 `compose.postgres.yaml` 时主服务的完整镜像名 |
| `NOTIFYRELAY_POSTGRES_CONFIG_DIR` | `./.env.postgres` | 只读挂载到主服务的 PostgreSQL 配置目录 |
| `NOTIFYRELAY_PORT` | `8080` | 宿主机回环映射端口（绑定 `127.0.0.1`） |
| `NOTIFYRELAY_PUSH_PORT` | `26549` | 宿主机原生推送 TCP 映射端口（容器内固定 `26549`） |
| `NOTIFYRELAY_WS_PORT` | `26550` | 宿主机原生推送 WS 回源映射端口（绑定 `127.0.0.1`） |
| `NOTIFYRELAY_LOG_MAX_SIZE` | `10m` | 单个容器日志文件大小上限 |
| `NOTIFYRELAY_LOG_MAX_FILES` | `5` | 保留的容器日志文件数量 |

### Agent 与原生推送配置（按需）

| 环境变量 | 命令行参数 | 默认值 | 用途 |
|---|---|---|---|
| `APP_AGENT_SOCKET` | — | 空 | 面板提供给同机 Agent 的 Unix 套接字路径（父目录须已存在） |
| `AGENT_MASTER` | — | 独立节点必填 | 独立 Agent 的主节点地址：`unix:///绝对路径` 或 `wss://域名/api/agent/v4/connect` |
| `AGENT_JOIN_CODE` | — | 空 | 独立 Agent 首次注册或重新发码时的一次性接入码，上线后移除 |
| `APP_PUSH_ENABLED` | `--push-enabled` | `false` | 原生推送初始开关（后台保存系统设置后以数据库为准） |
| `APP_PUSH_BIND` | `--push-bind` | `0.0.0.0:26549` | 内嵌或独立 Agent 的 TCP 推送监听地址 |
| `APP_PUSH_WS_BIND` | `--push-ws-bind` | `127.0.0.1:26550` | 私有 WS 回源监听地址（Compose 容器内固定 `0.0.0.0:26550`） |
| `APP_PUSH_WS_TRUSTED_PROXIES` | `--push-ws-trusted-proxies` | `127.0.0.1/32,::1/128` | 逗号分隔的直接反代 CIDR，详见[真实来源地址](deployment.md#真实来源地址) |
| `APP_PUSH_MAX_CONNECTIONS` | `--push-max-connections` | `2000` | 最大推送连接数（含握手中，范围 `1–1000000`，需预留文件描述符） |

## 清理初始化令牌（可选）

数据库已有管理员后，初始化入口会自动永久关闭，即使保留 `APP_SETUP_TOKEN` 也无法再次创建管理员。为减少明文凭据留存，可在方便时清理（清理时请保留数据卷与数据库）：

- **Docker Compose**：从 `.env` 删除 `APP_SETUP_TOKEN`，下次执行 `docker compose up -d` 生效。
- **systemd**：从 `/etc/notifyrelay/notifyrelay.env` 删除该项，下次重启 `notifyrelay` 生效。
- **Docker 命令行**：下次重建容器时省略 `-e APP_SETUP_TOKEN`。

## 运行时设置

在控制台 **系统设置** 修改并立即生效（推送公网地址与节点代理在[节点管理](agents.md)中配置）。数据库中已保存的推送开关、时区与私网开关优先于进程环境变量。

| 字段 | 默认值 | 说明 |
|---|---:|---|
| `site_title` | NotifyRelay | 网站标题，最多 64 个字符 |
| `site_description` | 随显示位置而定 | 网站描述，最多 256 个字符 |
| `push_enabled` | `false` | 启停原生推送（关闭会断开连接，但保留绑定与离线收件箱） |
| `push_tcp_listening`、`push_ws_listening` | `false` | 只读，表示是否有在线 Agent 已启动对应监听 |
| `completed_days` | 7 | 成功/取消消息记录保留天数 |
| `dead_days` | 30 | 死信记录保留天数 |
| `audit_days` | 90 | 审计日志保留天数 |
| `max_pending_deliveries` | 200000 | 待处理与待重试任务上限 |
| `max_open_digest_buckets` | 10000 | 同时打开的摘要桶上限 |
| `max_database_bytes` | 5368709120 | SQLite 主库与 WAL 合计或 PostgreSQL 应用表与索引上限（5 GiB） |
| `min_free_disk_bytes` | 2147483648 | 磁盘最少可用空间（2 GiB） |
| `min_free_disk_percent` | 10 | 磁盘最少可用百分比 |
| `token_reveal_ttl_seconds` | 120 | 解锁令牌查看权限的有效秒数 |

> 触发存储阈值时，系统会自动限流并使 `/readyz` 返回未就绪，处理方式见[磁盘空间不足](operations.md#磁盘空间不足)。此外还可在系统设置中调整 `retry_policy`、监控采样间隔和历史保留时间。

## 网站设置

在 **系统设置 → 网站设置** 修改标题和描述。两项内容会公开显示在登录页和初始化页，并写入网页的标题与描述。请勿填写敏感信息。

登录后，侧栏顶部两行分别显示网站标题和描述，浏览器标签显示为「页面名 · 网站标题」。保存后当前页面立即更新，其他已打开的页面刷新后生效。

留空并保存可单独恢复某一项的默认值。默认标题为 NotifyRelay，登录页使用当前界面语言的默认描述，侧栏默认显示 `RELAY CONSOLE`。切换语言时自定义文案保持原样。

## 出站代理与私网目标

- **出站代理**：开启 `use_outbound_proxy` 并填写 `outbound_proxy_url`（带主机名的 HTTP/HTTPS 代理，如 `http://proxy.example.com:3128`，不支持内嵌用户名密码）。优先级为 **节点代理 > 组代理 > 全局代理**（选「直连」停止继承）。Turnstile 验证使用全局代理。
- **私网目标**开关 `allow_private_webhook_targets` 适用于通用 Webhook、钉钉、飞书、企业微信群机器人，以及 Bark、PushDeer、ntfy、Gotify 的自建服务地址。其他 HTTP 通道仅允许公网目标。代理侧同样应限制目标网段，详见[安全策略](../SECURITY.md)。

## Cloudflare Turnstile

在 **系统设置 → 登录安全** 填写 Site Key 与 Secret Key 后启用，仅对普通管理员登录生效（不影响首次初始化和已有会话）。

- 启用前请确认服务器能正常访问 Cloudflare 验证服务，否则无法登录。
- Secret Key 以明文保存在 `app_settings` 中（接口侧隐藏），请严格控制数据库与备份文件权限。
