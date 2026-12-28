# NotifyRelay

![Go](https://img.shields.io/badge/Go-007D9C?style=flat-square&logo=go&logoColor=white)
![SQLite](https://img.shields.io/badge/SQLite-164563?style=flat-square&logo=sqlite&logoColor=white)
![React](https://img.shields.io/badge/React-20232A?style=flat-square&logo=react&logoColor=white)
![TypeScript](https://img.shields.io/badge/TypeScript-3178C6?style=flat-square&logo=typescript&logoColor=white)
![Vite](https://img.shields.io/badge/Vite-6941D9?style=flat-square&logo=vite&logoColor=white)
![Tailwind CSS](https://img.shields.io/badge/Tailwind_CSS-087EA4?style=flat-square&logo=tailwindcss&logoColor=white)
![Docker](https://img.shields.io/badge/Docker-1369BC?style=flat-square&logo=docker&logoColor=white)

NotifyRelay 是一个自托管的通知中继服务。业务系统通过统一的 HTTP API 提交消息，NotifyRelay 按规则选择通道、渲染模板并异步投递。Go 二进制文件包含管理控制台，消息和投递记录保存在本地 SQLite 数据库中。

[界面预览](#界面预览) · [快速开始](#快速开始) · [部署指南](docs/deployment.md) · [API 参考](docs/api.md) · [架构设计](docs/architecture.md) · [性能报告](docs/performance-report.md)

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

- **分布式执行** — 通过[节点组](docs/agents.md#节点组怎么用)为通道指定可用的网络出口，支持主备切换，按剩余容量或实际投递延迟选择同级节点。
- **多通道推送** — 支持 [NotifyRelay 原生客户端](docs/providers.md#notifyrelay-客户端)、Telegram、SMTP 邮件、钉钉、飞书、企业微信和通用 Webhook，内置 Fake 通道供本地测试。
- **路由与模板** — 按来源、级别、标签等条件分发消息，在控制台预览模板、测试规则。
- **摘要聚合** — 将同一时间窗口内的同类告警合并发送，减少重复通知。
- **可靠投递** — 支持幂等接入、定时发送、通道限流、退避重试、熔断和死信重放。
- **权限与追踪** — 为不同业务分配独立令牌，限制可用通道和速率，追踪消息、投递尝试和管理操作。

## 性能表现

在 2 个逻辑 CPU、CGO SQLite、32 并发、Fake 通道无模拟延迟的测试中，内嵌节点、Unix Socket 和 WSS 加内层 TLS 的吞吐量中位数分别为 **5,296.6、4,916.4 和 4,699.2 条/秒**。详见[各场景实测和历史基准](docs/performance-report.md)。

## 快速开始

- **首次使用** — 先按[部署指南](docs/deployment.md)选择单进程或同机双进程，再按[快速上手](docs/getting-started.md)创建通道、配置路由并发送第一条通知。
- **已有主节点** — 在其他机器上[独立部署 Agent](docs/deployment.md#独立部署-agent)，为通道增加网络出口或手机接入点。
- **升级已有实例** — 查看 [Agent V3 升级说明](docs/agents.md#v3-升级与通信安全)和[备份与恢复步骤](docs/operations.md#升级与停机)。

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
| [部署指南](docs/deployment.md) | 主节点安装、内嵌与独立 Agent 部署、推送端口及反向代理 |
| [节点管理](docs/agents.md) | 节点分组、通道授权、主备切换、调度策略与通信安全 |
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
