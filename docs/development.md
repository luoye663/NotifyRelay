# 本地开发

[返回首页](../README.md) · [架构设计](architecture.md) · [前端开发](../web/README.md) · [WSL 真机调试](wsl-adb.md) · [发布流程](release-workflow.md)

## 环境与启动

项目使用以下开发环境，版本信息见 [.tool-versions](../.tool-versions)、[.nvmrc](../.nvmrc)、[go.mod](../go.mod) 和 [web/package.json](../web/package.json)。

- Go `1.27.5`
- 默认 CGO 构建需要 C 编译器，Linux 静态链接还需要 libc 开发文件（Debian 和 Ubuntu 可安装 `build-essential`）。
- Node.js `24 LTS`
- pnpm `11.5.1`（通过 Corepack 启用）

先运行 `make bootstrap`，再用两个终端分别启动后端和前端。

```bash
make bootstrap   # 检查工具链并安装前端依赖
APP_AGENT_SOCKET="$PWD/data/agent.sock" make run-api  # 启动 Go 后端（默认监听 127.0.0.1:26548，数据目录 ./data）
make run-web     # 启动 Vite 前端开发服务器
```

首次启动会自动在 `./data/master.key` 生成主密钥，打开 Vite 输出的地址即可初始化管理员。本地开发可以在节点管理中启用内嵌节点。联调主从协议时，按[同机二进制接入](agents.md#二进制)发码，并在另一终端启动 Agent。

## 检查与构建

```bash
make fmt         # 格式化前后端代码
make lint        # Go vet + 前端 lint
make test        # 运行前后端单元测试
make test-race   # Go 竞态检测测试
make check       # 执行全部提交前检查（含前端构建）
make build       # 构建带内嵌前端资源的发布二进制与校验和
```

## 原生推送联调

常规构建直接使用仓库中的 Go 类型。修改 [push.proto](../api/push/v1/push.proto) 或 [agent.proto](../api/agent/v4/agent.proto) 后，用 protoc 32.1 和 protoc-gen-go v1.36.8 重新生成并提交对应的 Go 类型。变更帧类型或字段时同步更新[协议文档](push-protocol.md)、[测试向量](../testdata/push/v2.json)和[客户端开发指南](android-client.md)。

```bash
go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.8
PATH="$(go env GOPATH)/bin:$PATH" make generate-push
APP_AGENT_SOCKET="$PWD/data/agent.sock" make run-api
```

在另一终端用 `make run-web` 打开控制台。在系统设置开启原生推送，给 Agent 配置公网地址。V4 配对需要手机可访问且信任的面板 HTTPS 域名。执行 `make build` 可得到 [notifypush](push-protocol.md#7-联调与互操作) 联调工具。真机需使用手机可访问的监听地址和公开地址。长时间负载测试仅在显式指定时执行，见[复现命令与数据](performance-results/native-push.md)。

## SQLite 驱动选择

`make build`、`make run-api`、Docker 镜像和 Linux 发布包默认使用 CGO 原生 SQLite。构建时内嵌 SQLite，启用 FTS5 全文搜索并禁用动态扩展加载。Linux 发布二进制为静态链接，部署机器无需安装 SQLite 或 C 编译器。

```bash
make build                           # 默认 CGO 版
./dist/notifyd version               # 查看 SQLite 版本和实际驱动
make build SQLITE_DRIVER=purego      # 无 C 工具链或跨平台编译时使用
make test-go SQLITE_DRIVER=purego    # 验证纯 Go 后端
```

直接执行 `go build`、`go run` 或 `go test` 时，未指定 `sqlite_fts5` 构建标签或禁用 CGO 都会使用纯 Go 驱动。建议通过 Makefile 构建以保持与发布包一致。

两个驱动使用相同的 SQLite 文件和迁移记录。切换驱动前，备份数据库和 `master.key`，停止原服务，再使用相同的数据目录启动新版本。仅切换驱动无需导出或转换数据。

## PostgreSQL 联调

`SQLITE_DRIVER` 仅控制 SQLite 的编译方式。所有构建都内置 pgx。主服务按[连接配置](postgresql.md#linux-二进制)选择 PostgreSQL 后，用 `make run-api` 即可联调。`notifybench` 中直接打开 SQLite 文件的辅助操作仅适用于 SQLite。

在专用测试实例上准备 PostgreSQL 16+ 和同主版本的客户端，角色与配置可参考 [CI](../.github/workflows/ci.yml)。`make test-postgres` 只运行关键集成用例，涵盖事务迁移、并发入队和领取、鉴权、路由、摘要、Agent、推送、清理和升级恢复。

| 测试变量 | 用途 |
|---|---|
| `NOTIFYRELAY_TEST_POSTGRES` | 必填，业务账号的测试 URL |
| `NOTIFYRELAY_TEST_OWNER` | 持有测试 schema 的维护账号，默认用业务 URL |
| `NOTIFYRELAY_TEST_ADMIN` | 创建并删除随机临时数据库的测试管理员，默认用维护 URL。须能以维护角色为库所有者创建测试库 |

三个变量均使用测试实例上已存在数据库的 URL。每个用例单独建库，完成后删除该库。单角色开发实例可以只设置第一个变量。不要给实际部署的账号授予测试建库权限。

[双库性能对照](performance-results/dual-backend.md#复测)使用 [perf-compare.py](../scripts/perf-compare.py) 交替运行两个版本的基准程序。HTTP 和队列的延迟基准以及提交断线测试需要读取 PostgreSQL 协议响应。使用本机 Unix 套接字或环回 IP 地址（如 `127.0.0.1`）的测试库，并设置 `sslmode=disable`。其他连接会跳过这两类测试。

修改持久化模型时，分别在 `migrations/` 与 `migrations/postgres/` 添加下一版本迁移，两端独立编号。业务查询优先复用 `internal/storage` 的参数化 SQL 和事务。新增参数使用 `?` 或 `?1`，动态标识符采用固定列表。PostgreSQL 特有的 DDL 直接写在迁移脚本中。

## 扩展通知通道

1. 在 [providers](../internal/providers) 中实现通道，声明支持的消息格式、配置字段、敏感字段和限额。控制台根据注册的定义生成表单。
2. 在 [内置通道注册表](../internal/providers/builtin/builtin.go) 注册。HTTP 通道复用带有全局 `ProxyURL` 的 `outbound.Policy`，按该通道的规则校验目的地址。SMTP 等非 HTTP 协议独立连接。
3. 使用本地测试服务验证配置校验、渲染、请求格式、代理、敏感信息脱敏及失败分类。更新[通道文档](providers.md)，运行 `make check`。
