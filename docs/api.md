# API 接入

[返回首页](../README.md) · [快速上手](getting-started.md) · [OpenAPI 定义](../api/openapi.yaml) · [消息生命周期](architecture.md)

新接入请直接使用 `/api/v2`（旧版 `/api/v1` 仍兼容并共用令牌、限流与幂等记录）。想免写代码测试接口，可直接在控制台 **访问令牌 → API 调用与调试** 点击 **在线调试**。

<details>
<summary>控制台「在线调试」使用提示</summary>

- 首次打开默认处于 **仅显示必填字段** 模式，点击 **切换到全部字段** 可配置标题、直发通道、定时发送、幂等键等选填项，并在 **请求预览** 核对最终请求。
- 表单与 JSON 正文双向同步，简化推送自动编码表单或查询参数；调试令牌与草稿仅保留在当前浏览器标签页会话中，点击 **发送请求** 会实际投递（初次调试建议用 Fake 通道）。

</details>

## 业务令牌与权限

在控制台创建令牌，请求时通过 `Authorization: Bearer YOUR_TOKEN` 鉴权（可在令牌中配置过期时间、速率/突发限额、默认路由键及无路由拒绝策略）。

| 操作 | 所需权限 |
|---|---|
| 提交消息（按路由） | `messages:send` |
| 查询本令牌提交的消息状态 | `messages:read:self` |
| 指定 `channel_ids` 直发 | `messages:send` + `messages:send:direct`（目标须在令牌的直发允许列表内） |
| 直发且同时匹配路由 | 满足直发条件 + `messages:send:routes-and-direct`，并传 `"target_mode":"both"` |

## 选择投递方式

在 **通知通道** 或令牌允许列表中复制通道的**短 ID** 或**系统 ID**（通道名称仅用于展示，不能用于寻址）。以下示例假设手机通道短 ID 为 `my-phone`，值班群由 `operations` 路由匹配：

| 目标 | `POST /api/v2/messages` 请求体 |
|---|---|
| 按路由投递（最常用） | `{"content":"告警","route_key":"operations"}` |
| 仅直发到指定通道 | `{"content":"告警","channel_ids":["my-phone"]}` |
| 保留 `route_key` 给模板用，但仅直发 | `{"content":"告警","channel_ids":["my-phone"],"route_key":"operations","target_mode":"direct"}` |
| 直发且同时走路由 | `{"content":"告警","channel_ids":["my-phone"],"route_key":"operations","target_mode":"both"}` |

**`target_mode` 规则**：同时传入非空 `channel_ids` 和显式非空 `route_key` 时，必须指定 `"direct"` 或 `"both"`（否则返回 `422`；令牌的默认路由键不触发冲突）。

<details>
<summary>直发模板选择、去重与幂等细则</summary>

- 直发允许列表仅约束 `channel_ids`，路由可选择列表外通道；`both` 合并时同一通道+模板只保留一次（直发优先）。
- 直发自动选择该平台启用且未归档的模板（内置模板优先，同类按创建时间与 ID 升序；Fake 通道优先自定义模板，缺省为 `Fake Text`）。需要固定模板或摘要聚合请使用路由。
- 单条与批量 JSON 请求均支持直发（参数放在每条消息内，v2 JSON 不接受查询参数）；纯文本和简化推送仅走路由。
- 短 ID 会先转为系统 ID 再去重；同一次幂等重试可在短 ID 与系统 ID 间互换，其余字段和通道顺序须一致。

</details>

## 单条消息

```bash
curl --fail-with-body -i http://127.0.0.1:8080/api/v2/messages \
  -H 'Authorization: Bearer YOUR_TOKEN' \
  -H 'Content-Type: application/json' \
  -H 'Idempotency-Key: deploy-123' \
  --data '{"title":"部署完成","content":"健康检查通过","level":"success","source":"deploy","route_key":"operations","metadata":{"Service":"api"}}'
```

| 字段 | 说明与限制 |
|---|---|
| `content`（必填） | 正文，非空，UTF-8 最多 64 KiB |
| `content_format` | `text`（默认）或 `markdown` |
| `title` / `source` / `route_key` | 各最多 256 字符；`route_key` 自动去首尾空白，省略时用令牌默认值（设了默认值后最简只需 `{"content":"部署成功"}`） |
| `level` | `debug`、`info`（默认）、`success`、`warning`、`error`、`critical` |
| `group_key` | 最多 128 字符，供手机原生客户端按来源+分组键折叠通知（省略时按来源+标题分组；参与幂等校验） |
| `tags` / `metadata` / `url` | `tags` 最多 32 项（每项 ≤ 64 字符）；`metadata` 为 ≤ 32 KiB、≤ 8 层 JSON 对象（对应模板 `{{ .Key }}`）；`url` 为无凭据 HTTP(S) 链接（≤ 2048 字节） |
| `scheduled_at` / `expires_at` | RFC 3339 时间；定时最多提前 30 天，过期须晚于定时 |
| 幂等与大小 | 单条请求体 ≤ 1 MiB；请求头 `Idempotency-Key` 或正文 `idempotency_key`（≤ 256 字节无换行，同传须一致），相同键+相同内容复用结果，内容冲突返回 `409` |

设置 `expires_at` 后，任务到期即停止新领取和重试，已领取的投递可继续执行。后台会将等待发送或重试的过期任务分批标记为 `cancelled`，原因是 `MESSAGE_EXPIRED`。查询结果和队列容量统计可能短暂滞后，详见[积压排查](operations.md#排查投递积压)。

### 纯文本与管道

适合 Shell 脚本或管道快速推送（正文即 `content`）：

```bash
printf '服务已就绪\n' | curl --fail-with-body \
  'http://127.0.0.1:8080/api/v2/messages?title=deploy-complete&route_key=operations&level=success' \
  -H 'Authorization: Bearer YOUR_TOKEN' \
  -H 'Content-Type: text/plain; charset=utf-8' --data-binary @-
```

`title`、`route_key`、`level`、`source`、`group_key`、`content_format` 可用查询参数或 `X-*` 请求头传入（查询参数优先；中文标题建议用 JSON 或 URL 编码）。

### 简化推送

适合轻量 Webhook / 表单 / GET 触发（仅 `content` 必填，省略 `route_key` 使用令牌默认值）：

```bash
curl --fail-with-body http://127.0.0.1:8080/api/v2/push \
  -H 'Authorization: Bearer YOUR_TOKEN' \
  --data-urlencode 'title=服务恢复' \
  --data-urlencode 'content=各项指标已恢复正常' \
  --data-urlencode 'route_key=operations'
```

支持 `POST /api/v2/push`（表单）和 `GET /api/v2/push`（查询参数），也支持 `token` 参数鉴权（建议优先使用 POST + Bearer 请求头避免令牌进入日志）。拒绝未知或重复参数；需要幂等重试请使用标准消息接口。

## 原子批量提交

```bash
curl --fail-with-body http://127.0.0.1:8080/api/v2/messages/batch \
  -H 'Authorization: Bearer YOUR_TOKEN' \
  -H 'Content-Type: application/json' \
  --data '{"messages":[
    {"content":"节点 A 上线","route_key":"operations","idempotency_key":"node-a-123"},
    {"content":"节点 B 上线","route_key":"operations","idempotency_key":"node-b-123"}
  ]}'
```

每批 1–500 条，请求体 ≤ 10 MiB，`atomic` 默认且仅允许 `true`（整批同成同败），幂等键写在各条消息的 `idempotency_key` 中，结果在 `data.items` 返回。

## 响应与排错

数据库事务提交后立即返回 `202 Accepted`（响应头 `Location` 指向 `GET /api/v2/messages/{id}`，可用原令牌查询 `delivery_summary`；无匹配规则且令牌允许时状态为 `no_route`）。排查时可用响应头 `X-Request-ID` 关联服务端日志。

```json
{"error":{"code":"VALIDATION_FAILED","message":"Invalid message parameters"},"request_id":"01..."}
```

API 的系统提示统一使用英文。程序应按 HTTP 状态码、`error.code` 和结构化字段处理错误，避免依赖提示原文。管理界面使用可选的 `reason`、`params` 和 `field_errors` 显示本地化提示。

| HTTP 状态 | 处理方法 |
|---|---|
| `400` / `415` / 其他 `422` | 按错误详情核对参数冲突、Content-Type 与字段格式 |
| `401` | 检查令牌内容、启用状态及有效期（同 IP 多次无效令牌会触发限流） |
| `403` | 检查 `error.details.required_scope` 所需权限，或确认 `channel_ids` 在允许列表中 |
| `409` | 核对幂等键对应的原始内容；`CHANNEL_DISABLED` / `CHANNEL_ARCHIVED` 表示通道不可用 |
| `413` | `BODY_TOO_LARGE` 表示请求体超限。`INGEST_MEMORY_LIMIT_EXCEEDED` 表示单个请求解码或展开后的估算内存超过接入预算，请拆分批次或减少目标与模板输出 |
| `422 DIRECT_TEMPLATE_UNAVAILABLE` | 为对应平台创建或启用消息模板 |
| `429` | 查看 `X-RateLimit-*` 与 `Retry-After`；`burst_exceeded` 时拆分批次或调大突发容量 |
| `503` | `QUEUE_INGEST_OVERLOADED` 表示队列或并发内存预算暂满，`INGEST_PROTECTED` 表示存储保护生效。按 `Retry-After` 退避重试并保留原幂等键 |

对较大的 HTTP/1.1 批量请求，客户端可发送 `Content-Length` 和 `Expect: 100-continue`，并配置等待时间。服务端可在接收正文前根据声明的长度和剩余预算返回 `413` 或 `503`。`100 Continue` 只表示可以继续上传，仍需等待最终结果。若上传中途超出预算，服务端会拒绝请求。未能及时读完剩余正文时会关闭该 HTTP/1 连接。详见[两种发送方式的内存压力对照](performance-results/dual-backend.md#内存压力与恢复)。

## 从 v1 迁移

将路径前缀由 `/api/v1` 改为 `/api/v2`（后缀不变），并移除旧开关 `also_apply_routes`（v2 会拒绝），按以下映射替换：

| v1 写法 | 等价 v2 写法 |
|---|---|
| 省略 `channel_ids`（按路由） | 省略 `target_mode` 或设为 `"routes"` |
| 指定 `channel_ids`，未启用 `also_apply_routes` | `"target_mode":"direct"` |
| 指定 `channel_ids` 且 `also_apply_routes: true` | `"target_mode":"both"` |
| 批量必填 `atomic: true` | 可省略 |

> 注意：v1 在 JSON/简化推送中保留 `route_key` 首尾空白，v2 会自动去除；迁移前检查依赖空白的规则，跨版本幂等重试时保持规范化字段一致。

## 管理接口

概览 `/api/admin/v1/dashboard`、趋势 `/api/admin/v1/dashboard/trends` 和摘要统计 `/api/admin/v1/dashboard/digests` 返回采样开始时间 `sampled_at_ms`（Unix 毫秒）和剩余有效时间 `refresh_after_ms`（0–60000 毫秒）。同一范围内的并发查询共用一次采样。查询具体消息或投递时直接读取明细接口。

`GET /api/admin/v1/events` 提供 SSE 刷新提示。服务端在 100 ms 内分别合并 `queue.stats.updated` 和 `delivery.updated`，投递提示至多包含最后一条变更。收到提示后重新查询所需资源。通道测试、告警和升级进度立即发送。

[在线更新 API 与 SSE 事件](web-update.md#管理-api-与进度事件)涵盖主服务和独立节点的版本检查、下载、取消与重启。

> **面向自动化运维与二次开发**：`/api/admin/v1` 使用同源会话 Cookie 鉴权，写操作需携带 `X-CSRF-Token`，敏感维护与备份操作还需一次性 `X-Reauth-Token`；分页直接使用响应返回的游标。完整定义见 [OpenAPI](../api/openapi.yaml)。

<details>
<summary>查询通道摘要、设置短 ID 与解锁查看令牌</summary>

### 查询通道摘要

`GET /api/admin/v1/channels?view=summary` 按创建时间倒序返回 `data.items`。每项只包含 `id`、`short_id`、`name`、`provider_type`、`enabled` 和 `archived_at`。结果包含归档通道，便于解析已有路由。选择新通道时只展示 `archived_at` 为 `null` 的项。省略 `view` 可获取完整通道列表。

### 设置通道短 ID

- 创建通道（`POST /api/admin/v1/channels`）或编辑（`PUT /api/admin/v1/channels/{id}`）时传入 `short_id`（1–64 位字母、数字、`-`、`_`，区分大小写；空字符串清除，省略保留）。冲突返回 `409 CHANNEL_SHORT_ID_TAKEN`。
- 改名或清空后旧短 ID 立即失效（仅原通道可恢复），管理接口路径、路由目标和 `allowed_channel_ids`（1–500 个未归档通道）仍使用系统 ID。

### 查看令牌

向 `POST /api/admin/v1/api-tokens/unlock` 提交管理员密码获取短期授权，放入 `X-Token-Vault-Grant` 请求头调用 `POST /api/admin/v1/api-tokens/{id}/reveal`（默认 120 秒有效，可调用 `/lock` 提前锁定）。

</details>

## Agent 和节点目录

> 面向需要通过管理 API 编排节点组、内嵌/独立 Agent 与性能查询的集成方。

- **查询与操作**：`GET /api/admin/v1/agents` 返回 `data.groups` 与 `data.nodes`；`POST /api/admin/v1/agents` 通过 `action` 执行操作（`group`、`node`、`embedded`、`register`、`disconnect`、`revoke`、`delete`、`delete_group`），创建省去顶层 `id`，更新传已有 `id` 和完整配置。
- **通道绑定组**：通道接口支持 `agent_groups` 数组（默认 `["default"]`，外部通道 1 个组，原生推送 1–64 个组）；并发编辑冲突返回 `409 CHANNEL_VERSION_CONFLICT`。
- **性能查询**：`GET /api/admin/v1/agents/performance?channel_id=<外部通道ID>` 返回组策略、首选节点、`reason`（`capacity`/`latency`/`cold`/`close`/`only`/`busy`/`offline`）及各节点 `samples`/`provider_ms`/`rtt_ms`/`estimated_ms`。

<details>
<summary>展开节点操作 JSON 示例与安全字段说明</summary>

创建独立节点（响应 `data.code` 仅返回一次，`data.expires_at` 为 Unix 毫秒）：

```json
{
  "action": "node",
  "node": {
    "name": "香港 01",
    "group_id": "default",
    "delivery": true,
    "push": false,
    "priority": 10,
    "capacity": 16,
    "proxy": ""
  }
}
```

配置内嵌节点（首次与更新均提交完整 `node`，无需发码）：

```json
{
  "action": "embedded",
  "node": {
    "name": "本地",
    "enabled": true,
    "group_id": "default",
    "delivery": true,
    "priority": 10,
    "capacity": 32
  }
}
```

- `node_type` 为 `standalone` 或 `embedded`；独立节点含 `batching`、`batch_frames`、`average_batch_size` 与 `cached_channels`。
- 系统设置 `agent_wss_inner_tls` / `push_wss_inner_tls` 控制内层 TLS（节点同名字段传 `null` 继承，布尔覆盖；关闭时须顶层传 `confirm_wss_proxy_access: true`）。`data.master_fingerprint` 为主节点 ML-DSA-65 公钥原始字节的 SHA-256（无填充 Base64URL）。
- 创建独立节点或重新发码时，接入码格式为 `v4.<节点 ID>.<主节点公钥指纹>.<一次性随机口令>`，有效期 10 分钟。远程连接使用 `/api/agent/v4/connect` 和子协议 `notifyrelay.agent.v4`。旧版独立 Agent 须[升级并重新发码](post-quantum-security.md#从旧版迁移)。
- 设备通过 [HTTPS 目录](push-protocol.md#更新已绑定设备) 获取授权节点；Agent 通过 [WebSocket 会话](architecture.md#主从会话) 通信。

</details>
