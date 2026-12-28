# NotifyRelay

![Go](https://img.shields.io/badge/Go-007D9C?style=flat-square&logo=go&logoColor=white)
![SQLite](https://img.shields.io/badge/SQLite-164563?style=flat-square&logo=sqlite&logoColor=white)
![React](https://img.shields.io/badge/React-20232A?style=flat-square&logo=react&logoColor=white)
![TypeScript](https://img.shields.io/badge/TypeScript-3178C6?style=flat-square&logo=typescript&logoColor=white)
![Vite](https://img.shields.io/badge/Vite-6941D9?style=flat-square&logo=vite&logoColor=white)
![Tailwind CSS](https://img.shields.io/badge/Tailwind_CSS-087EA4?style=flat-square&logo=tailwindcss&logoColor=white)
![Docker](https://img.shields.io/badge/Docker-1369BC?style=flat-square&logo=docker&logoColor=white)

NotifyRelay 是一个自托管的通知中继服务。业务系统通过统一的 HTTP API 提交消息，NotifyRelay 按规则选择通道、渲染模板并异步投递。Go 二进制文件包含管理控制台，消息和投递记录保存在本地 SQLite 数据库中。

[界面预览](#界面预览) · [快速上手](docs/getting-started.md) · [部署指南](docs/deployment.md) · [API 参考](docs/api.md) · [架构设计](docs/architecture.md) · [性能报告](docs/performance-report.md)

## 界面预览

[![NotifyRelay 控制台概览，展示消息统计、资源趋势、队列积压和通道健康状态](docs/img/202612_000av.png)](docs/img/202612_000av.png?raw=1)

<details>
<summary>展开更多截图 · 通道、模板、路由、访问令牌与投递记录</summary>

| 通知通道 | 编辑 Telegram 通道 |
|:---:|:---:|
| [![通道列表与健康状态](docs/img/202612_000aw.png)](docs/img/202612_000aw.png?raw=1) | [![配置 Telegram 机器人、目标会话和发送限额](docs/img/202612_000ax.png)](docs/img/202612_000ax.png?raw=1) |
| **消息模板** | **模板编辑与预览** |
| [![按平台管理消息模板](docs/img/202612_000ay.png)](docs/img/202612_000ay.png?raw=1) | [![编辑模板并预览渲染结果](docs/img/202612_000az.png)](docs/img/202612_000az.png?raw=1) |
| **路由规则** | **路由草稿测试** |
| [![查看路由优先级和启用状态](docs/img/202612_000b0.png)](docs/img/202612_000b0.png?raw=1) | [![配置匹配条件与投递目标并测试路由](docs/img/202612_000b1.png)](docs/img/202612_000b1.png?raw=1) |
| **访问令牌** | **消息记录** |
| [![管理 API 令牌及其权限和有效期](docs/img/202612_000b2.png)](docs/img/202612_000b2.png?raw=1) | [![按条件检索消息与处理状态](docs/img/WYL8B0nlMJ.png)](docs/img/WYL8B0nlMJ.png?raw=1) |
| **投递任务** | **重试与熔断设置** |
| [![查看通道投递结果和响应状态码](docs/img/202612_000b4.png)](docs/img/202612_000b4.png?raw=1) | [![设置退避间隔与熔断策略](docs/img/202612_000b5.png)](docs/img/202612_000b5.png?raw=1) |

</details>

下载仓库后，用浏览器打开 [`docs/gallery.html`](docs/gallery.html) 可在灯箱中放大和切换截图。

## 核心功能

- **分布式执行** — 主节点可以启用内嵌节点，也可连接不同地区的 [Agent](docs/agents.md)。每组按容量或平台投递延迟分配任务，支持主备优先级。
- **多通道推送** — 支持 [NotifyRelay 原生客户端](docs/providers.md#notifyrelay-客户端)、Telegram、SMTP 邮件、钉钉、飞书、企业微信和通用 Webhook，内置 Fake 通道供本地测试。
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

上表为引入 Agent 前的历史基准，使用并发为 32 的本地 Fake 通道。实际外部投递速度还取决于网络延迟和平台限额。详见[测试方法、队列优化对照与历史数据](docs/performance-report.md)。

## 快速开始

从 V2 升级请同步更新主节点和 Agent，保留数据卷，反代及远程连接改用 `/api/agent/v3/connect`。从 Agent V1 升级时需统一更新主节点、Agent 和 Android 客户端，为每个节点重新发码。已有 V4 手机保留绑定。详见 [V3 升级与通信安全](docs/agents.md#v3-升级与通信安全)。

### 1. 使用 Docker Compose 启动

单进程部署可将 [compose.single.yaml](compose.single.yaml) 保存为 `compose.yaml`，使用下方相同的初始化命令。新装和升级均默认关闭内嵌节点。

开发分支请先按[本地镜像说明](docs/agents.md#docker-compose)构建两个角色共用的镜像。双进程部署使用已发布版本时，将 [compose.yaml](compose.yaml) 和 [.env.example](.env.example) 下载到同一个空目录，在该目录执行以下命令。请保存终端输出的初始化令牌。

```bash
umask 077
setup_token="$(openssl rand -base64 32)"
sed "s|^APP_SETUP_TOKEN=.*$|APP_SETUP_TOKEN=${setup_token}|" .env.example > .env
printf '初始化令牌：%s\n' "$setup_token"
docker compose up -d notifyrelay
```

启动后检查服务是否就绪。

```bash
curl --fail http://127.0.0.1:8080/readyz
```

Compose 默认将 HTTP 管理端口映射到本机，发布 `26549/tcp` 供客户端直连，并将 `26550/tcp` 映射到宿主机回环地址供 HTTPS 代理回源。推送默认关闭，在[系统设置中开启](docs/deployment.md#原生推送端口)后才开始监听。远程部署请参考[反向代理与其他安装方式](docs/deployment.md)。

### 2. 配置第一条路由

1. 打开 [管理控制台](http://127.0.0.1:8080)，用初始化令牌创建管理员。随后删除 `.env` 中的 `APP_SETUP_TOKEN`，执行 `docker compose up -d notifyrelay`。
2. 单进程部署在 **节点管理 → 内嵌节点** 勾选 **启用内嵌节点** 和 **外部投递**，保存即可。双进程部署在 **节点管理 → 默认组** 添加具备外部投递能力的节点。将接入码写入 `.env` 的 `AGENT_JOIN_CODE`，执行 `docker compose up -d agent`。节点在线后删除接入码并再次执行该命令。详见[同机和异地接入](docs/agents.md)。
3. 新建 Fake 通道，结果选择“成功”，测试并启用通道。
4. 新建并启用路由，匹配 `route_key` 等于 `operations`，选择该通道和内置文本模板，使用即时投递。
5. 创建具有 `messages:send` 权限的 API 令牌，替换下方的 `YOUR_TOKEN`。

### 3. 发送消息

```bash
curl --fail-with-body http://127.0.0.1:8080/api/v2/messages \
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
| [节点管理](docs/agents.md) | 同机与异地接入、区域分组、主备切换和故障恢复 |
| [部署指南](docs/deployment.md) | Compose、Linux 脚本、Docker、二进制与 Nginx |
| [配置参考](docs/configuration.md) | 环境变量、系统设置、出站代理、Turnstile |
| [运维指南](docs/operations.md) | 升级、监控、备份恢复、磁盘空间排查 |

### 开发与维护

| 文档 | 内容 |
|---|---|
| [系统架构](docs/architecture.md) | 存储设计、消息生命周期与队列调度 |
| [原生推送方案](docs/native-push-plan.md) | 架构、可靠投递、心跳和[TCP 与 WSS 千连接实测](docs/performance-results/wss.md) |
| [NRP/2 协议](docs/push-protocol.md) | [TCP / WSS 及自动选择](docs/deployment.md#原生推送端口)、Protobuf、扫码配对和[Android 开发交接](docs/android-client.md) |
| [本地开发](docs/development.md) | 环境、构建、测试、SQLite 驱动与通道扩展 |
| [前端开发](web/README.md) | React 控制台、开发代理和前端检查 |
| [性能报告](docs/performance-report.md) | 吞吐量、延迟、资源消耗与故障恢复 |
| [发布流程](docs/release-workflow.md) | 版本校验、构建产物与发布操作 |

## 安全与版本

- [安全策略与私密漏洞报告](SECURITY.md)
- [下载发布包与查看版本记录](https://github.com/luoye663/NotifyRelay/releases)
