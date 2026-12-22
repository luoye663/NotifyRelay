# 本地开发

[返回首页](../README.md) · [架构设计](architecture.md) · [前端开发](../web/README.md) · [发布流程](release-workflow.md)

## 环境与启动

项目使用以下开发环境，版本信息见 [.tool-versions](../.tool-versions)、[.nvmrc](../.nvmrc)、[go.mod](../go.mod) 和 [web/package.json](../web/package.json)。

- Go `1.27.5`
- 默认 CGO 构建需要 C 编译器，Linux 静态链接还需要 libc 开发文件（Debian 和 Ubuntu 可安装 `build-essential`）。
- Node.js `24 LTS`
- pnpm `11.5.1`（通过 Corepack 启用）

先运行 `make bootstrap`，再用两个终端分别启动后端和前端。

```bash
make bootstrap   # 检查工具链并安装前端依赖
make run-api     # 启动 Go 后端（默认监听 127.0.0.1:26548，数据目录 ./data）
make run-web     # 启动 Vite 前端开发服务器
```

首次启动会自动在 `./data/master.key` 生成主密钥，打开 Vite 输出的地址即可初始化管理员并体验控制台。

## 检查与构建

```bash
make fmt         # 格式化前后端代码
make lint        # Go vet + 前端 lint
make test        # 运行前后端单元测试
make test-race   # Go 竞态检测测试
make check       # 执行全部提交前检查（含前端构建）
make build       # 构建带内嵌前端资源的发布二进制与校验和
```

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

## 扩展通知通道

1. 在 [providers](../internal/providers) 中实现通道，声明支持的消息格式、配置字段、敏感字段和限额。控制台根据注册的定义生成表单。
2. 在 [内置通道注册表](../internal/providers/builtin/builtin.go) 注册。HTTP 通道复用带有全局 `ProxyURL` 的 `outbound.Policy`，按该通道的规则校验目的地址。SMTP 等非 HTTP 协议独立连接。
3. 使用本地测试服务验证配置校验、渲染、请求格式、代理、敏感信息脱敏及失败分类。更新[通道文档](providers.md)，运行 `make check`。
