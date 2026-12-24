# TCP 与 WSS 推送实测

[方案记录](../history/wss-transport/README.md) · [协议](../push-protocol.md) · [部署](../deployment.md#原生推送端口) · [既有直连基线](nrp2-tls.md) · [压测程序](../../internal/push/soak_test.go)

## 在线和投递

三组同时在 WSL2 上运行，每组使用独立进程、临时 SQLite 数据库、1,000 个通道和 1,000 台 Go 模拟设备。Go 1.27.5，Linux amd64，GOMAXPROCS=2，CGO SQLite + FTS5。WSS 在进程内的 HTTPS 反向代理终止外层 TLS，再转发到独立 WS 端口。

每组从设备就绪开始保持 30 分钟。前 5 分钟每 200 毫秒提交一批 20 条已渲染消息，实际为每秒 100 条。三组各 30,000 条全部确认，均收到 30,000 条 RECEIPT_OK。每分钟采样均为 1,000 台在线。随后集中关闭连接再重连，三组均恢复 1,000 台。停服后在线数归零。

| 线路 | ACK P50 | ACK P95 | ACK P99 | ACK 最长 | RECEIPT_OK P95 |
|---|---:|---:|---:|---:|---:|
| TCP + TLS | 62 ms | 74 ms | 81 ms | 385 ms | 79 ms |
| 仅外层 WSS | 62 ms | 73 ms | 79 ms | 250 ms | 78 ms |
| WSS + 内层 TLS | 61 ms | 73 ms | 79 ms | 301 ms | 77 ms |

ACK 计入从入箱至收到首个有效回执的耗时。RECEIPT_OK 计算到设备收到提交确认。这里没有公网 CDN、移动网络、手机数据库和模板渲染的耗时。同机并发运行，毫秒级差异不能用于判断公网线路优劣。

| 线路 | PONG | 第 8 至 30 分钟堆内存 MiB | 峰值 RSS MiB | CPU | 恢复 1,000 台 | 停服瞬间进程 FD |
|---|---:|---:|---:|---:|---:|---:|
| TCP + TLS | 25000 | 27.57–27.92 | 151.47 | 5% | 21.20 s | 17 |
| 仅外层 WSS | 25000 | 131.88–133.38 | 376.34 | 5% | 22.49 s | 1406 |
| WSS + 内层 TLS | 25000 | 144.37–145.88 | 413.96 | 5% | 23.32 s | 1237 |

三组统一每台 60 秒错峰心跳。CPU 和峰值 RSS 由 GNU time 统计，包含服务端、模拟客户端及负载生成器，WSS 两组还包含反向代理及外层 TLS 两端。每 48 个连接主动等待 1 秒，重连时间含 20 秒限速等待。停服快照时临时数据库与队列仍在运行。

停服瞬间的 WSS 进程仍有代理连接在退出。用最终代码另跑每组 1,000 台的集中重连和停服测试，分别在停服后等待 10、100、1,000、3,000 毫秒再采样。第二次采样起，TCP 组稳定在 17 个文件描述符、0 个套接字，两组 WSS 均为 18 个文件描述符、1 个套接字，对应仍在监听的测试 HTTPS 代理。协程快照中有 1,000 个通道队列工作协程，已无设备会话。

## 线路流量和心跳

对每种线路分别进行 30 次已有凭证的独立登录。用回环转发器统计客户端与直连端口或 HTTPS 代理之间的 TCP 载荷，记录建连至收到 SYNC_END 的字节数，再发一条空 PING 并接收 PONG。测量包括 TLS、升级及设备认证，未计 TCP/IP 头和链路层开销。

| 线路 | 登录上行 | 登录下行 | 空 PING | 空 PONG |
|---|---:|---:|---:|---:|
| TCP + TLS | 1,790 B | 2,041–2,043 B | 40 B | 40 B |
| 仅外层 WSS | 2,098 B | 2,902–2,924 B | 46 B | 42 B |
| WSS + 内层 TLS | 3,794 B | 4,832–4,834 B | 68 B | 64 B |

静默测试中，三条线路协商 60 秒心跳后让设备停止上行。服务端均在约 120 秒时探测一次，约 150 秒时断开。手机实际的 TCP 心跳按网络自适应，WSS 默认上限 60 秒。双层 WSS 每分钟一次空心跳约为每天 186 KiB，但无线电唤醒、网络切换和系统休眠也会影响电量。本轮手机通过 USB 调试，未测 8 小时脱电待机。

## 互操作

- Android 15 独立测试包通过 ADB 转发连接本机代理。配置不可达的 TCP 端口，确认自动切换一次后使用 WSS 和内层 TLS 1.3。通过手机手动输入签名更新码切换为仅外层 WSS，再切换至 TCP。三条消息留在同一收件箱，三条接收和已读回执均已入库。测试证书只供独立包使用。
- Kotlin 在 JVM 上连接 Go 服务端，验证源站 TLS 1.3 和限定套件的 TLS 1.2，拒绝错误域名、不可信证书、错误指纹和错误子协议。Go 集成测试在三条线路上均验证了 2 MiB 消息的丢失回执补发。浏览器截图由 ZXing 解码，诊断工具切换 WSS、TCP、WSS 后仍能确认同一条补发消息。
- Docker Compose 验证默认不监听、仅 WSS、自动、仅 TCP、热停启、配置持久化和回源投递。公网 CDN 的空闲超时和节点切换需在实际部署中核对。

长连接测试在传输层初版完成后启动，使用测试夹具直接签发凭证。最终代码复跑三条线路的小规模投递、断开重连和单独的静默超时测试。

## 复现

在仓库根目录运行。每个 full 进程建议至少预留 5,000 个文件描述符。将 full 改为 smoke 可跑短测。

```bash
CGO_ENABLED=1 CGO_CFLAGS='-O2 -g -DSQLITE_DQS=0' go test -c \
  -tags sqlite_fts5,sqlite_omit_load_extension,netgo,osusergo \
  -o /tmp/notifyrelay-push.test ./internal/push
for route in tcp wss inner; do
  GOMAXPROCS=2 NOTIFYRELAY_PUSH_SOAK=full NOTIFYRELAY_PUSH_TRANSPORT="$route" \
    /usr/bin/time -v /tmp/notifyrelay-push.test -test.run '^TestSoak$' \
    -test.v -test.timeout 44m >"/tmp/notifyrelay-$route.log" 2>&1 &
done
wait
NOTIFYRELAY_PUSH_SOAK=heartbeat /tmp/notifyrelay-push.test \
  -test.run '^TestHeartbeatTimeout$' -test.v -test.timeout 4m
```
