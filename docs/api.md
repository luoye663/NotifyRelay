# API 接入

[返回首页](../README.md) · [快速上手](getting-started.md) · [OpenAPI 定义](../api/openapi.yaml) · [消息生命周期](architecture.md)

## 业务令牌与权限

在控制台创建令牌，通过 `Authorization: Bearer YOUR_TOKEN` 发送。路由示例假设已创建匹配 `operations` 的规则，单独直发无需配置路由。令牌可以设置过期时间、速率、突发容量、默认路由键和无路由时的拒绝策略。

| 操作 | 所需权限 |
|---|---|
| 提交消息 | `messages:send` |
| 查询当前令牌创建的消息 | `messages:read:self` |
| 指定 `channel_ids` 直发 | 发送权限加 `messages:send:direct`，所有指定通道须在令牌的直发允许列表中 |
| 直发并同时应用路由 | 满足直发条件，再增加 `messages:send:routes-and-direct` 并设 `also_apply_routes: true` |

## 选择投递方式

在 **通知通道** 或 **访问令牌 → 允许直接投递的通道** 复制短 ID 或系统 ID。通道名称用于展示，可以重复或修改，不能用来寻址。在线调试时可按名称勾选通道，控制台会把对应 ID 填进 JSON。

下面的示例假设手机通道的短 ID 是 `my-phone`，值班群由 `operations` 路由选中。使用 `POST /api/v1/messages` 和 `Content-Type: application/json` 提交。

| 目标 | JSON 请求体 |
|---|---|
| 由路由选择值班群和模板 | `{"content":"告警","route_key":"operations"}` |
| 仅直发到手机 | `{"content":"告警","channel_ids":["my-phone"]}` |
| 直发给手机，同时通知值班群 | `{"content":"告警","channel_ids":["my-phone"],"route_key":"operations","also_apply_routes":true}` |

- 省略 `channel_ids` 或传空数组时按路由投递。指定通道时默认跳过路由，即使设置了 `route_key`。授权同时应用路由后，仍须在请求里显式开启。
- 直发允许列表只约束 `channel_ids`，路由可以选择列表外的目标。合并时同一通道和同一模板只保留一次，直发优先。模板不同可能产生多条通知。
- 直发按服务提供方自动选择启用且未归档的模板，内置模板优先，同类按创建时间、模板 ID 升序选择。Fake 通道优先使用已有自定义模板，缺少时使用 Fake Text。若需固定模板或配置摘要，请使用路由。
- 单条和批量 JSON 请求均支持直发。批量时在每条消息里分别设置。`also_apply_routes` 也可通过查询参数为整批指定，与任一消息的显式值冲突时返回 `400`。简化推送和纯文本接口只走路由。
- 请求会先将短 ID 转为系统 ID 再去重。同一次幂等重试可以切换这两种写法，其他字段和通道顺序须保持一致。

## 单条消息

```bash
curl --fail-with-body -i http://127.0.0.1:8080/api/v1/messages \
  -H 'Authorization: Bearer YOUR_TOKEN' \
  -H 'Content-Type: application/json' \
  -H 'Idempotency-Key: deploy-123' \
  --data '{"title":"部署完成","content":"健康检查通过","level":"success","source":"deploy","route_key":"operations","metadata":{"Service":"api"}}'
```

- `content` 必填，支持文本和 Markdown。`level` 可选 `debug`、`info`、`success`、`warning`、`error`、`critical`，默认为 `info`。
- 可选的 `group_key` 最多 128 个字符，供原生客户端按来源和稳定键折叠消息。例如 `{"source":"monitor","group_key":"host-1/cpu","title":"CPU 91%","content":"超过阈值"}`。省略时按来源和完整标题分组。每次提交独立投递，分组键参与幂等内容校验。
- 最多添加 32 个标签。`metadata` 可传递模板变量，示例中的 `Service` 对应 `{{ .Service }}`。链接使用 HTTP 或 HTTPS。定时发送最多提前 30 天，过期时间须晚于计划发送时间。
- 单条请求体上限为 1 MiB。可用请求头 `Idempotency-Key` 或正文 `idempotency_key`，同时传入时值须一致。同一令牌用相同键提交相同规范化内容会复用消息，内容冲突返回 `409`。幂等记录随消息清理。

### 纯文本与管道

```bash
printf '服务已就绪\n' | curl --fail-with-body \
  'http://127.0.0.1:8080/api/v1/messages?title=deploy-complete&route_key=operations&level=success' \
  -H 'Authorization: Bearer YOUR_TOKEN' \
  -H 'Content-Type: text/plain; charset=utf-8' --data-binary @-
```

正文作为 `content`。`title`、`route_key`、`level`、`source`、`group_key`、`content_format` 可通过查询参数或对应的 `X-Title`、`X-Route-Key`、`X-Level`、`X-Source`、`X-Group-Key`、`X-Content-Format` 请求头传入，查询参数优先。中文标题推荐使用 JSON 或经过 URL 编码的查询参数。

### 简化推送

```bash
curl --fail-with-body http://127.0.0.1:8080/api/v1/push \
  -H 'Authorization: Bearer YOUR_TOKEN' \
  --data-urlencode 'title=服务恢复' \
  --data-urlencode 'content=各项指标已恢复正常' \
  --data-urlencode 'route_key=operations'
```

`POST /api/v1/push` 接收表单，`GET /api/v1/push` 接收同名查询参数。支持可选的 `group_key`，仅 `content` 为必填消息字段，省略路由键时使用令牌默认值。参数 `token` 也可用于鉴权，与 Bearer 同时提供时须一致。接口拒绝未知参数和重复参数。优先使用 POST 和请求头，避免令牌及正文进入 URL 日志。需要幂等重试时使用标准消息接口。

## 原子批量提交

```bash
curl --fail-with-body http://127.0.0.1:8080/api/v1/messages/batch \
  -H 'Authorization: Bearer YOUR_TOKEN' \
  -H 'Content-Type: application/json' \
  --data '{"atomic":true,"messages":[
    {"content":"节点 A 上线","route_key":"operations","idempotency_key":"node-a-123"},
    {"content":"节点 B 上线","route_key":"operations","idempotency_key":"node-b-123"}
  ]}'
```

每批 1–500 条，整个 JSON 请求体上限为 10 MiB，须设置 `atomic: true`。同一批次一起提交或回滚，成功响应的 `data.items` 包含各条消息结果。

## 响应与排错

写入 SQLite 后返回 `202 Accepted`。单条响应的 `Location` 指向 `GET /api/v1/messages/{id}`，使用原令牌查询，查看 `delivery_summary` 中各状态的数量。无匹配目标且令牌允许接收时，消息状态为 `no_route`。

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
