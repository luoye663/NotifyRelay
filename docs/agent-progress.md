# Agent Progress

## 阶段 0：仓库、工具链和开发约定

- 状态：成功
- 完成项：Git/Go Module 初始化、目录骨架、Vite Vue TypeScript、依赖锁定、格式化/检查配置、Makefile、CI、README。
- 变更文件：阶段 0 仓库配置、工具链声明、前端基线及测试、空目录占位文件。
- 命令与退出码：`gofmt -w ./cmd ./internal` (0)；`go test ./...` (0)；`go vet ./...` (0)；`pnpm --dir web lint` (0)；`pnpm --dir web test --run` (初次 1，排除 Playwright 用例后 0)；`pnpm --dir web build` (0)；`go test -race ./...` (0)；`pnpm --dir=web run e2e` (0)；`pnpm --dir=web run api:check` (0)；`go run golang.org/x/vuln/cmd/govulncheck@latest ./...` (0)；`make check` (初次 2，忽略 Playwright 产物后 0)；`make bootstrap` (2，严格拒绝当前 Node 22)。
- 测试结果：阶段验收、通用完成条件、聚合检查、E2E 和漏洞扫描通过；未发现 Secret 或 SQLite 文件。
- 未解决风险：当前执行环境是 Node.js 22.22.3，而目标是 Node.js 24 LTS；实际远程地址未知。
- 提交哈希：`e89773806c4464374c6d9c42349ef7dbae23f659`

## 阶段 1：应用骨架、配置和生命周期

- 状态：成功
- 完成项：`notifyd` 命令分派；`serve/version`；延期命令明确错误；环境变量与 Flag 配置及字段级校验；JSON slog 构建信息；chi Router；Request ID、Recoverer、访问日志、1 MiB Body Limit；`healthz`、临时 `readyz`；SIGINT/SIGTERM 优雅关闭；可注入 Clock 和 ULID Generator。
- 变更文件：`cmd/notifyd`，`internal/app`、`buildinfo`、`clock`、`config`、`httpapi`、`ids`、`observability`，`go.mod`、`go.sum`、`README.md`，以及被真实源码替代的 `.gitkeep`。
- 命令与退出码：`gofmt -w ./cmd ./internal` (0)；`go test ./...` (0)；`go vet ./...` (0)；`pnpm --dir web lint` (0，Node engine 警告)；`pnpm --dir web test --run` (0，Node engine 警告)；`make check` (0，Node engine 警告)；隔离 `go run ./cmd/notifyd serve --bind 127.0.0.1:18080 --data-dir /tmp/opencode/notifyrelay-stage1-acceptance/data` + `curl -fsS http://127.0.0.1:18080/healthz` + SIGTERM/进程清理 (0)；`go run ./cmd/notifyd version` (0)；`go run ./cmd/notifyd migrate status` (1，预期的当前阶段未实现错误)；`git diff --check` (0)。
- 测试结果：配置默认值、Flag 高于环境变量、非法端口、取消信号关闭、Panic 恢复、Request ID 透传/生成及 Body Limit 测试通过；健康检查返回 200；关闭日志完整；无后台进程、临时数据、Secret 或 SQLite 文件残留。
- 未解决风险：当前 Node.js 22.22.3 低于目标 Node.js 24 LTS；实际远程地址未知；阶段 2 前无 SQLite、迁移、真实 doctor/backup 或数据库 ready 检查。
- 实现提交哈希：`52a2d4e8c4219c82c3fe1f7faa75b0e9469099fd`

## 阶段 2：SQLite、迁移和数据访问基础

- 状态：成功
- 完成项：锁定 `modernc.org/sqlite v1.55.0`；安全 DSN；1 写/4 读连接池；完整 `0001_initial.sql`、FTS 与触发器；嵌入迁移及 status/up；事务 helper；目录权限/磁盘/SQLite/PRAGMA/quick/full doctor；数据库与迁移 readiness；隔离测试数据库 helper。
- 变更文件：`migrations.go`、`migrations/0001_initial.sql`、`internal/storage/sqlite`、`cmd/notifyd`、`internal/app`、`internal/httpapi/router.go`、`go.mod`、`go.sum` 及两份进度文件；对应 `.gitkeep` 被真实源码替代。
- 命令与退出码：`go version` (0，Go 1.26.5)；`node --version` (0，22.22.3)；`pnpm --version` (0，11.5.1)；`gofmt -w ./cmd ./internal ./migrations.go` (0)；`go mod tidy` (0)；`go test ./...` (初次 1，readiness 接口接线未完整，修正后最终 0)；`go vet ./...` (0)；`go test -race ./internal/storage/sqlite ./internal/app` (0)；`pnpm --dir web lint` (0，Node engine 警告)；`pnpm --dir web test --run` (0，Node engine 警告)；`go run ./cmd/notifyd migrate status --data-dir ./data` (0，`0001_initial: pending`)；`go run ./cmd/notifyd doctor --data-dir ./data` (0，SQLite 3.53.3、WAL、foreign_keys=1、synchronous=2、quick_check=ok)；隔离 `serve` + `/readyz` + `/healthz` + SIGTERM/WAL-SHM 清理 (0)；`git diff --check` (0)。
- 测试结果：空目录建库、重复启动幂等、连接池限制、WAL/FULL/foreign_keys/query-only、外键约束、失败迁移回滚、FTS 插入更新删除同步、4 并发读不阻塞短写、doctor full integrity_check、数据库 readiness 降级均通过；验收 DB/WAL/SHM、临时二进制和服务进程均已清理。
- 偏差与风险：当前 Node.js 22.22.3 低于目标 Node.js 24，未进行 Node 24 验证；实际远程仓库地址和占位 Go Module 仍未知；真实 backup 与阶段 3 及后续功能未实现。
- 下一阶段最小上下文：SQLite 双池和完整 schema 已就绪；迁移资产位于根 `migrations/`；所有事务组合应显式传递 `*sql.Tx`，所有动态值继续参数绑定；Storage 不进行网络访问。
- 实现提交哈希：`7ceacf738be04a52384f9f8f97d9b317469bcf7a`
