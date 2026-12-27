# 通知通道

[返回首页](../README.md) · [快速上手](getting-started.md) · [网络配置](configuration.md) · [扩展通道](development.md)

先[接入 Agent](agents.md)。在 **通知通道 → 新建通道** 选择平台和执行组，保存后先点击 **测试**。在 **投递任务** 确认结果，再启用通道并将它设为路由目标。测试任务可在启用前运行。

## 内置通道

| 通道类型 | 主要配置 | 消息格式与选项 |
|---|---|---|
| [NotifyRelay 客户端](#notifyrelay-客户端) `notifyrelay` | 保存后在「管理设备」中扫码配对 | 文本、Markdown，点击查看详情、打开链接或启动 Android 应用 |
| Telegram `telegram` | `bot_token`、`chat_id` | 文本、HTML、MarkdownV2，可指定话题、静默通知、内容保护和 HTTPS API 基址 |
| 邮件 `smtp` | `host`、`port`、`security`、`from_address`、`to` | 文本、HTML，支持抄送、密送、回复地址和发件人名称 |
| 钉钉 `dingtalk_robot` | `webhook_url` | 文本、Markdown，支持加签和按手机号或用户 ID 提醒 |
| 飞书 `feishu_robot` | `webhook_url` | 文本、富文本、卡片，支持签名和语言设置 |
| 企业微信 `wecom_robot` | `webhook_url` | 文本、Markdown、Markdown V2，支持按用户或手机号提醒 |
| 通用 Webhook `generic_webhook` | `url`、`method`、`content_type`、`body_template` | 文本、Markdown、JSON，支持自定义请求头、鉴权、签名和响应匹配 |
| 本地测试 `fake` | `mode` | 模拟成功、超时、限流、服务端错误或永久失败，不连接外部平台 |

控制台通过 `GET /api/admin/v1/provider-types` 读取当前版本的字段、默认值、显示条件和校验规则。通道的密钥字段加密保存，查询时仅返回掩码状态。编辑时省略密钥或留空可保留原值。

## NotifyRelay 客户端

1. [启用原生推送端口](deployment.md#原生推送端口)，确认手机能访问面板 HTTPS 地址和相应节点。服务端自动管理直连和 WSS 内层的证书，WSS 公网证书由 HTTPS 代理提供。
2. 在「客户端 → 添加客户端」输入通道名称，选择一个或多个授权推送组。已有「NotifyRelay 客户端」通道可从通知通道页进入「管理设备」。验证管理员密码后生成二维码，有效期 5 分钟。二维码仅生成时返回一次，关闭弹窗后可重新签发。
3. 用支持 V4 配对码和 [NRP/2](push-protocol.md) 的客户端扫描。每个通道绑定一台设备。「客户端」页可筛选在线、离线、待配对或有积压的设备。点击设备查看线路、加密方式、网络、心跳间隔、最近通信和[连接诊断](operations.md#原生推送监控)。
4. 点击「测试发送」。看到「已入箱，等待手机确认」时消息仍在等待回执。确认「手机已接收」或「手机已读」后启用通道。点击「查看投递记录」可查询这个通道的历史。API 直发优先使用内置文本模板，点击打开详情。要指定动作，请创建自定义模板并绑定到路由目标。
5. 测试断网恢复可用「断开连接」，原凭证仍然有效。更换设备请用「解除绑定」，会停用通道并取消原绑定的未接收消息。完成新配对后重新启用。已保存在原设备上的内容需要在该设备上清理。

在手机「设置 → 推送节点」刷新列表并测速。默认自动选择，点击节点可固定。修改节点地址或通道授权组后刷新目录即可。

| 点击动作 | 模板 extra_template_fields |
|---|---|
| 详情（默认） | `{"action":"detail"}` |
| 打开消息 URL | `{"action":"url","target":"{{ .URL }}"}`，消息缺少可用 URL 时显示详情 |
| 打开固定链接 | `{"action":"url","target":"https://example.org/dashboard"}` |
| 启动应用 | `{"action":"app","target":"com.example.app"}`，由手机检查是否可启动 |

队列状态 `succeeded` 表示已完成本地入箱事务。单独的 `device_status` 为 `enqueued`（已入箱）、`received`（客户端已持久化）、`read`（已读）、`expired`（已过期）或 `cancelled`（已取消）。手机离线不消耗投递重试次数。有效期为入箱后 7 天，若消息指定更早的过期时间则以其为准。普通停用选择保留时暂停下发，重新启用后补发仍有效的消息。

## 连接设置

- **邮件**。按服务商要求选择 TLS 或 STARTTLS，加密模式使用 TLS 1.2 及以上。明文模式仅适用于无需凭据的服务器。
- **通用 Webhook**。可选择 Bearer、Basic 或自定义请求头鉴权，按接收端要求设置 HMAC-SHA256 签名、成功状态码和响应正文匹配条件。JSON 模板中的动态值应使用 `json` 函数转义。
- **HTTP 通道**。默认拒绝回环和私网目标。需要访问内部 Webhook 时，在[系统设置](configuration.md)中按需启用私网访问。全局 HTTP 代理适用于所有 HTTP 通道，SMTP 独立连接。

## 限流和失败处理

`rate_per_second` 控制每秒速率，`burst` 控制突发容量，`max_concurrency` 限制在途请求数。`timeout_ms` 限制单次调用耗时，`max_attempts` 限制总尝试次数。各通道有独立的默认值。

平台限流、临时网络错误和可重试的服务端错误按策略退避，支持时采用 `Retry-After`。鉴权失败、无效载荷等永久错误或尝试耗尽的任务进入死信。先查看投递尝试中的错误码和脱敏响应摘要，修复配置并测试成功后再重放。
