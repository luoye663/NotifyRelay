# 通知通道

[返回首页](../README.md) · [快速上手](getting-started.md) · [配置参考](configuration.md) · [扩展通道](development.md)

创建通道前，先确认 **节点管理** 中已有在线执行节点（单机[启用内嵌节点](agents.md#内嵌节点)即可，多机场景见[节点管理](agents.md)）。在 **通知通道 → 新建通道** 选择平台和执行组，保存后先点击 **测试**（启用前即可测试），确认成功后再启用并加入路由。

## 内置通道

| 通道类型 | 主要配置 | 消息格式与选项 |
|---|---|---|
| [NotifyRelay 客户端](#notifyrelay-客户端) `notifyrelay` | 保存后在「管理设备」中扫码配对 | 文本、Markdown，支持点击查看详情、打开链接或启动 Android 应用 |
| Telegram `telegram` | `bot_token`、`chat_id` | 文本、HTML、MarkdownV2，支持话题、静默通知、内容保护和自定义 HTTPS API 基址 |
| 邮件 `smtp` | `host`、`port`、`security`、`from_address`、`to` | 文本、HTML，支持抄送、密送、回复地址和发件人名称 |
| 钉钉 `dingtalk_robot` | `webhook_url` | 文本、Markdown，支持加签和按手机号或用户 ID 提醒 |
| 飞书 `feishu_robot` | `webhook_url` | 文本、富文本、卡片，支持签名和语言设置 |
| 企业微信 `wecom_robot` | `webhook_url` | 文本、Markdown、Markdown V2，支持按用户或手机号提醒 |
| 通用 Webhook `generic_webhook` | `url`、`method`、`content_type`、`body_template` | 文本、Markdown、JSON，支持自定义请求头、鉴权、签名和响应匹配 |
| 本地测试 `fake` | `mode` | 模拟成功、超时、限流、服务端错误或永久失败，不连外部平台 |

> 通道密钥字段加密存储，查询时仅返回掩码；编辑时留空或省略即可保留原密钥。控制台通过 `GET /api/admin/v1/provider-types` 获取各通道字段与校验规则。

## 连接设置

- **邮件（SMTP）**：按服务商要求选择 TLS 或 STARTTLS（TLS 1.2+），明文模式仅适用于无需凭据的内网服务器。SMTP 直连，不走 HTTP 出站代理。
- **通用 Webhook**：支持 Bearer、Basic 或自定义请求头鉴权，可配置 HMAC-SHA256 签名、成功状态码与响应体匹配；JSON 模板动态值请用 `{{ json .Var }}` 转义。
- **私网与出站代理**：HTTP 通道默认拒绝回环与私网目标，访问内网 Webhook 需在[系统设置](configuration.md#出站代理与私网目标)按需开启。全局 HTTP 代理适用于所有 HTTP 通道（节点/组代理可覆盖）。

## 限流和失败处理

每个通道均可独立配置以下参数（均带默认值）：

- **速率与并发**：`rate_per_second`（每秒速率）、`burst`（突发容量）、`max_concurrency`（最大并发）。
- **超时与重试**：`timeout_ms`（单次超时）、`max_attempts`（总尝试次数）。

平台限流（优先遵循 `Retry-After`）、临时网络错误和可重试 5xx 会自动退避重试；鉴权失败、无效参数等永久错误或重试耗尽会进入死信队列。排查时先看投递记录中的错误码与脱敏响应，修复并测试通过后再重放。

## NotifyRelay 客户端

> **按需查看**：仅在使用 NotifyRelay 手机原生推送客户端时需要配置。

### 扫码配对与测试

1. 按[原生推送端口](deployment.md#原生推送端口)开启服务，确认手机能访问面板 HTTPS 地址及推送节点。
2. 在 **客户端 → 添加客户端** 填写名称并选择授权推送组（已有通道可在通知通道页点击 **管理设备**），验证管理员密码生成 5 分钟有效的二维码。
3. 使用支持 V4 配对码和 [NRP/2](push-protocol.md) 的手机客户端扫码（每个通道绑定一台设备）。
4. 点击 **测试发送**，确认状态从「已入箱」变为「手机已接收」或「手机已读」后启用通道。

> 手机可在「设置 → 推送节点」刷新节点目录、测速或手动固定节点。在控制台「客户端」页可按在线/离线/待配对/积压筛选，点击设备查看线路、心跳与[连接诊断](operations.md#原生推送监控)。

### 自定义通知点击动作

API 直发默认打开详情页；如需指定点击动作，创建自定义模板并绑定到路由目标，在模板 `extra_template_fields` 中配置：

| 点击动作 | 模板 `extra_template_fields` |
|---|---|
| 详情（默认） | `{"action":"detail"}` |
| 打开消息 URL | `{"action":"url","target":"{{ .URL }}"}`（缺少可用 URL 时退回详情） |
| 打开固定链接 | `{"action":"url","target":"https://example.org/dashboard"}` |
| 启动应用 | `{"action":"app","target":"com.example.app"}`（由手机检查是否可启动） |

<details>
<summary>设备状态、离线有效期与解绑说明</summary>

- **投递与设备状态**：队列状态 `succeeded` 仅表示消息已完成本地入箱；实际接收状态见 `device_status`：`enqueued`（已入箱）、`received`（手机已持久化）、`read`（已读）、`expired`（已过期）或 `cancelled`（已取消）。
- **离线补发**：手机离线不消耗投递重试次数。消息默认保留 7 天（若消息设置了更早的 `expires_at` 则以其为准）。停用通道时选择保留会暂停下发，重新启用后补发仍有效的消息。
- **断开与解绑**：「断开连接」仅用于测试断网恢复，原凭证仍有效；更换手机请使用「解除绑定」，会停用通道并取消未接收消息，重新配对后再启用（原设备已保存的内容需在本地清理）。

</details>
