# NotifyRelay Push Protocol 2（NRP/2）

[TLS 选型与验收目标](history/nrp2-tls/README.md) · [Protobuf 定义](../api/push/v1/push.proto) · [互操作向量](../testdata/push/v2.json) · [Android 实现指南](android-client.md) · [部署](deployment.md#原生推送端口)

**安全边界**　TCP 与启用内层 TLS 的 WSS 在手机和源站之间加密。仅外层 WSS 将信任范围扩大到代理和回源链路，代理能读取、修改业务帧。服务端仍可处理消息正文。IP、流量长度和时序等元数据可能被观察。请通过可信控制台分发二维码，控制台和发送 API 对外使用 HTTPS。配对码和设备状态文件按密钥保管。

### 源站 TLS 连接

1. 直连 TCP 端口后立即进行 TLS 握手，禁止明文探测、降级或发送早期业务数据。Android 10 及以上与 Go 工具使用 TLS 1.3。Android 8、9 使用 TLS 1.2，仅允许 `TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256`、`TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384`。
2. 服务端出示一张 ECDSA P-256 自签名证书。客户端验证有效期和自签名，计算证书中 DER 编码的 SubjectPublicKeyInfo 的 SHA-256 摘要，必须与可信二维码中的指纹匹配。此处以公钥识别服务端，连接地址只用于拨号。禁止信任任意自签证书或在首次收到网络证书时自动绑定。
3. 身份验证通过后再发送 HELLO。证书或指纹异常时断开并暂停重试，提示核对时间及服务器身份。正常续签沿用同一公钥。确需更换身份时，通过可信控制台重新配对。
4. TLS 提供有序字节流。下文帧长度、标签和向量都描述加密前的 NRP 数据，单个帧可以跨越多条 TLS 记录。Protobuf 载荷继续使用原有 v1 消息定义。

### WSS 隧道

1. 客户端使用系统信任链和 HTTPS 主机名校验建立 WSS。禁止跳过证书检查或跟随重定向。代理将 HTTP/1.1 `GET /v2/push` 和升级头传递到私有 WS 监听器。HTTP 读头超时 5 秒。
2. 仅允许一个 `Sec-WebSocket-Protocol` 值。启用内层 TLS 时为 `nrp2.tls`，升级后首先进行上述源站 TLS 握手。仅外层 WSS 时为 `nrp2`，升级后发送 HELLO。服务端策略不匹配返回 HTTP 409。客户端检查 HTTP 101 及完全匹配的子协议，失败时禁止自动降低加密等级。
3. 关闭压缩。应用数据仅使用二进制消息，每条最多 65,536 字节。按顺序拼接成字节流，消息与 NRP 帧及 TLS 记录边界相互独立。关闭额外的定时 WebSocket Ping，保留对控制帧的响应。
4. 自动模式手机首次优先 TCP，连续两次网络故障切换到另一条线路。按网络类型记住首轮同步成功的线路。设备认证期间仅超时或网络不可达计入切换次数，原因未明的 EOF 在原线路重试。凭证、证书、协议和策略错误禁止触发切换。一台手机同一时刻只有一个拨号或活动会话。

## 1. 角色与状态

一个 `notifyrelay` 通道绑定一台设备。发送方复用现有消息 HTTP API，管理控制台负责生成配对码。手机只需要扫码和一条推送连接，无需登录管理端或携带业务令牌。每条连接有独立的上下行帧序号和密钥。

```text
客户端                                  notifyd
TLS 握手及服务器身份验证 <------------->
HELLO       #1  ---------------------->
                <---------------------- CHALLENGE #1
AUTH        #2  ---------------------->
                <---------------------- AUTH_OK   #2
                <---------------------- PUSH      #3   可连续多条，也可为零条
                <---------------------- SYNC_END  #4
本地入库
ACK         #3  ---------------------->
                <---------------------- RECEIPT_OK #5  request_sequence=3
用户阅读
READ        #4  ---------------------->
                <---------------------- RECEIPT_OK #6  request_sequence=4
```

示例中的序号只描述这一次交互。窗口满时客户端必须在收到 SYNC_END 前确认已保存的消息。双方独立读写，始终保持单方向有序。

## 2. 二维码与设备密钥

二维码为一个 UTF-8 JSON 对象。下例为公开测试数据，禁止用作真实凭证。

```json
{
  "version": 3,
  "mode": "auto",
  "wss_url": "wss://push.example.org/v2/push",
  "inner_tls": true,
  "max_heartbeat": 60,
  "server_spki_sha256": "5SeGLuRbrdax3BycniRY42h5Cni5O9bhsUXxpbDSUc0",
  "address": "push.example.org:26549",
  "device_id": "ABCDEFGHIJKLMNOPQRSTUVWXYZ",
  "secret": "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8",
  "expires_at": 1798157100000
}
```

- `version` 为整数 3，描述二维码格式。帧版本仍为 NRP/2。旧 V2 二维码和已保存的 V2 凭证按仅 TCP 处理。
- `mode` 为 `tcp`、`wss` 或 `auto`。仅 TCP 包含 `address` 并省略 `wss_url`，仅 WSS 包含 `wss_url` 并省略 `address`，自动模式两者都有。WSS 地址固定为 `wss://主机[:端口]/v2/push`，禁止带凭据、查询参数和片段。
- `inner_tls` 为必填布尔值，控制 WSS 的源站 TLS。TCP 始终启用源站 TLS。`max_heartbeat` 为 WSS 心跳上限秒数，取值 30 至 1200。仅 TCP 模式固定下发 1200。
- `address` 为主机和十进制端口，IPv6 使用 `[地址]:端口`。`device_id` 为 26 字节不透明 ASCII 标识，区分大小写。
- `server_spki_sha256` 为 32 字节公钥摘要的 Base64URL 无填充编码。与设备凭证一起持久化，重连时再次验证。
- `secret` 是 32 字节随机种子的 Base64URL 无填充编码。二维码有效期为 5 分钟，以服务端判定为准。所有时间戳均为 Unix 毫秒。
- 首次配对时客户端生成随机 32 字节 `pairing_salt`，通过 RFC 5869 HKDF-SHA256 从原始种子派生 32 字节设备密钥。密钥和盐应在发送 AUTH 前一起安全落盘。二维码种子不参与后续重连，不经 TCP 传输。
- 认证成功后服务端原子消费二维码，以主密钥加密保存设备密钥。客户端验证 AUTH_OK 后清除临时盐。若 AUTH_OK 丢失，先用设备密钥正常重连。若未成功且仍在配对期，可用保存的原盐和密钥重试首次配对。每次使用新连接和新随机数。
- 同一通道重新签发配对码使旧码失效。已绑定通道需先解绑。持有未消费的配对码即可抢先绑定设备，禁止分享二维码、种子或截图。泄露后应撤销并重新绑定。

### 更新已绑定设备

`POST /api/admin/v1/channels/{id}/device/routes` 与配对操作一样需要管理员会话、CSRF 和一次性二次验证令牌。仅对已绑定设备签发，响应使用 `Cache-Control: no-store`。扫描响应的 `data` 对象。示例见[跨语言测试向量](../testdata/push/routes-v3.json)。

- 外层字段为 `version=3`、`kind="routes"`、`payload`、`mac`、`expires_at`。载荷为 UTF-8 JSON 原始字节的无填充 Base64URL。包含上述线路字段、原 `device_id`、原 `server_spki_sha256`、`issued_at` 和 `expires_at`，不包含密钥或配对种子。
- `mac` 为 `HMAC-SHA256(device_key, ASCII("NRP/2 routes") || 0x00 || payload_bytes)` 的无填充 Base64URL。对解码后的原始字节计算，禁止重新序列化。常量时间比较通过后才解析载荷。
- 验证设备和指纹匹配、内外到期时间一致、有效期恰好 300000 毫秒、尚未过期、签发时间不超过本地时间 30 秒且严格晚于上一次应用的更新。用户确认后复验、停止原会话并保存。仅外层加密必须提示代理可以读取和篡改消息。设备密钥、绑定和消息保持不变。

## 3. 帧格式

两条线路均提供有序字节流。每次读满 18 字节帧头，检查各字段和长度后再分配消息体。多字节整数均为无符号大端序。Protobuf 消息体使用 proto3 标准二进制格式，无附加长度前缀。

| 偏移量 | 字节数 | 字段与取值 |
|---|---:|---|
| 0 | 2 | Magic 固定为 `4e 52`（ASCII NR） |
| 2 | 1 | Version 固定为 `02` |
| 3 | 1 | Type 见下表 |
| 4 | 2 | Flags 必须为零 |
| 6 | 4 | Length 只计算 Protobuf 消息体字节数 |
| 10 | 8 | Sequence 每个方向从 1 开始，每帧严格加 1 |
| 18 | Length | Payload 原始字节 |
| 18 + Length | 0 或 32 | 仅 AUTH 和 AUTH_OK 追加完整 HMAC-SHA256 |

控制帧上限为 4096 字节，只有服务端 PUSH 的消息体允许达到 2,097,152 字节。PING、PONG、SYNC 的 Length 必须为 0，NRP 帧总长各 18 字节。未协商压缩。遇到非法帧头、重放、跳号、未知类型、错误方向、截断或标签不匹配，关闭连接并丢弃未验证数据。禁止扫描字节流寻找下一个 Magic。序号不得回绕。

| Type | 方向 | Protobuf 类型 | 用途 |
|---|---|---|---|
| `01` HELLO | 客户端 → 服务端 | Hello | 设备 ID、32 字节 client_nonce、可选 pairing_salt |
| `02` CHALLENGE | 服务端 → 客户端 | Challenge | 32 字节 server_nonce |
| `03` AUTH | 客户端 → 服务端 | Auth | 唯一带标签的上行帧，携带设备信息和期望心跳 |
| `04` AUTH_OK | 服务端 → 客户端 | AuthOk | 唯一带标签的下行帧，携带 device_id、Config |
| `05` PING | 双向 | 空 | 探测对端 |
| `06` PONG | 双向 | 空 | 收到 PING 立即回复 |
| `07` PUSH | 服务端 → 客户端 | Push | 新通知或离线补发 |
| `08` ACK | 客户端 → 服务端 | Receipt | 指定通知已保存 |
| `09` READ | 客户端 → 服务端 | Receipt | 指定通知已读，隐含 ACK |
| `0a` SYNC | 客户端 → 服务端 | 空 | 继续扫描当前连接游标后的待发项 |
| `0b` SYNC_END | 服务端 → 客户端 | SyncEnd | 当前扫描结束，含 last_sequence |
| `0c` CONFIG | 双向 | Config | 客户端只提交 heartbeat_seconds，服务端返回生效参数 |
| `0d` DISCONNECT | 服务端 → 客户端 | Disconnect | 断开原因及重连建议 |
| `0e` ERROR | 双向 | Error | 终止当前连接 |
| `0f` RECEIPT_OK | 服务端 → 客户端 | ReceiptOk | 对应 ACK 或 READ 已提交 |

## 4. 认证和帧完整性

双方使用安全随机数发生器。每次连接各自生成新 nonce。正常重连的 Hello 省略 pairing_salt。新连接只有通过认证才能替换原连接。

服务端为源站 TLS 握手和设备认证各保留 10 秒。源站 TLS 握手成功后开始计算认证时间，仅外层 WSS 则从 WebSocket 升级成功后开始计算。认证期限覆盖接收 HELLO、发送 CHALLENGE、验证 AUTH、激活设备和写出 AUTH_OK，不随单帧重置。Android 的 TCP 建连上限为 5 秒，WSS 外层 TLS 和 WebSocket 升级合计 10 秒，后续源站 TLS 和设备认证分别限时 10 秒。

以下 `HKDF(ikm, salt, info, n)` 包含 Extract 和 Expand，哈希函数均为 SHA-256。引号内为 ASCII，无尾部零字节。`H` 和 `C` 分别是线上 HELLO 和 CHALLENGE 的**原始消息体**，不包含帧头。保留原始字节，禁止反序列化后重新编码计算签名。`BE32` 产生四字节大端长度，`||` 表示拼接。

```text
device_key   = HKDF(base64url_decode(secret), pairing_salt, "NRP/2 device", 32)
session_salt = SHA256(BE32(len(H)) || H || BE32(len(C)) || C)
c2s_key      = HKDF(device_key, session_salt, "NRP/2 c2s", 32)
s2c_key      = HKDF(device_key, session_salt, "NRP/2 s2c", 32)
tag          = HMAC-SHA256(direction_key, header || payload)
```

上行使用 c2s_key，下行使用 s2c_key。AUTH 的序号为 2，直接以该帧的 HMAC 证明持有密钥。AUTH 与 AUTH_OK 先以常量时间比较标签，再解析消息体。完成认证后丢弃方向密钥，后续帧由 TLS 提供完整性保护。客户端还要检查 AUTH_OK 的设备标识和配置。只有双方通过验证后，才能接受业务数据。服务端不通过未认证连接下发错误细节或注销指令。

Auth 各字符串按 UTF-8 字节数限制。设备名最多 128，系统名和客户端版本各 64，网络类型 32。网络建议使用 `wifi`、`cellular` 或 `unknown`。连接的身份来自设备密钥，设备名等字段只作展示。避免上报个人信息。

## 5. 通知、窗口与重连

- `delivery_id` 是一条投递的稳定标识，长度 26 字节。按设备和此 ID 做唯一约束。`message_id` 表示来源消息，同一来源可产生多次投递。`Push.sequence` 是数据库分配的收件箱序号，可不连续，与帧头 Sequence 无关。
- `title`、`body`、`source`、`tags` 来自渲染快照和原消息。`format` 为 TEXT 或 MARKDOWN。`level` 为 INFO、DEBUG、SUCCESS、WARNING、ERROR、CRITICAL。`created_at` 是消息创建时间，`enqueued_at` 是投递完成时记录的入箱时间。`expires_at` 取入箱后 7 天和原消息过期时间中的较早值。
- `Push.group_key`（字段 14）是可选的展示分组键，发送接口最多接受 128 个字符。在同一设备与来源内优先按稳定键分组，省略时按完整标题分组，两者都为空则按单条显示。稳定键与标题分开匹配。旧客户端可以忽略此字段。每条投递仍按自己的 `delivery_id` 独立确认接收和已读。
- `action.kind` 为 DETAIL、URL 或 APP。URL 只允许 HTTP/HTTPS，APP 只包含 Android 包名。默认值、缺失字段、未知动作和不可用目标统一显示详情。只有用户点击才可跳转。
- AUTH_OK 后自动按序补发，随后继续实时推送。每连接最多 32 条未确认通知，且消息体总量不超过 4 MiB，首先达到任一限制即暂停。最早在途消息超过 90 秒未确认会断开。长时间积压存放于 SQLite。
- 客户端完成本地持久化后尽快发送 ACK。ACK 和 READ 的 `delivery_ids` 每帧 1 至 32 个互不重复的 ID，无累计确认语义。服务端检查设备归属及是否已在本会话发送，允许对已确认的本设备记录幂等重试。一个请求内出现无效 ID 时整帧不生效。READ 后再次 ACK 不会降低状态。
- 服务端累计约 128 个 ID 或最多等待 50 ms 组批，事务提交后逐帧返回 RECEIPT_OK。`request_sequence` 对应本连接中发送 ACK 或 READ 的上行帧序号。回执响应可与其他帧交错，只有收到对应的 RECEIPT_OK 后才删除本地待确认项。
- 断线丢弃帧序号映射。未确认消息在新连接中重新下发，遇到重复的 PUSH 时再次确认，避免重复通知。先处理自动补发，待 SYNC_END 后再重试其余未获响应的历史回执，避免提前确认尚未下发的 ID。收到 INVALID_RECEIPT 时隔离问题批次，拆为单项核对，剔除已撤销或已清理记录，避免持续失败。
- SYNC 只检查当前扫描位置后的待发项。多次请求可能合并，SYNC_END 不保证全部回执已提交。重新启用通道时，服务端会先等待已发测试消息确认，再重扫停用期间保留的通知。重新连接也会从尚未确认的有效消息开始扫描。
- Protobuf 的零值字段可以省略。未知字段应按 Protobuf 规则跳过。新增字段使用新编号，已发布编号禁止复用。后续不兼容的帧格式使用新协议版本。

## 6. 心跳、流控与错误处理

AUTH 请求间隔为 0 时，`wifi` 采用 300 秒，其余网络采用 180 秒。TCP 将间隔限制在 60 至 1200 秒内，WSS 限制在 30 秒至当前后台设置的上限内（默认 60 秒），后续 CONFIG 请求超界会报错。客户端以 AUTH_OK 或 CONFIG 响应为准，正常双向通信重置空闲周期。客户端先发 PING。服务端在最后一个合法上行帧后等待协商间隔加 60 秒，再发送一次 PING。继续静默 30 秒则关闭。服务端关闭 TCP Keepalive，心跳不写数据库。

两个端口共享默认总连接上限 2000，包含未认证连接及 WS 升级前的 HTTP 连接。握手并发上限为总连接数与 256 中较小者。同一来源 IP 每秒最多接受 64 条新连接，单连接每秒最多处理 256 个上行帧。已认证控制帧从首字节起限时 10 秒读完，服务端单次写限时 10 秒。断开提示为尽力发送，网络中断时可能只能观察到 EOF 或超时。

| 事件 | 客户端处理 |
|---|---|
| DISCONNECT `replaced` | 另一连接已通过认证，暂停自动重连，避免互踢 |
| DISCONNECT `revoke` | 解绑或归档，停止重连，清理该绑定的凭证 |
| DISCONNECT `shutdown`、`disconnect`、`disabled`、`timeout`、`ack_timeout` | 至少等待 retry_after_seconds（当前 5 秒），再按抖动退避策略重连 |
| ERROR `INVALID_FRAME` | 修复不合规消息或配置，停止快速重试 |
| ERROR `INVALID_RECEIPT` | 检查设备、补发顺序、回执与历史清理情况 |
| 无认证提示的 EOF、损坏帧、无响应 | 关闭连接，保留设备密钥，用新的随机数退避重连。无法据此认定已解绑 |

## 7. 联调与互操作

[测试向量](../testdata/push/v2.json)包含一份二维码、设备密钥、会话盐、两个方向的密钥及完整帧的十六进制表示。使用固定时间验证示例，跳过样例二维码的现实时间过期判断。两个数组各自有序，按第 1 节交互，再发送 PING 并验证 PONG。向量还含同一公钥的有效、过期测试证书（DER 的 Base64URL 无填充编码），用于验证指纹与有效期。握手认证和业务帧由 [Go 帧测试](../internal/push/wire/wire_test.go)逐字节核对。

构建 `make build` 后，用扫码工具在本机将二维码原始 JSON 送入标准输入，或在受保护目录中使用仅自己可读的临时文件。只传入二维码对象本身，管理 API 的外层响应需先取 `data`。联调客户端将通知以 Protobuf JSON 打印到标准输出，64 位整数可能为字符串。不要将输出交给公共日志服务。

```bash
umask 077
./dist/notifypush -pair -read -count 1 ./phone.json < ./qr.json
./dist/notifypush -no-ack -count 1 ./phone.json
./dist/notifypush -count 1 ./phone.json
```

自动模式下，诊断工具默认直连，使用 `-transport wss` 或 `-transport tcp` 选定本次测试的线路。单线路二维码固定使用该线路。首次运行后在控制台发送测试消息。第二条命令收到下一条消息即退出，不确认。第三条会重新收到同一投递并确认。省略 `-count` 可持续监听，也可传入多个已配对状态文件。凭证文件只允许新建，权限为 0600。联调工具以成功输出作为接收完成条件，正式客户端需先提交本地数据库。
