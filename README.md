# NotifyRelay

NotifyRelay 是一个自托管的通知中继服务。它将应用提交的消息持久化到 SQLite，再根据路由规则异步投递至 Telegram、SMTP、钉钉、飞书、企业微信或通用 Webhook。内置的 Fake 提供方可用于不连接外部服务的本地验证。

主要能力包括：

- 管理员会话与 API 令牌认证，支持令牌权限、通道白名单、限流和过期时间。
- 加密保存通道密钥，支持安全消息模板、路由规则与摘要聚合。
- 消息持久化、幂等提交、异步投递、重试、熔断、死信和重放。
- 管理控制台可查看消息、投递任务、死信、摘要桶、审计日志和系统状态。

## 运行环境

- Go 1.26.x（仓库锁定为 1.26.5）
- Node.js 24 LTS
- 通过 Corepack 使用 pnpm 11.5.1

版本声明位于 `.tool-versions`、`.nvmrc`、`go.mod` 和 `web/package.json`。执行 `make bootstrap` 可检查版本并安装锁定的前端依赖。

当前 Go 模块路径为占位符 `github.com/yourname/notifyrelay`。确定仓库地址后，请同步修改 `go.mod` 与 Go 导入路径。

## 本地体验

以下命令启动后端和前端开发服务器，用于体验管理控制台和消息接口：

```bash
go run ./cmd/notifyd serve --bind 127.0.0.1:8080 --data-dir ./data
NOTIFYRELAY_API_TARGET=http://127.0.0.1:8080 pnpm --dir web dev
```

在浏览器打开 Vite 输出的地址，首次访问时创建管理员账户。服务会在 `data/master.key` 自动生成权限为 `0600` 的主密钥；也可通过 `APP_MASTER_KEY` 提供 Base64 编码的 32 字节密钥。

## 使用教程


### 1. 初始化管理员账户

首次打开控制台时，填写管理员用户名和 12 至 128 个字符的密码。若服务监听在非本机回环地址，初始化页面还会要求填写启动时设置的 `APP_SETUP_TOKEN`。创建成功后，使用该账户登录控制台。

### 2. 创建并验证通知通道

进入左侧的 **通知通道**，点击 **新建通道**，选择提供方并填写页面展示的必填项。密钥类字段只在写入时可见，保存后会加密存储。

| 提供方         | 必填连接信息                                     | 说明                                                      |
| -------------- | ------------------------------------------------ | --------------------------------------------------------- |
| Telegram       | `bot_token`、`chat_id`                           | 支持话题 ID、解析模式和静默通知等选项。                   |
| SMTP           | `host`、`port`、`security`、`from_address`、`to` | 支持 TLS、STARTTLS 或显式明文模式；明文模式不能携带凭据。 |
| 钉钉机器人     | `webhook_url`                                    | 可选签名密钥和 @ 提醒配置。                               |
| 飞书机器人     | `webhook_url`                                    | 可选签名密钥和语言设置。                                  |
| 企业微信机器人 | `webhook_url`                                    | 支持成员和手机号 @ 提醒。                                 |
| 通用 Webhook   | `url`、`method`、`content_type`、`body_template` | 可配置请求头、鉴权、HMAC 签名、响应匹配和超时。           |
| Fake           | `mode`                                           | 确定性的测试通道，不会发起外部网络请求。                  |

保存后的通道默认处于禁用状态。先在通道列表点击 **测试**，再到 **投递任务** 查看测试结果；确认成功后点击 **启用**。未启用的通道不会被工作进程投递。

HTTP 类提供方默认拒绝回环、私有、链路本地和元数据服务地址。该限制是出站安全措施，并非通道配置错误。

### 3. 选择或创建消息模板

进入 **消息模板**。系统内置模板不可直接修改，可以点击 **克隆** 后编辑。新建模板时，提供方类型和格式必须与目标通道兼容；常用模板内容如下：

```text
标题模板：{{ .Title }}
正文模板：{{ .Content }}
```

编辑页面右侧会实时使用示例消息预览最终载荷。确认预览符合目标平台要求后保存并启用模板。

在标题或正文中输入自定义变量（例如 `{{ .Content1 }}`）后，编辑器会自动生成变量类型、必填和默认值配置，并在示例消息表单中增加对应输入项。正式消息通过同名 `metadata` 字段提供变量值，字段名区分大小写：

```json
{
  "title": "数据库延迟过高",
  "content": "告警详情",
  "metadata": {
    "Content1": "p95 延迟超过 800ms"
  }
}
```

JSON 格式模板应使用 `{{ json .Content1 }}`，确保字符串和结构化值被正确转义。

### 4. 创建路由规则

路由规则决定什么消息发往哪个通道与模板。进入 **路由规则**，点击 **新建**，将以下 JSON 中的 `CHANNEL_ID` 和 `TEMPLATE_ID` 替换为实际 ID：

```json
{
  "name": "生产告警",
  "priority": 100,
  "enabled": true,
  "stop_on_match": true,
  "match": {
    "all": [
      { "field": "route_key", "op": "eq", "value": "operations" },
      { "field": "level", "op": "in", "value": ["error", "critical"] }
    ],
    "any": [],
    "none": []
  },
  "targets": [
    {
      "channel_id": "CHANNEL_ID",
      "template_id": "TEMPLATE_ID",
      "enabled": true,
      "delivery_mode": "immediate",
      "delivery_priority": 0,
      "aggregate_max_items": 100,
      "aggregate_overflow": "count_only"
    }
  ]
}
```

已登录控制台时，可在浏览器开发者工具的 Console 执行以下命令获取 ID：

```js
const [channels, templates] = await Promise.all([
  fetch("/api/admin/v1/channels").then((r) => r.json()),
  fetch("/api/admin/v1/templates").then((r) => r.json()),
]);
console.table(
  channels.data.items.map(({ id, name, provider_type }) => ({
    id,
    name,
    provider_type,
  })),
);
console.table(
  templates.data.items.map(({ id, name, provider_type, format }) => ({
    id,
    name,
    provider_type,
    format,
  })),
);
```

规则按 `priority` 从小到大匹配。`stop_on_match: true` 表示命中该规则后不再继续匹配后续规则。保存前可在同一页面的 **测试匹配** 中粘贴消息 JSON 验证结果。

若要把多条消息汇总后发送，将目标的 `delivery_mode` 改为 `digest`，并额外设置 `aggregate_window_ms`（1,000 至 3,600,000）、`aggregate_key_template`、`aggregate_max_items` 和 `aggregate_overflow`。摘要处理状态可在 **摘要桶** 中查看。

### 5. 创建调用方 API 令牌

进入 **访问令牌**，创建一个令牌：

- 对按路由发送的应用，保留 `messages:send`；需要读取自己提交的消息时再添加 `messages:read:self`。
- 可填写默认路由键，例如 `operations`，避免调用方每次重复传递 `route_key`。
- 勾选 **无匹配路由时拒绝请求**，可避免告警因路由配置错误而被静默接受。
- 令牌完整值只显示一次。应立即写入调用方的密钥管理系统，切勿提交到代码仓库或日志。

`messages:send:direct` 允许调用方绕过路由直接指定通道，但必须同时为令牌配置允许的通道 ID。`messages:send:routes-and-direct` 用于同时直接投递和匹配路由的场景。

### 6. 从应用发送消息

使用创建的令牌向消息接口提交 JSON。`202 Accepted` 表示消息已经持久化，并不表示外部平台已经完成投递。

```bash
curl --fail-with-body http://127.0.0.1:8080/api/v1/messages \
  -H 'Authorization: Bearer YOUR_TOKEN' \
  -H 'Content-Type: application/json' \
  -H 'Idempotency-Key: alert-api-latency-20260802-001' \
  --data '{
    "title":"API 延迟过高",
    "content":"p95 延迟已超过 800ms",
    "content_format":"text",
    "level":"critical",
    "source":"monitoring",
    "route_key":"operations",
    "tags":["env:prod","service:api"],
    "metadata":{"service":"api","region":"cn-east"}
  }'
```

消息正文 `content` 为必填项；级别可使用 `debug`、`info`、`success`、`warning`、`error` 或 `critical`。同一幂等键重复提交相同消息是安全的；用同一键提交不同内容会返回 `409`。

#### 简化推送

只需标题、正文和路由键时，可以使用简化推送接口。POST 接受 URL 编码表单，Token 可通过 `token` 参数或 Bearer 请求头提供：

```bash
curl --fail-with-body http://127.0.0.1:8080/api/v1/push \
  --data-urlencode 'token=YOUR_TOKEN' \
  --data-urlencode 'title=API 恢复' \
  --data-urlencode 'content=各项指标已恢复正常' \
  --data-urlencode 'route_key=operations'
```

`GET /api/v1/push` 接受相同的 query 参数。`content` 必填且不能为空，`title` 和 `route_key` 可选；省略路由键时使用令牌默认值。GET 会使 Token 和消息内容出现在 URL、浏览器历史及部分代理日志中，而且 GET/POST 简化接口均不提供幂等键，因此自动化调用优先使用 POST 并谨慎重试。

批量提交使用 `POST /api/v1/messages/batch`，一次包含 1 至 500 条消息，并设置 `atomic: true`。完整字段和响应契约见 [`api/openapi.yaml`](api/openapi.yaml)。

### 7. 确认投递与处理失败

发送消息后，按以下顺序检查：

1. 在 **消息记录** 中按标题、来源、路由键或状态查找消息，并打开详情查看关联投递。
2. 在 **投递任务** 中检查每次尝试的状态、HTTP 状态和错误信息；可对重试中的任务执行 **立即重试**。
3. 无法继续投递的任务会进入 **死信任务**。修复通道或外部服务后，可单条或批量 **重放**。

系统会对瞬时网络错误、限流和部分 5xx 响应进行有界退避重试，并在支持时遵循 `Retry-After`。鉴权失败、无效载荷等永久错误会进入死信，不应依赖自动重试恢复。

## 服务命令

```bash
go run ./cmd/notifyd version
go run ./cmd/notifyd migrate status --data-dir ./data
go run ./cmd/notifyd migrate up --data-dir ./data
go run ./cmd/notifyd doctor --data-dir ./data
```

服务提供 `/healthz`、基于数据库状态的 `/readyz`、管理接口 `/api/admin/v1`、消息接入接口 `/api/v1` 与 Prometheus 指标 `/metrics`。还提供在线备份相关命令。

## 开发检查

```bash
make bootstrap
make fmt
make lint
make test
make test-race
make web-test
make api-generate
make e2e
make check
make build
```

## 参考文档

- [配置参考](docs/configuration.md)
- [提供方配置](docs/providers.md)
- [API 参考](docs/api.md)
- [运维参考](docs/operations.md)
