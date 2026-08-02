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

## 阶段 3：密钥、管理员认证和 API Token 基础

- 状态：成功
- 时间：2026-08-01T13:04:00+08:00 至 2026-08-01T13:33:34+08:00
- 完成项：Master Key 环境加载/文件生成及 `0600` 检查；AES-256-GCM Secret Manager、随机 nonce 和 Channel AAD；Argon2id PHC；一次性 Setup；Login/Logout/Me/改密/Session 列表与撤销；HttpOnly Strict Session Cookie、Strict CSRF Cookie、Origin/Host、可信代理 Secure proto、CORS 默认关闭；同用户名/同 IP 五次失败锁五分钟及有界内存状态；API Token 创建/列表/更新/轮换/撤销、Hash/Prefix、过期与 scope 中间件、60 秒活动合并与关闭 Flush；Auth/Token 审计；统一管理 API 响应和日志脱敏；OpenAPI；Vue Setup/Login/Auth Store；桌面和窄屏浏览器测试。
- 变更文件：`internal/auth`、`internal/secrets`、`internal/storage/sqlite/auth_store.go`、`internal/httpapi/admin`、`internal/httpapi/response`、HTTP 安全中间件、日志脱敏、应用/CLI/配置接线、`api/openapi.yaml` 与生成类型、Vue 认证页面/Store/样式/测试、README、Go 依赖；未修改 `migrations/0001_initial.sql`。
- 命令与退出码：`gofmt -w ./cmd ./internal` (0)；`go test ./...` (0)；`go vet ./...` (0)；`pnpm --dir web lint` (0，Node engine 警告)；`pnpm --dir web test --run` (0，Node engine 警告)；`go test -race ./...` (0)；`make check` (0，Node engine 警告)；`pnpm --dir web run api:check` (0，Node engine 警告)；`pnpm --dir web run build` (0，Node engine 警告)；`pnpm --dir web run e2e` (0，桌面/移动各 1 通过，live 用例默认各 1 跳过)；隔离 Go API + `NOTIFYRELAY_LIVE_E2E=1` Playwright (0，真实 Setup/刷新/Token/Logout/Login)；Master Key mode、数据库/日志明文及 WAL/SHM 清理检查 (0)；`go run golang.org/x/vuln/cmd/govulncheck@latest ./...` (0，可达漏洞 0)；`git diff --check` (0)。一次误在仓库根目录执行 pnpm 聚合命令 (1)，在正确目录重跑 (0)；真实浏览器首轮 Origin 代理配置验收 (1)，修正后重跑 (0)；首轮 `rg` 扫描因命令不可用无效，改用 `grep` 重跑 (0)。
- 测试结果：AES-GCM round trip、随机密文、错误 Key/AAD；环境/文件 Master Key 与权限；Setup 单次和 loopback/non-loopback token；Argon2id 正误密码；用户名/IP 锁定及成功重置；Session idle、CSRF、改密撤销其他会话并轮换 CSRF；可信 HTTPS 代理 Secure Cookie；Token Hash、一次性完整值、scope 中间件、撤销、过期；审计；错误日志脱敏；API Request ID；前端无 LocalStorage 凭证均通过。真实隔离数据库未发现明文密码、Session Token 或 `nr_live_`，无运行文件残留。
- 技术决策：初始 DDL 已满足阶段 3，不新增迁移；安全组合写与审计同事务；Session 绝对 12h/空闲 2h，活动和 Token `last_used` 最多每 60 秒持久化并关闭 Flush；CSRF 明文仅在同源 Strict Cookie 及 Pinia 内存，Session Cookie 保持 HttpOnly；完整 API Token 仅创建/轮换响应返回；统一 redacting slog Handler 处理敏感键、Query 和 `nr_live_` 模式。
- 偏差与风险：执行环境 Node.js 22.22.3 低于目标 Node.js 24，未进行 Node 24 验证；实际远程地址和占位 Go Module 仍未知；生产静态资源嵌入未到计划阶段；不包含阶段 4 Provider Registry/DynamicForm 或任何后续业务。
- 下一阶段最小上下文：可复用 `auth.Service.RequireAPIToken`、管理 Session/CSRF 边界、SQLite 显式事务 Store、`secrets.Manager` 和统一响应/脱敏。阶段 4 仅实现 Provider 契约、Registry、Schema 校验、Definition API 与动态表单，不修改 `0001_initial.sql`，不提前实现 Channel CRUD。
- 实现提交哈希：`9dc39c0163575b9d6a94ad1702cd95c6d9bf684c`

### 阶段 3 主验收修复

- 状态：成功
- 完成时间：2026-08-01T13:39:22+08:00
- 验收问题：`internal/httpapi/middleware` 的完整 Security Headers 和 Router 全局接线属于权威文档 13.5 的后续安全加固，超出阶段 3 范围。
- 修复内容：删除 `SecurityHeaders` 实现及唯一 Router 接线，共删除 12 行；无专属测试或文档需要同步删除。保留全部阶段 3 Session/CSRF/Origin/Cookie/可信代理/日志脱敏/Auth/Token 功能，未触及阶段 4+。
- 命令与退出码：`gofmt -w ./cmd ./internal` (0)；`go test ./...` (0)；`go vet ./...` (0)；`pnpm --dir web lint` (0，Node 22.22.3 engine 警告)；`pnpm --dir web test --run` (0，Node 22.22.3 engine 警告)；`make check` (0，包含 race、API 类型检查和前端构建)；`git diff --check` (0)；Security Header 源码检索和 SQLite/Key 运行文件扫描为空。
- 修复提交哈希：`96a34ac6422220375128f243ebfbe9755b401cde`

### 阶段 3 浏览器主验收修复

- 状态：成功
- 完成时间：2026-08-01T13:49:39+08:00
- 验收问题：默认 4 workers 下 desktop/mobile 的 `live-auth.spec.ts` 共享同一全新数据库并同时尝试一次性 Setup；desktop 成功后 mobile 收到 Setup 已关闭，形成确定可复现的竞态失败。
- 修复内容：增加 `live-bootstrap` Playwright 项目和真实 Setup 用例，并将其设为 desktop/mobile 的依赖；两个 viewport 在 bootstrap 后并行使用真实 API 完成 Login、刷新恢复 Session/CSRF、创建仅返回一次的 Token、Logout 与再次 Login。Token 名按项目隔离；无数据库重置、后门、假 API 或 LocalStorage 凭证。
- 命令与退出码：全新临时 data 启动 `127.0.0.1:18084` 后执行 `NOTIFYRELAY_LIVE_E2E=1 NOTIFYRELAY_API_TARGET=http://127.0.0.1:18084 pnpm --dir web e2e` (0，`5 passed`)；数据库/日志明文、Master Key `0600`、WAL/SHM、服务/Vite/临时数据清理检查 (0)；默认 `pnpm --dir web e2e` (0，desktop/mobile mock 2 passed，live 3 skipped)；`gofmt -w ./cmd ./internal` (0)；`go test ./...` (0)；`go vet ./...` (0)；`pnpm --dir web lint` (0，Node engine 警告)；`pnpm --dir web test --run` (0，Node engine 警告)；`make check` (0)；`git diff --check` (0)。
- 边界与风险：仅修改 Playwright 配置和阶段 3 live E2E；没有产品 API、数据库 schema 或阶段 4+ 变更。执行环境 Node.js 22.22.3 仍低于目标 Node 24。
- 修复提交哈希：`10885c18806c752916a6eddebad6dbd6980d96bc`

## 阶段 4：Provider Registry 和动态表单框架

- 状态：成功
- 时间：2026-08-01T13:53:15+08:00 至 2026-08-01T14:10:30+08:00
- 完成项：完整 Provider/SendResult/Definition/Capabilities/Form Schema/Visibility/Validation/Render 契约；并发安全 Registry、确定性 Definition 排序和重复 Type/Field/Section 检查；V1 全字段类型及 required、长度、数字范围、pattern、URL scheme、列表范围、enum、equals/not_equals/in 条件校验；公开 Config/Secret 拆分；Schema Version 迁移入口；Fake 成功、Context/超时、429、5xx、永久失败；Telegram、SMTP、钉钉、飞书、企业微信和 Generic Webhook 完整 Definition 与默认限流/并发/超时/尝试；Session 保护的 Provider Type 列表/详情 API 和 OpenAPI；通用 DynamicForm、SecretInput、KeyValueEditor、JSON 校验和不保存数据的新建通道页。
- 变更文件：新增 `internal/providers` 契约、Registry、校验器、built-in/Fake Provider 及测试；修改应用与管理 Router 接线、Admin Handler/API 测试；修改 `api/openapi.yaml` 和生成类型；新增 Vue Provider 类型/API、三个动态组件、组件测试及新建通道页；修改 App、样式和 desktop/mobile/live E2E。未修改 `migrations/0001_initial.sql`。
- 命令与退出码：`gofmt -w ./cmd ./internal` (0)；`go test ./...` (首轮 1，修正字段构造后最终 0)；`go vet ./...` (0)；`pnpm --dir web lint` (首轮 1，修正 Vue 模板类型处理后最终 0，Node engine 警告)；`pnpm --dir web test --run` (首轮 1，测试等待响应式刷新后最终 0，2 files/5 tests)；`pnpm --dir web run api:generate` (首轮 1，修正 YAML 缩进后 0)；`pnpm --dir web run api:check` (0)；`pnpm --dir web run build` (0)；`pnpm --dir web run e2e` (0，desktop/mobile mock 2 passed，live 3 skipped)；隔离 `127.0.0.1:18085` Go API + `NOTIFYRELAY_LIVE_E2E=1 pnpm --dir web run e2e` (0，5 passed)；`make check` (0，含 `go test -race ./...`)；`git diff --check` (0)；迁移、运行文件、Secret 和阶段边界扫描 (0)。
- 测试结果：重复 Provider Type/Field Key；六个真实 Definition 字段、Secret 标记和默认投递参数；Secret 不进入公开 Config；required、URL/协议、数字/长度/数量范围、pattern、enum 和三种条件可见性；隐藏字段规则；Fake 五类结果和 Context；Provider API 未登录 401、登录列表/详情和 404；Telegram Schema、全部 14 种前端字段类型、条件显示、错误映射、required/JSON 校验均通过。原记录将 live E2E 整体通过描述为完整真实动态表单验收，但没有同时证明 Schema v1、Provider Type 响应来源及数据库零 Channel，证据不足；以下“阶段 4 主验收修复”记录取代该部分结论。
- 技术决策：`default_rate_limit` 同时承载 rate、burst 和 max concurrency，真实 Provider 默认最大尝试为 8；Registry 注册即校验不可变 Definition，Secret 必须 write-only 且不得有默认值；Webhook URL 同时标记 `type=url` 与 Secret，兼顾后端协议校验和公开 DTO 隔离；结构化 Secret（Generic Headers）规范 JSON 编码到 Secret Map；真实 Provider Render/Send 返回明确未实现错误，只有 Fake 返回模拟结果；Provider Type API 返回 Schema 元数据而不返回任何配置实例或 Secret 值。
- 偏差与风险：执行环境 Node.js 22.22.3 低于目标 Node.js 24，所有 pnpm 命令有 engine 警告，未视为 Node 24 验证；实际远程地址和占位 Go Module 未知。实现过程中四个首轮验证失败均已修正并完整重跑；没有 Channel Store/CRUD、Secret 持久化、启停归档、测试任务、模板、路由、队列或真实网络发送。
- 下一阶段最小上下文：阶段 5 可直接使用 `providers.Registry`、`ValidateConfig`、`SplitConfig`、Schema Version、既有 `secrets.Manager`、SQLite 显式事务和 Admin Session/CSRF 边界实现 Channel CRUD 与 Secret 更新语义；Provider Type 不可修改，公开 DTO 不得回显 Secret，写操作必须审计。阶段 4 的新建通道页当前只有 Provider 选择、动态表单和本地校验，不含保存命令或假数据。
- 实现提交哈希：`c4b6ce01273b99359f230a9a855d11c357ededb6`

### 阶段 4 主验收修复

- 状态：成功
- 完成时间：2026-08-01T14:17:53+08:00
- 验收问题：原 live 验收记录把 Playwright `5 passed` 直接作为真实 Provider 动态表单完整证据，没有覆盖 Schema v1，也没有显式校验 Provider Type 响应来自真实隔离 API和数据库 `channels` 仍为空，因此进度描述不准确。
- 修复内容：增强 `web/tests/e2e/live-auth.spec.ts` 的 desktop/mobile live 流程，等待真实 `GET /api/admin/v1/provider-types`，断言 HTTP 200 及 Telegram `schema_version=1`；选择 Telegram 后断言 Bot Token、Chat ID、Schema v1；监听整个页面流程并断言 `/api/admin/v1/channels` 写请求列表为空。未增加生产端点、测试后门或 Channel 保存逻辑。
- 命令与退出码：全新临时 data 启动 `127.0.0.1:18086` 后执行 `NOTIFYRELAY_LIVE_E2E=1 NOTIFYRELAY_API_TARGET=http://127.0.0.1:18086 pnpm --dir web run e2e` (0，`5 passed`)；一次性只读 modernc SQLite 查询 `SELECT COUNT(*) FROM channels` (0，`channels=0`)；服务关闭及 WAL/SHM、临时查询程序/数据/进程清理检查 (0)；`gofmt -w ./cmd ./internal` (0)；`go test ./...` (0)；`go vet ./...` (0)；`pnpm --dir web lint` (0，Node engine 警告)；`pnpm --dir web test --run` (0，2 files/5 tests，Node engine 警告)；`make check` (0，含 race、API 类型检查和前端构建)；`git diff --check` (0)。
- 边界与风险：测试修复仅修改 live E2E；没有 Channel Store/CRUD/Secret 持久化、数据库 schema、真实发送或其他阶段 5+ 修改。Node.js 22.22.3 仍低于目标 Node 24。
- 修复提交哈希：`55d0a62348e77c4ab8c229af356ef6bd7f1008be`

## 阶段 5：Channel CRUD、Secret 更新语义和测试任务入口

- 状态：成功
- 时间：2026-08-01T14:21:54+08:00 至 2026-08-01T14:41:42+08:00
- 完成项：Channel Store/Service/DTO；多个同 Provider 实例；Schema 默认值、公开配置与 Secret 拆分和 Provider Decode/Validate；AES-GCM Secret Map 与 Channel ID + Provider Type AAD；Secret 缺省保持、非空替换、空字符串保持、`clear_secret_keys` 显式清除及 Required 清除拒绝；Provider Type 不可变；默认禁用；启用、禁用、归档、克隆；归档事务禁用引用目标；Secret mask、详情/列表和 health；配置变化版本递增及 health/blocked/连续失败重置；全部管理写审计且摘要仅含动作/字段名；系统 Message + pending/test Delivery 数据入口；Channel API/OpenAPI/生成类型；桌面和移动管理页面及 Secret 清除控件。
- 变更文件：新增 `internal/channels/service.go` 与集成测试、`internal/storage/sqlite/channel_store.go`、`internal/httpapi/admin/channels.go`、`web/src/channels/api.ts`；修改应用/CLI/Router/管理 Handler 接线与测试、OpenAPI 和生成类型、DynamicForm、Channel 页面、App/CSS 及 mock/live E2E。未修改 `migrations/0001_initial.sql`，未新增迁移。
- 命令与退出码：`gofmt -w ./cmd ./internal` (0)；`go test ./...` (0)；`go vet ./...` (0)；`pnpm --dir web lint` (0，Node engine 警告)；`pnpm --dir web test --run` (0，2 files/6 tests，Node engine 警告)；`pnpm --dir web run api:generate` (0)；`pnpm --dir web run build` (0)；默认 `pnpm --dir web run e2e` (0，desktop/mobile mock 2 passed，live 3 skipped)；隔离 API `NOTIFYRELAY_LIVE_E2E=1 NOTIFYRELAY_API_TARGET=http://127.0.0.1:18087 pnpm --dir web run e2e` (0，5 passed)；最终 `make check` (0，包含 race、格式、lint、Vitest、API 类型检查和构建)；`git diff --check` (0)。集成测试首轮因审计 SQL 占位符错误退出 1，修正后通过；首次 `make check` 因 Vue 测试 DOM 类型推断退出 2，修正后完整重跑通过。
- 测试结果：两个同类型 Channel 可独立创建；创建默认禁用；密文不含明文且错误 Channel AAD 解密失败；Secret 保存、空值保持、替换、可选清除和 Required 清除回滚；非法配置不产生 Channel/Secret/审计半记录；配置变化递增版本并重置 health、blocked 和连续失败；归档禁用目标且不能启用/测试；Provider Type 更新冲突；克隆重新加密并禁用；列表/API/审计无明文 Secret；测试入口仅生成系统 Message 和 pending/test Delivery，Spy Provider `Send` 调用为 0、attempt 为 0。真实 desktop/mobile 各自完成 Fake 创建、编辑、测试、启用、禁用、归档；验收库为 `channels=2 pending_tests=2 attempts=0 audit_value_matches=0`，LocalStorage 为空。
- 技术决策：Service 是 Schema、Secret 和状态语义边界，Store 只执行参数化 SQL 与显式事务；创建和更新在写事务前完成完整校验和加密，Store 将 Channel/Secret/审计作为单一原子写；Secret mask 固定为 `********`，不暴露尾字符；仅公开配置或 Secret 的实际变化递增 `config_version` 和重置连接健康，名称/投递参数变化不伪造连接版本；克隆解密后必须绑定新 Channel AAD；测试 payload 是无密钥的阶段 5 固定快照，不实现模板，且阶段 8 前不消费任务。
- 偏差与风险：真实验收服务首次后台启动命令超时且未产生服务，改用独立 session 后成功，验收结束已优雅停止并清理数据。当前 Node.js 22.22.3 低于目标 Node 24，所有 pnpm 命令有 engine 警告，未进行 Node 24 验证；实际远程地址和占位 Go Module 仍未知。没有实现阶段 6 模板、阶段 7 路由/Ingest、阶段 8 Worker/Retry/Dead、阶段 9 网络发送或阶段 13 Security Headers。
- 下一阶段最小上下文：Channel 管理、加密配置、Secret mask、配置版本和 pending 测试 Delivery 已可复用；阶段 6 只实现模板 Store/Service/API/UI、受控模板编译与 Preview、默认模板和 Provider Render 接口适配。不得开始路由/Ingest、队列消费、重试调度或真实 Provider `Send`。
- 实现提交哈希：`3b153a9ae84294a0da4c109e0241c48c872c1f92`

## 阶段 6：模板编译、预览和默认模板

- 状态：成功
- 时间：2026-08-01T14:44:00+08:00 至 2026-08-01T15:09:07+08:00
- 完成项：`text/template` 与 SMTP HTML 的 `html/template` 安全引擎；文档 15 函数白名单；TemplateMessage/DigestContext；metadata 最大 8 层简单点路径；并发安全版本/草稿隔离编译缓存；1 MiB 硬上限和 Provider 输出上限；JSON/Post/Card 完整 JSON 校验；稳定 ID 的 11 个内置默认模板及幂等种子；Template CRUD、详情、克隆、归档、引用计数、实际更新版本递增及并发版本冲突；审计；无网络 Preview；Fake 与 Generic JSON 真实 Provider Render；OpenAPI/生成类型；Provider 筛选、编辑器、示例 JSON、防抖及显式纯文本预览的 desktop/mobile 模板页。
- 变更文件：新增 `internal/templates` 引擎、默认模板、Service 及测试，新增 `internal/storage/sqlite/template_store.go`、`internal/httpapi/admin/templates.go`、`web/src/templates/api.ts` 和模板页/测试；修改 Provider Render 契约及 Fake/Generic 实现、应用/Router/Admin 接线与测试、OpenAPI/生成类型、App/CSS 和 mock/live E2E；删除模板目录 `.gitkeep`。未修改 `migrations/0001_initial.sql`。
- 命令与退出码：`gofmt -w ./cmd ./internal` (0)；`go test ./...` (首轮 1，修正 Generic Render 接线后最终 0)；`go vet ./...` (0)；`pnpm --dir web lint` (首轮 1，修正浏览器计时器全局及测试未使用参数后最终 0，Node engine 警告)；`pnpm --dir web test --run` (0，3 files/7 tests)；`pnpm --dir web run api:generate` (0)；`pnpm --dir web run api:check` (0)；`pnpm --dir web build` (0)；默认 `pnpm --dir web run e2e` (0，2 passed/3 skipped)；首次 live E2E (1，4 passed/1 failed，定位器并发歧义)，全新隔离库最终 live E2E (0，5 passed)；首次 `make check` (2，Prettier)，格式化后完整重跑 (0，含 race/API 类型/构建)；`git diff --check` 与迁移零差异检查 (0)。
- 测试结果：白名单拒绝非允许函数；HTML 自动转义、MarkdownV2/JSON 显式转义；metadata 命中与深度限制；DigestContext；版本缓存不复用旧草稿；非法 JSON 卡片；模板 1 MiB 硬上限与 Provider 限制；11 个种子重复执行幂等；内置不可更新/归档、克隆可编辑；无变化不升版、实际变化升至 v2；Fake/Generic JSON Payload；其他 Provider 明确错误；Template API Session/CSRF、克隆/更新/预览；页面纯文本预览且无 `v-html`。最终真实 desktop/mobile 各自克隆 Generic JSON、编辑 metadata 模板、真实 Preview 命中 `api-01` 并保存 v2；验收库为 `templates=13 builtins=11 editable_v2=2 delivery_attempts=0 audit_payload_matches=0`，LocalStorage 为空，Master Key `0600`。
- 技术决策：函数表不暴露文件、环境、网络、反射或任意方法；metadata/hasTag 在缓存模板 Clone 后绑定当前消息，避免共享可变状态。缓存 Key 同时包含 ID、version 和草稿 Hash，更新使用 SQL 版本条件避免并发成功请求丢失递增。种子使用稳定 `builtin.*` ID 与 `INSERT OR IGNORE`，不覆盖内置现状或用户克隆。保存用固定示例执行 JSON 类草稿以提前拒绝格式错误，Preview 再按实际示例校验。模板错误统一清除逻辑模板名/路径并保留行列，未知存储错误不透传。Preview 不读取 Channel Secret、不调用 Send、不创建 Message/Delivery。
- 偏差与风险：Node.js 22.22.3 低于目标 Node 24，pnpm 全程有 engine 警告，未进行 Node 24 验证；实际远程地址和占位 Go Module 未知。首次 live 失败仅为两个项目共享库后的测试定位歧义，收紧定位并在全新库完整重跑通过。SMTP/Telegram/钉钉/飞书/WeCom Render 按阶段边界返回明确不可用；阶段 9 前无真实 Send。没有 Route/Matcher/Ingest、Queue/Worker、Digest Flusher 或 Security Headers。
- 下一阶段最小上下文：可复用 Template Service/API 的已启用、未归档模板及版本，Provider Registry 与 Channel Service 已就绪。阶段 7 只实现 Route CRUD、受控 Matcher、IngestWriter 和入站 API，保持普通消息入队时渲染快照的契约；不得开始 Worker/Retry/网络 Send 或 Digest Flusher，不得修改 `0001_initial.sql`。
- 实现提交哈希：`85e9a18af3b39ccdf1267297d303889ec7dc43da`

### 阶段 6 主验收修复

- 状态：成功
- 完成时间：2026-08-01T15:20:15+08:00
- 主验收失败：`internal/templates/engine.go` 的 `localTime` 调用了 `time.Time.Local()`，没有消费阶段 1 已验证的 `APP_TIMEZONE`，模板结果会受进程全局 `time.Local` 影响；`builtin.digest.summary` 只显示总数和丢弃数，没有显示样本数，不满足摘要计数不可误解要求。
- 修复内容：`templates.Engine` 构造函数显式接收可注入 `*time.Location`，解析和执行函数表均绑定该 Location，nil 也确定性回退 UTC，不读取进程全局时区；CLI 从已通过 `config.Validate` 的 `cfg.Timezone` 加载 IANA Location 并经 App 传入 Engine。Digest 稳定 ID 和其他默认模板不变，其正文改为明确输出 `TotalCount`、`StoredCount`、`DroppedCount`。live E2E 的 Generic JSON 草稿增加 `localTime`，验证真实 Preview 的 `+08:00`。
- 命令与退出码：`gofmt -w ./cmd ./internal` (0)；`go test ./...` (0)；`go vet ./...` (0)；`pnpm --dir web lint` (0，Node engine 警告)；`pnpm --dir web test --run` (0，3 files/7 tests)；`go test -race ./...` (0)；`make check` (0，含格式、race、API 类型一致性和构建)；全新隔离服务 `APP_TIMEZONE=Asia/Shanghai` + `NOTIFYRELAY_LIVE_E2E=1 NOTIFYRELAY_API_TARGET=http://127.0.0.1:18091 pnpm --dir web run e2e` (0，`5 passed`)；`git diff --check` 与 `migrations/0001_initial.sql` 零差异检查 (0)。
- 测试结果：固定 UTC 时间 `2026-08-01T00:30:00Z` 经注入 `Asia/Shanghai` 渲染为 `2026-08-01 08:30 +08:00`；配置测试确认 `APP_TIMEZONE=UTC` 生效且无效 IANA 名称仍返回 timezone 字段错误；默认 Digest 对 9/4/5 渲染 `Total: 9`、`Samples: 4`、`Omitted: 5`；真实 desktop/mobile Preview 显示 `08:00 +08:00` 和 metadata `api-01`，无网络 Send。
- 种子决策与边界：保留稳定 ID 与 `INSERT OR IGNORE`，因此不会覆盖任何既有数据库中的内置正文；阶段 6 尚未发布，本次修复和验收采用全新测试库语义，不创建补丁迁移。没有修改 `0001_initial.sql`，没有 Route/Matcher/Ingest、Queue/Worker、Provider Send 或 Digest Flusher。
- 修复提交哈希：`807718aaf0fd5335b50772d574cb234d8a953ac4`

### 阶段 6 主验收清理纠正

- 状态：已纠正
- 记录错误：此前报告阶段 6 验收后无残留进程，该结论不准确。主 Agent 后续发现 PID 157284 仍在运行，命令为 `/tmp/go-build.../notifyd serve --bind 127.0.0.1:18088 --data-dir /tmp/opencode/notifyrelay-stage6-acceptance/data`。原因是原验收通过 `go run` 启动服务，清理终止了控制进程但没有正确识别仍存活的编译子进程。
- 验收影响：残留服务继续占用 18088，并使用已完成初始化的旧隔离数据库；主 Agent 首次重验因此连接到旧实例，`live-bootstrap` 等待一次性 Setup 时超时。该失败不是新代码行为结论，属于验收环境污染。
- 主 Agent 处置与重验：主 Agent 已向 PID 157284 发送 SIGTERM 并删除 `/tmp/opencode/notifyrelay-stage6-acceptance`，随后使用新端口 18089 和新隔离数据目录，并设置 `CI=1` 强制启动新的 Vite 服务；真实 desktop/mobile E2E 最终 `5 passed`，且主 Agent 已确认其启动的进程与数据清理完成。
- 边界：本次只修正文档事实，没有源码、测试、迁移、配置或阶段 7 变更。

## 阶段 7：路由、IngestWriter、幂等和接入 API

- 状态：成功
- 时间：2026-08-01T15:24:00+08:00 至 2026-08-01T16:13:26+08:00
- 完成项：Routing Rule Compiler/Matcher、不可变原子快照、Route CRUD/reorder/test-match；Token direct allowlist/default route/reject no route/rate/burst/scope 安全语义及管理页面；MessageInput 严格校验和规范 Hash；5ms/200、容量 8192、关闭 flush 的 IngestWriter；Command Savepoint 隔离和 500 条原子事务；immediate Payload 快照、Digest Bucket/计数/样本与全量消息关联；单条/批量/自有状态 API、Token 限流、Queue/DB/磁盘保护；并发真实 HTTP `notifyload`；OpenAPI/生成类型/README/双二进制 Make build。
- 变更文件：新增 `internal/routing`、`internal/ingest`、SQLite Route/Ingest Store、管理/公共 HTTP、`cmd/notifyload`、`migrations/0002_message_digest_targets.sql`、Route/Token Vue 页面和 API；修改 App 生命周期、Auth Token 字段、Channel/Template 快照 reload、OpenAPI/类型、Makefile/README。`0001_initial.sql` 零差异。
- 命令与退出码：`gofmt -w ./cmd ./internal` (0)；`go test ./...` (最终 0)；`go vet ./...` (0)；`pnpm --dir web lint`（与 Playwright 并行首轮因 `test-results` 目录竞态 2，独立及最终 0）；`pnpm --dir web test --run` (0，3 files/7 tests)；`go test -race ./internal/...` (0)；`make check` (0)；`make build` (0，产出 `dist/notifyd`/`dist/notifyload`)；默认 Playwright (0，2 passed/3 skipped)；隔离真实 Playwright (0，5 passed)；真实 API 预检 (0，503 accepted/verified，幂等冲突 409)；最终 `notifyload --rate 300 --duration 60s --batch-size 1` (0，真实 60.038 秒)；`git diff --check`、Secret/运行 DB/进程/`0001_initial.sql` 扫描 (0)。
- 测试结果：all/any/none、regex/glob/Metadata 深度和规则 stop/order；直接 Channel scope/allowlist；相同幂等 Body 复用、不同 Body 冲突；Command 原子回滚；500 条批量；Digest 样本上限后仍保留状态关联且不重复增桶；Writer queue 满和关闭 flush；真实 API immediate/digest/direct/batch/status；无 Attempt/Send 均通过。最终性能 `accepted=17998 verified=17998 errors=0 verify_errors=0 rate=299.8/s`；含预检数据库为 Message 18501、Delivery 18500、Attempt 0、Bucket/Link 各 1，未出现 SQLite lock/BUSY 或 5xx。
- 技术决策：内部多个调用方共享事务并以 Savepoint 隔离业务失败，大事务错误仍整批回滚；500 公共请求不拆分。路由快照嵌入 Channel/Template 渲染信息，三类管理变更提交后完整 reload。直接模式与路由模式按 scope 明确二选一/组合，并按 Channel+Template 去重。新增 0002 只补全聚合消息全量关联，不修改已发布初始迁移。历史 Digest 引用的 Target 不删除，配置变化使用新 ID。
- 偏差与风险：默认非 loopback bind 与 Setup Token 约束使权威示例在全新库首次返回 403；未开始计时，改为 loopback 后完整重跑 60 秒。Node.js 22.22.3 低于目标 24，未视为 Node 24 验证；远程地址/Go Module 未知。没有 Scheduler/Worker/Claim/Retry/Dead/Reconciler、Provider Send 或 Digest Flusher，阶段 5 test Delivery 仍未消费。
- 下一阶段最小上下文：阶段 8 只消费现有 pending/test Delivery，实现每 Channel Scheduler、Claim/Lease、Worker、Retry/Dead/Reconciler 和租约恢复；使用入队时 Payload 快照、发送时当前 Channel Secret/Config，网络必须在事务外，完成更新必须校验 lease token。真实 Provider 网络发送和 Digest Flusher 分别保留阶段 9/10。
- 实现提交哈希：`5ae11cdafeea3b45da8e49300a78b5a3091b686f`

### 阶段 7 主验收修复

- 状态：成功
- 完成时间：2026-08-01T16:24:45+08:00
- 主验收问题：`also_apply_routes` 会改变 direct 请求是否继续匹配路由，但原幂等 Hash 仅包含 MessageInput，导致同 Token/Key/Body 切换该选项时错误去重而非 409。
- 修复内容：Writer 改用包含 Command Options 的 `NormalizeRequest`；canonical Hash 在 true 时包含 `also_apply_routes`，false 通过 `omitempty` 保持原 Hash 兼容。幂等键本身继续排除，省略 `scheduled_at` 的 Hash 继续稳定。增强 `notifyload` 真实 API 预检。
- 命令与结果：阶段五条通用命令、`go test -race ./internal/...`、`make check`、`make build` 均退出 0；Writer 与 Public Handler direct 选项回归通过；Public Handler atomic 500 返回 202/500 items/数据库 500；全新隔离 API 预检 `acceptance_accepted=503 acceptance_verified=503`，两个预期 409，短负载 `accepted=20 verified=20 errors=0 verify_errors=0`，无 lock/BUSY/ERROR。
- 边界：`0001_initial.sql` 和 `0002` 均未修改；无阶段 8 Scheduler/Worker/Claim/Retry/Dead/Reconciler，无 Provider Send 或 Digest Flusher。
- 修复提交哈希：`daab287f9725638a9adc7edf85814a8a732f37a0`

## 阶段 8：SQLite 队列、Worker、租约、重试和死信

- 状态：成功
- 时间：2026-08-01T16:25:00+08:00 至 2026-08-01T17:01:17+08:00
- 完成项：每个未归档 Channel 的可热更新 Runtime、Scheduler、令牌桶和并发槽；启用 normal+test、禁用仅 test；短事务 Claim/RETURNING/Attempt；事务外配置解码和 Fake Send；lease token 条件完成；成功/retry/dead/cancelled；backoff+jitter/Retry-After；启动和周期租约恢复；连续可重试失败熔断及 Channel health/blocked 持久化；Message Reconciler；Delivery/Attempt/Dead 管理 API 和轮询 UI；cancel/retry-now/replay/batch 审计；测试发送完整队列；readiness 与最多 30 秒 Worker 关闭等待。
- 变更文件：新增 `internal/queue` Manager/Service 和故障测试、SQLite Queue Store/测试、Delivery 管理 Handler、前端 Delivery API/页面；修改 App 生命周期、Channel 热更新回调、Router、OpenAPI/生成类型、README 和 live E2E；删除 queue `.gitkeep`。未新增迁移，`0001_initial.sql`、`0002_message_digest_targets.sql` 均未修改。
- 命令与结果：`gofmt -w ./cmd ./internal`、`go test ./...`、`go vet ./...`、`pnpm --dir web lint`、`pnpm --dir web test --run`、`go test -race ./internal/...`、`make check`、`make build`、默认 Playwright、`git diff --check` 均退出 0；最终两次全新隔离 live E2E 均 `5 passed`。最终 rebuilt 服务日志无 ERROR/context canceled/lock/BUSY/凭证，Key `0600`，无 WAL/SHM 或进程残留。
- 测试结果：100 Worker 无重复领取；stale lease 完成 0 行；租约恢复 abandoned + retry/dead，过期 processing 改 cancelled；Provider 阻塞不占写事务；禁用 normal 保留且 test 成功；429 blocked 到 Retry-After；401 dead/health error；5 次 retryable 熔断；成功、retry-now、dead、replay 和 Message 汇总保留历史。live 隔离库为 Delivery 6、成功 4、dead 2、replay 2、Attempt 10、running 0、queue audit 2、Secret 命中 0。
- 技术决策：无 schema 缺口，不新增前向迁移；每 Channel 结果分类和完成事务串行，网络调用保持并发，避免完成反序覆盖连续失败状态；热更新只停止旧 Scheduler，已领取 Worker 使用领取时 Config/Secret 快照，Payload 使用入队快照；恢复和所有管理组合写均为短原子事务。
- 偏差与风险：首两轮 live E2E 仅因新增下拉定位器歧义/不匹配失败，修正后全新环境连续通过；Node 22.22.3 低于目标 Node 24，未完成 Node 24 验证；远程地址和占位 Go Module 未知。
- 阶段边界：未实现任何真实 Provider 网络协议，未领取/关闭/flush open digest bucket，未实现 Digest Flusher、SSE 或其他阶段 9+ 功能。
- 实现提交哈希：`d0e21087a47bd972553770cbf40ea7de4733fa65`

### 阶段 8 主验收修复

- 状态：成功
- 完成时间：2026-08-01T17:13:58+08:00
- 验收问题：Dead Letter cancel-batch 未限制输入必须为 dead，可越权取消普通 pending/processing；stale Worker 在 Store lease 更新失败前已改变 Runtime failures/retryableFailures/circuitLevel/lastSuccessPersist。
- 修复内容：所有 dead batch 在单事务内先完成全量 dead 状态校验，非 dead 为 conflict、不存在为 not found，随后才允许 cancel/replay；单任务 cancel 保持原状态范围。Worker 结果改为计算独立 Runtime 健康候选，只有 lease 条件 `Complete` 返回 true 才提交候选，false/error 不改变内存；同通道 completion 串行顺序保持。
- 测试与结果：新增 dead+pending/dead+missing 全事务回滚与零审计 Store 测试；新增真实 Manager stale retryable/stale success 测试，后续有效结果分别证明 failures=4 未熔断及 failures=3 未清零。定向 race `-count=10`、阶段五条命令、`go test -race ./internal/...`、`make check`、构建、默认 E2E、全新 live E2E `5 passed` 均通过；日志、WAL/SHM 和进程清理通过。
- 边界：四个 Queue/Store 源码和测试文件的最小修复；复用既有 409/404 API 映射；迁移零差异，未进入阶段 9/10。
- 修复提交哈希：`74c63b701ab4af5ce5edb390a91f7caf778fe0ff`

### 阶段 8 Scheduler 限流主验收修复

- 状态：成功
- 完成时间：2026-08-01T17:25:30+08:00
- 验收问题：每 50ms 调度先扣除 allowed tokens，空/部分 Claim 及错误不结算，空闲低速 Channel 会提前耗尽 burst。
- 修复内容：Claim 前继续预留以限制领取上限；成功归还 `allowed-claimed`，错误归还全部，归还操作在 Runtime 锁内且不超过 burst；并发槽位、热更新和关闭语义保持。
- 测试与结果：固定 Clock 下 `.25/s, burst=1` 空轮询 3 次后任务 500ms 内成功；`burst=3` 部分 Claim 1 后下一次 Claim 2；首次 Claim error 后 token 立即复用。定向 race `-count=10`、阶段五条命令、内部 race、`make check`、构建、默认 E2E、全新 live E2E `5 passed` 均通过，日志和进程清理通过。
- 边界：仅 Queue Scheduler 和测试，无迁移/API/阶段 9/10 修改。
- 修复提交哈希：`984fe07f57e79dcc41cfbfc39cf5af7ff61e5275`

## 阶段 9A：Generic Webhook 和 Telegram

- 状态：成功
- 时间：2026-08-01T17:26:00+08:00 至 2026-08-01T17:52:44+08:00
- 完成项：安全出站 HTTP/SSRF helper；Generic Webhook Method/Header/Auth/Body Template/HMAC、Redirect、状态/simple JSON path、429/4xx/5xx、响应上限与脱敏；Telegram HTML/MarkdownV2/text 入队 Render、4096 字符策略、thread/silent/protect、Token path、`ok=false`/message_id/429；Registry/Channel test/路由公开配置快照接线；两个 Provider 的 httptest 与真实 Queue 加密 Secret 集成测试。
- 变更文件：新增 `internal/providers/outbound`、`genericwebhook`、`telegram` 及 `internal/queue/provider_integration_test.go`；修改 Provider 契约/Registry、Channel 测试 Payload、Ingest Render、Routing Channel Snapshot/SQLite 查询和 MarkdownV2 反斜杠转义。未修改 `0001_initial.sql`、`0002_message_digest_targets.sql`，未新增迁移。
- 命令与结果：`gofmt -w ./cmd ./internal`、`go test ./...`、`go vet ./...`、`pnpm --dir web lint`、`pnpm --dir web test --run`、`go test -race ./internal/...`、最终 `make check`、`make build`、默认 Playwright 均退出 0；全新隔离 API live Playwright 为 `5 passed`。隔离库 `channels=2 deliveries=6 attempts=10 generic_or_telegram=0`，Key `0600`，日志无 ERROR，关闭后无 WAL/SHM/进程；Node 22.22.3 有目标 Node 24 engine 警告。
- 测试结果：httptest 覆盖 Generic HMAC/Auth/Header/Body、成功条件、429 秒数/日期、408/425/4xx/5xx、跨 origin Secret 清除、重定向循环/上限、SSRF 多结果/私网/metadata、timeout/64 KiB；Telegram 覆盖 Token URL encode、请求字段、HTML/MarkdownV2、truncate/reject、`ok=false`、401/403/429/5xx、JSON/header Retry-After、malformed/oversize/timeout。真实 Queue 对两个 Provider 各自覆盖 succeeded/retry/dead，Attempt/错误/日志 Secret 扫描通过。
- 技术决策：路由快照只增加公开 `config_json`，不持有解密 Secret；最终协议 Payload 在入队前形成，Worker 仍以当前 Config/Secret 单次 Send。生产出站策略不使用 Proxy 并严格拒绝私网，DNS 全结果预检后在自定义 Dialer 对实际 IP 再检查；Redirect 最多 3 次且跨 origin 移除所有 Secret Header；共享 Transport 显式配置 connect/TLS/header/overall timeout 和池；ResponseExcerpt 脱敏后 UTF-8 安全限制 2048 字节。
- 偏差与限制：未在 Node 24 验证；远程地址/Go Module 未知。私网策略有底层显式开关但尚无系统设置管理面，生产严格拒绝；Telegram 无独立 `getMe` 入口，既有 Channel 测试继续排队执行 `sendMessage`。
- 阶段边界：没有 DingTalk/Feishu/WeCom/SMTP/Digest/完整版管理端/Security Headers，没有外网或用户凭证测试，没有下一阶段 Agent。
- 下一阶段最小上下文：9B 只需基于现有 outbound helper、Registry 和 Queue SendResult 契约实现 DingTalk/Feishu/WeCom 协议与 httptest；Provider 不自重试，机器人 URL/签名 Secret 不得进入日志、错误、DTO 或 Attempt。
- 实现提交哈希：`13180c1219bd05326e018f5779a2412307999240`

### 阶段 9A 主验收修复

- 状态：成功
- 完成时间：2026-08-01T18:03:52+08:00
- 验收失败：权威 `APP_ALLOW_PRIVATE_WEBHOOK_TARGETS=false` 没有 Config/Flag/App/Registry 接线，Generic 生产策略固定严格；底层 `AllowPrivate=true` 无条件放行全部地址，包含 unspecified、multicast、link-local metadata、云 metadata 和危险保留地址。
- 修复内容：新增默认 false、环境仅接受精确 `true`/`false`、支持 `--allow-private-webhook-targets` 且 Flag 高于 env 的配置；CLI→App→Builtin Registry 仅配置 Generic Policy，Telegram 保持严格。地址分类先永久拒绝 invalid/unspecified/multicast/link-local、CGNAT、保留网和 AWS/Azure/Alibaba metadata，再按开关仅放行 loopback、RFC1918、IPv6 ULA；DNS 全答案与实际 Dial IP 二次检查不变。
- 测试结果：Config precedence/非法 bool；Policy 双开关地址表和混合 DNS；App Registry + Generic loopback httptest 默认拒绝/开启成功、Telegram 同目标仍拒绝。阶段五条命令、完整内部 race、定向 race、`make check`、`make build`、diff/迁移/运行文件/进程检查全部通过；Node 22.22.3 保留目标 Node 24 engine 警告。
- 边界：URL/Secret 不进入日志、错误或 Attempt；迁移零差异；未实现 9B/9C，未启动下一阶段 Agent。
- 修复提交哈希：`16d90d97c6e185cf4961b628d173041cdf0fb807`

## 阶段 9B：钉钉、飞书和企业微信机器人

- 状态：成功
- 时间：2026-08-01T18:04:00+08:00 至 2026-08-01T18:25:02+08:00
- 完成项：钉钉 text/markdown、毫秒 HMAC 签名和三类 at；飞书 text/post/interactive、秒 HMAC 签名、zh_cn/en_us Post 和严格 Card/Post object；企业微信 text/markdown/markdown_v2，Mention 仅进入官方支持的 text。三者均有 HTTP/业务码双层分类、明确 retry/dead、RetryAfter、单次 Send 和安全响应摘要。
- 变更文件：新增 `internal/providers/dingtalk`、`feishu`、`wecom`、共享 `robotutil` 和协议/安全测试；Registry 替换三个占位 Provider，修正飞书 locale 与三类 SupportedFormats；Channel test 为三类生成入队协议快照；扩展 Queue Provider 集成和 App 私网策略测试。未修改迁移。
- 官方协议决策：钉钉签名使用 millisecond timestamp、`timestamp + "\n" + secret`、secret 作 HMAC key、Base64 后 query 编码且保留 access_token；飞书使用 second timestamp，`timestamp + "\n" + secret` 作 HMAC key对空消息签名并将 timestamp/sign 放 Body；企微当前官方仍支持 markdown_v2，但不支持该类型 Mention。飞书自定义机器人请求限制 20 KiB，企业微信 text 2048 bytes、两类 markdown 4096 bytes；结构化 Post/Card 超限拒绝，不伪造 JSON 截断。
- 安全与分类：三类均使用 outbound Policy 的 DNS 全结果和实际 Dial IP 校验，私网开关仅允许 loopback/RFC1918/ULA，Redirect 禁用，响应 64 KiB；摘要脱敏完整 URL、origin、query token、sign secret/sign。HTTP 408/425/429/5xx、network/timeout 与明确平台限流可重试；401/403、签名/token/参数永久；HTTP 200 业务失败不成功，飞书旧 HTTP 400 + 限流业务码仍可重试。
- 命令与结果：阶段五条通用命令、`go test -race ./internal/...`、`make check`、`make build`、默认 Playwright、`git diff --check` 和迁移零差异均退出 0；隔离真实 API live Playwright `5 passed`，只回归真实管理定义/Fake，不访问平台外网。Node 22.22.3 产生目标 Node 24 engine 警告。
- 测试结果：httptest 覆盖精确签名、query 保留、payload、locale、Card/Post 非法 JSON/结构、UTF-8 长度/URL 保留、HTTP/业务码、RetryAfter、超时、响应超限及凭证回显脱敏。Queue 对三个 Provider 各覆盖 succeeded/retry/dead，每例 Provider 调用精确 1 次，Secret/URL 不进 Attempt/日志；App 证明私网开关应用于四类 Webhook而 Telegram 不继承。
- 偏差与清理：权威文档实际无 6.8 标题，仅有 6.4-6.7；按文末最新官方文档优先规则执行。一次 live shell trap 因后台优先级遗留 PID 367429，已显式 SIGTERM；最终无 stage9B 服务/Vite、临时目录、DB/Key/WAL/SHM。未在 Node 24 验证。
- 边界与下一阶段：没有 SMTP、Digest、完整管理/SSE、Security Headers、迁移或下一阶段 Agent。9C 可复用当前 Provider/Queue/Render 快照契约仅实现 SMTP，不应改 0001/0002 或混入 Digest。
- 实现提交哈希：`da913e0a7cd29e0578cba82484d858488f99aab9`

### 阶段 9B 主验收修复

- 状态：成功
- 完成时间：2026-08-01T18:36:02+08:00
- 验收失败：三个机器人在非 2xx 时先强制解析业务 JSON，空/HTML/malformed Body 会把 429/401/403/5xx 错误覆盖为 MALFORMED_RESPONSE；飞书 unsigned Render 可占满 20 KiB，加签后的 Send 反转为永久 PAYLOAD_TOO_LARGE。
- 修复内容：非 2xx 先独立按 HTTP 分类，并仅把可解析的平台限流业务码作为补充；429 保留 RetryAfter/reset，401/403 永久，408/425/429/5xx 可重试。2xx malformed/缺业务码明确为可重试 MALFORMED_RESPONSE，HTTP 200 业务失败仍失败。飞书 Render 固定预留 int64 timestamp、44-byte Base64 sign 和 JSON 字段共 88 bytes，text 对安全有效上限精确截断，post/card 入队前拒绝越界，Send 防御检查保留。
- 测试结果：DingTalk/Feishu/WeCom 表驱动 httptest 均覆盖 429 malformed、401 malformed、503 空 Body及 200 业务失败；飞书临界 text 实际加签请求 `> MaxUnsignedRequestBytes` 且 `<= 20 KiB` 并成功，临界合法 Post 在 Render 拒绝。完整 Go/App/Queue 测试确认私网开关语义和 Telegram 严格策略不变。
- 命令与边界：阶段五条命令、内部 race、`make check`、`make build`、diff/迁移检查全部通过；Node 22.22.3 只有目标 Node 24 engine 警告。只修改三个 Provider 及测试，无迁移、SMTP、Digest、签名协议或 outbound Policy 变化，无运行进程/文件残留。
- 修复提交哈希：`ef4e3a8dad660a9226e31908ca775b1f1ae3da11`

## 阶段 9C：SMTP

- 状态：成功
- 时间：2026-08-01T18:37:00+08:00 至 2026-08-01T19:01:13+08:00
- 完成项：真实 SMTP Provider 与 Registry/Channel test 接线；TLS、STARTTLS、plain 无认证；TLS 1.2+、系统 CA/测试 CA 注入、证书链和 hostname 校验；AUTH PLAIN/LOGIN；To/Cc/Bcc/Reply-To、from name、subject prefix；RFC 2047 Header、quoted-printable UTF-8 body、text/plain 和 multipart/alternative。Render 固定 subject/text/html/Date/Message-ID/boundary，Send 只编码 MIME 并执行一次会话。严格地址拒绝 display name、控制字符、空项和跨列表重复，envelope 防御去重且 MIME 永不写 Bcc。
- 变更文件：新增 `internal/providers/smtp/smtp.go` 及真实本地协议测试，新增 Queue SMTP 加密 Secret 集成测试；修改 builtin Registry/SMTP Schema、Channel test Render、`go.mod/go.sum`。仅新增 `golang.org/x/net/html v0.51.0` 用于安全提取 HTML 文本替代；未修改迁移。
- 协议与安全决策：依据 RFC 3207/7817，STARTTLS 只在广告后升级、验证身份、丢弃升级前能力并重新 EHLO，绝不 silent downgrade；AUTH 只在 direct TLS/STARTTLS 后执行，plain 凭证双层拒绝。依据 RFC 5321，MAIL/RCPT/DATA/final-dot 4xx retry、5xx permanent，认证拒绝永久；最终 DATA 250 后不因 QUIT 失败重投。依据 RFC 5322/2046，Date/From 必有、Message-ID 固定，Bcc Header 删除，multipart 以 text/plain 在前、text/html 在后，boundary/CRLF/charset/CTE 合规。服务器文本不进入错误，避免回显 password/host credential。
- 测试结果：本地 TCP fixture 实际覆盖 STARTTLS + 测试 CA、direct TLS、plain、TLS 验证失败、缺 STARTTLS、AUTH PLAIN/LOGIN 成功/失败、Context timeout、MAIL/RCPT/DATA/final-dot 450/550、QUIT、注入/重复/display name、Unicode Subject/From、To/Cc/Reply-To/Bcc envelope 和 MIME 反解析。Queue 对 SMTP success/retry/dead 每例仅一次连接，password 仅存在加密 Secret，Attempt/日志/公开 DB 扫描无命中。
- 命令与结果：`gofmt -w ./cmd ./internal`、`go test ./...`、`go vet ./...`、`pnpm --dir web lint`、`pnpm --dir web test --run`、`go test -race ./internal/providers/smtp ./internal/queue`、`go test -race ./...`、`make check`、`make build`、默认 `pnpm --dir web run e2e`、`git diff --check`、0001/0002 零差异检查均退出 0。默认 Playwright 为 `2 passed/3 skipped`；两次全新隔离 live Playwright 均 `5 passed`。最终 live 日志无 ERROR/lock/BUSY，DB/日志无测试密码，Key `0600`，停止后无 WAL/SHM，临时数据和进程已清理。
- 偏差与环境：权威文档 SMTP 是 6.3，6.7 为 Generic Webhook且无 6.8。未使用推荐 go-mail/Mailpit，按阶段允许的标准库路径封装 `net/textproto` 并使用更可控的本地真实 SMTP fixture。首次 live 后扫描误用不存在的 `rg`，因 shell 否定条件继续执行清理，故该次扫描证据作废；第二次全新 live 完整重跑并使用可用 `grep -a` 完成有效扫描。Node.js 22.22.3 低于目标 Node 24，pnpm 保留 engine 警告。
- 阶段边界与阶段 10 交接：未实现 Digest、完整版管理/SSE/Security Headers，未改迁移，未创建下一阶段 Agent。阶段 10 生成 SMTP 摘要 Delivery 时必须沿用入队 Render 快照，使 Message-ID/Date/boundary 在重试中固定；Digest Flusher 不得重渲染或绕过现有 Queue/Provider 单次 Send 契约。
- 实现提交哈希：`a12831b4f9204cf9ac6d3f6cf3234b8689eae249`

### 阶段 9C 主验收修复

- 状态：成功
- 完成时间：2026-08-01T19:09:17+08:00
- 验收失败：SMTP AUTH 经过通用协议分类后仍无条件改为 `AUTH_FAILED/retryable=false`，丢失 4xx 临时语义；SMTP Render 仅检查原始模板 Body，HTML 转义或 CRLF 标准化后的最终 MIME part 可超过 1 MiB，且最终 text+HTML JSON snapshot 也没有 Provider 内限制。
- 修复内容：AUTH 分类改为 Context 优先、4xx=`AUTH_TEMPORARY`/retry、5xx=`AUTH_FAILED`/permanent、I/O=`SMTP_AUTH_IO_ERROR`/retry，PLAIN 与 LOGIN 每个 challenge 共享该路径，错误不携带服务器文本。Render 对最终 text、HTML 各自和最终 JSON snapshot 分层执行 1 MiB 检查，明确返回 `PAYLOAD_TOO_LARGE`；Send 保留同等防御检查且超限时不连接服务器。
- 本地测试：STARTTLS fixture 覆盖 PLAIN initial、LOGIN initial/username/password 的 454 和 535，响应故意回显 challenge credential 仍无 SendResult 泄露；cancel/deadline 保持最高优先级。以大量 `&`/换行/普通 HTML 文本分别证明 escaped HTML、CRLF text、组合 snapshot 在 Render 阶段拒绝。既有 Message-ID/Date 固定重试、Bcc envelope/MIME、STARTTLS 强制升级、TLS 验证、MIME 反解析及 Queue 单次 success/retry/dead 全部回归通过。
- 命令与结果：`gofmt -w ./cmd ./internal`、`go test ./...`、`go vet ./...`、`pnpm --dir web lint`、`pnpm --dir web test --run`、`go test -race ./internal/providers/smtp ./internal/queue`、`go test -race ./...`、`make check`、`make build`、diff/迁移/运行文件检查均退出 0。Node 22.22.3 保留目标 Node 24 engine 警告。
- 边界：只修改 `internal/providers/smtp/smtp.go` 和 `smtp_test.go`；未修改 0001/0002，未实现阶段 10 Digest 或其他后续功能，无临时数据库、密钥或进程残留。
- 修复提交哈希：`0e8bd34f45199240d29746fc4d35f63051201a81`

## 阶段 10：摘要桶和消息防洪

- 状态：成功
- 完成时间：2026-08-01T19:43:37+08:00
- 完成项：并发安全 Digest Bucket 写入、`count_only`/`drop_oldest_sample` 稳定样本序列和精确计数；数学 floor 固定窗口及受控 Aggregation Key；事务内默认 10000 个开放桶保护；晚到 processing/flushed/error 桶稳定拒绝；250ms Flusher、最多 50 个随机租约、启动/周期恢复；事务外默认摘要、当前目标模板和 Provider Render；token 条件原子生成 `system:digest` Message 与 pending/system Delivery；错误状态/重试/人工关闭/审计；摘要列表、过滤、详情、Dashboard 压缩比 API/OpenAPI/UI；`notifyload --route-key` 权威负载入口；应用 Flusher/Queue/Ingest 生命周期。
- 核心语义：SQLite 单写连接下 Ingest 只合并 `open` 桶，Claim 与写入以事务顺序确定胜者；已冻结窗口返回公共 `409 DIGEST_WINDOW_CLOSED` 并回滚原子请求。人工关闭只在写事务把桶设为 due，后续由同一 Flusher 领取。`max_open_digest_buckets` 只在创建新桶的同一写事务计数，已有 open 桶仍可合并；达到阈值返回 `503 INGEST_PROTECTED` 与 `Retry-After: 1`。完成事务先校验 processing+lease token，再插入输出，stale token 为零输出。摘要先用 `builtin.digest.summary` 生成明确 Window/Total/Samples/Omitted，再经当前目标模板和目标 Provider 形成最终快照；内置摘要模板升为 v2，仅升级更低版本的内置同 ID，不覆盖用户克隆。
- 测试结果：1500 个并发独立提交形成一个桶，`total=1500 stored=100 dropped=1400 links=1500 samples=100`；两种 overflow、两个 key、Unicode 256 rune、负毫秒窗口边界、幂等不增计数、max-open 原子批回滚/竞态、晚到零消息、Claim 50 独立 token、stale complete、租约恢复、render error/retry、manual close、审计均通过。真实 Flusher 生成单一 system Delivery，Queue/Fake 最终 succeeded，重复 flush 不重复输出。
- 负载与浏览器：全新隔离 desktop/mobile live E2E 最终 `5 passed`，两端均真实创建 Fake 摘要配置、提交、UI 人工关闭、观察 flushed/详情输出并确认 system Delivery succeeded；DB 精确 `buckets=2 flushed=2 raw=2 system_messages=2 system_deliveries=2 system_succeeded=2 links=2 samples=2 digest_audits=4`。权威 `./dist/notifyload --url http://127.0.0.1:18093 --rate 300 --duration 10s --route-key digest-test` 为 `accepted=3000 verified=3000 errors=0 verify_errors=0 rate=299.6/s`；最终 `digest-test` 为 3 个固定窗口、`total=3000 stored=300 dropped=2700 outputs=3 succeeded=3`，open/processing/error 均 0。
- 失败与修复：首轮 live 因列表仅用颜色点、不显示 `flushed` 文本而失败，增加可读状态；第二轮摘要链路已通过，但旧投递断言仍固定总成功数 2，新增 system Delivery 后实际为 3，断言收窄到 `kind=test` 后第三个全新库完整通过。前端首轮 lint 因浏览器全局未使用 `globalThis` 失败，修正后重跑通过。权威负载前发现 `notifyload` 缺 `--route-key`，补齐并让自举创建自定义摘要规则、启用 Fake Channel后原样验收。
- 命令与退出码：`gofmt -w ./cmd ./internal`、`go test ./...`、`go vet ./...`、`pnpm --dir web lint`、`pnpm --dir web test --run`、定向 race、`go test -race ./...`、`make check`、`make build`、默认 Playwright、最终 live Playwright、`git diff --check`、0001/0002 零差异均为 0。两次预期 live 修复前命令为 1；一次前端 lint 修复前为 1。Node.js 22.22.3 持续产生目标 Node 24 engine 警告，未视为 Node 24 验证。
- 清理与边界：live/load 日志无 ERROR、SQLite lock/BUSY/panic，Master Key `0600`，优雅停止后无 WAL/SHM、notifyd/Vite 或临时 DB/Key；未修改 0001/0002，未实现阶段 11 完整管理端/SSE、阶段 12 运维全集或阶段 13安全头，未创建阶段 11 Agent。
- 阶段 11 最小交接：摘要管理 API/UI 已具备列表、状态过滤、详情、人工关闭/错误重试和压缩比，可纳入完整管理导航与统一 API Client；阶段 11 只需按既有 Delivery/Route/Token 模式补全其他页面、Cursor/FTS/Timeline/Dead 批量/SSE，不应重写 Digest Store/Flusher、改变晚到与租约语义或新增迁移。
- 实现提交哈希：`8b221eb5e4899105c5f3b0d875082218d21ae1e8`

### 阶段 10 主验收修复

- 状态：成功
- 完成时间：2026-08-01T20:03:04+08:00
- 主验收失败：Flusher 运行 context 从 background 派生，`Start` 父 context 取消不生效；shutdown 导致的 canceled/deadline 会走 `MarkError`，把正常关闭时已领取桶误标 error，并可能逐桶执行 background 写。人工 Close 只缩短 `window_end_ms` 但状态仍 open，Ingest 未读取实际窗口结束时间，因此 Close 返回后到 Claim 前仍可追加，过期未 Claim 桶也会受 ticker 时机影响。
- 修复内容：Flusher 运行 context 改为派生自 `Start(ctx)`；以 lifecycle mutex、每次运行独立 `done` 和原子 Ready 发布实现无额外等待 goroutine 的 Close。父取消/截止后立即停止处理剩余 claims；仅当 cause 是 context canceled/deadline 且运行 context 已结束时跳过 `MarkError`，processing 桶保留原 lease，由启动/周期恢复重新打开。真正模板/配置/归档错误仍进入 error。Ingest 在同一写事务读取真实 `window_end_ms`，严格执行 `message.Created >= window_end` 返回 `ErrDigestWindowClosed`；新桶也在 max-open 计数及插入前检查计算窗口。人工 Close 写入 end=now 后立即封口，无迁移。
- V1 决策：摘要窗口零迟到容忍。未来且 open 的桶允许合并；人工关闭、自然过期或边界恰好等于 end 均拒绝。已存在的相同幂等请求仍优先复用且不增计数；新迟到请求以公共 `409 DIGEST_WINDOW_CLOSED` 整体回滚。SQLite 单写事务继续决定 Ingest/Close/Claim 的原子先后。
- 确定性测试：4 桶 Claim 后在首个 `LoadClaim` 协调点取消父 context，Close 在 1 秒预算内返回，`processing=4 error=0 digest.error audits=0` 且 Ready=false；lease 到期恢复 4 桶并精确生成 4 Message/Delivery，重复 Flush 无重复输出。覆盖 future open 合并、manual Close 后立即拒绝且 count/message 不变、expired open 未 Claim 拒绝、新建旧 scheduled 窗口拒绝、`Created==end` 拒绝、正常当前窗口、含一条有效消息的 atomic batch 整体回滚；既有 max-open、幂等、两种 overflow、1500 并发及 Fake success 全部回归。
- 验证与 live：阶段五条、定向 race `-count=10`、Digest lifecycle race `-count=20`、`go test -race ./...`、`make check`、`make build`、默认 Playwright、最终全新 desktop/mobile live E2E、diff/0001/0002 零差异均退出 0。live 两端在人工关闭响应后立即重投均得到 `409 DIGEST_WINDOW_CLOSED`，最终 DB 为 `buckets=2 items=2 links=2 late_messages=0 outputs=2 succeeded=2 error=0 processing=0`。Node.js 22.22.3 保留目标 Node 24 engine 警告。
- 清理与边界：服务优雅关闭日志无 ERROR、context canceled/deadline、lock/BUSY/panic；Key `0600`，无 WAL/SHM、notifyd/Vite、临时 DB/Key。只修复阶段 10，不改迁移，不进入阶段 11，也未创建阶段 11 Agent。
- 修复提交哈希：`f41c0bb4ae774c7183ebe4c4fb3c1ee4d0e400da`

## 阶段 11：完整管理端

- 状态：成功
- 时间：开始时间未在首条命令前单独采集（首个带时间的测试 2026-08-01T20:28:17+08:00）；完成时间 2026-08-01T20:57:29+08:00
- 完成项：完整管理 API/OpenAPI 与生成类型；Messages `created_at_ms+id` cursor、受控 FTS、详情关联和安全取消；Delivery/Dead cursor/filter/Timeline/原子批量；真实 Dashboard；Audit cursor；Settings 验证、审计及 AES-GCM 代理 URL 持久化且不回显；best-effort SSE heartbeat/每 Session 上限/释放/Queue 完成后 invalidation。Vue Router AdminLayout 和 Dashboard、Channels、Templates、Routes、Tokens、Messages、Deliveries、Dead Letters、Digests、Settings、Audit 全页面；统一 Client、URL filter、cursor、确认、状态、Intl、窄屏和 SSE 重连全量刷新。
- 关键语义：消息只允许 accepted/routed/no_route 且不存在 processing/succeeded/dead Delivery 或任何 Digest Target 时取消；聚合、已发送、processing 和混合历史稳定 409，不修改 lease、不伪装撤回、不调整摘要计数。FTS 将最多 12 个 Unicode 字母/数字词逐个作为 quoted token 参数绑定，最多 200 rune，用户不能注入 FTS/SQL 语法。Settings 本阶段均明确 `effective=[]`/`restart_required`；代理空输入保持密文，显式 clear 才删除。SSE 不是可靠总线，前端只 invalidate；stale Queue completion 在 Store 返回 false 后不 publish。
- 测试结果：Go 覆盖同毫秒 cursor、非法 cursor、FTS 特殊字符与既有触发器、取消/审计、设置密文/清除、SSE 3 连接限制/释放/heartbeat/事件；Vitest 为 `5 files/11 tests`，覆盖统一 Client 和 SSE reopen 全量 refresh。最终全新隔离 live Playwright `5 passed`，desktop/mobile 真实覆盖 Setup/Login、Fake、成功/retry/dead/3 Attempt、Dead 批量重放、Digest、Route/Token UI、一次性 Token 清除、Messages FTS/详情/filter reload/51 条 cursor、Settings 校验、Audit，并断言主区域控件不横向溢出；只使用 Fake，不访问外网。
- 命令与退出码：最终 `gofmt -w ./cmd ./internal` (0)、`go test ./...` (0)、`go vet ./...` (0)、`pnpm --dir web lint` (0)、`pnpm --dir web test --run` (0)、`go test -race ./internal/...` (0)、`make check` (0)、`make build` (0)、`make e2e` (0，默认 `2 passed/3 skipped`)、OpenAPI generate/check (0)、最终 live E2E (0，`5 passed`)、`git diff --check` (0)、0001/0002 零差异 (0)。首轮完整 Go 因消息取消审计 SQL 多占位符退出 1；首轮前端 lint 因 `confirm` 全局退出 1；一次最终 `make check` 因两文件未 Prettier 退出 2，均修正并完整重跑。live 修正过旧首页断言、dead 实时后兜底刷新、并行定位、摘要窗口测试顺序及 Route 创建断言，最终全新环境通过。
- 环境、清理与边界：Node.js 22.22.3 低于目标 Node 24，所有 pnpm 命令保留 engine 警告，未在 Node 24 验证。一次 shell 后台优先级遗留本阶段 PID 514864，发现后明确 SIGTERM；最终使用 `(exec ...) &` 精确 PID，Key `0600`，优雅停止后无 WAL/SHM、NotifyRelay/Vite、临时 DB/Key。0001/0002 未修改，schema 无缺口故无 0003。未实现阶段 12 Retention Cleaner、Backup/Restore、完整 Metrics/5 秒缓存或阶段 13安全头，未创建阶段 12 Agent。
- 阶段 12 交接：在现有真实 Dashboard 查询上增加 5 秒缓存、完整 Metrics/ready/disk protection；安全消费可动态生效 Settings，其他继续返回 restart_required；实现 Cleaner、在线 Backup/Verify、WAL/维护和运维文档。SSE 保持提示通道，不得升级为可靠业务总线或泄露代理/Secret/Token。
- 实现提交哈希：`0fcebf04bf9c9f5c35b9cd684f346ff6f9211c21`

### 阶段 11 主验收修复

- 状态：成功
- 完成时间：2026-08-01T21:21:36+08:00
- 主验收失败：Delivery/Dead 以可变 `updated_at_ms` 排序、过滤和编码 cursor，retry/complete 会跨页重复或遗漏；cursor 未检查第二个 JSON 值；Management Service 绕过 Clock；Dashboard 混入内部 Message；查询枚举/区间、SSE 高频刷新和时间/Channel UI筛选未完整收口。
- 修复内容：Delivery 全部改为 `created_at_ms DESC,id DESC`，cursor 编码 CreatedAt，from/to 同样按 created；cursor 只接受一个 JSON 值并严格校验 Time/ID。Management Service 构造注入现有 Clock，Cancel/Dashboard/Settings 使用固定时间源。Dashboard 只统计有 API Token 的外部 Message。Messages/Delivery/Audit 的枚举、标识符长度和 from/to 由 Service 拒绝非法值。SSE 以 150ms debounce + running/dirty 合并，刷新中只补一次，连接/timer 隔离并在 unmount 停止。Messages/Deliveries/Audit datetime-local 转 Unix ms写 URL，客户端和服务端校验区间；Channels Provider/state/health 和 Templates Provider 均刷新保持。Settings 文案只反映 API restart_required。
- 测试与结果：同 created_at 的 d4/d3/d2/d1 首屏 d4/d3，随后修改 d3.updated_at 后第二页仍为 d2/d1，无漏重；created_at 时间过滤通过。cursor 尾随 JSON/文本、空/空白/控制字符 ID拒绝；固定 Clock 三用例；Dashboard 外部 recent/day 与内部 test/digest 精确为 1h=1、24h=2；FTS 特殊字符继续通过。Vitest `6 files/13 tests`，1000 SSE 事件产生有界 refresh，reopen 全量刷新，unmount 零后续动作。
- 命令与退出码：`gofmt -w ./cmd ./internal` (0)、`go test ./...` (0)、`go vet ./...` (0)、`pnpm --dir web lint` (0)、`pnpm --dir web test --run` (0)、`go test -race ./internal/...` (0)、`make check` (0)、`make build` (0)、`make e2e` (0，`2 passed/3 skipped`)、OpenAPI generate/check (0)、最终 live E2E (0，`5 passed`)、`git diff --check` 和迁移零差异 (0)。live 每端 25 个高频 Fake test Delivery，desktop/mobile 验证 Channels及三页时间筛选刷新保持、反向时间拒绝、cursor、Dead batch 和无控件溢出。两轮早期 live 因 label 模糊定位和旧固定数量断言失败，测试收紧后全新环境通过。
- 环境与边界：Node.js 22.22.3 低于目标 Node 24，pnpm engine 警告如实保留。最终 Key `0600`，优雅关闭无 WAL/SHM、NotifyRelay/Vite、临时 DB/Key；0001/0002 零差异且无 0003。未实现阶段 12 cleaner/backup/metrics cache，未创建阶段 12 Agent。
- 修复提交哈希：`7bd54e5c7124a359a2fb5522a0d465c72f68e421`

## 阶段 12：指标、健康、维护、备份和保留

- 状态：成功
- 时间：开始时间未在首条命令前单独采集（首个带时间的前端定向测试 2026-08-01T21:43:16+08:00）；完成时间 2026-08-01T22:12:01+08:00
- 实现提交哈希：`40300e288f84a2d49c169697957fd5933ddfd0c3`
- 可观测性与健康：独立 Prometheus Registry 提供文档 14.2 全部 19 个指标；HTTP 仅 method/status/Chi route pattern，Delivery 仅受控 provider/status/reason，无正文、ID、错误文本或 Secret 标签。Dashboard 以注入 Clock 做 5 秒 mutex/singleflight 缓存并返回有效阈值，磁盘/DB/WAL 使用共享 30 秒快照。`healthz` 保持纯存活；`readyz` 检查 SELECT 1、WAL/FK、最新迁移、Ingest/Queue/Digest、真实主库写入并 rollback、数据目录写入及严重磁盘保护，Provider 错误不降全局 ready。
- 设置与出站：保留项收口为 completed=7/dead=30/audit=90，加入 max pending/open digest/database、min free bytes/percent；动态项直接供 Cleaner、Ingest 保护、Dashboard/告警消费。兼容阶段 11 `retention_days/backlog_warning_threshold` JSON；timezone/private/proxy/Generic proxy policy 明确 restart_required 并在重启装配时读取，代理仅运行时解密、不回显/记录。Generic 按开关走代理且发送/重定向仍做 SSRF 目标校验；机器人不继承 Generic 代理，Telegram 不继承机器人私网策略。
- 维护与保留：每小时 Cleaner 先分批清理终态 digest 历史，再以每事务最多 1000 Message 多批删除；排除 pending/retry/processing、open/processing/error digest、活跃 lease/FK，并清过期 Session 和 Audit。每 5 分钟/关闭 PASSIVE checkpoint，每日 optimize，不在线 VACUUM。Queue 父 context 停止新 claim，进行中 Provider 由 Close 等待或超时取消，正常取消不伪造失败且租约可恢复。
- Backup/API/UI：CLI `backup create/verify` 使用在线 `VACUUM INTO`、不覆盖、祖先 symlink/路径防护、失败清残件、无 Verify sidecar并检查 integrity/migration；API 只生成 data/backups 名称且互斥，Master Key 明确单独备份。新增 session 绑定、hash、5 分钟、一次性 re-auth，受 CSRF/失败锁定；checkpoint/integrity/backup 写 Audit。Settings UI desktop/mobile 可执行确认、查看备份元数据，不显示 Master Key 内容；无 restore API。`docs/operations.md` 覆盖部署、健康/Metrics/告警、维护、备份/密钥、停服恢复、保留、磁盘满和关闭。
- 测试与真实验收：覆盖 1001 条清理及 processing 保留、并发写 Backup/Verify、CLI、覆盖/symlink/sidecar、并发 checkpoint/integrity、re-auth session 隔离/单次/过期、metrics race/全名称/无高基数、Dashboard fixed Clock、只读 DB/data dir/disk ready、磁盘 warning、SSE Flusher。最终阶段五条、`go test -race ./internal/...`、maintenance race `-count=5`、`make check/build/e2e`、OpenAPI、diff、0001/0002 零差异全 0；默认 E2E `2 passed/3 skipped`，最终全新 live `5 passed`。两端均执行维护/备份并在 backup 期间各继续 20 个 Fake 接入，SSE 200，live CLI verify=ok，无 ERROR/500/BUSY/lock/panic。
- 失败修复与环境：依次修复 live dialog/旧 notice 同步、首次 backup 目录、reader integrity 并发锁、HTTP wrapper Flusher；一次最终 `make check` 因 warning 注入值未越阈值失败，改 0 free 后定向 race 5 次及完整重跑通过。Node 22.22.3 低于目标 24，pnpm 11.5.1 engine 警告保留；Go 1.26.5。Key `0600`，优雅 checkpoint busy=0/shutdown 35ms，无临时 DB/Key/backup/log/WAL/SHM/process；无 0003，未进入 13/14/15，未创建 13 Agent。
- 阶段 13 交接：继续安全 Header/Trusted Proxy、日志/响应脱敏、Generic SSRF 绕过、模板/Header/SQL 注入、Session/CSRF/Origin、mutation 审计及 govuln/audit；保持当前 Metrics/re-auth/proxy Secret 边界，不提前做 restore、长稳或容器发布。

### 阶段 12 主验收修复

- 状态：成功
- 完成时间：2026-08-01T22:40:58+08:00
- 主验收失败：Cleaner 未选择永久为 `aggregated` 的纯 digest 原 Message，terminal bucket 无论 output dead 与否统一按 7 天删除，partial 无 dead 可能永久保留；Ingest 单独判断 DB+WAL 上限而 ready/warning 只判断 free，App ready 还绕过原 Settings 依赖重新构造无 Defaults Store；HTTP `Serve` 异常分支漏停 Maintenance、checkpoint 和 auth activity flush。
- 修复内容：terminal digest bucket 先按 output 是否含 dead 分别使用 DeadDays/CompletedDays，每 statement 最多 1000；仅 bucket 到期删除并级联 target/sample 后，Message 才在无任何 digest target/sample、无 pending/retry/processing Delivery 时进入每事务最多 1000 的删除。`aggregated`、completed/cancelled/no_route按 completed；failed/partial 含 dead 按 dead、否则按 completed。明确 normal/test/system:digest output/idempotency行为；open/processing/error bucket和活跃 lease保留。新增单一 `EvaluateStorage`，统一 DB+WAL>=max、free bytes/percent、probe error，供 Ingest/ready/Maintenance warning/Dashboard 使用；App 保留同一个动态 Settings reader，Dashboard显示保护原因。
- 生命周期：signal、HTTP Serve/Accept 异常和 Queue/Digest startup error统一进入 `sync.Once` shutdown；依次 ready false、Writer、Digest、Queue、Maintenance、独立超时 PASSIVE checkpoint、auth activity flush，结构日志含 trigger/duration/success。失败 listener 确认原始错误保留、Maintenance done关闭、所有 worker不Ready、checkpoint恰好一次、30秒内节流的 Session activity落库，重复 shutdown不重复执行。
- 确定性测试：固定 Clock覆盖 pure aggregated、flushed success 8天删除、flushed dead 8天保留/31天删除、cancelled bucket、open/processing/error及lease保留、partial无dead、normal/test/system output、idempotency key释放、1001 Message多批边界。注入 DB size limit验证 App ready false和 `/readyz` 503、Dashboard reason、`system.warning` reason及一分钟限频；Backup、Metrics、re-auth、动态 Settings全回归。
- 验收与失败修复：最终 `gofmt`、`go test ./...`、`go vet ./...`、`go test -race ./internal/...`、App/Maintenance race `-count=5`、前端 lint/test/build、`make check/build/e2e`、OpenAPI check、diff和0001/0002零差异均为0；默认E2E `2 passed/3 skipped`。Live前两轮并行分别在既有 Digest close立即重投和 Dead异步等待处失败，mobile均通过，失败均早于本次维护路径；第三轮全新库 `--workers=1` 顺序 desktop/mobile最终 `5 passed`。ready/metrics 200、CLI live backup verify=ok、日志无 ERROR/500/BUSY/lock/panic；Key `0600`，signal shutdown checkpoint busy=0、duration=37ms。
- 环境与清理：Node 22.22.3 低于目标24，pnpm engine警告保留；Go 1.26.5。三轮隔离 DB/Key/backup/log及所有 NotifyRelay/Vite进程已清理；无迁移修改/0003，不进入阶段13。
- 修复提交哈希：`2d2bdfcb1417ef42efaea11b3decd417f6b417f4`

### 阶段 12 Backup 权限主验收修复

- 状态：成功；完成时间 2026-08-01T22:49:48+08:00
- 主验收失败：SQLite `VACUUM INTO` 输出继承进程 umask，CLI 可写入已有任意目录；umask 022 下包含正文、审计、配置密文和认证 Hash 的备份可能为 0644。API 已有 `data/backups` 目录也未主动从 group/world 可访问权限收紧。
- 修复内容：`VACUUM INTO` 成功后、Verify 前，先 Lstat regular/non-symlink，再打开文件并以 `SameFile` 校验路径与 fd，`File.Chmod(0600)` 后再次 Lstat/校验权限；任一打开、校验、Chmod 或 Verify 错误均保持 failed=true并删除残件。不覆盖、父目录/祖先 symlink和路径逃逸策略不变。API Create/List 通过目录 fd、Lstat/`SameFile` 拒绝 symlink/替换并强制 `data/backups` 为0700；CLI输出始终0600但已有用户父目录权限不变。列表对每项使用 Lstat，合法备份名 symlink不跟随/不返回。
- 测试与文档：测试进程暂设 umask 022并defer恢复，未并行；真实 CLI create后文件0600且父目录仍0755，API将已有0755目录收紧0700且文件0600；覆盖整个backup目录symlink拒绝、列表条目symlink忽略、在线并发写/Verify/不覆盖原回归。`docs/operations.md` 明确backup文件0600、API目录0700、CLI不改父目录、内容敏感且master.key独立。
- 验收：`gofmt`、`go test ./...`、`go vet ./...`、`go test -race ./internal/...`、前端lint/test/build、`make check/build/e2e`、OpenAPI check、diff和0001/0002零差异均0；默认E2E `2 passed/3 skipped`。Node22.22.3低于目标24警告保留；Go1.26.5。无临时DB/Key/backup/process，无迁移/0003，不进入13。
- 修复提交哈希：`b2b5e0e55912fd76f477a32961e415ff8e0eb6ed`

## 阶段 13：安全加固

- 状态：成功；完成时间：2026-08-01T23:27:37+08:00；实现提交：`ba69e38586cb8d6f09c804ee55ea50a287315274`。
- Header/代理/同源：Router 最外层公共 Security middleware 覆盖 API、health、ready、metrics、404、405、panic 和任意挂载 Handler，精确设置 nosniff、DENY、no-referrer、Permissions-Policy 和文档 CSP；仅直接 TLS 或可信单值 XFP=https 设置 HSTS/Secure Cookie，HTTP及不可信转发头不设置，默认无 CORS。APP_TRUSTED_PROXIES 对规范 IP/CIDR 严格启动校验，拒绝 host bits、zone、空项和非法值；XFF 从右向左剥离最多16跳/1024字节可信链，malformed/多Header/超限回退 immediate peer，统一规范 mapped/IPv6。Setup loopback、登录/IP限流、Session/Audit 全部消费同一 context。PUBLIC_BASE_URL 锁定规范 scheme/host/port，Origin 同时比较可信协议和 Host，拒绝 null/userinfo/多值，缺 Origin 时拒绝 Sec-Fetch-Site=cross-site而允许普通 CLI。
- Auth/审计：CSRF 使用 ConstantTimeCompare；Session Strict/HttpOnly、可信 HTTPS Secure、idle/absolute/活动 flush、改密撤销和轮换保持。Setup、Login、Reauth 使用大小写统一且 SHA-256 固定长度的 username + 真实 IP 有界失败状态，Setup token/remote失败、Origin/CSRF拒绝、改密失败、Reauth成功/失败均有安全审计；数据库锁定的登录外部错误不再形成用户存在性差异。完整37条管理 mutation Router矩阵证明无Session=401、有效Session无CSRF=403；既有配置/Token/Channel/Route/Queue/Digest/Settings事务审计和Maintenance安全记录回归，新增 template.preview、route.test_match、re-auth事件。
- SSRF/注入/脱敏：Generic URL 拒绝 userinfo、control、fragment、zone、非法端口及 decimal/octal/hex/缩写整数IP；localhost大小写/尾点固定按loopback处理，DNS任一混合答案拒绝，保留/CGNAT/link-local/multicast/metadata v4/v6永久拒绝，AllowPrivate仅loopback/RFC1918/ULA。每次发送/redirect预检，直连拨号重新解析并拒绝DNS rebinding；跨origin移除所有敏感Header，代理模式仍预检目标。Header拒绝Host/hop-by-hop、非法name及CRLF/NUL value；SMTP MIME/address/display/subject/reply/boundary、模板HTML/JSON escape和机器人JSON既有测试全回归。统一Redactor递归处理嵌套结构/错误，敏感键不分大小写并覆盖常见变体，Authorization/Cookie/Set-Cookie、Bot token、URL路径/query、SMTP/Proxy/Webhook键不输出；深层结构直接遮罩。恶意FTS/SQL/status/provider/action/resource/time/cursor/path HTTP矩阵均无500、SQL/路径/stack回显；修复Delivery非法过滤错误映射500为422。
- 文档/供应链：新增 SECURITY.md，提供需部署者替换的私密报告URL占位、版本/响应目标、Master Key/Secret/backup/proxy/webhook、TLS/trusted proxy、日志原则和SSRF私网风险。CI改为固定安装 `govulncheck@v1.6.0` 并新增 pnpm production audit；Makefile增加 security-check。PATH初始无govulncheck，真实安装于`/tmp/opencode/bin`，Go1.26.5扫描可达漏洞0（导入包5、所需模块17个不可达提示），`pnpm --dir web audit --prod`为无已知漏洞，因此无依赖升级提交。
- 验收：最终 `gofmt`、`go test ./...`、`go vet ./...`、`go test -race ./...`、前端lint/Vitest(6 files/13 tests)/production build、`make check`、`make build`、`make e2e`(2 passed/3 live skipped)、OpenAPI check、govulncheck、pnpm prod audit、diff和0001/0002哈希比对全部为0。临时Chromium以实际Vite资源注入生产CSP，desktop/mobile均console violation=0；未访问真实Provider。Node22.22.3低于目标24，保留engine警告，未声称Node24验证。
- 残余风险/边界：启用管理员控制的出站Proxy后，最终DNS解析和连接由Proxy执行，NotifyRelay无法在dial时固定目标IP，SECURITY.md要求可信且自行执行metadata/目标限制的egress proxy。生产单二进制静态资源embed仍按权威阶段15执行，本阶段未进入14长稳/性能或15容器发布；当前Router所有已服务响应及未来静态挂载均在公共Header middleware内。无DB/Key/WAL/SHM/本阶段NotifyRelay或Vite进程，未修改迁移，未创建阶段14 Agent。

### 阶段 13 主验收修复

- 状态：成功；完成时间：2026-08-01T23:46:20+08:00；修复提交：`2a0b1cb8c8e5bb0857c1ca8cbd96857dce77dfea`。
- 主验收失败：PUBLIC_BASE_URL只锁Host/声明origin而未要求可信解析scheme相等，public HTTPS可被直连HTTP+伪造Host降级；Generic outbound未完整验证ASCII DNS label且遗漏fec0等特殊IPv6；failure map满10000后的容量信号仅Login消费，Setup/Reauth可不入map继续普通失败；Redactor未处理slog Record.Message。
- 修复：public origin存在时必须同时满足RequestSecurity有效、解析后scheme严格等于public scheme、Host/port等于public authority；HTTPS只接受直接TLS或immediate trusted proxy的严格单值XFP=https，HTTP public仍明确可用。真实Setup/Login/authenticated logout覆盖direct downgrade、伪造XFP、Origin有无、trusted HTTPS，降级均403且零Set-Cookie，可信Cookie均Secure。Outbound仅接受规范ASCII DNS hostname（尾点规范化、总长<=253、label 1-63、字符[a-z0-9-]且非首尾hyphen），拒绝Unicode、underscore、escaped、zone、空label和歧义整数；补NAT64、IETF special、documentation、AS112、SRv6及deprecated fec0::/10等保留段，strict/private均拒绝。Auth failure capacity改为可测试的小容量注入、mutex内仅满载时清理、仍满则对所有身份全局fail-closed，Setup/Login/Reauth均消费记录和容量信号，5分钟陈旧窗口后恢复，不按key存在性产生枚举差异。Redactor对Record.Message执行同一RedactString，URL仅保留白名单Provider操作名，其余路径/query丢弃。
- 验收：新增public HTTPS middleware/admin Cookie、ASCII DNS/特殊地址双策略、capacity=2三认证路径/恢复和动态message canary测试。最终`go test ./...`、`go test -race ./...`、`go vet ./...`、37 mutation、Headers/proxy chain、SSRF/rebinding、前端lint/Vitest/build、`make check/build/e2e`、desktop/mobile Chromium CSP console 0、govulncheck可达漏洞0、pnpm prod audit无已知漏洞、diff与0001/0002/依赖文件零差异全部通过。Node22.22.3警告保留；无依赖升级、迁移、DB/Key/WAL/SHM或本阶段进程，不进入14。

## 阶段 14：性能、长稳和故障演练

- 状态：交互验收成功；完成时间2026-08-02T05:23:09+08:00；实现/证据提交`047f6ce5af721dcbba66bc94c1a38fde50679a2f`。**24h未执行，按用户明确要求豁免。** 30m证据不能清除长期RSS风险，未进入阶段15。
- 迁移与根因：新增0003 durable singleton pending/retry counter及insert/update/delete trigger，旧库540003行迁移初始化，保护在同一写事务严格检查；生命周期、atomic500、并发边界、cascade/retention/rollback均验证counter=actual。scan warm约33ms/cold1022.77ms降为约0.01ms。完整profile继续定位disabled Channel Claim反复扫描normal pending：Claim421.34s/71.53%、cancelExpired120.85s/20.52%，Persist仅58.73s/9.97%；改为事务内Channel状态分支、partial test due和message expiry索引+CROSS JOIN，保留global/channel due索引并锁定EXPLAIN。
- Settings/Writer：Settings首次成功读后cache，load/update同mutex保证并发旧读不覆盖更新，API更新立即可见并失效Dashboard；32并发只读Store一次。Writer每内部batch保护，事务复用prepared counter/message/delivery且保留每Command savepoint。BatchWait 5ms/10ms A/B均299.9/s；10ms将事务8216降到5849、CPU74.47s降到72.81s，p95仍37.75ms，最终采用10ms。
- Digest/时钟：ClaimGrace=1s，只延后自动Claim；Created<end可完成in-flight写，Created>=end及manual Close后拒绝，测试覆盖。删除全局Stable clock与Writer clamp，生产继续System wall语义。一次WSL wall回拨2.54s的System smoke产生76个明确409但202和accounting无损；重复2m System smoke35999/35999、0 error、299.947/s。
- 权威结果：single10m `179990/179990`、0 error/busy、299.972 req/s、p95 26.826ms、counter=actual180493；digest10m `179993/179993`、0 error、299.984 msg/s、p95 20.018ms、121 buckets/output且`179994=12100+167894`；batch500 5m `180 requests/90000 messages`、0 error/busy、299.824 msg/s、counter=actual90503。post-change batch2m 36000/36000、299.447 msg/s、0 error。
- 故障/稳定：low-limit40s严格pending100，104 accepted/verified后11895个503全带Retry-After1；Kill-9 Ingest/Claim/Send/Complete所有202可查、duplicate0、counter0且abandoned正确恢复；WAL60s 17998/17998，held34401/57、settled858/858；disk probe覆盖ready/Ingest503。30m soak8999/8999，FD0/h、goroutine-1.09/h，RSS长期风险保留。
- 报告/验证/清理：完整报告`docs/performance-report.md`，脱敏证据`docs/performance-results/*.json`；无DB、Key、大日志、raw JSONL或pprof提交。阶段五条、完整race、`make check/build/e2e`、JSON、diff、0001/0002 hash、Secret/运行文件/进程检查全部通过；默认E2E 2 passed/3 skipped，FULL/FK/WAL/commit-before-202保持，真实Provider禁用。Node22.22.3保留目标Node24 engine警告。

## 阶段 15：构建、容器和发布文档

- 状态：成功；完成时间：2026-08-02T13:37:56+08:00；实现提交：`cfc007f843536966d83e1d5842b2ea99b9520529`。
- 完成项：Vite production build 通过 `web/embed.go` 嵌入单一 Go 二进制；静态文件直接服务，非 API GET/HEAD 深链回退 index，未知 API 为统一 JSON 404，unsafe method 不回退。`notifyd version` 增加 Commit、Build Time、Go、SQLite；导入 `time/tzdata`。Makefile 满足最终契约，clean build 生成三个 CGO-disabled/trimpath 二进制及 `dist/SHA256SUMS`。
- 容器/文档：Node24→Go1.26→distroless nonroot 多阶段 Dockerfile，构建参数写入版本信息，镜像含 notifyd checksum，`/data` 归属65532。`compose.yaml` 提供持久卷、doctor healthcheck、固定代理网络及可选 Caddy；`.env.example` 无真实Secret。补齐 `docs/configuration.md`、`providers.md`、`api.md`、`operations.md` 和 README，明确 Master Key、可信代理、备份恢复、nonroot bind mount 和升级边界。迁移及两份进度文件未进入实现提交。
- 子 Agent 验证：阶段五条、内部race、`make check`、`make clean && make build`、checksum、`make e2e`、隔离嵌入二进制、Compose config及真实 Docker build/run 均通过；Docker 验证 health/ready、SPA/API404、bind/named volume持久化、UID/GID65532和镜像checksum，测试资源已清理。
- 主 Agent 独立验收：审查提交边界、embed/router、Makefile、Docker/Compose、版本与四份文档；重跑 `make clean && make build`、checksum、`make check`、`make e2e` 和 `docker compose config --quiet` 全部0，E2E 2 passed/3 skipped。重新构建 `notifyrelay:stage15-acceptance`，实际容器 PID 为65532:65532，health/ready成功、`/channels/new`与根index一致、`/api/unknown`为404 application/json，DB/Key由nonroot写入；trap确认容器和隔离目录清理。
- 偏差/风险：宿主前端命令使用Node22.22.3并保留目标Node24 engine警告；Docker production build真实使用Node24。镜像/模块首次下载受外部网络可用性影响，GOPROXY fallback仍由go.sum验证。远程地址和占位Go Module未知；不提前执行阶段16。

## 阶段 16：最终验收和清理

- 状态：成功；完成时间：2026-08-02T13:54:49+08:00；发布准备提交：`b27db4c291f23c3ed866c5bddfe4e3f439735dad`。未打tag、push或amend。
- 最终变更：核心路径TODO/FIXME/not implemented检索后删除已不可达的阶段占位CLI helper和definitionProvider；README load示例增加loopback bind；新增`RELEASE_NOTES.md`，明确V1能力、升级/部署边界、30m证据、24h豁免、at-least-once和占位Module。未改0001/0002/0003，迁移blob与各自发布提交一致。
- 全新安装/live：全新隔离目录使用最终embedded binary，以`--workers=1`真实desktop/mobile Playwright `5 passed/40.9s`。流程覆盖Setup/Login、Channel、Template、Route、Token、Ingest、Queue retry/dead/replay、Digest、Dashboard/Settings/Audit、Maintenance和Backup；最终200 messages、98 deliveries、102 attempts，pending actual/counter均0。两个重复关联来自显式Replay历史，不是重复领取。
- Backup/Restore/Kill-9：CLI及UI在线backup均成功且0600；恢复到另一全新目录后ready、SPA、full doctor、全部业务计数、WAL/FULL/FK和integrity_check一致，匹配master.key单独恢复。Kill-9 Claim共449个已返回202全部verified并succeeded，恢复2 abandoned，pending actual/counter0、logical duplicate0。
- Provider/安全：Telegram/SMTP/DingTalk/Feishu/WeCom/Generic/Fake全量测试只用Fake、httptest和本地SMTP fixture。日志无完整Token/password/Secret、panic/ERROR/BUSY；DB和backup仅允许Token prefix，无完整Token格式；desktop/mobile LocalStorage空，Key/backup0600。govulncheck可达漏洞0（5 package/17 module不可达提示），pnpm production audit无已知漏洞。
- 构建/Docker/Git：阶段16 Agent执行完整gofmt/Go/vet/race、前端lint/Vitest、`make check/e2e/build`、checksum、真实live、Docker与Git历史/fsck。Docker当前代码实际build/run，UID/GID65532、health/ready、SPA/API JSON404、version/full doctor/镜像checksum通过。主Agent复核提交和Release Notes后重跑`make check`、govulncheck、pnpm audit、`make build`+checksum、默认E2E均通过；Git fsck通过且tag列表空。
- 清理与残余：无本阶段DB/WAL/SHM/Key/backup/log/process/container/volume/image残留，工作树在进度回写前干净。**24h soak按用户明确要求未执行且不得称为通过**；真实30m 8999/8999仅证明FD/goroutine短稳，长期RSS风险保留。remote-send/local-complete仍at-least-once；Go Module占位；宿主Node22.22.3有engine警告，Docker Node24构建已验证。
