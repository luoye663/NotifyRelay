# 运维指南

[返回首页](../README.md) · [部署指南](deployment.md) · [配置参考](configuration.md) · [安全策略](../SECURITY.md)

下文容器命令以默认路径 `/data` 为例（Linux 安装脚本对应 `/var/lib/notifyrelay`）。操作数据目录时请使用对应服务账号；容器内工具可通过 `docker compose exec notifyrelay /app/notifyd` 调用。

使用 [PostgreSQL](postgresql.md) 时，先确认 Compose 加载了 `compose.postgres.yaml`。手动执行维护命令时使用与运行版本匹配的程序、数据目录和数据库环境变量，避免意外打开默认的 SQLite 文件。

## 日常检查

```bash
# 查看主节点日志、版本、健康诊断与迁移状态
docker compose logs -f --tail=200
docker compose exec notifyrelay /app/notifyd version
docker compose exec notifyrelay /app/notifyd doctor --full --data-dir /data
docker compose exec notifyrelay /app/notifyd migrate status --data-dir /data
```

在[独立部署 Agent](deployment.md#独立部署-agent) 的机器上，使用 `docker compose -f compose.agent.yaml logs --tail 200 agent` 或 `sudo journalctl -u notifyrelay-agent -n 200` 查看日志（数据库检查仅在主节点执行）。

| 端点 | 用途 |
|---|---|
| `/healthz` | 进程存活检查（供容器健康检查使用） |
| `/readyz` | 检查数据库读写、迁移、数据目录、后台组件与存储保护，SQLite 还检查 WAL 和外键，返回 `200` 后再接入流量 |
| `/metrics` | Prometheus 指标（仅限内网访问，或通过 `APP_METRICS_TOKEN` 保护） |

> `/readyz` 反映主节点接入能力，通道故障可独立发生。同时在「节点管理」关注各组在线数、积压、RTT 与成功率（整组离线时主节点仍可入队，节点恢复后继续投递）。

## 升级与停机

从旧协议首次切换到 V4 时，请按[迁移步骤](post-quantum-security.md#从旧版迁移)替换基础版本并为每台独立 Agent 重新发码。

已安装含 ML-DSA-65 发布公钥的正式版时，点击侧栏版本号[在线更新主服务](web-update.md)，再从节点管理逐台升级独立 Agent。基础镜像或安装程序与实际运行版本可能不同，维护数据库时请使用与运行版本匹配的 `notifyd`。首次接入、升级基础镜像或服务单元时按以下流程操作。

1. **升级前备份**：核对 [V4 升级与通信安全](agents.md#v4-升级与通信安全)，执行[在线备份](#在线备份)并确认匹配的 `master.key` 可用（二进制部署先用 `sha256sum --check --ignore-missing SHA256SUMS` 校验）。
2. **同步更新主节点与独立 Agent**（保留环境文件和数据目录）：
   - **Docker Compose**：默认 `latest` 直接拉取；若已[固定镜像版本](deployment.md#固定镜像版本可选)，先统一修改各处 `.env` 的 `NOTIFYRELAY_VERSION`。主节点执行 `docker compose pull && docker compose up -d`，远端 Agent 执行 `docker compose -f compose.agent.yaml pull && docker compose -f compose.agent.yaml up -d agent`。
   - **systemd**：主节点通过[安装脚本](deployment.md#linux-安装脚本systemd)指定 `--version` 原地升级；远端按[独立部署步骤](deployment.md#独立部署-agent)更新二进制并执行 `sudo systemctl daemon-reload && sudo systemctl restart notifyrelay-agent`。
3. **自动迁移与验收**：启动时自动执行向前迁移（如需手动，停服后运行 `notifyd migrate up --data-dir /data`）。依次检查 `notifyd version`、`/readyz` 和 `notifyd doctor --full --data-dir /data`（SQLite 查看 `integrity_check: ok`，PostgreSQL 查看 `application_check: ok`），测试 Fake 通道后恢复流量。回退版本需恢复升级前备份和主密钥。

> **安全停机**：执行 `docker compose down`（保留命名卷）或 `sudo systemctl stop notifyrelay`。服务收到 SIGTERM/SIGINT 后退出就绪状态、停止新接入、等待在途任务结束，SQLite 还执行检查点（超时未完成的租约在下次启动时恢复）。

## 在线备份

两种后端均可在「系统设置 → 维护与备份」中二次验证后创建备份。PostgreSQL 在后台生成 `.dump` 及 `.dump.json`，请成对保管，见[客户端要求和备份命令](postgresql.md#在线备份)。SQLite 可使用以下命令。

```bash
notifyd backup create --data-dir /data --output /secure/notifyrelay-20260801T120000.db
notifyd backup verify /secure/notifyrelay-20260801T120000.db
```

- SQLite 通过独立的只读连接执行 `VACUUM INTO`。快照包含复制开始时已提交的数据，复制期间仍可接入消息和写回投递。复制时源库和目标库各使用约 2 MiB 的页缓存预算。只读快照会推迟部分 WAL 页的复用，请为备份文件和复制期间新增的 WAL 预留磁盘空间。高写入量时可在低峰期备份，并观察 `notifyrelay_wal_bytes` 和 `notifyrelay_disk_free_bytes`。
- 备份拒绝覆盖已有文件或写入符号链接，以 `0600` 权限创建，完成后自动校验完整性与迁移记录。控制台创建的 SQLite 备份位于数据目录的 `backups/`（权限 `0700`）。
- **重要**：数据库备份**不含 `master.key`**，请将备份与匹配的 `master.key` 分开妥善保存到独立存储（若通过 `APP_MASTER_KEY` 注入，确保可从密钥管理系统取回）。每个独立 Agent 需单独保管各自的 `agent.identity` 和 `push.key`。

## 离线恢复

PostgreSQL 按[空库恢复流程](postgresql.md#离线恢复)操作。以下文件替换步骤仅适用于 SQLite。

1. 停止服务，确认无进程占用数据目录，运行 `notifyd backup verify PATH` 校验备份文件。
2. 将原 `notifyrelay.db` 及关联的 `notifyrelay.db-wal`、`notifyrelay.db-shm` **一并移出**数据目录保存，避免旧 WAL 与恢复库混用。
3. 将校验通过的备份复制为 `notifyrelay.db`，恢复匹配的 `master.key`，确保两者归属服务账号且权限为 `0600`。
4. 启动单个实例并按「升级与停机」第 3 步验收；测试真实通道前先核对恢复时间点遗留的待投递任务。

## 维护与数据保留

- PostgreSQL 由数据库服务端管理检查点和自动清理。控制台的一致性检查核对应用数据、迁移版本和索引状态。物理介质和复制状态需单独监控。
- SQLite 每 5 分钟及正常停机执行 `PRAGMA wal_checkpoint(PASSIVE)`，每日执行 `PRAGMA optimize`；控制台「系统设置」可手动触发（敏感操作需二次密码验证，授权 5 分钟有效）。
- 数据清理每小时独立运行，默认保留成功和取消消息 **7 天**、死信 **30 天**、审计日志 **90 天**。幂等记录随消息清理，含死信的摘要桶按死信保留。在途任务、活跃租约和未过期的未确认推送受保护。
- [清理器](../internal/maintenance/retention.go)按更新时间和 ID 分页读取终态记录，每批最多 256 个候选，删除前重新校验资格。遇到前台写入积压或数据库连接竞争，会先让出 20 ms，并将下一批缩至 32 个候选。PostgreSQL 会跳过已锁定的行，后续清理周期再检查。

## 磁盘空间不足

数据库用量触及上限、剩余空间低于阈值或探测失败时，系统触发接入保护，`/readyz` 返回未就绪。

PostgreSQL 的 `notifyrelay_db_bytes` 统计本应用 schema 的表、索引和 TOAST，`notifyrelay_disk_free_bytes` 统计主服务本地卷。请同时检查数据库服务器的可用空间、WAL 增长和自动清理情况。恢复时留下的隔离 schema 也占用远端空间。

SQLite 按以下步骤排查。

1. 查看 `notifyrelay_disk_free_bytes`、`notifyrelay_db_bytes`、`notifyrelay_wal_bytes`，检查磁盘容量、inode 与目录权限。
2. 保持接入保护，将已验证的旧备份移至外部存储并清理无关文件（**切勿删除**运行中的 `.db` / `-wal` / `-shm`）。
3. 执行 PASSIVE 检查点（持续忙时排查长读事务），空间恢复后复核数据保留策略与数据库完整性。
4. 确认 `/readyz` 恢复 `200` 并观察 WAL 增长趋势。

## 监控指标与进阶排查

接入写入耗时在 SQLite 使用 `notifyrelay_sqlite_write_duration_seconds`，在 PostgreSQL 使用 `notifyrelay_postgres_write_duration_seconds`。`notifyrelay_sqlite_busy_total` 与 `notifyrelay_wal_bytes` 仅在 SQLite 模式发布。

### 排查接入延迟

| 指标 | 如何判断 |
|---|---|
| `notifyrelay_ingest_stage_duration_seconds{stage="queue"}` | 每个请求从提交到准备开始的等待时间，结合 `notifyrelay_ingest_queue_depth` 看待处理请求数 |
| `notifyrelay_ingest_stage_duration_seconds{stage="route"}`、`stage="render"` | 每个请求累计的目标解析和模板渲染时间，结合批大小和每条消息展开的目标数排查 |
| `notifyrelay_ingest_stage_duration_seconds{stage="persist"}` | 每次合并写入耗时，含容量检查、连接等待和确认提交 |
| `go_sql_wait_count_total`、`go_sql_wait_duration_seconds_total` | 连接池累计等待次数和秒数。按 `db_name` 比较速率，SQLite 分 `read` 和 `write`，PostgreSQL 为 `shared` |
| `notifyrelay_ingest_memory_used_bytes`、`notifyrelay_ingest_memory_budget_bytes` | 比较在途预留和[生效预算](configuration.md#接入内存预算)。进程和数据库实际内存还包含其他开销 |
| `notifyrelay_ingest_memory_rejected_total` | `reason="request"` 需要拆小请求或减少目标，`reason="busy"` 需要降低并发并退避重试 |

容器接近内存上限时，同时检查 [cgroup v2 内存统计](https://docs.kernel.org/admin-guide/cgroup-v2.html#memory-interface-files)。`memory.stat` 中的 `anon`、`file` 和 `sock` 分别反映匿名内存、文件缓存和网络缓冲。若 `memory.events` 中的 `max` 持续增加，请结合这些分项判断压力来源。大请求并发上传时，可减小请求批次、降低并发，或让客户端[等待 `100 Continue`](api.md#响应与排错) 后再发正文，减少无效上传。

概览、趋势和摘要统计从采样开始最多复用 60 秒。控制台按服务端给出的剩余时间刷新，各时间范围独立采样。告警仍即时通知，接入容量检查和明细查询直接读取当前状态。

### 排查投递积压

通过 `notifyrelay_queue_stage_duration_seconds` 的 `stage` 标签定位瓶颈（吞吐量用 `notifyrelay_deliveries_total` 速率衡量，因批大小会变化）：

| 阶段 | 统计范围 | 排查方向 |
|---|---|---|
| `claim` | 领取任务事务（含空领取） | 数据库锁等待、连接池等待与任务积压 |
| `send` | 单次通道调用（含配置与载荷解析） | 外部平台响应、网络、代理与超时 |
| `complete` | 批量写回结果（含同事务补领及失败逐条回退） | 写连接竞争、磁盘 IO、批量大小及 PostgreSQL 往返延迟 |

到期的通知会立即失去领取资格。后台清理器将等待中的过期任务标记为已取消，同时释放队列容量。正常负载下目标为 1 秒内更新，集中到期时可能更久。清理完成前，队列容量上限仍会计入这些任务，接近上限时可能暂时拒绝新消息。

| 指标 | 如何判断 |
|---|---|
| `notifyrelay_queue_expired_total` | 后台累计取消的等待任务数，增加表示清理在推进 |
| `notifyrelay_queue_expiry_lag_seconds` | 最近一次检查时，最早到期且仍在等待的任务已过期多少秒。清空后归零 |
| `notifyrelay_scheduler_runs_total{component="queue",outcome="expiry_error"}` | 清理调度或事务失败次数。持续增加时，结合 `pending expiry failed` 日志排查数据库锁等待与连接状态 |

PostgreSQL 模式出现 `delivery commit uncertain` 或 `queue transaction commit outcome unknown` 时，主服务没有收到确定的事务结果。先按投递 ID 检查状态，等待在途租约恢复，避免手动重发造成重复投递。

#### 单通道吞吐偏低

先在「投递记录」确认积压集中在哪个通道，再用下面两条 PromQL 分别看每个实例最近 5 分钟各阶段的 P95（秒）和按平台统计的成功吞吐（条/秒）。阶段数据汇总了实例内的所有通道。单通道调优时，尽量在其他通道负载稳定的时段比较。

```promql
histogram_quantile(0.95, sum by (job, instance, stage, le) (
  rate(notifyrelay_queue_stage_duration_seconds_bucket[5m])
))
```

```promql
sum by (job, instance, provider) (
  rate(notifyrelay_deliveries_total{status="success"}[5m])
)
```

- `send` 耗时高时，先检查平台配额、HTTP 429、代理和 Agent 的可用名额。提高并发可能进一步触发限流。
- `complete` 耗时高时，检查数据库往返、连接池等待和锁等待。同一通道内的发送可以并行，本批占用的通道名额要等写回提交后才能复用。增加数据库连接数无法缩短单次提交的等待时间。
- 队列空闲后突然堆积、平台耗时稳定时，检查 `claim` 和含补领的 `complete` 两个阶段。PostgreSQL 可先核对迁移是否已到 `0007`，再在备份副本查看[突发积压时的领取计划](performance-results/dual-backend.md#空队列后的突发积压)。重点比较实际回查的消息数与领取数，区分优先级排序、过期过滤和[磁盘等待](postgresql.md#持续写入与检查点)。
- 通道和平台都有余量时，保持消息大小、总请求量和速率限制一致，逐步调整 `max_concurrency`（1–64）。同时观察成功吞吐、写回 P95 和重试率。在[通道数量与并发对照](performance-results/dual-backend.md#通道数量与并发)中可分别查看固定总并发、提高单通道并发和增加总并发的影响。

同一通道的请求在不同时间结束，可能会拆成更多批次写回。用下面的 PromQL 估算每次写回处理的投递结果数，包含成功、重试和永久失败。按实例汇总，分母是 `complete` 阶段的次数。写回异常或逐条回退时，结果数会受影响。参见[固定 50 ms 发送耗时的对照](performance-results/dual-backend.md#sqlite-单通道的写回批次与吞吐波动)。

```promql
sum by (job, instance) (rate(notifyrelay_deliveries_total[5m]))
/
(
  sum by (job, instance) (
    rate(notifyrelay_queue_stage_duration_seconds_count{stage="complete"}[5m])
  ) > 0
)
```

#### PostgreSQL 连接池

在 `/metrics` 中选择 `db_name="shared"`。比较相同负载下五分钟内的变化，再按[配置参考](configuration.md#数据库)调整。

- `go_sql_max_idle_closed_total` 快速增长时，连接池在并发回落时频繁关闭连接。若下一个高峰很快到来，检查是否显式设置了过低的 `APP_DB_MAX_IDLE_CONNS`。空闲超时释放的连接单独计入 `go_sql_max_idle_time_closed_total`。
- `go_sql_wait_duration_seconds_total` 持续增长且 `go_sql_in_use_connections` 接近 `go_sql_max_open_connections` 时，检查慢查询、锁等待及数据库 CPU。数据库有余量时再逐步提高最大连接数。主服务与 PostgreSQL 共用少量 CPU 时，也应对照较小连接池下的成功吞吐和写回 P95，避免争用 CPU。单独看等待次数无法判断哪种设置更快。

### 原生推送监控

| Prometheus 指标 | 含义 |
|---|---|
| `notifyrelay_push_online` | 当前已认证在线连接数 |
| `notifyrelay_push_pending` | 未确认且有效的收件箱条数（查询失败为 `-1`） |
| `notifyrelay_push_ack_seconds` | 入箱至首次回执的耗时直方图（含离线等待） |
| `notifyrelay_push_events_total{event="…"}` | 按事件统计：`connected_tcp`、`connected_wss`、`transport_switch`、`paired`、`reconnected`、`heartbeat_timeout`、`connection_error`、`sync_push` |

> 队列已清空但收件箱仍有积压时，在 **客户端 → 有积压** 检查通道启用状态、设备绑定与在线状态。集中重连时重点检查各 Agent 的 NAT、连接上限与文件描述符限额。代理汇聚大量设备时须[配置真实来源地址](deployment.md#真实来源地址)。

<details>
<summary>连接诊断、短编号排查与恢复注意事项</summary>

- **连接诊断**：在「管理设备 → 连接诊断」按手机日志中的短编号（`SHA-256(client_nonce)` 前 6 字节十六进制）定位同一次尝试；仅收到有效 `HELLO` 才关联设备，更早失败请看握手指标与反代日志（未验证事件中的设备 ID 不可信）。
- **事件缓存**：`GET /api/admin/v1/channels/{id}/device` 分别返回最近最多 20 条已验证/未验证事件（进程内各缓存 2048 条，重启清空）。认证中断可结合 `login_auth_timeout`、`login_auth_closed`、`login_auth_ok_timeout` 判断。
- **TLS / WSS 排查**：设备 API 中的 `agent_id`、`tls_version` 反映实际接入节点与 TLS 版本。握手或升级失败核对 `Sec-WebSocket-Protocol`、系统时间与公钥指纹；周期掉线排查 CDN/代理空闲超时。
- **在线状态写入**：连接/断开异步合并写入最近活动（心跳不写库）；若 `activity_dropped` 或 `activity_failed` 增长，检查写队列与数据库。
- **旧备份恢复注意**：恢复旧备份可能还原旧绑定与未确认状态，重新开放推送端口前请复核解绑记录（客户端须按投递 ID 去重）。

</details>

### 调度与批量传输指标

<details>
<summary>展开主节点队列与 Agent V4 批量指标说明</summary>

| 主节点指标 | 含义 |
|---|---|
| `notifyrelay_queue_combined_cycles_total` | 成功提交的写回与补领事务次数（含未领到新任务的尾批） |
| `notifyrelay_queue_refill_claims_total` | 在写回事务中顺带领取的任务数 |
| `notifyrelay_agent_batch_frames_total` | 按 `kind` 区分的双向批量帧数 |
| `notifyrelay_agent_batch_size` | 批量帧条目数直方图（单条帧不计入） |
| `notifyrelay_agent_routing_total` | 按组策略 `strategy` 与依据 `reason` 统计的预留名额（含归还空位） |

`reason` 中的 `cold` 和 `close` 分别表示延迟优先因样本不足或耗时接近而回退到容量优先。单通道实时耗时与首选节点见[性能查询接口](api.md#agent-和节点目录)。

</details>

### Agent 缓存指标

在主节点 `/metrics` 查看 `notifyrelay_agent_cache_` 前缀指标（控制台「节点管理」也会显示各节点已确认缓存数）：
- `entries`：独立节点已确认缓存与内嵌节点本地缓存总数。
- `hits_total` / `misses_total`：配置复用与首次/更新下发次数，可用于估算同一时间窗口的缓存复用率。
