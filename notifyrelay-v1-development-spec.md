# NotifyRelay V1 开发规格与 Agent 执行手册

> 文档版本：1.0  
> 编写日期：2026-07-31  
> 实施目标：单机、单用户管理、可配置多推送通道、SQLite 持久化队列、Web 管理端  
> 默认项目名：`notifyrelay`  
> 默认可执行文件：`notifyd`

---

## 0. 本文档的使用方式

本文件既是产品需求文档，也是技术设计文档和编码 Agent 的执行清单。Agent 必须按“阶段 0 → 阶段 16”的顺序执行，不能跳过阶段验收。

执行约束：

1. 每完成一个阶段，运行该阶段列出的全部检查命令。
2. 检查失败时先修复，不得带着失败进入下一阶段。
3. 不允许在核心链路留下 `TODO`、空实现、硬编码密钥或仅返回假数据的接口。
4. 所有第三方平台测试默认使用本地 Fake Server；真实平台只作为人工冒烟测试。
5. 每阶段完成后更新 `docs/agent-progress.md`，记录：完成项、变更文件、执行过的命令、测试结果、未解决风险。
6. 所有依赖必须锁定版本并提交 `go.sum` 与 `pnpm-lock.yaml`。
7. 任何日志、错误响应、审计记录中都不得出现 Bot Token、Webhook URL、SMTP 密码、签名密钥或完整 API Token。
8. 对本文档未明确的小问题，优先选择“依赖少、标准库优先、短事务、可测试、可回滚”的实现。

最终交付必须满足：

```bash
git clone <repo>
cd notifyrelay
make bootstrap
make check
make build
./dist/notifyd serve --data-dir ./data
```

首次启动后，可以通过浏览器完成管理员初始化、通道配置、测试发送、路由配置和 API Token 创建。

---

## 1. 产品目标

NotifyRelay 是一个轻量的自托管消息转发器。外部系统通过统一 HTTP API 提交消息，系统根据路由规则把消息异步转发到多个推送通道。

V1 必须支持：

- Telegram Bot。
- SMTP 邮件。
- 钉钉群自定义机器人。
- 飞书群自定义机器人。
- 企业微信群机器人。
- 通用 HTTP Webhook。
- 同一通道类型创建多个实例，例如多个 Telegram Bot、多个钉钉群、多个 SMTP 账户。
- Web 管理端配置所有通道、模板、路由、API Token 和系统参数。
- Schema 驱动的动态配置表单，前端不能为每个平台复制一套独立表单页面。
- SQLite WAL 持久化消息、投递任务、重试状态、配置和审计记录。
- 异步队列、租约、重试、死信、人工重放、限流、熔断和聚合摘要。
- 单条与批量消息接入 API。
- 幂等接入，避免上游重试产生重复任务。
- 消息历史、投递明细、失败原因和尝试时间线。
- 单二进制部署，前端静态资源嵌入 Go 可执行文件。
- Docker 镜像和 Docker Compose 示例。
- 数据备份、完整性检查、保留策略和运行指标。

### 1.1 V1 非目标

V1 不实现：

- Kafka、Redis、RabbitMQ 或其他外部消息队列。
- Kubernetes、多主实例或跨机器 Worker。
- 个人微信模拟登录、协议破解、桌面自动化机器人。
- 双向聊天、机器人命令处理、回调事件订阅。
- 短信、语音、移动端 App。
- 任意脚本执行或用户上传 Go/JavaScript 插件。
- OAuth2 SMTP、S/MIME、PGP 邮件签名。
- 附件上传与大文件代理。
- 严格意义上的“恰好一次”外部投递。

个人微信没有通用、稳定、适合此项目的官方机器人接口，因此 V1 只提供企业微信群机器人。后续如需微信公众号模板消息，应作为独立 Provider 开发。

### 1.2 容量边界

目标接入能力：

- 单机 2 vCPU、2 GB 内存、SSD。
- 突发或阶段性接入 300 条消息/秒。
- 单次突发至少持续 10 分钟不丢失已确认消息。
- API 单条请求和批量请求均可用，推荐高频调用方使用批量接口。

重要边界：持续 300 条/秒等于每天约 2592 万条原始消息。V1 的轻量单机定位不承诺无限期保存该体量的数据，必须依靠聚合、限流、保留策略和积压保护。若真实业务长期持续该吞吐，应重新评估存储和多节点架构。

---

## 2. 总体技术方案

### 2.1 技术栈

后端：

- Go 1.26.x。
- `net/http` + `github.com/go-chi/chi/v5`。
- `database/sql` + `modernc.org/sqlite`，不使用 ORM。
- `log/slog` 输出结构化 JSON 日志。
- `github.com/oklog/ulid/v2` 生成业务 ID。
- `golang.org/x/crypto/argon2` 处理管理员密码。
- `golang.org/x/time/rate` 作为单进程通道限流基础。
- `github.com/wneessen/go-mail` 发送 SMTP 邮件，必须使用已修复历史安全问题的版本，初始实施时锁定当前稳定版并运行 `govulncheck`。
- `github.com/prometheus/client_golang` 输出 Prometheus 指标。

前端：

- Vue 3。
- TypeScript。
- Vite 8。
- Vue Router。
- Pinia。
- Element Plus，按需导入。
- Vitest + Vue Test Utils。
- Playwright 仅用于关键管理流程的端到端冒烟测试。

构建与部署：

- Node.js 24 LTS。
- pnpm，通过 Corepack 管理。
- Makefile 统一开发命令。
- Go `embed` 嵌入 `web/dist`。
- 纯 Go SQLite 驱动，生产构建使用 `CGO_ENABLED=0`。
- 单容器运行；反向代理和 TLS 可选用 Caddy 或现有网关。

### 2.2 为什么第一版不使用 Redis

SQLite 同时保存业务记录和投递任务，可形成唯一事实源：数据库中处于 `pending` 或 `retry` 状态的任务就是待发送任务。这样避免 SQLite 与 Redis 双写不一致，也减少部署组件、故障面和恢复步骤。

SQLite WAL 允许读写并行，但同一数据库文件仍然只有一个写事务可以执行。V1 不尝试制造“多个同时写者”，而是采用：

- 一个写连接池，`MaxOpenConns=1`，显式串行化短写事务。
- 一个只读连接池，允许多个并发读取。
- 高频入站使用 5 毫秒/200 条上限的批量写协调器。
- 发送网络请求时绝不持有数据库事务。

这是稳定性设计，不是性能缺陷。

### 2.3 进程模型

V1 只有一个进程，但内部模块隔离：

```mermaid
flowchart LR
    C[调用方] -->|HTTP API| H[HTTP Server]
    H --> A[鉴权/校验/幂等]
    A --> IW[Ingest Write Coordinator]
    IW --> DB[(SQLite WAL)]
    DB --> S[Channel Schedulers]
    S --> W[Provider Workers]
    W --> TG[Telegram]
    W --> EM[SMTP]
    W --> DD[钉钉]
    W --> FS[飞书]
    W --> WX[企业微信]
    W --> WH[Generic Webhook]
    UI[Vue 管理端] --> H
    M[Maintenance] --> DB
```

### 2.4 核心原则

- HTTP 入站只在 SQLite 提交成功后返回 `202 Accepted`。
- 外部平台调用全部异步执行。
- 每个投递任务至少投递一次，允许极端崩溃窗口下重复，不允许静默丢失已提交任务。
- 平台调用和本地状态更新无法构成同一事务，因此必须接受“远端成功、本地未记成功”时的重复风险。
- 所有外部平台差异收敛到 Provider 层。
- 所有通道配置表单由后端 Schema 描述，前端通用渲染。
- 配置和模板变更不应改变已经排队的普通投递；投递记录保存渲染后的无密钥 Payload 快照。
- 密钥与非敏感配置分表存储，密钥使用 AES-256-GCM 加密。

---

## 3. 领域模型与消息生命周期

### 3.1 核心对象

- `ProviderType`：平台类型，例如 `telegram`、`smtp`、`dingtalk_robot`。
- `Channel`：具体通道实例，例如“运维 Telegram 群”“财务邮件组”。
- `Template`：消息渲染模板，可按 Provider 类型限定。
- `RoutingRule`：匹配消息并选择一个或多个目标通道。
- `Message`：外部提交的标准化原始消息。
- `Delivery`：某一条最终要发送到某个 Channel 的投递任务。
- `DeliveryAttempt`：某次真实外部调用的执行记录。
- `DigestBucket`：聚合窗口内的消息桶，关闭后生成一条摘要消息和一条 Delivery。
- `APIToken`：调用消息接入 API 的凭证及权限范围。

### 3.2 标准消息结构

```go
type MessageInput struct {
    Title          string         `json:"title"`
    Content        string         `json:"content"`
    ContentFormat  string         `json:"content_format"` // text | markdown
    Level          string         `json:"level"`          // debug | info | success | warning | error | critical
    Source         string         `json:"source"`
    RouteKey       string         `json:"route_key"`
    URL            string         `json:"url"`
    Tags           []string       `json:"tags"`
    Metadata       map[string]any `json:"metadata"`
    IdempotencyKey string         `json:"idempotency_key"`
    ScheduledAt    *time.Time     `json:"scheduled_at"`
    ExpiresAt      *time.Time     `json:"expires_at"`
    ChannelIDs     []string       `json:"channel_ids,omitempty"`
}
```

限制：

- 标题最多 256 个 Unicode 字符。
- Content UTF-8 编码，最多 64 KiB。
- Metadata JSON 编码后最多 32 KiB，最大嵌套深度 8。
- Tags 最多 32 个，每个最多 64 字符。
- URL 最多 2048 字符，仅允许 `http` 或 `https`。
- 单条 HTTP 请求体上限 1 MiB。
- 批量接口最多 500 条，整个请求体上限 10 MiB。
- `scheduled_at` 最远不超过当前时间后 30 天。
- `expires_at` 必须晚于 `scheduled_at`。

### 3.3 消息状态

```text
accepted -> routed -> completed
                 \-> partial
                 \-> failed
accepted -> aggregated
accepted -> no_route
accepted/routed -> cancelled
```

消息状态由投递任务汇总得出。普通 Delivery 的初始 `available_at_ms` 等于消息的 `scheduled_at_ms`；未提供计划时间时使用当前时间。若到领取时消息已经超过 `expires_at_ms`，任务直接取消，不调用外部平台。

- `accepted`：已入库，尚未完成路由结果落库。
- `routed`：至少生成一条普通 Delivery。
- `aggregated`：只进入一个或多个摘要桶。
- `no_route`：没有匹配目标。
- `completed`：所有 Delivery 成功或被明确跳过。
- `partial`：部分成功、部分最终失败。
- `failed`：全部最终失败。
- `cancelled`：管理员取消或消息过期。

### 3.4 Delivery 状态机

```mermaid
stateDiagram-v2
    [*] --> pending
    pending --> processing: 领取并设置租约
    retry --> processing: 到达下次重试时间
    processing --> succeeded: 平台确认成功
    processing --> retry: 可重试错误
    processing --> dead: 永久错误或达到最大次数
    processing --> retry: 租约过期恢复
    pending --> cancelled: 过期/人工取消
    retry --> cancelled: 过期/人工取消
    dead --> pending: 人工重放会创建新任务
```

禁止直接把原死信记录改成成功。人工重放必须创建新的 Delivery，并通过 `replay_of_delivery_id` 指向原记录，以保留完整历史。

---

## 4. SQLite 设计

### 4.1 数据库连接

使用两个 `*sql.DB`：

```go
type Database struct {
    Read  *sql.DB
    Write *sql.DB
}
```

写连接：

```go
writeDB.SetMaxOpenConns(1)
writeDB.SetMaxIdleConns(1)
writeDB.SetConnMaxLifetime(0)
```

读连接：

```go
readDB.SetMaxOpenConns(4)
readDB.SetMaxIdleConns(4)
readDB.SetConnMaxLifetime(0)
```

建议 DSN，实际代码必须使用 `net/url` 安全构造：

```text
file:/data/notifyrelay.db
?_journal_mode=WAL
&_synchronous=FULL
&_busy_timeout=5000
&_foreign_keys=1
&_txlock=immediate
&_dqs=0
&_pragma=cache_size(-20000)
&_pragma=temp_store(MEMORY)
&_pragma=wal_autocheckpoint(1000)
&_pragma=journal_size_limit(67108864)
```

只读连接增加 `_query_only=1`，但不设置 `_txlock=immediate`。

数据库文件必须位于本机可靠文件系统上。V1 禁止把活动 SQLite 数据库放在 NFS、SMB、对象存储挂载或多个容器同时读写的共享卷中；也禁止第二个 `notifyd` 进程使用同一数据库文件。备份必须走应用提供的在线备份流程，不能直接定时复制活动 DB 文件。

启动时必须验证：

```sql
PRAGMA journal_mode;
PRAGMA foreign_keys;
PRAGMA synchronous;
PRAGMA quick_check;
```

若 `journal_mode` 不是 `wal`、`foreign_keys` 不是 `1` 或启动时 `quick_check` 失败，`readyz` 必须失败，服务不得进入可接入状态。完整的 `PRAGMA integrity_check` 由 `doctor --full`、备份验证或人工维护执行，不能在每次健康探测中反复运行。

### 4.2 初始迁移 DDL

创建 `migrations/0001_initial.sql`，内容以以下结构为准。Agent 可以拆分迁移，但最终字段和约束不能缺失。

```sql
CREATE TABLE schema_migrations (
    version       INTEGER PRIMARY KEY,
    name          TEXT NOT NULL,
    applied_at_ms INTEGER NOT NULL
) STRICT;

CREATE TABLE app_settings (
    key           TEXT PRIMARY KEY,
    value_json    TEXT NOT NULL CHECK (json_valid(value_json)),
    updated_at_ms INTEGER NOT NULL
) STRICT;

CREATE TABLE admin_users (
    id                  TEXT PRIMARY KEY,
    username            TEXT NOT NULL COLLATE NOCASE UNIQUE,
    password_hash       TEXT NOT NULL,
    enabled             INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
    failed_login_count  INTEGER NOT NULL DEFAULT 0,
    locked_until_ms     INTEGER,
    last_login_at_ms    INTEGER,
    created_at_ms       INTEGER NOT NULL,
    updated_at_ms       INTEGER NOT NULL
) STRICT;

CREATE TABLE admin_sessions (
    id               TEXT PRIMARY KEY,
    token_hash       BLOB NOT NULL UNIQUE,
    user_id          TEXT NOT NULL REFERENCES admin_users(id) ON DELETE CASCADE,
    csrf_token_hash  BLOB NOT NULL,
    ip_address       TEXT,
    user_agent       TEXT,
    created_at_ms    INTEGER NOT NULL,
    last_seen_at_ms  INTEGER NOT NULL,
    expires_at_ms    INTEGER NOT NULL
) STRICT;
CREATE INDEX idx_admin_sessions_expiry ON admin_sessions(expires_at_ms);

CREATE TABLE api_tokens (
    id                         TEXT PRIMARY KEY,
    name                       TEXT NOT NULL,
    token_prefix               TEXT NOT NULL UNIQUE,
    token_hash                 BLOB NOT NULL UNIQUE,
    enabled                    INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
    scopes_json                TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(scopes_json)),
    allowed_channel_ids_json   TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(allowed_channel_ids_json)),
    default_route_key          TEXT,
    reject_if_no_route         INTEGER NOT NULL DEFAULT 0 CHECK (reject_if_no_route IN (0, 1)),
    rate_per_second            REAL NOT NULL DEFAULT 100 CHECK (rate_per_second > 0),
    burst                      INTEGER NOT NULL DEFAULT 200 CHECK (burst > 0),
    expires_at_ms              INTEGER,
    last_used_at_ms            INTEGER,
    created_at_ms              INTEGER NOT NULL,
    updated_at_ms              INTEGER NOT NULL,
    revoked_at_ms              INTEGER
) STRICT;

CREATE TABLE channels (
    id                    TEXT PRIMARY KEY,
    name                  TEXT NOT NULL,
    provider_type         TEXT NOT NULL,
    provider_schema_ver   INTEGER NOT NULL DEFAULT 1,
    enabled               INTEGER NOT NULL DEFAULT 0 CHECK (enabled IN (0, 1)),
    config_json           TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(config_json)),
    config_version        INTEGER NOT NULL DEFAULT 1,
    rate_per_second       REAL NOT NULL CHECK (rate_per_second > 0),
    burst                 INTEGER NOT NULL CHECK (burst > 0),
    max_concurrency       INTEGER NOT NULL DEFAULT 1 CHECK (max_concurrency BETWEEN 1 AND 64),
    timeout_ms            INTEGER NOT NULL DEFAULT 15000 CHECK (timeout_ms BETWEEN 1000 AND 120000),
    max_attempts          INTEGER NOT NULL DEFAULT 8 CHECK (max_attempts BETWEEN 1 AND 32),
    health_status         TEXT NOT NULL DEFAULT 'unknown'
                          CHECK (health_status IN ('unknown', 'healthy', 'degraded', 'error')),
    consecutive_failures  INTEGER NOT NULL DEFAULT 0,
    blocked_until_ms      INTEGER,
    last_test_at_ms       INTEGER,
    last_success_at_ms    INTEGER,
    last_error_at_ms      INTEGER,
    last_error_code       TEXT,
    last_error_message    TEXT,
    created_at_ms         INTEGER NOT NULL,
    updated_at_ms         INTEGER NOT NULL,
    archived_at_ms        INTEGER
) STRICT;
CREATE INDEX idx_channels_provider ON channels(provider_type, enabled);

CREATE TABLE channel_secrets (
    channel_id       TEXT PRIMARY KEY REFERENCES channels(id) ON DELETE CASCADE,
    cipher_version   INTEGER NOT NULL,
    nonce            BLOB NOT NULL,
    ciphertext       BLOB NOT NULL,
    updated_at_ms    INTEGER NOT NULL
) STRICT;

CREATE TABLE message_templates (
    id                   TEXT PRIMARY KEY,
    name                 TEXT NOT NULL,
    provider_type        TEXT NOT NULL,
    format               TEXT NOT NULL,
    subject_template     TEXT,
    title_template       TEXT,
    body_template        TEXT NOT NULL,
    extra_template_json  TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(extra_template_json)),
    version              INTEGER NOT NULL DEFAULT 1,
    enabled              INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
    is_builtin           INTEGER NOT NULL DEFAULT 0 CHECK (is_builtin IN (0, 1)),
    created_at_ms        INTEGER NOT NULL,
    updated_at_ms        INTEGER NOT NULL,
    archived_at_ms       INTEGER
) STRICT;
CREATE INDEX idx_templates_provider ON message_templates(provider_type, enabled);

CREATE TABLE routing_rules (
    id                TEXT PRIMARY KEY,
    name              TEXT NOT NULL,
    priority          INTEGER NOT NULL DEFAULT 100,
    enabled           INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
    stop_on_match     INTEGER NOT NULL DEFAULT 0 CHECK (stop_on_match IN (0, 1)),
    match_json        TEXT NOT NULL CHECK (json_valid(match_json)),
    created_at_ms     INTEGER NOT NULL,
    updated_at_ms     INTEGER NOT NULL
) STRICT;
CREATE INDEX idx_routing_rules_order ON routing_rules(enabled, priority, created_at_ms);

CREATE TABLE routing_rule_targets (
    id                       TEXT PRIMARY KEY,
    rule_id                  TEXT NOT NULL REFERENCES routing_rules(id) ON DELETE CASCADE,
    channel_id               TEXT NOT NULL REFERENCES channels(id),
    template_id              TEXT REFERENCES message_templates(id),
    enabled                  INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
    delivery_mode            TEXT NOT NULL DEFAULT 'immediate'
                             CHECK (delivery_mode IN ('immediate', 'digest')),
    delivery_priority        INTEGER NOT NULL DEFAULT 0,
    aggregate_window_ms      INTEGER CHECK (aggregate_window_ms BETWEEN 1000 AND 3600000),
    aggregate_key_template   TEXT,
    aggregate_max_items      INTEGER NOT NULL DEFAULT 100 CHECK (aggregate_max_items BETWEEN 1 AND 1000),
    aggregate_overflow       TEXT NOT NULL DEFAULT 'count_only'
                             CHECK (aggregate_overflow IN ('count_only', 'drop_oldest_sample')),
    max_attempts_override    INTEGER CHECK (max_attempts_override BETWEEN 1 AND 32),
    created_at_ms            INTEGER NOT NULL,
    updated_at_ms            INTEGER NOT NULL
) STRICT;
CREATE INDEX idx_rule_targets_rule ON routing_rule_targets(rule_id, enabled);
CREATE INDEX idx_rule_targets_channel ON routing_rule_targets(channel_id, enabled);

CREATE TABLE messages (
    id                    TEXT PRIMARY KEY,
    api_token_id          TEXT REFERENCES api_tokens(id),
    request_id            TEXT NOT NULL,
    source                TEXT NOT NULL DEFAULT '',
    route_key             TEXT NOT NULL DEFAULT '',
    idempotency_key       TEXT,
    idempotency_hash      TEXT,
    title                 TEXT NOT NULL DEFAULT '',
    content               TEXT NOT NULL,
    content_format        TEXT NOT NULL DEFAULT 'text'
                          CHECK (content_format IN ('text', 'markdown')),
    level                 TEXT NOT NULL DEFAULT 'info'
                          CHECK (level IN ('debug', 'info', 'success', 'warning', 'error', 'critical')),
    url                   TEXT NOT NULL DEFAULT '',
    tags_json             TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(tags_json)),
    metadata_json         TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(metadata_json)),
    matched_rules_json    TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(matched_rules_json)),
    status                TEXT NOT NULL DEFAULT 'accepted'
                          CHECK (status IN ('accepted', 'routed', 'aggregated', 'no_route', 'completed', 'partial', 'failed', 'cancelled')),
    scheduled_at_ms       INTEGER NOT NULL,
    expires_at_ms         INTEGER,
    created_at_ms         INTEGER NOT NULL,
    updated_at_ms         INTEGER NOT NULL
) STRICT;
CREATE UNIQUE INDEX ux_messages_token_idempotency
    ON messages(api_token_id, idempotency_key)
    WHERE idempotency_key IS NOT NULL;
CREATE INDEX idx_messages_created ON messages(created_at_ms DESC, id DESC);
CREATE INDEX idx_messages_status_created ON messages(status, created_at_ms DESC);
CREATE INDEX idx_messages_route_key ON messages(route_key, created_at_ms DESC);

CREATE TABLE digest_buckets (
    id                    TEXT PRIMARY KEY,
    route_target_id       TEXT NOT NULL REFERENCES routing_rule_targets(id),
    channel_id            TEXT NOT NULL REFERENCES channels(id),
    template_id           TEXT REFERENCES message_templates(id),
    aggregation_key       TEXT NOT NULL,
    window_start_ms       INTEGER NOT NULL,
    window_end_ms         INTEGER NOT NULL,
    status                TEXT NOT NULL DEFAULT 'open'
                          CHECK (status IN ('open', 'processing', 'flushed', 'cancelled', 'error')),
    item_count            INTEGER NOT NULL DEFAULT 0,
    stored_count          INTEGER NOT NULL DEFAULT 0,
    dropped_count         INTEGER NOT NULL DEFAULT 0,
    max_items             INTEGER NOT NULL,
    output_message_id     TEXT REFERENCES messages(id),
    lease_owner           TEXT,
    lease_token           TEXT,
    lease_until_ms        INTEGER,
    last_error            TEXT,
    created_at_ms         INTEGER NOT NULL,
    updated_at_ms         INTEGER NOT NULL,
    UNIQUE(route_target_id, aggregation_key, window_start_ms)
) STRICT;
CREATE INDEX idx_digest_due ON digest_buckets(status, window_end_ms);
CREATE INDEX idx_digest_lease ON digest_buckets(status, lease_until_ms);

CREATE TABLE digest_bucket_items (
    bucket_id       TEXT NOT NULL REFERENCES digest_buckets(id) ON DELETE CASCADE,
    message_id      TEXT NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    sequence_no     INTEGER NOT NULL,
    created_at_ms   INTEGER NOT NULL,
    PRIMARY KEY(bucket_id, message_id)
) STRICT;
CREATE INDEX idx_digest_items_order ON digest_bucket_items(bucket_id, sequence_no);

CREATE TABLE deliveries (
    id                       TEXT PRIMARY KEY,
    message_id               TEXT NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    channel_id               TEXT NOT NULL REFERENCES channels(id),
    template_id              TEXT REFERENCES message_templates(id),
    kind                     TEXT NOT NULL DEFAULT 'normal'
                             CHECK (kind IN ('normal', 'test', 'system')),
    replay_of_delivery_id    TEXT REFERENCES deliveries(id),
    channel_name_snapshot    TEXT NOT NULL,
    provider_type_snapshot   TEXT NOT NULL,
    channel_config_version   INTEGER NOT NULL,
    template_version         INTEGER,
    status                   TEXT NOT NULL DEFAULT 'pending'
                             CHECK (status IN ('pending', 'processing', 'retry', 'succeeded', 'dead', 'cancelled', 'skipped')),
    priority                 INTEGER NOT NULL DEFAULT 0,
    rendered_payload_json    TEXT NOT NULL CHECK (json_valid(rendered_payload_json)),
    payload_hash             TEXT NOT NULL,
    dedup_key                TEXT,
    attempt_count            INTEGER NOT NULL DEFAULT 0,
    max_attempts             INTEGER NOT NULL,
    available_at_ms          INTEGER NOT NULL,
    lease_owner              TEXT,
    lease_token              TEXT,
    lease_until_ms           INTEGER,
    first_attempt_at_ms      INTEGER,
    completed_at_ms          INTEGER,
    provider_message_id      TEXT,
    last_error_code          TEXT,
    last_error_message       TEXT,
    last_http_status         INTEGER,
    created_at_ms            INTEGER NOT NULL,
    updated_at_ms            INTEGER NOT NULL
) STRICT;
CREATE INDEX idx_deliveries_due
    ON deliveries(status, available_at_ms, priority DESC, created_at_ms);
CREATE INDEX idx_deliveries_channel_due
    ON deliveries(channel_id, status, available_at_ms, priority DESC);
CREATE INDEX idx_deliveries_lease
    ON deliveries(status, lease_until_ms);
CREATE INDEX idx_deliveries_message ON deliveries(message_id);
CREATE INDEX idx_deliveries_dead ON deliveries(status, updated_at_ms DESC);

CREATE TABLE delivery_attempts (
    id                    TEXT PRIMARY KEY,
    delivery_id           TEXT NOT NULL REFERENCES deliveries(id) ON DELETE CASCADE,
    attempt_no            INTEGER NOT NULL,
    lease_token           TEXT NOT NULL,
    started_at_ms         INTEGER NOT NULL,
    finished_at_ms        INTEGER,
    duration_ms           INTEGER,
    outcome               TEXT NOT NULL DEFAULT 'running'
                          CHECK (outcome IN ('running', 'success', 'retry', 'permanent_failure', 'abandoned', 'cancelled')),
    retryable             INTEGER CHECK (retryable IN (0, 1)),
    retry_after_ms        INTEGER,
    http_status           INTEGER,
    provider_code         TEXT,
    provider_message_id   TEXT,
    error_message         TEXT,
    response_excerpt      TEXT,
    created_at_ms         INTEGER NOT NULL,
    UNIQUE(delivery_id, attempt_no)
) STRICT;
CREATE INDEX idx_attempts_delivery ON delivery_attempts(delivery_id, attempt_no DESC);
CREATE INDEX idx_attempts_created ON delivery_attempts(created_at_ms DESC);

CREATE TABLE audit_logs (
    id                TEXT PRIMARY KEY,
    actor_type        TEXT NOT NULL CHECK (actor_type IN ('admin', 'api_token', 'system')),
    actor_id          TEXT,
    action            TEXT NOT NULL,
    resource_type     TEXT NOT NULL,
    resource_id       TEXT,
    request_id        TEXT,
    ip_address        TEXT,
    summary_json      TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(summary_json)),
    created_at_ms     INTEGER NOT NULL
) STRICT;
CREATE INDEX idx_audit_created ON audit_logs(created_at_ms DESC);
CREATE INDEX idx_audit_resource ON audit_logs(resource_type, resource_id, created_at_ms DESC);

CREATE VIRTUAL TABLE messages_fts USING fts5(
    title,
    content,
    source,
    content='messages',
    content_rowid='rowid',
    tokenize='unicode61'
);

CREATE TRIGGER messages_fts_ai AFTER INSERT ON messages BEGIN
    INSERT INTO messages_fts(rowid, title, content, source)
    VALUES (new.rowid, new.title, new.content, new.source);
END;

CREATE TRIGGER messages_fts_ad AFTER DELETE ON messages BEGIN
    INSERT INTO messages_fts(messages_fts, rowid, title, content, source)
    VALUES ('delete', old.rowid, old.title, old.content, old.source);
END;

CREATE TRIGGER messages_fts_au AFTER UPDATE OF title, content, source ON messages BEGIN
    INSERT INTO messages_fts(messages_fts, rowid, title, content, source)
    VALUES ('delete', old.rowid, old.title, old.content, old.source);
    INSERT INTO messages_fts(rowid, title, content, source)
    VALUES (new.rowid, new.title, new.content, new.source);
END;
```

### 4.3 迁移器

不得依赖外部 `sqlite3` 命令行。实现内置迁移器：

- 使用 `//go:embed migrations/*.sql`。
- 文件名格式为 `NNNN_name.sql`。
- 启动时在写连接中执行未应用迁移。
- 每个迁移在独立事务中执行。
- 迁移失败时记录错误并退出，不允许继续启动。
- 提供 `notifyd migrate status` 和 `notifyd migrate up`。
- 测试覆盖空库迁移、重复迁移和故意失败时回滚。

### 4.4 Ingest 批量写协调器

实现 `IngestWriter`：

```go
type IngestCommand struct {
    Auth      AuthContext
    Inputs    []MessageInput // 单条接口长度为 1；批量接口最多 500
    Atomic    bool           // V1 恒为 true
    ResultCh  chan IngestResult
}
```

行为：

- 缓冲队列默认容量 8192，可配置，必须有上限。
- 收到第一条后最多等待 5 毫秒。
- 常规内部批次单事务最多处理 200 条消息或 200 个命令，以先达到者为准。
- 单个公共批量请求可包含最多 500 条；若其本身超过常规内部批次上限，则作为独立事务处理，不能拆开破坏原子性。
- 达到任一条件立即提交。
- 每条命令单独返回结果；事务失败时整批返回失败。
- HTTP 只有收到事务提交成功结果后才能返回 202。
- 缓冲队列已满时返回 `503 QUEUE_INGEST_OVERLOADED`，并带 `Retry-After: 1`。
- 关闭时停止接收新命令，提交当前批次，再退出。

批处理必须分成“事务外预计算”和“短事务持久化”两部分。

事务外预计算：

1. 对每个 Command 执行完整输入校验；单个公共批量请求中任意一条失败，则整个 Command 失败。
2. 计算幂等 Hash。
3. 使用不可变的 Routing、Template、Channel 快照匹配规则。
4. 渲染 immediate 目标 Payload，计算 Payload Hash。
5. 计算 digest 目标的窗口和 Aggregation Key。
6. 预计算失败只影响所属 Command；它不会拖垮同一个内部批次中的其他调用方命令。

短事务持久化：

1. 检查幂等键；已存在且 Hash 相同的输入直接复用旧 Message。
2. 插入 `messages`。
3. 插入预渲染的 `deliveries`。
4. 对 digest 目标 UPSERT `digest_buckets` 并按上限插入样本项。
5. 更新消息状态及匹配规则 ID。
6. 写必要的审计或内部事件。
7. 提交。

事务内禁止模板编译、复杂正则编译和任何网络访问。

### 4.5 幂等语义

幂等范围为 `(api_token_id, idempotency_key)`。

- Header `Idempotency-Key` 优先于 JSON 字段。
- 计算标准化请求体 SHA-256，存入 `idempotency_hash`。
- 同一键、相同 Hash：返回已有 `message_id`，`deduplicated=true`，不创建新任务。
- 同一键、不同 Hash：返回 `409 IDEMPOTENCY_KEY_CONFLICT`。
- 默认保留期内不复用幂等键。

### 4.6 任务领取

每个未归档通道有一个 `ChannelScheduler`。启用通道可领取普通与测试任务；未启用通道只领取 `kind=test` 的任务。调度器只在有并发槽位和限流额度时领取任务，避免任务长期占用租约等待发送。

领取必须使用短事务，示意 SQL：

```sql
UPDATE deliveries
SET status              = 'processing',
    attempt_count       = attempt_count + 1,
    lease_owner         = ?,
    lease_token         = lower(hex(randomblob(16))),
    lease_until_ms      = ?,
    first_attempt_at_ms = COALESCE(first_attempt_at_ms, ?),
    updated_at_ms       = ?
WHERE id IN (
    SELECT d.id
    FROM deliveries d
    JOIN channels c ON c.id = d.channel_id
    WHERE d.channel_id = ?
      AND d.status IN ('pending', 'retry')
      AND d.available_at_ms <= ?
      AND d.attempt_count < d.max_attempts
      AND (c.enabled = 1 OR d.kind = 'test')
      AND c.archived_at_ms IS NULL
      AND (c.blocked_until_ms IS NULL OR c.blocked_until_ms <= ?)
      AND EXISTS (
          SELECT 1 FROM messages m
          WHERE m.id = d.message_id
            AND (m.expires_at_ms IS NULL OR m.expires_at_ms > ?)
      )
    ORDER BY d.priority DESC, d.available_at_ms, d.created_at_ms
    LIMIT ?
)
RETURNING *;
```

同一事务中为返回的每条任务插入一条 `delivery_attempts(outcome='running')`。提交后再把任务交给 Worker。

Delivery 租约时长取 `max(60 秒, channel.timeout + 30 秒)`，最大 180 秒；Provider 调用 Context 不能超过 Channel Timeout。这样正常请求应先超时返回，再由 Worker 更新状态，避免租约在网络调用仍运行时过早被回收。V1 不需要租约心跳。

每条任务的 `lease_token` 必须唯一。Worker 完成时只能使用以下条件更新：

```sql
WHERE id = ? AND status = 'processing' AND lease_token = ?
```

若更新影响行数为 0，说明租约已失效，Worker 只能记录告警，不能覆盖新状态。

### 4.7 租约恢复

每 30 秒运行一次恢复任务：

- 查找 `status='processing' AND lease_until_ms < now`。
- 对对应运行中 Attempt 标记 `abandoned`。
- 若 `attempt_count >= max_attempts`，Delivery 进入 `dead`。
- 否则进入 `retry`，清空租约并设置退避后的 `available_at_ms`。
- `last_error_code='LEASE_EXPIRED'`。

应用启动后必须立即执行一次恢复。

### 4.8 重试策略

默认最大 8 次，基础间隔：

```text
1s, 5s, 30s, 2m, 10m, 30m, 1h, 1h
```

每次加入 0%～30% 随机抖动。

错误分类：

- 网络连接失败、DNS 临时失败、超时：可重试。
- HTTP 408、425、429、500～599：可重试。
- HTTP 429 优先采用平台返回的 `Retry-After`。
- HTTP 400、401、403、404、422：默认永久失败。
- 平台返回 HTTP 200 但业务错误码失败时，由 Provider 分类。
- 模板渲染错误、配置缺字段、非法地址：永久失败。
- 消息已过期：`cancelled`，不是死信。

### 4.9 熔断和通道阻塞

每个 Channel Runtime 维护连续失败数：

- 连续 5 次可重试失败：打开熔断 30 秒。
- 再次失败：阻塞时间按 30 秒、1 分钟、2 分钟、5 分钟递增，最大 15 分钟。
- 成功一次后在内存中清零；`last_success_at_ms` 和健康成功状态最多每 30 秒持久化一次，避免每条成功投递都更新 Channel 行。
- 失败、熔断开启、鉴权错误和 429 阻塞需要立即持久化。
- 平台明确返回 429 时，把 `blocked_until_ms` 持久化到数据库。
- 鉴权失败时把 `health_status` 设为 `error`，新任务仍留在队列但不无限快速重试；管理员页面必须醒目提示。

### 4.10 数据保留和数据库维护

默认策略，可在系统设置修改：

- 成功或取消的消息与投递：7 天。
- 死信：30 天。
- Delivery Attempt：随 Delivery 级联删除。
- 审计日志：90 天。
- 管理员会话：过期即清理。
- 每小时清理一次，每批最多删除 1000 个 Message，避免长写事务。
- 每日执行 `PRAGMA optimize`。
- 每 5 分钟执行 `PRAGMA wal_checkpoint(PASSIVE)`。
- 不在在线高峰执行完整 `VACUUM`。
- 可选启用 `auto_vacuum=INCREMENTAL`，每日低峰执行小批 `PRAGMA incremental_vacuum(1000)`。


---

## 5. Provider 与动态配置表单设计

### 5.1 Provider 接口

平台实现必须遵循统一接口，不允许业务层直接调用平台 SDK：

```go
type Provider interface {
    Type() string
    Definition() ProviderDefinition

    DecodeConfig(publicJSON []byte, secrets map[string]string) (any, error)
    ValidateConfig(ctx context.Context, config any) error
    MigrateConfig(ctx context.Context, fromVersion int, publicJSON []byte) ([]byte, int, error)

    Render(ctx context.Context, in RenderInput, tpl CompiledTemplate) (RenderedPayload, error)
    Send(ctx context.Context, config any, payload RenderedPayload) SendResult
}

type SendResult struct {
    Success           bool
    Retryable         bool
    RetryAfter        time.Duration
    HTTPStatus        int
    ProviderCode      string
    ProviderMessageID string
    ResponseExcerpt   string
    Err               error
}
```

约束：

- `Send` 必须尊重 Context 取消和超时。
- `Send` 不访问数据库。
- `ResponseExcerpt` 最多 2048 字节，必须脱敏。
- Provider 不自行重试，重试只由队列层负责。
- Provider 不记录完整请求 URL；机器人 Webhook URL 和 Telegram token 都属于密钥。
- Provider 必须支持 Fake HTTP Server 注入，不能把 API Host 写死到不可测试的位置。

### 5.2 ProviderDefinition

```go
type ProviderDefinition struct {
    Type                 string          `json:"type"`
    DisplayName          string          `json:"display_name"`
    Description          string          `json:"description"`
    SchemaVersion        int             `json:"schema_version"`
    Capabilities         Capabilities    `json:"capabilities"`
    Form                 FormSchema      `json:"form"`
    DefaultRateLimit     RateLimitConfig `json:"default_rate_limit"`
    DefaultTimeoutMS     int             `json:"default_timeout_ms"`
    DefaultMaxAttempts   int             `json:"default_max_attempts"`
    SupportedFormats     []string        `json:"supported_formats"`
}
```

Provider Registry 在启动时注册内置 Provider。若两个 Provider 使用相同 Type，启动失败。

### 5.3 Schema 驱动表单

前端只实现一个 `DynamicForm.vue`。后端通过以下接口返回表单定义：

```http
GET /api/admin/v1/provider-types
GET /api/admin/v1/provider-types/{type}
```

表单 Schema 不直接采用完整 JSON Schema，V1 使用受控、可验证的内部规范，避免前后端引入庞大解释器。

```go
type FormSchema struct {
    Version  int           `json:"version"`
    Sections []FormSection `json:"sections"`
}

type FormSection struct {
    Key         string      `json:"key"`
    Title       string      `json:"title"`
    Description string      `json:"description,omitempty"`
    Fields      []FormField `json:"fields"`
}

type FormField struct {
    Key          string             `json:"key"`
    Label        string             `json:"label"`
    Type         string             `json:"type"`
    Required     bool               `json:"required"`
    Secret       bool               `json:"secret"`
    WriteOnly    bool               `json:"write_only"`
    Default      any                `json:"default,omitempty"`
    Placeholder  string             `json:"placeholder,omitempty"`
    Help         string             `json:"help,omitempty"`
    Options      []FormOption       `json:"options,omitempty"`
    Validation   FieldValidation    `json:"validation,omitempty"`
    VisibleWhen  *VisibilityRule    `json:"visible_when,omitempty"`
    Advanced     bool               `json:"advanced,omitempty"`
}
```

V1 字段类型：

```text
text
secret
url
email
email_list
number
switch
select
multi_select
textarea
tags
key_value
json
template
```

校验能力：

- `min_length`、`max_length`。
- `min`、`max`。
- `pattern`，仅由后端内置 Provider 定义，不接受用户提交正则作为服务器正则。
- `allowed_schemes`。
- `items_min`、`items_max`。
- `enum`。
- 条件显示 `equals`、`not_equals`、`in`。

所有字段都必须在后端再次校验。前端校验只用于用户体验。

Secret 返回格式：

```json
{
  "bot_token": {
    "is_set": true,
    "masked": "••••••••9xQ"
  }
}
```

更新规则：

- 请求不含某个 Secret：保持原值。
- Secret 值非空：替换。
- 空字符串：不代表清除。
- 明确清除使用 `clear_secret_keys` 数组。
- 列表接口永不返回 Secret 密文或明文。

### 5.4 Telegram 表单示例

```json
{
  "version": 1,
  "sections": [
    {
      "key": "connection",
      "title": "连接",
      "fields": [
        {
          "key": "bot_token",
          "label": "Bot Token",
          "type": "secret",
          "required": true,
          "secret": true,
          "write_only": true
        },
        {
          "key": "chat_id",
          "label": "Chat ID",
          "type": "text",
          "required": true,
          "secret": false
        },
        {
          "key": "message_thread_id",
          "label": "话题 ID",
          "type": "number",
          "required": false,
          "advanced": true
        }
      ]
    },
    {
      "key": "message",
      "title": "消息",
      "fields": [
        {
          "key": "parse_mode",
          "label": "解析模式",
          "type": "select",
          "default": "HTML",
          "options": [
            {"label": "HTML", "value": "HTML"},
            {"label": "MarkdownV2", "value": "MarkdownV2"},
            {"label": "纯文本", "value": ""}
          ]
        },
        {
          "key": "disable_notification",
          "label": "静默通知",
          "type": "switch",
          "default": false
        }
      ]
    }
  ]
}
```

### 5.5 自定义能力边界

“可自定义所有配置表单”在 V1 中的含义：

- 每个 Provider 的全部配置由后端 Schema 动态描述。
- 新增 Provider 时通常只新增后端 Provider 和 Schema，不新增专用前端页面。
- 通用 Webhook Provider 提供 URL、Headers、鉴权、请求模板、签名和成功判断等可配置能力。
- 管理员不能在 Web 中上传可执行代码，也不能编写任意服务器脚本。
- V1 不提供“用户创建全新 Provider 类型”的脚本插件系统。

这是为了避免远程代码执行、依赖污染和不可控的运维风险。

---

## 6. 内置 Provider 规格

### 6.1 通用消息长度策略

机器人 Provider 的 `oversize_policy` 仅支持：

- `truncate`：按平台当前限制进行 UTF-8 安全截断，追加明确的“内容已截断”标记；若原消息带 URL，优先保留 URL。
- `reject`：不发送并产生永久失败，错误码为 `PAYLOAD_TOO_LARGE`。

V1 不把超长内容自动拆成多条消息，因为分片发送到一半失败时会引入更复杂的部分成功和重复语义。邮件与 Generic Webhook 仍受系统总体 Payload 上限约束。

### 6.2 Telegram Bot

Provider Type：`telegram`

配置字段：

- `bot_token`：Secret，必填。
- `chat_id`：必填，字符串。
- `message_thread_id`：可选。
- `parse_mode`：`HTML`、`MarkdownV2` 或空。
- `disable_notification`：布尔。
- `protect_content`：布尔。
- `api_base_url`：高级选项，默认官方地址；修改时必须走 SSRF 校验。
- `proxy_url`：不在 Channel 中保存，使用全局出站代理设置。
- `oversize_policy`：`truncate` 或 `reject`，V1 不实现自动拆分。

实现要求：

- 使用 Telegram Bot API `sendMessage`。
- 测试连接可调用 `getMe`，真实测试发送仍走队列。
- 解析 `ok`、`description`、`result.message_id`。
- 对 429 解析 `parameters.retry_after`。
- Token 只能放在请求 URL 组装层，URL 不得写日志。
- HTML 与 MarkdownV2 使用不同的安全转义函数。

保守默认：

- `rate_per_second=0.9`。
- `burst=1`。
- `max_concurrency=1`。
- `timeout_ms=15000`。

这些只是初始安全值，后台允许管理员调整；平台限制可能变化，不能把默认值描述为永久事实。

### 6.3 SMTP 邮件

Provider Type：`smtp`

配置字段：

- `host`、`port`。
- `security`：`tls`、`starttls`、`plain`。
- `username`。
- `password`：Secret。
- `from_address`、`from_name`。
- `to`、`cc`、`bcc`：邮件地址列表。
- `reply_to`：可选。
- `skip_tls_verify`：V1 不提供此选项。
- `subject_prefix`：可选。
- `send_html`：布尔。

实现要求：

- 严格解析并规范化邮件地址，禁止 CR/LF Header 注入。
- 支持纯文本和 `multipart/alternative` 文本 + HTML。
- SMTP 连接、认证和发送都受 Context 超时控制。
- 单次发送默认新建连接；后续可优化连接复用，但不能作为 V1 阻塞项。
- 开发环境使用 Mailpit 进行集成测试。

默认：

- `rate_per_second=5`。
- `burst=5`。
- `max_concurrency=2`。
- `timeout_ms=30000`。

### 6.4 钉钉群自定义机器人

Provider Type：`dingtalk_robot`

配置字段：

- `webhook_url`：Secret，必填。
- `sign_secret`：Secret，可选。
- `message_type`：`text` 或 `markdown`。
- `at_mobiles`：字符串列表。
- `at_user_ids`：字符串列表。
- `at_all`：布尔。
- `oversize_policy`：`truncate` 或 `reject`。

实现要求：

- 支持关键词安全设置下的正常消息内容，不尝试绕过平台安全策略。
- 配置签名密钥时按钉钉官方算法生成时间戳与签名。
- 解析 HTTP 状态与 `errcode`/`errmsg`。
- 非零业务错误码必须分类为重试或永久失败。
- Webhook URL 永不回显。

默认使用保守限流：

- `rate_per_second=0.25`。
- `burst=1`。
- `max_concurrency=1`。

### 6.5 飞书群自定义机器人

Provider Type：`feishu_robot`

配置字段：

- `webhook_url`：Secret，必填。
- `sign_secret`：Secret，可选。
- `message_type`：`text`、`post`、`interactive`。
- `locale`：默认 `zh_cn`。
- `oversize_policy`：`truncate` 或 `reject`。

实现要求：

- 支持文本、富文本和卡片 JSON 模板。
- 配置签名密钥时按官方规则计算签名。
- 卡片 JSON 必须在保存模板和发送前校验为合法 JSON。
- 解析平台业务错误码。
- 富文本和卡片中的用户内容必须经过合适转义，不能让外部输入破坏 JSON 结构。

默认：

- `rate_per_second=0.25`。
- `burst=1`。
- `max_concurrency=1`。

### 6.6 企业微信群机器人

Provider Type：`wecom_robot`

配置字段：

- `webhook_url`：Secret，必填。
- `message_type`：`text`、`markdown`、`markdown_v2`，按实际官方接口能力实现；不支持的类型必须从 Schema 移除而不是假实现。
- `mentioned_list`。
- `mentioned_mobile_list`。
- `oversize_policy`。

实现要求：

- 解析 `errcode`、`errmsg`。
- 不实现个人微信协议或模拟登录。
- 对 `@all` 等特殊值按平台文档校验。
- 默认保守限流，允许管理员调整。

默认：

- `rate_per_second=0.25`。
- `burst=1`。
- `max_concurrency=1`。

### 6.7 通用 HTTP Webhook

Provider Type：`generic_webhook`

配置字段：

- `url`：Secret，必填。
- `method`：`POST`、`PUT`、`PATCH`。
- `content_type`。
- `headers`：键值编辑器；整个 Header Map 按 Secret 字段加密存储，因为自定义 Header 经常携带凭证。
- `auth_type`：`none`、`bearer`、`basic`、`header`。
- 相应认证密钥字段。
- `body_template`。
- `signature_type`：`none`、`hmac_sha256`。
- `signature_secret`：Secret。
- `signature_header`、`timestamp_header`。
- `success_statuses`：默认 200～299。
- `success_json_path`：可选，只支持简单点路径，不支持任意脚本表达式。
- `success_expected_value`：可选。
- `follow_redirects`：默认 false。
- `timeout_ms`。

安全要求：

- 只允许 `http` 和 `https`。
- 默认禁止 loopback、link-local、组播、云元数据地址和 RFC1918 私网地址。
- 系统设置可以显式允许私网 Webhook，但必须显示安全警告。
- 每次连接前重新解析域名并检查所有目标 IP，降低 DNS Rebinding 风险。
- 自定义 `DialContext` 在实际拨号 IP 上再次检查。
- 默认不跟随重定向；允许时，每次重定向目标都重新校验。
- 禁止关闭 TLS 证书校验。
- 配置并启用全局 HTTP Proxy 时，所有 HTTP 通知渠道与 Generic Webhook 都经代理发送。Generic Webhook 仍会验证目标 URL 和当前 DNS 解析结果，但代理执行最终 DNS 解析与连接，因此必须使用受控的出口代理。
- 响应最多读取 64 KiB。
- Body 模板最多渲染 256 KiB。
- Header 名称和值禁止 CR/LF。
- 不允许用户配置 `Host`、`Content-Length`、`Connection` 等 Hop-by-hop Header。

默认：

- `rate_per_second=10`。
- `burst=20`。
- `max_concurrency=8`。
- `timeout_ms=15000`。

---

## 7. 模板系统

### 7.1 模板引擎

使用 Go `text/template`；邮件 HTML 使用 `html/template`。不得引入可以访问文件、环境变量、网络或反射对象的方法。

可用上下文：

```go
type TemplateMessage struct {
    ID            string
    Title         string
    Content       string
    ContentFormat string
    Level         string
    Source        string
    RouteKey      string
    URL           string
    Tags          []string
    Metadata      map[string]any
    CreatedAt     time.Time
    ScheduledAt   time.Time
}

type DigestContext struct {
    Key          string
    WindowStart  time.Time
    WindowEnd    time.Time
    TotalCount   int
    StoredCount  int
    DroppedCount int
    Items        []TemplateMessage
}
```

允许函数白名单：

```text
default
join
upper
lower
trim
truncate
json
indent
date
localTime
escapeHTML
escapeMarkdownV2
escapeJSON
metadata
hasTag
```

`metadata` 只支持简单点路径，例如 `metadata "server.name"`，最大深度 8。

### 7.2 模板版本和快照

- 模板每次更新 `version + 1`。
- 普通消息在入队时完成渲染，Delivery 保存 `rendered_payload_json`、`template_version` 和 `payload_hash`。
- 已排队普通消息不受后续模板修改影响。
- 摘要桶在关闭时使用当时的模板版本渲染，并生成一个系统摘要 Message。
- 模板归档后历史 Delivery 仍可查看。

### 7.3 默认模板

每个 Provider 在第一次迁移/启动种子阶段创建内置默认模板：

- Telegram HTML。
- Telegram MarkdownV2。
- SMTP 文本与 HTML。
- 钉钉 Markdown。
- 飞书文本、Post、Card。
- 企业微信 Markdown。
- Generic Webhook JSON。
- Digest 通用摘要。

内置模板不可硬删除，可以复制后编辑。更新程序不得覆盖用户复制的模板。

### 7.4 模板预览

管理 API：

```http
POST /api/admin/v1/templates/preview
```

请求包含 Provider Type、模板草稿和示例消息。响应返回：

- 渲染后的 Payload。
- 字符/字节长度。
- 可能的截断提示。
- JSON 格式错误或平台格式校验错误。
- 不执行真实网络发送。

---

## 8. 路由规则

### 8.1 规则模型

路由规则按 `priority ASC, created_at ASC` 执行。规则命中后，根据 `stop_on_match` 决定是否继续。

`match_json` 使用受控结构：

```json
{
  "all": [
    {"field": "route_key", "op": "eq", "value": "ops"},
    {"field": "level", "op": "in", "value": ["error", "critical"]}
  ],
  "any": [
    {"field": "tags", "op": "contains", "value": "env:prod"},
    {"field": "metadata.service", "op": "eq", "value": "payment"}
  ],
  "none": [
    {"field": "source", "op": "eq", "value": "test"}
  ]
}
```

支持字段：

- `route_key`。
- `level`。
- `source`。
- `title`。
- `content`。
- `tags`。
- `metadata.<simple.path>`。

支持操作：

- `eq`、`neq`。
- `in`、`not_in`。
- `contains`。
- `prefix`、`suffix`。
- `glob`。
- `regex`，仅管理员可配置，使用 Go RE2，长度最多 256，保存时预编译。
- `exists`。

规则复杂度限制：

- 单规则最多 50 个条件。
- 最多 200 条启用规则。
- Metadata 路径最大深度 8。
- 正则最大长度 256。

### 8.2 路由快照

`RoutingRegistry` 在内存中保存不可变快照：

```go
type RoutingSnapshot struct {
    Revision int64
    Rules    []CompiledRule
}
```

- 启动时加载并编译。
- 管理端修改规则后，在数据库提交成功后重新加载完整快照。
- 使用 `atomic.Pointer` 无锁替换。
- 编译失败时拒绝保存，不能让运行快照进入半有效状态。

### 8.3 直接指定通道

消息 API 可提交 `channel_ids`，但仅在 API Token Scope 包含 `messages:send:direct`，且 Channel ID 位于 Token 的允许列表时生效。

直接指定通道和路由规则的关系：

- 默认二选一：提供 `channel_ids` 时不执行规则。
- 可通过请求参数 `also_apply_routes=true` 组合，但需要额外 Scope。
- 去重相同 Channel + Template 目标，避免同一请求生成重复任务。

### 8.4 禁用与归档通道的路由语义

- 禁用 Channel 表示“暂停发送”：已存在和新生成的普通 Delivery 都保留为待处理，但 Scheduler 不领取。
- 若管理员不希望继续为该目标创建新任务，应禁用对应 `routing_rule_target` 或路由规则，而不是只禁用 Channel。
- 归档 Channel 不允许新增目标、测试或生成新 Delivery；归档操作必须同时禁用引用它的 Rule Target，并在确认弹窗中展示影响。
- 禁用 Channel 持续产生积压时，Dashboard 必须显示告警，并受全局积压保护约束。

### 8.5 无路由处理

- 默认接受消息并标记 `no_route`，便于排查。
- API Token 可设置 `reject_if_no_route=true`；此时事务回滚并返回 `422 NO_ROUTE_MATCHED`。
- Dashboard 显示最近无路由消息数量。

---

## 9. 聚合与防消息轰炸

### 9.1 为什么 V1 必须有摘要模式

外部平台通常不允许同一目标每秒接收数百条消息。若只排队不聚合，队列会持续增长，消息在数小时后才送达，失去通知价值。

每个路由目标必须支持：

- `immediate`：一条输入生成一条 Delivery。
- `digest`：固定窗口内聚合成一条摘要 Delivery。

### 9.2 固定窗口

V1 使用 tumbling window：

```text
window_start = floor(message.scheduled_at / window_ms) * window_ms
window_end   = window_start + window_ms
```

窗口范围 1 秒～1 小时。

`aggregation_key` 由安全模板生成，默认：

```text
{{ .RouteKey }}|{{ .Level }}|{{ metadata "service" }}
```

生成后：

- 最大 256 字符。
- 空值转为 `_default`。
- 对结果计算 SHA-256 作为内部索引辅助值时，不替代原可读 Key。

### 9.3 桶写入

同一 Ingest 事务中：

1. UPSERT `digest_buckets`，`item_count + 1`。
2. 若 `stored_count < max_items`，插入 `digest_bucket_items` 并 `stored_count + 1`。
3. 超过上限时只增加 `dropped_count`，防止摘要本身无限增大。
4. 原 Message 状态设为 `aggregated`。

### 9.4 桶关闭

`DigestFlusher` 每 250 毫秒检查到期窗口：

1. 短事务领取最多 50 个到期桶，设置租约。
2. 事务外加载样本消息并渲染摘要。
3. 短事务创建系统摘要 Message、创建 Delivery、写 `output_message_id`、将桶标记 `flushed`。
4. 渲染失败时桶进入 `error`，管理端可人工重试。
5. 启动时恢复租约过期的 `processing` 桶。

### 9.5 摘要默认格式

```text
[CRITICAL] payment 告警摘要
时间窗口：2026-07-31 10:00:00 ～ 10:00:05
共收到：1486 条
展示样本：100 条
其余省略：1386 条

1. api-01 CPU 98%
2. api-02 CPU 97%
...
```

模板必须明确显示总数、样本数和省略数，不能让用户误以为只发生了样本数量的事件。

### 9.6 积压保护

系统设置默认：

- `max_pending_deliveries=200000`。
- `max_open_digest_buckets=10000`。
- `max_database_bytes=5 GiB`。
- 磁盘剩余空间低于 10% 或 2 GiB 中较大者时进入保护。

进入保护后：

- 拒绝新 immediate 消息，返回 503。
- 可选允许仍能合并到已存在摘要桶的消息。
- 管理端显示红色告警。
- 日志每分钟最多记录一次同类告警，避免日志风暴。


---

## 10. HTTP API 设计

### 10.1 通用约定

- API JSON 使用 UTF-8。
- 管理 API 前缀：`/api/admin/v1`。
- 消息接入 API 前缀：`/api/v1`。
- 所有响应包含 `X-Request-ID`。
- 时间在 API 中使用 RFC3339，数据库内部使用 Unix 毫秒。
- 列表默认 `limit=50`，最大 200。
- 消息与投递列表使用游标分页，游标由 `created_at_ms + id` 编码，不能让客户端拼 SQL。

成功响应：

```json
{
  "data": {},
  "request_id": "01J..."
}
```

错误响应：

```json
{
  "error": {
    "code": "VALIDATION_FAILED",
    "message": "请求参数不合法",
    "details": {
      "content": "长度不能超过 65536 字节"
    }
  },
  "request_id": "01J..."
}
```

生产环境错误响应不能包含堆栈、SQL、文件路径或第三方密钥。

### 10.2 消息接入 API

#### 单条提交

```http
POST /api/v1/messages
Authorization: Bearer nr_live_xxx
Idempotency-Key: optional-key
Content-Type: application/json
```

响应：

```json
{
  "data": {
    "message_id": "01J...",
    "status": "routed",
    "delivery_count": 3,
    "digest_target_count": 1,
    "deduplicated": false
  },
  "request_id": "01J..."
}
```

HTTP 状态：

- `202`：已持久化。
- `400`：JSON 不合法。
- `401`：Token 不合法。
- `403`：Scope 或 Channel 权限不足。
- `409`：幂等键冲突。
- `413`：请求过大。
- `422`：业务校验失败或配置为拒绝无路由。
- `429`：API Token 限流。
- `503`：写入队列/数据库/磁盘保护。

#### 批量提交

```http
POST /api/v1/messages/batch
```

请求：

```json
{
  "atomic": true,
  "messages": [
    {"title": "a", "content": "...", "route_key": "ops"},
    {"title": "b", "content": "...", "route_key": "ops"}
  ]
}
```

V1 只支持 `atomic=true`。任意一条校验失败则整批不写入。以后如需部分成功再新增版本，不在 V1 混合语义。

#### 查询提交结果

```http
GET /api/v1/messages/{id}
```

调用 Token 只能查看自己提交的消息，除非有管理 Scope。

### 10.3 管理员认证 API

```text
GET    /api/admin/v1/setup/status
POST   /api/admin/v1/setup
POST   /api/admin/v1/auth/login
POST   /api/admin/v1/auth/logout
GET    /api/admin/v1/auth/me
POST   /api/admin/v1/auth/password
GET    /api/admin/v1/auth/sessions
DELETE /api/admin/v1/auth/sessions/{id}
```

### 10.4 Provider 与 Channel API

```text
GET    /api/admin/v1/provider-types
GET    /api/admin/v1/provider-types/{type}

GET    /api/admin/v1/channels
POST   /api/admin/v1/channels
GET    /api/admin/v1/channels/{id}
PUT    /api/admin/v1/channels/{id}
POST   /api/admin/v1/channels/{id}/enable
POST   /api/admin/v1/channels/{id}/disable
POST   /api/admin/v1/channels/{id}/archive
POST   /api/admin/v1/channels/{id}/test
GET    /api/admin/v1/channels/{id}/health
```

创建 Channel 默认 `enabled=false`。建议流程：创建 → 队列测试发送 → 测试成功 → 启用。

测试发送必须创建系统 Message 和 `kind='test'` 的 Delivery，从而覆盖模板、队列、限流和 Provider 全链路。测试 Delivery 可以在 Channel 尚未启用时被领取，但归档 Channel 不允许测试；普通 Delivery 仍严格受启用状态约束。接口立即返回 `delivery_id`，前端通过 SSE 或轮询等待结果。

### 10.5 Template API

```text
GET    /api/admin/v1/templates
POST   /api/admin/v1/templates
GET    /api/admin/v1/templates/{id}
PUT    /api/admin/v1/templates/{id}
POST   /api/admin/v1/templates/{id}/clone
POST   /api/admin/v1/templates/{id}/archive
POST   /api/admin/v1/templates/preview
```

### 10.6 Routing API

```text
GET    /api/admin/v1/routes
POST   /api/admin/v1/routes
GET    /api/admin/v1/routes/{id}
PUT    /api/admin/v1/routes/{id}
DELETE /api/admin/v1/routes/{id}
POST   /api/admin/v1/routes/reorder
POST   /api/admin/v1/routes/test-match
```

`test-match` 输入一条示例消息，返回：

- 命中的规则。
- 每条规则的条件判断详情。
- 最终目标通道。
- immediate/digest 模式。
- 不写数据库、不发送消息。

### 10.7 API Token API

```text
GET    /api/admin/v1/api-tokens
POST   /api/admin/v1/api-tokens
PUT    /api/admin/v1/api-tokens/{id}
POST   /api/admin/v1/api-tokens/{id}/rotate
POST   /api/admin/v1/api-tokens/{id}/revoke
```

完整 Token 只在创建或轮换成功响应中出现一次。数据库只保存 SHA-256 Hash 和可识别 Prefix。

Token 的 `last_used_at_ms` 不能每个请求同步更新。认证层在内存中合并活动记录，每个 Token 最多每 60 秒写回一次，关闭时尽力 Flush；该字段仅用于管理观察，不参与安全判定。

Token 格式：

```text
nr_live_<base64url-random-32-bytes>
```

Scope：

```text
messages:send
messages:read:self
messages:send:direct
messages:send:routes-and-direct
```

### 10.8 Message、Delivery 和死信 API

```text
GET    /api/admin/v1/messages
GET    /api/admin/v1/messages/{id}
POST   /api/admin/v1/messages/{id}/cancel

GET    /api/admin/v1/deliveries
GET    /api/admin/v1/deliveries/{id}
POST   /api/admin/v1/deliveries/{id}/retry-now
POST   /api/admin/v1/deliveries/{id}/replay
POST   /api/admin/v1/deliveries/{id}/cancel

GET    /api/admin/v1/dead-letters
POST   /api/admin/v1/dead-letters/replay-batch
POST   /api/admin/v1/dead-letters/cancel-batch
```

批量操作最多 100 条，必须写审计日志。

### 10.9 系统 API

```text
GET    /healthz
GET    /readyz
GET    /metrics
GET    /api/admin/v1/dashboard
GET    /api/admin/v1/events             # SSE
GET    /api/admin/v1/settings
PUT    /api/admin/v1/settings
GET    /api/admin/v1/audit-logs
POST   /api/admin/v1/maintenance/checkpoint
POST   /api/admin/v1/maintenance/integrity-check
POST   /api/admin/v1/backups
GET    /api/admin/v1/backups
```

危险维护操作需要再次输入管理员密码或使用短期 re-auth token。

### 10.10 SSE

使用 Server-Sent Events，不引入 WebSocket：

```text
channel.test.updated
delivery.updated
queue.stats.updated
system.warning
```

要求：

- 只用于 UI 实时体验，不作为可靠事件总线。
- 断线后前端重新拉取当前状态。
- 每 20 秒发送心跳。
- 每个管理员会话最多 3 个 SSE 连接。

---

## 11. Web 管理端

### 11.1 页面清单

1. **首次初始化**
   - 设置管理员用户名和密码。
   - 显示数据目录和密钥文件备份提示。

2. **登录页**
   - 登录失败统一提示，不泄露用户名是否存在。
   - 锁定倒计时。

3. **Dashboard**
   - 最近 1 小时/24 小时接入数。
   - 成功、重试、死信数量。
   - 待处理数量和最老任务等待时间。
   - 每个通道健康状态和阻塞时间。
   - SQLite 文件、WAL 文件、磁盘空间。
   - 最近系统警告。

4. **推送通道**
   - 卡片/表格视图。
   - 按 Provider、状态、启用状态筛选。
   - 创建、编辑、克隆、测试、启用、禁用、归档。
   - 动态表单和高级设置折叠区。
   - Secret 已设置状态，不回显明文。

5. **模板**
   - Provider 类型筛选。
   - 编辑器、示例数据、实时预览。
   - 克隆内置模板。
   - 显示模板版本和引用规则数量。

6. **路由规则**
   - 拖拽排序或数字优先级。
   - all/any/none 条件构建器。
   - 目标通道、模板、immediate/digest 设置。
   - 示例消息测试命中。

7. **API Token**
   - 创建、权限、限流、允许通道、默认 Route Key。
   - 创建时一次性展示并提供复制按钮。
   - 轮换与吊销。

8. **消息历史**
   - 全文搜索、时间、状态、级别、来源、Route Key 过滤。
   - 消息详情、匹配规则、投递列表。

9. **投递任务**
   - 状态、通道、Provider、时间过滤。
   - Attempt 时间线、HTTP 状态、平台错误码、下一次重试时间。
   - 立即重试、取消、重放。

10. **死信队列**
    - 错误聚合。
    - 批量重放/取消。
    - 跳转到通道配置。

11. **摘要桶**
    - 开放、待关闭、错误桶。
    - 样本数量、丢弃计数、人工关闭或重试。

12. **系统设置**
    - 保留期、积压阈值、出站代理、是否允许私网 Webhook。
    - 默认时区，仅用于显示和模板；数据库始终 UTC。
    - 备份与维护。

13. **审计日志**
    - 登录、配置修改、Token 操作、重放、维护操作。

### 11.2 前端目录

```text
web/
  src/
    api/
      client.ts
      types.generated.ts
    components/
      DynamicForm.vue
      SecretInput.vue
      KeyValueEditor.vue
      JsonEditor.vue
      TemplateEditor.vue
      RuleBuilder.vue
      StatusBadge.vue
      DeliveryTimeline.vue
      ConfirmDangerAction.vue
    layouts/
      AdminLayout.vue
    pages/
      setup/
      auth/
      dashboard/
      channels/
      templates/
      routes/
      tokens/
      messages/
      deliveries/
      deadletters/
      digests/
      settings/
      audit/
    router/
    stores/
      auth.ts
      providers.ts
      dashboard.ts
    utils/
      date.ts
      errors.ts
      validation.ts
    App.vue
    main.ts
```

### 11.3 前端行为要求

- 所有 API 错误统一转换为用户可理解提示，并显示 Request ID。
- 对保存、删除、重放等操作防止重复点击。
- 危险操作必须确认。
- 列表过滤状态写入 URL Query，刷新后不丢失。
- 不在 LocalStorage 存管理员 Session、API Token 或通道 Secret。
- Session 使用 HttpOnly Cookie。
- 完整 API Token 只在一次性弹窗内存中存在，关闭后不可重新查看。
- JSON 编辑器 V1 使用带校验和格式化的轻量 Textarea，不引入 Monaco。
- 适配桌面和窄屏，主要面向桌面管理。
- 日期使用浏览器 `Intl.DateTimeFormat`，不额外引入大型日期库。

### 11.4 API 类型

维护 `api/openapi.yaml` 作为 API 契约。使用 `openapi-typescript` 生成前端类型到 `web/src/api/types.generated.ts`。

CI 必须检查：

```bash
pnpm --dir web api:generate
git diff --exit-code -- web/src/api/types.generated.ts
```

后端可手写 Handler，不强制生成 Server，以保持 chi 结构简单。

---

## 12. 后端模块和目录

```text
cmd/
  notifyd/
    main.go

internal/
  app/
    app.go
    lifecycle.go
  buildinfo/
  config/
  clock/
  ids/
  domain/
    message.go
    delivery.go
    channel.go
    template.go
    route.go
  storage/
    sqlite/
      database.go
      migrate.go
      tx.go
      message_store.go
      delivery_store.go
      channel_store.go
      template_store.go
      route_store.go
      auth_store.go
      maintenance.go
  ingest/
    service.go
    writer.go
    validation.go
  routing/
    registry.go
    compiler.go
    matcher.go
  templates/
    compiler.go
    renderer.go
    funcs.go
  queue/
    manager.go
    channel_scheduler.go
    worker.go
    retry.go
    lease_recovery.go
    digest_flusher.go
  providers/
    provider.go
    registry.go
    forms.go
    telegram/
    smtp/
    dingtalk/
    feishu/
    wecom/
    webhook/
    fake/
  auth/
    password.go
    session.go
    api_token.go
    middleware.go
  secrets/
    manager.go
    aesgcm.go
  httpapi/
    router.go
    middleware/
    admin/
    public/
    response/
  observability/
    logging.go
    metrics.go
    health.go
  maintenance/
    cleaner.go
    backup.go
    disk.go
  events/
    sse.go
    bus.go

migrations/
api/
web/
docs/
testdata/
```

### 12.1 依赖方向

```text
httpapi -> services -> domain/interfaces
queue   -> providers + storage interfaces
storage -> domain
providers -> domain provider contracts
```

禁止：

- Provider 导入 HTTP Handler。
- Domain 导入 SQLite、chi 或 Vue 相关代码。
- Handler 直接写 SQL。
- Storage 层调用第三方网络。
- 全局可变 Map 保存配置。

### 12.2 Store 接口

不要创建一个巨大的通用 Repository。按用例定义小接口，例如：

```go
type DeliveryStore interface {
    ClaimDue(ctx context.Context, channelID, owner string, limit int, now time.Time, leaseUntil time.Time) ([]ClaimedDelivery, error)
    Complete(ctx context.Context, result Completion) (bool, error)
    RecoverExpired(ctx context.Context, now time.Time, limit int) (int, error)
    Replay(ctx context.Context, deliveryID string, actor AuditActor) (string, error)
}
```

接口由使用者所在包定义，SQLite 实现满足它。

### 12.3 配置热更新

Channel、Template、Route、系统设置修改后：

1. 数据库事务提交。
2. Service 重新加载相应不可变快照。
3. 通过内部 Event Bus 通知 Queue Manager。
4. Channel Runtime 平滑停止旧调度器并启动新配置。
5. 已经 processing 的任务使用领取时的配置快照完成。
6. 普通 pending 任务使用已渲染 Payload，但发送连接配置使用当前 Channel 配置；若 Channel Secret 变更，后续发送使用新 Secret。

---

## 13. 安全设计

### 13.1 管理员初始化

- 当 `admin_users` 为空时才开放 Setup API。
- 默认只允许从 loopback 地址初始化。
- 若服务绑定非 loopback，必须设置 `APP_SETUP_TOKEN`，请求同时提交该 Token。
- 初始化成功后永久关闭 Setup 写接口，除非数据库被重置。
- 密码最少 12 字符，最多 128 字符。

### 13.2 密码与登录

Argon2id 初始参数：

```text
memory: 64 MiB
iterations: 3
parallelism: 2
salt: 16 bytes
key: 32 bytes
```

参数编码进 PHC 格式 Hash，后续可以升级。

登录保护：

- 同用户名和同 IP 分别限流。
- 连续 5 次失败后锁定 5 分钟。
- 错误信息不区分用户不存在和密码错误。
- 成功登录重置失败计数。

### 13.3 Session 与 CSRF

- Session Token 使用 `crypto/rand` 生成 32 字节，只保存 SHA-256 Hash。
- Cookie：`HttpOnly`、`SameSite=Strict`、Path `/`。
- HTTPS 下必须 `Secure`。
- 默认绝对有效期 12 小时，空闲有效期 2 小时。
- `last_seen_at_ms` 最多每 60 秒持久化一次，避免每个管理请求都产生写事务；内存中可维护更精确的最近活动时间。
- 修改密码后撤销该用户除当前会话外的其他会话，当前会话重新生成 CSRF Token。
- 修改请求要求 `X-CSRF-Token`，Token 与 Session 绑定。
- 登录和 Setup 接口使用 Origin/Host 校验。
- CORS 默认完全关闭，因为 Web 与 API 同源。

### 13.4 Secret 加密

主密钥：

- 优先读取 `APP_MASTER_KEY`，Base64 编码的 32 字节随机值。
- 未配置时首次启动生成 `/data/master.key`，权限 `0600`。
- 数据目录权限建议 `0700`。
- 主密钥文件和 SQLite 数据库必须一起纳入安全备份计划。
- 主密钥丢失后，通道 Secret 无法恢复。

加密：

- AES-256-GCM。
- 每次写入随机 12 字节 Nonce。
- AAD：`notifyrelay:channel:<channel-id>:provider:<provider-type>`。
- 加密内容为 Secret Map 的规范 JSON。
- 解密只发生在 Provider 配置加载时。
- 内存中的 Secret 生命周期尽量短，日志结构不得引用完整配置对象。

### 13.5 HTTP 安全 Header

至少设置：

```text
X-Content-Type-Options: nosniff
X-Frame-Options: DENY
Referrer-Policy: no-referrer
Permissions-Policy: camera=(), microphone=(), geolocation=()
Content-Security-Policy: default-src 'self'; img-src 'self' data:; connect-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'
```

### 13.6 反向代理信任

- 默认不信任任意 `X-Forwarded-*`。
- 只有 `APP_TRUSTED_PROXIES` 中的 CIDR 可以提供真实客户端 IP 和 Proto。
- Secure Cookie 判断必须基于可信代理链。

### 13.7 日志脱敏

实现统一 Redactor：

- URL Query 中 `key`、`token`、`secret`、`signature`、`password` 等字段隐藏。
- Authorization Header 永不记录。
- Bot API URL 只记录 Host 和操作名，不记录路径 Token。
- SMTP 用户名可以部分遮罩，密码永不记录。
- Provider Response 若可能回显请求内容，截断并再脱敏。
- Panic 恢复日志也不能 Dump 整个 Request。

### 13.8 供应链

CI 必须运行：

```bash
govulncheck ./...
go vet ./...
pnpm --dir web audit --prod
```

依赖升级单独提交，保留锁文件变更，不能在构建时自动漂移版本。

---

## 14. 可观测性与运维

### 14.1 日志

默认 JSON 日志字段：

```text
time
level
msg
service
version
request_id
component
message_id
delivery_id
channel_id
provider_type
attempt_no
duration_ms
error_code
```

不记录完整消息正文。调试模式可记录长度、Hash 和截断后的前 200 字符，但仍需脱敏，生产默认关闭。

### 14.2 Metrics

至少提供：

```text
notifyrelay_http_requests_total
notifyrelay_http_request_duration_seconds
notifyrelay_ingest_messages_total
notifyrelay_ingest_batch_size
notifyrelay_ingest_queue_depth
notifyrelay_deliveries_total{provider,status}
notifyrelay_delivery_duration_seconds{provider}
notifyrelay_delivery_retries_total{provider,reason}
notifyrelay_queue_pending{channel_id}
notifyrelay_queue_oldest_age_seconds{channel_id}
notifyrelay_channel_blocked{channel_id}
notifyrelay_digest_buckets_open
notifyrelay_digest_messages_total
notifyrelay_sqlite_write_duration_seconds
notifyrelay_sqlite_busy_total
notifyrelay_db_bytes
notifyrelay_wal_bytes
notifyrelay_disk_free_bytes
notifyrelay_sse_connections
```

Label 中不得包含消息 ID、错误文本或其他高基数字段。Channel ID 数量有限，可以作为 Label；若未来通道数很大再调整。

### 14.3 健康检查

`/healthz`：进程存活即 200，不执行昂贵操作。

`/readyz` 检查：

- SQLite `SELECT 1`。
- WAL/foreign_keys 启用。
- 迁移版本为最新。
- IngestWriter 正在运行且未关闭。
- Queue Manager 正在运行。
- 数据目录可写。
- 未触发严重磁盘保护。

Provider 故障不应让整个服务 `readyz` 失败，只在 Dashboard 和 Channel Health 中体现。

### 14.4 优雅关闭

接收到 SIGTERM/SIGINT：

1. 标记服务不 Ready。
2. 停止接受新的消息接入；管理只读接口可短暂继续。
3. HTTP Server 进入 Shutdown。
4. IngestWriter 提交剩余批次。
5. 停止领取新 Delivery 和 Digest Bucket。
6. 等待进行中的 Provider 调用，默认最多 30 秒。
7. 未完成任务保留租约，重启后恢复。
8. 执行一次 PASSIVE checkpoint。
9. 关闭数据库。

### 14.5 Backup

提供 CLI 和管理 API：

```bash
notifyd backup create --output /data/backups/notifyrelay-20260731.db
notifyd backup verify /data/backups/notifyrelay-20260731.db
```

实现要求：

- 使用 SQLite 在线备份 API或受控的 `VACUUM INTO`，不能直接复制正在写入的主 DB 文件。
- 输出文件名由应用生成或严格净化，禁止 SQL 注入和路径逃逸。
- 完成后对备份运行 `PRAGMA integrity_check`。
- 备份不自动包含 `master.key`；命令必须明确提示主密钥需要独立安全备份。
- 恢复流程写入 `docs/operations.md`：停止服务、验证备份、保留旧库、替换、启动、检查。


---

## 15. Agent 分阶段执行计划

### 15.1 每阶段通用完成条件

每个阶段结束前必须执行：

```bash
gofmt -w ./cmd ./internal
go test ./...
go vet ./...
pnpm --dir web lint
pnpm --dir web test --run
```

从阶段 7 起还必须执行：

```bash
go test -race ./internal/...
```

从阶段 11 起还必须执行：

```bash
pnpm --dir web build
```

最终统一为：

```bash
make check
```

Agent 必须把命令和退出码写入 `docs/agent-progress.md`。

### 阶段 0：仓库、工具链和开发约定

目标：创建可重复构建的空项目。

执行步骤：

1. 创建 Git 仓库和 Go Module。若实际远程地址未知，暂用 `github.com/yourname/notifyrelay`，并把替换位置记录在 README。
2. 创建本文档规定的目录骨架。
3. 使用 Vite Vue TypeScript 模板初始化 `web/`。
4. 安装 Vue Router、Pinia、Element Plus、Vitest、Vue Test Utils、ESLint、Prettier、Playwright、openapi-typescript。
5. 创建 `.gitignore`，忽略：`data/`、`dist/`、`web/dist/`、本地 `.env`、测试覆盖文件、SQLite `-wal`/`-shm` 文件。
6. 创建 `.editorconfig`。
7. 创建 `Makefile`，至少包含：

```text
bootstrap
fmt
lint
test
test-race
web-test
e2e
api-generate
check
build
dev
docker-build
```

8. 创建 `docs/agent-progress.md`。
9. 创建最小 GitHub Actions 或等价 CI：后端测试、前端测试、构建、govulncheck。
10. 创建 `README.md`，只写当前真实可用命令，不写尚未实现的功能。

建议命令：

```bash
mkdir notifyrelay && cd notifyrelay
git init
go mod init github.com/yourname/notifyrelay
corepack enable
pnpm create vite web --template vue-ts
pnpm --dir web install
```

验收：

```bash
go test ./...
pnpm --dir web build
```

两者成功，仓库中无 Secret 和 SQLite 文件。

推荐提交：

```text
chore: initialize repository and toolchain
```

### 阶段 1：应用骨架、配置和生命周期

目标：得到可启动、可关闭、有健康检查的 Go 服务。

执行步骤：

1. 实现 `cmd/notifyd/main.go`。
2. 支持命令：

```text
notifyd serve
notifyd version
notifyd doctor
notifyd migrate status
notifyd migrate up
notifyd backup create
notifyd backup verify
```

未实现的子命令可先返回明确的 `not implemented in current phase`，但在最终阶段前必须实现；核心 `serve/version` 本阶段完成。

3. 实现环境变量 + CLI Flag 配置，Flag 优先于环境变量。
4. 配置校验失败时打印字段级错误并退出非零。
5. 实现 `slog` JSON 日志、版本、Commit、Build Time。
6. 实现 chi Router、Request ID、Recoverer、访问日志、请求体大小限制。
7. 实现 `/healthz` 和临时 `/readyz`。
8. 实现信号处理和优雅关闭框架。
9. 创建 Clock 和 ID Generator 接口，测试可注入固定值。

最小环境变量：

```text
APP_BIND=0.0.0.0:8080
APP_DATA_DIR=./data
APP_LOG_LEVEL=info
APP_LOG_FORMAT=json
APP_PUBLIC_BASE_URL=
APP_MASTER_KEY=
APP_SETUP_TOKEN=
APP_TRUSTED_PROXIES=
APP_TIMEZONE=Asia/Shanghai
```

测试：

- 配置默认值。
- 非法端口。
- 信号关闭。
- Panic Middleware。
- Request ID 透传和生成。

验收：

```bash
go run ./cmd/notifyd serve --data-dir ./data
curl -fsS http://127.0.0.1:8080/healthz
```

推荐提交：

```text
feat: add application lifecycle and HTTP skeleton
```

### 阶段 2：SQLite、迁移和数据访问基础

目标：数据库可创建、迁移、校验和安全关闭。

执行步骤：

1. 引入并锁定 `modernc.org/sqlite`。
2. 实现安全 DSN 构造，分别创建 Read/Write DB。
3. Write Pool 设为 1 个连接，Read Pool 设为 4 个连接。
4. 实现本文 DDL 的 `0001_initial.sql`。
5. 实现嵌入式迁移器。
6. 实现 `doctor`：目录权限、磁盘空间、SQLite 版本、PRAGMA；默认执行 `quick_check`，`--full` 执行完整 `integrity_check`。
7. `/readyz` 接入数据库和迁移检查。
8. 实现事务 Helper，禁止嵌套事务假象；需要组合时显式传 `*sql.Tx`。
9. 所有 SQL 使用参数绑定，禁止拼接用户输入。
10. 建立测试数据库 Helper，每个测试使用独立临时目录，不共享文件。

测试：

- 空目录启动自动建库。
- 第二次启动不重复迁移。
- WAL、FULL、foreign_keys 生效。
- 外键约束有效。
- 迁移失败回滚。
- FTS 插入、更新、删除同步。
- 多个并发读不会阻塞短写事务。

验收：

```bash
go run ./cmd/notifyd migrate status --data-dir ./data
go run ./cmd/notifyd doctor --data-dir ./data
```

推荐提交：

```text
feat: add SQLite storage and embedded migrations
```

### 阶段 3：密钥、管理员认证和 API Token 基础

目标：管理端可安全初始化和登录，Secret 可加密保存。

执行步骤：

1. 实现 Master Key 加载/生成和权限检查。
2. 实现 AES-GCM Secret Manager，附带 AAD。
3. 实现 Argon2id PHC Hash/Verify。
4. 实现首次 Setup API。
5. 实现 Login、Logout、Me、修改密码、Session 管理。
6. 实现 Session Cookie、CSRF、Origin 校验。
7. 实现登录限流和锁定。
8. 实现 API Token 创建、Hash 验证、Scope 中间件。
9. API Token 完整值只返回一次。
10. 实现 Auth 和 Token 相关审计日志。
11. Web 创建 Setup/Login 页面和 Auth Store。

测试：

- AES-GCM 正确解密、错误 Key/AAD 失败、同明文密文不同。
- Master Key 文件权限。
- Setup 只能一次。
- 非 loopback 初始化规则。
- 密码正确/错误/锁定。
- Session 过期和 CSRF 拒绝。
- Token Hash、撤销、过期、Scope。
- 错误日志无明文 Secret。

验收：

- 浏览器完成首次初始化和登录。
- 数据库中看不到明文密码、Session Token、API Token。

推荐提交：

```text
feat: add secure admin authentication and token foundation
```

### 阶段 4：Provider Registry 和动态表单框架

目标：后端能够声明 Provider 类型，前端能够通用渲染配置表单。

执行步骤：

1. 定义 Provider、ProviderDefinition、FormSchema、SendResult 等契约。
2. 实现 Registry 和重复注册检查。
3. 实现通用 Schema 校验器。
4. 实现 `fake` Provider，用于测试成功、超时、429、5xx、永久失败。
5. 注册六个 Provider 的 Definition；真实 Send 可在后续阶段实现，但 Definition 必须完整。
6. 实现 Provider Type 管理 API。
7. 前端实现 `DynamicForm.vue`、`SecretInput.vue`、`KeyValueEditor.vue` 和 JSON 字段校验。
8. 为 DynamicForm 编写字段类型、条件显示、错误映射测试。
9. 建立 Provider Config 公开字段与 Secret 字段分离函数。
10. 实现 Schema Version 字段，为后续配置迁移留入口。

测试：

- 重复 Field Key 拒绝。
- Secret 字段不会出现在公开 Config。
- Required、URL、数字范围、条件显示后端校验。
- 前端可渲染 Telegram 示例 Schema。

验收：

- 登录后可打开“新建通道”，选择 Provider，看到动态表单。
- 当前阶段不要求保存通道。

推荐提交：

```text
feat: add provider registry and schema-driven forms
```

### 阶段 5：Channel CRUD、Secret 更新语义和测试任务入口

目标：可以安全创建多个通道实例。

执行步骤：

1. 实现 Channel Store、Service、DTO。
2. 创建通道时用 Provider Schema 分离公开配置和 Secret。
3. Secret Map 加密到 `channel_secrets`。
4. 更新实现“缺省保持、非空替换、显式清除”。
5. Provider Type 创建后不可修改；需要更换类型就新建通道。
6. 实现启用、禁用、归档和克隆。
7. 列表/详情返回 Secret Mask 状态。
8. 实现 Channel 健康字段和配置版本递增；连接配置或 Secret 发生变化时清除旧的 `blocked_until_ms`、连续失败计数，并把健康状态重置为 `unknown`。
9. 实现 Channel 管理页面。
10. 实现测试发送 API 的数据入口，暂时可以投递到 Fake Provider；不能同步调用外部网络。
11. 所有修改写审计日志，摘要只记录字段名，不记录 Secret 值。

测试：

- 多个同类型 Channel。
- Secret 保存、更新、保持、清除。
- 归档通道不能启用。
- 非法 Config 拒绝且事务不产生半条 Channel。
- 列表和审计无明文 Secret。

验收：

- Web 可创建、编辑、禁用、归档 Fake Channel。

推荐提交：

```text
feat: add channel management and encrypted configuration
```

### 阶段 6：模板编译、预览和默认模板

目标：所有消息渲染集中到安全模板系统。

执行步骤：

1. 实现模板函数白名单和编译缓存。
2. 区分 `text/template` 与邮件 `html/template`。
3. 实现 Provider 级默认模板种子，使用稳定 ID 或幂等 Seed Key。
4. 实现 Template CRUD、克隆、归档、版本递增。
5. 实现 Preview API。
6. 实现 Provider Render，当前至少 Fake 和 Generic JSON Render 可用。
7. 实现模板管理和预览页面。
8. 对模板渲染输出设置大小限制。
9. 模板错误必须包含行列信息，但不暴露服务器路径。

测试：

- 函数白名单。
- HTML/Markdown/JSON 转义。
- Metadata 路径。
- 模板版本。
- 非法 JSON 卡片。
- 超大输出拒绝。

验收：

- Web 中编辑示例模板并实时预览。

推荐提交：

```text
feat: add safe message templates and preview
```

### 阶段 7：路由、IngestWriter、幂等和接入 API

目标：调用方提交的消息可原子写入 Message、Delivery 或 Digest Bucket。

执行步骤：

1. 实现 Rule Compiler 和 Matcher。
2. 实现 RoutingSnapshot 原子替换。
3. 实现 Route CRUD、排序和 Test Match。
4. 完成 API Token 管理页面和权限范围。
5. 实现 MessageInput 严格校验和请求规范化。
6. 实现 Idempotency Hash。
7. 实现 IngestWriter 5ms/200 条批量事务。
8. 在事务中创建 immediate Delivery Payload 快照。
9. 在事务中写 digest bucket。
10. 实现单条、批量和消息状态查询 API。
11. 实现 Token 入站限流。
12. 实现 Queue/磁盘保护前置检查。
13. 实现无路由策略。
14. 创建 `cmd/notifyload` 或 `tools/loadgen`，可并发调用本地 API。

测试：

- all/any/none、regex、glob、Metadata。
- 规则顺序和 stop_on_match。
- 直接 Channel 权限。
- 同幂等键同 Body 返回原 ID。
- 同幂等键不同 Body 返回 409。
- 事务失败整批回滚。
- IngestWriter 关闭时提交剩余批次。
- Queue 满返回 503，不虚假返回 202。
- 批量 500 条。

阶段性能冒烟：

```bash
make build
./dist/notifyd serve --data-dir ./tmp/load-data
./dist/notifyload --rate 300 --duration 60s --batch-size 1
```

目标不是此时完成最终性能优化，而是确认无数据丢失和持续 `database is locked`。

推荐提交：

```text
feat: add routing and durable message ingestion
```

### 阶段 8：SQLite 队列、Worker、租约、重试和死信

目标：Fake Provider 全链路异步投递稳定运行。

执行步骤：

1. 实现 Queue Manager，为所有未归档 Channel 管理 Runtime；禁用 Channel 的 Runtime 只允许测试任务。
2. 实现 Channel Scheduler、限流器、并发槽位。
3. 实现批量 Claim SQL 和 Attempt 创建。
4. 实现 Worker，网络调用发生在事务外。
5. 实现成功完成、可重试失败、永久失败。
6. 实现 Backoff + Jitter、429 Retry-After。
7. 实现租约恢复和启动恢复。
8. 实现通道连续失败、熔断、持久化 blocked_until。
9. 实现消息状态汇总 Reconciler。
10. 实现 Delivery 列表、详情、取消、retry-now、replay。
11. 实现 Dead Letter API。
12. 测试发送接口正式走完整队列。

关键故障测试：

- Claim 后、Send 前进程退出：租约过期后重试。
- Fake Provider 成功后、Complete 前模拟退出：允许重复，任务最终可恢复。
- 旧 Worker 使用失效 Lease Token 更新：影响行数必须为 0。
- 429：通道阻塞到 Retry-After。
- 永久 401/403：进入 dead，通道 health=error。
- 禁用 Channel：不再 Claim，已有 pending 保留。
- 网络请求期间其他写事务仍能执行。
- 100 个并发 Worker 不产生多次领取同一 Lease。

验收：

- Web 创建 Fake Channel，测试成功、失败、重试、死信和重放均可观察。

推荐提交：

```text
feat: add durable delivery queue and retry lifecycle
```

### 阶段 9：真实 Provider

目标：依次实现六类真实通道。每完成一个子阶段都单独提交和测试。

#### 9A Generic Webhook

1. 实现 SSRF 安全解析器、自定义 Dialer、重定向策略。
2. 实现 Header/Auth/Body/HMAC。
3. 实现成功状态和简单 JSON Path 判断。
4. 使用 `httptest.Server` 覆盖成功、429、500、超时、重定向、私网拒绝、响应过大。

提交：

```text
feat: add secure generic webhook provider
```

#### 9B Telegram

1. 实现 getMe 验证和 sendMessage。
2. 实现 HTML/MarkdownV2 Render。
3. 解析 message_id 和 retry_after。
4. Fake Telegram Server 覆盖所有响应。

提交：

```text
feat: add Telegram provider
```

#### 9C 钉钉

1. 实现签名。
2. 实现 text/markdown Payload。
3. 解析业务错误码。
4. 使用官方示例构造签名单元测试向量。

提交：

```text
feat: add DingTalk robot provider
```

#### 9D 飞书

1. 实现签名。
2. 实现 text/post/interactive。
3. 卡片 JSON 校验。
4. 解析业务错误码。

提交：

```text
feat: add Feishu robot provider
```

#### 9E 企业微信

1. 实现官方当前支持的消息类型。
2. 实现 Mention 校验。
3. 解析 errcode/errmsg。

提交：

```text
feat: add WeCom robot provider
```

#### 9F SMTP

1. 集成当前稳定版 `go-mail`。
2. 实现 TLS、STARTTLS、Plain 配置；Plain 显示警告。
3. 实现文本和 HTML 邮件。
4. 使用 Mailpit 做集成测试，不依赖外网 SMTP。

提交：

```text
feat: add SMTP email provider
```

每个 Provider 的统一验收：

- 表单 Schema 与 Config Struct 一致。
- Secret 不回显。
- Fake Server 可覆盖成功、限流、临时失败、永久失败。
- `go test -race` 通过。
- 手工真实平台测试步骤写入 `docs/provider-smoke-tests.md`，但不提交真实凭证。

### 阶段 10：摘要桶和消息防洪

目标：高频消息能以摘要方式及时送达，不让低限流平台无限积压。

执行步骤：

1. 完成 Digest Bucket UPSERT 和 Sample 上限。
2. 实现 Aggregation Key 安全模板。
3. 实现 Digest Flusher Claim、租约和恢复。
4. 创建系统摘要 Message 和 Delivery。
5. 实现 Digest 默认模板。
6. 实现摘要桶列表、详情、人工关闭、错误重试。
7. Dashboard 显示摘要压缩比：原始消息数/最终投递数。
8. 实现 `max_open_digest_buckets` 保护。

测试：

- 5 秒内 1500 条只生成一个摘要 Delivery。
- 总数、样本数、丢弃数准确。
- 不同 Key 分桶。
- 窗口边界准确。
- Flusher 崩溃恢复不丢桶。
- 重复幂等消息不增加桶计数。

验收：

```bash
./dist/notifyload --rate 300 --duration 10s --route-key digest-test
```

最终只产生符合规则数量的摘要 Delivery。

推荐提交：

```text
feat: add digest aggregation and flood protection
```

### 阶段 11：完整管理端

目标：所有日常操作均可在 Web 完成。

执行步骤：

1. 完成本文页面清单。
2. 实现统一 API Client、错误处理、Request ID 展示。
3. 实现 Cursor Pagination。
4. 实现 FTS 消息搜索。
5. 实现 Delivery Timeline。
6. 实现 Dead Letter 批量操作。
7. 实现 SSE 自动重连和失效后全量刷新。
8. 实现危险操作二次确认。
9. 实现窄屏基础适配。
10. 创建关键 Playwright 测试：
    - Setup/Login。
    - 创建 Fake Channel。
    - 创建 Route 和 Token。
    - 提交消息并看到成功 Delivery。
    - 制造死信并重放。

验收：

```bash
pnpm --dir web test --run
pnpm --dir web build
make e2e
```

推荐提交：

```text
feat: complete web administration console
```

### 阶段 12：指标、健康、维护、备份和保留

目标：系统可运维、可排障、可备份。

执行步骤：

1. 实现全部核心 Metrics。
2. 实现 Dashboard 聚合数据，查询结果缓存 5 秒。
3. 完善 readyz。
4. 实现 Retention Cleaner，小批删除。
5. 实现 WAL Checkpoint、PRAGMA optimize。
6. 实现磁盘、DB、WAL 大小监控。
7. 实现在线 Backup 和 Verify。
8. 实现管理维护 API 和 re-auth。
9. 实现 `docs/operations.md`。
10. 实现启动/关闭全流程指标和日志。

测试：

- Backup 可打开且 integrity_check=ok。
- 清理不会删除仍在 pending/retry/processing 的 Message。
- 磁盘保护可通过测试注入触发。
- readyz 在数据库不可写时失败。

推荐提交：

```text
feat: add observability maintenance and backups
```

### 阶段 13：安全加固

目标：完成生产前安全检查。

执行步骤：

1. 完成全部安全 Header。
2. 完成 Trusted Proxy CIDR 解析。
3. 审计所有日志和错误响应脱敏。
4. 对 Generic Webhook 做 SSRF 绕过测试：IPv6、整数 IP、重定向、DNS 多结果、localhost 别名、云元数据地址。
5. 对模板、Header、邮件地址做注入测试。
6. 对分页、排序、搜索做 SQL 注入测试。
7. 对 Session、CSRF、Origin 做测试。
8. 对所有 POST/PUT/DELETE 管理接口确认鉴权和审计。
9. 运行 `govulncheck` 和前端生产依赖审计。
10. 编写 `SECURITY.md`，说明漏洞报告方式和 Secret 处理。

验收：

```bash
make check
govulncheck ./...
pnpm --dir web audit --prod
```

推荐提交：

```text
security: harden authentication outbound requests and secrets
```

### 阶段 14：性能、长稳和故障演练

目标：验证 300 条/秒目标和 SQLite 稳定性。

测试环境记录 CPU、内存、磁盘类型和 OS。

执行场景：

1. **单条 API，300 req/s，10 分钟**
   - 目标：已返回 202 的 Message 全部可在 DB 找到。
   - p95 接入延迟目标小于 100ms，具体受磁盘影响。
   - `SQLITE_BUSY` 业务失败为 0；内部短暂等待可接受。

2. **批量 API，500 条/批，等效 300 msg/s，30 分钟**
   - 记录平均批量写耗时。

3. **摘要模式，300 msg/s，30 分钟**
   - 队列不持续线性增长。
   - 摘要计数准确。

4. **低限流通道积压**
   - 验证 oldest age、积压告警、保护阈值。

5. **进程 Kill -9**
   - 随机在 Ingest、Claim、Send、Complete 阶段终止。
   - 重启后恢复租约。
   - 已返回 202 的消息不丢失。

6. **磁盘接近满**
   - 进入保护并返回明确 503。

7. **WAL 增长**
   - 检查长读事务是否阻止 checkpoint。

8. **24 小时 Soak Test**
   - 使用较低但持续负载。
   - Goroutine、内存、文件描述符无持续泄漏。

输出 `docs/performance-report.md`，必须记录真实结果，不得伪造通过。

根据结果允许优化：

- Ingest Batch 等待 2～10ms。
- Batch Size 100～500。
- Read Pool 2～8。
- Scheduler Claim Batch 1～32。
- FTS 查询限制。

不得通过关闭 FULL 同步、关闭外键或未提交即返回 202 来伪造性能。

推荐提交：

```text
perf: validate and tune durable ingestion pipeline
```

### 阶段 15：构建、容器和发布文档

目标：从干净环境可复现部署。

执行步骤：

1. 前端 Production Build。
2. 使用 `go:embed` 嵌入静态文件。
3. SPA 未命中 API 路由时回退 `index.html`；API 404 仍返回 JSON。
4. 实现多阶段 Dockerfile：Node 构建前端、Go 构建后端、非 root 最终镜像。
5. 导入 `time/tzdata`，避免最小镜像缺时区数据。
6. 创建 Docker Compose：持久化 `/data`、健康检查、可选 Caddy。
7. 创建 `.env.example`，只包含示例，不含真实 Secret。
8. 创建 `docs/configuration.md`、`docs/providers.md`、`docs/api.md`、`docs/operations.md`。
9. 实现 `notifyd version` 输出版本、Commit、Go、SQLite 版本。
10. 发布产物包含 SHA-256 校验文件。

验收：

```bash
make clean
make build
docker build -t notifyrelay:test .
docker run --rm -p 8080:8080 -v "$PWD/tmp/docker-data:/data" notifyrelay:test
```

推荐提交：

```text
build: add reproducible release and container packaging
```

### 阶段 16：最终验收和清理

目标：确认没有遗漏和伪完成。

执行步骤：

1. 搜索并处理核心路径 TODO/FIXME：

```bash
grep -RInE 'TODO|FIXME|panic\("not implemented|not implemented' cmd internal web/src
```

2. 运行：

```bash
make check
make e2e
make build
govulncheck ./...
pnpm --dir web audit --prod
```

3. 从空数据目录完成一次全新安装流程。
4. 完成所有 Provider Fake 测试。
5. 执行 Backup/Verify/Restore 演练。
6. 执行 Kill -9 租约恢复演练。
7. 确认完整 Token/Secret 不出现在日志、数据库公开列、浏览器 LocalStorage。
8. 更新 README，删除过时描述。
9. 完成最终 `docs/agent-progress.md` 和已知限制。
10. 打 `v0.1.0` 标签前输出 Release Notes。

推荐提交：

```text
release: prepare notifyrelay v0.1.0
```

---

## 16. Makefile 契约

最终 Makefile 至少满足：

```makefile
bootstrap: ## 安装/检查本地依赖并安装前端包
fmt:       ## gofmt + 前端 format check
lint:      ## go vet + lint + 前端 lint
test:      ## Go 单元/集成测试 + Vitest
test-race: ## Go race tests
web-test:  ## 前端测试
api-generate: ## 从 OpenAPI 生成 TS 类型
e2e:       ## 启动隔离服务并运行 Playwright
check:     ## fmt-check + lint + test + race + web build + API 生成一致性
build:     ## 构建 web/dist 和 dist/notifyd
dev:       ## 同时启动 Go API 和 Vite
docker-build:
clean:
```

`make check` 不得修改源代码；格式化修改由 `make fmt` 完成。这样 CI 可以检查未格式化文件。

---

## 17. Docker 与配置示例

### 17.1 Dockerfile 目标结构

```dockerfile
FROM node:24 AS web-build
WORKDIR /src/web
COPY web/package.json web/pnpm-lock.yaml ./
RUN corepack enable && pnpm install --frozen-lockfile
COPY web/ ./
RUN pnpm build

FROM golang:1.26 AS go-build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web-build /src/web/dist ./web/dist
ARG VERSION=dev
ARG COMMIT=unknown
RUN CGO_ENABLED=0 go build -trimpath \
    -ldflags "-s -w -X github.com/yourname/notifyrelay/internal/buildinfo.Version=${VERSION} -X github.com/yourname/notifyrelay/internal/buildinfo.Commit=${COMMIT}" \
    -o /out/notifyd ./cmd/notifyd

FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /app
COPY --from=go-build /out/notifyd /app/notifyd
VOLUME ["/data"]
EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["/app/notifyd"]
CMD ["serve", "--data-dir", "/data"]
```

Agent 必须根据最终 Go Module 路径修正 ldflags。

### 17.2 Compose 示例

```yaml
services:
  notifyrelay:
    image: notifyrelay:latest
    restart: unless-stopped
    ports:
      - "127.0.0.1:8080:8080"
    environment:
      APP_BIND: "0.0.0.0:8080"
      APP_DATA_DIR: "/data"
      APP_LOG_LEVEL: "info"
      APP_TIMEZONE: "Asia/Shanghai"
    volumes:
      - ./data:/data
    healthcheck:
      test: ["CMD", "/app/notifyd", "doctor", "--quick", "--data-dir", "/data"]
      interval: 30s
      timeout: 5s
      retries: 3
      start_period: 10s
```

生产环境应通过 HTTPS 反向代理访问。不要直接把未加密的管理端暴露到公网。使用 bind mount 时，先创建数据目录并赋予容器非 root 用户写权限；也可以改用 Docker named volume。活动数据库卷必须是单实例、本机可靠存储。

### 17.3 系统设置默认值

```json
{
  "retention": {
    "completed_days": 7,
    "dead_days": 30,
    "audit_days": 90
  },
  "queue": {
    "ingest_buffer": 8192,
    "ingest_batch_size": 200,
    "ingest_batch_wait_ms": 5,
    "max_pending_deliveries": 200000,
    "max_open_digest_buckets": 10000
  },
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
  "ui": {
    "timezone": "Asia/Shanghai"
  }
}
```

---

## 18. 测试矩阵

### 18.1 单元测试

- 输入校验。
- 路由条件。
- 模板函数和转义。
- Provider Payload、签名和响应分类。
- Retry Backoff。
- Rate Limit 配置。
- AES-GCM、Argon2id、Token Hash。
- Form Schema。
- SSRF IP 分类和 URL 规范化。

### 18.2 SQLite 集成测试

- 迁移。
- 幂等事务。
- 批量入站。
- Claim 原子性。
- Lease Token 防旧 Worker 更新。
- 租约恢复。
- 重放创建新 Delivery。
- Digest 并发 UPSERT。
- Retention 不删除活跃任务。
- FTS。
- Backup/Verify。

### 18.3 Provider 合约测试

为所有 Provider 运行相同合约：

```go
type ProviderContractSuite struct {
    NewProvider func(serverURL string) Provider
}
```

场景：

- 成功。
- HTTP 429 + Retry-After。
- HTTP 500。
- 超时。
- 非法配置。
- 永久业务错误。
- 响应大于限制。
- Context 取消。
- 日志脱敏。

### 18.4 E2E

- Setup/Login/Logout。
- Channel CRUD 和 Secret Mask。
- Template Preview。
- Route Test Match。
- Token 创建和一次性展示。
- API 提交、队列发送、历史查看。
- Retry/Dead/Replay。
- Digest。
- Backup。

### 18.5 最终验收用例

| 编号 | 场景 | 预期 |
|---|---|---|
| A01 | API 返回 202 后立刻 Kill -9 | 重启后 Message 仍存在，任务可继续 |
| A02 | 同幂等键重复请求 | 只产生一组任务 |
| A03 | Provider 429 | 按 Retry-After 延迟，通道显示阻塞 |
| A04 | Provider 401/403 | 任务死信，通道健康错误 |
| A05 | Send 成功、Complete 前崩溃 | 允许重复风险，租约恢复且不永久卡住 |
| A06 | 禁用通道 | 不领取新任务，积压保留 |
| A07 | 300 msg/s 摘要模式 | 摘要计数准确，队列不线性爆炸 |
| A08 | 数据库写满保护阈值 | 新接入返回明确 503，不返回假成功 |
| A09 | Secret 编辑时留空 | 原 Secret 保持不变 |
| A10 | Generic Webhook 指向 169.254.169.254 | 默认拒绝 |
| A11 | 管理接口无 CSRF | 拒绝 |
| A12 | 备份验证 | integrity_check=ok，可恢复启动 |

---

## 19. 编码规范

### 19.1 Go

- 使用 `context.Context` 作为可能阻塞操作的第一个参数。
- 错误使用 `%w` 包装，面向 API 的错误使用稳定错误码。
- 不使用 `panic` 处理可预期错误。
- 不使用包级可变单例；Registry 构建后只读。
- HTTP Client 必须设置 Transport、Dial、TLS Handshake、Response Header、整体 Context 超时。
- 每次读取 Response Body 必须限制大小并关闭。
- 所有 Goroutine 必须受父 Context 管理，不能泄漏。
- Timer/Ticker 必须 Stop。
- SQL Row/Rows 必须检查 Scan/Err/Close。
- 不在长循环中 `defer rows.Close()` 累积资源。
- 不把第三方 SDK 类型暴露到 Domain。
- 对外 JSON 使用显式 DTO，不直接序列化数据库 Row。

### 19.2 SQL

- 写事务必须尽可能短。
- 事务内不执行网络、模板远程加载或大文件操作。
- 所有列表必须有 Limit。
- 新查询必须检查是否有相应索引。
- 删除使用小批次。
- 任何用户输入都不能拼接进 SQL，包括排序字段；排序使用白名单映射。
- 迁移只能向前，已发布迁移不得修改。

### 19.3 前端

- 使用 Composition API 和 `<script setup lang="ts">`。
- 禁止 `any`，无法避免时限定在 API 边界并注释原因。
- API Client 统一处理认证失效和错误结构。
- 页面组件不直接拼接 API URL。
- Secret 不进入 Store 持久化。
- 不使用 `v-html` 渲染外部消息内容；预览需要沙箱或纯文本。
- 表单服务端错误映射到字段。

---

## 20. 已知限制与后续演进触发条件

V1 选择 SQLite 和单进程。如果出现以下条件，应进入 V2 架构评审，而不是继续堆补丁：

- 需要两个以上应用实例同时处理同一队列。
- 需要跨机器高可用和自动故障转移。
- 长期持续写入达到数百条/秒且保留大量明细。
- SQLite 文件持续达到数十 GiB，维护窗口不可接受。
- 多个租户需要严格资源隔离。
- 需要复杂事件流、回放、跨区域复制。

V2 可评估 PostgreSQL 队列或专业消息系统，但不属于本文件的实施范围。

---

## 21. 官方参考资料

实现过程中以平台最新官方文档为准，尤其是消息格式、签名算法、错误码和限流策略。不要根据博客复制长期不更新的固定规则。

- Go Release History：<https://go.dev/doc/devel/release>
- SQLite WAL：<https://www.sqlite.org/wal.html>
- SQLite PRAGMA：<https://www.sqlite.org/pragma.html>
- SQLite RETURNING：<https://sqlite.org/lang_returning.html>
- modernc SQLite Driver：<https://pkg.go.dev/modernc.org/sqlite>
- chi Router：<https://github.com/go-chi/chi>
- Telegram Bot API：<https://core.telegram.org/bots/api>
- 飞书自定义机器人：<https://open.feishu.cn/document/client-docs/bot-v3/add-custom-bot>
- 钉钉自定义机器人：<https://open.dingtalk.com/document/robots/custom-robot-access>
- 企业微信群机器人：<https://developer.work.weixin.qq.com/document/path/99110>
- Vue：<https://vuejs.org/>
- Vite：<https://vite.dev/guide/>
- Element Plus：<https://element-plus.org/>

---

## 22. 最终 Definition of Done

只有以下全部成立，V1 才算完成：

- [ ] 单二进制可启动，Vue 资源已嵌入。
- [ ] SQLite WAL、FULL、foreign_keys 和迁移检查通过。
- [ ] 已返回 202 的消息不会因正常进程崩溃而从数据库消失。
- [ ] Telegram、SMTP、钉钉、飞书、企业微信、Generic Webhook 均有 Fake 合约测试。
- [ ] 多个同类 Channel 可以独立配置和限流。
- [ ] 所有 Channel 配置页面由 Schema 驱动。
- [ ] Secret 加密存储、遮罩展示、日志脱敏。
- [ ] 接入幂等、批量、路由、模板、摘要均可用。
- [ ] Queue 支持 Claim、Lease、Retry、Dead、Replay。
- [ ] 429、5xx、超时、永久错误分类正确。
- [ ] 管理端可完成全部日常配置和排障。
- [ ] Metrics、健康检查、保留、备份和恢复可用。
- [ ] `make check`、E2E、`govulncheck`、生产依赖审计通过。
- [ ] 300 msg/s 目标有真实性能报告，未通过项如实记录。
- [ ] 文档与实际命令一致，无伪实现和核心 TODO。
