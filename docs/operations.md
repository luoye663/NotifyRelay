# 运维指南

[返回首页](../README.md) · [部署指南](deployment.md) · [配置参考](configuration.md) · [安全策略](../SECURITY.md)

下文使用容器内的数据路径 `/data`。Linux 安装脚本使用 `/var/lib/notifyrelay`。请以服务账号操作对应数据目录，容器内的命令可通过 `docker compose exec notifyrelay /app/notifyd` 调用。

## 日常检查

`/readyz` 反映主节点的接入能力。另在「节点管理」检查各执行组的在线节点、积压、RTT 和投递成功率。整组离线时主节点仍可接收消息，待节点恢复后继续投递。

```bash
docker compose logs -f --tail=200
docker compose exec notifyrelay /app/notifyd version
docker compose exec notifyrelay /app/notifyd doctor --full --data-dir /data
docker compose exec notifyrelay /app/notifyd migrate status --data-dir /data
```

在[仅运行 Agent 的机器](deployment.md#独立部署-agent)上，用 `docker compose -f compose.agent.yaml logs --tail 200 agent` 或 `sudo journalctl -u notifyrelay-agent -n 200` 查看连接和投递日志。数据库检查在主节点执行。

| 端点 | 用途 |
|---|---|
| `/healthz` | 检查进程存活，供容器健康检查使用 |
| `/readyz` | 检查 SQLite 读写、迁移、WAL、外键、数据目录、后台组件和存储保护，返回 200 后再接入流量 |
| `/metrics` | Prometheus 指标，使用内网访问或 `APP_METRICS_TOKEN` 保护 |

通道故障可独立于服务就绪状态发生。监控时同时关注非成功请求、接入队列深度、最老积压时长、重试、死信、通道阻塞、摘要桶数量、SQLite 忙等待、WAL 增长和剩余磁盘空间。启用指标鉴权后，Prometheus 可通过 `authorization.credentials_file` 提供令牌。

### 排查投递积压

对比 `notifyrelay_queue_stage_duration_seconds` 的 `stage` 标签。

| 阶段 | 统计范围 | 排查方向 |
|---|---|---|
| `claim` | 独立领取事务，含空轮询 | SQLite 写连接等待和任务积压 |
| `send` | 一次通道调用，含配置和载荷解析 | 平台响应、网络、代理和超时 |
| `complete` | 一批结果写回，含同一事务中的补领和失败后逐条回退 | 写连接竞争、磁盘延迟和批量大小 |

合并事务只计入 `complete`。由于每批大小不同，使用 `notifyrelay_deliveries_total` 的增长速率衡量吞吐量。

## 原生推送监控

| Prometheus 指标 | 含义 |
|---|---|
| `notifyrelay_push_online` | 当前认证成功的连接数 |
| `notifyrelay_push_pending` | 未确认且仍有效的收件箱条数，查询失败返回 -1 |
| `notifyrelay_push_ack_seconds` | 入箱至首次回执提交的耗时直方图，包括离线等待时间 |
| `notifyrelay_push_events_total{event="…"}` | 按事件计数，包括 connected_tcp、connected_wss、transport_switch、paired、reconnected、heartbeat_timeout、connection_error、sync_push |

普通队列已清空但收件箱仍积压时，在「客户端 → 有积压」检查通道是否启用、设备绑定和在线状态。点击设备可查看最近通信和投递记录。集中重连时检查各 Agent 的 NAT 出口、连接上限和文件描述符限额。每个在线设备至少占用 Agent 一个 TCP 文件描述符。主节点和 Agent 各自执行连接上限检查。

管理端通过 `GET /api/admin/v1/devices` 一次读取全部原生通道和监听状态，收到 SSE 事件 `device.updated` 后刷新。在线状态取自当前会话。连接和断开时异步合并写入最近活动信息，心跳不写库。若 `activity_dropped` 或 `activity_failed` 增长，检查写队列和数据库，离线设备的历史时间可能滞后。

在「管理设备 → 连接诊断」按手机连接日志中的短编号查找同一次尝试。短编号是 `SHA-256(client_nonce)` 前 6 字节的十六进制表示，仅用于对照日志。只有收到有效 HELLO 才能关联设备，更早的失败请查握手指标与代理日志。未验证记录中的设备标识由对端声明，不能据此认定请求来自绑定手机。

`GET /api/admin/v1/channels/{id}/device` 的 `events` 按已验证和未验证分别最多返回最近 20 条。两类事件在进程内各保留最多 2048 条，重启后清空。认证期可结合 `login_auth_timeout`、`login_auth_closed`、`login_auth_ok_timeout` 等事件区分等待设备证明与发送确认时的中断。

设备管理 API 的 `agent_id` 和 `tls_version` 描述在线设备实际接入的 Agent 和 TLS 版本。主节点的指标只反映逻辑会话。TLS 握手或 WSS 升级失败时查看对应 Agent 和代理日志，核对 `Sec-WebSocket-Protocol`、系统时间和公钥指纹。WSS 周期性掉线时检查 CDN 和代理的空闲超时。代理汇聚大量设备时应[配置真实来源地址](deployment.md#真实来源地址)。

主节点数据库备份包含设备凭证密文、节点认证公钥和加密的主节点签名身份，恢复时一并恢复匹配的 `master.key`。内嵌推送身份同样由主密钥加密保存在数据库中。每个独立 Agent 需要单独保管自己的 `agent.identity` 与 `push.key`。恢复旧备份可能恢复旧的绑定和未确认状态，重新开放端口前复核解绑记录。客户端须按投递 ID 去重。保留期清理会跳过仍有效且未确认的收件箱消息。

## 在线备份

```bash
notifyd backup create --data-dir /data --output /secure/notifyrelay-20260801T120000.db
notifyd backup verify /secure/notifyrelay-20260801T120000.db
```

选择服务账号可写的受限目录及新文件名。备份使用 SQLite `VACUUM INTO`，拒绝覆盖文件和写入符号链接，完成后校验完整性与迁移记录。备份文件权限为 `0600`。控制台创建的备份位于数据目录下的 `backups/`，目录权限为 `0700`。

将校验后的备份复制到独立存储。数据库备份不含 `master.key`，须单独保存匹配的密钥。通过 `APP_MASTER_KEY` 配置时，请确认可以从密钥管理系统取回原值。

## 升级与停机

1. 核对[主节点和 Agent 的版本及身份要求](agents.md#v3-升级与通信安全)，创建并验证备份，确认主密钥可用。二进制部署在下载目录执行 `sha256sum -c SHA256SUMS`。
2. 同步更新主节点和独立 Agent，保留各自的环境文件和数据目录。
   - Compose 默认使用 `latest`，可直接拉取镜像。若已[固定镜像版本](deployment.md#固定镜像版本可选)，先在各自的 `.env` 中更新 `NOTIFYRELAY_VERSION`。主节点执行 `docker compose pull && docker compose up -d`，独立部署的 Agent 执行 `docker compose -f compose.agent.yaml pull && docker compose -f compose.agent.yaml up -d agent`。
   - 使用 systemd 时，主节点通过[安装脚本](deployment.md#linux-安装脚本systemd)指定版本。远端机器按[独立部署步骤](deployment.md#独立部署-agent)更新二进制和服务文件，执行 `sudo systemctl daemon-reload` 和 `sudo systemctl restart notifyrelay-agent`。
3. 服务启动时自动向前迁移。需要手动迁移时，停服后使用新版本运行 `notifyd migrate up --data-dir /data`。
4. 检查 `notifyd version`、`/readyz` 和 `notifyd doctor --full --data-dir /data`，确认 `integrity_check=ok`，测试 Fake 通道后恢复流量。回退旧版本时恢复升级前的备份和密钥。

手动停机可执行 `docker compose down`（保留命名卷）或 `sudo systemctl stop notifyrelay`。收到 SIGTERM 或 SIGINT 后服务退出就绪状态，停止接入，处理在途请求，停止领取新任务，等待发送结束并执行检查点。超时留下的租约由下次启动恢复。

## 离线恢复

1. 停止服务，确认没有进程使用数据目录，运行 `notifyd backup verify PATH` 校验备份。
2. 将原 `notifyrelay.db` 和关联的 `notifyrelay.db-wal`、`notifyrelay.db-shm` 一起移到数据目录之外保留，避免旧日志与恢复后的数据库混用。
3. 将备份复制为数据目录中的 `notifyrelay.db`，恢复匹配的主密钥。数据库和密钥文件由服务账号持有，权限设为 `0600`。
4. 启动一个实例，执行升级后的检查步骤，测试真实通道前先核对恢复时间点的待投递任务。

## 维护与数据保留

服务每 5 分钟及正常关闭时执行 `PRAGMA wal_checkpoint(PASSIVE)`，每日执行 `PRAGMA optimize`。在系统设置中可手动执行检查点和完整性检查。敏感操作需再次输入密码，一次性授权绑定会话，有效期为 5 分钟。

清理任务每小时运行，每个事务最多处理 1,000 条消息。成功和取消记录默认保留 7 天，死信 30 天，审计日志 90 天。幂等记录随消息清理。摘要输出存在死信时按死信期限保留，纯摘要来源消息需等关联桶全部结束并超过保留期限后清理。正在处理的任务、活动租约和未结束的摘要桶会保留。

## 磁盘空间不足

1. 查看 `notifyrelay_disk_free_bytes`、`notifyrelay_db_bytes`、`notifyrelay_wal_bytes`，检查磁盘容量、inode 和服务账号权限。数据库加 WAL 达到上限、任一剩余空间低于阈值或磁盘探测失败均会触发保护。
2. 保持接入保护，将已验证的旧备份移出当前磁盘，清理无关文件。运行中的数据库、WAL 和 SHM 需保持完整。
3. 执行 PASSIVE 检查点，持续忙时查找长时间占用的读事务。空间恢复后检查数据保留策略和数据库完整性。
4. 确认 `/readyz` 返回 200，观察接入恢复及 WAL 增长趋势。

## 调度与批量传输指标

| 主节点指标 | 含义 |
|---|---|
| `notifyrelay_queue_combined_cycles_total` | 成功提交的写回与补领事务次数，含未领到新任务的尾批 |
| `notifyrelay_queue_refill_claims_total` | 在写回事务中领取的任务数 |
| `notifyrelay_agent_batch_frames_total` | 按 `kind` 区分的双向批量帧数 |
| `notifyrelay_agent_batch_size` | 每个批量帧的条目数直方图，单帧不计入 |
| `notifyrelay_agent_routing_total` | 按组策略 `strategy` 和实际依据 `reason` 统计预留名额，含后续归还的空位 |

延迟优先的 `cold` 和 `close` 分别统计样本不足和差距过小时回退到容量优先的次数。以上指标使用固定标签集合。单个通道的样本数、耗时和当前首选节点见[性能查询接口](api.md#agent-和节点目录)。

## Agent 缓存指标

在主节点的 `/metrics` 查看 `notifyrelay_agent_cache_` 前缀指标。每个节点的已确认缓存数量也显示在「节点管理」。

- `entries` 为独立节点已确认的缓存与内嵌节点本地缓存的总数。
- `hits_total` 与 `misses_total` 分别统计主节点复用配置和首次或更新配置的任务数。可用同一时间窗口内的命中增量除以两者增量之和估算复用率。
- `configs_total`、`bytes_total` 统计下发次数和配置帧的 Protobuf 字节数，包含补发，不包含任务正文、WebSocket 与 TLS 开销。
- `invalidations_total`、`refills_total` 统计失效和租约核验通过的补发。持续补发时优先排查通道频繁变更、缓存容量和平台鉴权错误。
