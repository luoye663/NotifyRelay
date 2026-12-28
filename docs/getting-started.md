# 快速上手：发送第一条通知

[返回首页](../README.md) · [部署指南](deployment.md) · [通知通道](providers.md) · [API 接入](api.md)

完成[部署指南](deployment.md#快速部署docker-compose)启动服务后，按以下 6 步即可通过内置 Fake 通道走通完整链路（接入真实平台时换成对应通道即可）。

## 1. 初始化管理员

1. 打开控制台（Compose 默认地址为 `http://127.0.0.1:8080`），创建管理员账号（密码 12–128 位）。
2. 当服务监听非回环地址时（包括 Docker Compose 默认配置），需要填入部署时生成的 `APP_SETUP_TOKEN`（可从[部署终端输出或 `.env` 文件](deployment.md#1-下载配置并生成初始化令牌)获取）。

> **提示**：创建管理员后初始化入口会自动关闭，**无需修改配置或重启服务**。后续点击右上角头像进入 **账号安全** 可管理登录会话或修改密码（修改密码会退出其他会话）。

## 2. 创建并测试通道

确保 **节点管理** 中至少有一个在线节点已开启 **外部投递**（按[快速部署](deployment.md#快速部署docker-compose)启用[内嵌节点](agents.md#内嵌节点)即可；多机或双进程场景见[同机接入](agents.md#同机接入)和[独立部署 Agent](deployment.md#独立部署-agent)）。

1. 进入 **通知通道 → 新建通道**，选择 **Fake**（结果选 **成功**）。
2. 名称填 `demo`，可选短 ID 填 `demo-fake`，「执行节点组」保留 **默认组**（详见[节点组怎么用](agents.md#节点组怎么用)）。
3. 保存后点击 **测试**，确认投递成功后再**启用**通道。点击列表中的健康状态可查看失败次数、最近错误和恢复时间。

## 3. 配置消息模板（可选）

进入 **消息模板** 可直接使用内置模板，或点击 **克隆** 自定义标题与正文：

```text
标题模板：{{ .Title }}
正文模板：{{ .Content }}
```

- 在模板中引用自定义变量（如 `{{ .Service }}`）后，编辑器会自动生成实时预览表单；发消息时通过 `metadata` 传入同名字段（区分大小写）。
- JSON 模板中使用 `{{ json .Service }}` 自动完成转义。

## 4. 配置路由规则

进入 **路由规则 → 新建路由**，创建并启用一条规则：匹配 `route_key` 等于 `operations`，投递目标选 `demo` 和内置模板 `Fake Text`（即时投递）。

- **匹配条件**：支持按「全部 / 任一 / 均不满足」组合 `route_key`、`level`、`source`、`title`、`content`、`tags` 和 `metadata`。
- **投递模式**：除即时投递外，可切换为 **摘要聚合（digest）** 合并窗口内同类告警，在 **摘要桶** 中查看状态。
- **优先级与试算**：规则按 `priority` 从小到大匹配，开启 `stop_on_match` 命中即停。保存前可在右侧 **草稿测试台** 实时验证，保存后可点击 **路由试算** 输入 `{"content":"测试","route_key":"operations"}` 检查命中结果（不会实际发送）。

## 5. 创建 API 令牌

进入 **访问令牌** 创建业务令牌，按需勾选权限：

- **常规按路由发送**：保留 `messages:send` 即可；需查询自身消息状态时追加 `messages:read:self`。
- **省略 `route_key`**：可配置默认路由键（如 `operations`），调用时即可省略该字段。
- **防漏配保护**：建议勾选 **没有可投递目标时拒绝请求**，方便联调时发现路由未命中。
- **按通道直发（可选）**：勾选 **允许通过 channel_ids 指定通道** 并选择 `demo`；仅当直发同时也要走路由时，再开启下方高级选项并在请求中传 `"target_mode": "both"`。

> 创建后请妥善保存令牌（支持查看的令牌可通过管理员密码解锁再次查看）。也可以直接在 **API 调用与调试** 页面在线发请求测试。

## 6. 发送消息

将 `YOUR_TOKEN` 替换为上一步创建的令牌：

```bash
curl --fail-with-body http://127.0.0.1:8080/api/v2/messages \
  -H 'Authorization: Bearer YOUR_TOKEN' \
  -H 'Content-Type: application/json' \
  -H 'Idempotency-Key: alert-api-latency-001' \
  --data '{
    "title": "API 延迟过高",
    "content": "p95 延迟已超过 800ms",
    "content_format": "text",
    "level": "critical",
    "source": "monitoring",
    "route_key": "operations",
    "tags": ["env:prod", "service:api"],
    "metadata": { "service": "api", "region": "cn-east" }
  }'
```

若令牌已授权直发，也可跳过路由直接指定通道短 ID（或系统 ID）：

```bash
curl --fail-with-body -i http://127.0.0.1:8080/api/v2/messages \
  -H 'Authorization: Bearer YOUR_TOKEN' \
  -H 'Content-Type: application/json' \
  --data '{"content":"直发测试","channel_ids":["demo-fake"]}'
```

收到 `202 Accepted` 即表示消息已入队。相同幂等键加相同内容重试会复用已有结果，发送新告警时请更换 `Idempotency-Key`。更多接口用法见 [API 接入](api.md)。

## 7. 查看投递与处理失败

- **概览**：支持切换近 1 小时 / 6 小时 / 24 小时 / 7 天统计，点击指标卡可直接跳转到对应筛选列表（成功率按选定时间内的成功与死信总数计算）。
- **消息记录**：支持按来源、路由键和接入时间检索，点开详情可查看命中规则、投递尝试与摘要桶。
- **投递任务**：查看每次投递的状态码与错误详情。临时网络错误、限流和 5xx 会自动退避重试，也可手动点击 **立即重试**。
- **死信任务**：鉴权失败、参数错误或重试耗尽的任务进入死信；修复通道配置后可单条或批量（当前页）**重放**。
- **策略调整**：重试退避、熔断参数、数据保留周期及出站代理均可在 **系统设置** 中实时修改，无需重启。
