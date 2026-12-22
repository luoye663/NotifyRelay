# 通知通道

[返回首页](../README.md) · [快速上手](getting-started.md) · [网络配置](configuration.md) · [扩展通道](development.md)

在 **通知通道 → 新建通道** 选择平台，保存后先点击 **测试**。在 **投递任务** 确认结果，再启用通道并将它设为路由目标。测试任务可在启用前运行。

## 内置通道

| 通道类型 | 主要配置 | 消息格式与选项 |
|---|---|---|
| Telegram `telegram` | `bot_token`、`chat_id` | 文本、HTML、MarkdownV2，可指定话题、静默通知、内容保护和 HTTPS API 基址 |
| 邮件 `smtp` | `host`、`port`、`security`、`from_address`、`to` | 文本、HTML，支持抄送、密送、回复地址和发件人名称 |
| 钉钉 `dingtalk_robot` | `webhook_url` | 文本、Markdown，支持加签和按手机号或用户 ID 提醒 |
| 飞书 `feishu_robot` | `webhook_url` | 文本、富文本、卡片，支持签名和语言设置 |
| 企业微信 `wecom_robot` | `webhook_url` | 文本、Markdown、Markdown V2，支持按用户或手机号提醒 |
| 通用 Webhook `generic_webhook` | `url`、`method`、`content_type`、`body_template` | 文本、Markdown、JSON，支持自定义请求头、鉴权、签名和响应匹配 |
| 本地测试 `fake` | `mode` | 模拟成功、超时、限流、服务端错误或永久失败，不连接外部平台 |

控制台通过 `GET /api/admin/v1/provider-types` 读取当前版本的字段、默认值、显示条件和校验规则。通道的密钥字段加密保存，查询时仅返回掩码状态。编辑时省略密钥或留空可保留原值。

## 连接设置

- **邮件**。按服务商要求选择 TLS 或 STARTTLS，加密模式使用 TLS 1.2 及以上。明文模式仅适用于无需凭据的服务器。
- **通用 Webhook**。可选择 Bearer、Basic 或自定义请求头鉴权，按接收端要求设置 HMAC-SHA256 签名、成功状态码和响应正文匹配条件。JSON 模板中的动态值应使用 `json` 函数转义。
- **HTTP 通道**。默认拒绝回环和私网目标。需要访问内部 Webhook 时，在[系统设置](configuration.md)中按需启用私网访问。全局 HTTP 代理适用于所有 HTTP 通道，SMTP 独立连接。

## 限流和失败处理

`rate_per_second` 控制每秒速率，`burst` 控制突发容量，`max_concurrency` 限制在途请求数。`timeout_ms` 限制单次调用耗时，`max_attempts` 限制总尝试次数。各通道有独立的默认值。

平台限流、临时网络错误和可重试的服务端错误按策略退避，支持时采用 `Retry-After`。鉴权失败、无效载荷等永久错误或尝试耗尽的任务进入死信。先查看投递尝试中的错误码和脱敏响应摘要，修复配置并测试成功后再重放。
