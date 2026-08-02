# AI Progress

- 阶段名称：阶段 0：仓库、工具链和开发约定
- 状态：成功
- 开始时间：2026-08-01T05:31:20+08:00
- 完成时间：2026-08-01T05:55:50+08:00
- Git 提交哈希：`e89773806c4464374c6d9c42349ef7dbae23f659`
- 验证摘要：Go 格式化、测试、vet、race、govulncheck，前端 lint、Vitest、构建、API 类型一致性、Playwright 及 `make check` 均通过；Secret/SQLite 扫描为空。验证运行于 Node.js 22.22.3，pnpm 对 Node 24 engines 要求发出预期警告。
- 关键决策：Go Module 暂用 `github.com/yourname/notifyrelay`；Node.js 24 LTS、pnpm 11.5.1 通过版本文件、package engines 和检查脚本声明；仅创建阶段 0 工具链和空目录骨架。
- 偏差：执行环境 Node.js 为 22.22.3，低于目标 Node.js 24 LTS；不得视为 Node.js 24 验证。
- 未解决问题：实际远程仓库地址未知，后续需替换占位 Go Module；Node.js 24 LTS 环境验证尚未执行。
- 下一阶段最小上下文：阶段 0 提交提供空 Go 包、完整目录骨架、Vite Vue TypeScript 基线、锁定依赖、Makefile 和 CI；阶段 1 才可实现应用骨架、配置、生命周期、CLI 与健康检查。

## 阶段 1：应用骨架、配置和生命周期

- 状态：成功
- 开始时间：2026-08-01T05:58:00+08:00
- 完成时间：2026-08-01T06:12:36+08:00
- Git 实现提交哈希：`52a2d4e8c4219c82c3fe1f7faa75b0e9469099fd`
- 验证摘要：阶段 1 指定的 Go 格式化、测试、vet 与前端 lint、Vitest 均通过；`make check` 通过；隔离临时目录中的 `serve + curl` 返回 `{"status":"ok"}`，SIGTERM 后日志确认优雅关闭且无进程或运行文件残留；未发现 SQLite 文件。前端验证运行于 Node.js 22.22.3，并出现目标 Node 24 engine 警告。
- 关键决策：配置按默认值、环境变量、CLI Flag 顺序覆盖并聚合字段级校验；仅接受 JSON 日志格式；HTTP 访问日志只记录 path，不记录 query、Header 或 Body；Request ID 使用可注入 Generator，生产实现为并发安全 ULID；临时 `readyz` 仅反映阶段 1 进程生命周期状态。
- 偏差：执行环境 Node.js 为 22.22.3，低于目标 Node.js 24 LTS；未在 Node 24 上验证。隔离验收使用 `127.0.0.1:18080` 避免占用默认端口，数据目录位于 `/tmp/opencode` 并已清理。
- 未解决问题：`doctor`、`migrate`、`backup` 按阶段边界仅返回 `not implemented in current phase`；`readyz` 尚未接入数据库状态；实际远程仓库地址及 Go Module 替换值未知；Node.js 24 LTS 环境验证尚未执行。
- 下一阶段最小上下文：阶段 1 已提供 CLI 分派、配置、JSON slog、chi 中间件、健康端点、Clock/ID 注入与可取消的 HTTP 生命周期；阶段 2 应仅在此基础上实现 SQLite、迁移、真实 doctor 和数据库 ready 检查。

## 阶段 2：SQLite、迁移和数据访问基础

- 状态：成功
- 开始时间：未记录（阶段执行调用曾中止，无法可靠恢复）
- 完成时间：2026-08-01T13:00:52+08:00
- Git 实现提交哈希：`7ceacf738be04a52384f9f8f97d9b317469bcf7a`
- 验证摘要：Go 格式化、完整测试、vet、SQLite/app race 测试、前端 lint 与 Vitest 均通过；`migrate status` 在空目录报告 `0001_initial: pending`，`doctor` 自动建库迁移并报告 SQLite 3.53.3、WAL、foreign_keys=1、synchronous=2、quick_check=ok；服务 ready/health 与安全关闭验收通过，DB/WAL/SHM 和进程均已清理。
- 关键决策：用 `net/url` 构造独立读写 DSN；写池 1 连接且 immediate transaction，读池 4 连接且 query-only；根 `migrations/*.sql` 通过 go:embed 内置，每个迁移独立事务；readiness 同时检查进程状态、迁移版本和数据库 PRAGMA/quick_check；事务组合仅接受显式 `*sql.Tx`。
- 偏差：阶段执行调用曾中止，且开始时未采集时间，无法可靠恢复精确开始时间；执行环境 Node.js 22.22.3 低于目标 Node.js 24，前端命令出现 engine 警告，未在 Node 24 验证；首次总测试因 readiness 接口补丁未完整落地而失败，修正后所有最终验证通过。
- 未解决问题：实际远程仓库地址及占位 Go Module 仍未知；Node.js 24 LTS 环境验证尚未执行；阶段边界内未实现 backup 或任何阶段 3 功能。
- 下一阶段最小上下文：阶段 2 已提供完整初始 DDL、SQLite 双池、嵌入迁移器、doctor、数据库 readiness、事务 helper 和隔离测试库模式；后续阶段可基于显式 `*sql.Tx` 组合数据操作，不应绕过参数绑定或创建嵌套事务假象。

## 阶段 3：密钥、管理员认证和 API Token 基础

- 状态：成功
- 开始时间：2026-08-01T13:04:00+08:00
- 完成时间：2026-08-01T13:33:34+08:00
- Git 实现提交哈希：`9dc39c0163575b9d6a94ad1702cd95c6d9bf684c`
- 验证摘要：阶段 3 指定的 Go 格式化、完整测试、vet、前端 lint 和 Vitest 均通过；额外的完整 race、`make check`、前端构建、OpenAPI 类型一致性、桌面/移动 Playwright、真实隔离 Go API 浏览器流程及 `govulncheck` 均通过。真实浏览器完成 Setup、刷新恢复 Session/CSRF、创建一次性 API Token、Logout 和再次 Login；数据库及日志扫描无测试密码、Session Token 或完整 API Token，Master Key 为 `0600`，关闭后无 WAL/SHM 或进程残留。
- 关键决策：`APP_MASTER_KEY` 严格接受 Base64 32 字节，否则原子创建 `data/master.key`；Secret Map 使用规范 JSON、AES-256-GCM、随机 12-byte nonce 和 Channel AAD；密码固定 Argon2id 文档参数及 PHC；所有 Auth/Token 状态组合与审计通过显式事务写入；Session/CSRF/API Token 仅存 SHA-256 Hash，CSRF 明文通过同源 Strict Cookie 恢复到前端内存；活动时间每 60 秒合并写并在关闭时尽力 Flush；默认 CORS 关闭，可信代理仅影响客户端 IP 和 Secure Cookie proto。
- 偏差：一次前端聚合验证因误在仓库根目录执行而以 `ERR_PNPM_NO_PKG_MANIFEST` 退出 1，随后在 `web/` 正确重跑通过；真实浏览器首轮因 Vite 代理保留浏览器 Origin 但后端看到目标 Host 而被 Origin 校验拒绝，修正开发代理 Origin 后重跑通过；首轮明文扫描尝试使用环境中不存在的 `rg`，随后改用可用的 `grep` 严格重跑通过。当前 Node.js 22.22.3 低于目标 Node.js 24，所有 pnpm 命令均出现 engine 警告，未视为 Node 24 验证。
- 未解决问题：实际远程仓库地址及占位 Go Module 替换值仍未知；Node.js 24 LTS 环境验证尚未执行；生产单二进制静态资源嵌入尚未到计划阶段，当前浏览器开发验收使用 Vite 同源代理。未实现任何 Provider Registry、动态表单、Channel、消息接入、队列或其他阶段 4+ 功能。
- 下一阶段最小上下文：阶段 3 提供 `auth.Service`、SQLite `AuthStore`、标准管理 API 响应、Session/CSRF 中间件、API Token scope 中间件、Master Key/Secret Manager、统一日志脱敏及 Setup/Login/Auth Store。阶段 4 只能在这些认证边界后实现 Provider Definition/Registry 和动态表单，不应修改已发布 `0001_initial.sql`，也不应让 Provider 配置或 Secret 进入日志、LocalStorage 或公开 DTO。

### 阶段 3 主验收修复

- 完成时间：2026-08-01T13:39:22+08:00
- 状态：成功
- 修复提交哈希：`96a34ac6422220375128f243ebfbe9755b401cde`
- 验收发现与修复：主 Agent 发现阶段 3 提前实现并全局接入了权威文档 13.5 的 HTTP Security Headers。已仅删除 `SecurityHeaders` 函数及 Router 接线，共 12 行；未修改或削弱 Session、CSRF、Origin、Cookie、可信代理、日志脱敏或其他阶段 3 功能，也未实现阶段 4+ 内容。
- 验证摘要：`gofmt -w ./cmd ./internal`、`go test ./...`、`go vet ./...`、`pnpm --dir web lint`、`pnpm --dir web test --run`、`make check` 和 `git diff --check` 均退出 0；源码检索确认不再存在 Security Header 实现或接线，SQLite/Key 运行文件扫描为空。Node.js 仍为 22.22.3，pnpm 命令继续出现目标 Node 24 engine 警告。

### 阶段 3 浏览器主验收修复

- 完成时间：2026-08-01T13:49:39+08:00
- 状态：成功
- 修复提交哈希：`10885c18806c752916a6eddebad6dbd6980d96bc`
- 失败原因与修复：主 Agent 使用单个全新 API 并行运行 desktop/mobile live 项目时，两个用例竞态调用一次性 Setup，先完成的项目关闭 Setup 后导致另一项目失败。现新增真实 `live-bootstrap` Playwright 依赖项目，只在 live 模式对隔离 API 完成一次 Setup；desktop/mobile 等待该项目成功后并行执行各自真实 Login、Session/CSRF 刷新恢复、API Token、Logout 和再次 Login。没有数据库重置接口、生产后门、假 API 或 LocalStorage 凭证。
- 验证摘要：对全新临时 data 和 `127.0.0.1:18084` 单 API 执行主验收原命令，bootstrap、desktop/mobile live 及 desktop/mobile mock 共 `5 passed`；数据库和日志无测试密码或完整 API Token，Master Key 为 `0600`，服务/Vite/数据及 WAL/SHM 均清理。`gofmt -w ./cmd ./internal`、`go test ./...`、`go vet ./...`、`pnpm --dir web lint`、`pnpm --dir web test --run`、默认非 live E2E、`make check` 和 `git diff --check` 均退出 0。Node.js 仍为 22.22.3，并出现目标 Node 24 engine 警告。

## 阶段 4：Provider Registry 和动态表单框架

- 状态：成功
- 开始时间：2026-08-01T13:53:15+08:00
- 完成时间：2026-08-01T14:10:30+08:00
- Git 实现提交哈希：`c4b6ce01273b99359f230a9a855d11c357ededb6`
- 验证摘要：阶段指定的 Go 格式化、完整测试、vet、前端 lint 和 Vitest 均通过；`make check`（含 race、格式、API 类型一致性和构建）、默认 desktop/mobile Playwright 及全新隔离数据库的真实 Session API 浏览器验收均通过。当时将 `5 passed` 直接记录为完整动态表单真实验收，但没有同时提供 Schema v1、真实 Provider Type 响应来源和数据库零 Channel 的完整证据，该描述不准确并由下方“阶段 4 主验收修复”更正。Secret/SQLite/阶段边界扫描无新增问题，`0001_initial.sql` 无差异。Node.js 22.22.3 产生预期的 Node 24 engine 警告。
- 关键决策：Registry 注册时拒绝重复 Type、重复 Field Key、非法 Schema/可见性引用及可能泄露默认值的 Secret 字段；六个真实 Provider 只提供完整 Definition，网络 `Send` 明确永久失败且不伪造成功，Fake 独立模拟成功、Context/超时、429、5xx 和永久失败；Secret URL 保留 `type=url` 语义并以 `secret/write_only` 控制拆分和前端遮蔽；创建页只读取认证后的 Provider Type API、内存渲染和校验，不存在 Channel 写请求。
- 偏差：首轮 Go 测试因 Generic Webhook `content_type` 字段构造参数错误退出 1；首轮 OpenAPI 生成因 YAML 缩进退出 1；首轮 lint 因 Vue 模板类型断言和 DOM 全局规则退出 1；首轮 DynamicForm Vitest 因断言前未等待响应式刷新退出 1。以上均修正并以相同或完整命令重跑通过。执行环境仍为 Node.js 22.22.3，未在目标 Node 24 验证。
- 未解决问题：实际远程仓库地址及占位 Go Module 替换值仍未知；真实 Provider Render/网络发送按阶段 6/9 保留为明确未实现；当前阶段没有 Channel Store/CRUD、Secret 持久化或测试任务入口。
- 下一阶段最小上下文：阶段 4 提供 `providers.Provider`/Definition/Form 契约、内存 Registry、后端受控校验与 `SplitConfig`、七个内置 Definition（含测试 Fake）、Session 保护的两个 Provider Type GET API，以及通用 DynamicForm/SecretInput/KeyValueEditor 和只读“新建通道”流程。阶段 5 可复用 Schema 校验和拆分基础实现 Channel 持久化与 Secret 更新语义，但不得绕过既有 Secret Manager、事务和审计边界。

### 阶段 4 主验收修复

- 完成时间：2026-08-01T14:17:53+08:00
- 状态：成功
- 修复提交哈希：`55d0a62348e77c4ab8c229af356ef6bd7f1008be`
- 验收问题与纠正：先前进度把 live E2E 的整体通过等同于完整 Provider 动态表单真实验收，证据不足。现由 desktop/mobile live 用例显式等待真实 `GET /api/admin/v1/provider-types` 的 200 响应并确认其中含 `telegram`/`schema_version=1`，随后选择 Telegram 并断言 Bot Token、Chat ID 和 Schema v1；全流程监听并断言未产生任何 `/api/admin/v1/channels` 写请求。
- 验证摘要：使用全新临时 data 和 `127.0.0.1:18086` 单 Go API 运行完整并行 live E2E，bootstrap、desktop/mobile live 及 desktop/mobile mock 共 `5 passed`；验收后通过一次性只读 modernc SQLite 查询确认 `channels=0`。服务关闭后 WAL/SHM 不存在，临时进程、数据和查询程序已清理。`gofmt -w ./cmd ./internal`、`go test ./...`、`go vet ./...`、`pnpm --dir web lint`、`pnpm --dir web test --run`、`make check` 和 `git diff --check` 均退出 0；Node.js 仍为 22.22.3，并出现目标 Node 24 engine 警告。
- 边界：仅增强真实浏览器测试，没有新增或调用 Channel 保存接口，没有修改产品代码、数据库迁移或阶段 5 功能。

## 阶段 5：Channel CRUD、Secret 更新语义和测试任务入口

- 状态：成功
- 开始时间：2026-08-01T14:21:54+08:00
- 完成时间：2026-08-01T14:41:42+08:00
- Git 实现提交哈希：`3b153a9ae84294a0da4c109e0241c48c872c1f92`
- 验证摘要：阶段 15.1 的 Go 格式化、完整测试、vet、前端 lint 与 Vitest 均退出 0；最终 `make check` 退出 0，包含 race、格式、API 类型一致性和生产构建；默认 desktop/mobile Playwright 为 2 passed/3 skipped；全新隔离 Go API 的 desktop/mobile live E2E 为 5 passed。真实浏览器各自完成 Fake Channel 创建、编辑、测试入队、启用、禁用和归档；隔离库确认 `channels=2`、`kind=test/status=pending` Delivery 为 2、`delivery_attempts=0`、审计值匹配为 0，LocalStorage 为空。
- 关键决策：Channel Service 统一执行 Provider Schema 默认值、公开配置/Secret 拆分、Provider Decode/Validate 和 Secret 三态合并；Secret Map 使用现有 AES-GCM Manager 与精确 Channel ID + Provider Type AAD。创建、更新、启停、归档、克隆、测试任务及审计均通过 SQLite 显式单事务；克隆以新 Channel AAD 重新加密并默认禁用；测试仅写系统 Message 和 pending/test Delivery，不调用 Render/Send。任何连接配置或 Secret 实际变化才递增 `config_version` 并重置 health、失败计数和 blocked 时间；Provider Type 不可修改。API/前端只返回静态 `********` mask 和 `is_set`，不回显 Secret。
- 偏差：新增集成测试首次发现 Channel 审计 INSERT 多一个 SQL 占位符并退出 1，修正后事务测试及完整测试通过；首次 `make check` 在新增 Vue 测试的 DOM 元素类型推断处退出 2，显式收窄为 `HTMLInputElement` 后完整重跑通过；真实服务首次后台启动命令超时且未启动进程，改用独立 session 启动后验收通过。执行环境仍为 Node.js 22.22.3，低于目标 Node 24，pnpm 全程有 engine 警告，未视为 Node 24 验证。
- 未解决问题：实际远程仓库地址与占位 Go Module 替换值仍未知；Node.js 24 LTS 环境验证尚未执行。阶段 5 不包含模板、路由/Ingest、Scheduler/Worker/Retry/Dead、真实 Provider 网络发送或 Security Headers；`0001_initial.sql` 未修改。
- 下一阶段最小上下文：阶段 5 已提供可安全创建多个实例的 Channel Store/Service/DTO、完整管理 API/OpenAPI、加密 Secret 更新语义、生命周期/健康/版本、审计及 pending 测试任务入口和管理页面。阶段 6 只应实现模板 CRUD、编译、Preview 与默认模板，并复用现有 Provider Render 契约和 Channel Provider Type；不得消费 pending Delivery、启动 Worker、实现路由/Ingest 或真实网络发送。

## 阶段 6：模板编译、预览和默认模板

- 状态：成功
- 开始时间：2026-08-01T14:44:00+08:00
- 完成时间：2026-08-01T15:09:07+08:00
- Git 实现提交哈希：`85e9a18af3b39ccdf1267297d303889ec7dc43da`
- 验证摘要：阶段 15.1 的 Go 格式化、完整测试、vet、前端 lint 与 Vitest 均退出 0；最终 `make check` 退出 0，包含 race、格式、API 类型一致性和生产构建；默认 desktop/mobile Playwright 为 2 passed/3 skipped；全新隔离 API 的 desktop/mobile live E2E 为 5 passed。真实浏览器各自克隆 Generic JSON 内置模板、编辑草稿、通过真实 Preview 得到 metadata `api-01` 并保存为 v2；隔离库确认模板总数 13、内置 11、可编辑 v2 模板 2、`delivery_attempts=0`、审计 Payload 命中 0，LocalStorage 为空，Master Key 为 `0600`。
- 关键决策：只开放文档 15 个模板函数，metadata 使用执行时闭包解析最大 8 层简单点路径；编译缓存以模板 ID、版本及草稿 Hash 隔离并用 RWMutex 保护，HTML 格式使用 `html/template`，其他使用 `text/template`。11 个默认模板使用稳定 ID 和 `INSERT OR IGNORE` 幂等种子；内置模板只能克隆，普通模板实际变化才通过版本条件写入 `version+1`。Preview 先经统一安全引擎，再由 Fake 或 Generic JSON Provider 真实 Render；其他 Provider 明确返回阶段 6 不可用。输出同时受 1 MiB 硬上限和 Provider 字节上限约束，JSON/Post/Card 保存及预览均校验完整 JSON。
- 偏差：首轮 Go 测试因 Generic Render 补丁未完整落地出现未使用 import，修复后通过；首轮前端 lint 因计时器全局和测试未使用参数失败，修复后通过；首次 `make check` 因新增前端文件未执行 Prettier 退出 2，格式化后完整重跑通过；首次 live E2E 因并行项目共享库时宽泛定位器同时匹配内置模板和另一项目克隆而 1 failed/4 passed，收紧到“内置”状态行并在全新库重跑 5 passed。执行环境仍为 Node.js 22.22.3，低于目标 Node 24，未视为 Node 24 验证。
- 未解决问题：实际远程仓库地址及占位 Go Module 替换值仍未知；Node.js 24 LTS 环境验证尚未执行。SMTP、Telegram、钉钉、飞书、WeCom Provider Render 在本阶段明确不可用，等待其对应实现阶段；没有网络 Send。阶段 5 pending Delivery 未消费，`0001_initial.sql` 未修改。
- 下一阶段最小上下文：阶段 6 提供并发安全模板引擎、TemplateMessage/DigestContext、11 个稳定内置模板、Template Store/Service/API/UI、版本冲突保护、Fake/Generic JSON Render 和无网络 Preview。阶段 7 可引用已启用且未归档的 Channel/Template 实现 Route CRUD、受控 Matcher 和 IngestWriter，但不得修改已发布迁移、消费 Delivery、实现 Worker/Send 或 Digest Flusher。

### 阶段 6 主验收修复

- 状态：成功
- 完成时间：2026-08-01T15:20:15+08:00
- 修复提交哈希：`807718aaf0fd5335b50772d574cb234d8a953ac4`
- 验收问题与修复：主 Agent 发现模板 `localTime` 错误依赖进程全局 `time.Local`，且 Digest 默认模板没有显示 `StoredCount`。现由 CLI 将已通过配置校验的 `APP_TIMEZONE` IANA Location 显式传入 App/Engine，`localTime` 使用该固定 Location；Digest 默认正文明确显示 Total、Samples、Omitted，对应 `TotalCount`、`StoredCount`、`DroppedCount`，稳定 ID 保持 `builtin.digest.summary`。
- 验证摘要：阶段五条通用命令、`go test -race ./...`、`make check`、迁移零差异和 `git diff --check` 均退出 0；新增测试证明 UTC 时间在 `Asia/Shanghai` 下渲染为 `+08:00`，`APP_TIMEZONE` 覆盖及无效 IANA 时区拒绝有效，Digest 三类计数均出现。全新隔离 API 使用 `APP_TIMEZONE=Asia/Shanghai` 的 desktop/mobile live E2E 为 `5 passed`，真实 Preview 同时显示 `api-01` 和 `08:00 +08:00`。
- 种子语义与边界：`INSERT OR IGNORE` 仍不覆盖既有数据库中的内置模板；阶段 6 尚未发布，本次验收使用全新测试库取得修正后的 Digest 默认正文，不增加后续迁移。未修改 `0001_initial.sql`，未实现阶段 7 Route/Ingest 或任何 Worker/Send/Flusher。

### 阶段 6 主验收清理纠正

- 状态：已纠正
- 事实纠正：此前“验收后无残留进程”的报告不准确。主 Agent 发现 PID 157284 仍运行 `/tmp/go-build.../notifyd serve --bind 127.0.0.1:18088 --data-dir /tmp/opencode/notifyrelay-stage6-acceptance/data`；原流程终止了 `go run` 控制进程，但未正确识别其仍存活的编译子进程。
- 影响与处置：残留进程占用 18088 并持有已初始化数据库，导致主 Agent 首次 E2E 连接旧实例后 bootstrap 超时。主 Agent 已对 PID 157284 执行 SIGTERM 并删除该隔离目录，随后改用新端口 18089，设置 `CI=1` 强制启动新 Vite，在新隔离环境中真实 E2E `5 passed`，并确认自身进程和数据清理完成。
- 边界：本项仅纠正验收与清理记录，不涉及源码、迁移或阶段 7 实现。

## 阶段 7：路由、IngestWriter、幂等和接入 API

- 状态：成功
- 时间：2026-08-01T15:24:00+08:00 至 2026-08-01T16:13:26+08:00
- Git 实现提交哈希：`5ae11cdafeea3b45da8e49300a78b5a3091b686f`
- 完成项：受控 Rule Compiler/Matcher（all/any/none、Metadata、glob、RE2）和 `atomic.Pointer` 完整快照；Route CRUD、排序、test-match、事务提交后 reload；Token allowlist/default route key/reject-if-no-route/rate/burst/scope 依赖和完整管理页面；严格 MessageInput 规范化、请求 Hash、Token 内存限流、8192 有界 IngestWriter、5ms/200 聚合、500 条独立原子事务、关闭 flush；immediate 无密钥 Payload 快照/hash/version；Digest Bucket/item/count/drop 和 Message 关联；单条/批量/Token 自有状态 API；Queue/DB/磁盘保护；真实 `notifyload`。
- 验证摘要：阶段 15.1 五条命令、`go test -race ./internal/...`、最终 `make check`、`make build`、默认 Playwright（2 passed/3 skipped）、全新隔离真实 desktop/mobile Playwright（5 passed）、API 接入预检和最终 60 秒负载均退出 0。真实 API 预检创建 Fake Channel、Template、immediate/digest Route 和 direct allowlist Token，503 条消息全部提交并查询，幂等冲突为 409。最终计时负载 `accepted=17998 verified=17998 errors=0 verify_errors=0 duration=1m0.038s rate=299.8`；数据库精确为 `messages=18501 deliveries=18500 attempts=0 digest_buckets=1 digest_links=1 migrations=2`；日志无 `database is locked`、`SQLITE_BUSY`、ERROR、422、429、500 或 503。
- 关键决策：预计算在事务外完成，内部批次用单事务和 Command Savepoint 隔离调用方业务失败；公共 500 请求始终是单 Command/单事务。幂等 Hash 排除幂等键并保留“未提供 scheduled_at”的语义，避免重试时间改变 Hash。路由/Channel/Template 修改提交后 reload 完整不可变快照；已有 Digest 历史的 Target 配置变化生成新 Target ID，旧 Target 禁用保留。新增 `0002_message_digest_targets.sql` 记录所有聚合消息与桶关系，即使样本超限也能正确查询状态和幂等结果；`0001_initial.sql` 未修改。直接 Channel 使用首个启用、未归档且 Provider 匹配的默认/用户模板，禁用 Channel 可积压，归档 Channel 被拒绝。
- 偏差：权威性能示例首次按默认 bind 启动时，全新库 Setup 返回 403；原因是既有默认 `0.0.0.0:8080` 与阶段 3“非 loopback 必须配置 APP_SETUP_TOKEN”约束冲突，计时负载未开始。清理后仅增加 `--bind 127.0.0.1:8080`，完整重跑 60 秒。一次并行运行 ESLint 与 Playwright 时，Playwright 清理 `web/test-results` 导致 ESLint `ENOENT` 退出 2；任务结束后独立重跑及最终 `make check` 均退出 0。执行环境仍是 Node.js 22.22.3，低于目标 Node 24，pnpm 有 engine 警告。
- 未解决问题：实际远程仓库地址和占位 Go Module 仍未知；未在 Node 24 验证。真实 Provider Render 仍仅 Fake/Generic JSON 可用；其他 Provider 的阶段 6 限制不变。阶段 7 只创建 pending Delivery/open Digest Bucket，不消费任务，不执行 Provider Send，不关闭摘要桶。
- 下一阶段最小上下文：阶段 8 可从 `deliveries` 的 pending/test 数据、已快照的 `rendered_payload_json/template_version/payload_hash`、当前 Channel 配置和既有 Provider Fake 契约实现 Queue Manager、Scheduler、Claim/Lease、Worker、Retry/Dead/Reconciler；必须保持 Claim 短事务、网络调用在事务外、租约 Token 条件更新，并继续让禁用 Channel 只领取 test。不要在阶段 8 实现真实 Provider 网络协议（阶段 9）或 Digest Flusher（阶段 10）。

### 阶段 7 主验收修复

- 状态：成功
- 完成时间：2026-08-01T16:24:45+08:00
- 修复提交哈希：`daab287f9725638a9adc7edf85814a8a732f37a0`
- 主验收失败：幂等 Hash 只覆盖规范化 MessageInput，没有覆盖请求级 `also_apply_routes`。同 Token/Key/Body 的 direct 请求从 false 切换为 true 时会改变路由语义，却错误复用原 Message。
- 修复内容：新增 `NormalizeRequest`，将规范化 `also_apply_routes=true` 作为 canonical JSON 的请求语义参与 SHA-256；默认 false 使用 `omitempty`，保持既有默认请求 Hash 字节结果稳定。Header/JSON 幂等键继续不参与 Hash，未提供 `scheduled_at` 仍不受重试时间影响。Writer 使用 Command Options 计算 Hash；`notifyload` 真实预检增加 direct 同选项去重和切换选项 409。
- 验证摘要：`gofmt -w ./cmd ./internal`、`go test ./...`、`go vet ./...`、`pnpm --dir web lint`、`pnpm --dir web test --run`、`go test -race ./internal/...`、`make check`、`make build` 均退出 0。Writer 集成测试确认同选项 deduplicated、切换选项冲突且仍为 1 Message/1 Delivery/0 Digest；真实 Public Handler 测试确认 direct-only 202、同选项 202 deduplicated、切换后 409，并以 burst=1000 真实提交 atomic 500 条，返回 500 items 且数据库 500 Message。全新隔离真实 API 预检为 503/503，日志有预期两个 409（Body 变化、选项变化），随后短负载 20/20，无 SQLite lock/BUSY/ERROR。
- 边界：没有修改 `0001_initial.sql` 或其他迁移，没有实现 Scheduler/Worker/Claim/Retry/Dead/Reconciler、Provider Send 或 Digest Flusher，仍只属于阶段 7。

## 阶段 8：SQLite 队列、Worker、租约、重试和死信

- 状态：成功
- 时间：2026-08-01T16:25:00+08:00 至 2026-08-01T17:01:17+08:00
- Git 实现提交哈希：`d0e21087a47bd972553770cbf40ea7de4733fa65`
- 完成项：未归档 Channel Runtime/调度器、令牌桶限流和并发槽位；短事务批量 Claim + RETURNING + running Attempt；事务外 Secret 解密、Provider Decode/Validate/Send；60-180 秒租约；lease token 条件完成；成功、retry、永久 dead、过期 cancelled；文档 backoff 与可注入 jitter、429 Retry-After；启动立即及每 30 秒租约恢复；连续可重试失败熔断和持久化 blocked/health；Message 状态汇总；Delivery/Attempt/Dead API、cancel/retry-now/replay/最多 100 条批量操作与审计；轮询管理 UI；禁用 Fake Channel 测试任务全链路消费；readiness、热更新和先停 Claim 后等 Worker 的关闭顺序。
- 验证摘要：阶段五条命令、`go test -race ./internal/...`、`make check`、`make build`、默认 Playwright 和最终全新隔离 desktop/mobile live E2E 均退出 0；live 为 `5 passed`，每个 viewport 观察 success、retry、3 次 Attempt 后 dead、详情时间线、配置修复后 replay 新 Delivery 成功及启停归档。隔离库抽查为 `deliveries=6 succeeded=4 dead=2 replays=2 attempts=10 running=0 queue_audits=2 secret_matches=0`；最终 rebuilt 日志无 ERROR、context canceled、SQLite lock/BUSY 或凭证命中，Master Key `0600`，停止后无 WAL/SHM、notifyd/Vite 残留。
- 关键故障测试：100 个并发 Claim 仅一个成功；旧 lease token 完成影响 0 行；Claim 后未完成由恢复标记 Attempt abandoned 并 retry/最终 dead；processing 期间消息过期恢复为 cancelled；网络 Send 阻塞时其他 SQLite 写事务立即完成；禁用 Channel 只领 test；429 持久化 Retry-After blocked；401 直接 dead、health=error；5 个并发 retryable 失败确定性打开 30 秒熔断；retry-now、cancel、replay 保留原 dead 和 Message 汇总均通过 race。
- 技术决策：既有 `0001_initial.sql` 已包含全部阶段字段且保持零差异，`0002` 也未修改，无需新增迁移。Channel 热更新取消并等待旧 Scheduler 后启动新 Runtime，已 processing Worker 保留领取时配置对象；Payload 始终使用入队快照，连接 Config/Secret 使用领取时当前 Channel 快照。每通道仅串行化结果分类和完成短事务，Provider 网络仍按配置并发，防止并发完成反序覆盖健康计数。
- 偏差与风险：前两轮 live E2E 分别因“结果”下拉模糊定位和必填标记 exact 定位错误失败，均未形成后端失败结论；改为 label 内 select 定位并在全新数据库重跑两次最终 `5 passed`。环境 Node.js 22.22.3 低于目标 Node 24，pnpm 有 engine 警告，未视为 Node 24 验证；实际远程地址和占位 Go Module 仍未知。
- 边界：仅 Fake Provider 具备真实 Send；Generic/Telegram/钉钉/飞书/WeCom/SMTP 网络协议仍明确不可用。没有领取或 flush open digest bucket，没有实现 Digest Flusher、SSE 或阶段 9+ 功能。

### 阶段 8 主验收修复

- 状态：成功
- 完成时间：2026-08-01T17:13:58+08:00
- 主验收问题：`dead-letters/cancel-batch` 复用了允许 pending/retry/processing/dead 的单任务取消函数，导致死信批量 API 可取消非 dead Delivery；旧 Worker 又会在 lease 条件完成返回 0 行前修改 Runtime 的失败、熔断层级和成功持久化节流状态，污染后续有效任务。
- 修复内容：Queue Store 的 dead batch 在同一写事务中先校验全部 ID 存在且当前为 dead，全部通过后才执行 replay/cancel，任一 pending 等非 dead 返回 conflict、任一不存在返回 not found，事务无状态/审计/重放残留；单 Delivery cancel 范围不变。Runtime 在每通道 completion 串行区复制健康候选，只把候选传给 Store，且仅在 `Complete(updated=true)` 后提交内存状态，false/error 完全丢弃候选；熔断 block 计算改为无副作用候选函数。
- 验证摘要：阶段五条命令、`go test -race ./internal/...`、`make check`、`make build`、默认 Playwright、全新隔离 live desktop/mobile E2E 和 `git diff --check` 均退出 0；live 为 `5 passed`，日志无 ERROR、SQLite lock/BUSY 或凭证，停止后无 WAL/SHM 和进程。新增 Queue/Store race 定向测试连续 10 次通过。
- 回归证据：Store 测试确认 dead+pending 返回 conflict、dead+missing 返回 not found，原 dead/pending 状态不变且 queue audit 为 0；Manager 测试通过阻塞 Provider、管理员取消 processing 和观察 `Complete(false)`，证明 stale retryable failure 后 4 个有效失败仍为 failures=4/blocked=false，stale success 前 2 个有效失败加后续 1 个仍为 failures=3/blocked=false。未暴露生产调试 API。
- 边界：仅修改 Queue/SQLite Store 及测试；API 既有 ErrConflict/ErrNotFound 到 409/404 映射可直接复用。未修改迁移、Provider 网络实现、Digest Bucket/Flusher 或其他阶段 9+ 内容。
- 修复提交哈希：`74c63b701ab4af5ce5edb390a91f7caf778fe0ff`

### 阶段 8 Scheduler 限流主验收修复

- 状态：成功
- 完成时间：2026-08-01T17:25:30+08:00
- 主验收问题：Scheduler 在 Claim 前从 token bucket 扣除最多 `capacity` 个 token，但空 Claim、部分 Claim 和 Claim error 都不归还未实际使用的额度；空闲轮询会耗尽 burst，使低速通道的新任务无意义等待完整补充周期。
- 修复内容：保留 Claim 前 token 预留以确保数据库领取不超过限流；Claim 成功后在 Runtime 锁内归还 `allowed-len(items)`，Claim error 归还全部 `allowed`，`tokenBucket.refund` 始终封顶 burst。max concurrency、Claim 上限、热更新和关闭流程不变。
- 确定性测试：使用不推进的固定 Clock 和 `.25/s` 低速通道，证明 burst=1 空闲完成 3 次数据库轮询后插入任务仍在 500ms 内成功；burst=3 首次 `limit=3` 只领取 1 条后，两个后续任务在下一次 Claim 中一次领取 2 条；注入首次 Claim error 后唯一 token 也能在下一轮立即复用。没有等待 4 秒补充周期，定向 race 连续 10 次通过。
- 验证摘要：阶段五条命令、`go test -race ./internal/...`、`make check`、`make build`、默认 Playwright、全新隔离 live desktop/mobile E2E 和 `git diff --check` 均退出 0；live 为 `5 passed`，日志无 ERROR、SQLite lock/BUSY 或凭证，停止后无 WAL/SHM 和进程。
- 边界：仅修改 Queue Scheduler/token bucket 和 Manager 集成测试；未修改 Store/API/迁移、真实 Provider 网络协议、Digest Flusher 或其他阶段 9+ 内容。
- 修复提交哈希：`984fe07f57e79dcc41cfbfc39cf5af7ff61e5275`

## 阶段 9A：Generic Webhook 和 Telegram

- 状态：成功
- 时间：2026-08-01T17:26:00+08:00 至 2026-08-01T17:52:44+08:00
- Git 实现提交哈希：`13180c1219bd05326e018f5779a2412307999240`
- 完成项：Generic Webhook POST/PUT/PATCH、Secret Header/Auth、入队前 Body Template、HMAC-SHA256、受控成功状态/simple JSON path、429/4xx/5xx 分类、Retry-After 秒数/HTTP date；默认不跟 Redirect、启用最多 3 次、跨 origin 清除认证与全部 Secret Header；公网 SSRF 策略、DNS 全结果与实际 Dial IP 双重校验、共享连接池和显式超时/64 KiB 响应上限。Telegram 入队前 HTML/MarkdownV2/text Render、UTF-8 安全 4096 字符 truncate/reject、URL 保留、thread/silent/protect、Bot Token 安全 path 构造、`ok=false`/message_id/业务码、JSON 优先的 429 Retry-After、稳定错误码及安全响应片段。Provider Registry 已替换两个占位实现，其他真实 Provider 保持未实现。
- 测试摘要：阶段五条通用命令、`go test -race ./internal/...`、最终 `make check`、`make build`、默认 Playwright 和全新隔离 live Playwright 均退出 0；live 为 `5 passed`，只验证真实管理定义和 Fake 回归。httptest 覆盖 HMAC、Body/Header/Auth、成功条件、429 秒数/日期、408/425/4xx/5xx、跨 origin 泄密、重定向循环/上限、SSRF 多 IP/loopback/metadata、timeout、malformed JSON、64 KiB、Telegram Token path、`ok=false`、业务 429 和长度策略。真实 Queue Manager + 加密 Secret 对 Generic/Telegram 各自覆盖 pending 到 succeeded/retry/dead，Attempt/日志无 URL/Token/测试 Secret。
- 关键决策：`RenderInput` 仅增加公开 Channel Config，路由快照不持有 Secret；Generic 最终 Body 和 Telegram text/parse_mode/oversize 在入队前形成 Payload snapshot，`Send` 不重渲染，连接与认证仍使用 Worker 领取时当前配置。出站 Transport 不使用环境 Proxy，生产 Registry 严格拒绝私网；测试构造器显式允许 httptest loopback。网络错误全部转换为不含 URL 的稳定错误，ResponseExcerpt 脱敏后再次执行 2048 字节 UTF-8 安全截断。
- 验收环境：隔离 live 库为 `channels=2 deliveries=6 attempts=10 generic_or_telegram=0`，符合真实 Provider 不走外网的边界；Master Key `0600`，日志无 ERROR，服务完整优雅关闭，无 WAL/SHM、DB/Key 或进程残留。`0001_initial.sql`、`0002_message_digest_targets.sql` 零差异。
- 偏差与限制：Node.js 22.22.3 低于目标 Node 24，pnpm 仅产生已知 engine 警告，未视为 Node 24 验证；实际远程地址和占位 Go Module 仍未知。私网 Webhook 的底层策略开关已具备，但当前没有系统设置管理面，生产 Registry 保持严格拒绝；Generic 不经代理。Telegram `getMe` 没有独立直连入口，既有 Channel 测试语义仍是入队后 `sendMessage`。
- 阶段边界：未实现 DingTalk、Feishu、WeCom、SMTP、Digest、管理端完整版或阶段 13 Security Headers；未新增或修改迁移；未创建或启动下一阶段 Agent。
- 下一阶段最小上下文：9B 可复用 `internal/providers/outbound` 的 SSRF/Dial/Redirect/Retry-After/截断脱敏基础和现有 Registry/Queue 契约实现 DingTalk、Feishu、WeCom；不得在 Provider 内重试，不得让 Webhook URL/签名 Secret 进入错误、日志或 Attempt。Telegram/Generic Payload 已在入队前完成协议 Render，Queue 继续只使用快照发送。

### 阶段 9A 主验收修复

- 状态：成功
- 完成时间：2026-08-01T18:03:52+08:00
- 主验收问题：`APP_ALLOW_PRIVATE_WEBHOOK_TARGETS` 未进入 Config/CLI/App/Registry，生产 Generic 永远使用严格策略；`Policy.AllowPrivate` 又在底层无条件允许全部地址，错误放行 unspecified、multicast、link-local metadata、云 metadata 和危险保留地址。
- 修复内容：Config 新增默认 false 的 `AllowPrivateWebhookTargets`，严格接受环境值 `true`/`false`，新增 `--allow-private-webhook-targets` 布尔 Flag 并保持 default→env→flag 优先级，合法 Flag 可覆盖环境值；CLI 经 App 和 `RegistryOptions` 只把开关传给 Generic Webhook，Telegram 继续使用严格 Policy。Policy 无论开关都拒绝 invalid、unspecified、multicast、link-local、CGNAT、协议/文档/基准保留段以及 AWS/Azure/Alibaba metadata；开启时仅额外允许 loopback、RFC1918 和 IPv6 ULA。DNS 任一危险答案整体拒绝，DialContext 二次校验保持不变。
- 测试与验证：Config 默认、env/flag 双向覆盖、非法大写 bool 及合法 Flag 覆盖非法 env；Policy 双模式地址表、开启私网后的 metadata 混合 DNS；App 真实 Registry + httptest 证明默认 Generic 拒绝 loopback、显式开启成功发送，同时 Telegram 仍拒绝同一 loopback API Base。阶段五条命令、`go test -race ./internal/...`、修复相关定向 race、`make check`、`make build`、`git diff --check` 和迁移零差异检查均退出 0；Node 22.22.3 仍只有目标 Node 24 engine 警告。
- 安全与边界：URL 仍只存在于加密 Channel Secret 和请求构造，不进入日志/错误/Attempt；未修改迁移，未实现 9B/9C 或启动下一阶段 Agent。仓库无 DB/Key/WAL/SHM 和 NotifyRelay 进程；发现的 `/root/go-img` Vite 属于其他工作区，未操作。
- 修复提交哈希：`16d90d97c6e185cf4961b628d173041cdf0fb807`

## 阶段 9B：钉钉、飞书和企业微信机器人

- 状态：成功
- 时间：2026-08-01T18:04:00+08:00 至 2026-08-01T18:25:02+08:00
- Git 实现提交哈希：`da913e0a7cd29e0578cba82484d858488f99aab9`
- 完成项：钉钉 Webhook text/markdown、毫秒 timestamp + HMAC-SHA256/Base64/query sign、原 query 保留、atMobiles/atUserIds/isAtAll；飞书 text/post/interactive、秒 timestamp + 空消息 HMAC、受控 zh_cn/en_us locale、Post 段落与 Card v1/v2/template JSON object 入队前校验；企业微信 text/markdown/markdown_v2、仅 text 发送 mentioned_list/mentioned_mobile_list。三者均实现 HTTP + errcode/code/StatusCode 双层判断、稳定 ProviderCode、限流 RetryAfter、网络/超时/5xx retry 和凭证/参数永久失败，Provider 内不重试。
- 安全与快照：三类 Webhook 复用 outbound DNS/Dial 双重校验、危险地址拒绝、64 KiB 响应上限和默认禁用 Redirect；`APP_ALLOW_PRIVATE_WEBHOOK_TARGETS` 一致放行 Generic/钉钉/飞书/企微的 loopback/RFC1918/ULA，Telegram 继续严格。响应摘要自动脱敏完整 URL、origin、query credential、签名密钥和生成签名。Render 生成最终协议快照，Send 只校验快照、添加发送时签名并单次请求。
- 长度与官方能力决策：企业微信按官方 text 2048 bytes、markdown/markdown_v2 4096 bytes UTF-8 安全截断/拒绝，markdown_v2 不发送官方不支持的 Mention；飞书按当前自定义机器人完整请求 20 KiB 限制，text 对最终 JSON 编码精确截断，Post/Card 因任意结构不可安全裁剪而超限拒绝；钉钉内容采用 20000 bytes 保守上限。截断保留首个关键 URL。当前官方确认企微仍支持 markdown_v2，因此未从 Schema 移除；飞书 locale 从任意正则值收敛为官方 zh_cn/en_us，SupportedFormats 修正为 post/card/markdown_v2 实际能力。
- 测试摘要：全部网络测试使用 `httptest.Server`；协议测试覆盖精确签名、query 编码/保留、全部 payload、非法/尾随/空 Card/Post、UTF-8/URL 截断、HTTP 401/403/429/5xx、HTTP 200 业务失败、旧飞书 HTTP 400 限流、缺失业务码、RetryAfter、超时和响应凭证回显脱敏。真实 Queue Manager + 加密 Secret 对三 Provider 各覆盖 success/retry/dead，pending lifecycle 每例只调用 Provider 一次，Attempt/日志无 URL、token、sign secret。
- 验证摘要：`gofmt -w ./cmd ./internal`、`go test ./...`、`go vet ./...`、`pnpm --dir web lint`、`pnpm --dir web test --run`、`go test -race ./internal/...`、`make check`、`make build`、默认 Playwright 均退出 0；全新隔离真实 API desktop/mobile live Playwright 为 `5 passed`，仅回归管理定义和 Fake 流程，没有平台外网。`0001_initial.sql`、`0002_message_digest_targets.sql` 零差异。
- 偏差与处置：权威文件实际存在 6.4-6.7，没有 6.8 标题；按文末“以平台最新官方文档为准”要求核对三家当前官方文档并记录上述能力。首次 live 清理因 shell 后台优先级只终止父 shell，遗留 PID 367429；发现后对该明确进程发送 SIGTERM，复查无 stage9B notifyd/Vite、临时目录、DB/Key/WAL/SHM。Node.js 22.22.3 低于目标 Node 24，pnpm 只有既有 engine 警告，未视为 Node 24 验证。
- 阶段边界：未实现 SMTP、Digest、完整版管理/SSE 或 Security Headers；未修改迁移；未创建或启动下一阶段 Agent。
- 下一阶段最小上下文：9C 只能实现 SMTP，可复用现有 Provider/Queue/Render 快照和错误分类契约；9B 三类机器人已由 Registry 真实接线，Channel test 会在入队前生成协议快照。不要修改 0001/0002，不要把 Digest 或其他阶段混入 9C。

### 阶段 9B 主验收修复

- 状态：成功
- 完成时间：2026-08-01T18:36:02+08:00
- 主验收问题：钉钉、飞书和企业微信在 HTTP 分类前强制解析业务 JSON，导致非 2xx 的空/HTML/malformed Body 遮蔽 429/401/403/5xx，丢失稳定 HTTP ProviderCode 和 RetryAfter；飞书 Render 允许 unsigned Payload 占满 20 KiB，Send 添加 timestamp/sign 后会永久失败为 PAYLOAD_TOO_LARGE。
- 修复内容：三 Provider 对非 2xx 先以 HTTP 状态独立分类，同时尽力解析可识别的平台限流业务码作为补充；malformed/缺业务字段不再遮蔽 408/425/429/5xx retry、401/403 permanent，429 继续读取各平台 Retry-After/x-ogw-ratelimit-reset。只有 2xx 强制要求业务 JSON，malformed/缺业务码统一为可重试 MALFORMED_RESPONSE，HTTP 200 业务失败仍不成功。非 2xx 响应超限也保持 HTTP 分类，安全 ResponseExcerpt 不变。
- 飞书边界：Render 无条件为可选签名预留最坏 88 bytes，即 int64 秒 timestamp 19 bytes、HMAC-SHA256 Base64 sign 44 bytes及两个 JSON 字段固定开销；text 按 `20480-88` 的最终 JSON 编码精确截断，post/card 在入队前按同一有效上限拒绝，Send 保留最终 20 KiB 防御检查。签名算法和字段位置未改。
- 测试与验证：三家表驱动 httptest 新增 429 malformed + RetryAfter/reset、401 malformed、503 空 Body，并保留 HTTP 200 业务失败/缺业务码断言；飞书临界 text 证明 unsigned 快照不超过安全上限、加签后请求大于安全上限但不超过 20 KiB且真实成功，合法 structured Payload 落在 88-byte 预留区时 Render 拒绝。阶段五条命令、`go test -race ./internal/...`、`make check`、`make build`、`git diff --check` 和迁移零差异均退出 0；App/Queue 全量测试继续证明私网开关应用三机器人而 Telegram 严格、Provider 单次调用与 Secret 安全。
- 边界与环境：仅修改三个机器人 Provider 及测试；未修改协议签名、outbound 私网策略、迁移，未实现 SMTP/Digest。Node.js 22.22.3 仍低于目标 Node 24，pnpm 只有既有 engine 警告。无验收服务或运行文件产生。
- 修复提交哈希：`ef4e3a8dad660a9226e31908ca775b1f1ae3da11`

## 阶段 9C：SMTP

- 状态：成功
- 时间：2026-08-01T18:37:00+08:00 至 2026-08-01T19:01:13+08:00
- Git 实现提交哈希：`a12831b4f9204cf9ac6d3f6cf3234b8689eae249`
- 完成项：SMTP TLS、STARTTLS、plain 无认证，TLS 1.2+ 证书链/hostname 校验，AUTH PLAIN/LOGIN，To/Cc/Bcc/Reply-To、subject prefix、RFC 2047 Unicode Header、quoted-printable body、text/plain 与 multipart/alternative。地址以 `net/mail` 严格单邮箱解析并拒绝 display name、CR/LF/NUL、空项和跨列表重复；Bcc 只进入去重 envelope，不进入 MIME Header。Render 在入队前固定 subject/text/可选 HTML、Date、Message-ID 和 boundary，Send 不重渲染且单次会话无内部重试。
- TLS/错误决策：STARTTLS 必须由 EHLO 广告，升级后重新 EHLO，失败绝不降级；plain 配置凭证在 Validate 和 Send 双层拒绝。SMTP MAIL/RCPT/DATA/final-dot 的 4xx 可重试、5xx 永久，AUTH 拒绝永久；DNS/connect/EOF/timeout/TLS 使用稳定安全 ProviderCode。DATA 获得最终 250 后服务器已接收责任，QUIT 错误不反转成功，避免重试重复邮件；任一 RCPT 失败先尽力 RSET 且不发送 DATA。
- 本地 SMTP 验证：真实 TCP fixture 覆盖 STARTTLS 成功及测试 CA 注入、direct TLS、plain 无认证、TLS 不受信、缺 STARTTLS、AUTH PLAIN/LOGIN 成功与失败、Context timeout、MAIL/RCPT/DATA/final-dot 450/550、QUIT 拒绝、Unicode MIME、To/Cc/Reply-To 和 Bcc envelope。捕获邮件经 `net/mail`/`mime/multipart` 反解析确认 CRLF、charset、CTE、boundary 和 text→HTML 顺序；相同 Render payload 连续发送保持 Message-ID/Date。Queue + 加密 password 对 success/retry/dead 每例 SMTP 会话精确 1 次，Attempt/日志/公开 DB 字段无密码。
- 验证摘要：阶段五条命令、`go test -race ./...`、SMTP/Queue 定向 race、`make check`、`make build`、默认 Playwright、`git diff --check` 和迁移零差异均退出 0。两次全新隔离 live desktop/mobile 管理回归均为 `5 passed`，只覆盖既有管理/Fake 流程且不访问外网 SMTP；最终有效扫描确认日志无 ERROR/SQLite lock、DB/日志无测试密码、Master Key `0600`、无 WAL/SHM 或 NotifyRelay/Vite 残留。
- 权威与偏差：权威实际 SMTP 位于 6.3，6.7 为 Generic Webhook且无 6.8 标题；同时复核 RFC 3207/7817、5321、5322、2046。未采用 9F 推荐的 go-mail/Mailpit，按阶段提示允许路径使用标准库 `net/textproto` 封装和本地真实协议 fixture，以获得 LOGIN、逐阶段状态码和 Context 控制；仅新增轻量 `golang.org/x/net/html` 生成 HTML 的文本替代。首次 live 清理扫描调用环境不存在的 `rg`，否定条件后目录已删除，该次扫描作废；随后全新目录完整重跑 `5 passed` 并用可用二进制扫描取得上述有效证据。Node.js 22.22.3 仍低于目标 Node 24，pnpm 只有既有 engine 警告。
- 阶段边界：未修改 `0001_initial.sql`、`0002_message_digest_targets.sql`，未实现 Digest、完整管理端、SSE 或 Security Headers，未创建下一阶段 Agent。
- 阶段 10 最小交接：阶段 10 可复用现有 Template/Render 快照与 Queue Delivery 契约生成摘要 Delivery；SMTP 摘要必须仍在入队时生成固定 MIME 语义 payload，Worker 只读取当前连接配置发送。不要在 Digest Flusher 中重模板渲染、生成新 Message-ID/Date，或改动本阶段 SMTP TLS/认证/错误分类。

### 阶段 9C 主验收修复

- 状态：成功
- 完成时间：2026-08-01T19:09:17+08:00
- 主验收问题：AUTH 的所有 SMTP 回复在 `protocolFailure` 后被无条件覆盖为永久 `AUTH_FAILED`，使 454/421 等临时失败错误 dead；Render 只限制模板原始 Body，未限制 CRLF 标准化、非 HTML 模板 `html.EscapeString` 及 text+HTML 最终 JSON snapshot 的膨胀，超限数据可到 Send 才变成 `PAYLOAD_INVALID`。
- 修复内容：新增统一 `authFailure`，Context cancel/timeout 优先，AUTH 4xx 返回稳定 `AUTH_TEMPORARY` 且 retry，5xx 返回 `AUTH_FAILED` 且 permanent，非状态 I/O 保留 `SMTP_AUTH_IO_ERROR` retry；PLAIN 和 LOGIN 三个 challenge 均走同一分类且不保存服务器响应文本。Render 在生成最终 text/HTML 后分别执行 1 MiB 字节检查，再对最终持久化 JSON snapshot 执行 1 MiB 检查，均在入队前返回明确 `PAYLOAD_TOO_LARGE`；Send 的 part 与 snapshot 防御校验保留。
- 测试与验证：本地 TLS/STARTTLS SMTP fixture 对 PLAIN initial、LOGIN initial/username/password 各自覆盖 454 retry 和 535 permanent，并故意在响应回显 Base64 credential，SendResult 无 username/password/编码值；独立断言 cancel/deadline 优先。大量 `&` 的 HTML 转义膨胀、换行 CRLF 膨胀、HTML+text 合并 snapshot 超限均在 Render 拒绝，构造超限 Send payload 不建立连接。原 Message-ID/Date 重试固定、Bcc 无 Header、STARTTLS 缺广告不降级及 Queue success/retry/dead 测试继续通过。
- 验证摘要：阶段五条、`go test -race ./internal/providers/smtp ./internal/queue`、`go test -race ./...`、`make check`、`make build`、`git diff --check` 和 0001/0002 零差异均退出 0；仓库无 DB/key/WAL/SHM 或阶段运行进程。Node.js 22.22.3 仍只有目标 Node 24 engine 警告。
- 边界：仅修改 SMTP Provider 和本地测试，未进入阶段 10，未实现 Digest/管理端/SSE/Security Headers，未修改迁移。
- 修复提交哈希：`0e8bd34f45199240d29746fc4d35f63051201a81`

## 阶段 10：摘要桶和消息防洪

- 状态：成功
- 完成时间：2026-08-01T19:43:37+08:00
- Git 实现提交哈希：`8b221eb5e4899105c5f3b0d875082218d21ae1e8`
- 完成项：Ingest 事务内安全创建/合并 open bucket，精确实现 `count_only` 与 `drop_oldest_sample`、全量 `message_digest_targets`、数学 floor 和受控/Unicode 安全 Aggregation Key；默认 10000 个开放桶在创建事务内强制。新增 Digest Store/Flusher 的 250ms/50 桶 Claim、随机 token、租约恢复、事务外双层模板与 Provider Render、token 条件完成、system Message/Delivery、错误/重试/人工关闭/审计。新增管理 API/OpenAPI、列表/详情/过滤/操作 UI和 Dashboard 压缩比，并为 `notifyload` 增加权威 `--route-key`。
- 关键决策：SQLite 写串行使 Ingest/Claim/人工关闭按事务顺序原子决胜；只允许向 open 桶写，晚到冻结窗口返回 `409 DIGEST_WINDOW_CLOSED` 并原子回滚。阈值只阻止新 bucket，已有 open bucket 可继续合并。完成事务必须先验证 lease token，stale 完成为零 Message/Delivery。默认 Digest 明确 Window/Total/Samples/Omitted，再将摘要作为 `system:digest` TemplateMessage 经当前目标模板和当前 Channel Provider Render，Delivery 保存当前配置/模板版本、优先级、attempt override 和 payload hash。内置摘要升级到 v2，仅替换较低版本内置同 ID，不影响用户克隆。
- 测试与精确证据：1500 并发单桶为 `1500/100/1400`，links 1500；覆盖两个 key、窗口正负边界、Unicode、两种 overflow、幂等、max-open race/原子回滚、晚到、Claim 50、stale complete、恢复、render error/retry、manual close、Fake Queue success和重复 flush。最终全新 desktop/mobile live E2E `5 passed`，DB 为 2 个 flushed 桶、2 个 system Message/Delivery 且均 succeeded、4 条摘要审计。权威 300/s 10s 为 `accepted=3000 verified=3000 errors=0 verify_errors=0 rate=299.6/s`；`digest-test` 三个固定窗口合计 `total=3000 stored=300 dropped=2700 outputs=3 succeeded=3`，无 open/processing/error。
- 验证摘要：阶段五条、定向及全量 race、`make check`、`make build`、默认/最终 live Playwright、API 类型一致性、diff 与迁移零差异均退出 0。首轮 live 暴露状态仅颜色不可读，第二轮暴露旧成功总数断言未区分新增 system Delivery，分别修复后第三个全新库通过；前端首轮 lint 的浏览器全局规则和负载前缺少 `--route-key` 也均修正并完整重跑。日志无 ERROR/lock/BUSY/panic，Key `0600`，无 WAL/SHM/进程/临时数据残留。
- 偏差与边界：Node.js 22.22.3 低于目标 Node 24，pnpm engine 警告如实保留；未在 Node 24 验证。未修改 0001/0002，未实现阶段 11 完整管理端或 SSE、阶段 12 retention/backup/metrics 全集、阶段 13安全头，也未创建阶段 11 Agent。
- 阶段 11 最小交接：直接复用 Digest API/UI 并纳入完整导航和统一 API Client；补全其他管理页面、Cursor、FTS、Delivery Timeline、Dead 批量与 SSE 即可。不要重写 Flusher/Store、放宽 frozen bucket 晚到写入、改变 token 条件完成或新增摘要迁移。

### 阶段 10 主验收修复

- 状态：成功
- 完成时间：2026-08-01T20:03:04+08:00
- 修复提交哈希：`f41c0bb4ae774c7183ebe4c4fb3c1ee4d0e400da`
- 验收问题与修复：Flusher 不再从 background 创建运行 context，而是从 `Start` 父 context 派生；lifecycle mutex + 独立 done 保证父取消传播、Ready 先变 false、Close 无额外等待 goroutine并在 DB 关闭前收敛。shutdown canceled/deadline 不再 `MarkError`，剩余 processing lease 等待恢复；真实 render/config/archive 错误仍为 error。Ingest 事务读取桶实际 `window_end_ms`，新旧桶统一执行 `Created >= end` 的 V1 零迟到拒绝，因此人工 Close 返回后、自然过期未 Claim、新建旧 scheduled 窗口及 end 边界都稳定返回 `409 DIGEST_WINDOW_CLOSED` 并原子回滚；future open 正常合并。
- 验证证据：协调测试在 4 桶已 Claim、首个 Load 阻塞时取消，得到 processing 4/error 0/error audit 0，lease 恢复后精确 4 个输出且重复 flush 不重复。补齐 manual/expired/new-old/equal-boundary/current/atomic rollback 测试，并回归 1500 并发、max-open、幂等、drop-oldest/count-only和 Fake Queue。定向 race 10/20 轮、全量 race、阶段五条、`make check`、`make build`、默认及全新 desktop/mobile live 均退出 0；live 立即迟到均 409，DB `buckets=2 items=2 links=2 late_messages=0 outputs=2 succeeded=2 error=0 processing=0`。
- 环境与边界：Node 22.22.3 仍有目标 Node 24 engine 警告。日志无 ERROR/context canceled/deadline/SQLite lock/BUSY/panic，Key `0600`，无 WAL/SHM、进程或临时运行文件。只修复阶段 10，0001/0002 零差异，未进入或创建阶段 11 Agent。

## 阶段 11：完整管理端

- 状态：成功
- 时间：开始时间未在首条命令前单独采集（首个带时间的前端测试为 2026-08-01T20:28:17+08:00）；完成时间 2026-08-01T20:57:29+08:00
- Git 实现提交哈希：`0fcebf04bf9c9f5c35b9cd684f346ff6f9211c21`
- 完成项：新增 `/messages` cursor 列表、受控 FTS5、详情关联 Delivery/Digest Target及原子取消；Delivery/Dead 按 status/channel/provider/time 和 `updated_at_ms+id` cursor 查询，保留 Attempt Timeline 与最多 100 条原子批处理。新增真实 Dashboard、Audit cursor、持久化 Settings；代理 URL 使用现有 Master Key/AES-GCM 存入 `app_settings`，GET/Audit 不回显，空值保持、显式清除。所有当前设置明确返回 `effective=[]` 和 `restart_required`，未伪造运行时热生效。新增进程内 best-effort SSE、20 秒 heartbeat、每 Session 3 连接、断开释放；Queue 仅在 lease 条件完成成功后发布 delivery/queue/channel-test invalidation，stale Worker 不发布。
- 前端：将按钮首页替换为 Vue Router + 紧凑 AdminLayout，桌面侧栏、移动抽屉和实际 Dashboard 首屏；纳入 Channels/Templates/Routes/Tokens/Messages/Deliveries/Dead Letters/Digests/Settings/Audit。统一 `api/client.ts` 处理 same-origin Cookie、CSRF、超时/Abort、401 失效和 Request ID，产品源码只剩该处调用 `fetch`，无 local/session storage 凭证。Messages/Delivery/Audit 支持 URL filter 和 cursor 前后页，Templates/Digests 过滤刷新保持；Delivery Timeline、死信错误聚合/选择/批量确认、一次性 Token 内存 Dialog、Intl 日期、长 ID/正文换行和窄屏布局完成。SSE 指数退避加 jitter，open/reopen 后全量刷新，事件只触发 invalidate；Delivery 另保留低频兜底刷新。
- 正确性与测试：cursor 相同毫秒按 ID 无漏重、非法 cursor、FTS 特殊符号、FTS 既有增删改触发器、聚合消息取消冲突、成功/processing/digest 关联不被伪装取消、审计原子性、代理密文不含 URL、SSE 连接上限/释放/heartbeat/事件以及 stale completion 回归均有 Go 测试。Vitest 覆盖 Client CSRF/401/Request ID 和 SSE event/reconnect/full refresh。最终隔离真实 Playwright `5 passed`：Setup/Login、Fake Channel、成功/重试/dead/Attempt、Dead 批量重放、Digest、Route UI、Token UI及一次性清除、Messages FTS/详情/URL 保持/51 条 cursor、Settings 非法/合法、Audit 可见；desktop/mobile 控件无横向溢出断言通过，禁止外网 Provider。
- 验证摘要：阶段五条、`go test -race ./internal/...`、`make check`、`make build`、`make e2e`、OpenAPI 生成一致性、默认 Playwright `2 passed/3 skipped`、最终全新 live `5 passed`、`git diff --check` 和 0001/0002 零差异均最终退出 0。`make check` 一次因两个最终文件尚未 Prettier 而退出 2，格式化后完整重跑通过；早期 live 依次修正旧首页断言、SSE 后 dead 缺轮询兜底、共享库定位歧义、摘要 5 秒窗口前插入慢流程及 Route UI断言，最终全新环境通过。
- 清理与偏差：执行环境 Node.js 22.22.3 低于目标 Node 24，pnpm 全程产生 engine 警告，未视为 Node 24 验证。一次验收 shell 后台优先级遗留本阶段 PID 514864，发现后仅对该 PID SIGTERM 并清理；最终验收使用 `(exec ...) &` 精确跟踪服务 PID，Key `0600`，优雅关闭后无 WAL/SHM、NotifyRelay/Vite、临时 DB/Key。未修改 0001/0002，schema 已满足所以未新增 0003；未实现阶段 12 cleaner/backup/完整 metrics/5 秒缓存或阶段 13安全头，未创建阶段 12 Agent。
- 阶段 12 最小交接：基于当前真实 Dashboard 查询增加文档要求的 5 秒缓存和完整 metrics/ready/disk protection；消费并安全热更新可动态生效的 Settings，或继续明确 restart_required。实现 Retention Cleaner、在线 Backup/Verify、WAL/维护与运维文档；不要把 SSE 当可靠总线，不要回显/记录加密代理、Channel Secret、完整 Token或模板敏感输出。

### 阶段 11 主验收修复

- 状态：成功
- 完成时间：2026-08-01T21:21:36+08:00
- 修复提交哈希：`7bd54e5c7124a359a2fb5522a0d465c72f68e421`
- 主验收问题与修复：Delivery/Dead 列表的排序、from/to 和 cursor 从可变 `updated_at_ms` 全部改为权威不可变 `created_at_ms DESC,id DESC`；cursor 严格要求单一 JSON 值、正时间、1-128 byte 非空/无首尾空白/控制字符 ID，并拒绝尾随 JSON/文本。Management Service 注入现有 Clock，Cancel/Dashboard/Settings 全部使用 `Clock.Now`。Dashboard 接入 1h/24h 仅统计 `api_token_id IS NOT NULL` 的外部消息，排除 Channel test 和 system:digest。Message status/level、Delivery status/provider/channel、Audit actor/action/resource、limit 和 from/to 在 Service 层受控校验，非法值或 `from>to` 返回 422；FTS quoted token 特殊字符路径保持不 500。
- SSE 与 UI：`useEventInvalidation` 使用 150ms debounce、running/dirty 状态和独立 reconnect/debounce timer；1000 个事件合并为有界刷新，刷新中失效只补一次，旧连接错误不影响新连接，open/reopen 仍立即全量刷新，unmount 后不刷新/重连。Messages/Deliveries/Audit 增加带 label 的 datetime-local from/to，URL 存 Unix ms并在客户端拒绝反向区间，刷新恢复；Delivery 保留 status/channel/provider。Channels 增加 Provider、enabled/disabled/archived、health 本地筛选并同步 URL，创建编辑流程不变；Templates Provider URL保持。Settings 保存提示改为仅依据 `restart_required` 的简洁“需要重启/已保存”。
- 确定性证据：四个相同 created_at Delivery 按 ID 分两页，在两页之间把第一页任务 updated_at 推后 24h，第二页仍精确返回剩余两个且全局无重复/漏项；created_at from/to 同时覆盖。固定 Clock Store 证明 Cancel/Dashboard/Settings 收到同一注入时间。Dashboard 以两条外部和两条内部消息证明 1h=1、24h=2。Vitest `6 files/13 tests` 覆盖 cursor 尾随内容、SSE 1000 事件/dirty follow-up/reconnect/unmount及 datetime-local round trip。
- 验收与清理：阶段五条、`go test -race ./internal/...`、`make check`、`make build`、`make e2e`、OpenAPI generate/check、`git diff --check`、0001/0002 零差异均退出 0；默认 Playwright `2 passed/3 skipped`，最终全新隔离 live `5 passed`。live desktop/mobile 每端并发产生 25 个 Fake test Delivery，验证高频事件后 UI 稳定、Channels 和三页时间筛选 URL 刷新保持、客户端反向时间拒绝、cursor及 Dead 批量重放。早期 live 仅因新增 label 模糊定位和旧单行/固定计数断言失败，收紧 aria-label 并按 batch 返回 ID 验证后重跑通过。Node.js 22.22.3 继续产生目标 Node 24 engine 警告；Key `0600`，优雅停止后无 WAL/SHM、NotifyRelay/Vite、临时 DB/Key。未改迁移，未进入阶段 12，也未创建阶段 12 Agent。

### 阶段 12：指标、健康、维护、备份和保留

- 状态与提交：成功；开始时间未在首条命令前单独采集（首个带时间测试 2026-08-01T21:43:16+08:00），完成时间 2026-08-01T22:12:01+08:00；实现提交 `40300e288f84a2d49c169697957fd5933ddfd0c3`。
- 核心实现：独立 Registry 覆盖 14.2 全部 19 个低基数指标；Dashboard 注入 Clock、5 秒缓存和有效阈值；共享 Disk Snapshot 驱动 DB/WAL/free metrics、Ingest 保护、ready 与限频安全 warning。Ready 检查 SELECT1、WAL/FK/迁移、运行组件、真实主库写 rollback、data dir 和磁盘，Provider 不影响；health 纯存活。真实 completed7/dead30/audit90 与 queue/storage 阈值动态生效，兼容阶段 11 JSON；timezone/private/proxy 重启后实际装配，proxy 仅运行时解密。
- 维护与 Backup：Cleaner 先终态 digest 后 Message，每事务最多 1000，排除活跃 Delivery/Digest/lease/FK；5m/关闭 checkpoint、每日 optimize，无在线 VACUUM。CLI/API 在线 `VACUUM INTO`，互斥、路径/覆盖/symlink/残件/sidecar 防护及 integrity/migration 校验，Master Key 单独提示。维护 API/UI 使用 session 绑定 hash、5 分钟、一次性 re-auth，受 CSRF/锁定并写 Audit；无 restore，新增 operations 文档。Queue 父 context 停止 claim，Provider work 由 Close 等待。
- 验收：1001 清理边界、并发写 Backup、CLI、re-auth、metrics race/标签、Dashboard Clock、只读 DB/data dir/disk ready、SSE warning/Flusher 均有测试。最终阶段五条、race、maintenance `-count=5`、`make check/build/e2e`、OpenAPI、diff、迁移零差异全 0；默认 `2 passed/3 skipped`，最终全新 live `5 passed`。desktop/mobile 均执行维护/备份且 backup 期间各继续 20 个 Fake 接入，SSE 200，CLI verify=ok，无 ERROR/500/BUSY/lock/panic。
- 修复、环境与边界：修复 live dialog/notice、首次 backup 目录、reader integrity 锁、HTTP Flusher；一次 `make check` 因 warning 注入未越阈值失败，修正后 race 5 次和完整检查通过。Node 22.22.3 低于目标 24，pnpm 11.5.1 警告保留；Go 1.26.5。Key `0600`，优雅 checkpoint busy=0/shutdown 35ms，无临时数据/process；无 0003，未进入 13/14/15，未创建 13 Agent。
- 阶段 13 交接：继续 Header/Trusted Proxy、脱敏、Generic SSRF 绕过、注入、Session/CSRF/Origin、mutation 审计和 govuln/audit；保持 Metrics/re-auth/proxy Secret 边界，不提前做 restore、长稳或容器发布。

### 阶段 12 主验收修复

- 状态与提交：成功；完成时间 2026-08-01T22:40:58+08:00；修复提交 `2d2bdfcb1417ef42efaea11b3decd417f6b417f4`。失败为 pure digest `aggregated` 永不清、dead digest错误按7天、partial无dead遗留；DB size保护未进入ready/warning；Serve异常漏Maintenance/checkpoint/auth flush。
- Retention：terminal bucket按 output any dead 使用30天，否则7天，先分批删除 bucket/target/sample，再选择无任何 digest引用且无活动Delivery的Message，每事务<=1000。aggregated和completed类按7天；failed/partial含dead按30天，否则7天。固定Clock覆盖success/dead/cancelled、open/processing/error、lease、partial、normal/test/system output、idempotency释放及1001边界。
- Storage/lifecycle：单一 `EvaluateStorage` 统一 DB+WAL max、free bytes/percent和probe error，供Ingest/ready/warning/Dashboard；App复用同一动态Settings，DB limit `/readyz` 503，warning限频。signal、Serve异常及worker startup error进入幂等共同shutdown，完整停止组件、checkpoint和flush activity；失败listener验证无Maintenance/worker goroutine、checkpoint一次、Session activity落库和原错误保留。
- 验收：阶段五条、完整race、App/Maintenance race `-count=5`、`make check/build/e2e`、OpenAPI/diff/迁移均0；默认 `2 passed/3 skipped`。Live两次并行先后因既有Digest关闭立即重投和Dead等待时序失败，mobile均通过；全新库单worker顺序desktop/mobile最终 `5 passed`。ready/metrics 200、CLI backup verify=ok、无ERROR/500/BUSY/lock/panic，Key0600，checkpoint busy0、shutdown37ms。Node22.22.3警告保留；临时数据/process清理，无迁移/0003，不进入13。

### 阶段 12 Backup 权限主验收修复

- 状态与提交：成功；完成时间 2026-08-01T22:49:48+08:00；修复提交 `b2b5e0e55912fd76f477a32961e415ff8e0eb6ed`。缺口为 `VACUUM INTO` 在umask022下可能产生0644敏感备份，API已有backup目录也未收紧。
- 修复：VACUUM后Verify前以Lstat、fd Stat、`SameFile`、`File.Chmod`强制文件0600并复核，任一失败清残件；API Create/List拒绝目录symlink/替换并用目录fd收紧0700；CLI不修改已有父目录；列表逐项Lstat跳过symlink。不覆盖和路径防护不回退。
- 证据：umask022测试严格恢复且不并行；CLI文件0600/父目录0755，API已有0755目录变0700/文件0600，目录symlink拒绝、合法命名条目symlink不列出，在线并发Backup/Verify继续通过。完整Go/race/vet、前端、`make check/build/e2e`、OpenAPI/diff/迁移全0，默认E2E `2 passed/3 skipped`；Node22.22.3警告保留，无临时资源，不进入13。

## 阶段 13：安全加固

- 状态与提交：成功；完成时间2026-08-01T23:27:37+08:00；实现提交`ba69e38586cb8d6f09c804ee55ea50a287315274`，无依赖升级提交。
- 实现：最外层公共middleware设置文档全部Headers/CSP，无默认CORS，仅直接TLS/可信XFP启用HSTS和Secure Cookie；严格APP_TRUSTED_PROXIES netip CIDR/IP与右向左XFF可信链，malformed/多值/超限安全回退，统一client IP/proto供Setup、Auth、Audit。PUBLIC_BASE_URL严格公开origin/Host，Origin比较scheme/host/port并拒绝null/userinfo/多值，Sec-Fetch-Site补充防跨站且CLI可用。CSRF常量时间；Setup/Login/Reauth按规范username hash+真实IP有界限流，统一登录错误并补安全审计。完整管理mutation矩阵为401/403，新增preview/test-match/re-auth审计。
- SSRF/注入/脱敏：Generic拒绝模糊URL/整数IP/zone/control/userinfo/非法port，DNS所有答案、redirect每跳和直连dial重验，rebinding/metadata/CGNAT/link-local/multicast/reserved阻断；AllowPrivate只放loopback/RFC1918/ULA，跨origin清敏感Header，Proxy仍目标预检。Header name/hop-by-hop/CRLF/NUL、SMTP/MIME、模板escape、安全函数和机器人JSON测试回归。Redactor覆盖嵌套结构、错误、大小写和常见key/token/secret/signature/password变体、Authorization/Cookie/Set-Cookie、Bot/SMTP/Proxy/Webhook URL；深层值遮罩。SQL/FTS/filter/time/cursor/path恶意HTTP矩阵无500和内部信息，修复Delivery ErrInvalid曾错误返回500。
- 文档/供应链：新增SECURITY.md（私密报告URL占位、支持版本/响应目标、Secret/Master Key/backup/proxy/webhook、TLS/trusted proxy、日志/SSRF风险），CI固定`govulncheck@v1.6.0`并运行pnpm prod audit，Make增加security-check。PATH原无工具，临时安装到`/tmp/opencode/bin`；govulncheck可达漏洞0，另报导入包5/模块17不可达；pnpm生产依赖无已知漏洞，故不升级依赖。
- 验收/环境：最终完整Go/race/vet、前端lint/Vitest/build、`make check/build/e2e`、OpenAPI、govulncheck、pnpm audit、diff与0001/0002哈希均0；默认E2E 2 passed/3 live skipped，desktop/mobile Chromium实际Vite资源注入生产CSP后console violation均0，不访问真实Provider。Node22.22.3低于目标24，engine警告保留。无临时DB/Key/WAL/SHM/本阶段进程。
- 残余与边界：管理员启用出站Proxy后最终DNS/dial由Proxy控制，需可信且自行限制metadata的egress proxy，已写入SECURITY.md。静态embed按阶段15保留，本阶段不做14长稳/性能或15容器发布；未改迁移，未创建阶段14 Agent。

### 阶段 13 主验收修复

- 状态与提交：成功；完成时间2026-08-01T23:46:20+08:00；修复提交`2a0b1cb8c8e5bb0857c1ca8cbd96857dce77dfea`。失败为public HTTPS未绑定可信解析scheme、outbound DNS label/fec0特殊段缺口、failure map满载信号未被Setup/Reauth消费、slog动态Message未脱敏。
- 修复：PUBLIC_BASE_URL现在强制解析scheme+规范authority同时匹配，HTTPS必须直接TLS或可信单值XFP；direct HTTP/untrusted XFP无论Origin有无均403且不Set-Cookie，HTTP public仍可显式使用，真实Setup/Login/logout和Secure Cookie覆盖。Outbound严格ASCII DNS label/长度/尾点规范，拒绝Unicode/underscore/escaped/zone/歧义host，补NAT64/fec0/IETF/documentation/AS112/SRv6等特殊段且AllowPrivate不放行。认证失败map支持小容量测试，满载清理后仍满则全局fail-closed，三条认证路径统一消费容量结果并在窗口后恢复，mutex无race且错误不按身份key分叉。Record.Message进入RedactString，URL operation改受控白名单。
- 验收：完整Go/race/vet、37 mutation、Headers/proxy/Origin/Cookie、SSRF/rebinding、Redactor canary、前端lint/Vitest/build、`make check/build/e2e`、desktop/mobile CSP console 0、govulncheck和pnpm prod audit全部通过；迁移、依赖零差异。Node22.22.3警告保留，无依赖升级/临时敏感资源/本阶段进程，不进入14。

## 阶段 14：性能、长稳和故障演练

- 状态与提交：交互验收成功；完成时间 2026-08-02T05:23:09+08:00；最终实现/证据提交 `047f6ce5af721dcbba66bc94c1a38fde50679a2f`。**24h未执行，按用户明确要求豁免。** 30m soak不能排除长期RSS增长，风险保留；未进入阶段15。
- Counter与性能根因：新增不改0001/0002的可靠0003 singleton pending/retry counter，旧库540003行初始化后trigger覆盖insert/status/delete/cascade/retention/replay/cancel/rollback；保护阈值与写入同事务严格执行。profile为scan warm约33ms/cold1022.77ms降至主键counter约0.01ms。第二轮完整CPU profile进一步定位disabled Channel每50ms Claim的`enabled OR kind=test`扫描增长积压：Claim累计421.34s/71.53%，cancelExpired 120.85s/20.52%，而Persist 58.73s/9.97%。Claim改为事务内读取Channel状态，disabled走partial test due index，expiry以partial index+CROSS JOIN固定驱动；保留全局和channel due索引及EXPLAIN测试。
- 接入优化：Management Settings首次成功读取后进程内缓存，首次load与UpdateSettings同mutex串行，API更新成功立即刷新且Dashboard失效；32并发测试仅一次Store读取。Writer保护每内部batch一次，事务复用counter/message/delivery prepared statement且每Command savepoint隔离不变。5ms/10ms两分钟A/B均299.9/s；10ms将tx 8216降至5849、messages/tx 4.443升至6.241、CPU 74.47s降至72.81s，p95 34.24升至37.75ms仍低于目标，故采用权威上限10ms。
- Digest与时钟：自动Claim仅在`window_end+1s`后执行，Created<end的in-flight命令可在grace提交，Created>=end及人工Close后严格拒绝；边界/仅Claim一次有确定性测试。撤销实验性的全局Stable clock和Writer wall clamp，生产继续`clock.System{}`，避免忽略NTP/休眠wall advance。一次System smoke遇WSL回拨约2.54s产生76个明确409但所有202和bucket accounting精确；重复2m System smoke为35999/35999、0 error、299.947/s。
- 权威负载：single10m为179990/179990全量验证、0 error/busy、299.972 req/s、p95 26.826ms，counter=actual=180493；digest10m为179993/179993、0 error、299.984 msg/s、p95 20.018ms，121 buckets/output全成功且`179994=12100+167894`；batch500 5m为180 requests/90000 messages全量验证、0 error/busy、299.824 msg/s、counter=actual=90503。改动后batch500 2m smoke为36000/36000、299.447 msg/s、0 error。
- 故障、稳定和证据：低限40s在100精确停止，104个202全量验证，11895个503全为`Retry-After:1`；Kill-9四阶段所有202可查、logical duplicate=0、counter=0，正确恢复abandoned；WAL 60s为17998/17998，held 34401/57、settled858/858；磁盘probe覆盖ready/Ingest 503。30m soak为8999/8999、FD 0/h、goroutine -1.09/h，RSS风险未清。脱敏小JSON提交在`docs/performance-results/`，不提交DB、Key、日志、原始JSONL或pprof，报告为`docs/performance-report.md`。
- 最终验证：阶段五条、完整`go test -race ./...`、`make check`、`make build`、`make e2e`、JSON解析、diff、0001/0002 hash、Secret/DB/Key/进程检查全部通过；默认E2E `2 passed/3 skipped`。FULL=2、FK=1、WAL、commit-before-202和真实Provider禁用保持。Node22.22.3低于目标24，pnpm engine警告保留。

## 阶段 15：构建、容器和发布文档

- 状态与提交：成功；完成时间 2026-08-02T13:37:56+08:00；实现提交 `cfc007f843536966d83e1d5842b2ea99b9520529`。
- 构建与运行：Vite production 产物通过 `go:embed` 进入 `notifyd`；非 API 的 GET/HEAD 深链回退 `index.html`，静态资源正常服务，未知 `/api` 路由保持 JSON 404，其他方法不回退 SPA。`notifyd version` 输出 Version、Commit、Build Time、Go 和 SQLite；CLI 与 Docker 使用 `CGO_ENABLED=0`、`-trimpath` 和 ldflags，`dist/SHA256SUMS` 覆盖三个二进制。导入 `time/tzdata`，最小镜像不依赖宿主时区数据库。
- 容器与部署：Dockerfile 使用 Node 24、Go 1.26 和 distroless nonroot 多阶段构建，最终 UID/GID 65532，内置二进制 checksum；Compose 持久化 `/data`、doctor healthcheck、固定内部代理网段和可选 Caddy。新增安全 `.env.example`，并补齐 configuration/providers/api/operations 与 README 部署说明；未修改 0001/0002/0003。
- 主验收：`make clean && make build`、`sha256sum -c dist/SHA256SUMS`、`make check`、`make e2e`、`docker compose config --quiet` 和独立 `docker build -t notifyrelay:stage15-acceptance .` 全部通过；默认 E2E 为 2 passed/3 live skipped。主 Agent 实际运行隔离容器，确认 ready/health、SPA 深链、API JSON 404、nonroot 进程及 `/data` DB/Key 写入，随后清理容器和临时目录。宿主 Node 22.22.3 仍有目标 Node 24 engine 警告，但 Docker production web build 已真实运行于 Node 24。
- 残余与边界：Docker 构建依赖外部镜像和 Go module proxy 可用性，GOPROXY 按官方源、受 go.sum 校验的镜像源、direct 顺序回退。实际远程仓库地址与占位 Go Module 仍未知；阶段 16 最终验收尚未开始。

## 阶段 16：最终验收和清理

- 状态与提交：成功；完成时间 2026-08-02T13:54:49+08:00；发布准备提交 `b27db4c291f23c3ed866c5bddfe4e3f439735dad`。未创建 `v0.1.0` tag、未 push、未 amend。
- 最终修正：删除两个早期阶段已不可达的 `not implemented` CLI/Provider placeholder，核心 `cmd/internal/web/src` 已无 TODO/FIXME/未实现标记；README fresh-load 示例固定 loopback bind；新增 `RELEASE_NOTES.md`，准确列出V1能力、部署边界、at-least-once重复风险、占位Module和24h豁免。0001/0002/0003内容与发布提交一致。
- 全新真实验收：隔离 embedded binary 的 desktop/mobile live E2E 以单worker运行5 passed/40.9s，实际覆盖Setup/Login、Channel、Template、Route、Token、Ingest、Queue、Retry/Dead/Replay、Digest、Settings、Audit、Maintenance和Backup；最终200 Messages、98 Deliveries、102 Attempts、pending实际/counter均0，Replay历史关联符合预期。日志/公开DB/backup无完整Token、密码或Secret，LocalStorage为空，Key/backup均0600。
- 恢复与故障：CLI/UI在线Backup均成功；恢复到全新目录后ready、embedded SPA、`doctor --full`及业务计数一致，integrity_check=ok、WAL、FULL、FK=1。Kill-9 Claim演练中449个202全部可查并最终succeeded，2个abandoned恢复，pending实际/counter=0，logical duplicate=0。全部Provider只运行Fake、httptest和本地SMTP fixture，不访问真实外部服务。
- 安全/构建/容器：最终`make check/e2e/build`、checksum、完整race、govulncheck和pnpm prod audit通过；可达Go漏洞0、生产前端已知漏洞0，默认E2E 2 passed/3 skipped。最终Docker实际构建运行，UID/GID65532、health/ready、SPA、API JSON404、version、full doctor及镜像checksum通过，测试资源已清理。Git fsck通过且无tag。
- 最终残余风险：**24小时soak未执行，按用户明确要求豁免，不得视为通过。** 沿用真实30分钟8999/8999证据，FD/goroutine稳定但长期RSS未排除。remote-send/local-complete崩溃边界保持at-least-once；Go Module仍为`github.com/yourname/notifyrelay`。宿主Node22.22.3低于目标24，Docker生产构建已真实使用Node24。
