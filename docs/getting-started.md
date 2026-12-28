# 发送第一条通知

[返回首页](../README.md) · [部署指南](deployment.md) · [通知通道](providers.md) · [API 参考](api.md)

以下示例通过 Fake 通道模拟一次成功投递。接入真实平台时，换成配置好的通知通道即可。

## 1. 初始化管理员

打开控制台（Compose 默认地址为 `http://127.0.0.1:8080`），创建管理员账号，密码长度为 12–128 位。服务监听非回环地址时，填写部署时生成的 `APP_SETUP_TOKEN`。Compose 在容器内监听所有地址，因此首次初始化也需要令牌。

初始化完成后清除启动配置中的 `APP_SETUP_TOKEN`。

- Compose 删除 `.env` 中的对应行，再执行 `docker compose up -d notifyrelay`。
- systemd 编辑 `/etc/notifyrelay/notifyrelay.env`，再执行 `sudo systemctl restart notifyrelay`。
- Docker 命令行部署时，使用原数据卷重新创建容器，省略 `-e APP_SETUP_TOKEN`。

登录后，点击右上角的头像进入 **账号安全**。可以查看登录设备、撤销其他会话或修改密码。修改密码会退出其他会话，当前会话继续有效。

## 2. 创建并测试通道

在「节点管理 → 内嵌节点」启用外部投递，或[接入独立 Agent](agents.md)，并确认默认组有在线节点。测试任务也要等待对应组有空闲名额。

在 **通知通道 → 新建通道** 中选择 **Fake**，结果设为 **成功**，命名为 `demo`，将可选的短 ID 设为 `demo-fake`。保存后点击 **测试**，在弹窗确认投递成功，再启用通道。点击列表中的健康状态可查看连续失败次数、最近错误和恢复投递时间。

## 3. 配置消息模板（可选）

在 **消息模板** 中可复用内置模板，或点击 **克隆** 自定义标题和正文。

```text
标题模板：{{ .Title }}
正文模板：{{ .Content }}
```

- 在模板里写自定义变量（例如 `{{ .Service }}`）后，编辑器会自动生成对应的配置项与实时预览表单。发消息时通过`metadata` 中的同名字段传值（区分大小写）。
- JSON 模板里使用 `{{ json .Service }}` 即可自动完成转义。

## 4. 配置路由规则

进入 **路由规则 → 新建路由**，创建并启用一条规则，匹配 `route_key` 等于 `operations`，目标选择 `demo` 和内置模板 `Fake Text`，使用即时投递。

1. **匹配条件** — 按「全部满足 / 任一满足 / 均不满足」组合条件，支持按 `route_key`、`level`、`source`、`title`、`content`、`tags` 和 `metadata` 匹配。
2. **投递目标** — 选择上一步创建的通道和模板。若想合并高频告警，可将投递模式切换为 **摘要聚合（digest）**，设置聚合窗口与上限，后续可在 **摘要桶** 查看聚合状态。
3. **优先级与测试** — 规则按 `priority` 从小到大匹配，开启 `stop_on_match` 后命中即停。保存前可在右侧 **草稿测试台** 实时验证命中效果。

保存后点击 **路由试算**，输入 `{"content":"测试","route_key":"operations"}`，确认命中规则和最终投递目标。试算只检查已启用的路由，不会发送通知。

## 5. 创建 API 令牌

在 **访问令牌** 中创建业务令牌，按调用需求选择权限。

- 常规业务按路由推送保留 `messages:send` 即可。需要查询自己发出的消息状态时追加 `messages:read:self`。
- 可设置默认路由键（例如 `operations`），调用方即可省略 `route_key`。
- 勾选 **没有可投递目标时拒绝请求**，便于联调时发现路由漏配。
- 如需直发，勾选 **允许通过 channel_ids 指定通道**，再勾选 `demo`。仅当直发时也要匹配路由，才需要开启下方高级选项，并在 v2 请求中传入 `"target_mode": "both"`。

创建后保存令牌。对于支持查看的令牌，可在控制台使用管理员密码解锁后再次查看。也可以进入 **API 调用与调试** 在线发送请求。

## 6. 发送消息

将 `YOUR_TOKEN` 替换为上一步创建的令牌。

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

若已授权直发，可用下面的请求跳过路由。将 `demo-fake` 替换为从通知通道列表复制的短 ID 或系统 ID。

```bash
curl --fail-with-body -i http://127.0.0.1:8080/api/v2/messages \
  -H 'Authorization: Bearer YOUR_TOKEN' \
  -H 'Content-Type: application/json' \
  --data '{"content":"直发测试","channel_ids":["demo-fake"]}'
```

收到 `202 Accepted` 后，记下响应中的消息 ID。使用相同的幂等键和相同请求内容重试会复用已有结果。发送新的告警时请更换幂等键。

## 7. 查看投递与处理失败

- **概览** — 可切换最近 1 小时、6 小时、24 小时或 7 天。接入量只计外部消息，投递量含测试和重放。成功率按所选时间内创建的现存任务计算，分母为成功与死信数之和。当前待处理、死信和通道健康状态独立于时间范围。点击指标卡可查看对应的筛选结果。
- **消息记录** — 用高级筛选按来源、路由键和接入时间检索。打开消息可查看命中规则、投递尝试和摘要桶。
- **投递任务** — 查看每次投递的状态码和错误信息。瞬时网络错误、限流和 5xx 会自动退避重试，也可以手动点 **立即重试**。
- **死信任务** — 鉴权失败、参数错误或重试耗尽的任务会进入死信队列。修复通道后可单条或批量 **重放**。仅能批量操作当前页的死信，重放后点击新任务链接查看进度。
- **策略调整** — 重试退避、熔断参数、数据保留周期及出站代理均可在 **系统设置** 中实时修改，无需重启。
