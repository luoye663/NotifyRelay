# 从 NRP/1 明文长连接到免配置 TLS

2026 年 12 月，原生推送开发阶段。讨论基线为服务端 `1353589`、Android `2e3000d`。本目录保留决策时的依据，当前接入契约见[推送协议](../../push-protocol.md)。

- [公开案例、标准与方案比较](research.md)
- [最终决定、部署约束与验收目标](decision.md)
- [原始推送设计](../../native-push-plan.md)和[明文基线压测](../../performance-results/native-push.md)

## 讨论经过

1. **为什么保留自定义 TCP？** 设备长连接只需要有序收发 Protobuf 帧、心跳和回执。已有协议处理粘包、重连、限流与离线补发。希望继续控制帧格式，避免引入 HTTP Upgrade 和 WebSocket 封装。
2. **为什么要加密？** NRP/1 使用设备密钥、随机挑战、HKDF 和逐帧 HMAC，能验证身份和完整性。旁路观察者仍能读到标题、正文、跳转目标、设备信息和回执。控制台 HTTPS 保护不到独立 TCP 端口。
3. **为什么先研究 Noise？** 自托管用户可能只有 IP，缺少域名和公网证书，也不想配置反向代理及维护续签。WhatsApp 的传输层和 Tailscale 控制连接说明，预先分发公钥后用 Noise 构建安全长连接是可行的。初步考虑 IK，保留 TLS 作为对照。
4. **TLS 与 HTTPS 是什么关系？** HTTP/1.1 和 HTTP/2 可以运行在 TLS 上，NRP 同样可以。Go 的 TLS 连接实现 net.Conn，Android 的 SSLSocket 提供输入输出流。原有 TCP 上的分帧和 Protobuf 可以继续使用。
5. **中间人能看见什么？** 手机通过可信控制台扫描服务端公钥指纹，TLS 握手验证对端身份后才发送业务数据。网络观察者仍可能看到 IP、端口、时序、长度和域名。能替换配对二维码、取得服务器私钥或控制手机的对手超出单纯链路加密的保护范围。Root 设备也需要保护本地进程和凭证。
6. **会不会更耗电？** 握手和记录加密有成本，长连接可以摊薄握手开销。TLS 不要求额外定时心跳。保留 Wi-Fi 300 秒、其他网络 180 秒起步，最长 1200 秒的自适应心跳。优先测量重连、无线网络唤醒和深度休眠行为。
7. **为什么改选 TLS？** Syncthing 启发了自动生成身份和带外核验公钥的方案。既有二维码可以承担可信分发，无需用户购置域名、申请证书、安装 CA 或续签。两端系统库支持 TLS，能直接处理记录分段。确定采用免配置 TLS，保留 Android 8、9，开发阶段不迁移旧测试设备。

## 当时的流量估算

单向空心跳保留 18 字节 NRP 帧头。假设每帧独占一条记录，TLS 1.3 无填充，使用 16 字节 AEAD 标签。下表不含 TCP/IP、握手和重传。

| 设计 | 额外字节 | 单向总计 |
| --- | --- | ---: |
| NRP/1 | 32 字节 HMAC | 50 B |
| NRP/1 直接包 TLS | 32 字节 HMAC + 22 字节 TLS | 72 B |
| 自行逐帧 AEAD | 16 字节标签，假定隐式 nonce | 34 B |
| Noise | 2 字节长度 + 16 字节标签 | 36 B |
| NRP/2 + TLS 1.3 | 5 字节记录头 + 1 字节内层类型 + 16 字节标签 | 40 B |

每 5 分钟一次 PING/PONG，按 288 次计算，NRP/1 约 28.13 KiB/天，优化后的 TLS 1.3 约 22.50 KiB/天。字节数不能直接换算成电量。参见 [TLS 记录格式](https://www.rfc-editor.org/rfc/rfc8446.html#section-5.2)和 [Android 网络功耗指南](https://developer.android.com/develop/connectivity/network-ops/network-access-optimization)。
