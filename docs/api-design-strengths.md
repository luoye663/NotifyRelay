# NotifyRelay 对外 API 设计优点评估

本文档记录对 NotifyRelay 对外接口（`/api/v1/*` 及配套中间件、认证与接入管线）评估后确认的设计亮点，后续迭代中应继续保持。

## 认证与权限控制

- **标准接口（`/api/v1/messages` 等）**：当前 `nr_live_` 前缀 + 256-bit 随机熵 + 单向 SHA-256 存储 + Scope + 过期/轮换/吊销机制设计得很扎实，保持即可。
- **主表单向鉴权与旁路加密查看解耦**：鉴权主表 `api_tokens` 维持单向 SHA-256 哈希索引查询，对外鉴权热路径完全不碰密文且无缝兼容历史存量令牌；管理端按需复查明文通过独立旁路表 `api_token_secrets` 与管理员密码派生的 X25519 非对称信封加密实现——创建与轮换仅使用公钥加密（免输密码），修改管理员密码时仅用新密码重包私钥而不影响既有密文解密，吊销时同步销毁密文，查看时需先通过管理员密码解锁短时会话（默认 120 秒，可在 30–900 秒内配置）并校验解密结果与 `token_hash` 一致。
- **最小权限与直发隔离**：通过 `messages:send`、`messages:read:self`、`messages:send:direct`、`messages:send:routes-and-direct` 细分权限，直发通道（`channel_ids`）叠加通道白名单校验，防止单个业务令牌越权向任意渠道发消息。
- **查询接口租户隔离**：`GET /api/v1/messages/{id}` 严格按当前令牌 `api_token_id` 过滤，且需显式具备 `messages:read:self` Scope，避免不同业务令牌之间越权读取消息状态。
- **简化推送防冲突与防缓存**：`/api/v1/push` 在同时传入 `token` 参数和 `Authorization: Bearer` 请求头时强制校验两者一致，并统一设置 `Cache-Control: no-store`，避免响应被代理或浏览器缓存。
- **活跃时间节流写入**：API Token 认证通过后按分钟级节流更新 `last_used_at`，兼顾审计可见性与 SQLite 写入性能，不会因高频调用放大写锁竞争。

## 接口形态与数据契约

- **三层接入形态覆盖完整**：标准 JSON（`POST /api/v1/messages`）、纯文本管道（`Content-Type: text/plain`）和简化表单/GET（`/api/v1/push`）分层清晰，分别兼顾业务系统集成、Shell 脚本和轻量工具，互不干扰。
- **模板与载荷解耦**：消息体以通用语义字段（`title`、`content`、`level`、`source`、`route_key`、`tags`、`metadata`）入站，借助模板引擎与 `metadata` 自定义变量完成多平台格式适配，调用方无需感知底层渠道差异。
- **严格反序列化与输入边界**：JSON 请求启用 `DisallowUnknownFields()` 与 `UseNumber()`，对标题、正文、标签数、元数据大小与嵌套深度、定时窗口（最长 30 天）及请求体上限（单条 1 MiB / 批量 10 MiB）均有明确约束，降低脏数据与 DoS 风险。
- **统一响应信封与链路追踪**：成功响应统一返回 `{data, request_id}`，错误响应统一返回 `{error: {code, message, details?}, request_id}`，配合透传/生成的 `X-Request-ID`，便于调用方排障与日志关联；未知 `/api/*` 路由始终返回 JSON 404，不会误回 SPA HTML。

## 异步可靠性与幂等保障

- **持久化优先与准确语义**：所有写入接口均在 SQLite 事务真正落盘后才返回 `202 Accepted`，严格遵循异步队列的 HTTP 语义，不会出现“先返回成功再丢内存队列”的假成功。
- **严谨的幂等去重设计**：支持按 `(api_token_id, idempotency_key)` 去重，并对规范化后的完整请求内容（含 `also_apply_routes` 等关键选项）计算 SHA-256 哈希；重复提交相同内容安全去重返回原 `message_id`（`deduplicated: true`），同 Key 不同内容明确返回 `409 IDEMPOTENCY_KEY_CONFLICT`。
- **原子批量与批处理合写**：`POST /api/v1/messages/batch` 要求 `atomic: true`（1–500 条），底层通过单写协程合批 + SQLite `SAVEPOINT` 保证单个批量请求要么全部成功、要么完整回滚，同时不影响同批次其它请求的提交。

## 过载保护与可观测性

- **分层限流与反压**：支持按 Token 独立配置 `rate_per_second` 和 `burst`（批量按条数扣减令牌）；接入队列满载或磁盘/数据库触及保护阈值时显式返回 `503` 并附带 `Retry-After`，拒绝静默丢弃。
- **低基数指标与敏感信息脱敏**：HTTP 指标按稳定路由模板聚合（无高基数路径爆炸），生产日志默认不记录 Query String、请求体及鉴权头，错误响应使用稳定错误码且不泄露 SQL、文件路径或渠道密钥。
- **默认路由与漏配保护**：支持为 Token 配置 `default_route_key` 与 `reject_if_no_route`，兼顾调用方简化传参和联调期第一时间发现路由漏配。
