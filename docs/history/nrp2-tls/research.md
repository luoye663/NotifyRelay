# 公开案例与备选路线

[返回讨论索引](README.md) · [最终决定](decision.md)

## 各产品如何划分信任边界

| 产品 | 公开资料描述的做法 | 对 NotifyRelay 的启发 |
| --- | --- | --- |
| [WhatsApp 安全白皮书](https://www.whatsapp.com/security/WhatsApp-Security-Whitepaper.pdf)（第 10 版，第 35 页） | 聊天服务器长连接使用 Noise Pipes、Curve25519、AES-GCM 和 SHA-256。客户端以密钥对认证。聊天端到端加密另行处理。 | 长连接身份认证与消息端到端加密可以分阶段设计。 |
| [Google FCM](https://firebase.google.com/docs/cloud-messaging/encryption) | TLS 保护分段传输。敏感载荷可由发送方加密，在应用中解密。 | 将网络监听者与消息中继服务分开考虑。 |
| Apple APNs 的[提供方连接](https://developer.apple.com/library/archive/documentation/NetworkingInternet/Conceptual/RemoteNotificationsPG/CommunicatingwithAPNs.html)和[载荷建议](https://developer.apple.com/documentation/usernotifications/generating-a-remote-notification) | 提供方通过 TLS 接入。敏感载荷可在发送前加密，通过通知服务扩展解密。 | 操作系统展示通知前应先完成校验和必要的解密。 |
| Tailscale [控制握手](https://github.com/tailscale/tailscale/blob/main/control/controlbase/handshake.go)及[连接封装](https://github.com/tailscale/tailscale/blob/main/control/controlbase/conn.go) | 控制连接采用 Noise IK、Curve25519、ChaCha20-Poly1305 和 BLAKE2s，向上提供 Go net.Conn。 | 把传输安全封装在业务协议之下。此处讨论控制连接。 |
| [Syncthing 设备身份](https://docs.syncthing.net/dev/device-ids.html) | 首次启动生成密钥和自签名证书，以证书摘要识别设备。 | 借鉴本地生成身份和带外确认机制。NotifyRelay 选择固定公钥 SPKI 摘要，允许同一密钥重新签发证书。 |

## 当时考虑的四种路线

- **直接加入 AES-GCM**。可以复用现有设备密钥与帧序号，但仅用长期密钥和公开随机数派生会话密钥无法提供前向保密。还需自行维护 nonce 唯一性、密钥更新与元数据保护。
- **Noise**。XX 适用于双方事先未知公钥的情况，NK 可预先分发服务器公钥，IK 可加入客户端静态密钥认证。曾考虑 IK 配合 AES-GCM 或 ChaCha20-Poly1305。需要验证 Go 与旧版 Android 的库互操作性，处理密钥生命周期及加密记录分段。[Noise 规范](https://noiseprotocol.org/noise.html)限制单条记录为 65,535 字节，NRP 的 2 MiB 消息需跨记录读取。
- **TLS 加自动签发**。保留原始 TCP，自签名身份由二维码带外绑定。实现依赖 [Go crypto/tls](https://pkg.go.dev/crypto/tls) 与 [Android SSLSocket](https://developer.android.com/reference/javax/net/ssl/SSLSocket)。运维重点是备份、身份变更和证书有效期。Android [安全指南](https://developer.android.com/privacy-and-security/security-ssl)明确提示固定公钥的轮换风险，原始 SSLSocket 也不会自动执行 HTTPS 主机名校验。
- **发送方到手机端到端加密**。可参考 [Web Push RFC 8291](https://www.rfc-editor.org/rfc/rfc8291.html)。发送方需掌握接收端加密材料，服务端无法直接按正文搜索、套模板和聚合摘要。作为未来可选的私密消息模式另行研究。

以上资料说明设计可行性，不能替代本项目在相同设备、负载和网络环境下的测量。
