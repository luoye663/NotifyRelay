# 通知通道

[返回首页](../README.md) · [快速上手](getting-started.md) · [配置参考](configuration.md) · [扩展通道](development.md)

创建通道前，先确认 **节点管理** 中已有在线执行节点（单机[启用内嵌节点](agents.md#内嵌节点)即可，多机场景见[节点管理](agents.md)）。在 **通知通道 → 新建通道** 选择平台和执行组，保存后先点击 **测试**（启用前即可测试），确认成功后再启用并加入路由。

## 内置通道

在多节点环境中，先升级管理端和目标执行组内的节点，再启用新平台。控制台通过 `GET /api/admin/v1/provider-types` 获取表单、校验规则和 `category` 分类。未识别分类的通道显示在「其他」。

**个人与设备推送**（`push`）

| 通道类型 | 凭据与目标 | 消息格式与选项 |
|---|---|---|
| [NotifyRelay 客户端](#notifyrelay-客户端) `notifyrelay` | 在「管理设备」中扫码或复制配对码 | 文本、Markdown，支持查看详情、打开链接或启动 Android 应用 |
| [Server酱](https://github.com/easychen/serverchan-sdk#readme) `serverchan` | 从 [Turbo](https://sct.ftqq.com/)、[Server酱³](https://sc3.ft07.com/) 或 [Max](https://max.ft07.com/) 复制 `send_key`，按原始大小写粘贴 | 文本、Markdown。自动识别版本，³ 和 Max 可填 `tags` |
| [PushPlus](https://www.pushplus.plus/doc/guide/api.html) `pushplus` | 填入用户或消息令牌 `token`，推送到群组时再填群组编码 `topic` | 文本、Markdown、HTML |
| [WxPusher 极简推送](https://wxpusher.zjiecode.com/docs/spt.html) `wxpusher` | 在 WxPusher 客户端「我的 → SPT」复制个人推送令牌，填入 `spt`。每个通道填写一个令牌 | 文本、Markdown、HTML，标题用作摘要，支持原文链接 |
| [Bark](https://github.com/Finb/Bark#readme) `bark` | 从客户端推送地址中取出 `device_key`，默认服务地址为 `https://api.day.app` | 文本，分组 `group`、铃声 `sound`、图标 `icon`、通知级别 `level`、点击链接 |
| [PushDeer](https://github.com/easychen/pushdeer#readme) `pushdeer` | 在客户端创建并复制 `push_key`，默认服务地址为 `https://api2.pushdeer.com` | 文本、Markdown |
| [ntfy](https://docs.ntfy.sh/publish/) `ntfy` | 默认使用 `https://ntfy.sh`，填写订阅主题 `topic`。受保护的主题可填 `access_token` | 文本、Markdown，优先级 1–5、标签 `tags`、点击链接 |
| [Gotify](https://gotify.net/docs/pushmsg) `gotify` | 填写 `server_url`，在 Gotify 的 Apps 中创建应用，复制应用令牌 `app_token` | 文本、Markdown，优先级 0–10 |
| [Pushover](https://pushover.net/api) `pushover` | 填写应用令牌 `app_token` 和用户或群组密钥 `user_key`，可用 `device` 指定设备 | 文本、HTML，优先级 -2 至 1、铃声 `sound`、点击链接 |

WxPusher、Bark、ntfy、Pushover 默认附带消息的 `url`，仅接受 HTTP 或 HTTPS 链接。关闭 `open_url` 可以停用。优先级字段为 `priority`，标签用英文逗号分隔。

WxPusher 的摘要最多 100 个字符，正文最多 40000 个字符且不超过 65535 个 UTF-8 字节。超长时默认截断，可将 `oversize_policy` 设为 `reject`。超过 1000 个字符的链接会被省略。投递成功表示 WxPusher 已受理，实际收件请在客户端确认。

**团队协作**（`chat`）

| 通道类型 | 凭据与目标 | 消息格式与选项 |
|---|---|---|
| Telegram `telegram` | `bot_token`、`chat_id` | 文本、HTML、MarkdownV2，支持话题、静默通知、内容保护和自定义 HTTPS API 基址 |
| 钉钉 `dingtalk_robot` | `webhook_url` | 文本、Markdown，支持加签和按手机号或用户 ID 提醒 |
| 飞书 `feishu_robot` | `webhook_url` | 文本、富文本、卡片，支持签名和语言设置 |
| 企业微信 `wecom_robot` | `webhook_url` | 文本、Markdown、Markdown V2，支持按用户或手机号提醒 |
| [Slack](https://docs.slack.dev/messaging/sending-messages-using-incoming-webhooks/) `slack_webhook` | 在应用中启用 Incoming Webhooks，授权频道，复制地址到 `webhook_url` | 文本、Slack mrkdwn（模板选 Markdown），`unfurl_links` 控制链接和媒体预览 |
| [Discord](https://discord.com/developers/docs/resources/webhook#execute-webhook) `discord_webhook` | 从频道设置的「集成」复制 `webhook_url`。发到现有子频道时填 `thread_id` | 文本、Markdown，可设 `username`、`avatar_url`，默认禁止消息触发提及 |
| [Microsoft Teams](https://learn.microsoft.com/en-us/microsoftteams/platform/webhooks-and-connectors/how-to/add-incoming-webhook) `teams_workflow` | 在 Workflows 中创建接收 Webhook 并发布卡片的工作流，选择允许任何人调用，复制触发地址到 `webhook_url` | 文本，自动将标题和正文组成 Adaptive Card。工作流受理后，可在运行历史中检查后续步骤 |
| [Google Chat](https://developers.google.com/workspace/chat/quickstart/webhooks) `google_chat_webhook` | 从聊天室的 Webhook 设置复制完整 `webhook_url`，保留 `key` 和 `token` | 文本。填写 `thread_key` 后，同一标识的消息发到同一线程 |

**邮件与通用**（`general`）

| 通道类型 | 主要配置 | 消息格式与选项 |
|---|---|---|
| 邮件 `smtp` | `host`、`port`、`security`、`from_address`、`to` | 文本、HTML，支持抄送、密送、回复地址和发件人名称 |
| 通用 Webhook `generic_webhook` | `url`、`method`、`content_type`、`body_template` | 文本、Markdown、JSON，支持自定义请求头、鉴权、签名和响应匹配 |
| 本地测试 `fake` | `mode` | 模拟成功、超时、限流、服务端错误或永久失败，不连外部平台 |

## 模板与自建服务

- API 直发使用平台内置模板。要使用其他格式，在「模板」中克隆该平台的内置模板，修改消息格式并预览，再将模板绑定到路由目标。Slack、Discord、Google Chat 会将标题放在正文前，正文模板只需写 `{{ .Content }}`。
- Bark、PushDeer、ntfy 和 Gotify 支持自建。将 `server_url` 填为执行节点能访问的服务根地址，例如 `https://push.example.org/gotify`。保留反向代理的路径前缀，省略发送接口路径、主题、密钥和查询参数。
- 通道密钥字段加密存储，查询时仅返回掩码。编辑时留空或省略即可保留已有密钥。公开 ntfy 服务的主题名应难以猜测，有保密需求时请启用访问控制。

## 连接设置

- **邮件（SMTP）**：按服务商要求选择 TLS 或 STARTTLS（TLS 1.2+），明文模式仅适用于无需凭据的内网服务器。SMTP 直连，不走 HTTP 出站代理。
- **通用 Webhook** 支持 Bearer、Basic 或自定义请求头鉴权，可配置 HMAC-SHA256 签名、成功状态码与响应体匹配。请求体模板默认用 `{{ .Body }}` 原样发送已渲染的正文，最终请求体上限为 256 KiB。JSON 模板动态值请用 `{{ json .Var }}` 转义。
- **私网与出站代理**：HTTP 通道默认拒绝回环与私网目标，访问内网 Webhook 或自建推送服务需在[系统设置](configuration.md#出站代理与私网目标)按需开启。全局 HTTP 代理适用于所有 HTTP 通道（节点/组代理可覆盖）。

## 限流和失败处理

每个通道均可独立配置以下参数（均带默认值）：

- **速率与并发**：`rate_per_second`（每秒速率）、`burst`（突发容量）、`max_concurrency`（最大并发）。
- **超时与重试**：`timeout_ms`（单次超时）、`max_attempts`（总尝试次数）。

平台限流（优先遵循 `Retry-After`）、临时网络错误和可重试 5xx 会自动退避重试；鉴权失败、无效参数等永久错误或重试耗尽会进入死信队列。排查时先看投递记录中的错误码与脱敏响应，修复并测试通过后再重放。

| 投递记录 | 排查方法 |
|---|---|
| `TARGET_NOT_ALLOWED` | 检查执行节点的 DNS 解析、服务地址及私网访问设置 |
| `UNAUTHORIZED`、`FORBIDDEN` | 核对令牌、完整 Webhook 地址、应用及目标权限 |
| `RATE_LIMITED` | 调低通道速率，核对平台配额和重试时间 |
| `MALFORMED_RESPONSE` | 检查地址是否指向正确服务，反向代理是否返回登录页或其他非预期内容 |
| `PAYLOAD_TOO_LARGE` | 缩短模板或消息，或将 `oversize_policy` 从 `reject` 改为 `truncate` |
| `WXPUSHER_1001`、`WXPUSHER_TARGET_1001` | 核对 SPT 是否完整有效。长消息可尝试缩短正文，WxPusher 转换后的 HTML 也受 65535 字节限制 |

## NotifyRelay 客户端

### 配对与测试

Android 客户端和桌面浏览器扩展使用同一套 [NRP/2 协议](push-protocol.md)。一个通道绑定一台设备，浏览器的每个用户配置文件视为独立设备。手机和电脑需要同时收信时，分别创建通道，再把它们添加到同一条路由。各端独立确认接收和已读。

1. 按[原生推送端口](deployment.md#原生推送端口)开启服务。浏览器需要至少一个已授权、在线并配置了 WSS 的节点。
2. 在 **客户端 → 添加客户端** 填写名称并选择授权推送组，验证管理员密码生成 5 分钟有效的配对码。已有通道可在通知通道页点击 **管理设备**。
3. Android 使用手机扫码。Chrome 或 Firefox 在控制台点击 **复制配对码**，粘贴到 NotifyRelay 扩展，核对面板域名后确认连接并授权访问。配对码含一次性密钥，注意剪贴板历史与跨设备同步。
4. 点击 **测试发送**，确认状态从「已入箱」变为「设备已接收」或「设备已读」后启用通道。

客户端可在设置中刷新节点目录、测速或固定节点。控制台「客户端」页可按在线、离线、待配对和积压筛选，点击设备可查看线路、心跳与[连接诊断](operations.md#原生推送监控)。

浏览器运行时扩展在后台接收消息，无需保持控制台页面打开。浏览器完全退出后，在下次启动并恢复连接时补收有效消息。关闭桌面提醒时仍会保存消息和确认接收。

### 自定义通知点击动作

API 直发默认打开详情页；如需指定点击动作，创建自定义模板并绑定到路由目标，在模板 `extra_template_fields` 中配置：

| 点击动作 | 模板 `extra_template_fields` |
|---|---|
| 详情（默认） | `{"action":"detail"}` |
| 打开消息 URL | `{"action":"url","target":"{{ .URL }}"}`（缺少可用 URL 时退回详情） |
| 打开固定链接 | `{"action":"url","target":"https://example.org/dashboard"}` |
| 启动应用 | `{"action":"app","target":"com.example.app"}`（Android 检查是否可启动，浏览器显示本地详情） |

<details>
<summary>设备状态、离线有效期与解绑说明</summary>

- **投递与设备状态**：队列状态 `succeeded` 仅表示消息已完成本地入箱；实际接收状态见 `device_status`：`enqueued`（已入箱）、`received`（设备已持久化）、`read`（已读）、`expired`（已过期）或 `cancelled`（已取消）。
- **离线补发**：设备离线不消耗投递重试次数。消息默认保留 7 天（若消息设置了更早的 `expires_at` 则以其为准）。停用通道时选择保留会暂停下发，重新启用后补发仍有效的消息。
- **断开与解绑**：「断开连接」仅用于测试断网恢复，原凭证仍有效；更换设备请使用「解除绑定」，会停用通道并取消未接收消息，重新配对后再启用（原设备已保存的内容需在本地清理）。

</details>
