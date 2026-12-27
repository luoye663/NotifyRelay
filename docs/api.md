# API 接入

[返回首页](../README.md) · [快速上手](getting-started.md) · [OpenAPI 定义](../api/openapi.yaml) · [消息生命周期](architecture.md)

新接入推荐使用 `/api/v2`。已有的 `/api/v1` 调用可继续使用，两个版本共用令牌、速率限制、消息记录和幂等记录。控制台的 **API 调用与调试** 可切换版本。

在 **访问令牌 → API 调用与调试** 选择接口，点击 **在线调试**。浏览器会记住上次选择的标签页、消息接口、API 版本和字段模式。调试令牌与请求草稿仅保留在当前标签页会话中。

首次调试默认选择 **仅显示必填字段**。此模式下每条消息只发送正文和已填写的路由键，按路由投递。批量请求保留 `messages`，v1 还会带上必填的 `atomic: true`。直发通道、定时发送、幂等键等选填项只保留在草稿里。

点击 **切换到全部字段** 可恢复选填项，填写标题、选择直发通道，或展开 **更多选填字段** 调整正文格式、级别和来源等参数。发送前可在 **请求预览** 核对当前模式的请求。

新请求从空白消息开始。单条和批量消息的表单与 JSON 正文双向同步，批量时可逐条新增、切换和删除。简化推送会自动编码表单或查询参数。点击 **重置参数** 可清空当前接口的请求草稿。点击 **发送请求** 会实际提交消息，初次调试建议使用 Fake 通道。响应中包含消息 ID 时，可点击 **消息详情** 或 **关联投递** 追踪每条消息。

## 业务令牌与权限

在控制台创建令牌，通过 `Authorization: Bearer YOUR_TOKEN` 发送。路由示例假设已创建匹配 `operations` 的规则，单独直发无需配置路由。令牌可以设置过期时间、速率、突发容量、默认路由键和无路由时的拒绝策略。

| 操作 | 所需权限 |
|---|---|
| 提交消息 | `messages:send` |
| 查询当前令牌创建的消息 | `messages:read:self` |
| 指定 `channel_ids` 直发 | 发送权限加 `messages:send:direct`，所有指定通道须在令牌的直发允许列表中 |
| 直发并同时应用路由 | 满足直发条件，再增加 `messages:send:routes-and-direct` 并设 `"target_mode":"both"` |

## 选择投递方式

在 **通知通道** 或 **访问令牌 → 允许直接投递的通道** 复制短 ID 或系统 ID。通道名称用于展示，可以重复或修改，不能用来寻址。在线调试时可按名称勾选通道，控制台会把对应 ID 填进 JSON。

下面的示例假设手机通道的短 ID 是 `my-phone`，值班群由 `operations` 路由选中。使用 `POST /api/v2/messages` 和 `Content-Type: application/json` 提交。

| 目标 | JSON 请求体 |
|---|---|
| 由路由选择值班群和模板 | `{"content":"告警","route_key":"operations"}` |
| 仅直发到手机 | `{"content":"告警","channel_ids":["my-phone"]}` |
| 保留路由键供模板使用，仅直发到手机 | `{"content":"告警","channel_ids":["my-phone"],"route_key":"operations","target_mode":"direct"}` |
| 直发给手机，同时通知值班群 | `{"content":"告警","channel_ids":["my-phone"],"route_key":"operations","target_mode":"both"}` |

**如何选择 `target_mode`**

| 模式 | 适用条件 | 行为 |
|---|---|---|
| `routes` | `channel_ids` 省略或为空数组 | 按规则匹配，可省略模式 |
| `direct` | `channel_ids` 非空 | 只直发。请求未显式给出非空路由键时可省略模式 |
| `both` | `channel_ids` 非空 | 直发并按规则匹配，必须显式指定 |

同时填写非空的 `channel_ids` 和 `route_key` 时，必须选 `direct` 或 `both`。缺少模式或模式与通道列表冲突会返回 `422`。判断时只看调用方填写的路由键，令牌默认值不触发冲突。选择 `both` 时也可以省略路由键，使用令牌默认值或按其他字段匹配。

- 直发允许列表只约束 `channel_ids`，路由可以选择列表外的目标。合并时同一通道和同一模板只保留一次，直发优先。模板不同可能产生多条通知。
- 直发按服务提供方自动选择启用且未归档的模板，内置模板优先，同类按创建时间、模板 ID 升序选择。Fake 通道优先使用已有自定义模板，缺少时使用 Fake Text。若需固定模板或配置摘要，请使用路由。
- 单条和批量 JSON 请求均支持直发。投递参数放在每条消息中，v2 JSON 请求不接受查询参数。简化推送和纯文本接口只走路由。
- 请求会先将短 ID 转为系统 ID 再去重。同一次幂等重试可以切换这两种写法，其他字段和通道顺序须保持一致。

## 单条消息

```bash
curl --fail-with-body -i http://127.0.0.1:8080/api/v2/messages \
  -H 'Authorization: Bearer YOUR_TOKEN' \
  -H 'Content-Type: application/json' \
  -H 'Idempotency-Key: deploy-123' \
  --data '{"title":"部署完成","content":"健康检查通过","level":"success","source":"deploy","route_key":"operations","metadata":{"Service":"api"}}'
```

- `content` 必填且非空，按 UTF-8 编码最多 64 KiB。`content_format` 可选 `text`（默认）或 `markdown`。`level` 可选 `debug`、`info`、`success`、`warning`、`error`、`critical`，默认为 `info`。
- `title`、`source` 和 `route_key` 各最多 256 个 Unicode 字符。`route_key` 是供规则匹配的字符串，例如 `ops`、`deploy`、`billing.alert`。v2 所有入口先去除路由键首尾空白，省略或为空时使用令牌默认值。配置了匹配的默认值后，只需提交 `{"content":"部署成功"}`。
- 可选的 `group_key` 最多 128 个字符，供原生客户端按来源和稳定键折叠消息。例如 `{"source":"monitor","group_key":"host-1/cpu","title":"CPU 91%","content":"超过阈值"}`。省略时按来源和完整标题分组。每次提交独立投递，分组键参与幂等内容校验。
- `tags` 最多 32 个标签，每个最多 64 个字符。`metadata` 是最多 32 KiB、最多 8 层的 JSON 对象，可传递模板变量，示例中的 `Service` 对应 `{{ .Service }}`。`url` 支持不含用户凭据的 HTTP 或 HTTPS 链接，最多 2048 字节。
- `scheduled_at`、`expires_at` 使用 RFC 3339 时间。定时发送最多提前 30 天，过期时间须晚于计划发送时间。
- 单条请求体上限为 1 MiB。可用请求头 `Idempotency-Key` 或正文 `idempotency_key`，最多 256 字节，不含换行符，同时传入时值须一致。同一令牌用相同键提交相同规范化内容会复用消息，内容冲突返回 `409`。幂等记录随消息清理。

### 纯文本与管道

```bash
printf '服务已就绪\n' | curl --fail-with-body \
  'http://127.0.0.1:8080/api/v2/messages?title=deploy-complete&route_key=operations&level=success' \
  -H 'Authorization: Bearer YOUR_TOKEN' \
  -H 'Content-Type: text/plain; charset=utf-8' --data-binary @-
```

正文作为 `content`。`title`、`route_key`、`level`、`source`、`group_key`、`content_format` 可通过查询参数或对应的 `X-Title`、`X-Route-Key`、`X-Level`、`X-Source`、`X-Group-Key`、`X-Content-Format` 请求头传入，查询参数优先。中文标题推荐使用 JSON 或经过 URL 编码的查询参数。

### 简化推送

```bash
curl --fail-with-body http://127.0.0.1:8080/api/v2/push \
  -H 'Authorization: Bearer YOUR_TOKEN' \
  --data-urlencode 'title=服务恢复' \
  --data-urlencode 'content=各项指标已恢复正常' \
  --data-urlencode 'route_key=operations'
```

`POST /api/v2/push` 接收表单，`GET /api/v2/push` 接收同名查询参数。支持可选的 `group_key`，仅 `content` 为必填消息字段，省略路由键时使用令牌默认值。参数 `token` 也可用于鉴权，与 Bearer 同时提供时须一致。接口拒绝未知参数和重复参数。优先使用 POST 和请求头，避免令牌及正文进入 URL 日志。需要幂等重试时使用标准消息接口。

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

每批 1–500 条，整个 JSON 请求体上限为 10 MiB。`atomic` 默认且只允许 `true`。幂等键通过每条消息的 `idempotency_key` 设置。同一批次一起提交或回滚，成功响应的 `data.items` 包含各条消息结果。

## 从 v1 迁移

将路径前缀从 `/api/v1` 切换为 `/api/v2`。单条、批量、简化推送和查询消息的路径后缀相同。迁移前可继续按原方式使用 v1。

| v1 行为 | 等价的 v2 请求 |
|---|---|
| 省略 `channel_ids` 或传空数组，按路由投递 | 省略 `target_mode` 或填 `routes` |
| 指定通道，省略 `also_apply_routes` 或设为 `false`，即使有路由键也只直发 | 设 `"target_mode":"direct"` |
| 指定通道并设 `also_apply_routes: true` | 设 `"target_mode":"both"` |
| 批量必须传 `atomic: true` | 可保留或省略 |

v1 的 JSON 单条和批量可用查询参数 `also_apply_routes`，与正文显式值冲突时返回 `400`。迁移时移除这个参数和正文中的同名字段，按上表逐条设置模式。v2 会拒绝旧开关。

v1 在 JSON 和简化推送中保留路由键首尾空白，纯文本会去除空白。迁移前请检查依赖空白的匹配规则。跨版本重试时保持规范化后的字段和投递方式一致，避免幂等冲突。

## 响应与排错

写入 SQLite 后返回 `202 Accepted`。单条响应的 `Location` 指向 `GET /api/v2/messages/{id}`，使用原令牌查询，查看 `delivery_summary` 中各状态的数量。无匹配目标且令牌允许接收时，消息状态为 `no_route`。

成功响应含 `data` 和 `request_id`。错误响应含错误码、消息、可选详情和请求 ID。排查时可使用响应头 `X-Request-ID` 关联日志。

```json
{"error":{"code":"VALIDATION_FAILED","message":"消息参数不合法"},"request_id":"01..."}
```

| HTTP 状态 | 处理方法 |
|---|---|
| 400、415、其他 422 | 按错误详情检查参数冲突、媒体类型与字段格式 |
| 401 | 检查令牌、启用状态和有效期 |
| 403 | 检查 `error.details.required_scope` 提示的权限，或核对 `channel_ids` 中的每个 ID 是否有效且已获授权 |
| 409 | 核对幂等键对应的原始请求。`CHANNEL_DISABLED` 或 `CHANNEL_ARCHIVED` 表示指定的通道不可用 |
| 422 `DIRECT_TEMPLATE_UNAVAILABLE` | 为通道的服务提供方创建或启用消息模板 |
| 429 | 查看 `X-RateLimit-Limit`、`X-RateLimit-Remaining` 和 `Retry-After`。若 `details.reason` 为 `burst_exceeded`，需拆分批次或调整突发容量 |
| 503 | 检查服务就绪状态、积压和磁盘空间，按 `Retry-After` 退避 |

同一 IP 多次使用无效令牌也会触发限流。遇到超时或临时错误，重试时保留原幂等键和内容。

## 管理接口

`/api/admin/v1` 使用同源会话 Cookie。写请求携带初始化或登录时取得的 `X-CSRF-Token`。敏感维护与备份操作还需要一次性 `X-Reauth-Token`。分页请求直接使用响应返回的游标。

### 设置通道短 ID

创建通道时可在 `POST /api/admin/v1/channels` 中填写 `short_id`，留空时直接使用系统生成的 `id`。在 `PUT /api/admin/v1/channels/{id}` 中传 `{"short_id":"ops-wecom"}` 可为已有通道设置或修改短 ID，传空字符串清除，省略则保留原值。列表与详情均返回这两个字段。

短 ID 由 1–64 位英文字母、数字、横线和下划线组成，区分大小写。格式无效返回 `422`，与系统 ID 或其他通道保留的短 ID 冲突返回 `409 CHANNEL_SHORT_ID_TAKEN`。改名或清空后，旧短 ID 立即失效，仅原通道可以恢复使用。请同步更新使用旧短 ID 的脚本。克隆的通道会获得新的系统 ID，短 ID 留空。

管理接口路径、路由目标和令牌的 `allowed_channel_ids` 都使用系统 ID。开启直发时允许列表需包含 1–500 个不同的未归档通道。变更短 ID 不影响这些关联。

### 查看令牌

查看可恢复的令牌时，向 `POST /api/admin/v1/api-tokens/unlock` 提交管理员密码，再将短期授权放入 `X-Token-Vault-Grant` 请求头，调用 `POST /api/admin/v1/api-tokens/{id}/reveal`。授权绑定当前会话，默认有效 120 秒，可通过 `POST /api/admin/v1/api-tokens/lock` 提前锁定。

## Agent 和节点目录

`GET /api/admin/v1/agents` 返回 `data.groups` 和 `data.nodes`。使用管理员会话及 CSRF 令牌调用 `POST /api/admin/v1/agents`。操作参数为 `action`，创建时省略顶层 `id`，更新时传入已有 ID 和完整配置。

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

`group` 保存节点组，`group.strategy` 可设为 `capacity`（默认）或 `latency`，更新时省略保留原策略。`node` 保存独立节点，`register` 重新签发接入码，`disconnect` 断开会话，`revoke` 吊销凭据，`delete` 和 `delete_group` 分别删除节点和空组。创建独立节点和重新发码时，响应中的 `data.code` 只返回一次，`data.expires_at` 为 Unix 毫秒。

内嵌节点使用 `action: "embedded"`，首次保存和后续更新都提交完整的 `node`。服务器分配固定 ID，`enabled` 默认为 `false`。停用时将同一份配置的 `enabled` 改为 `false`。无需注册，发码、吊销、断开或删除仅适用于独立节点。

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

列表中的 `node_type` 为 `standalone` 或 `embedded`。独立节点的 `batching` 表示 V3 批量通信可用，`batch_frames` 和 `average_batch_size` 分别是当前会话双向批量帧数和平均每批条数，单条消息帧不计入。

`GET /api/admin/v1/agents/performance?channel_id=<外部通道 ID>` 按需返回当前组的 `strategy`、首选节点 `selected` 和 `reason`。调度依据包括 `capacity`、`latency`、`cold`（样本不足）、`close`（耗时接近）、`only`（唯一空闲节点）、`busy` 和 `offline`。每个节点返回 `samples`、`provider_ms`、`rtt_ms`、`estimated_ms`，不可用的时间值为 `null`。无空闲节点时省略 `selected`。不存在或原生推送通道返回 422。

更新通道期间若其他请求已提交新版配置，接口返回 `409 CHANNEL_VERSION_CONFLICT`。重新读取配置并核对需要修改的项后再提交。

通道创建和编辑支持 `agent_groups` 字符串数组。创建时默认使用 `["default"]`，编辑时省略会保留原配置。外部投递指定一个组，原生通道可授权 1 至 64 个不同的组。投递尝试中的 `agent_id`、`provider_duration_ms` 和 `duration_ms` 分别表示执行节点、平台调用耗时及整次尝试耗时。

系统设置中的 `agent_wss_inner_tls` 与 `push_wss_inner_tls` 分别控制主从与手机的 WSS 内层 TLS。节点同名字段传 `null` 继承，传布尔值覆盖。关闭时在设置请求或节点变更的顶层传 `confirm_wss_proxy_access: true`。节点状态中的 `effective_agent_wss_inner_tls`、`effective_push_wss_inner_tls` 为生效策略，`transport` 和 `tls_version` 为实际主从连接与内层 TLS 版本。`cached_channels` 为独立节点当前会话已确认或内嵌节点本地缓存的通道数。`data.master_fingerprint` 为主节点 Ed25519 签名公钥原始字节的 SHA-256 摘要，使用无填充 Base64URL 编码。

设备通过 [HTTPS 目录](push-protocol.md#更新已绑定设备) 获取授权节点。Agent 通过 [WebSocket 会话](architecture.md#主从会话) 接收任务和回传结果。
