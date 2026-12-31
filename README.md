# NotifyRelay

![Go](https://img.shields.io/badge/Go-007D9C?style=flat-square&logo=go&logoColor=white)
![SQLite](https://img.shields.io/badge/SQLite-164563?style=flat-square&logo=sqlite&logoColor=white)
![PostgreSQL](https://img.shields.io/badge/PostgreSQL-4169E1?style=flat-square&logo=postgresql&logoColor=white)
![React](https://img.shields.io/badge/React-20232A?style=flat-square&logo=react&logoColor=white)
![TypeScript](https://img.shields.io/badge/TypeScript-3178C6?style=flat-square&logo=typescript&logoColor=white)
![Vite](https://img.shields.io/badge/Vite-6941D9?style=flat-square&logo=vite&logoColor=white)
![Tailwind CSS](https://img.shields.io/badge/Tailwind_CSS-087EA4?style=flat-square&logo=tailwindcss&logoColor=white)
![Docker](https://img.shields.io/badge/Docker-1369BC?style=flat-square&logo=docker&logoColor=white)

NotifyRelay 是一个轻量、自托管的通知中继服务。业务系统通过统一的 HTTP API 提交消息，NotifyRelay 按规则选择通道、渲染模板并可靠投递。单个 Go 二进制内置管理控制台，默认使用本地 SQLite，零外部依赖即可运行。多通道并发投递或已有数据库的部署也可以选择 [PostgreSQL 16+](docs/postgresql.md)。

[快速开始](#快速开始) · [界面预览](#界面预览) · [部署指南](docs/deployment.md) · [API 接入](docs/api.md) · [文档导航](#文档导航)

## 快速开始

控制台、Android 和浏览器扩展分别保存语言偏好。默认跟随浏览器或系统，按语言列表顺序选择首个支持的语言。中文各地区使用简体中文，其他未匹配的语言回退到英语。在控制台登录页或顶栏的语言按钮、Android 欢迎页或设置、扩展配对页或设置中可切换语言，选择跟随模式可恢复自动选择。API 系统提示统一使用英文，消息内容、用户模板和自定义名称保留原文。

1. **启动服务** — 按 [部署指南 · 快速部署](docs/deployment.md#快速部署docker-compose) 用单容器 Docker Compose 启动（约 2 分钟完成），或使用 [Linux 安装脚本](docs/deployment.md#linux-安装脚本systemd)。
2. **发送第一条通知** — 按 [快速上手](docs/getting-started.md) 初始化管理员、启用内嵌节点、配置通道与路由并调用 API 发送消息。
3. **按需扩展（可选）** — 需要外网域名访问时配置 [Nginx 反向代理](docs/deployment.md#反向代理nginx)；需要多机/异地网络出口或手机原生推送时，查看 [独立部署 Agent](docs/deployment.md#独立部署-agent) 与 [原生推送端口](docs/deployment.md#原生推送端口)。

> **从旧版升级？** 先查看 [V4 升级与通信安全](docs/agents.md#v4-升级与通信安全) 与 [升级与恢复](docs/operations.md#升级与停机)。

## 核心功能

- **多通道推送** — 内置 [20 种通道](docs/providers.md)，包括 NotifyRelay 客户端、Server酱、PushPlus、WxPusher、Bark、PushDeer、ntfy、Gotify、Pushover、Telegram、钉钉、飞书、企业微信、Slack、Discord、Microsoft Teams、Google Chat、SMTP 邮件、通用 Webhook 和本地测试。
- **[通知编排](docs/getting-started.md#可视化通知编排)** — 在可视化模式中拖入规则和通道，逐条连线设置模板和投递方式，用 **模拟路由** 对比草稿和已生效配置后再保存。切到列表模式可直接编辑单条规则。
- **路由与模板** — 按来源、级别、标签和元数据灵活分发，在控制台实时预览模板、模拟路由匹配。
- **摘要聚合** — 将时间窗口内的同类告警自动合并发送，降低告警风暴干扰。
- **可靠投递** — 支持幂等去重、定时发送、通道限流、退避重试、熔断保护与死信重放。
- **权限与追踪** — 按业务分配独立 API 令牌（限定权限、通道与速率），完整追踪消息、投递尝试与审计日志。
- **分布式执行（可选）** — 支持按[节点组](docs/agents.md#节点组怎么用)分配多地网络出口与手机推送接入点，支持主备切换与按容量/延迟自动调度。

## 界面预览

[![NotifyRelay 控制台概览，展示消息统计、资源趋势、队列积压和通道健康状态](docs/img/202612_000av.png)](docs/img/202612_000av.png?raw=1)

[![通知编排，展示同一通道的多个节点、命中路径、目标去重和草稿对比](docs/img/route-orchestration.png)](docs/img/route-orchestration.png?raw=1)

<details>
<summary>展开更多截图 · 通道、模板、路由、访问令牌与投递记录</summary>

| 通知通道 | 编辑 Telegram 通道 |
|:---:|:---:|
| [![通道列表与健康状态](docs/img/202612_000aw.png)](docs/img/202612_000aw.png?raw=1) | [![配置 Telegram 机器人、目标会话和发送限额](docs/img/202612_000ax.png)](docs/img/202612_000ax.png?raw=1) |
| **消息模板** | **模板编辑与预览** |
| [![按平台管理消息模板](docs/img/202612_000ay.png)](docs/img/202612_000ay.png?raw=1) | [![编辑模板并预览渲染结果](docs/img/202612_000az.png)](docs/img/202612_000az.png?raw=1) |
| **路由规则 · 列表模式** | **路由草稿测试** |
| [![查看路由优先级和启用状态](docs/img/202612_000b0.png)](docs/img/202612_000b0.png?raw=1) | [![配置匹配条件与投递目标并测试路由](docs/img/202612_000b1.png)](docs/img/202612_000b1.png?raw=1) |
| **访问令牌** | **消息记录** |
| [![管理 API 令牌及其权限和有效期](docs/img/202612_000b2.png)](docs/img/202612_000b2.png?raw=1) | [![按条件检索消息与处理状态](docs/img/WYL8B0nlMJ.png)](docs/img/WYL8B0nlMJ.png?raw=1) |
| **投递任务** | **重试与熔断设置** |
| [![查看通道投递结果和响应状态码](docs/img/202612_000b4.png)](docs/img/202612_000b4.png?raw=1) | [![设置退避间隔与熔断策略](docs/img/202612_000b5.png)](docs/img/202612_000b5.png?raw=1) |

</details>

下载仓库后，用浏览器打开 [`docs/gallery.html`](docs/gallery.html) 可在灯箱中放大和切换截图。

## 性能表现

将主服务和数据库限制在相同的两个逻辑 CPU 上，分别测量 SQLite 和 PostgreSQL。使用本机零延迟 Fake 通道，每通道并发上限 32。投递吞吐从第一批 HTTP 请求发出计至 5,000 条全部写回成功。

| 五轮中位数 | SQLite | PostgreSQL |
|---|---:|---:|
| 单发 HTTP 接入 P95 | 3.87 ms | 1.94 ms |
| 单通道投递 | 4,675 条/秒 | 5,286 条/秒 |
| 八通道投递 | 5,671 条/秒 | 5,311 条/秒 |

详见[双库性能对照](docs/performance-results/dual-backend.md)，包括独立运行 PostgreSQL、平台发送耗时 50 ms 和数据库延迟对吞吐的影响。[历次性能报告](docs/performance-report.md)还收录了不同 Agent 部署方式的实测。

## 文档导航

### 入门与接入

| 文档 | 适合何时阅读 |
|---|---|
| [部署指南](docs/deployment.md) | 首次快速部署、Nginx 反代、其他安装方式、独立 Agent 与手机推送端口 |
| [PostgreSQL](docs/postgresql.md) | 数据库选型、账号权限、容器与二进制配置、在线备份和升级恢复 |
| [快速上手](docs/getting-started.md) | 初始化管理员、创建通道、配模板与路由、发送第一条消息 |
| [通知通道](docs/providers.md) | 各平台通道配置项、NotifyRelay 手机与浏览器客户端配对、限流与重试规则 |
| [API 接入](docs/api.md) | 业务推送 API（单条/批量/简化推送）、令牌权限、错误码与 OpenAPI（[openapi.yaml](api/openapi.yaml)） |

### 运维与进阶

| 文档 | 适合何时阅读 |
|---|---|
| [配置参考](docs/configuration.md) | 环境变量、Compose 参数、系统设置、出站代理与 Turnstile |
| [Web 在线更新](docs/web-update.md) | 主服务与独立节点升级、签名配置、版本保留及自动回退 |
| [抗量子签名与 Agent V4](docs/post-quantum-security.md) | 首次迁移、身份与密钥管理、混合密钥交换和性能实测 |
| [运维指南](docs/operations.md) | 健康检查、升级停机、备份恢复、磁盘保护与 Prometheus 监控 |
| [节点管理](docs/agents.md) | 多出口节点分组、主备切换、调度策略与 Agent V4 通信安全 |

### 开发与架构

<details>
<summary>展开开发文档、协议规范与性能实测</summary>

| 文档 | 内容 |
|---|---|
| [系统架构](docs/architecture.md) | 存储设计、消息生命周期与队列调度 |
| [本地开发](docs/development.md) | 开发环境、构建、测试、SQLite 驱动与扩展通道 |
| [前端开发](web/README.md) | React 控制台、开发代理和前端检查 |
| [原生推送方案](docs/native-push-plan.md) | 架构、可靠投递、心跳与[TCP/WSS 千连接实测](docs/performance-results/wss.md) |
| [NRP/2 协议](docs/push-protocol.md) | [TCP/WSS 接入](docs/deployment.md#原生推送端口)、Protobuf、[浏览器扩展](docs/push-protocol.md#桌面浏览器扩展)与 [Android 开发交接](docs/android-client.md) |
| [性能报告](docs/performance-report.md) | 吞吐量、延迟、资源消耗与故障恢复实测 |
| [发布流程](docs/release-workflow.md) | 版本校验、构建产物与发布操作 |

</details>

## 安全与版本

- [安全策略与漏洞报告](SECURITY.md)
- [GitHub Releases（下载发布包与版本记录）](https://github.com/luoye663/NotifyRelay/releases)
