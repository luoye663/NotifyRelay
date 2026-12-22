NotifyRelay 是一个自托管的通知中继服务。业务系统通过统一的 HTTP API 提交消息，NotifyRelay 按规则选择通道、渲染模板并异步投递。Go 二进制文件包含管理控制台，消息和投递记录保存在本地 SQLite 数据库中。

[快速上手](docs/getting-started.md) · [部署指南](docs/deployment.md) · [API 参考](docs/api.md) · [架构设计](docs/architecture.md) · [性能报告](docs/performance-report.md)

## 核心功能

- **多通道推送** — 支持 Telegram、SMTP 邮件、钉钉、飞书、企业微信和通用 Webhook，内置 Fake 通道供本地测试。
- **路由与模板** — 按来源、级别、标签等条件分发消息，在控制台预览模板、测试规则。
- **摘要聚合** — 将同一时间窗口内的同类告警合并发送，减少重复通知。
- **可靠投递** — 支持幂等接入、定时发送、通道限流、退避重试、熔断和死信重放。
- **权限与追踪** — 为不同业务分配独立令牌，限制可用通道和速率，追踪消息、投递尝试和管理操作。

## 性能表现

在已有 100 万条历史消息的 SQLite 数据库上，4 个客户端共提交 50,000 条消息，每批 100 条。服务使用 2 个逻辑 CPU，Go 内存软限制为 192 MiB。

| 指标 | 纯 Go SQLite | CGO 原生 SQLite（默认） |
|---|---:|---:|
| 入队速度 | 3,204 条/秒 | **6,324 条/秒** |
| 积压清空阶段消费速度 | 3,785 条/秒 | **5,246 条/秒** |
| 每批请求 P95 延迟 | 237.37 ms | **115.68 ms** |
| 入队后清空耗时 | 11.11 秒 | **7.98 秒** |
| 从开始提交到队列清空 | 26.74 秒 | **15.91 秒** |
| 投递成功率 | 100% | 100% |

测试使用并发为 32 的本地 Fake 通道。实际外部投递速度还取决于网络延迟和平台限额。详见[测试方法、队列优化对照与历史数据](docs/performance-report.md)。

## 快速开始

### 1. 使用 Docker Compose 启动

将 [compose.yaml](compose.yaml) 和 [.env.example](.env.example) 下载到同一个空目录，在该目录执行以下命令。请保存终端输出的初始化令牌。

```bash
umask 077
setup_token="$(openssl rand -base64 32)"
sed "s|^APP_SETUP_TOKEN=.*$|APP_SETUP_TOKEN=${setup_token}|" .env.example > .env
printf '初始化令牌：%s\n' "$setup_token"
docker compose up -d
```

启动后检查服务是否就绪。

```bash
curl --fail http://127.0.0.1:8080/readyz
```

默认端口仅供本机访问。远程部署请参考[反向代理与其他安装方式](docs/deployment.md)。

### 2. 配置第一条路由

1. 打开 [管理控制台](http://127.0.0.1:8080)，用初始化令牌创建管理员。随后删除 `.env` 中的 `APP_SETUP_TOKEN`，执行 `docker compose up -d --force-recreate`。
2. 新建 Fake 通道，结果选择“成功”，测试并启用通道。
3. 新建并启用路由，匹配 `route_key` 等于 `operations`，选择该通道和内置文本模板，使用即时投递。
4. 创建具有 `messages:send` 权限的 API 令牌，替换下方的 `YOUR_TOKEN`。

### 3. 发送消息

```bash
curl --fail-with-body http://127.0.0.1:8080/api/v1/messages \
  -H 'Authorization: Bearer YOUR_TOKEN' \
  -H 'Content-Type: application/json' \
  --data '{"title":"部署完成","content":"服务已就绪","route_key":"operations"}'
```

收到 `202 Accepted` 表示消息已写入数据库。在控制台的 **消息记录** 中打开对应消息，查看投递结果。接入真实通知平台请参阅[快速上手](docs/getting-started.md)。

## 文档导航

### 使用与接入

| 文档 | 内容 |
|---|---|
| [快速上手](docs/getting-started.md) | 管理员初始化、模板、路由、发送与排错 |
| [通知通道](docs/providers.md) | 各平台配置、消息格式、网络策略 |
| [API 参考](docs/api.md) | 鉴权、单条与批量推送、幂等、错误处理 |
| [OpenAPI](api/openapi.yaml) | 机器可读的接口定义 |

### 部署与运维

| 文档 | 内容 |
|---|---|
| [部署指南](docs/deployment.md) | Compose、Linux 脚本、Docker、二进制与 Nginx |
| [配置参考](docs/configuration.md) | 环境变量、系统设置、出站代理、Turnstile |
| [运维指南](docs/operations.md) | 升级、监控、备份恢复、磁盘空间排查 |

### 开发与维护

| 文档 | 内容 |
|---|---|
| [系统架构](docs/architecture.md) | 存储设计、消息生命周期与队列调度 |
| [本地开发](docs/development.md) | 环境、构建、测试、SQLite 驱动与通道扩展 |
| [前端开发](web/README.md) | React 控制台、开发代理和前端检查 |
| [性能报告](docs/performance-report.md) | 吞吐量、延迟、资源消耗与故障恢复 |
| [发布流程](docs/release-workflow.md) | 版本校验、构建产物与发布操作 |

## 安全与版本

- [安全策略与私密漏洞报告](SECURITY.md)
- [下载发布包与查看版本记录](https://github.com/luoye663/NotifyRelay/releases)
